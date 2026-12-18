package monitoring

import (
	"context"
	"fmt"
	"hash/fnv"
	"sort"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// EffectiveMachineCollector compiles the active Categraf configuration for a machine heartbeat.
// Host plugins run on all targeted machines; remote probe/scrape plugins for workspace, app, or
// cluster scopes are deterministically assigned to a single online executor to prevent duplicate sampling.
func (s *Service) EffectiveMachineCollector(ctx context.Context, workspaceID, machineID string, base *v1.CollectorConfig) (*v1.CollectorConfig, error) {
	settings, err := s.GetSettings(ctx, workspaceID)
	if err != nil {
		return base, nil
	}

	eff := v1.CollectorConfig{
		CollectorSettings: v1.CollectorSettings{
			Enabled:         true,
			Engine:          "categraf",
			IntervalSeconds: settings.DefaultIntervalSeconds,
		},
		Revision: 1,
	}
	defaultMetrics := true
	eff.DefaultMetrics = &defaultMetrics

	if base != nil {
		eff.Enabled = base.Enabled
		eff.Engine = "categraf"
		if base.IntervalSeconds >= 5 && base.IntervalSeconds <= 3600 {
			eff.IntervalSeconds = base.IntervalSeconds
		}
		if base.DefaultMetrics != nil {
			v := *base.DefaultMetrics
			eff.DefaultMetrics = &v
		}
		if base.Revision > 0 {
			eff.Revision = base.Revision
		}
	}

	onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines := s.loadDispatchTopology(ctx, workspaceID, machineID)

	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, scope_kind, coalesce(scope_id::text, ''), plugin, interval_seconds,
		       labels, raw_toml, secret_ciphertext, has_secrets, revision
		FROM monitoring_configs
		WHERE workspace_id = $1 AND enabled = true
		ORDER BY id ASC`, workspaceID)
	if err != nil {
		return &eff, nil
	}
	defer rows.Close()

	plugins := make([]v1.CollectorPluginConfig, 0)
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "base:%t:%d:%t:%d", eff.Enabled, eff.IntervalSeconds, eff.DefaultsEnabled(), eff.Revision)

	for rows.Next() {
		var item v1.CollectorPluginConfig
		var rawLabels, ciphertext []byte
		var hasSecrets bool
		var rev int64
		if err := rows.Scan(&item.ID, &item.Name, &item.ScopeKind, &item.ScopeID, &item.Plugin,
			&item.IntervalSeconds, &rawLabels, &item.TOML, &ciphertext, &hasSecrets, &rev); err != nil {
			continue
		}
		if !shouldDispatchToMachine(item, machineID, onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines) {
			continue
		}
		if hasSecrets || len(ciphertext) > 0 {
			if s.vault == nil || len(ciphertext) == 0 {
				s.logger.Warn("monitoring_secret_unavailable_skip", "config_id", item.ID)
				continue
			}
			decrypted, openErr := s.openSealedPayload(ciphertext)
			if openErr != nil || decrypted.RawTOML == "" {
				s.logger.Warn("monitoring_decrypt_config_failed", "config_id", item.ID, "error", openErr)
				continue
			}
			item.TOML = decrypted.RawTOML
		}
		item.Labels = sqlkit.UnmarshalJSONOr(rawLabels, map[string]string{})
		plugins = append(plugins, item)
		_, _ = fmt.Fprintf(h, "|%s:%d:%s", item.ID, rev, item.TOML)
	}
	eff.Plugins = plugins
	if len(plugins) > 0 {
		eff.Revision = int64(h.Sum64() & 0x7fffffffffffffff)
		if eff.Revision == 0 {
			eff.Revision = 1
		}
		if !eff.Enabled && base == nil {
			eff.Enabled = true
		}
	}
	return &eff, nil
}

func shouldDispatchToMachine(
	item v1.CollectorPluginConfig,
	machineID string,
	onlineMachines []string,
	machineClusters map[string]bool,
	clusterHasRegisteredNodes map[string]bool,
	clusterOnlineMachines map[string]map[string]bool,
) bool {
	hostPlugin := IsHostPlugin(item.Plugin)
	switch item.ScopeKind {
	case "machine":
		return item.ScopeID == machineID
	case "cluster":
		if hostPlugin {
			return machineClusters[item.ScopeID]
		}
		if clusterHasRegisteredNodes[item.ScopeID] {
			candidates := sortedKeys(clusterOnlineMachines[item.ScopeID])
			return pickExecutor(item.ID, candidates) == machineID
		}
		// Adopted clusters with no registered daemon nodes run remote probes on one workspace daemon.
		return pickExecutor(item.ID, onlineMachines) == machineID
	case "workspace":
		if hostPlugin {
			return true
		}
		return pickExecutor(item.ID, onlineMachines) == machineID
	case "app":
		return pickExecutor(item.ID, onlineMachines) == machineID
	default:
		return false
	}
}

// loadDispatchTopology loads online machines and active cluster node memberships for executor assignment.
func (s *Service) loadDispatchTopology(ctx context.Context, workspaceID, machineID string) (
	onlineMachines []string,
	machineClusters map[string]bool,
	clusterHasRegisteredNodes map[string]bool,
	clusterOnlineMachines map[string]map[string]bool,
) {
	onlineSet := map[string]bool{machineID: true}
	if ids, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT id::text
		FROM machines
		WHERE workspace_id = $1 AND kind IN ('user', 'desktop') AND daemon_state = 'online' AND revoked_at IS NULL`, workspaceID); err == nil {
		for _, mid := range ids {
			if mid != "" {
				onlineSet[mid] = true
			}
		}
	}
	onlineMachines = sortedKeys(onlineSet)

	machineClusters = map[string]bool{}
	clusterHasRegisteredNodes = map[string]bool{}
	clusterOnlineMachines = map[string]map[string]bool{}
	if cRows, cErr := s.pool.Query(ctx, `
		SELECT cluster_id::text, machine_id::text
		FROM cluster_nodes
		WHERE workspace_id = $1 AND machine_id IS NOT NULL AND state <> 'removed'`, workspaceID); cErr == nil {
		defer cRows.Close()
		for cRows.Next() {
			var cid, mid string
			if cRows.Scan(&cid, &mid) != nil || cid == "" || mid == "" {
				continue
			}
			clusterHasRegisteredNodes[cid] = true
			if mid == machineID {
				machineClusters[cid] = true
			}
			if onlineSet[mid] {
				if clusterOnlineMachines[cid] == nil {
					clusterOnlineMachines[cid] = map[string]bool{}
				}
				clusterOnlineMachines[cid][mid] = true
			}
		}
	}
	return onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines
}

// pickExecutor uses rendezvous hashing so adding or removing unrelated online machines
// minimizes executor churn across remote probe configs.
func pickExecutor(configID string, sortedCandidates []string) string {
	if len(sortedCandidates) == 0 {
		return ""
	}
	best := sortedCandidates[0]
	var bestScore uint64
	for i, candidate := range sortedCandidates {
		h := fnv.New64a()
		_, _ = h.Write([]byte(configID))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(candidate))
		score := h.Sum64()
		if i == 0 || score > bestScore {
			bestScore = score
			best = candidate
		}
	}
	return best
}

func sortedKeys(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
