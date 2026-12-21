package monitoring

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (c *Collector) collectContainerMetrics(ctx context.Context, now time.Time) {
	if !c.restartsHydrated {
		c.hydrateRestartState(ctx, now)
	}
	type targetRow struct {
		workspaceID   string
		appID         string
		appName       string
		environmentID string
		clusterID     string
		namespace     string
	}
	targets, err := sqlkit.QueryAll(ctx, c.pool, `
		SELECT dt.workspace_id::text, dt.app_id::text, coalesce(a.name, ''),
		       dt.environment_id::text, dt.cluster_id::text, coalesce(ec.namespace, '')
		FROM deployment_targets dt
		JOIN apps a ON a.id = dt.app_id AND a.deleted_at IS NULL
		JOIN environment_clusters ec
		  ON ec.workspace_id = dt.workspace_id
		 AND ec.environment_id = dt.environment_id
		 AND ec.cluster_id = dt.cluster_id
		 AND ec.state = 'active'
		JOIN clusters cl
		  ON cl.id = dt.cluster_id
		 AND cl.detached_at IS NULL
		 AND cl.destroyed_at IS NULL
		WHERE dt.state <> 'exited' AND coalesce(ec.namespace, '') <> ''`, func(r sqlkit.Scanner) (targetRow, error) {
		var t targetRow
		err := r.Scan(&t.workspaceID, &t.appID, &t.appName, &t.environmentID, &t.clusterID, &t.namespace)
		return t, err
	})
	if err != nil {
		return
	}

	seenTargets := make(map[string]bool, len(targets))
	for _, t := range targets {
		if ctx.Err() != nil {
			return
		}
		client, err := c.infra.ClusterClientFor(ctx, t.workspaceID, t.clusterID)
		if err != nil {
			continue
		}
		query := url.Values{}
		query.Set("labelSelector", "podgents.io/app-id="+t.appID)
		appLabels := map[string]string{
			"app_id":         t.appID,
			"app_name":       t.appName,
			"environment_id": t.environmentID,
			"cluster_id":     t.clusterID,
			"namespace":      t.namespace,
		}
		samples := make([]IngestSample, 0, 16)

		var podList struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Status struct {
					Phase      string `json:"phase"`
					Conditions []struct {
						Type   string `json:"type"`
						Status string `json:"status"`
					} `json:"conditions"`
					ContainerStatuses []struct {
						Name         string `json:"name"`
						RestartCount int    `json:"restartCount"`
					} `json:"containerStatuses"`
				} `json:"status"`
			} `json:"items"`
		}
		pCtx, pCancel := context.WithTimeout(ctx, client.Timeout())
		pStatus, pErr := client.Do(pCtx, http.MethodGet,
			"/api/v1/namespaces/"+t.namespace+"/pods?"+query.Encode(), nil, &podList)
		pCancel()
		if pErr == nil && pStatus >= 200 && pStatus < 300 {
			activePods := 0
			readyPods := 0
			restarts := 0
			targetKey := t.workspaceID + "/" + t.clusterID + "/" + t.namespace + "/" + t.appID
			keyPrefix := targetKey + "/"
			seenTargets[targetKey] = true
			activeContainers := make(map[string]int)
			for _, pod := range podList.Items {
				if pod.Status.Phase == "Succeeded" || pod.Status.Phase == "Failed" {
					continue
				}
				activePods++
				for _, cond := range pod.Status.Conditions {
					if cond.Type == "Ready" && cond.Status == "True" {
						readyPods++
						break
					}
				}
				for _, cs := range pod.Status.ContainerStatuses {
					restarts += cs.RestartCount
					if pod.Metadata.Name != "" && cs.Name != "" {
						activeContainers[keyPrefix+pod.Metadata.Name+"/"+cs.Name] = cs.RestartCount
						samples = append(samples, IngestSample{
							MetricName: "container_restarts",
							TargetKind: "app",
							TargetID:   t.appID,
							Plugin:     "kubernetes",
							Labels: map[string]string{
								"app_id":         t.appID,
								"app_name":       t.appName,
								"environment_id": t.environmentID,
								"cluster_id":     t.clusterID,
								"namespace":      t.namespace,
								"pod":            pod.Metadata.Name,
								"container":      cs.Name,
							},
							Timestamp: now,
							Value:     float64(cs.RestartCount),
						})
					}
				}
			}
			restarts15m := c.recordAppRestarts15m(targetKey, keyPrefix, activeContainers, now)
			samples = append(samples,
				IngestSample{MetricName: "app_pods_total", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: appLabels, Timestamp: now, Value: float64(activePods)},
				IngestSample{MetricName: "app_pods_ready", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: appLabels, Timestamp: now, Value: float64(readyPods)},
				IngestSample{MetricName: "app_container_restarts", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: appLabels, Timestamp: now, Value: float64(restarts)},
				IngestSample{MetricName: "app_container_restarts_15m", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: appLabels, Timestamp: now, Value: float64(restarts15m)},
			)
		}

		var podMetrics struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Containers []struct {
					Name  string `json:"name"`
					Usage struct {
						CPU    string `json:"cpu"`
						Memory string `json:"memory"`
					} `json:"usage"`
				} `json:"containers"`
			} `json:"items"`
		}
		callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
		status, err := client.Do(callCtx, http.MethodGet,
			"/apis/metrics.k8s.io/v1beta1/namespaces/"+t.namespace+"/pods?"+query.Encode(), nil, &podMetrics)
		cancel()
		if err == nil && status >= 200 && status < 300 && len(podMetrics.Items) > 0 {
			var appCPU, appMem float64
			for _, pod := range podMetrics.Items {
				for _, ctr := range pod.Containers {
					cpu := parseKubeCPUMillicores(ctr.Usage.CPU)
					mem := parseKubeMemoryBytes(ctr.Usage.Memory)
					appCPU += cpu
					appMem += mem
					ctrLabels := map[string]string{
						"app_id":         t.appID,
						"app_name":       t.appName,
						"environment_id": t.environmentID,
						"cluster_id":     t.clusterID,
						"namespace":      t.namespace,
						"pod":            pod.Metadata.Name,
						"container":      ctr.Name,
					}
					samples = append(samples,
						IngestSample{MetricName: "container_cpu_millicores", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: ctrLabels, Timestamp: now, Value: cpu},
						IngestSample{MetricName: "container_memory_bytes", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: ctrLabels, Timestamp: now, Value: mem},
					)
				}
			}
			samples = append(samples,
				IngestSample{MetricName: "app_cpu_millicores", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: appLabels, Timestamp: now, Value: appCPU},
				IngestSample{MetricName: "app_memory_bytes", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: appLabels, Timestamp: now, Value: appMem},
				IngestSample{MetricName: "app_pods_sampled", TargetKind: "app", TargetID: t.appID, Plugin: "kubernetes", Labels: appLabels, Timestamp: now, Value: float64(len(podMetrics.Items))},
			)
		}

		if len(samples) > 0 {
			if _, err := c.store.Ingest(ctx, t.workspaceID, samples); err != nil && ctx.Err() == nil {
				c.logger.Debug("monitoring_container_ingest_failed", "app_id", t.appID, "error", err)
			}
		}
	}

	c.pruneRestartState(seenTargets)
}

