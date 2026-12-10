package monitoring

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/infra"
)

const (
	defaultCollectInterval     = 30 * time.Second
	defaultMaintenanceInterval = 6 * time.Hour
	monitoringLeaderLockKey    = int64(781029384710395)
	minRunErrorRateSamples     = 5
	restartRateWindow          = 15 * time.Minute
)

type restartDeltaEvent struct {
	at    time.Time
	delta int
}

// Collector periodically gathers default cluster and container metrics into the PostgreSQL time-series store
// and runs partition maintenance under a single-leader PostgreSQL advisory lock.
type Collector struct {
	pool   *pgxpool.Pool
	store  *PGStore
	svc    *Service
	infra  *infra.Service
	logger *slog.Logger

	leaderConn        *pgxpool.Conn
	containerRestarts map[string]int
	appRestartEvents  map[string][]restartDeltaEvent
	restartsHydrated  bool
	maintenanceDone   bool
}

// NewCollector builds a control-plane background metrics collector.
func NewCollector(pool *pgxpool.Pool, svc *Service, infraSvc *infra.Service, logger *slog.Logger) *Collector {
	if logger == nil {
		logger = slog.Default()
	}
	var st *PGStore
	if svc != nil {
		st = svc.Store()
	}
	return &Collector{
		pool:   pool,
		store:  st,
		svc:    svc,
		infra:  infraSvc,
		logger: logger,
	}
}

func (c *Collector) ensureLeader(ctx context.Context) bool {
	if c.leaderConn != nil {
		var ok bool
		if err := c.leaderConn.QueryRow(ctx, "SELECT true").Scan(&ok); err == nil && ok {
			return true
		}
		c.leaderConn.Release()
		c.leaderConn = nil
		c.resetRestartState()
		c.maintenanceDone = false
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return false
	}
	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", monitoringLeaderLockKey).Scan(&acquired); err != nil || !acquired {
		conn.Release()
		return false
	}
	c.leaderConn = conn
	c.resetRestartState()
	c.maintenanceDone = false
	return true
}

func (c *Collector) releaseLeader(ctx context.Context) {
	if c.leaderConn == nil {
		return
	}
	_, _ = c.leaderConn.Exec(ctx, "SELECT pg_advisory_unlock($1)", monitoringLeaderLockKey)
	c.leaderConn.Release()
	c.leaderConn = nil
	c.resetRestartState()
	c.maintenanceDone = false
}

func (c *Collector) resetRestartState() {
	c.restartsHydrated = false
	c.containerRestarts = nil
	c.appRestartEvents = nil
}

// Run starts default cluster/container metric collection and partition maintenance until ctx is canceled.
func (c *Collector) Run(ctx context.Context) {
	if c.pool == nil || c.store == nil {
		return
	}
	defer c.releaseLeader(context.Background())

	if err := c.store.EnsurePartitions(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
		c.logger.Warn("monitoring_ensure_partitions_failed", "error", err)
	}

	maintenanceTicker := time.NewTicker(defaultMaintenanceInterval)
	defer maintenanceTicker.Stop()

	collectTicker := time.NewTicker(defaultCollectInterval)
	defer collectTicker.Stop()

	if c.ensureLeader(ctx) {
		c.runMaintenance(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-maintenanceTicker.C:
			if !c.ensureLeader(ctx) {
				continue
			}
			c.runMaintenance(ctx)
		case <-collectTicker.C:
			if c.ensureLeader(ctx) {
				if !c.maintenanceDone {
					c.runMaintenance(ctx)
				}
				c.collectOnce(ctx)
			}
		}
	}
}

func (c *Collector) runMaintenance(ctx context.Context) {
	now := time.Now().UTC()
	if err := c.store.EnsurePartitions(ctx, now); err != nil && ctx.Err() == nil {
		c.logger.Warn("monitoring_ensure_partitions_failed", "error", err)
	}
	if err := c.store.PurgeExpired(ctx, now); err != nil && ctx.Err() == nil {
		c.logger.Warn("monitoring_purge_expired_failed", "error", err)
	}
	c.maintenanceDone = true
}

