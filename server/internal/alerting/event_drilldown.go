package alerting

import (
	"context"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Summary returns live alert counts grouped by severity, state, and scope level.
func (s *Service) Summary(ctx context.Context, workspaceID string) (Summary, error) {
	out := Summary{
		ByScope: map[string]int{
			ScopeMachine:     0,
			ScopeCluster:     0,
			ScopeEnvironment: 0,
			ScopeApp:         0,
			ScopeSystem:      0,
		},
	}
	now := s.now()
	cutoff24h := now.Add(-24 * time.Hour)

	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE state = 'firing')::int,
		       count(*) FILTER (WHERE state = 'firing' AND severity = 'critical')::int,
		       count(*) FILTER (WHERE state = 'firing' AND severity = 'warning')::int,
		       count(*) FILTER (WHERE state = 'firing' AND severity = 'info')::int,
		       count(*) FILTER (WHERE state = 'acknowledged')::int,
		       count(*) FILTER (WHERE state IN ('resolved', 'closed') AND resolved_at >= $2)::int
		FROM alert_events
		WHERE workspace_id = $1`, workspaceID, cutoff24h).Scan(
		&out.FiringTotal, &out.FiringCritical, &out.FiringWarning, &out.FiringInfo, &out.Acknowledged, &out.Resolved24h)

	if byScope, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT scope_kind, count(*)::int
		FROM alert_events
		WHERE workspace_id = $1 AND state IN ('firing', 'acknowledged')
		GROUP BY scope_kind`, func(sc sqlkit.Scanner) (string, int, error) {
		var kind string
		var cnt int
		err := sc.Scan(&kind, &cnt)
		return kind, cnt, err
	}, workspaceID); err == nil {
		for k, v := range byScope {
			out.ByScope[k] = v
		}
	}

	out.ActiveSilences, _ = sqlkit.QueryScalar[int](ctx, s.pool, `
		SELECT count(*)::int FROM alert_silences
		WHERE workspace_id = $1 AND expired_early_at IS NULL AND starts_at <= $2 AND ends_at > $2`,
		workspaceID, now)

	_ = s.pool.QueryRow(ctx, `
		SELECT count(*)::int, count(*) FILTER (WHERE enabled)::int
		FROM alert_rules
		WHERE workspace_id = $1`, workspaceID).Scan(&out.TotalRules, &out.EnabledRules)

	return out, nil
}

// EventDrilldownMetrics queries time-series telemetry around an alert event's window for root-cause inspection.
func (s *Service) EventDrilldownMetrics(ctx context.Context, workspaceID, eventID string, padMinutes int) (DrilldownResponse, error) {
	detail, err := s.GetEventDetail(ctx, workspaceID, eventID)
	if err != nil {
		return DrilldownResponse{}, err
	}
	ev := detail.Event
	if padMinutes <= 0 {
		padMinutes = 30
	}
	if padMinutes > 720 {
		padMinutes = 720
	}
	now := s.now()
	from := ev.StartedAt.Add(-time.Duration(padMinutes) * time.Minute)
	to := now
	if ev.ResolvedAt != nil {
		if end := ev.ResolvedAt.Add(15 * time.Minute); !end.After(now) {
			to = end
		}
	}

	resp := DrilldownResponse{
		EventID:    ev.ID,
		From:       from.UTC(),
		To:         to.UTC(),
		Companions: make([]monitoring.QueryResult, 0),
	}
	if s.store == nil {
		return resp, nil
	}

	targetKind := ev.ScopeKind
	targetID := ev.ScopeID
	if targetKind == ScopeSystem && targetID == "" {
		targetID = workspaceID
	}

	primaryMetric := strings.TrimSpace(ev.MetricName)
	if primaryMetric == "" {
		primaryMetric = ExtractPrimaryMetric(ev.TriggerExpr)
	}
	if primaryMetric != "" {
		if qRes, qErr := s.store.QueryRange(ctx, monitoring.QueryRequest{
			WorkspaceID: workspaceID,
			MetricName:  primaryMetric,
			TargetKind:  targetKind,
			TargetID:    targetID,
			From:        from,
			To:          to,
		}); qErr == nil {
			resp.Primary = &qRes
		}
	}

	// Fetch scope-appropriate companion metrics so operators can correlate CPU/memory/readiness around the incident.
	for _, m := range companionMetricsForScope(ev.ScopeKind) {
		if m == primaryMetric {
			continue
		}
		qRes, qErr := s.store.QueryRange(ctx, monitoring.QueryRequest{
			WorkspaceID: workspaceID,
			MetricName:  m,
			TargetKind:  targetKind,
			TargetID:    targetID,
			From:        from,
			To:          to,
		})
		if qErr == nil && len(qRes.Series) > 0 {
			resp.Companions = append(resp.Companions, qRes)
		}
	}
	return resp, nil
}

func companionMetricsForScope(scopeKind string) []string {
	switch scopeKind {
	case ScopeMachine:
		return []string{"cpu_usage_active", "mem_used_percent", "disk_used_percent", "system_load_norm_5"}
	case ScopeCluster:
		return []string{"cluster_cpu_utilization_percent", "cluster_memory_utilization_percent", "cluster_nodes_not_ready", "cluster_reachable"}
	case ScopeEnvironment:
		return []string{"env_pod_readiness_percent", "env_clusters_unhealthy", "env_container_restarts_15m", "env_cert_min_expiry_days"}
	case ScopeApp:
		return []string{"app_pods_ready", "app_container_restarts_15m", "app_cpu_millicores", "app_memory_bytes"}
	case ScopeSystem:
		return []string{"podgents_runs_error_rate_percent", "podgents_machines_offline", "podgents_builds_failed_15m", "podgents_releases_failed_15m"}
	default:
		return nil
	}
}
