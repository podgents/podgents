package monitoring

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (c *Collector) collectClusterMetrics(ctx context.Context, now time.Time) {
	type clusterRow struct {
		workspaceID string
		clusterID   string
		name        string
		state       string
	}
	clusters, err := sqlkit.QueryAll(ctx, c.pool, `
		SELECT workspace_id::text, id::text, name, state
		FROM clusters
		WHERE detached_at IS NULL AND destroyed_at IS NULL`, func(r sqlkit.Scanner) (clusterRow, error) {
		var item clusterRow
		err := r.Scan(&item.workspaceID, &item.clusterID, &item.name, &item.state)
		return item, err
	})
	if err != nil {
		return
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
			probe.Outcome = infra.ClusterProbeFaulted
			probe.HTTPStatus = status
			probe.Detail = "集群 API 返回异常状态（HTTP " + strconv.Itoa(status) + "）"
		}
		c.recordClusterProbe(ctx, cl.workspaceID, cl.clusterID, probe)
	}
}

// reachabilityStates lists the cluster states whose API is expected to answer.
var reachabilityStates = map[string]bool{
	"ready": true, "degraded": true, "unreachable": true, "failed": true,
}

func reachabilityObserved(state string) bool { return reachabilityStates[state] }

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

func nodeRole(labels map[string]string) string {
	if _, ok := labels["node-role.kubernetes.io/control-plane"]; ok {
		return "control_plane"
	}
	if _, ok := labels["node-role.kubernetes.io/master"]; ok {
		return "control_plane"
	}
	return "worker"
}

func (c *Collector) ingestClusterReachable(ctx context.Context, workspaceID, clusterID string, labels map[string]string, now time.Time, value float64) {
	sample := IngestSample{
		MetricName: "cluster_reachable", TargetKind: "cluster", TargetID: clusterID, Plugin: "kubernetes",
		Labels: labels, Timestamp: now, Value: value,
	}
	if _, err := c.store.Ingest(ctx, workspaceID, []IngestSample{sample}); err != nil && ctx.Err() == nil {
		c.logger.Debug("monitoring_cluster_ingest_failed", "cluster_id", clusterID, "error", err)
	}
}

func (c *Collector) recordClusterProbe(ctx context.Context, workspaceID, clusterID string, probe infra.ClusterProbe) {
	if c.infra == nil {
		return
	}
	if err := c.infra.RecordClusterProbe(ctx, workspaceID, clusterID, probe); err != nil && ctx.Err() == nil {
		c.logger.Debug("monitoring_cluster_probe_write_failed", "cluster_id", clusterID, "error", err)
	}
}
