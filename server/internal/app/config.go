package app

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

var errConfigMissing = errors.New("config not saved")

// SaveConfig saves a new config version. Saving alone does not change runtime; deploy_now only records a deploy intent.
func (s *Service) SaveConfig(ctx context.Context, workspaceID, appID, environmentID, actorUserID string,
	in ConfigInput, meta RequestMeta) (ConfigView, error) {
	app, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return ConfigView{}, err
	}
	if _, err := uuid.Parse(environmentID); err != nil {
		return ConfigView{}, errInvalid("environment_id", "invalid_uuid")
	}
	if err := s.requireEnvironment(ctx, workspaceID, environmentID); err != nil {
		return ConfigView{}, err
	}

	type saveOutcome struct {
		configID      string
		configVersion int
		appVersionID  string
	}
	outcome, err := runTxValue(ctx, s, func(tx pgx.Tx) (saveOutcome, error) {
		return s.saveConfigTx(ctx, tx, workspaceID, app, environmentID, actorUserID, in, meta)
	})
	if err != nil {
		return ConfigView{}, err
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppConfigSaved,
		Subject:     v1.Subject{AppID: appID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: outcome.configID},
		Payload: mustPayload(v1.AppConfigSavedPayload{
			EnvironmentID: environmentID, ConfigVersion: int64(outcome.configVersion),
			AppVersionID: outcome.appVersionID, DeployIntent: in.DeployNow, Pending: true,
		}),
	})
	return s.GetConfig(ctx, workspaceID, appID, environmentID)
}

func (s *Service) saveConfigTx(ctx context.Context, tx pgx.Tx, workspaceID string, app App,
	environmentID, actorUserID string, in ConfigInput, meta RequestMeta) (struct {
	configID      string
	configVersion int
	appVersionID  string
}, error) {
	var out struct {
		configID      string
		configVersion int
		appVersionID  string
	}
	appID := app.ID
	if err := acquireConfigLock(ctx, tx, appID, environmentID); err != nil {
		return out, err
	}
	previous, err := s.latestConfigFrom(ctx, tx, workspaceID, appID, environmentID)
	if err != nil && !errors.Is(err, errConfigMissing) {
		return out, err
	}
	if errors.Is(err, errConfigMissing) {
		previous = nil
	}
	latestVersion := 0
	if previous != nil {
		latestVersion = previous.ConfigVersion
	}
	if in.Origin.ConfigVersion != latestVersion {
		return out, errPrecondition(latestVersion, in.Origin.ConfigVersion)
	}
	origin := ConfigOrigin{Kind: "save"}
	if in.RestoreFromConfigVersion > 0 {
		if in.RestoreFromConfigVersion > latestVersion || latestVersion == 0 {
			return out, errInvalid("restore_from_config_version", "unknown_version")
		}
		if _, err := s.loadConfigVersion(ctx, tx, workspaceID, appID, environmentID, in.RestoreFromConfigVersion); err != nil {
			return out, err
		}
		origin = ConfigOrigin{Kind: "restore", SourceConfigVersion: in.RestoreFromConfigVersion}
	}

	candidate, err := s.buildSavedCandidateTx(ctx, tx, workspaceID, app, environmentID, actorUserID, previous, in, meta)
	if err != nil {
		return out, err
	}
	summary, _ := DiffConfigs(previous, &candidate)
	candidate.ChangeSummary = summary
	candidate.Origin = origin

	var intent *DeployIntent
	if in.DeployNow {
		if len(candidate.ClusterIDs) == 0 {
			return out, errInvalid("cluster_ids", "deploy_requires_target")
		}
		allSecrets := AllSecretRefs(candidate.Secrets, candidate.Components)
		intent = &DeployIntent{
			Requested: true, Status: "pending_release", RequestedAt: s.now(), RequestedBy: actorUserID,
			AppVersionID: candidate.AppVersionID, ConfigVersion: latestVersion + 1,
			ClusterIDs: sortedCopy(candidate.ClusterIDs), SecretRefs: secretRefList(allSecrets),
		}
		intent.SnapshotDigest = SnapshotDigest(appID, environmentID, candidate.AppVersionID, latestVersion+1,
			candidate.ImageDigest, allSecrets, candidate.ClusterIDs)
	}
	configID, err := s.insertConfigVersionTx(ctx, tx, workspaceID, appID, environmentID, actorUserID,
		latestVersion+1, candidate, intent, meta)
	if err != nil {
		return out, err
	}
	out.configID = configID
	out.configVersion = latestVersion + 1
	out.appVersionID = candidate.AppVersionID
	return out, nil
}

