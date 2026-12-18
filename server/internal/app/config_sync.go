package app

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ConfigSyncInput copies selected sections from one environment version to another.
type ConfigSyncInput struct {
	SourceEnvironmentID         string   `json:"source_environment_id"`
	SourceConfigVersion         int      `json:"source_config_version"`
	ExpectedTargetConfigVersion int      `json:"expected_target_config_version"`
	Sections                    []string `json:"sections"`
	DryRun                      bool     `json:"dry_run"`
}

// ConfigSyncIssue is a stable warning or blocker code for the sync preview.
type ConfigSyncIssue struct {
	Code string   `json:"code"`
	Keys []string `json:"keys,omitempty"`
}

// ConfigSyncPlan is the preview or result of a cross-environment config sync.
type ConfigSyncPlan struct {
	SourceEnvironmentID string            `json:"source_environment_id"`
	SourceConfigVersion int               `json:"source_config_version"`
	TargetEnvironmentID string            `json:"target_environment_id"`
	TargetConfigVersion int               `json:"target_config_version"`
	TargetClusterIDs    []string          `json:"target_cluster_ids"`
	Sections            []string          `json:"sections"`
	Changed             bool              `json:"changed"`
	Changes             ConfigDiff        `json:"changes"`
	ChangeSummary       ConfigChange      `json:"change_summary"`
	Warnings            []ConfigSyncIssue `json:"warnings"`
	Blockers            []ConfigSyncIssue `json:"blockers"`
	Config              *ConfigView       `json:"config,omitempty"`
}

