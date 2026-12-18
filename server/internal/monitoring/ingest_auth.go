package monitoring

import (
	"context"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func errTargetSpoofing() error {
	return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
}

// AuthorizeMachineSamples verifies every pushed metric sample belongs to the authenticated machine
// or an enabled monitoring config dispatched to it, and rewrites target/executor labels authoritatively.
func (s *Service) AuthorizeMachineSamples(ctx context.Context, workspaceID, machineID string, samples []IngestSample) ([]IngestSample, error) {
	if len(samples) == 0 {
		return nil, nil
	}
	machineHostID, _ := sqlkit.QueryScalar[string](ctx, s.pool,
		`SELECT coalesce(host_id, '') FROM machines WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID)

	var (
		configsLoaded             bool
		configsByID               map[string]v1.CollectorPluginConfig
		onlineMachines            []string
		machineClusters           map[string]bool
		clusterHasRegisteredNodes map[string]bool
		clusterOnlineMachines     map[string]map[string]bool
	)
	loadConfigs := func() error {
		if configsLoaded {
			return nil
		}
		onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines = s.loadDispatchTopology(ctx, workspaceID, machineID)
		var err error
		configsByID, err = sqlkit.QueryMap(ctx, s.pool, `
			SELECT id::text, scope_kind, coalesce(scope_id::text, ''), plugin
			FROM monitoring_configs
			WHERE workspace_id = $1 AND enabled = true`, func(r sqlkit.Scanner) (string, v1.CollectorPluginConfig, error) {
			var cfg v1.CollectorPluginConfig
			if err := r.Scan(&cfg.ID, &cfg.ScopeKind, &cfg.ScopeID, &cfg.Plugin); err != nil {
				return "", v1.CollectorPluginConfig{}, err
			}
			return cfg.ID, cfg, nil
		}, workspaceID)
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		configsLoaded = true
		return nil
	}

	isOwnMachineID := func(id string) bool {
		if id == "" || id == machineID {
			return true
		}
		return machineHostID != "" && id == machineHostID
	}

	out := make([]IngestSample, len(samples))
	for i, sample := range samples {
		labels := make(map[string]string, len(sample.Labels)+1)
		for k, v := range sample.Labels {
			labels[k] = v
		}
		sample.Labels = labels

		configID := strings.TrimSpace(labels["podgents_config_id"])
		claimedKind := strings.ToLower(strings.TrimSpace(sample.TargetKind))
		labelTargetKind := strings.ToLower(strings.TrimSpace(labels["podgents_target_kind"]))
		labelScopeKind := strings.ToLower(strings.TrimSpace(labels["podgents_scope_kind"]))
		claimedID := strings.TrimSpace(sample.TargetID)
		labelTargetID := strings.TrimSpace(labels["podgents_target_id"])
		labelScopeID := strings.TrimSpace(labels["podgents_scope_id"])

		// Control-plane-only target kinds can never be pushed by machine daemons.
		for _, k := range []string{claimedKind, labelTargetKind, labelScopeKind} {
			if k == "environment" || k == "system" {
				return nil, errTargetSpoofing()
			}
		}

		if configID == "" {
			for _, k := range []string{claimedKind, labelTargetKind, labelScopeKind} {
				if k != "" && k != "machine" {
					return nil, errTargetSpoofing()
				}
			}
			for _, id := range []string{claimedID, labelTargetID, labelScopeID} {
				if !isOwnMachineID(id) {
					return nil, errTargetSpoofing()
				}
			}
			if mid := strings.TrimSpace(labels["machine_id"]); mid != "" && mid != machineID {
				return nil, errTargetSpoofing()
			}
			sample.TargetKind = "machine"
			sample.TargetID = machineID
			labels["machine_id"] = machineID
			stripScopeLabels(labels)
			out[i] = sample
			continue
		}

		if err := loadConfigs(); err != nil {
			return nil, err
		}
		cfg, exists := configsByID[configID]
		if !exists || !shouldDispatchToMachine(cfg, machineID, onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines) {
			return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "monitoring_config_not_assigned"})
		}

		sample.Plugin = cfg.Plugin
		stripScopeLabels(labels)
		labels["podgents_config_id"] = cfg.ID

		if err := authorizeConfiguredSample(&sample, labels, cfg, workspaceID, machineID, claimedKind, claimedID, isOwnMachineID); err != nil {
			return nil, err
		}
		out[i] = sample
	}
	return out, nil
}

func stripScopeLabels(labels map[string]string) {
	delete(labels, "podgents_target_kind")
	delete(labels, "podgents_target_id")
	delete(labels, "podgents_scope_kind")
	delete(labels, "podgents_scope_id")
}

func authorizeConfiguredSample(
	sample *IngestSample,
	labels map[string]string,
	cfg v1.CollectorPluginConfig,
	workspaceID, machineID, claimedKind, claimedID string,
	isOwnMachineID func(string) bool,
) error {
	if IsHostPlugin(cfg.Plugin) {
		switch cfg.ScopeKind {
		case "machine", "workspace":
			if (claimedKind != "" && claimedKind != "machine") || !isOwnMachineID(claimedID) {
				return errTargetSpoofing()
			}
			sample.TargetKind = "machine"
			sample.TargetID = machineID
			labels["machine_id"] = machineID
		case "cluster":
			if claimedKind != "" && claimedKind != "cluster" && claimedKind != "machine" {
				return errTargetSpoofing()
			}
			if claimedID != "" && claimedID != cfg.ScopeID && !isOwnMachineID(claimedID) {
				return errTargetSpoofing()
			}
			sample.TargetKind = "machine"
			sample.TargetID = machineID
			labels["machine_id"] = machineID
			labels["cluster_id"] = cfg.ScopeID
		default:
			return errTargetSpoofing()
		}
		return nil
	}

	// Strip executor-specific labels on remote probes so executor failovers keep series continuous.
	delete(labels, "machine_id")
	delete(labels, "podgents_host_id")
	delete(labels, "agent_hostname")
	switch cfg.ScopeKind {
	case "workspace":
		if claimedKind != "" && claimedKind != "custom" && claimedKind != "machine" {
			return errTargetSpoofing()
		}
		if claimedID != "" && claimedID != cfg.ID && claimedID != workspaceID && !isOwnMachineID(claimedID) {
			return errTargetSpoofing()
		}
		sample.TargetKind = "custom"
		sample.TargetID = cfg.ID
	case "machine":
		if (claimedKind != "" && claimedKind != "machine") || !isOwnMachineID(claimedID) {
			return errTargetSpoofing()
		}
		sample.TargetKind = "machine"
		sample.TargetID = machineID
		labels["machine_id"] = machineID
	case "cluster", "app":
		if (claimedKind != "" && claimedKind != cfg.ScopeKind) || (claimedID != "" && claimedID != cfg.ScopeID) {
			return errTargetSpoofing()
		}
		sample.TargetKind = cfg.ScopeKind
		sample.TargetID = cfg.ScopeID
	default:
		return errTargetSpoofing()
	}
	return nil
}