// pruneRestartState drops restart bookkeeping for apps that disappeared from the latest collection pass.
func (c *Collector) pruneRestartState(seenTargets map[string]bool) {
	seenWorkspaces := make(map[string]bool, len(seenTargets))
	for targetKey := range seenTargets {
		if idx := strings.IndexByte(targetKey, '/'); idx > 0 {
			seenWorkspaces[targetKey[:idx]] = true
		}
	}
	for targetKey := range c.appRestartEvents {
		if seenTargets[targetKey] || !seenWorkspaces[restartStateWorkspace(targetKey)] {
			continue
		}
		delete(c.appRestartEvents, targetKey)
	}
	for containerKey := range c.containerRestarts {
		alive := false
		for targetKey := range seenTargets {
			if strings.HasPrefix(containerKey, targetKey+"/") {
				alive = true
				break
			}
		}
		if alive || !seenWorkspaces[restartStateWorkspace(containerKey)] {
			continue
		}
		delete(c.containerRestarts, containerKey)
	}
}

func restartStateWorkspace(key string) string {
	if idx := strings.IndexByte(key, '/'); idx > 0 {
		return key[:idx]
	}
	return key
}

// hydrateRestartState rebuilds recent per-container restart baselines and 15-minute delta events
// from stored container_restarts samples so restarts or leader failovers do not zero out counters.
func (c *Collector) hydrateRestartState(ctx context.Context, now time.Time) {
	c.restartsHydrated = true
	if c.pool == nil {
		return
	}
	cutoff := now.Add(-restartRateWindow)
	rows, err := c.pool.Query(ctx, `
		SELECT ms.workspace_id::text,
		       ms.target_id,
		       coalesce(ms.labels->>'cluster_id', ''),
		       coalesce(ms.labels->>'namespace', ''),
		       coalesce(ms.labels->>'pod', ''),
		       coalesce(ms.labels->>'container', ''),
		       s.ts,
		       s.value
		FROM metric_series ms
		JOIN metric_samples s
		  ON s.workspace_id = ms.workspace_id
		 AND s.series_id = ms.id
		WHERE ms.metric_name = 'container_restarts'
		  AND ms.target_kind = 'app'
		  AND ms.last_seen_at >= $1
		  AND s.ts >= $1
		  AND s.ts <= $2
		ORDER BY ms.id, s.ts ASC`, cutoff, now)
	if err != nil {
		c.logger.Debug("monitoring_hydrate_restarts_failed", "error", err)
		return
	}
	defer rows.Close()

	c.containerRestarts = make(map[string]int)
	c.appRestartEvents = make(map[string][]restartDeltaEvent)
	for rows.Next() {
		var wsID, appID, clusterID, ns, pod, container string
		var ts time.Time
		var val float64
		if rows.Scan(&wsID, &appID, &clusterID, &ns, &pod, &container, &ts, &val) != nil {
			continue
		}
		if wsID == "" || appID == "" || clusterID == "" || ns == "" || pod == "" || container == "" {
			continue
		}
		targetKey := wsID + "/" + clusterID + "/" + ns + "/" + appID
		ckey := targetKey + "/" + pod + "/" + container
		count := int(math.Round(val))
		if prev, seen := c.containerRestarts[ckey]; seen && count > prev {
			c.appRestartEvents[targetKey] = append(c.appRestartEvents[targetKey], restartDeltaEvent{
				at:    ts.UTC(),
				delta: count - prev,
			})
		}
		c.containerRestarts[ckey] = count
	}
}

