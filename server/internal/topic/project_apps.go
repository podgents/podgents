package topic

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const projectSelectColumns = `
	p.id::text, p.key, p.name, p.description, p.status,
	coalesce(p.lead_agent_id::text, ''), coalesce(la.name, ''), coalesce(la.avatar, ''),
	coalesce(p.lead_topic_id::text, ''), coalesce(p.lead_delegated_by::text, ''),
	p.dispatch_mode, p.brief, p.repositories, p.max_parallel_tasks,
	p.links, p.avatar, p.created_by::text,
	p.created_at, p.updated_at, p.version, p.archived_at,
	coalesce((SELECT json_agg(pa.app_id ORDER BY pa.app_id)
	          FROM project_apps pa
	          WHERE pa.workspace_id = p.workspace_id AND pa.project_id = p.id), '[]'::json)`

const projectFromClause = `
	FROM projects p
	LEFT JOIN agents la
	  ON la.workspace_id = p.workspace_id AND la.id = p.lead_agent_id AND la.deleted_at IS NULL`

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
	if in.Key != nil {
		key, err := normalizeProjectKey(*in.Key)
		if err != nil {
			return err
		}
		in.Key = &key
	}
	if in.Status != nil {
		status, err := normalizeProjectStatus(*in.Status)
		if err != nil {
			return err
		}
		in.Status = &status
	}
	if in.LeadAgentID != nil {
		leadID := strings.TrimSpace(*in.LeadAgentID)
		if leadID != "" {
			if _, err := uuid.Parse(leadID); err != nil {
				return invalid("lead_agent_id", "invalid_uuid")
			}
		}
		in.LeadAgentID = &leadID
	}
	if in.DispatchMode != nil {
		mode, err := normalizeProjectDispatchMode(*in.DispatchMode)
		if err != nil {
			return err
		}
		in.DispatchMode = &mode
	}
	if in.Brief != nil {
		brief, err := normalizeProjectBrief(*in.Brief)
		if err != nil {
			return err
		}
		in.Brief = &brief
	}
	if in.Repositories != nil {
		repos, err := normalizeProjectRepositories(*in.Repositories)
		if err != nil {
			return err
		}
		in.Repositories = &repos
	}
	if in.Members != nil {
		members, err := normalizeProjectMembers(*in.Members)
		if err != nil {
			return err
		}
		in.Members = &members
	}
	if in.MaxParallelTasks != nil {
		maxParallel, err := normalizeProjectMaxParallel(*in.MaxParallelTasks)
		if err != nil {
			return err
		}
		in.MaxParallelTasks = &maxParallel
	}
	return nil
}

// normalizeProjectLinks validates and deduplicates http/https links in order of appearance.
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
	out := sqlkit.UnmarshalJSONOr[[]string](raw, nil)
	if out == nil {
		return []string{}
	}
	return out
}

func normalizeProjectApps(items []string) []string {
	return dedupeStrings(items)
}

