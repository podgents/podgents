package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const appSelectFrom = `
	SELECT a.id, a.name, a.description, a.owner_id, a.source, a.trunk_branch, a.service_port,
	       a.service_name, a.workload_kind, coalesce(a.source_connection_id::text, ''), a.source_config, a.avatar,
	       a.created_by, a.created_at, a.updated_at, a.version,
	       coalesce(p.project_ids, '[]'::json),
	       coalesce(v.id::text, ''), coalesce(v.image_digest, ''), coalesce(v.commit_sha, ''),
	       coalesce(v.commit_message, ''), coalesce(v.commit_author, ''), v.commit_at,
	       v.created_at
	FROM apps a
	LEFT JOIN LATERAL (
		SELECT json_agg(pa.project_id ORDER BY pa.project_id) AS project_ids
		FROM project_apps pa
		WHERE pa.workspace_id = a.workspace_id AND pa.app_id = a.id::text
	) p ON true
	LEFT JOIN LATERAL (
		SELECT id, image_digest, commit_sha, commit_message, commit_author, commit_at, created_at FROM app_versions
		WHERE workspace_id = a.workspace_id AND app_id = a.id
		ORDER BY created_at DESC LIMIT 1
	) v ON true`

// Get returns app details with project links and the latest version.
func (s *Service) Get(ctx context.Context, workspaceID, appID string) (App, error) {
	if _, err := uuid.Parse(appID); err != nil {
		return App{}, errNotFound("")
	}
	return s.load(ctx, s.pool, workspaceID, appID)
}

func (s *Service) load(ctx context.Context, q sqlkit.Querier, workspaceID, appID string) (App, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, errNotFound(""), appSelectFrom+`
		WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL`,
		scanApp, workspaceID, appID)
	if err != nil {
		return App{}, dbOrAPI(err)
	}
	return item, nil
}

func (s *Service) loadForUpdate(ctx context.Context, tx pgx.Tx, workspaceID, appID string) (App, error) {
	version, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT version FROM apps WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, appID)
	if sqlkit.IsNotFound(err) {
		return App{}, errNotFound("")
	}
	if err != nil {
		return App{}, errUnavailable("")
	}
	item, err := s.load(ctx, tx, workspaceID, appID)
	if err != nil {
		return App{}, err
	}
	item.Version = version
	return item, nil
}

func scanApp(row sqlkit.Scanner) (App, error) {
	var item App
	var sourceConfig, projectsRaw []byte
	var latestID, latestDigest, latestCommit, latestCommitMsg, latestCommitAuthor string
	var latestCommitAt, latestAt *time.Time
	if err := row.Scan(&item.ID, &item.Name, &item.Description, &item.OwnerID, &item.Source,
		&item.TrunkBranch, &item.ServicePort, &item.ServiceName, &item.WorkloadKind,
		&item.SourceConnectionID, &sourceConfig, &item.Avatar, &item.CreatedBy,
		&item.CreatedAt, &item.UpdatedAt, &item.Version, &projectsRaw,
		&latestID, &latestDigest, &latestCommit, &latestCommitMsg, &latestCommitAuthor, &latestCommitAt, &latestAt); err != nil {
		if sqlkit.IsNotFound(err) {
			return App{}, err
		}
		return App{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	config := map[string]any{}
	if len(sourceConfig) > 0 {
		if err := json.Unmarshal(sourceConfig, &config); err != nil {
			return App{}, errUnavailable("invalid_stored_source")
		}
	}
	item.Git, item.Image = sourceConfigForInput(item.Source, config)
	populateSourceConnectionID(&item)
	if item.Source == "git" && item.TrunkBranch == "" && item.Git != nil {
		item.TrunkBranch = item.Git.Branch
	}
	item.ProjectIDs = []string{}
	if len(projectsRaw) > 0 {
		if err := json.Unmarshal(projectsRaw, &item.ProjectIDs); err != nil {
			return App{}, errUnavailable("invalid_stored_projects")
		}
	}
	if latestID != "" && latestAt != nil {
		item.LatestVersion = &VersionDigest{
			ID: latestID, ImageDigest: latestDigest, CommitSHA: latestCommit,
			CommitMessage: latestCommitMsg, CommitAuthor: latestCommitAuthor,
			CommitAt: utcPtr(latestCommitAt), CreatedAt: latestAt.UTC(),
		}
	}
	return item, nil
}

// List returns apps visible to the caller: admins see all, members only granted apps.
func (s *Service) List(ctx context.Context, workspaceID, viewerID string) ([]App, error) {
	var role string
	var appIDs []string
	err := s.pool.QueryRow(ctx, `
		SELECT role, app_ids FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, viewerID).Scan(&role, &appIDs)
	if sqlkit.IsNotFound(err) {
		return nil, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, appSelectFrom+`
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL
		  AND ($2 <> 'member' OR a.id::text = ANY($3::text[]))
		ORDER BY a.updated_at DESC, a.id`, scanApp, workspaceID, role, appIDs)
	if err != nil {
		return nil, dbOrAPI(err)
	}
	return out, nil
}

// CanManage reports whether the caller may edit app metadata: owner or admin.
func (s *Service) CanManage(ctx context.Context, workspaceID, appID, userID string) (bool, error) {
	var ownerID, role string
	err := s.pool.QueryRow(ctx, `
		SELECT a.owner_id::text, m.role
		FROM apps a
		JOIN workspace_members m ON m.workspace_id = a.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL`,
		workspaceID, appID, userID).Scan(&ownerID, &role)
	if sqlkit.IsNotFound(err) {
		return false, errNotFound("")
	}
	if err != nil {
		return false, errUnavailable("")
	}
	return ownerID == userID || role == "admin" || role == "superadmin", nil
}

// CanAssociate implements topic.AppDirectory: the app exists and the user may link it.
func (s *Service) CanAssociate(ctx context.Context, workspaceID, appID, userID string) (bool, error) {
	if _, err := uuid.Parse(appID); err != nil {
		return false, nil
	}
	var ownerRole string
	var appIDs []string
	err := s.pool.QueryRow(ctx, `
		SELECT m.role, m.app_ids
		FROM apps a
		JOIN workspace_members m ON m.workspace_id = a.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL`,
		workspaceID, appID, userID).Scan(&ownerRole, &appIDs)
	if sqlkit.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, errUnavailable("")
	}
	if ownerRole == "admin" || ownerRole == "superadmin" {
		return true, nil
	}
	for _, id := range appIDs {
		if id == appID {
			return true, nil
		}
	}
	return false, nil
}

// AppExists implements infra.AppValidator: app_id references must point to a real app in this workspace.
func (s *Service) AppExists(ctx context.Context, workspaceID, appID string) (bool, error) {
	if _, err := uuid.Parse(appID); err != nil {
		return false, nil
	}
	exists, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (SELECT 1 FROM apps
		 WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
		workspaceID, appID)
	if err != nil {
		return false, errUnavailable("")
	}
	return exists, nil
}
