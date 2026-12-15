package topic

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/avatar"
)

const (
	maxProjectName    = 80
	maxProjectDesc    = 2000
	maxProjectLinks   = 10
	maxProjectLinkLen = 2048
)

// AppDirectory confirms the app exists and the current user may link it.
// When not injected, link endpoints return unavailable instead of fabricated app data.
type AppDirectory interface {
	CanAssociate(ctx context.Context, workspaceID, appID, userID string) (bool, error)
}

// ProjectTopic is a topic summary in the project overview; private topics appear only to participants.
type ProjectTopic struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Visibility string    `json:"visibility"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// Project groups topics and apps; an app may link to multiple projects, and project operations never copy or reset apps.
type Project struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Links       []string       `json:"links"`
	Apps        []string       `json:"apps"`
	Topics      []ProjectTopic `json:"topics"`
	Avatar      string         `json:"avatar"`
	CreatedBy   string         `json:"created_by"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	Version     int            `json:"version"`
	// ArchivedAt is set when the project is set aside; archived projects keep their apps and topics.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
}

// ProjectWrite is the input for creating or updating a project.
type ProjectWrite struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Avatar is the avatar value (see internal/avatar); an empty string means unset.
	Avatar string `json:"avatar"`
	// Links are the project's public links (usually Git repository URLs); omitting the field keeps existing values,
	// an explicit empty array clears them.
	Links []string `json:"links"`
	// Apps optionally replaces the project's linked app IDs atomically in the same transaction.
	// Omitting the field keeps existing app links untouched.
	Apps *[]string `json:"apps,omitempty"`
}

// ProjectService manages projects and project-app links.
type ProjectService struct {
	deps
	directory AppDirectory
}

// SetAppDirectory injects the app directory at assembly time.
func (s *ProjectService) SetAppDirectory(directory AppDirectory) { s.directory = directory }

func normalizeProjectWrite(in *ProjectWrite) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return invalid("name", "name_required")
	}
	if utf8.RuneCountInString(in.Name) > maxProjectName {
		return invalid("name", "name_too_long")
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > maxProjectDesc {
		return invalid("description", "description_too_long")
	}
	value, err := avatar.Parse(avatar.KindProject, in.Avatar)
	if err != nil {
		return err
	}
	in.Avatar = value.String()
	if in.Links != nil {
		links, err := normalizeProjectLinks(in.Links)
		if err != nil {
			return err
		}
		in.Links = links
	}
	return nil
}

// normalizeProjectLinks validates and dedupes public links: only absolute http/https URLs are accepted,
// blank lines are dropped (forms may leave them), and order is preserved.
func normalizeProjectLinks(items []string) ([]string, error) {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		link := strings.TrimSpace(raw)
		if link == "" {
			continue
		}
		if len(link) > maxProjectLinkLen {
			return nil, invalid("links", "link_too_long")
		}
		parsed, err := url.Parse(link)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, invalid("links", "link_invalid")
		}
		if seen[link] {
			continue
		}
		seen[link] = true
		out = append(out, link)
	}
	if len(out) > maxProjectLinks {
		return nil, invalid("links", "too_many_links")
	}
	return out, nil
}

func encodeLinks(links []string) ([]byte, error) {
	if links == nil {
		links = []string{}
	}
	return json.Marshal(links)
}

func decodeLinks(raw []byte) []string {
	out := []string{}
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return []string{}
	}
	return out
}