func (c *Collector) collectOnce(ctx context.Context) {
	now := time.Now().UTC()
	if c.infra != nil {
		c.collectClusterMetrics(ctx, now)
		c.collectContainerMetrics(ctx, now)
	}
	c.collectEnvironmentMetrics(ctx, now)
	c.collectSystemMetrics(ctx, now)
}

func (c *Collector) collectClusterMetrics(ctx context.Context, now time.Time) {
	rows, err := c.pool.Query(ctx, `
		SELECT workspace_id::text, id::text, name, state
		FROM clusters
		WHERE detached_at IS NULL AND destroyed_at IS NULL`)
	if err != nil {
		return
	}
	defer rows.Close()

	type clusterRow struct {
		workspaceID string
		clusterID   string
		name        string
		state       string
	}
	var clusters []clusterRow
	for rows.Next() {
		var r clusterRow
		if rows.Scan(&r.workspaceID, &r.clusterID, &r.name, &r.state) == nil {
			clusters = append(clusters, r)
		}
	}

	for _, cl := range clusters {
		if ctx.Err() != nil {
			return
		}
		if !reachabilityObserved(cl.state) {
			continue
		}
		baseLabels := map[string]string{
			"cluster_id":   cl.clusterID,
			"cluster_name": cl.name,
		}
		client, err := c.infra.ClusterClientFor(ctx, cl.workspaceID, cl.clusterID)
		if err != nil {
			// Without an API address or credentials the cluster cannot be probed at all. The series
			// is still written, and the reason is recorded, so a blind spot never reads as healthy.
			c.ingestClusterReachable(ctx, cl.workspaceID, cl.clusterID, baseLabels, now, 0)
			c.recordClusterProbe(ctx, cl.workspaceID, cl.clusterID, infra.ClusterProbe{
				Outcome: infra.ClusterProbeNoCredentials,
				Detail:  "控制端没有可用的集群 API 凭据，无法探测",
			})
			continue
		}

		samples := make([]IngestSample, 0, 20)

		// Collect node readiness, counts, and allocatable capacity.
		var nodeList clusterNodeList
		callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
		status, callErr := client.Do(callCtx, http.MethodGet, "/api/v1/nodes", nil, &nodeList)
		cancel()
		reached := callErr == nil && status >= 200 && status < 300
		var nodes []infra.NodeObservation
		var capacityCPU, capacityMem float64
		if reached {
			// Count active pods scheduled on each node so cluster_nodes.pods stays current.
			podCounts := map[string]int{}
			podsCollected := false
			var podList struct {
				Items []struct {
					Spec struct {
						NodeName string `json:"nodeName"`
					} `json:"spec"`
					Status struct {
						Phase string `json:"phase"`
					} `json:"status"`
				} `json:"items"`
			}
			pCtx, pCancel := context.WithTimeout(ctx, client.Timeout())
			pStatus, pErr := client.Do(pCtx, http.MethodGet, "/api/v1/pods", nil, &podList)
			pCancel()
			if pErr == nil && pStatus >= 200 && pStatus < 300 {
				podsCollected = true
				for _, p := range podList.Items {
					if p.Spec.NodeName == "" || p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
						continue
					}
					podCounts[p.Spec.NodeName]++
				}
			}

			var readyCount int
			for _, n := range nodeList.Items {
				capacityCPU += parseKubeCPUMillicores(n.Status.Allocatable.CPU)
				capacityMem += parseKubeMemoryBytes(n.Status.Allocatable.Memory)
				ready := false
				for _, cond := range n.Status.Conditions {
					if cond.Type == "Ready" && cond.Status == "True" {
						ready = true
						break
					}
				}
				if ready {
					readyCount++
				}
				var podCount *int
				if podsCollected {
					count := podCounts[n.Metadata.Name]
					podCount = &count
				}
				nodes = append(nodes, infra.NodeObservation{
					Name:           n.Metadata.Name,
					Role:           nodeRole(n.Metadata.Labels),
					Ready:          ready,
					Schedulable:    !n.Spec.Unschedulable,
					KubeletVersion: n.Status.NodeInfo.KubeletVersion,
					CPUMillicores:  int(parseKubeCPUMillicores(n.Status.Capacity.CPU)),
					MemoryBytes:    int64(parseKubeMemoryBytes(n.Status.Capacity.Memory)),
					PodCount:       podCount,
				})
			}
			totalNodes := len(nodeList.Items)
			samples = append(samples,
				IngestSample{MetricName: "cluster_nodes_total", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: float64(totalNodes)},
				IngestSample{MetricName: "cluster_nodes_ready", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: float64(readyCount)},
				IngestSample{MetricName: "cluster_nodes_not_ready", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: float64(totalNodes - readyCount)},
			)
			if capacityCPU > 0 {
				samples = append(samples, IngestSample{MetricName: "cluster_cpu_capacity_millicores", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: capacityCPU})
			}
			if capacityMem > 0 {
				samples = append(samples, IngestSample{MetricName: "cluster_memory_capacity_bytes", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: capacityMem})
			}
		}
		reachable := 0.0
		if reached {
			reachable = 1.0
		}
		samples = append(samples, IngestSample{
			MetricName: "cluster_reachable", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes",
			Labels: baseLabels, Timestamp: now, Value: reachable,
		})

		// Collect node CPU/memory via metrics.k8s.io when available.
		var nodeMetrics struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Usage struct {
					CPU    string `json:"cpu"`
					Memory string `json:"memory"`
				} `json:"usage"`
			} `json:"items"`
		}
		mCtx, mCancel := context.WithTimeout(ctx, client.Timeout())
		mStatus, mErr := client.Do(mCtx, http.MethodGet, "/apis/metrics.k8s.io/v1beta1/nodes", nil, &nodeMetrics)
		mCancel()
		if reached && mErr == nil && mStatus >= 200 && mStatus < 300 && len(nodeMetrics.Items) > 0 {
			var totalCPU, totalMem float64
			for _, item := range nodeMetrics.Items {
				cpu := parseKubeCPUMillicores(item.Usage.CPU)
				mem := parseKubeMemoryBytes(item.Usage.Memory)
				totalCPU += cpu
				totalMem += mem
				nodeLabels := map[string]string{
					"cluster_id":   cl.clusterID,
					"cluster_name": cl.name,
					"node":         item.Metadata.Name,
				}
				samples = append(samples,
					IngestSample{MetricName: "cluster_node_cpu_millicores", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: nodeLabels, Timestamp: now, Value: cpu},
					IngestSample{MetricName: "cluster_node_memory_bytes", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: nodeLabels, Timestamp: now, Value: mem},
				)
			}
			samples = append(samples,
				IngestSample{MetricName: "cluster_cpu_millicores", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: totalCPU},
				IngestSample{MetricName: "cluster_memory_bytes", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: totalMem},
			)
			if capacityCPU > 0 {
				pct := math.Round((totalCPU/capacityCPU)*10000) / 100
				samples = append(samples, IngestSample{MetricName: "cluster_cpu_utilization_percent", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: pct})
			}
			if capacityMem > 0 {
				pct := math.Round((totalMem/capacityMem)*10000) / 100
				samples = append(samples, IngestSample{MetricName: "cluster_memory_utilization_percent", TargetKind: "cluster", TargetID: cl.clusterID, Plugin: "kubernetes", Labels: baseLabels, Timestamp: now, Value: pct})
			}
		}

		if _, err := c.store.Ingest(ctx, cl.workspaceID, samples); err != nil && ctx.Err() == nil {
			c.logger.Debug("monitoring_cluster_ingest_failed", "cluster_id", cl.clusterID, "error", err)
		}

		// The probe result is also the cluster's visible state: without this write-back the record
		// keeps whatever the last manual verification left behind.
		probe := infra.ClusterProbe{Nodes: nodes}
		switch {
		case reached:
			probe.Outcome = infra.ClusterProbeReachable
			probe.HTTPStatus = status
		case callErr != nil:
			probe.Outcome = infra.ClusterProbeUnreachable
			probe.Detail = "后台探测集群 API 失败：" + callErr.Error()
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			probe.Outcome = infra.ClusterProbeDenied
			probe.HTTPStatus = status
			probe.Detail = "集群 API 拒绝了平台凭据（HTTP " + strconv.Itoa(status) + "）"
		default:
			// The API answered, so the connection works and the cluster itself is in trouble.
			probe.Outcome = infra.ClusterProbeFaulted
			probe.HTTPStatus = status
			probe.Detail = "集群 API 返回异常状态（HTTP " + strconv.Itoa(status) + "）"
		}
		c.recordClusterProbe(ctx, cl.workspaceID, cl.clusterID, probe)
	}
}

