package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Kube workbench provides direct, audited read and write access to live Kubernetes resources
// through the cluster's encrypted credentials without exposing raw credentials to clients.

var kubeNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

type kubeResourceSpec struct {
	Key        string
	APIVersion string
	Kind       string
	BasePath   string
	Plural     string
	Namespaced bool
}

var kubeResourceSpecs = map[string]kubeResourceSpec{
	"namespaces":   {Key: "namespaces", APIVersion: "v1", Kind: "Namespace", BasePath: "/api/v1", Plural: "namespaces", Namespaced: false},
	"nodes":        {Key: "nodes", APIVersion: "v1", Kind: "Node", BasePath: "/api/v1", Plural: "nodes", Namespaced: false},
	"pods":         {Key: "pods", APIVersion: "v1", Kind: "Pod", BasePath: "/api/v1", Plural: "pods", Namespaced: true},
	"deployments":  {Key: "deployments", APIVersion: "apps/v1", Kind: "Deployment", BasePath: "/apis/apps/v1", Plural: "deployments", Namespaced: true},
	"statefulsets": {Key: "statefulsets", APIVersion: "apps/v1", Kind: "StatefulSet", BasePath: "/apis/apps/v1", Plural: "statefulsets", Namespaced: true},
	"daemonsets":   {Key: "daemonsets", APIVersion: "apps/v1", Kind: "DaemonSet", BasePath: "/apis/apps/v1", Plural: "daemonsets", Namespaced: true},
	"jobs":         {Key: "jobs", APIVersion: "batch/v1", Kind: "Job", BasePath: "/apis/batch/v1", Plural: "jobs", Namespaced: true},
	"cronjobs":     {Key: "cronjobs", APIVersion: "batch/v1", Kind: "CronJob", BasePath: "/apis/batch/v1", Plural: "cronjobs", Namespaced: true},
	"services":     {Key: "services", APIVersion: "v1", Kind: "Service", BasePath: "/api/v1", Plural: "services", Namespaced: true},
	"ingresses":    {Key: "ingresses", APIVersion: "networking.k8s.io/v1", Kind: "Ingress", BasePath: "/apis/networking.k8s.io/v1", Plural: "ingresses", Namespaced: true},
	"configmaps":   {Key: "configmaps", APIVersion: "v1", Kind: "ConfigMap", BasePath: "/api/v1", Plural: "configmaps", Namespaced: true},
	"secrets":      {Key: "secrets", APIVersion: "v1", Kind: "Secret", BasePath: "/api/v1", Plural: "secrets", Namespaced: true},
	"pvcs":         {Key: "pvcs", APIVersion: "v1", Kind: "PersistentVolumeClaim", BasePath: "/api/v1", Plural: "persistentvolumeclaims", Namespaced: true},
	"events":       {Key: "events", APIVersion: "v1", Kind: "Event", BasePath: "/api/v1", Plural: "events", Namespaced: true},
}

var kubeApplySpecs = map[string]kubeResourceSpec{
	"v1/Namespace":                 kubeResourceSpecs["namespaces"],
	"v1/Pod":                       kubeResourceSpecs["pods"],
	"apps/v1/Deployment":           kubeResourceSpecs["deployments"],
	"apps/v1/StatefulSet":          kubeResourceSpecs["statefulsets"],
	"apps/v1/DaemonSet":            kubeResourceSpecs["daemonsets"],
	"batch/v1/Job":                 kubeResourceSpecs["jobs"],
	"batch/v1/CronJob":             kubeResourceSpecs["cronjobs"],
	"v1/Service":                   kubeResourceSpecs["services"],
	"networking.k8s.io/v1/Ingress": kubeResourceSpecs["ingresses"],
	"v1/ConfigMap":                 kubeResourceSpecs["configmaps"],
	"v1/Secret":                    kubeResourceSpecs["secrets"],
	"v1/PersistentVolumeClaim":     kubeResourceSpecs["pvcs"],
}

var protectedNamespaces = map[string]bool{
	"default":         true,
	"kube-system":     true,
	"kube-public":     true,
	"kube-node-lease": true,
}

// systemProtectedNamespaces blocks accidental YAML apply writes into Kubernetes system namespaces.
var systemProtectedNamespaces = map[string]bool{
	"kube-system":     true,
	"kube-public":     true,
	"kube-node-lease": true,
}

func (s kubeResourceSpec) listPath(namespace string) string {
	if s.Namespaced && namespace != "" && namespace != "_all" {
		return s.BasePath + "/namespaces/" + url.PathEscape(namespace) + "/" + s.Plural
	}
	return s.BasePath + "/" + s.Plural
}

func (s kubeResourceSpec) itemPath(namespace, name string) string {
	if s.Namespaced {
		return s.BasePath + "/namespaces/" + url.PathEscape(namespace) + "/" + s.Plural + "/" + url.PathEscape(name)
	}
	return s.BasePath + "/" + s.Plural + "/" + url.PathEscape(name)
}

// KubeClusterSummary aggregates live cluster telemetry, resource counts, node topology, and warnings.
type KubeClusterSummary struct {
	ObservedAt       time.Time           `json:"observed_at"`
	MetricsAvailable bool                `json:"metrics_available"`
	Counts           KubeClusterCounts   `json:"counts"`
	Capacity         KubeResourceTotals  `json:"capacity"`
	Allocatable      KubeResourceTotals  `json:"allocatable"`
	Usage            *KubeResourceTotals `json:"usage,omitempty"`
	Namespaces       []string            `json:"namespaces"`
	Nodes            []KubeTopologyNode  `json:"nodes"`
	RecentWarnings   []KubeEventItem     `json:"recent_warnings"`
	PartialErrors    map[string]string   `json:"partial_errors,omitempty"`
}

// KubeClusterCounts holds live resource health counts across the cluster.
type KubeClusterCounts struct {
	Namespaces        int `json:"namespaces"`
	NodesTotal        int `json:"nodes_total"`
	NodesReady        int `json:"nodes_ready"`
	PodsTotal         int `json:"pods_total"`
	PodsRunning       int `json:"pods_running"`
	PodsPending       int `json:"pods_pending"`
	PodsFailed        int `json:"pods_failed"`
	PodsSucceeded     int `json:"pods_succeeded"`
	DeploymentsTotal  int `json:"deployments_total"`
	DeploymentsReady  int `json:"deployments_ready"`
	StatefulSetsTotal int `json:"statefulsets_total"`
	StatefulSetsReady int `json:"statefulsets_ready"`
	DaemonSetsTotal   int `json:"daemonsets_total"`
	DaemonSetsReady   int `json:"daemonsets_ready"`
	WarningEvents     int `json:"warning_events"`
}

// KubeResourceTotals represents aggregate CPU, memory, and pod capacity or usage.
type KubeResourceTotals struct {
	CPUMillicores int64 `json:"cpu_millicores"`
	MemoryBytes   int64 `json:"memory_bytes"`
	Pods          int64 `json:"pods,omitempty"`
}

// KubeTopologyPod is a lightweight pod representation shown on a node topology card.
type KubeTopologyPod struct {
	Name          string `json:"name"`
	Namespace     string `json:"namespace"`
	Phase         string `json:"phase"`
	Ready         bool   `json:"ready"`
	Restarts      int    `json:"restarts"`
	WaitingReason string `json:"waiting_reason,omitempty"`
}

// KubeTopologyNode describes one live Kubernetes node with capacity, usage, conditions, and pods.
type KubeTopologyNode struct {
	Name              string            `json:"name"`
	Role              string            `json:"role"`
	Ready             bool              `json:"ready"`
	Schedulable       bool              `json:"schedulable"`
	InternalIP        string            `json:"internal_ip,omitempty"`
	KubeletVersion    string            `json:"kubelet_version,omitempty"`
	OSImage           string            `json:"os_image,omitempty"`
	ContainerRuntime  string            `json:"container_runtime,omitempty"`
	CapacityCPU       int64             `json:"capacity_cpu_millicores"`
	CapacityMemory    int64             `json:"capacity_memory_bytes"`
	CapacityPods      int64             `json:"capacity_pods"`
	AllocatableCPU    int64             `json:"allocatable_cpu_millicores"`
	AllocatableMemory int64             `json:"allocatable_memory_bytes"`
	UsageCPU          *int64            `json:"usage_cpu_millicores,omitempty"`
	UsageMemory       *int64            `json:"usage_memory_bytes,omitempty"`
	PodCount          int               `json:"pod_count"`
	Pods              []KubeTopologyPod `json:"pods"`
	Conditions        []string          `json:"conditions,omitempty"`
	TaintCount        int               `json:"taint_count"`
	CreatedAt         string            `json:"created_at,omitempty"`
}

