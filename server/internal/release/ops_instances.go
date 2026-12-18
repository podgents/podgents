package release

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
)

// InstanceFilter holds instance query filters.
type InstanceFilter struct {
	ClusterID string
	// State filters by ready, not_ready, or unknown (empty matches all).
	State string
	Query string
}

// ResourceSample is one measured resource sample; missing values stay nil with MissingReason set.
type ResourceSample struct {
	CPURequestedMillicores *int64     `json:"cpu_millicores,omitempty"`
	MemoryBytes            *int64     `json:"memory_bytes,omitempty"`
	SampledAt              *time.Time `json:"sampled_at,omitempty"`
	Source                 string     `json:"source"`
	MissingReason          string     `json:"missing_reason,omitempty"`
	Stale                  bool       `json:"stale"`
}

// ContainerState describes a container's readiness, restart count, and waiting reason.
type ContainerState struct {
	Name     string `json:"name"`
	Ready    bool   `json:"ready"`
	Restarts int    `json:"restarts"`
	Reason   string `json:"waiting_reason,omitempty"`
}

// Instance is the observed state of one Pod instance.
type Instance struct {
	Name       string           `json:"name"`
	ClusterID  string           `json:"cluster_id"`
	Cluster    string           `json:"cluster"`
	Namespace  string           `json:"namespace"`
	Phase      string           `json:"phase"`
	Ready      bool             `json:"ready"`
	Restarts   int              `json:"restarts"`
	Node       string           `json:"node,omitempty"`
	StartedAt  string           `json:"started_at,omitempty"`
	Deleting   bool             `json:"deleting,omitempty"`
	Containers []ContainerState `json:"containers"`
	CPUMemory  *ResourceSample  `json:"metrics,omitempty"`
}

// InstanceCluster holds one cluster's observed instances or read error.
type InstanceCluster struct {
	ClusterID  string     `json:"cluster_id"`
	Cluster    string     `json:"cluster"`
	Namespace  string     `json:"namespace"`
	Error      string     `json:"error,omitempty"`
	Pods       []Instance `json:"pods"`
	ObservedAt time.Time  `json:"observed_at"`
}

// InstanceReport is the multi-cluster instance overview for an app environment.
type InstanceReport struct {
	AppID         string            `json:"app_id"`
	EnvironmentID string            `json:"environment_id"`
	ObservedAt    time.Time         `json:"observed_at"`
	Clusters      []InstanceCluster `json:"clusters"`
	Completeness  string            `json:"completeness"`
	Detail        string            `json:"detail,omitempty"`
	MetricsNote   string            `json:"metrics_note"`
	Retention     string            `json:"log_retention_note"`
	Warnings      []string          `json:"warnings,omitempty"`
}

// MetricsForbiddenNote marks an InstanceReport whose caller lacks app.metrics.read permission.
const MetricsForbiddenNote = "metrics_forbidden"

// StripMetrics clears resource samples from report and records the permission note.
func StripMetrics(report *InstanceReport) {
	if report == nil {
		return
	}
	for clusterIndex := range report.Clusters {
		pods := report.Clusters[clusterIndex].Pods
		for podIndex := range pods {
			pods[podIndex].CPUMemory = nil
		}
		report.Clusters[clusterIndex].Pods = pods
	}
	report.MetricsNote = MetricsForbiddenNote
}