func (s *Service) buildSavedCandidateTx(ctx context.Context, tx pgx.Tx, workspaceID string, app App,
	environmentID, actorUserID string, previous *ConfigView, in ConfigInput, meta RequestMeta) (ConfigView, error) {
	appID := app.ID
	appVersionID := strings.TrimSpace(in.AppVersionID)
	if appVersionID == "" && previous != nil {
		appVersionID = previous.AppVersionID
	}
	var versionDigest, versionRef string
	if appVersionID != "" {
		err := tx.QueryRow(ctx, `
			SELECT image_digest, image_ref FROM app_versions
			WHERE workspace_id = $1 AND app_id = $2 AND id = $3`,
			workspaceID, appID, appVersionID).Scan(&versionDigest, &versionRef)
		if sqlkit.IsNotFound(err) {
			return ConfigView{}, errInvalid("app_version_id", "app_version_not_found")
		}
		if err != nil {
			return ConfigView{}, errUnavailable("")
		}
	} else if in.DeployNow {
		return ConfigView{}, errInvalid("app_version_id", "required")
	}

	c := baseConfigCandidate(app, environmentID, previous)
	c.AppVersionID, c.ImageDigest, c.ImageRef = appVersionID, versionDigest, versionRef

	var err error
	if in.ServicePort != nil {
		if err := validatePort(*in.ServicePort); err != nil {
			return ConfigView{}, err
		}
		c.ServicePort = *in.ServicePort
	}
	if in.Replicas != nil {
		if *in.Replicas < 0 || *in.Replicas > maxReplicas {
			return ConfigView{}, errInvalid("replicas", "out_of_range")
		}
		c.Replicas = *in.Replicas
	}
	if in.Command != nil {
		if c.Command, err = validateCommand("command", *in.Command); err != nil {
			return ConfigView{}, err
		}
	}
	if in.Args != nil {
		if c.Args, err = validateCommand("args", *in.Args); err != nil {
			return ConfigView{}, err
		}
	}
	if in.PreDeployCommand != nil {
		if c.PreDeployCommand, err = validateCommand("pre_deploy_command", *in.PreDeployCommand); err != nil {
			return ConfigView{}, err
		}
	}
	if in.Resources != nil {
		if err := validateResources(*in.Resources); err != nil {
			return ConfigView{}, err
		}
		c.Resources = *in.Resources
	}
	if in.HealthCheck != nil {
		if c.HealthCheck, err = normalizeHealthCheck("health_check", *in.HealthCheck); err != nil {
			return ConfigView{}, err
		}
	}
	if in.WorkloadKind != nil {
		if c.WorkloadKind, err = normalizeWorkloadKind("workload_kind", *in.WorkloadKind); err != nil {
			return ConfigView{}, err
		}
	}
	if in.Ports != nil {
		c.Ports = *in.Ports
	}
	if c.Ports, err = validateServicePorts("ports", c.Ports); err != nil {
		return ConfigView{}, err
	}
	if in.Cluster != nil {
		c.Cluster = *in.Cluster
	}
	if c.Cluster, err = validateClusterTopology("cluster", c.WorkloadKind, c.Cluster); err != nil {
		return ConfigView{}, err
	}
	if err := validateClusterRuntimeConstraints("cluster", c.Cluster, c.Resources, c.Replicas); err != nil {
		return ConfigView{}, err
	}
	if in.Volumes != nil {
		c.Volumes = *in.Volumes
	}
	if c.Volumes, err = validateVolumes("volumes", c.WorkloadKind, c.Volumes); err != nil {
		return ConfigView{}, err
	}
	if previous != nil {
		if err := validateVolumeChanges("volumes", previous.Volumes, c.Volumes); err != nil {
			return ConfigView{}, err
		}
	}
	if in.Components != nil {
		c.Components = *in.Components
	}
	if c.Components, err = validateComponents(c.Components); err != nil {
		return ConfigView{}, err
	}
	previousComponents := map[string]ComponentConfig{}
	if previous != nil {
		for _, item := range previous.Components {
			previousComponents[item.Name] = item
		}
		for _, item := range c.Components {
			if old, exists := previousComponents[item.Name]; exists {
				if err := validateVolumeChanges("components.volumes", old.Volumes, item.Volumes); err != nil {
					return ConfigView{}, err
				}
			}
		}
	}
	if in.Components != nil {
		connIDs := make([]string, 0, len(c.Components))
		for _, comp := range c.Components {
			if comp.RegistryConnectionID != "" {
				connIDs = append(connIDs, comp.RegistryConnectionID)
			}
		}
		if err := validateConnectionsBatchTx(ctx, tx, workspaceID, "components.registry_connection_id", connIDs, "registry"); err != nil {
			return ConfigView{}, err
		}
		for idx := range c.Components {
			comp := &c.Components[idx]
			var prevPtr *ComponentConfig
			if old, exists := previousComponents[comp.Name]; exists {
				prevPtr = &old
			}
			resolvedSecrets, err := s.resolveComponentSecrets(ctx, tx, workspaceID, appID, environmentID, *comp, prevPtr)
			if err != nil {
				return ConfigView{}, err
			}
			comp.Secrets, comp.SecretOps = resolvedSecrets, nil
		}
	}
	serviceName := firstNonEmptyStr(app.ServiceName, DeriveServiceName(app.Name, appID))
	if err := s.serviceNameConflicts(ctx, tx, workspaceID, appID, environmentID,
		serviceName, c.WorkloadKind, c.Cluster, c.Components); err != nil {
		return ConfigView{}, err
	}
	if in.ServiceLinks != nil {
		c.ServiceLinks = *in.ServiceLinks
	}
	if c.ServiceLinks, err = s.validateServiceLinks(ctx, tx, workspaceID, appID, c.ServiceLinks); err != nil {
		return ConfigView{}, err
	}
	if err := applyEnvOperations(c.Env, in.Env); err != nil {
		return ConfigView{}, err
	}
	if c.Secrets, err = s.applySecretOperations(ctx, tx, workspaceID, appID, environmentID, c.Secrets, in.Secrets); err != nil {
		return ConfigView{}, err
	}
	if s.scopes == nil {
		return ConfigView{}, errUnavailable("scope_directory_unavailable")
	}
	var scope infra.ScopeView
	if in.ClusterIDs != nil {
		scope, err = s.scopes.SaveScopeTx(ctx, tx, workspaceID, appID, environmentID, actorUserID,
			infra.ScopeInput{Mode: in.ScopeMode, ClusterIDs: *in.ClusterIDs}, meta)
	} else {
		scope, err = s.scopes.GetScopeTx(ctx, tx, workspaceID, appID, environmentID)
	}
	if err != nil {
		return ConfigView{}, err
	}
	if ids := scopeClusterIDs(scope); len(ids) > 0 {
		c.ClusterIDs = ids
	}
	return c, nil
}

