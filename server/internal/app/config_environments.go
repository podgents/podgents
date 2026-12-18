package app

import (
	"context"
	"time"
)

// AppEnvironmentSummary is the per-environment state shown by the app environment switcher.
type AppEnvironmentSummary struct {
	EnvironmentID    string     `json:"environment_id"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	ClusterCount     int        `json:"cluster_count"`
	ConfigVersion    int        `json:"config_version"`
	ConfigPending    bool       `json:"config_pending"`
	ConfigSavedAt    *time.Time `json:"config_saved_at,omitempty"`
	LastReleaseState string     `json:"last_release_state,omitempty"`
	LastReleaseAt    *time.Time `json:"last_release_at,omitempty"`
}

// ListAppEnvironments returns every workspace environment with the app's latest config and release state.
func (s *Service) ListAppEnvironments(ctx context.Context, workspaceID, appID string) ([]AppEnvironmentSummary, error) {
	if _, err := s.Get(ctx, workspaceID, appID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.name, e.description,
		       (SELECT count(*) FROM environment_clusters ec
		        WHERE ec.workspace_id = e.workspace_id AND ec.environment_id = e.id AND ec.state = 'active'),
		       c.config_version, c.cluster_ids, c.created_at,
		       r.state, r.created_at
		FROM environments e
		LEFT JOIN LATERAL (
			SELECT config_version, cluster_ids, created_at
			FROM app_env_configs
			WHERE workspace_id = e.workspace_id AND app_id = $2 AND environment_id = e.id
			ORDER BY config_version DESC LIMIT 1
		) c ON true
		LEFT JOIN LATERAL (
			SELECT state, created_at
			FROM releases
			WHERE workspace_id = e.workspace_id AND app_id = $2 AND environment_id = e.id
			ORDER BY created_at DESC LIMIT 1
		) r ON true
		WHERE e.workspace_id = $1
		ORDER BY e.created_at`, workspaceID, appID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()

	type pendingRow struct {
		index         int
		configVersion int
		clusterIDs    []string
	}
	out := make([]AppEnvironmentSummary, 0)
	pendingChecks := make([]pendingRow, 0)
	envIDs := make([]string, 0)
	for rows.Next() {
		var item AppEnvironmentSummary
		var configVersion *int
		var clusterIDs []string
		var configSavedAt, releaseAt *time.Time
		var releaseState *string
		if err := rows.Scan(&item.EnvironmentID, &item.Name, &item.Description, &item.ClusterCount,
			&configVersion, &clusterIDs, &configSavedAt, &releaseState, &releaseAt); err != nil {
			return nil, errUnavailable("")
		}
		if configVersion != nil {
			item.ConfigVersion = *configVersion
			pendingChecks = append(pendingChecks, pendingRow{
				index:         len(out),
				configVersion: *configVersion,
				clusterIDs:    clusterIDs,
			})
			envIDs = append(envIDs, item.EnvironmentID)
			item.ConfigSavedAt = utcPtr(configSavedAt)
		}
		if releaseState != nil {
			item.LastReleaseState = *releaseState
		}
		item.LastReleaseAt = utcPtr(releaseAt)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	rows.Close()

	if len(pendingChecks) > 0 {
		effectiveByEnv, err := s.effectiveConfigsByEnvs(ctx, workspaceID, appID, envIDs)
		if err != nil {
			return nil, err
		}
		for _, check := range pendingChecks {
			out[check.index].ConfigPending = isPending(check.configVersion, check.clusterIDs, effectiveByEnv[out[check.index].EnvironmentID])
		}
	}
	return out, nil
}