// reachabilityStates lists the cluster states whose API is expected to answer. A cluster that is
// still installing, detaching or already gone has no API yet or any more, so it produces no
// reachability sample: an absent cluster must not look like an unreachable one.
var reachabilityStates = map[string]bool{
	"ready": true, "degraded": true, "unreachable": true, "failed": true,
}

// reachabilityObserved reports whether a cluster in this state is probed for reachability.
func reachabilityObserved(state string) bool { return reachabilityStates[state] }

// clusterNodeList is the subset of the cluster node response the collector reads.
type clusterNodeList struct {
	Items []struct {
		Metadata struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
		Spec struct {
			Unschedulable bool `json:"unschedulable"`
		} `json:"spec"`
		Status struct {
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
			} `json:"conditions"`
			Capacity struct {
				CPU    string `json:"cpu"`
				Memory string `json:"memory"`
			} `json:"capacity"`
			Allocatable struct {
				CPU    string `json:"cpu"`
				Memory string `json:"memory"`
			} `json:"allocatable"`
			NodeInfo struct {
				KubeletVersion string `json:"kubeletVersion"`
			} `json:"nodeInfo"`
		} `json:"status"`
	} `json:"items"`
}

// nodeRole reads the control-plane label used by kubeadm, k3s and rke2.
func nodeRole(labels map[string]string) string {
	if _, ok := labels["node-role.kubernetes.io/control-plane"]; ok {
		return "control_plane"
	}
	if _, ok := labels["node-role.kubernetes.io/master"]; ok {
		return "control_plane"
	}
	return "worker"
}

