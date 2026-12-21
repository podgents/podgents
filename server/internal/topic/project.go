package topic

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	maxProjectName    = 80
	maxProjectDesc    = 2000
	maxProjectLinks   = 10
	maxProjectLinkLen = 2048
)

// AppDirectory confirms the app exists and the current user may link it.
type AppDirectory interface {
	CanAssociate(ctx context.Context, workspaceID, appID, userID string) (bool, error)
}

// ProjectTopic is a topic summary in the project overview.
type ProjectTopic struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Visibility string    `json:"visibility"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// Project groups topics and linked apps.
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
	ArchivedAt  *time.Time     `json:"archived_at,omitempty"`
}

// ProjectWrite is the input for creating or updating a project.
type ProjectWrite struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Avatar      string    `json:"avatar"`
	Links       []string  `json:"links"`
	Apps        *[]string `json:"apps,omitempty"`
}

// ProjectService manages projects and project-app links.
type ProjectService struct {
	deps
	directory AppDirectory
}

// SetAppDirectory injects the app directory at assembly time.
func (s *ProjectService) SetAppDirectory(directory AppDirectory) { s.directory = directory }

// List returns workspace projects with linked app IDs and visible topics in two batch queries.
func (s *ProjectService) List(ctx context.Context, workspaceID, viewerID string, archived bool) ([]Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return nil, err
	}
	archivedFilter := ` AND p.archived_at IS NULL`
	if archived {
		archivedFilter = ` AND p.archived_at IS NOT NULL`
	}
	out, err := sqlkit.QueryAll(ctx, s.pool,
		`SELECT `+projectSelectColumns+` FROM projects p WHERE p.workspace_id = $1 AND p.deleted_at IS NULL`+archivedFilter+` ORDER BY p.created_at DESC`,
		scanProjectRow, workspaceID)
	if err != nil {
		return nil, mapDBErr(err, v1.ErrUnavailable)
	}
	if len(out) == 0 {
		return out, nil
	}
	projectIDs := make([]string, len(out))
	for i := range out {
		projectIDs[i] = out[i].ID
	}
	topicsByProject, err := loadProjectTopics(ctx, s.pool, workspaceID, projectIDs, viewerID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		topics := topicsByProject[out[i].ID]
		if topics == nil {
			topics = []ProjectTopic{}
		}
		out[i].Topics = topics
	}
	return out, nil
}

// Get returns project details including linked apps and topics visible to viewerID.
func (s *ProjectService) Get(ctx context.Context, workspaceID, projectID, viewerID string) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return Project{}, err
	}
	item, err := s.loadProject(ctx, s.pool, workspaceID, projectID)
	if err != nil {
		return Project{}, err
	}
	topicsByProject, err := loadProjectTopics(ctx, s.pool, workspaceID, []string{projectID}, viewerID)
	if err != nil {
		return Project{}, err
	}
	item.Topics = topicsByProject[projectID]
	if item.Topics == nil {
		item.Topics = []ProjectTopic{}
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
		if err := s.authorizeProjectApps(ctx, workspaceID, actorUserID, desiredApps); err != nil {
			return Project{}, err
		}
	}
	projectID, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (string, error) {
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindProject, in.Avatar)
		if err != nil {
			return "", err
		}
		linksJSON, err := encodeLinks(in.Links)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO projects (workspace_id, name, description, avatar, links, created_by)
			VALUES ($1,$2,$3,$4,$5,$6) RETURNING id::text`,
			workspaceID, in.Name, in.Description, avatarValue.String(), linksJSON, actorUserID)
		if sqlkit.IsUniqueViolation(err) {
			return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_name_exists"})
		}
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := upsertProjectAppsTx(ctx, tx, workspaceID, id, actorUserID, desiredApps); err != nil {
			return "", err
		}
		if err := rememberLinks(ctx, tx, workspaceID, actorUserID, in.Links); err != nil {
			return "", err
		}
		var details map[string]any
		if len(desiredApps) > 0 {
			details = map[string]any{"apps": desiredApps}
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.created", "project", id, details, meta)
		return id, nil
	})
	if err != nil {
		return Project{}, err
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}

