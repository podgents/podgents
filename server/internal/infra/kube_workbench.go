package infra

import (
	"net/url"
	"regexp"
	"time"
)

// Kube workbench provides audited read and write access to live Kubernetes resources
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
	Action     string `json:"action"`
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
