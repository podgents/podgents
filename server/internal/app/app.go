package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Create makes an app: validates owner, projects, and source, then writes the app, project links, and creator grant.
func (s *Service) Create(ctx context.Context, workspaceID, actorUserID string, in CreateInput, meta RequestMeta) (App, error) {
	name, err := normalizeAppName(in.Name)
	if err != nil {
		return App{}, err
	}
	description, err := normalizeDescription(in.Description)
	if err != nil {
		return App{}, err
	}
	if in.OwnerID == "" {
		in.OwnerID = actorUserID
	}
	if _, err := uuid.Parse(in.OwnerID); err != nil {
		return App{}, errInvalid("owner_id", "invalid_uuid")
	}
	if in.ServicePort == 0 {
		in.ServicePort = 8080
	}
	if err := validatePort(in.ServicePort); err != nil {
		return App{}, err
	}
	serviceName, err := normalizeServiceName("service_name", in.ServiceName)
	if err != nil {
		return App{}, err
	}
	workloadKind, err := normalizeWorkloadKind("workload_kind", in.WorkloadKind)
	if err != nil {
		return App{}, err
	}
	projectIDs, err := normalizeProjectIDs(in.ProjectIDs)
	if err != nil {
		return App{}, err
	}
	source := strings.TrimSpace(in.Source)
	trunkBranch := strings.TrimSpace(in.TrunkBranch)
	switch source {
	case "git":
		if in.Git != nil && trunkBranch != "" && strings.TrimSpace(in.Git.Branch) == "" {
			in.Git.Branch = trunkBranch
		}
		if err := validateGitSource(in.Git); err != nil {
			return App{}, err
		}
		if trunkBranch == "" {
			trunkBranch = firstNonEmptyStr(in.Git.Branch, "main")
		}
		if len(trunkBranch) > 255 {
			return App{}, errInvalid("trunk_branch", "too_long")
		}
	case "image":
		trunkBranch = ""
		if err := validateImageSource(in.Image); err != nil {
			return App{}, err
		}
	default:
		return App{}, errInvalid("source", "must_be_git_or_image")
	}

	appID := s.newID()
	if err := s.runTx(ctx, func(tx pgx.Tx) error {
		if err := requireMemberTx(ctx, tx, workspaceID, in.OwnerID); err != nil {
			return err
		}
		if err := requireManageableProjectsTx(ctx, tx, workspaceID, actorUserID, projectIDs, nil); err != nil {
			return err
		}
		connectionID, err := s.validateConnectionsTx(ctx, tx, workspaceID, source, in.Git, in.Image)
		if err != nil {
			return err
		}
		sourceConfig, err := json.Marshal(sourceConfigFor(source, in.Git, in.Image))
		if err != nil {
			return errInvalid("source", "invalid")
		}
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindApp, in.Avatar)
		if err != nil {
			return err
		}
		resolvedServiceName, err := resolveAutoServiceNameTx(ctx, tx, workspaceID, name, appID, serviceName)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO apps (id, workspace_id, name, description, owner_id, source, trunk_branch, service_port,
			                  service_name, workload_kind, source_connection_id, source_config, avatar, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,'')::uuid,$12,$13,$14)`,
			appID, workspaceID, name, description, in.OwnerID, source, trunkBranch, in.ServicePort,
			resolvedServiceName, workloadKind, connectionID, sourceConfig, avatarValue.String(), actorUserID); err != nil {
			return mapAppWriteConflict(err)
		}
		if err := syncProjectLinksTx(ctx, tx, workspaceID, appID, actorUserID, projectIDs, nil); err != nil {
			return err
		}
		// Members creating an app automatically get a grant for it; duplicate appends are skipped.
		if _, err := tx.Exec(ctx, `
			UPDATE workspace_members
			SET app_ids = array_append(app_ids, $3::text), version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
			  AND NOT (app_ids @> ARRAY[$3::text])`,
			workspaceID, actorUserID, appID); err != nil {
			return errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
			Action: "app.created", TargetKind: "app", TargetID: appID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"source": source, "owner_id": in.OwnerID, "project_ids": projectIDs},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return App{}, err
	}
	if s.onAppCreated != nil {
		_ = s.onAppCreated(ctx, workspaceID, "app", appID, name, actorUserID)
	}
	return s.Get(ctx, workspaceID, appID)
}

// Update modifies app metadata and source; existing versions keep their original commit/digest and build args.
func (s *Service) Update(ctx context.Context, workspaceID, appID, actorUserID string, in UpdateInput,
	ifMatch *int, meta RequestMeta) (App, error) {
	if err := s.runTx(ctx, func(tx pgx.Tx) error {
		return s.updateAppTx(ctx, tx, workspaceID, appID, actorUserID, in, ifMatch, meta)
	}); err != nil {
		return App{}, err
	}
	return s.Get(ctx, workspaceID, appID)
}

func (s *Service) updateAppTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, actorUserID string,
	in UpdateInput, ifMatch *int, meta RequestMeta) error {
	current, err := s.loadForUpdate(ctx, tx, workspaceID, appID)
	if err != nil {
		return err
	}
	if ifMatch != nil && *ifMatch != current.Version {
		return errPrecondition(current.Version, *ifMatch)
	}
	if in.Name != nil {
		if current.Name, err = normalizeAppName(*in.Name); err != nil {
			return err
		}
	}
	if in.Description != nil {
		if current.Description, err = normalizeDescription(*in.Description); err != nil {
			return err
		}
	}
	if in.OwnerID != nil {
		if _, err := uuid.Parse(*in.OwnerID); err != nil {
			return errInvalid("owner_id", "invalid_uuid")
		}
		if err := requireMemberTx(ctx, tx, workspaceID, *in.OwnerID); err != nil {
			return err
		}
		current.OwnerID = *in.OwnerID
	}
	if in.ServicePort != nil {
		if err := validatePort(*in.ServicePort); err != nil {
			return err
		}
		current.ServicePort = *in.ServicePort
	}
	if in.ServiceName != nil {
		serviceName, err := normalizeServiceName("service_name", *in.ServiceName)
		if err != nil {
			return err
		}
		if serviceName == "" {
			serviceName = DeriveServiceName(current.Name, current.ID)
		}
		current.ServiceName = serviceName
	}
	if in.WorkloadKind != nil {
		if current.WorkloadKind, err = normalizeWorkloadKind("workload_kind", *in.WorkloadKind); err != nil {
			return err
		}
	}
	if in.ServiceName != nil {
		if err := s.validateServiceNameChange(ctx, tx, workspaceID, appID, current.ServiceName); err != nil {
			return err
		}
	}
	if in.Avatar != nil {
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindApp, *in.Avatar)
		if err != nil {
			return err
		}
		current.Avatar = avatarValue.String()
	}
	source, trunkBranch, git, image, err := resolveUpdatedSource(current, in)
	if err != nil {
		return err
	}
	connectionID, err := s.validateConnectionsTx(ctx, tx, workspaceID, source, git, image)
	if err != nil {
		return err
	}
	sourceConfig, err := json.Marshal(sourceConfigFor(source, git, image))
	if err != nil {
		return errInvalid("source", "invalid")
	}
	var addedProjects, removedProjects []string
	if in.ProjectIDs != nil {
		projectIDs, err := normalizeProjectIDs(*in.ProjectIDs)
		if err != nil {
			return err
		}
		addedProjects, removedProjects = diffStringSets(current.ProjectIDs, projectIDs)
		if err := requireManageableProjectsTx(ctx, tx, workspaceID, actorUserID, addedProjects, removedProjects); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE apps
		SET name = $3, description = $4, owner_id = $5, source = $6, trunk_branch = $7, service_port = $8,
		    service_name = $9, workload_kind = $10,
		    source_connection_id = NULLIF($11,'')::uuid, source_config = $12, avatar = $13,
		    version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, appID, current.Name, current.Description, current.OwnerID, source, trunkBranch,
		current.ServicePort, current.ServiceName, current.WorkloadKind, connectionID, sourceConfig, current.Avatar); err != nil {
		return mapAppWriteConflict(err)
	}
	if in.ProjectIDs != nil {
		if err := syncProjectLinksTx(ctx, tx, workspaceID, appID, actorUserID, addedProjects, removedProjects); err != nil {
			return err
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.updated", TargetKind: "app", TargetID: appID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"source": source},
	}); err != nil {
		return errUnavailable("")
	}
	return nil
}

func resolveAutoServiceNameTx(ctx context.Context, tx pgx.Tx, workspaceID, name, appID, serviceName string) (string, error) {
	if serviceName != "" {
		return serviceName, nil
	}
	derived := DeriveServiceName(name, appID)
	taken, err := sqlkit.QueryScalar[bool](ctx, tx, `
		SELECT EXISTS (
			SELECT 1 FROM apps
			WHERE workspace_id = $1 AND service_name = $2 AND deleted_at IS NULL
		)`, workspaceID, derived)
	if err != nil {
		return "", errUnavailable("")
	}
	if !taken {
		return derived, nil
	}
	suffix := strings.ReplaceAll(appID, "-", "")
	if len(suffix) > 6 {
		suffix = suffix[:6]
	}
	prefix := derived
	if len(prefix) > 63-1-len(suffix) {
		prefix = strings.TrimRight(prefix[:63-1-len(suffix)], "-")
	}
	return prefix + "-" + suffix, nil
}

func mapAppWriteConflict(err error) error {
	if sqlkit.IsUniqueViolation(err, "apps_workspace_service_name") {
		return errConflict("service_name_exists")
	}
	if sqlkit.IsUniqueViolation(err) {
		return errConflict("app_name_exists")
	}
	return errUnavailable("")
}

func syncProjectLinksTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, actorUserID string, added, removed []string) error {
	if len(removed) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM project_apps
			WHERE workspace_id = $1 AND app_id = $2 AND project_id = ANY($3::uuid[])`,
			workspaceID, appID, removed); err != nil {
			return errUnavailable("")
		}
	}
	if len(added) > 0 {
		var batch pgx.Batch
		for _, projectID := range added {
			batch.Queue(`
				INSERT INTO project_apps (workspace_id, project_id, app_id, linked_by)
				VALUES ($1,$2,$3,$4)
				ON CONFLICT (project_id, app_id) DO UPDATE SET linked_by = EXCLUDED.linked_by, linked_at = now()`,
				workspaceID, projectID, appID, actorUserID)
		}
		if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
			return errUnavailable("")
		}
	}
	return nil
}

