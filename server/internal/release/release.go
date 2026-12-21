package release

import (
	"context"
	"errors"
	"sort"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Create starts a release (intent=deploy) or a rollback of a historical release (intent=rollback).
func (s *Service) Create(ctx context.Context, workspaceID, appID string, in CreateInput, actor Actor,
	meta RequestMeta) (Release, error) {
	if s.apps == nil || s.infra == nil {
		return Release{}, errUnavailable("service_not_configured")
	}
	if !isUUID(appID) {
		return Release{}, errInvalid("app_id", "")
	}
	if !isUUID(in.EnvironmentID) {
		return Release{}, errInvalid("environment_id", "")
	}
	actor, err := s.ResolveActor(ctx, workspaceID, actor)
	if err != nil {
		return Release{}, err
	}
	appItem, err := s.apps.Get(ctx, workspaceID, appID)
	if err != nil {
		return Release{}, err
	}
	intent := strings.TrimSpace(in.Intent)
	if intent == "" {
		intent = "deploy"
	}
	switch intent {
	case "deploy":
		return s.createDeploy(ctx, workspaceID, appItem, in, actor, meta)
	case "rollback":
		return s.createRollback(ctx, workspaceID, appID, in, actor, meta)
	default:
		return Release{}, errInvalid("intent", "must_be_deploy_or_rollback")
	}
}

func (s *Service) createDeploy(ctx context.Context, workspaceID string, appItem app.App, in CreateInput, actor Actor,
	meta RequestMeta) (Release, error) {
	appID := appItem.ID
	var config app.ConfigView
	if in.AppConfigVersion <= 0 {
		latest, err := s.apps.GetConfig(ctx, workspaceID, appID, in.EnvironmentID)
		if err != nil {
			var apiErr v1.APIError
			if in.OverrideAppVersion && errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
				saved, saveErr := s.apps.SaveConfig(ctx, workspaceID, appID, in.EnvironmentID, actor.UserID,
					app.ConfigInput{AppVersionID: in.AppVersionID}, meta)
				if saveErr != nil {
					return Release{}, saveErr
				}
				config = saved
			} else {
				return Release{}, err
			}
		} else {
			config = latest
		}
	} else {
		loaded, err := s.apps.GetConfigVersion(ctx, workspaceID, appID, in.EnvironmentID, in.AppConfigVersion)
		if err != nil {
			return Release{}, err
		}
		config = loaded
	}

	if in.AppVersionID != "" {
		if !in.OverrideAppVersion && config.AppVersionID != "" && in.AppVersionID != config.AppVersionID {
			return Release{}, errInvalid("app_version_id", "app_version_mismatch")
		}
		if config.AppVersionID != in.AppVersionID || config.ImageDigest == "" {
			ver, err := s.apps.GetVersion(ctx, workspaceID, appID, in.AppVersionID)
			if err != nil {
				return Release{}, err
			}
			config.AppVersionID = ver.ID
			config.ImageDigest = ver.ImageDigest
			config.ImageRef = ver.ImageRef
		}
	}

	result, err := s.precheckDeploy(ctx, workspaceID, appItem, config, in)
	if err != nil {
		return Release{}, err
	}
	if len(result.reasons) > 0 {
		rel, createErr := s.persistPrecheckFailure(ctx, workspaceID, appID, "deploy", actor, meta, result, "")
		if createErr != nil {
			return Release{}, createErr
		}
		return Release{}, precheckError("deploy", rel, result)
	}
	return s.launch(ctx, workspaceID, appID, "deploy", result.snapshot, actor, meta, in.AcknowledgeScopeChange, in.deployID)
}