// Update modifies project properties and, when Apps is provided, reconciles linked apps atomically.
func (s *ProjectService) Update(ctx context.Context, workspaceID, projectID, actorUserID string, in ProjectWrite, ifMatch *int, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	if err := normalizeProjectWrite(&in); err != nil {
		return Project{}, err
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		manage, archived, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		if archived {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
		}
		var current int
		var currentLinks []byte
		if err := tx.QueryRow(ctx, `SELECT version, links FROM projects WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, projectID).Scan(&current, &currentLinks); err != nil {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if ifMatch != nil && *ifMatch != current {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": current})
		}
		if in.Links == nil {
			in.Links = decodeLinks(currentLinks)
		}
		linksJSON, err := encodeLinks(in.Links)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindProject, in.Avatar)
		if err != nil {
			return err
		}
		var addedApps, removedApps []string
		if in.Apps != nil {
			addedApps, removedApps, err = s.diffAndAuthorizeProjectApps(ctx, tx, workspaceID, projectID, actorUserID, *in.Apps)
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `
			UPDATE projects SET name = $3, description = $4, avatar = $5, links = $6,
			       version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, projectID, in.Name, in.Description, avatarValue.String(), linksJSON)
		if sqlkit.IsUniqueViolation(err) {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_name_exists"})
		}
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := deleteProjectAppsTx(ctx, tx, workspaceID, projectID, removedApps); err != nil {
			return err
		}
		if err := upsertProjectAppsTx(ctx, tx, workspaceID, projectID, actorUserID, addedApps); err != nil {
			return err
		}
		if err := rememberLinks(ctx, tx, workspaceID, actorUserID, in.Links); err != nil {
			return err
		}
		var details map[string]any
		if len(addedApps) > 0 || len(removedApps) > 0 {
			details = map[string]any{"added_apps": addedApps, "removed_apps": removedApps}
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.updated", "project", projectID, details, meta)
		return nil
	})
	if err != nil {
		return Project{}, err
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}

// Delete soft-deletes a project, clears topic project assignments, and removes app and ops links.
func (s *ProjectService) Delete(ctx context.Context, workspaceID, projectID, actorUserID string, meta RequestMeta) error {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return err
	}
	return s.withTx(ctx, func(tx pgx.Tx) error {
		manage, _, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		batch := &pgx.Batch{}
		batch.Queue(`
			UPDATE topics SET project_id = NULL, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND project_id = $2`, workspaceID, projectID)
		batch.Queue(`DELETE FROM project_apps WHERE workspace_id = $1 AND project_id = $2`, workspaceID, projectID)
		batch.Queue(`
			DELETE FROM object_agent_assignments
			WHERE workspace_id = $1 AND object_kind = 'project' AND object_id = $2`, workspaceID, projectID)
		batch.Queue(`
			UPDATE projects SET deleted_at = now(), version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, projectID)
		if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.deleted", "project", projectID, nil, meta)
		return nil
	})
}

// SetArchived archives or restores a project without altering its apps, topics, or links.
func (s *ProjectService) SetArchived(ctx context.Context, workspaceID, projectID, actorUserID string, archived bool, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		manage, _, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		var archivedAt any
		if archived {
			archivedAt = s.now()
		}
		tag, err := tx.Exec(ctx, `
			UPDATE projects
			SET archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
			    version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, projectID, archived, archivedAt)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		action := "project.archive"
		if !archived {
			action = "project.unarchive"
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), action, "project", projectID,
			map[string]any{"archived": archived}, meta)
		return nil
	})
	if err != nil {
		return Project{}, err
	}
	return s.loadProject(ctx, s.pool, workspaceID, projectID)
}