func requireMemberTx(ctx context.Context, tx pgx.Tx, workspaceID, userID string) error {
	exists, err := sqlkit.QueryScalar[bool](ctx, tx, `
		SELECT EXISTS (SELECT 1 FROM workspace_members
		 WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
		workspaceID, userID)
	if err != nil {
		return errUnavailable("")
	}
	if !exists {
		return errInvalid("owner_id", "not_workspace_member")
	}
	return nil
}

// requireManageableProjectsTx verifies that the actor can link/unlink all changed projects in one batched lookup.
func requireManageableProjectsTx(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string, addedIDs, removedIDs []string) error {
	if len(addedIDs) == 0 && len(removedIDs) == 0 {
		return nil
	}
	role, err := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT role FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, actorUserID)
	if sqlkit.IsNotFound(err) {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	if err != nil {
		return errUnavailable("")
	}
	isAdmin := role == "admin" || role == "superadmin"

	allIDs := sqlkit.UniqueNonEmpty(append(append([]string{}, addedIDs...), removedIDs...))
	type projectMeta struct {
		createdBy string
		archived  bool
	}
	projects, err := sqlkit.QueryMap(ctx, tx, `
		SELECT id::text, created_by::text, (archived_at IS NOT NULL) FROM projects
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND deleted_at IS NULL`,
		func(s sqlkit.Scanner) (string, projectMeta, error) {
			var id string
			var meta projectMeta
			err := s.Scan(&id, &meta.createdBy, &meta.archived)
			return id, meta, err
		}, workspaceID, allIDs)
	if err != nil {
		return errUnavailable("")
	}
	for _, projectID := range addedIDs {
		meta, ok := projects[projectID]
		if !ok {
			return errInvalid("project_ids", "project_not_found")
		}
		if meta.archived {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived", "project_id": projectID})
		}
		if !isAdmin && meta.createdBy != actorUserID {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager", "project_id": projectID})
		}
	}
	for _, projectID := range removedIDs {
		meta, ok := projects[projectID]
		if !ok {
			continue
		}
		if meta.archived {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived", "project_id": projectID})
		}
		if !isAdmin && meta.createdBy != actorUserID {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager", "project_id": projectID})
		}
	}
	return nil
}
