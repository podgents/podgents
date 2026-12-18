package app

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func acquireConfigLock(ctx context.Context, tx pgx.Tx, appID, environmentID string) error {
	if _, err := tx.Exec(ctx, `
		SELECT pg_advisory_xact_lock(hashtextextended($1 || ':' || $2, 0))`,
		appID, environmentID); err != nil {
		return errUnavailable("")
	}
	return nil
}

// insertConfigVersionTx writes one immutable config snapshot, its audit entry, and the deploy intent.
func (s *Service) insertConfigVersionTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID,
	actorUserID string, configVersion int, item ConfigView, intent *DeployIntent, meta RequestMeta) (string, error) {
	envJSON, err := json.Marshal(item.Env)
	if err != nil {
		return "", errInvalid("env", "invalid")
	}
	secretJSON, err := json.Marshal(item.Secrets)
	if err != nil {
		return "", errInvalid("secrets", "invalid")
	}
	resourcesJSON, err := json.Marshal(item.Resources)
	if err != nil {
		return "", errInvalid("resources", "invalid")
	}
	healthJSON, err := json.Marshal(item.HealthCheck)
	if err != nil {
		return "", errInvalid("health_check", "invalid")
	}
	summaryJSON, err := json.Marshal(item.ChangeSummary)
	if err != nil {
		return "", errInvalid("change_summary", "invalid")
	}
	originJSON, err := json.Marshal(item.Origin)
	if err != nil {
		return "", errInvalid("origin", "invalid")
	}
	var intentJSON []byte
	if intent != nil {
		if intentJSON, err = json.Marshal(intent); err != nil {
			return "", errInvalid("deploy_intent", "invalid")
		}
	}
	topologyJSON, err := json.Marshal(storedTopology{
		Ports: item.Ports, Cluster: item.Cluster, Volumes: item.Volumes,
		Components: item.Components, ServiceLinks: item.ServiceLinks,
	})
	if err != nil {
		return "", errInvalid("topology", "invalid")
	}
	workloadKind := firstNonEmptyStr(item.WorkloadKind, WorkloadKindDeployment)
	configID, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO app_env_configs (workspace_id, app_id, environment_id, config_version, app_version_id,
		                             service_port, command, args, pre_deploy_command, resources, replicas, health_check,
		                             workload_kind, topology, env,
		                             secret_refs, cluster_ids, deploy_intent, change_summary, origin, saved_by)
		VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		RETURNING id::text`,
		workspaceID, appID, environmentID, configVersion, item.AppVersionID, item.ServicePort,
		item.Command, item.Args, item.PreDeployCommand, resourcesJSON, item.Replicas, healthJSON,
		workloadKind, topologyJSON, envJSON, secretJSON,
		item.ClusterIDs, intentJSON, summaryJSON, originJSON, actorUserID)
	if err != nil {
		return "", errUnavailable("")
	}
	action := "app.config.saved"
	if item.Origin.Kind == "sync" {
		action = "app.config.synced"
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: action, TargetKind: "app_env_config", TargetID: configID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"app_id": appID, "environment_id": environmentID, "config_version": configVersion,
			"app_version_id": item.AppVersionID, "deploy_now": intent != nil,
			"secret_keys": secretKeyList(item.Secrets), "cluster_ids": item.ClusterIDs,
			"origin": item.Origin,
		},
	}); err != nil {
		return "", errUnavailable("")
	}
	return configID, nil
}

func (s *Service) latestConfig(ctx context.Context, workspaceID, appID, environmentID string) (*ConfigView, error) {
	return s.latestConfigFrom(ctx, s.pool, workspaceID, appID, environmentID)
}

func (s *Service) latestConfigFrom(ctx context.Context, q sqlkit.Querier, workspaceID, appID, environmentID string) (*ConfigView, error) {
	version, err := sqlkit.QueryScalar[int](ctx, q, `
		SELECT config_version FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		ORDER BY config_version DESC LIMIT 1`, workspaceID, appID, environmentID)
	if sqlkit.IsNotFound(err) {
		return nil, errConfigMissing
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	return s.loadConfigVersion(ctx, q, workspaceID, appID, environmentID, version)
}

// GetConfig returns the latest config version and its effective state; not_found when never saved.
func (s *Service) GetConfig(ctx context.Context, workspaceID, appID, environmentID string) (ConfigView, error) {
	version, err := sqlkit.QueryScalar[int](ctx, s.pool, `
		SELECT config_version FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		ORDER BY config_version DESC LIMIT 1`, workspaceID, appID, environmentID)
	if sqlkit.IsNotFound(err) {
		return ConfigView{}, errNotFound("config_not_saved")
	}
	if err != nil {
		return ConfigView{}, errUnavailable("")
	}
	return s.GetConfigVersion(ctx, workspaceID, appID, environmentID, version)
}

// GetConfigVersion returns the given config version; used for history comparison and rollback display.
func (s *Service) GetConfigVersion(ctx context.Context, workspaceID, appID, environmentID string, version int) (ConfigView, error) {
	item, err := s.loadConfigVersion(ctx, s.pool, workspaceID, appID, environmentID, version)
	if err != nil {
		return ConfigView{}, err
	}
	item.UnavailableSecrets = s.AllSecretRefsAvailable(ctx, workspaceID, appID, environmentID, item.Secrets, item.Components)
	scope, err := s.scopes.GetScope(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return ConfigView{}, err
	}
	item.Scope = scope
	effective, err := s.effectiveConfigs(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return ConfigView{}, err
	}
	item.Effective = effective
	item.Pending = isPending(item.ConfigVersion, item.ClusterIDs, effective)
	return *item, nil
}

func (s *Service) loadConfigVersion(ctx context.Context, q sqlkit.Querier, workspaceID, appID, environmentID string, version int) (*ConfigView, error) {
	if version <= 0 {
		return nil, errInvalid("config_version", "must_be_positive")
	}
	var item ConfigView
	var envJSON, secretJSON, resourcesJSON, healthJSON, topologyJSON, intentJSON, summaryJSON, originJSON []byte
	var clusterIDs []string
	err := q.QueryRow(ctx, `
		SELECT c.id, c.app_id, c.environment_id, c.config_version, coalesce(c.app_version_id::text, ''),
		       coalesce(v.image_digest, ''), coalesce(v.image_ref, ''), c.service_port, c.command, c.args,
		       c.pre_deploy_command, c.resources,
		       c.replicas, c.health_check, c.workload_kind, c.topology, c.env, c.secret_refs, c.cluster_ids, c.deploy_intent,
		       c.change_summary, c.origin, c.saved_by, c.created_at
		FROM app_env_configs c LEFT JOIN app_versions v ON v.id = c.app_version_id
		WHERE c.workspace_id = $1 AND c.app_id = $2 AND c.environment_id = $3 AND c.config_version = $4`,
		workspaceID, appID, environmentID, version).Scan(&item.ID, &item.AppID, &item.EnvironmentID,
		&item.ConfigVersion, &item.AppVersionID, &item.ImageDigest, &item.ImageRef, &item.ServicePort,
		&item.Command, &item.Args, &item.PreDeployCommand, &resourcesJSON, &item.Replicas, &healthJSON,
		&item.WorkloadKind, &topologyJSON, &envJSON, &secretJSON,
		&clusterIDs, &intentJSON, &summaryJSON, &originJSON, &item.SavedBy, &item.SavedAt)
	if sqlkit.IsNotFound(err) {
		return nil, errNotFound("config_version_not_found")
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	item.SavedAt = item.SavedAt.UTC()
	item.Command = nonNilSlice(item.Command)
	item.Args = nonNilSlice(item.Args)
	item.PreDeployCommand = nonNilSlice(item.PreDeployCommand)
	item.Env = map[string]string{}
	if len(envJSON) > 0 && json.Unmarshal(envJSON, &item.Env) != nil {
		return nil, errUnavailable("invalid_stored_env")
	}
	item.Secrets = []SecretRef{}
	if len(secretJSON) > 0 && json.Unmarshal(secretJSON, &item.Secrets) != nil {
		return nil, errUnavailable("invalid_stored_secrets")
	}
	if len(resourcesJSON) > 0 && json.Unmarshal(resourcesJSON, &item.Resources) != nil {
		return nil, errUnavailable("invalid_stored_resources")
	}
	if len(healthJSON) > 0 && json.Unmarshal(healthJSON, &item.HealthCheck) != nil {
		return nil, errUnavailable("invalid_stored_health_check")
	}
	if item.WorkloadKind == "" {
		item.WorkloadKind = WorkloadKindDeployment
	}
	var topo storedTopology
	if len(topologyJSON) > 0 && json.Unmarshal(topologyJSON, &topo) != nil {
		return nil, errUnavailable("invalid_stored_topology")
	}
	item.Ports = nonNilSlice(topo.Ports)
	item.Cluster = normalizeStoredCluster(item.WorkloadKind, topo.Cluster)
	item.Volumes = nonNilSlice(topo.Volumes)
	item.Components = nonNilComponents(topo.Components)
	item.ServiceLinks = nonNilSlice(topo.ServiceLinks)
	item.ClusterIDs = nonNilSlice(clusterIDs)
	if len(intentJSON) > 0 {
		var intent DeployIntent
		if json.Unmarshal(intentJSON, &intent) == nil {
			item.DeployIntent = &intent
		}
	}
	if len(summaryJSON) > 0 && json.Unmarshal(summaryJSON, &item.ChangeSummary) != nil {
		return nil, errUnavailable("invalid_stored_change_summary")
	}
	if len(originJSON) > 0 && json.Unmarshal(originJSON, &item.Origin) != nil {
		return nil, errUnavailable("invalid_stored_origin")
	}
	if item.Origin.Kind == "" {
		item.Origin.Kind = "save"
	}
	return &item, nil
}

func (s *Service) effectiveConfigs(ctx context.Context, workspaceID, appID, environmentID string) ([]EffectiveConfig, error) {
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, cluster_id::text, coalesce(config_version, 0),
		       coalesce(app_version_id::text, ''), coalesce(last_release_id::text, '')
		FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND state <> 'exited'
		ORDER BY cluster_id`, func(row sqlkit.Scanner) (EffectiveConfig, error) {
		var item EffectiveConfig
		err := row.Scan(&item.TargetID, &item.ClusterID, &item.ConfigVersion, &item.AppVersionID, &item.ReleaseID)
		return item, err
	}, workspaceID, appID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

func (s *Service) effectiveConfigsByEnvs(ctx context.Context, workspaceID, appID string, environmentIDs []string) (map[string][]EffectiveConfig, error) {
	ids := sqlkit.UniqueNonEmpty(environmentIDs)
	if len(ids) == 0 {
		return map[string][]EffectiveConfig{}, nil
	}
	out, err := sqlkit.QueryGrouped(ctx, s.pool, `
		SELECT environment_id::text, id::text, cluster_id::text, coalesce(config_version, 0),
		       coalesce(app_version_id::text, ''), coalesce(last_release_id::text, '')
		FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = ANY($3::uuid[]) AND state <> 'exited'
		ORDER BY environment_id, cluster_id`, func(row sqlkit.Scanner) (string, EffectiveConfig, error) {
		var envID string
		var item EffectiveConfig
		err := row.Scan(&envID, &item.TargetID, &item.ClusterID, &item.ConfigVersion, &item.AppVersionID, &item.ReleaseID)
		return envID, item, err
	}, workspaceID, appID, ids)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// ListConfigVersions returns config history in descending order. before=0 starts from the latest version.
func (s *Service) ListConfigVersions(ctx context.Context, workspaceID, appID, environmentID string, before, limit int) ([]ConfigVersionSummary, error) {
	limit = sqlkit.ClampLimit(limit, 50, listWindowMax)
	out, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT config_version, environment_id::text, coalesce(app_version_id::text, ''), deploy_intent IS NOT NULL,
		       change_summary, origin, saved_by, created_at
		FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		  AND ($4 = 0 OR config_version < $4)
		ORDER BY config_version DESC LIMIT $5`, func(row sqlkit.Scanner) (ConfigVersionSummary, error) {
		var item ConfigVersionSummary
		var summaryJSON, originJSON []byte
		if err := row.Scan(&item.ConfigVersion, &item.EnvironmentID, &item.AppVersionID, &item.DeployIntent,
			&summaryJSON, &originJSON, &item.SavedBy, &item.SavedAt); err != nil {
			return ConfigVersionSummary{}, errUnavailable("")
		}
		item.SavedAt = item.SavedAt.UTC()
		if len(summaryJSON) > 0 && json.Unmarshal(summaryJSON, &item.ChangeSummary) != nil {
			return ConfigVersionSummary{}, errUnavailable("invalid_stored_change_summary")
		}
		if len(originJSON) > 0 && json.Unmarshal(originJSON, &item.Origin) != nil {
			return ConfigVersionSummary{}, errUnavailable("invalid_stored_origin")
		}
		if item.Origin.Kind == "" {
			item.Origin.Kind = "save"
		}
		return item, nil
	}, workspaceID, appID, environmentID, before, limit)
	if err != nil {
		return nil, dbOrAPI(err)
	}
	return out, nil
}

// MarkDeployIntentReleased marks a "save and deploy" intent as consumed by the actual release.
func (s *Service) MarkDeployIntentReleased(ctx context.Context, workspaceID, appID, environmentID string,
	configVersion int, releaseID string) error {
	intentJSON, err := sqlkit.QueryScalar[[]byte](ctx, s.pool, `
		SELECT deploy_intent FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND config_version = $4`,
		workspaceID, appID, environmentID, configVersion)
	if sqlkit.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return errUnavailable("")
	}
	if len(intentJSON) == 0 || string(intentJSON) == "null" {
		return nil
	}
	var intent DeployIntent
	if err := json.Unmarshal(intentJSON, &intent); err != nil {
		return errUnavailable("deploy_intent_corrupted")
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_env_configs
		SET deploy_intent = jsonb_set(jsonb_set(deploy_intent, '{status}', '"released"'),
		                              '{release_id}', to_jsonb($5::text))
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND config_version = $4
		  AND deploy_intent IS NOT NULL`,
		workspaceID, appID, environmentID, configVersion, releaseID); err != nil {
		return errUnavailable("")
	}
	return nil
}
