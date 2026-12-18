package release

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

// podSummary is a verifiable summary of one Pod instance.
type podSummary struct {
	Name       string           `json:"name"`
	Phase      string           `json:"phase"`
	Ready      bool             `json:"ready"`
	Restarts   int              `json:"restarts"`
	Deleting   bool             `json:"deleting,omitempty"`
	NodeName   string           `json:"node,omitempty"`
	StartedAt  string           `json:"started_at,omitempty"`
	Reason     string           `json:"reason,omitempty"`
	Message    string           `json:"message,omitempty"`
	Containers []ContainerState `json:"-"`
}

// rolloutState is the observed rollout readiness for a workload unit.
type rolloutState struct {
	Health   string
	Detail   string
	Evidence map[string]any
	Failure  *Failure
	Stopped  bool
}

func summarizePod(item map[string]any) podSummary {
	pod := podSummary{Name: metadataString(item, "name")}
	if meta, ok := item["metadata"].(map[string]any); ok {
		if _, deleting := meta["deletionTimestamp"]; deleting {
			pod.Deleting = true
		}
	}
	status, _ := item["status"].(map[string]any)
	if phase, ok := status["phase"].(string); ok {
		pod.Phase = phase
	}
	spec, _ := item["spec"].(map[string]any)
	if node, ok := spec["nodeName"].(string); ok {
		pod.NodeName = node
	}
	containers, _ := status["containerStatuses"].([]any)
	pod.Containers = make([]ContainerState, 0, len(containers))
	readyCount := 0
	for _, raw := range containers {
		container, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		state := ContainerState{}
		state.Name, _ = container["name"].(string)
		if ready, ok := container["ready"].(bool); ok {
			state.Ready = ready
			if ready {
				readyCount++
			}
		}
		if restarts, ok := container["restartCount"].(float64); ok {
			state.Restarts = int(restarts)
			pod.Restarts += int(restarts)
		}
		if rawState, ok := container["state"].(map[string]any); ok {
			if waiting, ok := rawState["waiting"].(map[string]any); ok {
				if reason, ok := waiting["reason"].(string); ok {
					state.Reason = reason
					if pod.Reason == "" {
						pod.Reason = reason
					}
				}
				if msg, ok := waiting["message"].(string); ok && pod.Message == "" {
					pod.Message = msg
				}
			}
			if running, ok := rawState["running"].(map[string]any); ok && pod.StartedAt == "" {
				if startedAt, ok := running["startedAt"].(string); ok {
					pod.StartedAt = startedAt
				}
			}
		}
		pod.Containers = append(pod.Containers, state)
	}
	pod.Ready = pod.Phase == "Running" && len(containers) > 0 && readyCount == len(containers)
	if status != nil {
		conditions, _ := status["conditions"].([]any)
		for _, raw := range conditions {
			condition, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if condition["type"] == "PodScheduled" && condition["status"] == "False" && pod.Reason == "" {
				if reason, ok := condition["reason"].(string); ok {
					pod.Reason = reason
				}
			}
		}
	}
	return pod
}

// getActiveWorkload resolves an existing Deployment or StatefulSet object by name.
func getActiveWorkload(ctx context.Context, client *infra.ClusterClient, namespace, name string) (map[string]any, string, string, bool, error) {
	depPath := deploymentPath(namespace, name)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	obj, found, err := getObject(callCtx, client, depPath)
	cancel()
	if err != nil {
		return nil, "", "", false, err
	}
	if found {
		return obj, app.WorkloadKindDeployment, depPath, true, nil
	}
	stsPath := statefulsetPath(namespace, name)
	callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
	obj, found, err = getObject(callCtx, client, stsPath)
	cancel()
	if err != nil {
		return nil, "", "", false, err
	}
	if found {
		return obj, app.WorkloadKindStatefulSet, stsPath, true, nil
	}
	return nil, "", "", false, nil
}

