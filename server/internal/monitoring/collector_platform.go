package monitoring

import (
	"context"
	"math"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

type envKey struct {
	workspaceID string
	envID       string
}

type envPodRollup struct {
	podsTotal   float64
	podsReady   float64
	restarts    float64
	restarts15m float64
	hasPods     bool
}

// collectEnvironmentMetrics aggregates cluster health, workload readiness, restarts, and TLS certificate expiry per environment.
func (c *Collector) collectEnvironmentMetrics(ctx context.Context, now time.Time) {
	type envRow struct {
		workspaceID       string
		envID             string
		envName           string
		clustersTotal     int
		clustersUnhealthy int
		appsTotal         int
	}
	envs, err := sqlkit.QueryAll(ctx, c.pool, `
		SELECT e.workspace_id::text, e.id::text, e.name,
		       count(DISTINCT ec.cluster_id) FILTER (WHERE ec.state = 'active' AND cl.detached_at IS NULL AND cl.destroyed_at IS NULL)::int AS clusters_total,
		       count(DISTINCT ec.cluster_id) FILTER (WHERE ec.state = 'active' AND cl.detached_at IS NULL AND cl.destroyed_at IS NULL AND cl.state IN ('degraded', 'unreachable', 'failed'))::int AS clusters_unhealthy,
		       count(DISTINCT a.id) FILTER (WHERE dt.state <> 'exited')::int AS apps_total
		FROM environments e
		LEFT JOIN environment_clusters ec ON ec.environment_id = e.id AND ec.workspace_id = e.workspace_id
		LEFT JOIN clusters cl ON cl.id = ec.cluster_id
		LEFT JOIN deployment_targets dt ON dt.environment_id = e.id AND dt.workspace_id = e.workspace_id
		LEFT JOIN apps a ON a.id = dt.app_id AND a.deleted_at IS NULL
		GROUP BY e.workspace_id, e.id, e.name`, func(r sqlkit.Scanner) (envRow, error) {
		var item envRow
		err := r.Scan(&item.workspaceID, &item.envID, &item.envName, &item.clustersTotal, &item.clustersUnhealthy, &item.appsTotal)
		return item, err
	})
	if err != nil || len(envs) == 0 {
		return
	}

	envIDs := make([]string, len(envs))
	for i, env := range envs {
		envIDs[i] = env.envID
	}
	recentCutoff := now.Add(-5 * time.Minute)

	// Batch pod readiness and restart rollups across all environments in one query.
	podRollups, _ := sqlkit.QueryMap(ctx, c.pool, `
		SELECT workspace_id, env_id,
		       coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_pods_total'), 0),
		       coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_pods_ready'), 0),
		       coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_container_restarts'), 0),
		       coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_container_restarts_15m'), 0),
		       count(*) FILTER (WHERE metric_name = 'app_pods_total') > 0
		FROM (
			SELECT DISTINCT ON (
				ms.workspace_id,
				ms.labels->>'environment_id',
				ms.metric_name,
				ms.target_id,
				coalesce(ms.labels->>'cluster_id', ''),
				coalesce(ms.labels->>'namespace', '')
			) ms.workspace_id::text AS workspace_id,
			  ms.labels->>'environment_id' AS env_id,
			  ms.metric_name,
			  ms.last_value
			FROM metric_series ms
			JOIN apps a ON a.workspace_id = ms.workspace_id AND a.id::text = ms.target_id AND a.deleted_at IS NULL
			WHERE ms.target_kind = 'app'
			  AND ms.labels->>'environment_id' = ANY($1::text[])
			  AND ms.last_seen_at >= $2
			  AND ms.metric_name IN ('app_pods_total', 'app_pods_ready', 'app_container_restarts', 'app_container_restarts_15m')
			ORDER BY
				ms.workspace_id,
				ms.labels->>'environment_id',
				ms.metric_name,
				ms.target_id,
				coalesce(ms.labels->>'cluster_id', ''),
				coalesce(ms.labels->>'namespace', ''),
				ms.last_seen_at DESC
		) latest
		GROUP BY workspace_id, env_id`, func(r sqlkit.Scanner) (envKey, envPodRollup, error) {
		var k envKey
		var v envPodRollup
		err := r.Scan(&k.workspaceID, &k.envID, &v.podsTotal, &v.podsReady, &v.restarts, &v.restarts15m, &v.hasPods)
		return k, v, err
	}, envIDs, recentCutoff)

	// Batch minimum TLS certificate expiry days across all environments in one query.
	certExpiry, _ := sqlkit.QueryMap(ctx, c.pool, `
		SELECT ir.workspace_id::text, ir.environment_id::text,
		       min(EXTRACT(EPOCH FROM (c.not_after - $2)) / 86400.0)
		FROM ingress_routes ir
		JOIN certificates c ON c.id = ir.certificate_id
		WHERE ir.environment_id = ANY($1::text[]::uuid[])
		  AND c.not_after IS NOT NULL
		GROUP BY ir.workspace_id, ir.environment_id`, func(r sqlkit.Scanner) (envKey, float64, error) {
		var k envKey
		var days float64
		err := r.Scan(&k.workspaceID, &k.envID, &days)
		return k, days, err
	}, envIDs, now)

	samplesByWS := make(map[string][]IngestSample)
	var wsOrder []string
	for _, env := range envs {
		if ctx.Err() != nil {
			return
		}
		labels := map[string]string{
			"environment_id":   env.envID,
			"environment_name": env.envName,
		}
		samples := []IngestSample{
			{MetricName: "env_clusters_total", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(env.clustersTotal)},
			{MetricName: "env_clusters_unhealthy", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(env.clustersUnhealthy)},
			{MetricName: "env_apps_total", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(env.appsTotal)},
		}

		key := envKey{workspaceID: env.workspaceID, envID: env.envID}
		if rollup, ok := podRollups[key]; ok && rollup.hasPods {
			samples = append(samples,
				IngestSample{MetricName: "env_pods_total", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: rollup.podsTotal},
				IngestSample{MetricName: "env_pods_ready", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: rollup.podsReady},
				IngestSample{MetricName: "env_container_restarts", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: rollup.restarts},
				IngestSample{MetricName: "env_container_restarts_15m", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: rollup.restarts15m},
			)
			if rollup.podsTotal > 0 {
				pct := math.Round((rollup.podsReady/rollup.podsTotal)*10000) / 100
				samples = append(samples, IngestSample{
					MetricName: "env_pod_readiness_percent", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents",
					Labels: labels, Timestamp: now, Value: pct,
				})
			}
		}

		if minDays, ok := certExpiry[key]; ok {
			days := math.Round(minDays*100) / 100
			samples = append(samples, IngestSample{
				MetricName: "env_cert_min_expiry_days", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents",
				Labels: labels, Timestamp: now, Value: days,
			})
		}

		if _, exists := samplesByWS[env.workspaceID]; !exists {
			wsOrder = append(wsOrder, env.workspaceID)
		}
		samplesByWS[env.workspaceID] = append(samplesByWS[env.workspaceID], samples...)
	}

	for _, wsID := range wsOrder {
		if ctx.Err() != nil {
			return
		}
		if _, err := c.store.Ingest(ctx, wsID, samplesByWS[wsID]); err != nil && ctx.Err() == nil {
			c.logger.Debug("monitoring_env_ingest_failed", "workspace_id", wsID, "error", err)
		}
	}
}

// collectSystemMetrics emits PodGents platform business telemetry per workspace using batched queries.
func (c *Collector) collectSystemMetrics(ctx context.Context, now time.Time) {
	type wsRow struct {
		id   string
		name string
	}
	workspaces, err := sqlkit.QueryAll(ctx, c.pool, `SELECT id::text, name FROM workspaces WHERE deleted_at IS NULL`,
		func(r sqlkit.Scanner) (wsRow, error) {
			var w wsRow
			err := r.Scan(&w.id, &w.name)
			return w, err
		})
	if err != nil || len(workspaces) == 0 {
		return
	}

	wsIDs := make([]string, len(workspaces))
	for i, ws := range workspaces {
		wsIDs[i] = ws.id
	}
	windowStart := now.Add(-15 * time.Minute)

	type machineCounts struct{ total, offline int }
	machinesByWS, machinesErr := sqlkit.QueryMap(ctx, c.pool, `
		SELECT workspace_id::text, count(*)::int, count(*) FILTER (WHERE daemon_state = 'offline')::int
		FROM machines
		WHERE workspace_id = ANY($1::text[]::uuid[]) AND revoked_at IS NULL AND kind = 'user'
		GROUP BY workspace_id`, func(r sqlkit.Scanner) (string, machineCounts, error) {
		var wsID string
		var cnt machineCounts
		err := r.Scan(&wsID, &cnt.total, &cnt.offline)
		return wsID, cnt, err
	}, wsIDs)

	agentsByWS, agentsErr := sqlkit.QueryMap(ctx, c.pool, `
		SELECT workspace_id::text, count(*)::int
		FROM agents
		WHERE workspace_id = ANY($1::text[]::uuid[]) AND kind = 'standard' AND deleted_at IS NULL AND archived_at IS NULL
		GROUP BY workspace_id`, scanWSCount, wsIDs)

	type runCounts struct{ running, finished15m, failed15m int }
	runsByWS, runsErr := sqlkit.QueryMap(ctx, c.pool, `
		SELECT workspace_id::text,
		       count(*) FILTER (WHERE state IN ('queued', 'leased', 'running', 'waiting'))::int,
		       count(*) FILTER (WHERE updated_at >= $2 AND state IN ('succeeded', 'failed', 'unknown'))::int,
		       count(*) FILTER (WHERE updated_at >= $2 AND state IN ('failed', 'unknown'))::int
		FROM runs
		WHERE workspace_id = ANY($1::text[]::uuid[])
		GROUP BY workspace_id`, func(r sqlkit.Scanner) (string, runCounts, error) {
		var wsID string
		var cnt runCounts
		err := r.Scan(&wsID, &cnt.running, &cnt.finished15m, &cnt.failed15m)
		return wsID, cnt, err
	}, wsIDs, windowStart)

	buildsByWS, buildsErr := sqlkit.QueryMap(ctx, c.pool, `
		SELECT workspace_id::text, count(*)::int
		FROM app_builds
		WHERE workspace_id = ANY($1::text[]::uuid[]) AND state = 'failed' AND updated_at >= $2
		GROUP BY workspace_id`, scanWSCount, wsIDs, windowStart)

	releasesByWS, releasesErr := sqlkit.QueryMap(ctx, c.pool, `
		SELECT workspace_id::text, count(*)::int
		FROM releases
		WHERE workspace_id = ANY($1::text[]::uuid[]) AND state IN ('failed', 'partial') AND updated_at >= $2
		GROUP BY workspace_id`, scanWSCount, wsIDs, windowStart)

	elevationsByWS, elevationsErr := sqlkit.QueryMap(ctx, c.pool, `
		SELECT workspace_id::text, count(*)::int
		FROM operation_journal
		WHERE workspace_id = ANY($1::text[]::uuid[]) AND state = 'requested' AND (expires_at IS NULL OR expires_at > $2)
		GROUP BY workspace_id`, scanWSCount, wsIDs, now)

	for _, ws := range workspaces {
		if ctx.Err() != nil {
			return
		}
		labels := map[string]string{
			"workspace_id":   ws.id,
			"workspace_name": ws.name,
		}
		samples := make([]IngestSample, 0, 12)

		if machinesErr == nil {
			mc := machinesByWS[ws.id]
			samples = append(samples,
				IngestSample{MetricName: "podgents_machines_total", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(mc.total)},
				IngestSample{MetricName: "podgents_machines_offline", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(mc.offline)},
			)
		}
		if agentsErr == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_agents_total", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(agentsByWS[ws.id])},
			)
		}
		if runsErr == nil {
			rc := runsByWS[ws.id]
			errRate := 0.0
			if rc.finished15m >= minRunErrorRateSamples {
				errRate = math.Round((float64(rc.failed15m)/float64(rc.finished15m))*10000) / 100
			}
			samples = append(samples,
				IngestSample{MetricName: "podgents_runs_running", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(rc.running)},
				IngestSample{MetricName: "podgents_runs_failed_15m", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(rc.failed15m)},
				IngestSample{MetricName: "podgents_runs_error_rate_percent", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: errRate},
			)
		}
		if buildsErr == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_builds_failed_15m", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(buildsByWS[ws.id])},
			)
		}
		if releasesErr == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_releases_failed_15m", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(releasesByWS[ws.id])},
			)
		}
		if elevationsErr == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_elevations_pending", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(elevationsByWS[ws.id])},
			)
		}

		if len(samples) > 0 {
			if _, err := c.store.Ingest(ctx, ws.id, samples); err != nil && ctx.Err() == nil {
				c.logger.Debug("monitoring_system_ingest_failed", "workspace_id", ws.id, "error", err)
			}
		}
	}
}

func scanWSCount(r sqlkit.Scanner) (string, int, error) {
	var wsID string
	var count int
	err := r.Scan(&wsID, &count)
	return wsID, count, err
}