// ingestClusterReachable writes one reachability sample.
func (c *Collector) ingestClusterReachable(ctx context.Context, workspaceID, clusterID string, labels map[string]string, now time.Time, value float64) {
	sample := IngestSample{
		MetricName: "cluster_reachable", TargetKind: "cluster", TargetID: clusterID, Plugin: "kubernetes",
		Labels: labels, Timestamp: now, Value: value,
	}
	if _, err := c.store.Ingest(ctx, workspaceID, []IngestSample{sample}); err != nil && ctx.Err() == nil {
		c.logger.Debug("monitoring_cluster_ingest_failed", "cluster_id", clusterID, "error", err)
	}
}

// recordClusterProbe writes the probe result back to the cluster record; a failing write must not
// stop metric collection.
func (c *Collector) recordClusterProbe(ctx context.Context, workspaceID, clusterID string, probe infra.ClusterProbe) {
	if c.infra == nil {
		return
	}
	if err := c.infra.RecordClusterProbe(ctx, workspaceID, clusterID, probe); err != nil && ctx.Err() == nil {
		c.logger.Debug("monitoring_cluster_probe_write_failed", "cluster_id", clusterID, "error", err)
	}
}

func (c *Collector) collectContainerMetrics(ctx context.Context, now time.Time) {
	if !c.restartsHydrated {
		c.hydrateRestartState(ctx, now)
	}
	rows, err := c.pool.Query(ctx, `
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
		WHERE dt.state <> 'exited' AND coalesce(ec.namespace, '') <> ''`)
	if err != nil {
		return
	}
	defer rows.Close()

	type targetRow struct {
		workspaceID   string
		appID         string
		appName       string
		environmentID string
		clusterID     string
		namespace     string
	}
	var targets []targetRow
	for rows.Next() {
		var t targetRow
		if rows.Scan(&t.workspaceID, &t.appID, &t.appName, &t.environmentID, &t.clusterID, &t.namespace) == nil {
			targets = append(targets, t)
		}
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

		// Collect active (non-terminal) pod readiness and container restart counts.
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

		// Collect container CPU/memory usage via metrics.k8s.io when available.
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

// collectEnvironmentMetrics aggregates cluster health, workload readiness, restarts, and TLS certificate expiry per environment.
func (c *Collector) collectEnvironmentMetrics(ctx context.Context, now time.Time) {
	rows, err := c.pool.Query(ctx, `
		SELECT e.workspace_id::text, e.id::text, e.name,
		       count(DISTINCT ec.cluster_id) FILTER (WHERE ec.state = 'active' AND cl.detached_at IS NULL AND cl.destroyed_at IS NULL)::int AS clusters_total,
		       count(DISTINCT ec.cluster_id) FILTER (WHERE ec.state = 'active' AND cl.detached_at IS NULL AND cl.destroyed_at IS NULL AND cl.state IN ('degraded', 'unreachable', 'failed'))::int AS clusters_unhealthy,
		       count(DISTINCT a.id) FILTER (WHERE dt.state <> 'exited')::int AS apps_total
		FROM environments e
		LEFT JOIN environment_clusters ec ON ec.environment_id = e.id AND ec.workspace_id = e.workspace_id
		LEFT JOIN clusters cl ON cl.id = ec.cluster_id
		LEFT JOIN deployment_targets dt ON dt.environment_id = e.id AND dt.workspace_id = e.workspace_id
		LEFT JOIN apps a ON a.id = dt.app_id AND a.deleted_at IS NULL
		GROUP BY e.workspace_id, e.id, e.name`)
	if err != nil {
		return
	}
	defer rows.Close()

	type envRow struct {
		workspaceID       string
		envID             string
		envName           string
		clustersTotal     int
		clustersUnhealthy int
		appsTotal         int
	}
	var envs []envRow
	for rows.Next() {
		var r envRow
		if rows.Scan(&r.workspaceID, &r.envID, &r.envName, &r.clustersTotal, &r.clustersUnhealthy, &r.appsTotal) == nil {
			envs = append(envs, r)
		}
	}

	recentCutoff := now.Add(-5 * time.Minute)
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

		// Roll up active pod readiness and restarts from recent app metric series scoped to this environment,
		// deduplicating per deployment target and ignoring soft-deleted apps.
		var podsTotal, podsReady, restarts, restarts15m float64
		var hasPods bool
		if err := c.pool.QueryRow(ctx, `
			SELECT coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_pods_total'), 0),
			       coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_pods_ready'), 0),
			       coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_container_restarts'), 0),
			       coalesce(sum(last_value) FILTER (WHERE metric_name = 'app_container_restarts_15m'), 0),
			       count(*) FILTER (WHERE metric_name = 'app_pods_total') > 0
			FROM (
				SELECT DISTINCT ON (
					ms.metric_name,
					ms.target_id,
					coalesce(ms.labels->>'cluster_id', ''),
					coalesce(ms.labels->>'namespace', '')
				) ms.metric_name, ms.last_value
				FROM metric_series ms
				JOIN apps a ON a.workspace_id = ms.workspace_id AND a.id::text = ms.target_id AND a.deleted_at IS NULL
				WHERE ms.workspace_id = $1
				  AND ms.target_kind = 'app'
				  AND ms.labels->>'environment_id' = $2
				  AND ms.last_seen_at >= $3
				  AND ms.metric_name IN ('app_pods_total', 'app_pods_ready', 'app_container_restarts', 'app_container_restarts_15m')
				ORDER BY
					ms.metric_name,
					ms.target_id,
					coalesce(ms.labels->>'cluster_id', ''),
					coalesce(ms.labels->>'namespace', ''),
					ms.last_seen_at DESC
			) latest`,
			env.workspaceID, env.envID, recentCutoff).Scan(&podsTotal, &podsReady, &restarts, &restarts15m, &hasPods); err == nil && hasPods {
			samples = append(samples,
				IngestSample{MetricName: "env_pods_total", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: podsTotal},
				IngestSample{MetricName: "env_pods_ready", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: podsReady},
				IngestSample{MetricName: "env_container_restarts", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: restarts},
				IngestSample{MetricName: "env_container_restarts_15m", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents", Labels: labels, Timestamp: now, Value: restarts15m},
			)
			if podsTotal > 0 {
				pct := math.Round((podsReady/podsTotal)*10000) / 100
				samples = append(samples, IngestSample{
					MetricName: "env_pod_readiness_percent", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents",
					Labels: labels, Timestamp: now, Value: pct,
				})
			}
		}

		// Compute minimum days remaining among active TLS certificates attached to ingress routes in this environment.
		var minCertDays *float64
		if err := c.pool.QueryRow(ctx, `
			SELECT min(EXTRACT(EPOCH FROM (c.not_after - $3)) / 86400.0)
			FROM ingress_routes ir
			JOIN certificates c ON c.id = ir.certificate_id
			WHERE ir.workspace_id = $1
			  AND ir.environment_id = $2
			  AND c.not_after IS NOT NULL`,
			env.workspaceID, env.envID, now).Scan(&minCertDays); err == nil && minCertDays != nil {
			days := math.Round(*minCertDays*100) / 100
			samples = append(samples, IngestSample{
				MetricName: "env_cert_min_expiry_days", TargetKind: "environment", TargetID: env.envID, Plugin: "podgents",
				Labels: labels, Timestamp: now, Value: days,
			})
		}

		if _, err := c.store.Ingest(ctx, env.workspaceID, samples); err != nil && ctx.Err() == nil {
			c.logger.Debug("monitoring_env_ingest_failed", "environment_id", env.envID, "error", err)
		}
	}
}

// collectSystemMetrics emits PodGents platform business telemetry per workspace.
func (c *Collector) collectSystemMetrics(ctx context.Context, now time.Time) {
	rows, err := c.pool.Query(ctx, `SELECT id::text, name FROM workspaces WHERE deleted_at IS NULL`)
	if err != nil {
		return
	}
	defer rows.Close()

	type wsRow struct {
		id   string
		name string
	}
	var workspaces []wsRow
	for rows.Next() {
		var w wsRow
		if rows.Scan(&w.id, &w.name) == nil {
			workspaces = append(workspaces, w)
		}
	}

	windowStart := now.Add(-15 * time.Minute)
	for _, ws := range workspaces {
		if ctx.Err() != nil {
			return
		}
		labels := map[string]string{
			"workspace_id":   ws.id,
			"workspace_name": ws.name,
		}
		samples := make([]IngestSample, 0, 12)

		var machinesTotal, machinesOffline int
		if err := c.pool.QueryRow(ctx, `
			SELECT count(*)::int,
			       count(*) FILTER (WHERE daemon_state = 'offline')::int
			FROM machines
			WHERE workspace_id = $1 AND revoked_at IS NULL AND kind = 'user'`, ws.id).Scan(&machinesTotal, &machinesOffline); err == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_machines_total", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(machinesTotal)},
				IngestSample{MetricName: "podgents_machines_offline", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(machinesOffline)},
			)
		}

		var agentsTotal int
		if err := c.pool.QueryRow(ctx, `
			SELECT count(*)::int FROM agents WHERE workspace_id = $1 AND deleted_at IS NULL AND archived_at IS NULL`, ws.id).Scan(&agentsTotal); err == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_agents_total", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(agentsTotal)},
			)
		}

		var runsRunning, runsFinished15m, runsFailed15m int
		if err := c.pool.QueryRow(ctx, `
			SELECT count(*) FILTER (WHERE state IN ('queued', 'leased', 'running', 'waiting'))::int,
			       count(*) FILTER (WHERE updated_at >= $2 AND state IN ('succeeded', 'failed', 'unknown'))::int,
			       count(*) FILTER (WHERE updated_at >= $2 AND state IN ('failed', 'unknown'))::int
			FROM runs
			WHERE workspace_id = $1`, ws.id, windowStart).Scan(&runsRunning, &runsFinished15m, &runsFailed15m); err == nil {
			errRate := 0.0
			if runsFinished15m >= minRunErrorRateSamples {
				errRate = math.Round((float64(runsFailed15m)/float64(runsFinished15m))*10000) / 100
			}
			samples = append(samples,
				IngestSample{MetricName: "podgents_runs_running", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(runsRunning)},
				IngestSample{MetricName: "podgents_runs_failed_15m", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(runsFailed15m)},
				IngestSample{MetricName: "podgents_runs_error_rate_percent", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: errRate},
			)
		}

		var buildsFailed15m int
		if err := c.pool.QueryRow(ctx, `
			SELECT count(*)::int FROM app_builds
			WHERE workspace_id = $1 AND state = 'failed' AND updated_at >= $2`, ws.id, windowStart).Scan(&buildsFailed15m); err == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_builds_failed_15m", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(buildsFailed15m)},
			)
		}

		var releasesFailed15m int
		if err := c.pool.QueryRow(ctx, `
			SELECT count(*)::int FROM releases
			WHERE workspace_id = $1 AND state IN ('failed', 'partial') AND updated_at >= $2`, ws.id, windowStart).Scan(&releasesFailed15m); err == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_releases_failed_15m", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(releasesFailed15m)},
			)
		}

		var elevationsPending int
		if err := c.pool.QueryRow(ctx, `
			SELECT count(*)::int FROM operation_journal
			WHERE workspace_id = $1 AND state = 'requested' AND (expires_at IS NULL OR expires_at > $2)`, ws.id, now).Scan(&elevationsPending); err == nil {
			samples = append(samples,
				IngestSample{MetricName: "podgents_elevations_pending", TargetKind: "system", TargetID: ws.id, Plugin: "podgents", Labels: labels, Timestamp: now, Value: float64(elevationsPending)},
			)
		}

		if len(samples) > 0 {
			if _, err := c.store.Ingest(ctx, ws.id, samples); err != nil && ctx.Err() == nil {
				c.logger.Debug("monitoring_system_ingest_failed", "workspace_id", ws.id, "error", err)
			}
		}
	}
}

// pruneRestartState drops restart bookkeeping for apps that disappeared from the latest collection pass,
// keeping the in-memory maps bounded when apps are deleted or targets are re-provisioned.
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

// restartStateWorkspace returns the workspace segment of a restart bookkeeping key.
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

// recordAppRestarts15m tracks per-container restart increments over a 15-minute sliding window
// so pod deletions or rolling replacements never count as negative-diff resets.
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
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "n"), 64)
		if err == nil {
			return math.Round((v/1e6)*100) / 100
		}
	case strings.HasSuffix(s, "u"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "u"), 64)
		if err == nil {
			return math.Round((v/1e3)*100) / 100
		}
	case strings.HasSuffix(s, "m"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "m"), 64)
		if err == nil {
			return v
		}
	default:
		v, err := strconv.ParseFloat(s, 64)
		if err == nil {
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
			v, err := strconv.ParseFloat(strings.TrimSuffix(s, entry.suffix), 64)
			if err == nil {
				return v * entry.mult
			}
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err == nil {
		return v
	}
	return 0
}