// SyncConfig previews or applies a copy from a source environment version to the target environment.
// It never changes the source, never copies the deploy scope, and never creates a release.
func (s *Service) SyncConfig(ctx context.Context, workspaceID, appID, targetEnvironmentID, actorUserID string,
	in ConfigSyncInput, meta RequestMeta) (ConfigSyncPlan, error) {
	app, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	sourceEnvironmentID := strings.TrimSpace(in.SourceEnvironmentID)
	if _, err := uuid.Parse(sourceEnvironmentID); err != nil {
		return ConfigSyncPlan{}, errInvalid("source_environment_id", "invalid_uuid")
	}
	if sourceEnvironmentID == targetEnvironmentID {
		return ConfigSyncPlan{}, errInvalid("source_environment_id", "must_differ_from_target")
	}
	if _, err := uuid.Parse(targetEnvironmentID); err != nil {
		return ConfigSyncPlan{}, errInvalid("environment_id", "invalid_uuid")
	}
	sections, err := normalizeSyncSections(in.Sections)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	if err := s.requireEnvironment(ctx, workspaceID, sourceEnvironmentID); err != nil {
		return ConfigSyncPlan{}, err
	}
	targetEnvironment, err := s.getEnvironment(ctx, workspaceID, targetEnvironmentID)
	if err != nil {
		return ConfigSyncPlan{}, err
	}

	source, err := s.syncSourceConfig(ctx, workspaceID, appID, sourceEnvironmentID, in.SourceConfigVersion)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	previous, err := s.latestConfig(ctx, workspaceID, appID, targetEnvironmentID)
	if err != nil && !errors.Is(err, errConfigMissing) {
		return ConfigSyncPlan{}, err
	}
	if errors.Is(err, errConfigMissing) {
		previous = nil
	}
	targetVersion := 0
	if previous != nil {
		targetVersion = previous.ConfigVersion
		effective, err := s.effectiveConfigs(ctx, workspaceID, appID, targetEnvironmentID)
		if err != nil {
			return ConfigSyncPlan{}, err
		}
		previous.Pending = isPending(previous.ConfigVersion, previous.ClusterIDs, effective)
	}
	releaseInFlight, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (
			SELECT 1 FROM releases
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
			  AND state IN ('created', 'deploying')
		)`, workspaceID, appID, targetEnvironmentID)
	if err != nil {
		return ConfigSyncPlan{}, errUnavailable("")
	}
	if in.ExpectedTargetConfigVersion != targetVersion {
		return ConfigSyncPlan{}, errPrecondition(targetVersion, in.ExpectedTargetConfigVersion)
	}
	scope, err := s.scopes.GetScope(ctx, workspaceID, appID, targetEnvironmentID)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	candidate, err := buildSyncCandidate(app, source, previous, scopeClusterIDs(scope), sections)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	candidate.EnvironmentID = targetEnvironmentID
	if sections["runtime"] {
		if err := s.validateSyncRuntime(ctx, s.pool, workspaceID, app, targetEnvironmentID, previous, &candidate); err != nil {
			return ConfigSyncPlan{}, err
		}
	}
	change, diff := DiffConfigs(previous, &candidate)
	fromSource, fromTarget := partitionSyncedSecretRefs(source, candidate, sections["secrets"])
	missingFromSource := s.secretRefsAvailable(ctx, s.pool, workspaceID, appID, sourceEnvironmentID, fromSource)
	missingFromTarget := s.secretRefsAvailable(ctx, s.pool, workspaceID, appID, targetEnvironmentID, fromTarget)
	diff.Secrets.Unavailable = mergeSortedKeys(missingFromSource, missingFromTarget)
	plan := ConfigSyncPlan{
		SourceEnvironmentID: sourceEnvironmentID,
		SourceConfigVersion: source.ConfigVersion,
		TargetEnvironmentID: targetEnvironmentID,
		TargetConfigVersion: targetVersion,
		TargetClusterIDs:    candidate.ClusterIDs,
		Sections:            sortedSections(sections),
		Changed:             previous == nil || !configChangeEmpty(change),
		Changes:             diff,
		ChangeSummary:       change,
		Warnings:            syncWarnings(targetEnvironment, previous, source, sections, releaseInFlight),
		Blockers:            []ConfigSyncIssue{},
	}
	if sections["secrets"] && len(missingFromSource) > 0 {
		plan.Blockers = append(plan.Blockers, ConfigSyncIssue{Code: "secret_ref_unavailable", Keys: missingFromSource})
	}
	if in.DryRun || !plan.Changed {
		return plan, nil
	}
	if len(plan.Blockers) > 0 {
		return plan, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "sync_blocked", "blockers": plan.Blockers,
		})
	}

	var configID, appVersionID string
	var newVersion int
	if err := s.runTx(ctx, func(tx pgx.Tx) error {
		if err := acquireConfigLock(ctx, tx, appID, targetEnvironmentID); err != nil {
			return err
		}
		actualPrevious, err := s.latestConfigFrom(ctx, tx, workspaceID, appID, targetEnvironmentID)
		if err != nil && !errors.Is(err, errConfigMissing) {
			return err
		}
		if errors.Is(err, errConfigMissing) {
			actualPrevious = nil
		}
		actualVersion := 0
		if actualPrevious != nil {
			actualVersion = actualPrevious.ConfigVersion
		}
		if actualVersion != targetVersion {
			return errPrecondition(actualVersion, targetVersion)
		}
		// Re-read the target scope after taking the lock so the snapshot cannot lag a concurrent scope save.
		lockedScope, err := s.scopes.GetScopeTx(ctx, tx, workspaceID, appID, targetEnvironmentID)
		if err != nil {
			return err
		}
		lockedCandidate, err := buildSyncCandidate(app, source, actualPrevious, scopeClusterIDs(lockedScope), sections)
		if err != nil {
			return err
		}
		lockedCandidate.EnvironmentID = targetEnvironmentID
		if sections["runtime"] {
			if err := s.validateSyncRuntime(ctx, tx, workspaceID, app, targetEnvironmentID, actualPrevious, &lockedCandidate); err != nil {
				return err
			}
		}
		change, diff = DiffConfigs(actualPrevious, &lockedCandidate)
		plan.Changes, plan.ChangeSummary = diff, change
		plan.TargetClusterIDs = lockedCandidate.ClusterIDs
		plan.Changed = actualPrevious == nil || !configChangeEmpty(change)
		if !plan.Changed {
			return nil
		}
		if sections["secrets"] {
			if err := s.resealSyncedSecretsTx(ctx, tx, workspaceID, appID, sourceEnvironmentID, targetEnvironmentID,
				source, actualPrevious, &lockedCandidate); err != nil {
				return err
			}
			change, diff = DiffConfigs(actualPrevious, &lockedCandidate)
			plan.Changes, plan.ChangeSummary = diff, change
		}
		lockedCandidate.ChangeSummary = change
		lockedCandidate.Origin = ConfigOrigin{
			Kind: "sync", SourceEnvironmentID: sourceEnvironmentID, SourceConfigVersion: source.ConfigVersion,
		}
		newVersion = actualVersion + 1
		appVersionID = lockedCandidate.AppVersionID
		configID, err = s.insertConfigVersionTx(ctx, tx, workspaceID, appID, targetEnvironmentID, actorUserID,
			newVersion, lockedCandidate, nil, meta)
		return err
	}); err != nil {
		return ConfigSyncPlan{}, err
	}
	if !plan.Changed {
		return plan, nil
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppConfigSaved,
		Subject:     v1.Subject{AppID: appID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: configID},
		Payload: mustPayload(v1.AppConfigSavedPayload{
			EnvironmentID: targetEnvironmentID, ConfigVersion: int64(newVersion),
			AppVersionID: appVersionID, DeployIntent: false, Pending: true,
		}),
	})
	saved, err := s.GetConfig(ctx, workspaceID, appID, targetEnvironmentID)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	plan.Config = &saved
	plan.TargetConfigVersion = saved.ConfigVersion
	return plan, nil
}

// validateSyncRuntime enforces topology, volume immutability, service name, service link,
// and registry connection checks when runtime fields are copied across environments.
func (s *Service) validateSyncRuntime(ctx context.Context, q sqlkit.Querier, workspaceID string, app App,
	targetEnvironmentID string, previous *ConfigView, candidate *ConfigView) error {
	var err error
	if candidate.Ports, err = validateServicePorts("ports", candidate.Ports); err != nil {
		return err
	}
	if candidate.Cluster, err = validateClusterTopology("cluster", candidate.WorkloadKind, candidate.Cluster); err != nil {
		return err
	}
	if err := validateClusterRuntimeConstraints("cluster", candidate.Cluster, candidate.Resources, candidate.Replicas); err != nil {
		return err
	}
	if candidate.Volumes, err = validateVolumes("volumes", candidate.WorkloadKind, candidate.Volumes); err != nil {
		return err
	}
	if previous != nil {
		if err := validateVolumeChanges("volumes", previous.Volumes, candidate.Volumes); err != nil {
			return err
		}
	}
	components, err := validateComponents(candidate.Components)
	if err != nil {
		return err
	}
	previousComponents := map[string]ComponentConfig{}
	if previous != nil {
		for _, item := range previous.Components {
			previousComponents[item.Name] = item
		}
	}
	connIDs := make([]string, 0, len(components))
	for _, item := range components {
		if old, exists := previousComponents[item.Name]; exists {
			if err := validateVolumeChanges("components.volumes", old.Volumes, item.Volumes); err != nil {
				return err
			}
		}
		if item.RegistryConnectionID != "" {
			connIDs = append(connIDs, item.RegistryConnectionID)
		}
	}
	if err := validateConnectionsBatchTx(ctx, q, workspaceID, "components.registry_connection_id", connIDs, "registry"); err != nil {
		return err
	}
	candidate.Components = components
	serviceName := firstNonEmptyStr(app.ServiceName, DeriveServiceName(app.Name, app.ID))
	if err := s.serviceNameConflicts(ctx, q, workspaceID, app.ID, targetEnvironmentID,
		serviceName, candidate.WorkloadKind, candidate.Cluster, candidate.Components); err != nil {
		return err
	}
	if candidate.ServiceLinks, err = s.validateServiceLinks(ctx, q, workspaceID, app.ID, candidate.ServiceLinks); err != nil {
		return err
	}
	return nil
}

// resealSyncedSecretsTx decrypts source-owned secrets and stores fresh target-scoped secret rows.
func (s *Service) resealSyncedSecretsTx(ctx context.Context, tx pgx.Tx, workspaceID, appID,
	sourceEnvironmentID, targetEnvironmentID string, source ConfigView, previous *ConfigView, candidate *ConfigView) error {
	fromSource, _ := partitionSyncedSecretRefs(source, *candidate, true)
	if missing := s.secretRefsAvailable(ctx, tx, workspaceID, appID, sourceEnvironmentID, fromSource); len(missing) > 0 {
		return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "secret_ref_unavailable", "keys": missing,
		})
	}
	prevPrimary := map[string]SecretRef{}
	prevComps := map[string]map[string]SecretRef{}
	if previous != nil {
		prevPrimary = secretRefMap(previous.Secrets)
		for _, comp := range previous.Components {
			prevComps[comp.Name] = secretRefMap(comp.Secrets)
		}
	}
	resealGroup := func(refs []SecretRef, prevMap map[string]SecretRef) ([]SecretRef, error) {
		values, err := s.secretValuesFrom(ctx, tx, workspaceID, appID, sourceEnvironmentID, refs)
		if err != nil {
			return nil, err
		}
		out := make([]SecretRef, 0, len(refs))
		for _, ref := range refs {
			version := 1
			if prev, ok := prevMap[ref.Key]; ok {
				version = prev.SecretVersion + 1
			}
			secretID, err := s.storeEnvSecret(ctx, tx, workspaceID, appID, targetEnvironmentID, ref.Key, values[ref.Key], version)
			if err != nil {
				return nil, err
			}
			out = append(out, SecretRef{Key: ref.Key, SecretID: secretID, SecretVersion: version})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
		return out, nil
	}
	var err error
	if candidate.Secrets, err = resealGroup(candidate.Secrets, prevPrimary); err != nil {
		return err
	}
	sourceComps := make(map[string]bool, len(source.Components))
	for _, comp := range source.Components {
		sourceComps[comp.Name] = true
	}
	for i := range candidate.Components {
		comp := &candidate.Components[i]
		if !sourceComps[comp.Name] {
			continue
		}
		if comp.Secrets, err = resealGroup(comp.Secrets, prevComps[comp.Name]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) syncSourceConfig(ctx context.Context, workspaceID, appID, environmentID string, version int) (ConfigView, error) {
	if version > 0 {
		return s.GetConfigVersion(ctx, workspaceID, appID, environmentID, version)
	}
	return s.GetConfig(ctx, workspaceID, appID, environmentID)
}

func (s *Service) requireEnvironment(ctx context.Context, workspaceID, environmentID string) error {
	exists, err := sqlkit.QueryScalar[bool](ctx, s.pool,
		`SELECT EXISTS (SELECT 1 FROM environments WHERE workspace_id = $1 AND id = $2)`,
		workspaceID, environmentID)
	if err != nil {
		return errUnavailable("")
	}
	if !exists {
		return errNotFound("environment_not_found")
	}
	return nil
}

func (s *Service) getEnvironment(ctx context.Context, workspaceID, environmentID string) (infra.Environment, error) {
	var item infra.Environment
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, description, version, created_at, updated_at
		FROM environments WHERE workspace_id = $1 AND id = $2`,
		workspaceID, environmentID).Scan(&item.ID, &item.Name, &item.Description, &item.Version,
		&item.CreatedAt, &item.UpdatedAt)
	if sqlkit.IsNotFound(err) {
		return infra.Environment{}, errNotFound("environment_not_found")
	}
	if err != nil {
		return infra.Environment{}, errUnavailable("")
	}
	clusterIDs, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT cluster_id::text FROM environment_clusters
		WHERE workspace_id = $1 AND environment_id = $2 AND state = 'active'
		ORDER BY created_at`, workspaceID, environmentID)
	if err != nil {
		return infra.Environment{}, errUnavailable("")
	}
	item.ClusterIDs = clusterIDs
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}
