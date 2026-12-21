package monitoring

import (
	"context"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

type targetAggStats struct {
	seriesCount   int
	lastSeen      *time.Time
	cpuPct        *float64
	memPct        *float64
	cpuMillicores *float64
	memBytes      *float64
}

// Overview computes the workspace monitoring overview including default coverage and live target snapshots.
func (s *Service) Overview(ctx context.Context, workspaceID string) (OverviewResult, error) {
	settings, err := s.GetSettings(ctx, workspaceID)
	if err != nil {
		return OverviewResult{}, err
	}
	out := OverviewResult{
		Defaults: settings,
		Targets:  make([]TargetSnapshot, 0),
	}

	_ = s.pool.QueryRow(ctx, `
		SELECT count(*)::int, count(*) FILTER (WHERE enabled)::int
		FROM monitoring_configs WHERE workspace_id = $1`, workspaceID).Scan(&out.TotalConfigs, &out.EnabledConfigs)

	retentionCutoff := s.now().Add(-time.Duration(settings.RetentionDays) * 24 * time.Hour)
	activeCutoff := s.now().Add(-10 * time.Minute)
	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE last_seen_at >= $2)::int, count(*) FILTER (WHERE last_seen_at >= $3)::int
		FROM metric_series WHERE workspace_id = $1`, workspaceID, retentionCutoff, activeCutoff).Scan(&out.TotalSeries, &out.ActiveSeries)

	cfgCounts, _ := sqlkit.QueryMap(ctx, s.pool, `
		SELECT scope_kind, coalesce(scope_id::text, ''), count(*)::int
		FROM monitoring_configs
		WHERE workspace_id = $1 AND enabled = true AND scope_id IS NOT NULL
		GROUP BY scope_kind, scope_id`, func(r sqlkit.Scanner) (string, int, error) {
		var kind, id string
		var cnt int
		err := r.Scan(&kind, &id, &cnt)
		return kind + ":" + id, cnt, err
	}, workspaceID)

	statsByTarget := s.loadOverviewTargetStats(ctx, workspaceID, retentionCutoff, activeCutoff)
	s.appendOverviewMachines(ctx, workspaceID, cfgCounts, statsByTarget, &out)
	s.appendOverviewClusters(ctx, workspaceID, cfgCounts, statsByTarget, &out)
	s.appendOverviewApps(ctx, workspaceID, cfgCounts, statsByTarget, &out)
	return out, nil
}

func (s *Service) loadOverviewTargetStats(ctx context.Context, workspaceID string, retentionCutoff, activeCutoff time.Time) map[string]*targetAggStats {
	statsByTarget := map[string]*targetAggStats{}
	ensureStats := func(key string) *targetAggStats {
		st := statsByTarget[key]
		if st == nil {
			st = &targetAggStats{}
			statsByTarget[key] = st
		}
		return st
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT target_kind, target_id, count(*)::int, max(last_seen_at)
		FROM metric_series
		WHERE workspace_id = $1 AND target_id <> '' AND last_seen_at >= $2
		GROUP BY target_kind, target_id`, workspaceID, retentionCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var kind, id string
			var cnt int
			var seen time.Time
			if rows.Scan(&kind, &id, &cnt, &seen) != nil {
				continue
			}
			st := ensureStats(kind + ":" + id)
			st.seriesCount = cnt
			utc := seen.UTC()
			st.lastSeen = &utc
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT target_id,
		       coalesce(
		           avg(last_value) FILTER (WHERE metric_name = 'cpu_usage_active' AND labels->>'cpu' = 'cpu-total'),
		           avg(last_value) FILTER (WHERE metric_name = 'cpu_usage_active')
		       ),
		       avg(last_value) FILTER (WHERE metric_name = 'mem_used_percent')
		FROM metric_series
		WHERE workspace_id = $1
		  AND target_kind = 'machine'
		  AND target_id <> ''
		  AND last_seen_at >= $2
		  AND metric_name IN ('cpu_usage_active', 'mem_used_percent')
		GROUP BY target_id`, workspaceID, activeCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id string
			var cpuPct, memPct *float64
			if rows.Scan(&id, &cpuPct, &memPct) != nil {
				continue
			}
			st := ensureStats("machine:" + id)
			st.cpuPct = cpuPct
			st.memPct = memPct
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT target_id, metric_name, last_value
		FROM (
			SELECT DISTINCT ON (target_id, metric_name) target_id, metric_name, last_value
			FROM metric_series
			WHERE workspace_id = $1
			  AND target_kind = 'cluster'
			  AND target_id <> ''
			  AND last_seen_at >= $2
			  AND metric_name IN ('cluster_cpu_millicores', 'cluster_memory_bytes')
			ORDER BY target_id, metric_name, last_seen_at DESC
		) latest`, workspaceID, activeCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, mname string
			var val float64
			if rows.Scan(&id, &mname, &val) != nil {
				continue
			}
			st := ensureStats("cluster:" + id)
			v := val
			switch mname {
			case "cluster_cpu_millicores":
				st.cpuMillicores = &v
			case "cluster_memory_bytes":
				st.memBytes = &v
			}
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT target_id, metric_name, sum(last_value)
		FROM (
			SELECT DISTINCT ON (
				target_id,
				metric_name,
				coalesce(labels->>'environment_id', ''),
				coalesce(labels->>'cluster_id', ''),
				coalesce(labels->>'namespace', '')
			) target_id, metric_name, last_value
			FROM metric_series
			WHERE workspace_id = $1
			  AND target_kind = 'app'
			  AND target_id <> ''
			  AND last_seen_at >= $2
			  AND metric_name IN ('app_cpu_millicores', 'app_memory_bytes')
			ORDER BY
				target_id,
				metric_name,
				coalesce(labels->>'environment_id', ''),
				coalesce(labels->>'cluster_id', ''),
				coalesce(labels->>'namespace', ''),
				last_seen_at DESC
		) latest
		GROUP BY target_id, metric_name`, workspaceID, activeCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, mname string
			var val float64
			if rows.Scan(&id, &mname, &val) != nil {
				continue
			}
			st := ensureStats("app:" + id)
			v := val
			switch mname {
			case "app_cpu_millicores":
				st.cpuMillicores = &v
			case "app_memory_bytes":
				st.memBytes = &v
			}
		}
	}

	return statsByTarget
}

func (s *Service) appendOverviewMachines(ctx context.Context, workspaceID string, cfgCounts map[string]int, statsByTarget map[string]*targetAggStats, out *OverviewResult) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, daemon_state, coalesce(host_id, '')
		FROM machines
		WHERE workspace_id = $1 AND revoked_at IS NULL
		ORDER BY name ASC`, workspaceID)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, state, hostID string
		if rows.Scan(&id, &name, &state, &hostID) != nil {
			continue
		}
		if state == "online" {
			out.ActiveMachines++
		}
		st := statsByTarget["machine:"+id]
		if st == nil && hostID != "" {
			st = statsByTarget["machine:"+hostID]
		}
		snap := TargetSnapshot{
			TargetKind:  "machine",
			TargetID:    id,
			Name:        name,
			Status:      state,
			ConfigCount: cfgCounts["machine:"+id],
		}
		if st != nil {
			snap.SeriesCount = st.seriesCount
			snap.LastSeenAt = st.lastSeen
			snap.CPUPercent = st.cpuPct
			snap.MemPercent = st.memPct
		}
		out.Targets = append(out.Targets, snap)
	}
}