// Instances reads instance states and metrics samples across target clusters without zero-filling gaps.
func (s *Service) Instances(ctx context.Context, workspaceID, appID, environmentID string,
	filter InstanceFilter) (InstanceReport, error) {
	if !isUUID(appID) || !isUUID(environmentID) {
		return InstanceReport{}, errInvalid("app_id", "")
	}
	targets, err := s.selectTargets(ctx, workspaceID, appID, environmentID, nil)
	if err != nil {
		return InstanceReport{}, err
	}
	if filter.ClusterID != "" {
		filtered := make([]selectedTarget, 0, len(targets))
		for _, target := range targets {
			if target.ClusterID == filter.ClusterID {
				filtered = append(filtered, target)
			}
		}
		if len(filtered) == 0 {
			return InstanceReport{}, errNotFound("cluster_not_a_target")
		}
		targets = filtered
	}
	now := s.now()
	report := InstanceReport{
		AppID: appID, EnvironmentID: environmentID, ObservedAt: now,
		Clusters: make([]InstanceCluster, 0, len(targets)),
		MetricsNote: "资源采样来自集群 metrics API（metrics.k8s.io），采样时间随行给出；" +
			"缺失或过期不填零",
		Retention: s.opts.LogRetentionNote,
	}
	workloads := s.loadTargetWorkloads(ctx, workspaceID, appID, environmentID, clusterIDsOfSelected(targets))
	okClusters := 0
	for _, target := range targets {
		cluster := InstanceCluster{
			ClusterID: target.ClusterID, Cluster: target.Cluster, Namespace: target.Namespace,
			ObservedAt: now, Pods: []Instance{},
		}
		client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			cluster.Error = "无法连接目标集群：" + apiReason(err, "cluster_credential_missing")
			report.Warnings = append(report.Warnings, cluster.Error)
			report.Clusters = append(report.Clusters, cluster)
			continue
		}
		unitNames := workloadNamesFromRecord(appID, workloads[target.ClusterID])
		pods := make([]podSummary, 0)
		var listErr error
		for _, wkName := range unitNames {
			callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
			unitPods, uErr := listPodsForUnit(callCtx, client, target.Namespace, wkName)
			cancel()
			if uErr != nil {
				listErr = uErr
				break
			}
			pods = append(pods, unitPods...)
		}
		if listErr != nil {
			cluster.Error = "读取实例失败：" + listErr.Error()
			report.Warnings = append(report.Warnings, cluster.Error)
			report.Clusters = append(report.Clusters, cluster)
			continue
		}
		samples, metricsErr := s.podMetrics(ctx, client, target.Namespace, appID, now)
		for _, pod := range pods {
			containers := pod.Containers
			if containers == nil {
				containers = []ContainerState{}
			}
			instance := Instance{
				Name: pod.Name, ClusterID: target.ClusterID, Cluster: target.Cluster,
				Namespace: target.Namespace, Phase: pod.Phase, Ready: pod.Ready,
				Restarts: pod.Restarts, Node: pod.NodeName, StartedAt: pod.StartedAt,
				Deleting: pod.Deleting, Containers: containers,
			}
			if sample, ok := samples[pod.Name]; ok {
				instance.CPUMemory = sample
			} else {
				missingReason := "sample_missing"
				if metricsErr != nil {
					missingReason = "metrics_unavailable"
				}
				instance.CPUMemory = &ResourceSample{Source: "metrics.k8s.io", MissingReason: missingReason}
			}
			if !matchesInstanceFilter(instance, filter) {
				continue
			}
			cluster.Pods = append(cluster.Pods, instance)
		}
		okClusters++
		report.Clusters = append(report.Clusters, cluster)
	}
	switch {
	case okClusters == len(targets) && len(targets) > 0:
		report.Completeness = "complete"
	case okClusters > 0:
		report.Completeness = "partial"
		report.Detail = "部分集群未取得实例状态，缺失部分不填零"
	default:
		report.Completeness = "missing"
		report.Detail = "没有集群返回实例状态；请检查集群连通性与凭据"
	}
	return report, nil
}

func matchesInstanceFilter(instance Instance, filter InstanceFilter) bool {
	if filter.Query != "" && !strings.Contains(strings.ToLower(instance.Name), strings.ToLower(filter.Query)) {
		return false
	}
	switch filter.State {
	case "":
		return true
	case "ready":
		return instance.Ready
	case "not_ready":
		return !instance.Ready
	case "unknown":
		return instance.Phase == "" || instance.Phase == "Unknown"
	default:
		return true
	}
}

// podMetrics reads one resource sample snapshot from metrics.k8s.io without zero-filling missing values.
func (s *Service) podMetrics(ctx context.Context, client *infra.ClusterClient, namespace, appID string,
	now time.Time) (map[string]*ResourceSample, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name      string `json:"name"`
				Timestamp string `json:"timestamp"`
			} `json:"metadata"`
			Timestamp  string `json:"timestamp"`
			Containers []struct {
				Usage struct {
					CPU    string `json:"cpu"`
					Memory string `json:"memory"`
				} `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	query := url.Values{}
	query.Set("labelSelector", managedByLabel+"="+managedByValue+","+appIDLabel+"="+appID+","+componentLabel+"!=pre-deploy")
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, err := client.Do(callCtx, http.MethodGet,
		"/apis/metrics.k8s.io/v1beta1/namespaces/"+namespace+"/pods?"+query.Encode(), nil, &list)
	if err != nil {
		return nil, err
	}
	switch {
	case status == http.StatusNotFound || status == http.StatusForbidden || status >= 500:
		return nil, fmt.Errorf("metrics API 不可用（HTTP %d）", status)
	case status < 200 || status >= 300:
		return nil, fmt.Errorf("metrics API 返回 HTTP %d", status)
	}
	out := make(map[string]*ResourceSample, len(list.Items))
	for _, item := range list.Items {
		sample := &ResourceSample{Source: "metrics.k8s.io"}
		timestamp := firstNonEmpty(item.Timestamp, item.Metadata.Timestamp)
		if timestamp != "" {
			if parsed, err := time.Parse(time.RFC3339, timestamp); err == nil {
				utc := parsed.UTC()
				sample.SampledAt = &utc
				sample.Stale = now.Sub(utc) > s.opts.MetricsSampleTTL
			}
		}
		valid := true
		var cpuTotal, memoryTotal int64
		for _, container := range item.Containers {
			cpu, cpuOK := parseQuantity(container.Usage.CPU, false)
			memory, memoryOK := parseQuantity(container.Usage.Memory, true)
			if !cpuOK || !memoryOK {
				valid = false
				break
			}
			cpuTotal += cpu
			memoryTotal += memory
		}
		if !valid || sample.SampledAt == nil {
			sample.MissingReason = "sample_unparsable"
		} else {
			sample.CPURequestedMillicores = &cpuTotal
			sample.MemoryBytes = &memoryTotal
		}
		out[item.Metadata.Name] = sample
	}
	return out, nil
}