func normalizeProjectApps(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func scanProjectRow(row interface{ Scan(dest ...any) error }) (Project, error) {
	var item Project
	var appsRaw []byte
	var linksRaw []byte
	if err := row.Scan(&item.ID, &item.Name, &item.Description, &linksRaw, &item.Avatar, &item.CreatedBy,
		&item.CreatedAt, &item.UpdatedAt, &item.Version, &item.ArchivedAt, &appsRaw); err != nil {
		return Project{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.ArchivedAt != nil {
		archived := item.ArchivedAt.UTC()
		item.ArchivedAt = &archived
	}
	item.Links = decodeLinks(linksRaw)
	item.Apps = []string{}
	if len(appsRaw) > 0 {
		if err := json.Unmarshal(appsRaw, &item.Apps); err != nil {
			return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	return item, nil
}

func (s *ProjectService) loadProject(ctx context.Context, q rowQuerier, workspaceID, projectID string) (Project, error) {
	if _, err := uuid.Parse(projectID); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := scanProjectRow(q.QueryRow(ctx, `
		SELECT p.id::text, p.name, p.description, p.links, p.avatar, p.created_by::text,
		       p.created_at, p.updated_at, p.version, p.archived_at,
		       coalesce((SELECT json_agg(pa.app_id ORDER BY pa.app_id)
		                 FROM project_apps pa
		                 WHERE pa.workspace_id = p.workspace_id AND pa.project_id = p.id), '[]'::json)
		FROM projects p
		WHERE p.workspace_id = $1 AND p.id = $2 AND p.deleted_at IS NULL`,
		workspaceID, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			return Project{}, apiErr
		}
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

// List returns workspace projects with linked app IDs and visible topics in two batch queries.
// Archived projects are one list of their own: the default list only carries projects in use.
func (s *ProjectService) List(ctx context.Context, workspaceID, viewerID string, archived bool) ([]Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return nil, err
	}
	archivedFilter := ` AND p.archived_at IS NULL`
	if archived {
		archivedFilter = ` AND p.archived_at IS NOT NULL`
	}
	rows, err := s.pool.Query(ctx, `
		SELECT p.id::text, p.name, p.description, p.links, p.avatar, p.created_by::text,
		       p.created_at, p.updated_at, p.version, p.archived_at,
		       coalesce((SELECT json_agg(pa.app_id ORDER BY pa.app_id)
		                 FROM project_apps pa
		                 WHERE pa.workspace_id = p.workspace_id AND pa.project_id = p.id), '[]'::json)
		FROM projects p
		WHERE p.workspace_id = $1 AND p.deleted_at IS NULL`+archivedFilter+`
		ORDER BY p.created_at DESC`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Project, 0)
	projectIDs := make([]string, 0)
	indexByID := make(map[string]int)
	for rows.Next() {
		item, err := scanProjectRow(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.Topics = []ProjectTopic{}
		indexByID[item.ID] = len(out)
		projectIDs = append(projectIDs, item.ID)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if len(projectIDs) == 0 {
		return out, nil
	}
	topicRows, err := s.pool.Query(ctx, `
		SELECT project_id::text, id::text, title, visibility, status, created_at
		FROM topics
		WHERE workspace_id = $1 AND project_id = ANY($2::uuid[]) AND deleted_at IS NULL
		  AND NOT hidden
		  AND (visibility = 'public' OR EXISTS (
		      SELECT 1 FROM topic_participants p
		      WHERE p.workspace_id = topics.workspace_id AND p.topic_id = topics.id
		        AND p.participant_kind = 'user' AND p.participant_id = $3 AND p.removed_at IS NULL))
		ORDER BY created_at DESC`, workspaceID, projectIDs, viewerID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer topicRows.Close()
	for topicRows.Next() {
		var projectID string
		var child ProjectTopic
		if err := topicRows.Scan(&projectID, &child.ID, &child.Title, &child.Visibility, &child.Status, &child.CreatedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		child.CreatedAt = child.CreatedAt.UTC()
		if idx, ok := indexByID[projectID]; ok {
			out[idx].Topics = append(out[idx].Topics, child)
		}
	}
	if err := topicRows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// Get returns project details: description, linked apps, and topics visible to the caller.
func (s *ProjectService) Get(ctx context.Context, workspaceID, projectID, viewerID string) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return Project{}, err
	}
	item, err := s.loadProject(ctx, s.pool, workspaceID, projectID)
	if err != nil {
		return Project{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, title, visibility, status, created_at
		FROM topics
		WHERE workspace_id = $1 AND project_id = $2 AND deleted_at IS NULL
		  AND NOT hidden
		  AND (visibility = 'public' OR EXISTS (
		      SELECT 1 FROM topic_participants p
		      WHERE p.workspace_id = topics.workspace_id AND p.topic_id = topics.id
		        AND p.participant_kind = 'user' AND p.participant_id = $3 AND p.removed_at IS NULL))
		ORDER BY created_at DESC`, workspaceID, projectID, viewerID)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	item.Topics = make([]ProjectTopic, 0)
	for rows.Next() {
		var child ProjectTopic
		if err := rows.Scan(&child.ID, &child.Title, &child.Visibility, &child.Status, &child.CreatedAt); err != nil {
			return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		child.CreatedAt = child.CreatedAt.UTC()
		item.Topics = append(item.Topics, child)
	}
	if err := rows.Err(); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return item, nil
}

// Create creates a project and optionally links authorized apps in the same transaction.
func (s *ProjectService) Create(ctx context.Context, workspaceID, actorUserID string, in ProjectWrite, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	if err := normalizeProjectWrite(&in); err != nil {
		return Project{}, err
	}
	var desiredApps []string
	if in.Apps != nil {
		desiredApps = normalizeProjectApps(*in.Apps)
		if len(desiredApps) > 0 {
			if s.directory == nil {
				return Project{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "app_directory_unavailable"})
			}
			for _, appID := range desiredApps {
				allowed, err := s.directory.CanAssociate(ctx, workspaceID, appID, actorUserID)
				if err != nil {
					return Project{}, err
				}
				if !allowed {
					return Project{}, v1.NewAPIError(v1.ErrAppNotAuthorized, map[string]any{"app_id": appID})
				}
			}
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindProject, in.Avatar)
	if err != nil {
		return Project{}, err
	}
	var projectID string
	linksJSON, err := encodeLinks(in.Links)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO projects (workspace_id, name, description, avatar, links, created_by)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id::text`,
		workspaceID, in.Name, in.Description, avatarValue.String(), linksJSON, actorUserID).Scan(&projectID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Project{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_name_exists"})
		}
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	for _, appID := range desiredApps {
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_apps (workspace_id, project_id, app_id, linked_by)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (project_id, app_id) DO UPDATE SET linked_by = EXCLUDED.linked_by, linked_at = now()`,
			workspaceID, projectID, appID, actorUserID); err != nil {
			return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := rememberLinks(ctx, tx, workspaceID, actorUserID, in.Links); err != nil {
		return Project{}, err
	}
	var details map[string]any
	if len(desiredApps) > 0 {
		details = map[string]any{"apps": desiredApps}
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.created", "project", projectID, details, meta)
	if err := tx.Commit(ctx); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}

func (s *ProjectService) projectAccess(ctx context.Context, q rowQuerier, workspaceID, projectID, actorUserID string) (bool, bool, error) {
	if _, err := uuid.Parse(projectID); err != nil {
		return false, false, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var createdBy, role string
	var archived bool
	err := q.QueryRow(ctx, `
		SELECT p.created_by::text, (p.archived_at IS NOT NULL), m.role
		FROM projects p
		JOIN workspace_members m ON m.workspace_id = p.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE p.workspace_id = $1 AND p.id = $2 AND p.deleted_at IS NULL`,
		workspaceID, projectID, actorUserID).Scan(&createdBy, &archived, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return false, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return createdBy == actorUserID || role == "admin" || role == "superadmin", archived, nil
}

// Update modifies project properties and, when Apps is provided, reconciles linked apps in the same transaction.
func (s *ProjectService) Update(ctx context.Context, workspaceID, projectID, actorUserID string, in ProjectWrite, ifMatch *int, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	if err := normalizeProjectWrite(&in); err != nil {
		return Project{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, archived, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	if !manage {
		return Project{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
	}
	if archived {
		return Project{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
	}
	var current int
	var currentLinks []byte
	if err := tx.QueryRow(ctx, `SELECT version, links FROM projects WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, projectID).Scan(&current, &currentLinks); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if ifMatch != nil && *ifMatch != current {
		return Project{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": current})
	}
	// Keep existing links when the field is omitted so clients editing only the name don't clear them; clearing requires an explicit empty array.
	if in.Links == nil {
		in.Links = decodeLinks(currentLinks)
	}
	linksJSON, err := encodeLinks(in.Links)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindProject, in.Avatar)
	if err != nil {
		return Project{}, err
	}
	var addedApps, removedApps []string
	if in.Apps != nil {
		desiredApps := normalizeProjectApps(*in.Apps)
		existingRows, err := tx.Query(ctx, `
			SELECT app_id FROM project_apps WHERE workspace_id = $1 AND project_id = $2`,
			workspaceID, projectID)
		if err != nil {
			return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		existingSet := map[string]bool{}
		for existingRows.Next() {
			var appID string
			if err := existingRows.Scan(&appID); err != nil {
				existingRows.Close()
				return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			existingSet[appID] = true
		}
		existingRows.Close()
		if err := existingRows.Err(); err != nil {
			return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		desiredSet := map[string]bool{}
		for _, appID := range desiredApps {
			desiredSet[appID] = true
			if !existingSet[appID] {
				addedApps = append(addedApps, appID)
			}
		}
		for appID := range existingSet {
			if !desiredSet[appID] {
				removedApps = append(removedApps, appID)
			}
		}
		if len(addedApps) > 0 || len(removedApps) > 0 {
			if s.directory == nil {
				return Project{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "app_directory_unavailable"})
			}
			for _, appID := range addedApps {
				allowed, err := s.directory.CanAssociate(ctx, workspaceID, appID, actorUserID)
				if err != nil {
					return Project{}, err
				}
				if !allowed {
					return Project{}, v1.NewAPIError(v1.ErrAppNotAuthorized, map[string]any{"app_id": appID})
				}
			}
			for _, appID := range removedApps {
				allowed, err := s.directory.CanAssociate(ctx, workspaceID, appID, actorUserID)
				if err != nil {
					return Project{}, err
				}
				if !allowed {
					return Project{}, v1.NewAPIError(v1.ErrAppNotAuthorized, map[string]any{"app_id": appID})
				}
			}
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE projects SET name = $3, description = $4, avatar = $5, links = $6,
		       version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, projectID, in.Name, in.Description, avatarValue.String(), linksJSON); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Project{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_name_exists"})
		}
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	for _, appID := range removedApps {
		if _, err := tx.Exec(ctx, `
			DELETE FROM project_apps WHERE workspace_id = $1 AND project_id = $2 AND app_id = $3`,
			workspaceID, projectID, appID); err != nil {
			return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	for _, appID := range addedApps {
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_apps (workspace_id, project_id, app_id, linked_by)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (project_id, app_id) DO UPDATE SET linked_by = EXCLUDED.linked_by, linked_at = now()`,
			workspaceID, projectID, appID, actorUserID); err != nil {
			return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := rememberLinks(ctx, tx, workspaceID, actorUserID, in.Links); err != nil {
		return Project{}, err
	}
	var details map[string]any
	if len(addedApps) > 0 || len(removedApps) > 0 {
		details = map[string]any{"added_apps": addedApps, "removed_apps": removedApps}
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.updated", "project", projectID, details, meta)
	if err := tx.Commit(ctx); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}

// Delete soft-deletes a project: removes project-app links, ops assignments, and clears topic project assignments.
func (s *ProjectService) Delete(ctx context.Context, workspaceID, projectID, actorUserID string, meta RequestMeta) error {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, _, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
	if err != nil {
		return err
	}
	if !manage {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topics SET project_id = NULL, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND project_id = $2`, workspaceID, projectID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM project_apps WHERE workspace_id = $1 AND project_id = $2`,
		workspaceID, projectID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM object_agent_assignments
		WHERE workspace_id = $1 AND object_kind = 'project' AND object_id = $2`,
		workspaceID, projectID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE projects SET deleted_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, projectID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.deleted", "project", projectID, nil, meta)
	return tx.Commit(ctx)
}

// SetArchived archives a project or restores it. Archiving only records the marker: linked apps,
// topics and the public links stay, so a restore brings the same project back.
func (s *ProjectService) SetArchived(ctx context.Context, workspaceID, projectID, actorUserID string, archived bool, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, _, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	if !manage {
		return Project{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
	}
	var archivedAt any
	if archived {
		archivedAt = s.now()
	}
	tag, err := tx.Exec(ctx, `
		UPDATE projects
		SET archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
		    version = version + 1,
		    updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, projectID, archived, archivedAt)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return Project{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	action := "project.archive"
	if !archived {
		action = "project.unarchive"
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), action, "project", projectID,
		map[string]any{"archived": archived}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}

// LinkApp links an app to an active project the caller can manage.
func (s *ProjectService) LinkApp(ctx context.Context, workspaceID, projectID, appID, actorUserID string, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	if s.directory == nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "app_directory_unavailable"})
	}
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return Project{}, invalid("app_id", "app_id_required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, archived, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	if !manage {
		return Project{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
	}
	if archived {
		return Project{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
	}
	allowed, err := s.directory.CanAssociate(ctx, workspaceID, appID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	if !allowed {
		return Project{}, v1.NewAPIError(v1.ErrAppNotAuthorized, map[string]any{"app_id": appID})
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO project_apps (workspace_id, project_id, app_id, linked_by)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (project_id, app_id) DO UPDATE SET linked_by = EXCLUDED.linked_by, linked_at = now()`,
		workspaceID, projectID, appID, actorUserID); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.app_linked", "project", projectID,
		map[string]any{"app_id": appID}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}

// UnlinkApp removes an app link after verifying project existence, management rights, and app authorization.
func (s *ProjectService) UnlinkApp(ctx context.Context, workspaceID, projectID, appID, actorUserID string, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	if s.directory == nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "app_directory_unavailable"})
	}
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return Project{}, invalid("app_id", "app_id_required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, archived, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	if !manage {
		return Project{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
	}
	if archived {
		return Project{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
	}
	allowed, err := s.directory.CanAssociate(ctx, workspaceID, appID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	if !allowed {
		return Project{}, v1.NewAPIError(v1.ErrAppNotAuthorized, map[string]any{"app_id": appID})
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM project_apps WHERE workspace_id = $1 AND project_id = $2 AND app_id = $3`,
		workspaceID, projectID, appID); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.app_unlinked", "project", projectID,
		map[string]any{"app_id": appID}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}