func (s *Service) appendOverviewClusters(ctx context.Context, workspaceID string, cfgCounts map[string]int, statsByTarget map[string]*targetAggStats, out *OverviewResult) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, state
		FROM clusters
		WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL
		ORDER BY name ASC`, workspaceID)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, state string
		if rows.Scan(&id, &name, &state) != nil {
			continue
		}
		if state == "ready" {
			out.ActiveClusters++
		}
		st := statsByTarget["cluster:"+id]
		snap := TargetSnapshot{
			TargetKind:  "cluster",
			TargetID:    id,
			Name:        name,
			Status:      state,
			ConfigCount: cfgCounts["cluster:"+id],
		}
		if st != nil {
			snap.SeriesCount = st.seriesCount
			snap.LastSeenAt = st.lastSeen
			snap.CPUMillicores = st.cpuMillicores
			snap.MemoryBytes = st.memBytes
		}
		out.Targets = append(out.Targets, snap)
	}
}

func (s *Service) appendOverviewApps(ctx context.Context, workspaceID string, cfgCounts map[string]int, statsByTarget map[string]*targetAggStats, out *OverviewResult) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name
		FROM apps
		WHERE workspace_id = $1 AND deleted_at IS NULL
		ORDER BY name ASC`, workspaceID)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) != nil {
			continue
		}
		out.ActiveApps++
		st := statsByTarget["app:"+id]
		snap := TargetSnapshot{
			TargetKind:  "app",
			TargetID:    id,
			Name:        name,
			Status:      "active",
			ConfigCount: cfgCounts["app:"+id],
		}
		if st != nil {
			snap.SeriesCount = st.seriesCount
			snap.LastSeenAt = st.lastSeen
			snap.CPUMillicores = st.cpuMillicores
			snap.MemoryBytes = st.memBytes
		}
		out.Targets = append(out.Targets, snap)
	}
}