// DeployFromAppDeploy bridges a finished build from app_deploys into the multi-cluster release engine.
func (s *Service) DeployFromAppDeploy(ctx context.Context, req app.DeployReleaseRequest) (app.DeployReleaseOutcome, error) {
	replicaChoice := s.deployReplicaChoice(ctx, req.WorkspaceID, req.AppID, req.EnvironmentID)
	rel, err := s.Create(ctx, req.WorkspaceID, req.AppID, CreateInput{
		EnvironmentID:          req.EnvironmentID,
		AppVersionID:           req.AppVersionID,
		Intent:                 "deploy",
		ReplicaChoice:          replicaChoice,
		AcknowledgeScopeChange: true,
		OverrideAppVersion:     true,
		deployID:               req.DeployID,
	}, Actor{
		Kind:  req.ActorKind,
		ID:    req.ActorID,
		RunID: req.ActorRunID,
	}, req.Meta)
	if err != nil {
		outcome := app.DeployReleaseOutcome{
			State: "failed",
			Error: &app.BuildFailure{Stage: "deploying", Code: apiReason(err, "release_failed"), Message: err.Error()},
		}
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			if rid, ok := apiErr.Details["release_id"].(string); ok {
				outcome.ReleaseID = rid
			}
		}
		return outcome, err
	}
	outcome := app.DeployReleaseOutcome{
		ReleaseID: rel.ID,
		State:     rel.State,
	}
	if rel.State != "succeeded" && len(rel.Reasons) > 0 {
		outcome.Error = &app.BuildFailure{
			Stage:   "deploying",
			Code:    rel.Reasons[0].Code,
			Message: rel.Reasons[0].Detail,
		}
	}
	return outcome, nil
}

// deployReplicaChoice selects "config" when the latest saved config changed replicas compared to the effective config.
func (s *Service) deployReplicaChoice(ctx context.Context, workspaceID, appID, environmentID string) string {
	cfg, err := s.apps.GetConfig(ctx, workspaceID, appID, environmentID)
	if err != nil || len(cfg.Effective) == 0 {
		return "config"
	}
	checked := make(map[int]bool, len(cfg.Effective))
	for _, eff := range cfg.Effective {
		if eff.ConfigVersion <= 0 {
			return "config"
		}
		if eff.ConfigVersion < cfg.ConfigVersion && !checked[eff.ConfigVersion] {
			checked[eff.ConfigVersion] = true
			prev, prevErr := s.apps.GetConfigVersion(ctx, workspaceID, appID, environmentID, eff.ConfigVersion)
			if prevErr == nil && prev.Replicas != cfg.Replicas {
				return "config"
			}
		}
	}
	return "baseline"
}

// WouldShrinkEffectiveScope reports whether applying clusterIDs would remove any currently active deployment target.
func (s *Service) WouldShrinkEffectiveScope(ctx context.Context, workspaceID, appID, environmentID string, clusterIDs []string) (bool, []string, error) {
	current, err := s.effectiveTargets(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return false, nil, err
	}
	desired := stringSet(clusterIDs)
	exiting := make([]string, 0)
	for clusterID := range current {
		if !desired[clusterID] {
			exiting = append(exiting, clusterID)
		}
	}
	sort.Strings(exiting)
	return len(exiting) > 0, exiting, nil
}

// ActiveAppVersionID returns the app_version_id currently running in an environment, if any.
func (s *Service) ActiveAppVersionID(ctx context.Context, workspaceID, appID, environmentID string) (string, error) {
	versionID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT coalesce(app_version_id::text, '')
		FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		  AND state <> 'exited' AND app_version_id IS NOT NULL
		ORDER BY updated_at DESC
		LIMIT 1`, workspaceID, appID, environmentID)
	if err == nil && versionID != "" {
		return versionID, nil
	}
	versionID, err = sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT app_version_id::text
		FROM releases
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		  AND state IN ('succeeded', 'partial')
		ORDER BY created_at DESC
		LIMIT 1`, workspaceID, appID, environmentID)
	if sqlkit.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", errUnavailable("")
	}
	return versionID, nil
}

