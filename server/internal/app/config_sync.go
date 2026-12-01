package app

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/infra"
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

var configSyncSections = map[string]bool{
	"runtime": true,
	"env":     true,
	"secrets": true,
	"image":   true,
}

// SyncConfig previews or applies a copy from a source environment version to the target environment.
// It never changes the source, never copies the deploy scope and never creates a release.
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
	var releaseInFlight bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM releases
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
			  AND state IN ('created', 'deploying')
		)`, workspaceID, appID, targetEnvironmentID).Scan(&releaseInFlight); err != nil {
		return ConfigSyncPlan{}, errUnavailable("")
	}
	if in.ExpectedTargetConfigVersion != targetVersion {
		return ConfigSyncPlan{}, errPrecondition(targetVersion, in.ExpectedTargetConfigVersion)
	}
	scope, err := s.scopes.GetScope(ctx, workspaceID, appID, targetEnvironmentID)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	clusterIDs := scopeClusterIDs(scope)
	candidate, err := buildSyncCandidate(app, source, previous, clusterIDs, sections)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	change, diff := DiffConfigs(previous, &candidate)
	diff.Secrets.Unavailable = s.AllSecretRefsAvailable(ctx, workspaceID, candidate.Secrets, candidate.Components)
	candidate.ChangeSummary = change
	candidate.Origin = ConfigOrigin{Kind: "sync", SourceEnvironmentID: sourceEnvironmentID,
		SourceConfigVersion: source.ConfigVersion}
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
	if sections["secrets"] {
		missing := s.AllSecretRefsAvailable(ctx, workspaceID, source.Secrets, source.Components)
		if len(missing) > 0 {
			plan.Blockers = append(plan.Blockers, ConfigSyncIssue{Code: "secret_ref_unavailable", Keys: missing})
		}
	}
	if in.DryRun || !plan.Changed {
		return plan, nil
	}
	if len(plan.Blockers) > 0 {
		return plan, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "sync_blocked", "blockers": plan.Blockers,
		})
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ConfigSyncPlan{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := acquireConfigLock(ctx, tx, appID, targetEnvironmentID); err != nil {
		return ConfigSyncPlan{}, err
	}
	actualPrevious, err := s.latestConfigFrom(ctx, tx, workspaceID, appID, targetEnvironmentID)
	if err != nil && !errors.Is(err, errConfigMissing) {
		return ConfigSyncPlan{}, err
	}
	if errors.Is(err, errConfigMissing) {
		actualPrevious = nil
	}
	actualVersion := 0
	if actualPrevious != nil {
		actualVersion = actualPrevious.ConfigVersion
	}
	if actualVersion != targetVersion {
		return ConfigSyncPlan{}, errPrecondition(actualVersion, targetVersion)
	}
	// Re-read the target scope after taking the app-environment lock so the snapshot cannot lag a concurrent scope save.
	scope, err = s.scopes.GetScope(ctx, workspaceID, appID, targetEnvironmentID)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	candidate.ClusterIDs = scopeClusterIDs(scope)
	change, diff = DiffConfigs(actualPrevious, &candidate)
	candidate.ChangeSummary = change
	candidate.Origin = ConfigOrigin{Kind: "sync", SourceEnvironmentID: sourceEnvironmentID,
		SourceConfigVersion: source.ConfigVersion}
	plan.Changes = diff
	plan.ChangeSummary = change
	plan.TargetClusterIDs = candidate.ClusterIDs
	plan.Changed = actualPrevious == nil || !configChangeEmpty(change)
	if !plan.Changed {
		return plan, nil
	}
	if sections["secrets"] {
		if missing := s.secretRefsAvailable(ctx, tx, workspaceID, AllSecretRefs(candidate.Secrets, candidate.Components)); len(missing) > 0 {
			return ConfigSyncPlan{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "secret_ref_unavailable", "keys": missing,
			})
		}
	}
	configID, err := s.insertConfigVersionTx(ctx, tx, workspaceID, appID, targetEnvironmentID, actorUserID,
		actualVersion+1, candidate, nil, meta)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ConfigSyncPlan{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppConfigSaved,
		Subject:     v1.Subject{AppID: appID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: configID},
		Payload: mustPayload(v1.AppConfigSavedPayload{
			EnvironmentID: targetEnvironmentID, ConfigVersion: int64(actualVersion + 1),
			AppVersionID: candidate.AppVersionID, DeployIntent: false, Pending: true,
		}),
	})
	saved, err := s.GetConfig(ctx, workspaceID, appID, targetEnvironmentID)
	if err != nil {
		return ConfigSyncPlan{}, err
	}
	plan.Config = &saved
	plan.TargetConfigVersion = actualVersion
	return plan, nil
}

func sortedSections(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for _, value := range []string{"runtime", "env", "secrets", "image"} {
		if values[value] {
			out = append(out, value)
		}
	}
	return out
}

func normalizeSyncSections(values []string) (map[string]bool, error) {
	if len(values) == 0 {
		values = []string{"runtime", "env"}
	}
	out := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !configSyncSections[value] {
			return nil, errInvalid("sections", "unknown_section")
		}
		out[value] = true
	}
	if len(out) == 0 {
		return nil, errInvalid("sections", "required")
	}
	return out, nil
}

func (s *Service) syncSourceConfig(ctx context.Context, workspaceID, appID, environmentID string, version int) (ConfigView, error) {
	if version > 0 {
		return s.GetConfigVersion(ctx, workspaceID, appID, environmentID, version)
	}
	return s.GetConfig(ctx, workspaceID, appID, environmentID)
}

func buildSyncCandidate(app App, source ConfigView, previous *ConfigView, scopeClusterIDs []string,
	sections map[string]bool) (ConfigView, error) {
	candidate := ConfigView{
		AppID: app.ID, EnvironmentID: source.EnvironmentID,
		ServicePort: app.ServicePort, Replicas: 1, Command: []string{}, Args: []string{},
		WorkloadKind: firstNonEmptyStr(app.WorkloadKind, WorkloadKindDeployment),
		Ports:        []ServicePort{}, Cluster: normalizeStoredCluster(app.WorkloadKind, ClusterTopology{}),
		Volumes: []VolumeClaim{}, Components: []ComponentConfig{}, ServiceLinks: []ServiceLink{},
		Env: map[string]string{}, Secrets: []SecretRef{}, ClusterIDs: append([]string{}, scopeClusterIDs...),
	}
	if previous != nil {
		candidate = *previous
		candidate.ID = ""
		candidate.Env = cloneStringMap(previous.Env)
		candidate.Secrets = append([]SecretRef{}, previous.Secrets...)
		candidate.Ports = append([]ServicePort{}, previous.Ports...)
		candidate.Volumes = append([]VolumeClaim{}, previous.Volumes...)
		candidate.Components = append([]ComponentConfig{}, previous.Components...)
		candidate.ServiceLinks = append([]ServiceLink{}, previous.ServiceLinks...)
		candidate.ClusterIDs = append([]string{}, scopeClusterIDs...)
		candidate.DeployIntent = nil
		candidate.Effective = nil
		candidate.Pending = false
	}
	if sections["runtime"] {
		candidate.ServicePort = source.ServicePort
		candidate.Command = append([]string{}, source.Command...)
		candidate.Args = append([]string{}, source.Args...)
		candidate.PreDeployCommand = append([]string{}, source.PreDeployCommand...)
		candidate.Resources = source.Resources
		candidate.Replicas = source.Replicas
		candidate.HealthCheck = source.HealthCheck
		candidate.WorkloadKind = source.WorkloadKind
		candidate.Ports = append([]ServicePort{}, source.Ports...)
		candidate.Cluster = source.Cluster
		candidate.Volumes = append([]VolumeClaim{}, source.Volumes...)
		prevCompSecrets := map[string][]SecretRef{}
		if previous != nil {
			for _, comp := range previous.Components {
				prevCompSecrets[comp.Name] = append([]SecretRef{}, comp.Secrets...)
			}
		}
		syncedComps := make([]ComponentConfig, 0, len(source.Components))
		for _, comp := range source.Components {
			copied := comp
			copied.Secrets = append([]SecretRef{}, prevCompSecrets[comp.Name]...)
			syncedComps = append(syncedComps, copied)
		}
		candidate.Components = syncedComps
		candidate.ServiceLinks = append([]ServiceLink{}, source.ServiceLinks...)
	}
	if sections["env"] {
		candidate.Env = cloneStringMap(source.Env)
	}
	if sections["secrets"] {
		candidate.Secrets = append([]SecretRef{}, source.Secrets...)
		// Component secrets sync independently of component runtime fields, so a secrets-only sync still follows the source.
		sourceSecrets := make(map[string][]SecretRef, len(source.Components))
		for _, comp := range source.Components {
			sourceSecrets[comp.Name] = comp.Secrets
		}
		syncedComps := make([]ComponentConfig, len(candidate.Components))
		for i, comp := range candidate.Components {
			copied := comp
			if refs, ok := sourceSecrets[comp.Name]; ok {
				copied.Secrets = append([]SecretRef{}, refs...)
			}
			syncedComps[i] = copied
		}
		candidate.Components = syncedComps
	}
	if sections["image"] || candidate.AppVersionID == "" {
		candidate.AppVersionID = source.AppVersionID
		candidate.ImageDigest = source.ImageDigest
		candidate.ImageRef = source.ImageRef
	}
	return candidate, nil
}

func syncWarnings(environment infra.Environment, previous *ConfigView, source ConfigView,
	sections map[string]bool, releaseInFlight bool) []ConfigSyncIssue {
	out := make([]ConfigSyncIssue, 0)
	if len(environment.ClusterIDs) == 0 {
		out = append(out, ConfigSyncIssue{Code: "target_no_clusters"})
	}
	if previous != nil && previous.Pending {
		out = append(out, ConfigSyncIssue{Code: "target_config_pending"})
	}
	if releaseInFlight {
		out = append(out, ConfigSyncIssue{Code: "target_release_in_flight"})
	}
	if !sections["secrets"] && (len(source.Secrets) > 0 || hasComponentSecrets(source.Components)) {
		out = append(out, ConfigSyncIssue{Code: "secrets_kept_target"})
	}
	if !sections["image"] && previous != nil && previous.AppVersionID != source.AppVersionID {
		out = append(out, ConfigSyncIssue{Code: "image_kept_target"})
	}
	return out
}

func scopeClusterIDs(scope infra.ScopeView) []string {
	if scope.Pending != nil {
		return append([]string{}, scope.Pending.ClusterIDs...)
	}
	if len(scope.ClusterIDs) > 0 {
		return append([]string{}, scope.ClusterIDs...)
	}
	return []string{}
}

func cloneStringMap(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func configChangeEmpty(change ConfigChange) bool {
	return !change.Initial && !change.Image && len(change.Runtime) == 0 &&
		len(change.Env.Added) == 0 && len(change.Env.Changed) == 0 && len(change.Env.Removed) == 0 &&
		len(change.Secrets.Added) == 0 && len(change.Secrets.Changed) == 0 && len(change.Secrets.Removed) == 0 &&
		len(change.Scope.Added) == 0 && len(change.Scope.Removed) == 0
}

func hasComponentSecrets(components []ComponentConfig) bool {
	for _, comp := range components {
		if len(comp.Secrets) > 0 {
			return true
		}
	}
	return false
}

func (s *Service) requireEnvironment(ctx context.Context, workspaceID, environmentID string) error {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM environments WHERE workspace_id = $1 AND id = $2)`,
		workspaceID, environmentID).Scan(&exists)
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
	var namespace string
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, description, version, created_at, updated_at
		FROM environments WHERE workspace_id = $1 AND id = $2`,
		workspaceID, environmentID).Scan(&item.ID, &item.Name, &item.Description, &item.Version,
		&item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return infra.Environment{}, errNotFound("environment_not_found")
	}
	if err != nil {
		return infra.Environment{}, errUnavailable("")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT cluster_id::text, namespace FROM environment_clusters
		WHERE workspace_id = $1 AND environment_id = $2 AND state = 'active'
		ORDER BY created_at`, workspaceID, environmentID)
	if err != nil {
		return infra.Environment{}, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var clusterID string
		if err := rows.Scan(&clusterID, &namespace); err != nil {
			return infra.Environment{}, errUnavailable("")
		}
		item.ClusterIDs = append(item.ClusterIDs, clusterID)
	}
	if err := rows.Err(); err != nil {
		return infra.Environment{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}
