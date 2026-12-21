package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// GetKubeSummary collects a live snapshot of cluster topology, resource utilization, and health.
func (s *Service) GetKubeSummary(ctx context.Context, workspaceID, clusterID string) (KubeClusterSummary, error) {
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return KubeClusterSummary{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	return s.collectKubeSummary(callCtx, client)
}

func (s *Service) collectKubeSummary(ctx context.Context, client *ClusterClient) (KubeClusterSummary, error) {
	summary := KubeClusterSummary{
		ObservedAt:     s.now(),
		Namespaces:     []string{},
		Nodes:          []KubeTopologyNode{},
		RecentWarnings: []KubeEventItem{},
	}
	partial := map[string]string{}
	var mu sync.Mutex
	recordErr := func(key, detail string) {
		mu.Lock()
		partial[key] = detail
		mu.Unlock()
	}

	var (
		nodesPayload       []byte
		nodesStatus        int
		nodesErr           error
		nsPayload          []byte
		nsStatus           int
		podsPayload        []byte
		podsStatus         int
		deploysPayload     []byte
		deploysStatus      int
		stsPayload         []byte
		stsStatus          int
		dsPayload          []byte
		dsStatus           int
		eventsPayload      []byte
		eventsStatus       int
		nodeMetricsPayload []byte
		nodeMetricsStatus  int
	)

	var wg sync.WaitGroup
	fetch := func(path string, status *int, payload *[]byte, outErr *error, key string) {
		defer wg.Done()
		st, data, err := client.DoRaw(ctx, http.MethodGet, path, nil, "", 16<<20)
		*status = st
		*payload = data
		if outErr != nil {
			*outErr = err
		}
		if err != nil {
			recordErr(key, err.Error())
		} else if st == http.StatusForbidden {
			recordErr(key, "forbidden")
		} else if st == http.StatusUnauthorized {
			recordErr(key, "unauthorized")
		} else if st < 200 || st >= 300 {
			if key != "node_metrics" {
				recordErr(key, fmt.Sprintf("http_%d", st))
			}
		}
	}

	wg.Add(8)
	go fetch("/api/v1/nodes", &nodesStatus, &nodesPayload, &nodesErr, "nodes")
	go fetch("/api/v1/namespaces", &nsStatus, &nsPayload, nil, "namespaces")
	go fetch("/api/v1/pods", &podsStatus, &podsPayload, nil, "pods")
	go fetch("/apis/apps/v1/deployments", &deploysStatus, &deploysPayload, nil, "deployments")
	go fetch("/apis/apps/v1/statefulsets", &stsStatus, &stsPayload, nil, "statefulsets")
	go fetch("/apis/apps/v1/daemonsets", &dsStatus, &dsPayload, nil, "daemonsets")
	go fetch("/api/v1/events", &eventsStatus, &eventsPayload, nil, "events")
	go fetch("/apis/metrics.k8s.io/v1beta1/nodes", &nodeMetricsStatus, &nodeMetricsPayload, nil, "node_metrics")
	wg.Wait()

	if nodesErr != nil {
		return KubeClusterSummary{}, v1.NewAPIError(v1.ErrClusterUnreachable, map[string]any{
			"reason": "cluster_unreachable",
			"detail": nodesErr.Error(),
		})
	}
	if nodesStatus == http.StatusUnauthorized {
		return KubeClusterSummary{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason": "cluster_unauthorized",
			"detail": kubeStatusMessage(nodesPayload),
		})
	}

	// Parse node metrics when metrics-server is installed.
	nodeMetrics := map[string]KubeResourceTotals{}
	if nodeMetricsStatus >= 200 && nodeMetricsStatus < 300 && len(nodeMetricsPayload) > 0 {
		var metricsList struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Usage map[string]string `json:"usage"`
			} `json:"items"`
		}
		if json.Unmarshal(nodeMetricsPayload, &metricsList) == nil && len(metricsList.Items) > 0 {
			summary.MetricsAvailable = true
			var totalCPU, totalMem int64
			for _, item := range metricsList.Items {
				cpu := parseCPUQuantity(item.Usage["cpu"])
				mem := parseMemory(item.Usage["memory"])
				nodeMetrics[item.Metadata.Name] = KubeResourceTotals{CPUMillicores: cpu, MemoryBytes: mem}
				totalCPU += cpu
				totalMem += mem
			}
			summary.Usage = &KubeResourceTotals{CPUMillicores: totalCPU, MemoryBytes: totalMem}
		}
	}

	if nsStatus >= 200 && nsStatus < 300 && len(nsPayload) > 0 {
		var list rawObjectList
		if json.Unmarshal(nsPayload, &list) == nil {
			names := make([]string, 0, len(list.Items))
			for _, item := range list.Items {
				if name := nestedString(item, "metadata", "name"); name != "" {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			summary.Namespaces = names
			summary.Counts.Namespaces = len(names)
		}
	}

	podsByNode := map[string][]KubeTopologyPod{}
	if podsStatus >= 200 && podsStatus < 300 && len(podsPayload) > 0 {
		var list rawObjectList
		if json.Unmarshal(podsPayload, &list) == nil {
			summary.Counts.PodsTotal = len(list.Items)
			for _, item := range list.Items {
				podInfo := summarizePod(item, nil)
				phase, _ := podInfo["phase"].(string)
				ready, _ := podInfo["ready"].(bool)
				restarts, _ := podInfo["restarts"].(int)
				waiting, _ := podInfo["waiting_reason"].(string)
				switch phase {
				case "Running":
					if waiting != "" {
						summary.Counts.PodsFailed++
					} else {
						summary.Counts.PodsRunning++
					}
				case "Pending":
					if waiting != "" && waiting != "ContainerCreating" && waiting != "PodInitializing" {
						summary.Counts.PodsFailed++
					} else {
						summary.Counts.PodsPending++
					}
				case "Failed":
					summary.Counts.PodsFailed++
				case "Succeeded":
					summary.Counts.PodsSucceeded++
				default:
					summary.Counts.PodsPending++
				}
				if nodeName, _ := podInfo["node"].(string); nodeName != "" {
					podsByNode[nodeName] = append(podsByNode[nodeName], KubeTopologyPod{
						Name:          stringFrom(podInfo["name"]),
						Namespace:     stringFrom(podInfo["namespace"]),
						Phase:         phase,
						Ready:         ready,
						Restarts:      restarts,
						WaitingReason: waiting,
					})
				}
			}
		}
	}

	if nodesStatus >= 200 && nodesStatus < 300 && len(nodesPayload) > 0 {
		var list rawObjectList
		if json.Unmarshal(nodesPayload, &list) == nil {
			summary.Counts.NodesTotal = len(list.Items)
			nodes := make([]KubeTopologyNode, 0, len(list.Items))
			for _, item := range list.Items {
				topo := buildTopologyNode(item, podsByNode, nodeMetrics)
				if topo.Ready {
					summary.Counts.NodesReady++
				}
				summary.Capacity.CPUMillicores += topo.CapacityCPU
				summary.Capacity.MemoryBytes += topo.CapacityMemory
				summary.Capacity.Pods += topo.CapacityPods
				summary.Allocatable.CPUMillicores += topo.AllocatableCPU
				summary.Allocatable.MemoryBytes += topo.AllocatableMemory
				nodes = append(nodes, topo)
			}
			sort.Slice(nodes, func(i, j int) bool {
				if nodes[i].Role != nodes[j].Role {
					return nodes[i].Role == "control_plane"
				}
				return nodes[i].Name < nodes[j].Name
			})
			summary.Nodes = nodes
		}
	}

	if deploysStatus >= 200 && deploysStatus < 300 && len(deploysPayload) > 0 {
		var list rawObjectList
		if json.Unmarshal(deploysPayload, &list) == nil {
			summary.Counts.DeploymentsTotal = len(list.Items)
			for _, item := range list.Items {
				desired := int64From(nestedValue(item, "spec", "replicas"), 1)
				ready := int64From(nestedValue(item, "status", "readyReplicas"), 0)
				if desired == 0 || ready >= desired {
					summary.Counts.DeploymentsReady++
				}
			}
		}
	}
	if stsStatus >= 200 && stsStatus < 300 && len(stsPayload) > 0 {
		var list rawObjectList
		if json.Unmarshal(stsPayload, &list) == nil {
			summary.Counts.StatefulSetsTotal = len(list.Items)
			for _, item := range list.Items {
				desired := int64From(nestedValue(item, "spec", "replicas"), 1)
				ready := int64From(nestedValue(item, "status", "readyReplicas"), 0)
				if desired == 0 || ready >= desired {
					summary.Counts.StatefulSetsReady++
				}
			}
		}
	}
	if dsStatus >= 200 && dsStatus < 300 && len(dsPayload) > 0 {
		var list rawObjectList
		if json.Unmarshal(dsPayload, &list) == nil {
			summary.Counts.DaemonSetsTotal = len(list.Items)
			for _, item := range list.Items {
				desired := int64From(nestedValue(item, "status", "desiredNumberScheduled"), 0)
				ready := int64From(nestedValue(item, "status", "numberReady"), 0)
				if ready >= desired {
					summary.Counts.DaemonSetsReady++
				}
			}
		}
	}

	if eventsStatus >= 200 && eventsStatus < 300 && len(eventsPayload) > 0 {
		events := parseEventItems(eventsPayload)
		warnings := make([]KubeEventItem, 0)
		for _, event := range events {
			if strings.EqualFold(event.Type, "Warning") {
				warnings = append(warnings, event)
			}
		}
		summary.Counts.WarningEvents = len(warnings)
		if len(warnings) > 10 {
			warnings = warnings[:10]
		}
		summary.RecentWarnings = warnings
	}

	if len(partial) > 0 {
		summary.PartialErrors = partial
	}
	return summary, nil
}