func baseConfigCandidate(app App, environmentID string, previous *ConfigView) ConfigView {
	if previous != nil {
		return ConfigView{
			AppID: app.ID, EnvironmentID: environmentID,
			ServicePort: previous.ServicePort, Replicas: previous.Replicas,
			Command: previous.Command, Args: previous.Args, PreDeployCommand: previous.PreDeployCommand,
			Resources: previous.Resources, HealthCheck: previous.HealthCheck,
			WorkloadKind: firstNonEmptyStr(previous.WorkloadKind, app.WorkloadKind, WorkloadKindDeployment),
			Ports:        append([]ServicePort{}, previous.Ports...),
			Cluster:      previous.Cluster,
			Volumes:      append([]VolumeClaim{}, previous.Volumes...),
			Components:   append([]ComponentConfig{}, previous.Components...),
			ServiceLinks: append([]ServiceLink{}, previous.ServiceLinks...),
			Env:          cloneStringMap(previous.Env),
			Secrets:      previous.Secrets,
			ClusterIDs:   previous.ClusterIDs,
		}
	}
	return ConfigView{
		AppID: app.ID, EnvironmentID: environmentID,
		ServicePort: app.ServicePort, Replicas: 1,
		Command: []string{}, Args: []string{}, PreDeployCommand: []string{},
		WorkloadKind: firstNonEmptyStr(app.WorkloadKind, WorkloadKindDeployment),
		Ports:        []ServicePort{},
		Cluster:      ClusterTopology{PodAntiAffinity: AntiAffinityNone, PodManagementPolicy: PodManagementOrderedReady},
		Volumes:      []VolumeClaim{}, Components: []ComponentConfig{}, ServiceLinks: []ServiceLink{},
		Env: map[string]string{}, Secrets: []SecretRef{}, ClusterIDs: []string{},
	}
}