// createRollback builds a new release from a historical release snapshot without re-reading current edits.
func (s *Service) createRollback(ctx context.Context, workspaceID, appID string, in CreateInput, actor Actor,
	meta RequestMeta) (Release, error) {
	releaseID := strings.TrimSpace(in.RollbackOfReleaseID)
	if !isUUID(releaseID) {
		return Release{}, errInvalid("rollback_of_release_id", "required")
	}
	if in.HealthReceiptID != "" {
		if !isUUID(in.HealthReceiptID) {
			return Release{}, errInvalid("health_receipt_id", "invalid_uuid")
		}
		candidate, err := s.rollbackCandidate(ctx, workspaceID, appID, in.EnvironmentID, in.HealthReceiptID)
		if err != nil {
			return Release{}, err
		}
		if candidate != releaseID {
			return Release{}, errConflict("stale_receipt", nil)
		}
	}
	source, err := s.loadRelease(ctx, workspaceID, appID, releaseID)
	if err != nil {
		return Release{}, err
	}
	if source.EnvironmentID != in.EnvironmentID {
		return Release{}, errInvalid("environment_id", "release_environment_mismatch")
	}
	if source.State != "succeeded" && source.State != "partial" {
		return Release{}, errConflict("release_not_rollbackable", map[string]any{
			"state": source.State, "detail": "只能以已完成或部分成功的发布作为回滚目标",
		})
	}
	snapshot := source.Snapshot
	snapshot.DatabaseNotice = "回滚只恢复镜像与运行配置，不逆转数据库迁移、持久数据或第三方副作用（DP-07）"
	result, err := s.precheckRollback(ctx, workspaceID, appID, in.EnvironmentID, snapshot, in)
	if err != nil {
		return Release{}, err
	}
	if len(result.reasons) > 0 {
		rel, createErr := s.persistPrecheckFailure(ctx, workspaceID, appID, "rollback", actor, meta, result, source.ID)
		if createErr != nil {
			return Release{}, createErr
		}
		return Release{}, blockingError("rollback", rel, result)
	}
	return s.launchWithSource(ctx, workspaceID, appID, "rollback", result.snapshot, actor, meta,
		in.AcknowledgeScopeChange, source.ID, "", "", in.HealthReceiptID)
}

// effectiveTargets returns the currently active (non-exited) target cluster set.
func (s *Service) effectiveTargets(ctx context.Context, workspaceID, appID, environmentID string) (map[string]bool, error) {
	items, err := s.infra.ListDeploymentTargets(ctx, workspaceID, environmentID)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, item := range items {
		if item.AppID != appID || item.State == "exited" {
			continue
		}
		out[item.ClusterID] = true
	}
	return out, nil
}

// replicaBaselines returns the confirmed replica baseline per cluster.
func (s *Service) replicaBaselines(ctx context.Context, workspaceID, appID, environmentID string) (map[string]int, error) {
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT cluster_id::text, replicas FROM app_env_replica_baselines
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
		func(row sqlkit.Scanner) (string, int, error) {
			var clusterID string
			var replicas int
			err := row.Scan(&clusterID, &replicas)
			return clusterID, replicas, err
		}, workspaceID, appID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// clusterEndpointReasons batch-validates cluster API servers and credentials, returning an empty string for usable clusters.
func (s *Service) clusterEndpointReasons(ctx context.Context, workspaceID string, clusterIDs []string) map[string]string {
	reasons := make(map[string]string, len(clusterIDs))
	validIDs := uniqueUUIDs(clusterIDs)
	if len(validIDs) == 0 {
		for _, id := range clusterIDs {
			reasons[id] = "target_not_found"
		}
		return reasons
	}
	found, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT id::text, api_server, credential_secret_id, detached_at::text, destroyed_at::text
		FROM clusters
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		func(row sqlkit.Scanner) (string, string, error) {
			var id, apiServer string
			var credentialID, detached, destroyed *string
			if err := row.Scan(&id, &apiServer, &credentialID, &detached, &destroyed); err != nil {
				return "", "", err
			}
			switch {
			case detached != nil:
				return id, "cluster_detached", nil
			case destroyed != nil:
				return id, "cluster_destroyed", nil
			case strings.TrimSpace(apiServer) == "" || credentialID == nil:
				return id, "cluster_credential_missing", nil
			default:
				return id, "", nil
			}
		}, workspaceID, validIDs)
	if err != nil {
		for _, id := range clusterIDs {
			reasons[id] = "unavailable"
		}
		return reasons
	}
	for _, id := range clusterIDs {
		canon, ok := sqlkit.CanonicalUUID(id)
		if !ok {
			reasons[id] = "target_not_found"
			continue
		}
		reason, ok := found[canon]
		if !ok {
			reasons[id] = "target_not_found"
			continue
		}
		reasons[id] = reason
	}
	return reasons
}