func observeUnitRollout(ctx context.Context, client *infra.ClusterClient, unit workloadUnit,
	stage string, now time.Time) rolloutState {
	isStateful := unit.WorkloadKind == app.WorkloadKindStatefulSet
	path := deploymentPath(unit.Namespace, unit.WorkloadName)
	kindLabel := "Deployment"
	if isStateful {
		path = statefulsetPath(unit.Namespace, unit.WorkloadName)
		kindLabel = "StatefulSet"
	}
	object, found, err := getObject(ctx, client, path)
	if err != nil {
		return rolloutState{
			Health: "unknown", Detail: fmt.Sprintf("读取 %s 失败，结果未知：%s", kindLabel, err.Error()),
			Failure: &Failure{Stage: stage, Code: "cluster_unreachable", Message: "读取 " + kindLabel + " 失败", At: now},
		}
	}
	if !found {
		return rolloutState{
			Health: "not_ready", Detail: kindLabel + " 不存在",
			Failure: &Failure{Stage: stage, Code: "workload_not_found", Message: "目标集群上没有该应用的 " + kindLabel, At: now},
		}
	}
	desired := intFromAny(object, "spec", "replicas")
	statusMap, _ := object["status"].(map[string]any)
	ready := intFromMap(statusMap, "readyReplicas")
	available := intFromMap(statusMap, "availableReplicas")
	current := intFromMap(statusMap, "currentReplicas")
	updated := intFromMap(statusMap, "updatedReplicas")
	total := intFromMap(statusMap, "replicas")
	generation := metadataInt64(object, "generation")
	observed := int64(intFromMap(statusMap, "observedGeneration"))
	currentRevision, _ := statusMap["currentRevision"].(string)
	updateRevision, _ := statusMap["updateRevision"].(string)
	evidence := map[string]any{
		"observed_at": now.Format(time.RFC3339), "workload_kind": unit.WorkloadKind,
		"desired_replicas": desired, "ready_replicas": ready,
		"available_replicas": available, "current_replicas": current,
		"updated_replicas": updated, "replicas": total,
		"generation": generation, "observed_generation": observed,
		"current_revision": currentRevision, "update_revision": updateRevision,
	}
	if generation > 0 && observed > 0 && observed < generation {
		return rolloutState{
			Health: "not_ready", Detail: "控制器尚未处理最新配置", Evidence: evidence,
			Failure: &Failure{Stage: "verifying_health", Code: "rollout_not_observed", Message: kindLabel + " 尚未被控制器观察到最新 generation", At: now},
		}
	}
	if desired == 0 {
		if total == 0 && ready == 0 {
			evidence["stopped"] = true
			return rolloutState{
				Health: "not_ready", Detail: "副本数为 0：应用已停服，没有可接流量的实例",
				Evidence: evidence, Stopped: true,
			}
		}
		return rolloutState{
			Health: "not_ready", Detail: "期望 0 副本但集群仍有实例", Evidence: evidence,
			Failure: &Failure{Stage: "verifying_health", Code: "scale_not_converged", Message: "仍有实例在运行", At: now},
		}
	}
	if isStateful {
		if !statefulSetRevisionsConverged(statusMap) {
			return rolloutState{
				Health: "not_ready", Detail: "StatefulSet 滚动尚未收敛", Evidence: evidence,
				Failure: &Failure{Stage: "verifying_health", Code: "rollout_not_converged", Message: "StatefulSet 的 currentRevision 与 updateRevision 不一致", At: now},
			}
		}
		if ready >= desired && updated >= desired && current >= desired && total <= desired {
			return rolloutState{Health: "ready", Detail: fmt.Sprintf("全部 %d 个有状态实例就绪", desired), Evidence: evidence}
		}
	} else if ready >= desired && available >= desired && updated >= desired && total <= desired {
		return rolloutState{Health: "ready", Detail: fmt.Sprintf("全部 %d 个实例就绪", desired), Evidence: evidence}
	}
	return rolloutState{
		Health:   "not_ready",
		Detail:   fmt.Sprintf("实例就绪 %d/%d（已更新 %d）", ready, desired, updated),
		Evidence: evidence,
		Failure:  &Failure{Stage: "verifying_health", Code: "instances_not_ready", Message: "实例未全部就绪", At: now},
	}
}

func observeUnitEndpoints(ctx context.Context, client *infra.ClusterClient, unit workloadUnit, now time.Time) rolloutState {
	serviceName := firstNonEmpty(unit.ServiceName, unit.WorkloadName)
	path := "/api/v1/namespaces/" + unit.Namespace + "/endpoints/" + serviceName
	object, found, err := getObject(ctx, client, path)
	if err != nil {
		return rolloutState{
			Health: "unknown", Detail: fmt.Sprintf("读取 Service %s 端点失败，结果未知：%s", serviceName, err.Error()),
			Failure: &Failure{Stage: "verifying_health", Code: "cluster_unreachable", Message: "读取 Service 端点失败", At: now},
		}
	}
	evidence := map[string]any{"observed_at": now.Format(time.RFC3339), "service": serviceName}
	if !found {
		evidence["ready_addresses"] = 0
		return rolloutState{
			Health: "not_ready", Detail: fmt.Sprintf("Service %s 尚未创建", serviceName), Evidence: evidence,
			Failure: &Failure{Stage: "verifying_health", Code: "service_not_ready", Message: "Service 尚未创建", At: now},
		}
	}
	ready, notReady := endpointAddressCount(object)
	evidence["ready_addresses"] = ready
	evidence["not_ready_addresses"] = notReady
	if ready > 0 {
		return rolloutState{Health: "ready", Detail: fmt.Sprintf("Service %s 已有 %d 个就绪端点", serviceName, ready), Evidence: evidence}
	}
	return rolloutState{
		Health: "not_ready", Detail: fmt.Sprintf("Service %s 还没有就绪端点（not ready %d）", serviceName, notReady), Evidence: evidence,
		Failure: &Failure{Stage: "verifying_health", Code: "service_not_ready", Message: "Service 还没有就绪端点", At: now},
	}
}

func endpointAddressCount(object map[string]any) (ready, notReady int) {
	subsets, _ := object["subsets"].([]any)
	for _, raw := range subsets {
		subset, _ := raw.(map[string]any)
		if addresses, ok := subset["addresses"].([]any); ok {
			ready += len(addresses)
		}
		if addresses, ok := subset["notReadyAddresses"].([]any); ok {
			notReady += len(addresses)
		}
	}
	return ready, notReady
}

func statefulSetRevisionsConverged(status map[string]any) bool {
	current, _ := status["currentRevision"].(string)
	updated, _ := status["updateRevision"].(string)
	return current == "" || updated == "" || current == updated
}

func unitPodSelector(workloadName string) string {
	return appNameLabel + "=" + workloadName + "," + managedByLabel + "=" + managedByValue +
		"," + componentLabel + "!=pre-deploy"
}

func listPodsForUnit(ctx context.Context, client *infra.ClusterClient, namespace, workloadName string) ([]podSummary, error) {
	var list struct {
		Items []map[string]any `json:"items"`
	}
	query := url.Values{}
	query.Set("labelSelector", unitPodSelector(workloadName))
	status, err := client.Do(ctx, http.MethodGet,
		"/api/v1/namespaces/"+namespace+"/pods?"+query.Encode(), nil, &list)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("读取实例列表返回 HTTP %d", status)
	}
	out := make([]podSummary, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, summarizePod(item))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