// KubeEventItem is a normalized Kubernetes Event.
type KubeEventItem struct {
	Name           string `json:"name"`
	Namespace      string `json:"namespace"`
	Type           string `json:"type"`
	Reason         string `json:"reason"`
	Message        string `json:"message"`
	InvolvedKind   string `json:"involved_kind"`
	InvolvedName   string `json:"involved_name"`
	InvolvedNS     string `json:"involved_namespace,omitempty"`
	Count          int    `json:"count"`
	Source         string `json:"source,omitempty"`
	FirstTimestamp string `json:"first_timestamp,omitempty"`
	LastTimestamp  string `json:"last_timestamp,omitempty"`
}

// KubeResourceList is the uniform response envelope for resource table listings.
type KubeResourceList struct {
	Kind             string           `json:"kind"`
	Namespace        string           `json:"namespace,omitempty"`
	MetricsAvailable bool             `json:"metrics_available,omitempty"`
	Items            []map[string]any `json:"items"`
}

// KubeResourceDetail holds one resource's YAML, structured JSON, and related events.
type KubeResourceDetail struct {
	Kind           string          `json:"kind"`
	Namespace      string          `json:"namespace,omitempty"`
	Name           string          `json:"name"`
	YAML           string          `json:"yaml"`
	Object         map[string]any  `json:"object"`
	Events         []KubeEventItem `json:"events"`
	SecretRedacted bool            `json:"secret_redacted,omitempty"`
}

// KubeResourceUpdateInput carries a YAML edit for an existing Kubernetes resource.
type KubeResourceUpdateInput struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	YAML      string `json:"yaml"`
}

// KubeApplyInput carries one or more YAML manifests separated by "---".
type KubeApplyInput struct {
	YAML             string `json:"yaml"`
	DefaultNamespace string `json:"default_namespace,omitempty"`
	DryRun           bool   `json:"dry_run,omitempty"`
}