func scanProjectRow(row sqlkit.Scanner) (Project, error) {
	var item Project
	var appsRaw, linksRaw, reposRaw []byte
	if err := row.Scan(
		&item.ID, &item.Key, &item.Name, &item.Description, &item.Status,
		&item.LeadAgentID, &item.LeadAgentName, &item.LeadAgentAvatar,
		&item.LeadTopicID, &item.LeadDelegatedBy,
		&item.DispatchMode, &item.Brief, &reposRaw, &item.MaxParallelTasks,
		&linksRaw, &item.Avatar, &item.CreatedBy,
		&item.CreatedAt, &item.UpdatedAt, &item.Version, &item.ArchivedAt, &appsRaw,
	); err != nil {
		return Project{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.ArchivedAt != nil {
		archived := item.ArchivedAt.UTC()
		item.ArchivedAt = &archived
	}
	item.Links = decodeLinks(linksRaw)
	item.Repositories = decodeRepositories(reposRaw)
	item.Members = []ProjectMember{}
	item.Topics = []ProjectTopic{}
	item.Apps = []string{}
	if len(appsRaw) > 0 {
		if err := json.Unmarshal(appsRaw, &item.Apps); err != nil {
			return Project{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	return item, nil
}

func (s *ProjectService) loadProject(ctx context.Context, q sqlkit.Querier, workspaceID, projectID string) (Project, error) {
	if _, err := uuid.Parse(projectID); err != nil {
		return Project{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+projectSelectColumns+projectFromClause+` WHERE p.workspace_id = $1 AND p.id = $2 AND p.deleted_at IS NULL`,
		scanProjectRow, workspaceID, projectID)
	if err != nil {
		return Project{}, mapDBErr(err, v1.ErrUnavailable)
	}
	return item, nil
}

func (s *ProjectService) hydrateProjects(ctx context.Context, workspaceID, viewerID string, items []Project) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	topicsByProject, err := loadProjectTopics(ctx, s.pool, workspaceID, ids, viewerID)
	if err != nil {
		return err
	}
	membersByProject, err := loadProjectMembers(ctx, s.pool, workspaceID, ids)
	if err != nil {
		return err
	}
	countsByProject, err := loadProjectTaskCounts(ctx, s.pool, workspaceID, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if topics := topicsByProject[items[i].ID]; topics != nil {
			items[i].Topics = topics
		}
		if members := membersByProject[items[i].ID]; members != nil {
			items[i].Members = members
		}
		if counts, ok := countsByProject[items[i].ID]; ok {
			copyCounts := counts
			items[i].TaskCounts = &copyCounts
		}
	}
	return nil
}

func loadProjectTopics(ctx context.Context, q sqlkit.Querier, workspaceID string, projectIDs []string, viewerID string) (map[string][]ProjectTopic, error) {
	if len(projectIDs) == 0 {
		return map[string][]ProjectTopic{}, nil
	}
	grouped, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT project_id::text, id::text, title, visibility, status, created_at
		FROM topics
		WHERE workspace_id = $1 AND project_id = ANY($2::uuid[]) AND deleted_at IS NULL
		  AND kind = 'standard' AND NOT hidden
		  AND (visibility = 'public' OR EXISTS (
		      SELECT 1 FROM topic_participants p
		      WHERE p.workspace_id = topics.workspace_id AND p.topic_id = topics.id
		        AND p.participant_kind = 'user' AND p.participant_id = $3 AND p.removed_at IS NULL))
		ORDER BY created_at DESC`,
		func(s sqlkit.Scanner) (string, ProjectTopic, error) {
			var projectID string
			var child ProjectTopic
			if err := s.Scan(&projectID, &child.ID, &child.Title, &child.Visibility, &child.Status, &child.CreatedAt); err != nil {
				return "", ProjectTopic{}, err
			}
			child.CreatedAt = child.CreatedAt.UTC()
			return projectID, child, nil
		}, workspaceID, projectIDs, viewerID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return grouped, nil
}

func (s *ProjectService) projectAccess(ctx context.Context, q sqlkit.Querier, workspaceID, projectID, actorUserID string) (bool, bool, error) {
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
	if sqlkit.IsNotFound(err) {
		return false, false, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return false, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return createdBy == actorUserID || role == "admin" || role == "superadmin", archived, nil
}

func (s *ProjectService) authorizeProjectApps(ctx context.Context, workspaceID, actorUserID string, appIDs []string) error {
	if len(appIDs) == 0 {
		return nil
	}
	if s.directory == nil {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "app_directory_unavailable"})
	}
	for _, appID := range appIDs {
		allowed, err := s.directory.CanAssociate(ctx, workspaceID, appID, actorUserID)
		if err != nil {
			return err
		}
		if !allowed {
			return v1.NewAPIError(v1.ErrAppNotAuthorized, map[string]any{"app_id": appID})
		}
	}
	return nil
}

func (s *ProjectService) diffAndAuthorizeProjectApps(ctx context.Context, tx pgx.Tx, workspaceID, projectID, actorUserID string, desired []string) ([]string, []string, error) {
	desiredApps := normalizeProjectApps(desired)
	existing, err := sqlkit.QueryScalars[string](ctx, tx,
		`SELECT app_id FROM project_apps WHERE workspace_id = $1 AND project_id = $2`, workspaceID, projectID)
	if err != nil {
		return nil, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	existingSet := make(map[string]bool, len(existing))
	for _, id := range existing {
		existingSet[id] = true
	}
	desiredSet := make(map[string]bool, len(desiredApps))
	var added, removed []string
	for _, id := range desiredApps {
		desiredSet[id] = true
		if !existingSet[id] {
			added = append(added, id)
		}
	}
	for id := range existingSet {
		if !desiredSet[id] {
			removed = append(removed, id)
		}
	}
	changed := append(append([]string{}, added...), removed...)
	if err := s.authorizeProjectApps(ctx, workspaceID, actorUserID, changed); err != nil {
		return nil, nil, err
	}
	return added, removed, nil
}

func upsertProjectAppsTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID, actorUserID string, appIDs []string) error {
	if len(appIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO project_apps (workspace_id, project_id, app_id, linked_by)
		SELECT $1, $2, unnest($3::text[]), $4
		ON CONFLICT (project_id, app_id) DO UPDATE SET linked_by = EXCLUDED.linked_by, linked_at = now()`,
		workspaceID, projectID, appIDs, actorUserID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func deleteProjectAppsTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID string, appIDs []string) error {
	if len(appIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM project_apps WHERE workspace_id = $1 AND project_id = $2 AND app_id = ANY($3::text[])`,
		workspaceID, projectID, appIDs); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// LinkApp links an app to an active project the caller can manage.
func (s *ProjectService) LinkApp(ctx context.Context, workspaceID, projectID, appID, actorUserID string, meta RequestMeta) (Project, error) {
	return s.mutateAppLink(ctx, workspaceID, projectID, appID, actorUserID, true, meta)
}

// UnlinkApp removes an app link after verifying project management rights and app authorization.
func (s *ProjectService) UnlinkApp(ctx context.Context, workspaceID, projectID, appID, actorUserID string, meta RequestMeta) (Project, error) {
	return s.mutateAppLink(ctx, workspaceID, projectID, appID, actorUserID, false, meta)
}

func (s *ProjectService) mutateAppLink(ctx context.Context, workspaceID, projectID, appID, actorUserID string, link bool, meta RequestMeta) (Project, error) {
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
		if err := s.authorizeProjectApps(ctx, workspaceID, actorUserID, []string{appID}); err != nil {
			return err
		}
		action := "project.app_unlinked"
		if link {
			action = "project.app_linked"
			err = upsertProjectAppsTx(ctx, tx, workspaceID, projectID, actorUserID, []string{appID})
		} else {
			err = deleteProjectAppsTx(ctx, tx, workspaceID, projectID, []string{appID})
		}
		if err != nil {
			return err
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), action, "project", projectID,
			map[string]any{"app_id": appID}, meta)
		return nil
	})
	if err != nil {
		return Project{}, err
	}
	return s.Get(ctx, workspaceID, projectID, actorUserID)
}