// recordAppRestarts15m tracks per-container restart increments over a 15-minute sliding window.
func (c *Collector) recordAppRestarts15m(targetKey, keyPrefix string, activeContainers map[string]int, now time.Time) int {
	if c.containerRestarts == nil {
		c.containerRestarts = make(map[string]int)
	}
	if c.appRestartEvents == nil {
		c.appRestartEvents = make(map[string][]restartDeltaEvent)
	}

	delta := 0
	for ckey, count := range activeContainers {
		if prev, seen := c.containerRestarts[ckey]; seen && count > prev {
			delta += count - prev
		}
		c.containerRestarts[ckey] = count
	}
	for ckey := range c.containerRestarts {
		if strings.HasPrefix(ckey, keyPrefix) {
			if _, alive := activeContainers[ckey]; !alive {
				delete(c.containerRestarts, ckey)
			}
		}
	}

	cutoff := now.Add(-restartRateWindow)
	events := c.appRestartEvents[targetKey]
	kept := events[:0]
	total := 0
	for _, ev := range events {
		if ev.at.After(cutoff) {
			kept = append(kept, ev)
			total += ev.delta
		}
	}
	if delta > 0 {
		kept = append(kept, restartDeltaEvent{at: now, delta: delta})
		total += delta
	}
	if len(kept) == 0 {
		delete(c.appRestartEvents, targetKey)
	} else {
		c.appRestartEvents[targetKey] = kept
	}
	return total
}

func parseKubeCPUMillicores(raw string) float64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	switch {
	case strings.HasSuffix(s, "n"):
		if v, err := strconv.ParseFloat(strings.TrimSuffix(s, "n"), 64); err == nil {
			return math.Round((v/1e6)*100) / 100
		}
	case strings.HasSuffix(s, "u"):
		if v, err := strconv.ParseFloat(strings.TrimSuffix(s, "u"), 64); err == nil {
			return math.Round((v/1e3)*100) / 100
		}
	case strings.HasSuffix(s, "m"):
		if v, err := strconv.ParseFloat(strings.TrimSuffix(s, "m"), 64); err == nil {
			return v
		}
	default:
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			return v * 1000
		}
	}
	return 0
}

func parseKubeMemoryBytes(raw string) float64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	suffixes := []struct {
		suffix string
		mult   float64
	}{
		{"Ki", 1024},
		{"Mi", 1024 * 1024},
		{"Gi", 1024 * 1024 * 1024},
		{"Ti", 1024 * 1024 * 1024 * 1024},
		{"K", 1e3},
		{"M", 1e6},
		{"G", 1e9},
		{"T", 1e12},
	}
	for _, entry := range suffixes {
		if strings.HasSuffix(s, entry.suffix) {
			if v, err := strconv.ParseFloat(strings.TrimSuffix(s, entry.suffix), 64); err == nil {
				return v * entry.mult
			}
		}
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	return 0
}