// KubeApplyItemResult reports the per-document outcome of applying YAML.
type KubeApplyItemResult struct {
	APIVersion string `json:"api_version"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	Action     string `json:"action"` // created | updated | error
	DryRun     bool   `json:"dry_run,omitempty"`
	Error      string `json:"error,omitempty"`
}

// KubeWorkloadScaleInput scales a Deployment or StatefulSet.
type KubeWorkloadScaleInput struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Replicas  int    `json:"replicas"`
}

// KubeWorkloadRestartInput triggers a rolling restart on a Deployment, StatefulSet, or DaemonSet.
type KubeWorkloadRestartInput struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// KubeNodeCordonInput toggles node schedulability.
type KubeNodeCordonInput struct {
	NodeName      string `json:"node_name"`
	Unschedulable bool   `json:"unschedulable"`
}

// KubeNamespaceCreateInput creates a Kubernetes Namespace.
type KubeNamespaceCreateInput struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
}

// KubeCronJobTriggerInput manually creates a Job from a CronJob template.
type KubeCronJobTriggerInput struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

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

	// If even /api/v1/nodes failed with a transport error, surface cluster unreachable directly.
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

	// Parse node metrics first if available.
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

	// Parse namespaces.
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

	// Parse pods and group by node for the topology view.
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
				nodeName, _ := podInfo["node"].(string)
				if nodeName != "" {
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

	// Parse nodes.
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

	// Parse workload counts.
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

	// Parse recent warning events.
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

// ListKubeResources queries and normalizes one Kubernetes resource collection.
func (s *Service) ListKubeResources(ctx context.Context, workspaceID, clusterID, kind, namespace, labelSelector, fieldSelector string) (KubeResourceList, error) {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return KubeResourceList{}, errInvalid("kind", "unsupported_resource_kind")
	}
	ns := strings.TrimSpace(namespace)
	if ns == "_all" {
		ns = ""
	}
	if ns != "" && validateNamespace(ns) != nil {
		return KubeResourceList{}, errInvalid("namespace", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return KubeResourceList{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	return s.listKubeResourcesWithClient(callCtx, client, spec, ns, strings.TrimSpace(labelSelector), strings.TrimSpace(fieldSelector))
}

func (s *Service) listKubeResourcesWithClient(ctx context.Context, client *ClusterClient, spec kubeResourceSpec, namespace, labelSelector, fieldSelector string) (KubeResourceList, error) {
	path := spec.listPath(namespace)
	params := url.Values{}
	if labelSelector != "" {
		params.Set("labelSelector", labelSelector)
	}
	if fieldSelector != "" {
		params.Set("fieldSelector", fieldSelector)
	}
	if encoded := params.Encode(); encoded != "" {
		path += "?" + encoded
	}

	// Fetch live metrics alongside pods or nodes when requested.
	var metricsMap map[string]KubeResourceTotals
	metricsAvailable := false
	var wg sync.WaitGroup
	if spec.Key == "pods" || spec.Key == "nodes" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			metricsPath := "/apis/metrics.k8s.io/v1beta1/nodes"
			if spec.Key == "pods" {
				if namespace != "" {
					metricsPath = "/apis/metrics.k8s.io/v1beta1/namespaces/" + url.PathEscape(namespace) + "/pods"
				} else {
					metricsPath = "/apis/metrics.k8s.io/v1beta1/pods"
				}
			}
			st, data, err := client.DoRaw(ctx, http.MethodGet, metricsPath, nil, "", 8<<20)
			if err == nil && st >= 200 && st < 300 && len(data) > 0 {
				parsed := parseMetricsMap(spec.Key, data)
				if len(parsed) > 0 {
					metricsMap = parsed
					metricsAvailable = true
				}
			}
		}()
	}

	status, payload, err := client.DoRaw(ctx, http.MethodGet, path, nil, "", 16<<20)
	wg.Wait()
	if err != nil {
		return KubeResourceList{}, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return KubeResourceList{}, kubeHTTPError(status, payload, spec.Key)
	}

	if spec.Key == "events" {
		events := parseEventItems(payload)
		items := make([]map[string]any, 0, len(events))
		for _, event := range events {
			items = append(items, map[string]any{
				"name":               event.Name,
				"namespace":          event.Namespace,
				"type":               event.Type,
				"reason":             event.Reason,
				"message":            event.Message,
				"involved_kind":      event.InvolvedKind,
				"involved_name":      event.InvolvedName,
				"involved_namespace": event.InvolvedNS,
				"count":              event.Count,
				"source":             event.Source,
				"first_timestamp":    event.FirstTimestamp,
				"last_timestamp":     event.LastTimestamp,
			})
		}
		return KubeResourceList{Kind: spec.Key, Namespace: namespace, Items: items}, nil
	}

	var list rawObjectList
	if err := json.Unmarshal(payload, &list); err != nil {
		return KubeResourceList{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "cluster_response_invalid",
			"detail": err.Error(),
		})
	}

	items := make([]map[string]any, 0, len(list.Items))
	for _, raw := range list.Items {
		items = append(items, summarizeResource(spec.Key, raw, metricsMap))
	}
	return KubeResourceList{
		Kind:             spec.Key,
		Namespace:        namespace,
		MetricsAvailable: metricsAvailable,
		Items:            items,
	}, nil
}

// GetKubeResource returns a single Kubernetes resource's clean YAML, structured object, and related events.
// Plaintext Secret reads record an audit entry.
func (s *Service) GetKubeResource(ctx context.Context, workspaceID, clusterID, actorID, kind, namespace, name string, revealSecrets bool, meta RequestMeta) (KubeResourceDetail, error) {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return KubeResourceDetail{}, errInvalid("kind", "unsupported_resource_kind")
	}
	ns := strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)
	if !validateKubeIdentifier(name) {
		return KubeResourceDetail{}, errInvalid("name", "invalid")
	}
	if spec.Namespaced && validateNamespace(ns) != nil {
		return KubeResourceDetail{}, errInvalid("namespace", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return KubeResourceDetail{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	detail, err := s.getKubeResourceWithClient(callCtx, client, spec, ns, name, revealSecrets)
	if err != nil {
		return KubeResourceDetail{}, err
	}
	if spec.Key == "secrets" && revealSecrets {
		s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.secret_read", clusterID, map[string]any{
			"namespace": ns, "name": name,
		}, meta)
	}
	return detail, nil
}

func (s *Service) getKubeResourceWithClient(ctx context.Context, client *ClusterClient, spec kubeResourceSpec, namespace, name string, revealSecrets bool) (KubeResourceDetail, error) {
	status, payload, err := client.DoRaw(ctx, http.MethodGet, spec.itemPath(namespace, name), nil, "", 4<<20)
	if err != nil {
		return KubeResourceDetail{}, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return KubeResourceDetail{}, kubeHTTPError(status, payload, spec.Key)
	}
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil {
		return KubeResourceDetail{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "cluster_response_invalid",
			"detail": err.Error(),
		})
	}
	if meta, ok := obj["metadata"].(map[string]any); ok {
		delete(meta, "managedFields")
	}
	redacted := false
	if spec.Key == "secrets" && !revealSecrets {
		redacted = redactSecretObject(obj)
	}
	yamlBytes, err := marshalCleanYAML(obj)
	if err != nil {
		return KubeResourceDetail{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "yaml_encode_failed"})
	}

	// Best-effort fetch of events referencing this object.
	relatedEvents := []KubeEventItem{}
	if spec.Key != "events" {
		evPath := "/api/v1/events"
		if spec.Namespaced && namespace != "" {
			evPath = "/api/v1/namespaces/" + url.PathEscape(namespace) + "/events"
		}
		evPath += "?fieldSelector=" + url.QueryEscape("involvedObject.name="+name+",involvedObject.kind="+spec.Kind)
		if evStatus, evPayload, evErr := client.DoRaw(ctx, http.MethodGet, evPath, nil, "", 2<<20); evErr == nil && evStatus >= 200 && evStatus < 300 {
			relatedEvents = parseEventItems(evPayload)
			if len(relatedEvents) > 30 {
				relatedEvents = relatedEvents[:30]
			}
		}
	}

	return KubeResourceDetail{
		Kind:           spec.Key,
		Namespace:      namespace,
		Name:           name,
		YAML:           string(yamlBytes),
		Object:         obj,
		Events:         relatedEvents,
		SecretRedacted: redacted,
	}, nil
}

// UpdateKubeResource updates an existing resource from edited YAML and records an audit entry.
func (s *Service) UpdateKubeResource(ctx context.Context, workspaceID, clusterID, actorID string, in KubeResourceUpdateInput, meta RequestMeta) (KubeResourceDetail, error) {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(in.Kind))]
	if !ok || spec.Key == "events" {
		return KubeResourceDetail{}, errInvalid("kind", "unsupported_resource_kind")
	}
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if !validateKubeIdentifier(name) {
		return KubeResourceDetail{}, errInvalid("name", "invalid")
	}
	if spec.Namespaced && validateNamespace(ns) != nil {
		return KubeResourceDetail{}, errInvalid("namespace", "invalid")
	}
	if strings.TrimSpace(in.YAML) == "" {
		return KubeResourceDetail{}, errInvalid("yaml", "required")
	}
	obj, err := parseYAMLObject([]byte(in.YAML))
	if err != nil {
		return KubeResourceDetail{}, errInvalid("yaml", err.Error())
	}
	if objName := nestedString(obj, "metadata", "name"); objName != "" && objName != name {
		return KubeResourceDetail{}, errInvalid("yaml", "metadata_name_mismatch")
	}
	if spec.Namespaced {
		if objNS := nestedString(obj, "metadata", "namespace"); objNS != "" && objNS != ns {
			return KubeResourceDetail{}, errInvalid("yaml", "metadata_namespace_mismatch")
		}
	}
	body, err := json.Marshal(obj)
	if err != nil {
		return KubeResourceDetail{}, errInvalid("yaml", "json_encode_failed")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return KubeResourceDetail{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPut, spec.itemPath(ns, name), body, "application/json", 4<<20)
	if err != nil {
		return KubeResourceDetail{}, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return KubeResourceDetail{}, kubeHTTPError(status, payload, spec.Key)
	}
	auditAction := "infra.k8s.resource_update"
	if spec.Key == "secrets" {
		auditAction = "infra.k8s.secret_update"
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, auditAction, clusterID, map[string]any{
		"kind": spec.Key, "namespace": ns, "name": name,
	}, meta)
	return s.getKubeResourceWithClient(callCtx, client, spec, ns, name, true)
}

// ApplyKubeYAML parses multi-document YAML manifests and creates, updates, or dry-run previews each resource in the cluster.
func (s *Service) ApplyKubeYAML(ctx context.Context, workspaceID, clusterID, actorID string, in KubeApplyInput, meta RequestMeta) ([]KubeApplyItemResult, error) {
	rawYAML := strings.TrimSpace(in.YAML)
	if rawYAML == "" {
		return nil, errInvalid("yaml", "required")
	}
	if len(rawYAML) > 1<<20 {
		return nil, errInvalid("yaml", "too_large")
	}
	defaultNS := strings.TrimSpace(in.DefaultNamespace)
	if defaultNS == "" || defaultNS == "_all" {
		defaultNS = "default"
	}
	if validateNamespace(defaultNS) != nil {
		return nil, errInvalid("default_namespace", "invalid")
	}
	docs, err := parseMultiYAMLObjects([]byte(rawYAML))
	if err != nil {
		return nil, errInvalid("yaml", err.Error())
	}
	if len(docs) == 0 {
		return nil, errInvalid("yaml", "no_documents")
	}
	if len(docs) > 50 {
		return nil, errInvalid("yaml", "too_many_documents")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout()*2)
	defer cancel()
	results := s.applyKubeDocsWithClient(callCtx, client, docs, defaultNS, in.DryRun)

	if !in.DryRun {
		appliedSummary := make([]map[string]any, 0, len(results))
		for _, r := range results {
			appliedSummary = append(appliedSummary, map[string]any{
				"kind": r.Kind, "namespace": r.Namespace, "name": r.Name, "action": r.Action,
			})
		}
		s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.apply", clusterID, map[string]any{
			"count": len(results), "results": appliedSummary,
		}, meta)
	}
	return results, nil
}

// YAMLContainsSecret reports whether any document in rawYAML declares a Kubernetes Secret.
func YAMLContainsSecret(rawYAML string) (bool, error) {
	trimmed := strings.TrimSpace(rawYAML)
	if trimmed == "" {
		return false, nil
	}
	docs, err := parseMultiYAMLObjects([]byte(trimmed))
	if err != nil {
		return false, errInvalid("yaml", err.Error())
	}
	for _, doc := range docs {
		if strings.EqualFold(strings.TrimSpace(stringFrom(doc["kind"])), "Secret") {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) applyKubeDocsWithClient(ctx context.Context, client *ClusterClient, docs []map[string]any, defaultNS string, dryRun bool) []KubeApplyItemResult {
	results := make([]KubeApplyItemResult, 0, len(docs))
	for _, doc := range docs {
		apiVersion := strings.TrimSpace(stringFrom(doc["apiVersion"]))
		kind := strings.TrimSpace(stringFrom(doc["kind"]))
		name := strings.TrimSpace(nestedString(doc, "metadata", "name"))
		namespace := strings.TrimSpace(nestedString(doc, "metadata", "namespace"))
		res := KubeApplyItemResult{APIVersion: apiVersion, Kind: kind, Namespace: namespace, Name: name, DryRun: dryRun}
		spec, ok := kubeApplySpecs[apiVersion+"/"+kind]
		if !ok {
			res.Action = "error"
			res.Error = fmt.Sprintf("unsupported manifest type %s/%s", apiVersion, kind)
			results = append(results, res)
			continue
		}
		if !validateKubeIdentifier(name) {
			res.Action = "error"
			res.Error = "invalid or missing metadata.name"
			results = append(results, res)
			continue
		}
		if spec.Namespaced {
			if namespace == "" {
				namespace = defaultNS
				if metadata, ok := doc["metadata"].(map[string]any); ok {
					metadata["namespace"] = namespace
				}
			}
			if validateNamespace(namespace) != nil {
				res.Action = "error"
				res.Error = "invalid metadata.namespace"
				results = append(results, res)
				continue
			}
			res.Namespace = namespace
			if systemProtectedNamespaces[namespace] {
				res.Action = "error"
				res.Error = fmt.Sprintf("writes to protected system namespace %q are not allowed", namespace)
				results = append(results, res)
				continue
			}
		} else {
			res.Namespace = ""
			if spec.Key == "namespaces" && systemProtectedNamespaces[name] {
				res.Action = "error"
				res.Error = fmt.Sprintf("modifying protected system namespace %q is not allowed", name)
				results = append(results, res)
				continue
			}
		}

		// Probe existence to distinguish created vs updated, then use Server-Side Apply
		// so omitted fields on existing objects are preserved instead of replaced.
		getStatus, getPayload, getErr := client.DoRaw(ctx, http.MethodGet, spec.itemPath(namespace, name), nil, "", 2<<20)
		if getErr != nil {
			res.Action = "error"
			res.Error = getErr.Error()
			results = append(results, res)
			continue
		}
		if getStatus != http.StatusNotFound && (getStatus < 200 || getStatus >= 300) {
			res.Action = "error"
			msg := kubeStatusMessage(getPayload)
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", getStatus)
			}
			res.Error = msg
			results = append(results, res)
			continue
		}
		existed := getStatus != http.StatusNotFound
		yamlBody, marshalErr := marshalCleanYAML(doc)
		if marshalErr != nil {
			res.Action = "error"
			res.Error = marshalErr.Error()
			results = append(results, res)
			continue
		}
		ssaPath := spec.itemPath(namespace, name) + "?fieldManager=podgents-workbench&force=true"
		if dryRun {
			ssaPath += "&dryRun=All"
		}
		patchStatus, patchBody, patchErr := client.DoRaw(ctx, http.MethodPatch, ssaPath, yamlBody, "application/apply-patch+yaml", 2<<20)
		if patchErr != nil {
			res.Action = "error"
			res.Error = patchErr.Error()
		} else if patchStatus < 200 || patchStatus >= 300 {
			res.Action = "error"
			msg := kubeStatusMessage(patchBody)
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", patchStatus)
			}
			res.Error = msg
		} else if existed {
			res.Action = "updated"
		} else {
			res.Action = "created"
		}
		results = append(results, res)
	}
	return results
}

// DeleteKubeResource deletes a Kubernetes resource from the cluster.
func (s *Service) DeleteKubeResource(ctx context.Context, workspaceID, clusterID, actorID, kind, namespace, name string, meta RequestMeta) error {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(kind))]
	if !ok || spec.Key == "nodes" || spec.Key == "events" {
		return errInvalid("kind", "delete_not_supported")
	}
	ns := strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)
	if !validateKubeIdentifier(name) {
		return errInvalid("name", "invalid")
	}
	if spec.Namespaced && validateNamespace(ns) != nil {
		return errInvalid("namespace", "invalid")
	}
	if spec.Key == "namespaces" && protectedNamespaces[name] {
		return errConflict("protected_namespace", map[string]any{"name": name})
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodDelete, spec.itemPath(ns, name), nil, "", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status != http.StatusNotFound && (status < 200 || status >= 300) {
		return kubeHTTPError(status, payload, spec.Key)
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.resource_delete", clusterID, map[string]any{
		"kind": spec.Key, "namespace": ns, "name": name,
	}, meta)
	return nil
}

// ScaleKubeWorkload updates spec.replicas on a Deployment or StatefulSet.
func (s *Service) ScaleKubeWorkload(ctx context.Context, workspaceID, clusterID, actorID string, in KubeWorkloadScaleInput, meta RequestMeta) error {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "deployments" && kind != "statefulsets" {
		return errInvalid("kind", "must_be_deployments_or_statefulsets")
	}
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if validateNamespace(ns) != nil {
		return errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(name) {
		return errInvalid("name", "invalid")
	}
	if in.Replicas < 0 || in.Replicas > 1000 {
		return errInvalid("replicas", "out_of_range")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	spec := kubeResourceSpecs[kind]
	body := fmt.Sprintf(`{"spec":{"replicas":%d}}`, in.Replicas)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPatch, spec.itemPath(ns, name), []byte(body), "application/merge-patch+json", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return kubeHTTPError(status, payload, kind)
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.workload_scale", clusterID, map[string]any{
		"kind": kind, "namespace": ns, "name": name, "replicas": in.Replicas,
	}, meta)
	return nil
}

// RestartKubeWorkload triggers a rolling restart by patching the pod template restartedAt annotation.
func (s *Service) RestartKubeWorkload(ctx context.Context, workspaceID, clusterID, actorID string, in KubeWorkloadRestartInput, meta RequestMeta) error {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "deployments" && kind != "statefulsets" && kind != "daemonsets" {
		return errInvalid("kind", "unsupported_restart_kind")
	}
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if validateNamespace(ns) != nil {
		return errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(name) {
		return errInvalid("name", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	spec := kubeResourceSpecs[kind]
	restartedAt := s.now().UTC().Format(time.RFC3339)
	patch, _ := json.Marshal(map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]string{
						"kubectl.kubernetes.io/restartedAt": restartedAt,
					},
				},
			},
		},
	})
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPatch, spec.itemPath(ns, name), patch, "application/merge-patch+json", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return kubeHTTPError(status, payload, kind)
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.workload_restart", clusterID, map[string]any{
		"kind": kind, "namespace": ns, "name": name, "restarted_at": restartedAt,
	}, meta)
	return nil
}

// SetKubeNodeSchedulable cordons or uncordons a Kubernetes node and keeps the platform node record in sync.
func (s *Service) SetKubeNodeSchedulable(ctx context.Context, workspaceID, clusterID, actorID string, in KubeNodeCordonInput, meta RequestMeta) error {
	nodeName := strings.TrimSpace(in.NodeName)
	if !validateKubeIdentifier(nodeName) {
		return errInvalid("node_name", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	body := fmt.Sprintf(`{"spec":{"unschedulable":%t}}`, in.Unschedulable)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPatch, "/api/v1/nodes/"+url.PathEscape(nodeName), []byte(body), "application/merge-patch+json", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return kubeHTTPError(status, payload, "nodes")
	}
	// Keep the local node mirror aligned with live schedulability and reset drained state on uncordon.
	if s.pool != nil {
		_, _ = s.pool.Exec(ctx, `
			UPDATE cluster_nodes
			SET schedulable = $4,
			    state = CASE
			        WHEN $4 AND state = 'drained' THEN CASE WHEN ready THEN 'ready' ELSE 'not_ready' END
			        ELSE state
			    END,
			    drained_at = CASE WHEN $4 AND state = 'drained' THEN NULL ELSE drained_at END,
			    updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND cluster_id = $2 AND name = $3`,
			workspaceID, clusterID, nodeName, !in.Unschedulable, s.now())
	}
	action := "infra.k8s.node_uncordon"
	if in.Unschedulable {
		action = "infra.k8s.node_cordon"
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, action, clusterID, map[string]any{
		"node_name": nodeName, "unschedulable": in.Unschedulable,
	}, meta)
	return nil
}

// CreateKubeNamespace creates a new namespace directly on the cluster.
func (s *Service) CreateKubeNamespace(ctx context.Context, workspaceID, clusterID, actorID string, in KubeNamespaceCreateInput, meta RequestMeta) (map[string]any, error) {
	name := strings.TrimSpace(in.Name)
	if err := validateNamespace(name); err != nil {
		return nil, err
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	metadata := map[string]any{"name": name}
	if len(in.Labels) > 0 {
		metadata["labels"] = in.Labels
	}
	body, _ := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   metadata,
	})
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPost, "/api/v1/namespaces", body, "application/json", 1<<20)
	if err != nil {
		return nil, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return nil, kubeHTTPError(status, payload, "namespaces")
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.namespace_create", clusterID, map[string]any{
		"name": name,
	}, meta)
	var created map[string]any
	_ = json.Unmarshal(payload, &created)
	return summarizeResource("namespaces", created, nil), nil
}

// TriggerKubeCronJob creates a one-off Job from a CronJob's jobTemplate.
func (s *Service) TriggerKubeCronJob(ctx context.Context, workspaceID, clusterID, actorID string, in KubeCronJobTriggerInput, meta RequestMeta) (map[string]any, error) {
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if validateNamespace(ns) != nil {
		return nil, errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(name) {
		return nil, errInvalid("name", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodGet, kubeResourceSpecs["cronjobs"].itemPath(ns, name), nil, "", 2<<20)
	if err != nil {
		return nil, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return nil, kubeHTTPError(status, payload, "cronjobs")
	}
	var cronObj map[string]any
	if err := json.Unmarshal(payload, &cronObj); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "cluster_response_invalid"})
	}
	jobTemplate, _ := nestedValue(cronObj, "spec", "jobTemplate").(map[string]any)
	jobSpec, _ := jobTemplate["spec"].(map[string]any)
	if jobSpec == nil {
		return nil, errConflict("cronjob_template_missing", nil)
	}
	suffix := fmt.Sprintf("-manual-%d", s.now().Unix())
	jobName := name
	if len(jobName)+len(suffix) > 63 {
		jobName = strings.TrimRight(jobName[:63-len(suffix)], "-.")
	}
	if jobName == "" {
		jobName = "job"
	}
	jobName += suffix
	jobMetadata := map[string]any{
		"name":      jobName,
		"namespace": ns,
	}
	templateMeta, _ := jobTemplate["metadata"].(map[string]any)
	if labels := stringMapFrom(templateMeta["labels"]); len(labels) > 0 {
		jobMetadata["labels"] = labels
	}
	annotations := stringMapFrom(templateMeta["annotations"])
	annotations["cronjob.kubernetes.io/instantiate"] = "manual"
	jobMetadata["annotations"] = annotations
	jobPayload, _ := json.Marshal(map[string]any{
		"apiVersion": "batch/v1",
		"kind":       "Job",
		"metadata":   jobMetadata,
		"spec":       jobSpec,
	})
	createStatus, createBody, createErr := client.DoRaw(callCtx, http.MethodPost, kubeResourceSpecs["jobs"].listPath(ns), jobPayload, "application/json", 2<<20)
	if createErr != nil {
		return nil, kubeTransportError(createErr)
	}
	if createStatus < 200 || createStatus >= 300 {
		return nil, kubeHTTPError(createStatus, createBody, "jobs")
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.cronjob_trigger", clusterID, map[string]any{
		"namespace": ns, "cronjob": name, "job": jobName,
	}, meta)
	var created map[string]any
	_ = json.Unmarshal(createBody, &created)
	return summarizeResource("jobs", created, nil), nil
}

// OpenKubePodLogs opens a snapshot or follow log stream for any pod in the cluster.
func (s *Service) OpenKubePodLogs(ctx context.Context, workspaceID, clusterID, namespace, pod, container string, tail int, previous, timestamps, follow bool) (io.ReadCloser, error) {
	ns := strings.TrimSpace(namespace)
	pod = strings.TrimSpace(pod)
	container = strings.TrimSpace(container)
	if validateNamespace(ns) != nil {
		return nil, errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(pod) {
		return nil, errInvalid("pod", "invalid")
	}
	if container != "" && !dnsLabelPattern.MatchString(container) {
		return nil, errInvalid("container", "invalid")
	}
	if tail <= 0 {
		tail = 200
	}
	if tail > 5000 {
		tail = 5000
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	params.Set("tailLines", strconv.Itoa(tail))
	if container != "" {
		params.Set("container", container)
	}
	if previous {
		params.Set("previous", "true")
	}
	if timestamps {
		params.Set("timestamps", "true")
	}
	if follow {
		params.Set("follow", "true")
	}
	path := "/api/v1/namespaces/" + url.PathEscape(ns) + "/pods/" + url.PathEscape(pod) + "/log?" + params.Encode()
	body, status, errBody, err := client.StreamWithErrorBody(ctx, path)
	if err != nil {
		return nil, kubeTransportError(err)
	}
	if status < 200 || status >= 300 || body == nil {
		return nil, kubeHTTPError(status, errBody, "pods/log")
	}
	return body, nil
}

func (s *Service) recordKubeAudit(ctx context.Context, workspaceID, actorID, action, clusterID string, details map[string]any, meta RequestMeta) {
	if s.pool == nil {
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		slog.Default().Warn("kube_audit_begin_failed", "action", action, "cluster_id", clusterID, "error", err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: action, TargetKind: "cluster", TargetID: clusterID,
		RequestID: meta.RequestID, TraceID: meta.TraceID, Details: details,
	}); err != nil {
		slog.Default().Warn("kube_audit_write_failed", "action", action, "cluster_id", clusterID, "error", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		slog.Default().Warn("kube_audit_commit_failed", "action", action, "cluster_id", clusterID, "error", err)
	}
}

// --- Resource normalization helpers ---

type rawObjectList struct {
	Items []map[string]any `json:"items"`
}

func summarizeResource(kind string, obj map[string]any, metrics map[string]KubeResourceTotals) map[string]any {
	switch kind {
	case "namespaces":
		return summarizeNamespace(obj)
	case "nodes":
		return summarizeNode(obj, metrics)
	case "pods":
		return summarizePod(obj, metrics)
	case "deployments":
		return summarizeDeployment(obj)
	case "statefulsets":
		return summarizeStatefulSet(obj)
	case "daemonsets":
		return summarizeDaemonSet(obj)
	case "jobs":
		return summarizeJob(obj)
	case "cronjobs":
		return summarizeCronJob(obj)
	case "services":
		return summarizeService(obj)
	case "ingresses":
		return summarizeIngress(obj)
	case "configmaps":
		return summarizeConfigMap(obj)
	case "secrets":
		return summarizeSecret(obj)
	case "pvcs":
		return summarizePVC(obj)
	default:
		return map[string]any{
			"name":       nestedString(obj, "metadata", "name"),
			"namespace":  nestedString(obj, "metadata", "namespace"),
			"created_at": nestedString(obj, "metadata", "creationTimestamp"),
		}
	}
}

func summarizeNamespace(obj map[string]any) map[string]any {
	return map[string]any{
		"name":       nestedString(obj, "metadata", "name"),
		"status":     defaultString(nestedString(obj, "status", "phase"), "Active"),
		"labels":     stringMapFrom(nestedValue(obj, "metadata", "labels")),
		"created_at": nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeNode(obj map[string]any, metrics map[string]KubeResourceTotals) map[string]any {
	name := nestedString(obj, "metadata", "name")
	labels := stringMapFrom(nestedValue(obj, "metadata", "labels"))
	role := "worker"
	if _, ok := labels["node-role.kubernetes.io/control-plane"]; ok {
		role = "control_plane"
	} else if _, ok := labels["node-role.kubernetes.io/master"]; ok {
		role = "control_plane"
	}
	ready := false
	conditions := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "status", "conditions")) {
		cond, _ := raw.(map[string]any)
		condType := stringFrom(cond["type"])
		condStatus := stringFrom(cond["status"])
		if condType == "Ready" {
			ready = condStatus == "True"
		} else if condStatus == "True" {
			conditions = append(conditions, condType)
		}
	}
	internalIP := ""
	for _, raw := range sliceFrom(nestedValue(obj, "status", "addresses")) {
		addr, _ := raw.(map[string]any)
		if stringFrom(addr["type"]) == "InternalIP" {
			internalIP = stringFrom(addr["address"])
			break
		}
	}
	unschedulable, _ := nestedValue(obj, "spec", "unschedulable").(bool)
	taints := sliceFrom(nestedValue(obj, "spec", "taints"))
	capMap := stringMapFrom(nestedValue(obj, "status", "capacity"))
	allocMap := stringMapFrom(nestedValue(obj, "status", "allocatable"))
	item := map[string]any{
		"name":                       name,
		"role":                       role,
		"ready":                      ready,
		"schedulable":                !unschedulable,
		"internal_ip":                internalIP,
		"kubelet_version":            nestedString(obj, "status", "nodeInfo", "kubeletVersion"),
		"os_image":                   nestedString(obj, "status", "nodeInfo", "osImage"),
		"kernel_version":             nestedString(obj, "status", "nodeInfo", "kernelVersion"),
		"container_runtime":          nestedString(obj, "status", "nodeInfo", "containerRuntimeVersion"),
		"architecture":               nestedString(obj, "status", "nodeInfo", "architecture"),
		"capacity_cpu_millicores":    parseCPUQuantity(capMap["cpu"]),
		"capacity_memory_bytes":      parseMemory(capMap["memory"]),
		"capacity_pods":              int64FromString(capMap["pods"]),
		"allocatable_cpu_millicores": parseCPUQuantity(allocMap["cpu"]),
		"allocatable_memory_bytes":   parseMemory(allocMap["memory"]),
		"conditions":                 conditions,
		"taint_count":                len(taints),
		"labels":                     labels,
		"created_at":                 nestedString(obj, "metadata", "creationTimestamp"),
	}
	if m, ok := metrics[name]; ok {
		item["usage_cpu_millicores"] = m.CPUMillicores
		item["usage_memory_bytes"] = m.MemoryBytes
	}
	return item
}

func buildTopologyNode(obj map[string]any, podsByNode map[string][]KubeTopologyPod, metrics map[string]KubeResourceTotals) KubeTopologyNode {
	s := summarizeNode(obj, metrics)
	name := stringFrom(s["name"])
	pods := podsByNode[name]
	if pods == nil {
		pods = []KubeTopologyPod{}
	}
	sort.Slice(pods, func(i, j int) bool {
		if pods[i].Namespace != pods[j].Namespace {
			return pods[i].Namespace < pods[j].Namespace
		}
		return pods[i].Name < pods[j].Name
	})
	conds, _ := s["conditions"].([]string)
	topo := KubeTopologyNode{
		Name:              name,
		Role:              stringFrom(s["role"]),
		Ready:             boolFrom(s["ready"]),
		Schedulable:       boolFrom(s["schedulable"]),
		InternalIP:        stringFrom(s["internal_ip"]),
		KubeletVersion:    stringFrom(s["kubelet_version"]),
		OSImage:           stringFrom(s["os_image"]),
		ContainerRuntime:  stringFrom(s["container_runtime"]),
		CapacityCPU:       int64From(s["capacity_cpu_millicores"], 0),
		CapacityMemory:    int64From(s["capacity_memory_bytes"], 0),
		CapacityPods:      int64From(s["capacity_pods"], 0),
		AllocatableCPU:    int64From(s["allocatable_cpu_millicores"], 0),
		AllocatableMemory: int64From(s["allocatable_memory_bytes"], 0),
		PodCount:          len(pods),
		Pods:              pods,
		Conditions:        conds,
		TaintCount:        int(int64From(s["taint_count"], 0)),
		CreatedAt:         stringFrom(s["created_at"]),
	}
	if m, ok := metrics[name]; ok {
		cpu := m.CPUMillicores
		mem := m.MemoryBytes
		topo.UsageCPU = &cpu
		topo.UsageMemory = &mem
	}
	return topo
}

func summarizePod(obj map[string]any, metrics map[string]KubeResourceTotals) map[string]any {
	name := nestedString(obj, "metadata", "name")
	ns := nestedString(obj, "metadata", "namespace")
	phase := defaultString(nestedString(obj, "status", "phase"), "Unknown")
	deleting := nestedString(obj, "metadata", "deletionTimestamp") != ""
	ready := false
	for _, raw := range sliceFrom(nestedValue(obj, "status", "conditions")) {
		cond, _ := raw.(map[string]any)
		if stringFrom(cond["type"]) == "Ready" {
			ready = stringFrom(cond["status"]) == "True"
			break
		}
	}
	statuses := sliceFrom(nestedValue(obj, "status", "containerStatuses"))
	specContainers := sliceFrom(nestedValue(obj, "spec", "containers"))
	initStatuses := sliceFrom(nestedValue(obj, "status", "initContainerStatuses"))
	specInitContainers := sliceFrom(nestedValue(obj, "spec", "initContainers"))
	totalContainers := len(specContainers)
	readyContainers := 0
	restarts := 0
	waitingReason := ""
	initContainers := make([]map[string]any, 0, len(specInitContainers))
	initStatusByName := map[string]map[string]any{}
	completedInits := 0
	for _, raw := range initStatuses {
		cs, _ := raw.(map[string]any)
		cname := stringFrom(cs["name"])
		initStatusByName[cname] = cs
		restarts += int(int64From(cs["restartCount"], 0))
		terminated := nestedValue(cs, "state", "terminated")
		if terminated != nil && int64From(nestedValue(cs, "state", "terminated", "exitCode"), -1) == 0 {
			completedInits++
			continue
		}
		if waitingReason == "" {
			if reason := nestedString(cs, "state", "waiting", "reason"); reason != "" && reason != "PodInitializing" {
				waitingReason = "Init:" + reason
			} else if reason := nestedString(cs, "state", "terminated", "reason"); reason != "" {
				waitingReason = "Init:" + reason
			} else if nestedValue(cs, "state", "running") != nil {
				waitingReason = fmt.Sprintf("Init:%d/%d", completedInits, len(specInitContainers))
			}
		}
	}
	for _, raw := range specInitContainers {
		c, _ := raw.(map[string]any)
		cname := stringFrom(c["name"])
		cs := initStatusByName[cname]
		state := "waiting"
		reason := ""
		if cs != nil {
			if nestedValue(cs, "state", "running") != nil {
				state = "running"
			} else if nestedValue(cs, "state", "terminated") != nil {
				state = "terminated"
				reason = nestedString(cs, "state", "terminated", "reason")
			} else {
				reason = nestedString(cs, "state", "waiting", "reason")
			}
		}
		initContainers = append(initContainers, map[string]any{
			"name":     cname,
			"image":    stringFrom(c["image"]),
			"ready":    boolFrom(cs["ready"]),
			"restarts": int(int64From(cs["restartCount"], 0)),
			"state":    state,
			"reason":   reason,
		})
	}
	containers := make([]map[string]any, 0, len(specContainers))
	statusByName := map[string]map[string]any{}
	for _, raw := range statuses {
		cs, _ := raw.(map[string]any)
		cname := stringFrom(cs["name"])
		statusByName[cname] = cs
		if boolFrom(cs["ready"]) {
			readyContainers++
		}
		restarts += int(int64From(cs["restartCount"], 0))
		if waitingReason == "" {
			if reason := nestedString(cs, "state", "waiting", "reason"); reason != "" {
				waitingReason = reason
			} else if reason := nestedString(cs, "state", "terminated", "reason"); reason != "" && phase != "Succeeded" {
				waitingReason = reason
			}
		}
	}
	for _, raw := range specContainers {
		c, _ := raw.(map[string]any)
		cname := stringFrom(c["name"])
		cs := statusByName[cname]
		state := "waiting"
		reason := ""
		if cs != nil {
			if nestedValue(cs, "state", "running") != nil {
				state = "running"
			} else if nestedValue(cs, "state", "terminated") != nil {
				state = "terminated"
				reason = nestedString(cs, "state", "terminated", "reason")
			} else {
				reason = nestedString(cs, "state", "waiting", "reason")
			}
		}
		containers = append(containers, map[string]any{
			"name":     cname,
			"image":    stringFrom(c["image"]),
			"ready":    boolFrom(cs["ready"]),
			"restarts": int(int64From(cs["restartCount"], 0)),
			"state":    state,
			"reason":   reason,
		})
	}
	ownerKind := ""
	ownerName := ""
	if owners := sliceFrom(nestedValue(obj, "metadata", "ownerReferences")); len(owners) > 0 {
		if first, ok := owners[0].(map[string]any); ok {
			ownerKind = stringFrom(first["kind"])
			ownerName = stringFrom(first["name"])
		}
	}
	item := map[string]any{
		"name":             name,
		"namespace":        ns,
		"phase":            phase,
		"ready":            ready,
		"deleting":         deleting,
		"ready_containers": readyContainers,
		"total_containers": totalContainers,
		"restarts":         restarts,
		"waiting_reason":   waitingReason,
		"node":             nestedString(obj, "spec", "nodeName"),
		"pod_ip":           nestedString(obj, "status", "podIP"),
		"qos_class":        nestedString(obj, "status", "qosClass"),
		"owner_kind":       ownerKind,
		"owner_name":       ownerName,
		"containers":       containers,
		"init_containers":  initContainers,
		"created_at":       nestedString(obj, "metadata", "creationTimestamp"),
	}
	if metrics != nil {
		if m, ok := metrics[ns+"/"+name]; ok {
			item["cpu_millicores"] = m.CPUMillicores
			item["memory_bytes"] = m.MemoryBytes
		}
	}
	return item
}

func summarizeDeployment(obj map[string]any) map[string]any {
	return map[string]any{
		"name":               nestedString(obj, "metadata", "name"),
		"namespace":          nestedString(obj, "metadata", "namespace"),
		"desired_replicas":   int64From(nestedValue(obj, "spec", "replicas"), 1),
		"ready_replicas":     int64From(nestedValue(obj, "status", "readyReplicas"), 0),
		"updated_replicas":   int64From(nestedValue(obj, "status", "updatedReplicas"), 0),
		"available_replicas": int64From(nestedValue(obj, "status", "availableReplicas"), 0),
		"strategy":           defaultString(nestedString(obj, "spec", "strategy", "type"), "RollingUpdate"),
		"images":             containerImagesFromTemplate(obj),
		"created_at":         nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeStatefulSet(obj map[string]any) map[string]any {
	return map[string]any{
		"name":             nestedString(obj, "metadata", "name"),
		"namespace":        nestedString(obj, "metadata", "namespace"),
		"desired_replicas": int64From(nestedValue(obj, "spec", "replicas"), 1),
		"ready_replicas":   int64From(nestedValue(obj, "status", "readyReplicas"), 0),
		"current_replicas": int64From(nestedValue(obj, "status", "currentReplicas"), 0),
		"service_name":     nestedString(obj, "spec", "serviceName"),
		"images":           containerImagesFromTemplate(obj),
		"created_at":       nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeDaemonSet(obj map[string]any) map[string]any {
	return map[string]any{
		"name":       nestedString(obj, "metadata", "name"),
		"namespace":  nestedString(obj, "metadata", "namespace"),
		"desired":    int64From(nestedValue(obj, "status", "desiredNumberScheduled"), 0),
		"current":    int64From(nestedValue(obj, "status", "currentNumberScheduled"), 0),
		"ready":      int64From(nestedValue(obj, "status", "numberReady"), 0),
		"available":  int64From(nestedValue(obj, "status", "numberAvailable"), 0),
		"images":     containerImagesFromTemplate(obj),
		"created_at": nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeJob(obj map[string]any) map[string]any {
	active := int64From(nestedValue(obj, "status", "active"), 0)
	succeeded := int64From(nestedValue(obj, "status", "succeeded"), 0)
	failed := int64From(nestedValue(obj, "status", "failed"), 0)
	completions := int64From(nestedValue(obj, "spec", "completions"), 1)
	status := "Running"
	if succeeded >= completions && completions > 0 {
		status = "Complete"
	} else if failed > 0 && active == 0 {
		status = "Failed"
	}
	return map[string]any{
		"name":        nestedString(obj, "metadata", "name"),
		"namespace":   nestedString(obj, "metadata", "namespace"),
		"status":      status,
		"completions": completions,
		"succeeded":   succeeded,
		"active":      active,
		"failed":      failed,
		"started_at":  nestedString(obj, "status", "startTime"),
		"finished_at": nestedString(obj, "status", "completionTime"),
		"created_at":  nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeCronJob(obj map[string]any) map[string]any {
	suspend, _ := nestedValue(obj, "spec", "suspend").(bool)
	active := len(sliceFrom(nestedValue(obj, "status", "active")))
	return map[string]any{
		"name":               nestedString(obj, "metadata", "name"),
		"namespace":          nestedString(obj, "metadata", "namespace"),
		"schedule":           nestedString(obj, "spec", "schedule"),
		"suspend":            suspend,
		"active":             active,
		"last_schedule_time": nestedString(obj, "status", "lastScheduleTime"),
		"created_at":         nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeService(obj map[string]any) map[string]any {
	ports := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "ports")) {
		p, _ := raw.(map[string]any)
		port := int64From(p["port"], 0)
		proto := defaultString(stringFrom(p["protocol"]), "TCP")
		nodePort := int64From(p["nodePort"], 0)
		target := stringFrom(p["targetPort"])
		if target == "" {
			if n := int64From(p["targetPort"], 0); n > 0 {
				target = strconv.FormatInt(n, 10)
			}
		}
		if nodePort > 0 {
			ports = append(ports, fmt.Sprintf("%d:%d/%s", port, nodePort, proto))
		} else if target != "" && target != strconv.FormatInt(port, 10) {
			ports = append(ports, fmt.Sprintf("%d→%s/%s", port, target, proto))
		} else {
			ports = append(ports, fmt.Sprintf("%d/%s", port, proto))
		}
	}
	externalIPs := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "status", "loadBalancer", "ingress")) {
		ing, _ := raw.(map[string]any)
		if ip := stringFrom(ing["ip"]); ip != "" {
			externalIPs = append(externalIPs, ip)
		} else if host := stringFrom(ing["hostname"]); host != "" {
			externalIPs = append(externalIPs, host)
		}
	}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "externalIPs")) {
		if ip := stringFrom(raw); ip != "" {
			externalIPs = append(externalIPs, ip)
		}
	}
	return map[string]any{
		"name":         nestedString(obj, "metadata", "name"),
		"namespace":    nestedString(obj, "metadata", "namespace"),
		"type":         defaultString(nestedString(obj, "spec", "type"), "ClusterIP"),
		"cluster_ip":   nestedString(obj, "spec", "clusterIP"),
		"external_ips": externalIPs,
		"ports":        ports,
		"selector":     stringMapFrom(nestedValue(obj, "spec", "selector")),
		"created_at":   nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeIngress(obj map[string]any) map[string]any {
	hosts := []string{}
	backends := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "rules")) {
		rule, _ := raw.(map[string]any)
		host := stringFrom(rule["host"])
		if host != "" {
			hosts = appendUnique(hosts, host)
		}
		for _, rawPath := range sliceFrom(nestedValue(rule, "http", "paths")) {
			p, _ := rawPath.(map[string]any)
			path := defaultString(stringFrom(p["path"]), "/")
			svc := nestedString(p, "backend", "service", "name")
			portNum := int64From(nestedValue(p, "backend", "service", "port", "number"), 0)
			portName := nestedString(p, "backend", "service", "port", "name")
			portStr := portName
			if portNum > 0 {
				portStr = strconv.FormatInt(portNum, 10)
			}
			if svc != "" {
				backends = append(backends, fmt.Sprintf("%s%s → %s:%s", host, path, svc, portStr))
			}
		}
	}
	addresses := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "status", "loadBalancer", "ingress")) {
		ing, _ := raw.(map[string]any)
		if ip := stringFrom(ing["ip"]); ip != "" {
			addresses = append(addresses, ip)
		} else if host := stringFrom(ing["hostname"]); host != "" {
			addresses = append(addresses, host)
		}
	}
	tlsEnabled := len(sliceFrom(nestedValue(obj, "spec", "tls"))) > 0
	return map[string]any{
		"name":          nestedString(obj, "metadata", "name"),
		"namespace":     nestedString(obj, "metadata", "namespace"),
		"ingress_class": nestedString(obj, "spec", "ingressClassName"),
		"hosts":         hosts,
		"backends":      backends,
		"addresses":     addresses,
		"tls":           tlsEnabled,
		"created_at":    nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeConfigMap(obj map[string]any) map[string]any {
	keys := []string{}
	if data, ok := obj["data"].(map[string]any); ok {
		for k := range data {
			keys = append(keys, k)
		}
	}
	if binaryData, ok := obj["binaryData"].(map[string]any); ok {
		for k := range binaryData {
			keys = appendUnique(keys, k)
		}
	}
	sort.Strings(keys)
	return map[string]any{
		"name":       nestedString(obj, "metadata", "name"),
		"namespace":  nestedString(obj, "metadata", "namespace"),
		"key_count":  len(keys),
		"keys":       keys,
		"created_at": nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeSecret(obj map[string]any) map[string]any {
	keys := []string{}
	if data, ok := obj["data"].(map[string]any); ok {
		for k := range data {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return map[string]any{
		"name":        nestedString(obj, "metadata", "name"),
		"namespace":   nestedString(obj, "metadata", "namespace"),
		"secret_type": defaultString(stringFrom(obj["type"]), "Opaque"),
		"key_count":   len(keys),
		"keys":        keys,
		"created_at":  nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizePVC(obj map[string]any) map[string]any {
	accessModes := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "accessModes")) {
		if m := stringFrom(raw); m != "" {
			accessModes = append(accessModes, m)
		}
	}
	capacity := nestedString(obj, "status", "capacity", "storage")
	if capacity == "" {
		capacity = nestedString(obj, "spec", "resources", "requests", "storage")
	}
	return map[string]any{
		"name":          nestedString(obj, "metadata", "name"),
		"namespace":     nestedString(obj, "metadata", "namespace"),
		"status":        defaultString(nestedString(obj, "status", "phase"), "Pending"),
		"capacity":      capacity,
		"access_modes":  accessModes,
		"storage_class": nestedString(obj, "spec", "storageClassName"),
		"volume_name":   nestedString(obj, "spec", "volumeName"),
		"created_at":    nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func parseEventItems(payload []byte) []KubeEventItem {
	var list rawObjectList
	if json.Unmarshal(payload, &list) != nil {
		return []KubeEventItem{}
	}
	events := make([]KubeEventItem, 0, len(list.Items))
	for _, raw := range list.Items {
		lastTS := stringFrom(raw["lastTimestamp"])
		if lastTS == "" {
			lastTS = stringFrom(raw["eventTime"])
		}
		if lastTS == "" {
			lastTS = nestedString(raw, "metadata", "creationTimestamp")
		}
		firstTS := stringFrom(raw["firstTimestamp"])
		if firstTS == "" {
			firstTS = lastTS
		}
		count := int(int64From(raw["count"], 1))
		if count <= 0 {
			count = 1
		}
		source := nestedString(raw, "source", "component")
		if source == "" {
			source = stringFrom(raw["reportingComponent"])
		}
		events = append(events, KubeEventItem{
			Name:           nestedString(raw, "metadata", "name"),
			Namespace:      nestedString(raw, "metadata", "namespace"),
			Type:           defaultString(stringFrom(raw["type"]), "Normal"),
			Reason:         stringFrom(raw["reason"]),
			Message:        stringFrom(raw["message"]),
			InvolvedKind:   nestedString(raw, "involvedObject", "kind"),
			InvolvedName:   nestedString(raw, "involvedObject", "name"),
			InvolvedNS:     nestedString(raw, "involvedObject", "namespace"),
			Count:          count,
			Source:         source,
			FirstTimestamp: firstTS,
			LastTimestamp:  lastTS,
		})
	}
	sort.Slice(events, func(i, j int) bool {
		ti, oki := parseEventTime(events[i].LastTimestamp)
		tj, okj := parseEventTime(events[j].LastTimestamp)
		if oki && okj && !ti.Equal(tj) {
			return ti.After(tj)
		}
		if oki != okj {
			return oki
		}
		return events[i].LastTimestamp > events[j].LastTimestamp
	})
	return events
}

func parseEventTime(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}

func parseMetricsMap(kind string, payload []byte) map[string]KubeResourceTotals {
	out := map[string]KubeResourceTotals{}
	if kind == "nodes" {
		var list struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Usage map[string]string `json:"usage"`
			} `json:"items"`
		}
		if json.Unmarshal(payload, &list) == nil {
			for _, item := range list.Items {
				out[item.Metadata.Name] = KubeResourceTotals{
					CPUMillicores: parseCPUQuantity(item.Usage["cpu"]),
					MemoryBytes:   parseMemory(item.Usage["memory"]),
				}
			}
		}
		return out
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"metadata"`
			Containers []struct {
				Usage map[string]string `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	if json.Unmarshal(payload, &list) == nil {
		for _, item := range list.Items {
			var cpu, mem int64
			for _, c := range item.Containers {
				cpu += parseCPUQuantity(c.Usage["cpu"])
				mem += parseMemory(c.Usage["memory"])
			}
			out[item.Metadata.Namespace+"/"+item.Metadata.Name] = KubeResourceTotals{
				CPUMillicores: cpu,
				MemoryBytes:   mem,
			}
		}
	}
	return out
}

func containerImagesFromTemplate(obj map[string]any) []string {
	images := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "template", "spec", "containers")) {
		c, _ := raw.(map[string]any)
		if img := stringFrom(c["image"]); img != "" {
			images = appendUnique(images, img)
		}
	}
	return images
}

func redactSecretObject(obj map[string]any) bool {
	redacted := false
	for _, field := range []string{"data", "stringData"} {
		if m, ok := obj[field].(map[string]any); ok && len(m) > 0 {
			for k := range m {
				m[k] = "<redacted>"
			}
			redacted = true
		}
	}
	// Strip last-applied-configuration and similar snapshot annotations that may embed plaintext Secret values.
	if meta, ok := obj["metadata"].(map[string]any); ok {
		if annotations, ok := meta["annotations"].(map[string]any); ok {
			for k := range annotations {
				if strings.Contains(strings.ToLower(k), "last-applied-configuration") {
					annotations[k] = "<redacted>"
					redacted = true
				}
			}
		}
	}
	return redacted
}

func parseCPUQuantity(value string) int64 {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0
	}
	if strings.HasSuffix(trimmed, "n") {
		if nanos, err := strconv.ParseInt(strings.TrimSuffix(trimmed, "n"), 10, 64); err == nil {
			return nanos / 1_000_000
		}
		return 0
	}
	if strings.HasSuffix(trimmed, "u") {
		if micros, err := strconv.ParseInt(strings.TrimSuffix(trimmed, "u"), 10, 64); err == nil {
			return micros / 1_000
		}
		return 0
	}
	return int64(parseCPU(trimmed))
}

func marshalCleanYAML(obj map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(obj); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func parseYAMLObject(raw []byte) (map[string]any, error) {
	var decoded any
	if err := yaml.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	converted := normalizeYAMLValue(decoded)
	obj, ok := converted.(map[string]any)
	if !ok || obj == nil {
		return nil, errors.New("expected YAML mapping")
	}
	return obj, nil
}

func parseMultiYAMLObjects(raw []byte) ([]map[string]any, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	docs := []map[string]any{}
	for {
		var decoded any
		err := decoder.Decode(&decoded)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if decoded == nil {
			continue
		}
		converted := normalizeYAMLValue(decoded)
		obj, ok := converted.(map[string]any)
		if !ok {
			return nil, errors.New("each YAML document must be a mapping")
		}
		docs = append(docs, obj)
	}
	return docs, nil
}

func normalizeYAMLValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			out[k] = normalizeYAMLValue(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			out[fmt.Sprint(k)] = normalizeYAMLValue(val)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, val := range typed {
			out[i] = normalizeYAMLValue(val)
		}
		return out
	default:
		return v
	}
}

func validateKubeIdentifier(value string) bool {
	if value == "" || len(value) > 253 {
		return false
	}
	return kubeNamePattern.MatchString(value)
}

func kubeTransportError(err error) error {
	return v1.NewAPIError(v1.ErrClusterUnreachable, map[string]any{
		"reason": "cluster_unreachable",
		"detail": err.Error(),
	})
}

func kubeHTTPError(status int, payload []byte, resource string) error {
	msg := kubeStatusMessage(payload)
	details := map[string]any{"resource": resource, "http_status": status}
	if msg != "" {
		details["detail"] = msg
	}
	switch status {
	case http.StatusUnauthorized:
		details["reason"] = "cluster_unauthorized"
		return v1.NewAPIError(v1.ErrForbidden, details)
	case http.StatusForbidden:
		details["reason"] = "cluster_rbac_forbidden"
		return v1.NewAPIError(v1.ErrForbidden, details)
	case http.StatusNotFound:
		details["reason"] = "k8s_resource_not_found"
		return v1.NewAPIError(v1.ErrNotFound, details)
	case http.StatusConflict:
		details["reason"] = "k8s_resource_conflict"
		return v1.NewAPIError(v1.ErrConflict, details)
	case http.StatusUnprocessableEntity, http.StatusBadRequest:
		details["reason"] = "k8s_invalid_manifest"
		return v1.NewAPIError(v1.ErrInvalidArgument, details)
	default:
		details["reason"] = "k8s_api_error"
		return v1.NewAPIError(v1.ErrUnavailable, details)
	}
}

func nestedValue(obj map[string]any, keys ...string) any {
	var cur any = obj
	for _, key := range keys {
		m, ok := cur.(map[string]any)
		if !ok || m == nil {
			return nil
		}
		cur = m[key]
	}
	return cur
}

func nestedString(obj map[string]any, keys ...string) string {
	return stringFrom(nestedValue(obj, keys...))
}

func stringFrom(v any) string {
	s, _ := v.(string)
	return s
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func boolFrom(v any) bool {
	b, _ := v.(bool)
	return b
}

func sliceFrom(v any) []any {
	s, _ := v.([]any)
	return s
}

func stringMapFrom(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(m))
	for k, val := range m {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	return out
}

func int64From(v any, fallback int64) int64 {
	switch typed := v.(type) {
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		if n, err := typed.Int64(); err == nil {
			return n
		}
	}
	return fallback
}

func int64FromString(value string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
