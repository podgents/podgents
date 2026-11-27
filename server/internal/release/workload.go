package release

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
)

// This file is the release module's minimal write surface against a real cluster: Namespace, Secret, Service and Deployment.
//
// Constraints:
//   - Only create/update objects the platform itself names (app.kubernetes.io/managed-by=podgents);
//     never modify other workloads the user already owns.
//   - Updates use read-modify-write and preserve resourceVersion, re-reading once on conflict to avoid clobbering concurrent changes.
//   - Rolling updates use maxUnavailable=0 / maxSurge=1; replicas of 0 means the service is stopped (no instances created),
//     which is neither "healthy" nor hidden as success.
//   - Sensitive values are written only to the cluster Secret; Deployment references them via secretKeyRef so plaintext never appears in the workload definition.

const (
	managedByLabel = "app.kubernetes.io/managed-by"
	managedByValue = "podgents"
	appNameLabel   = "app.kubernetes.io/name"
	workspaceLabel = "podgents.io/workspace-id"
	appIDLabel     = "podgents.io/app-id"
	releaseLabel   = "podgents.io/release-id"
	configAnno     = "podgents.io/config-version"
	releaseAnno    = "podgents.io/release-id"
	restartedAnno  = "podgents.io/restarted-at"
	componentLabel = "app.kubernetes.io/component"
)

// workloadNames holds stable object names derived from the app ID: repeated releases of the same app
// in the same namespace update the same objects, create no duplicates, and never delete other apps' workloads.
type workloadNames struct {
	Deployment string
	Service    string
	Secret     string
}

func namesForApp(appID string) workloadNames {
	suffix := shortID(appID)
	return workloadNames{
		Deployment: "podgents-app-" + suffix,
		Service:    "podgents-app-" + suffix,
		Secret:     "podgents-app-" + suffix,
	}
}

func shortID(id string) string {
	trimmed := strings.ReplaceAll(id, "-", "")
	if len(trimmed) > 8 {
		return trimmed[:8]
	}
	return trimmed
}

// workloadTarget is the input for one target deployment (all from the release snapshot, not live edits).
type workloadTarget struct {
	WorkspaceID   string
	AppID         string
	EnvironmentID string
	ClusterID     string
	Namespace     string
	ReleaseID     string
	ConfigVersion int
	// Attempt counts executions of the same target; it is part of the pre-deploy Job name so a retry
	// never reuses an object left by the previous run.
	Attempt    int
	Spec       SnapshotSpec
	Image      string
	Replicas   int
	SecretKeys []string
	SecretData map[string]string
}

func (w workloadTarget) labels() map[string]string {
	names := namesForApp(w.AppID)
	return map[string]string{
		managedByLabel: managedByValue,
		appNameLabel:   names.Deployment,
		componentLabel: "app",
		workspaceLabel: w.WorkspaceID,
		appIDLabel:     w.AppID,
	}
}

func (w workloadTarget) selector() map[string]string {
	names := namesForApp(w.AppID)
	return map[string]string{managedByLabel: managedByValue, appNameLabel: names.Deployment}
}

// anyMap converts a label map to map[string]any for in-place manifest edits and assertions.
func anyMap(values map[string]string) map[string]any {
	out := make(map[string]any, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func (w workloadTarget) containerEnv() []any {
	env := make([]any, 0, len(w.Spec.Env)+len(w.SecretKeys))
	keys := make([]string, 0, len(w.Spec.Env))
	for key := range w.Spec.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		env = append(env, map[string]any{"name": key, "value": w.Spec.Env[key]})
	}
	for _, key := range append([]string{}, w.SecretKeys...) {
		env = append(env, map[string]any{
			"name": key,
			"valueFrom": map[string]any{
				"secretKeyRef": map[string]any{"name": namesForApp(w.AppID).Secret, "key": key},
			},
		})
	}
	return env
}

func (w workloadTarget) resources() map[string]any {
	requests := map[string]any{}
	limits := map[string]any{}
	if value := w.Spec.Resources.CPURequestMillicores; value != nil {
		requests["cpu"] = strconv.FormatInt(*value, 10) + "m"
	}
	if value := w.Spec.Resources.MemoryRequestBytes; value != nil {
		requests["memory"] = strconv.FormatInt(*value, 10)
	}
	if value := w.Spec.Resources.CPULimitMillicores; value != nil {
		limits["cpu"] = strconv.FormatInt(*value, 10) + "m"
	}
	if value := w.Spec.Resources.MemoryLimitBytes; value != nil {
		limits["memory"] = strconv.FormatInt(*value, 10)
	}
	out := map[string]any{}
	if len(requests) > 0 {
		out["requests"] = requests
	}
	if len(limits) > 0 {
		out["limits"] = limits
	}
	return out
}

func (w workloadTarget) probe() map[string]any {
	if strings.TrimSpace(w.Spec.HealthCheck.Path) == "" {
		return nil
	}
	health := w.Spec.HealthCheck
	probe := map[string]any{
		"httpGet": map[string]any{
			"path": health.Path,
			"port": w.Spec.ServicePort,
		},
	}
	if health.InitialDelaySeconds > 0 {
		probe["initialDelaySeconds"] = health.InitialDelaySeconds
	}
	if health.PeriodSeconds > 0 {
		probe["periodSeconds"] = health.PeriodSeconds
	}
	if health.TimeoutSeconds > 0 {
		probe["timeoutSeconds"] = health.TimeoutSeconds
	}
	if health.FailureThreshold > 0 {
		probe["failureThreshold"] = health.FailureThreshold
	}
	return probe
}

func (w workloadTarget) container() map[string]any {
	container := map[string]any{
		"name":  "app",
		"image": w.Image,
		"ports": []any{map[string]any{
			"name": "http", "containerPort": w.Spec.ServicePort, "protocol": "TCP",
		}},
	}
	if len(w.Spec.Command) > 0 {
		container["command"] = stringSliceAny(w.Spec.Command)
	}
	if len(w.Spec.Args) > 0 {
		container["args"] = stringSliceAny(w.Spec.Args)
	}
	if env := w.containerEnv(); len(env) > 0 {
		container["env"] = env
	}
	if resources := w.resources(); len(resources) > 0 {
		container["resources"] = resources
	}
	if probe := w.probe(); probe != nil {
		// Only readiness is configured: a Running container is not ready for traffic; ready count is the health evidence.
		container["readinessProbe"] = probe
	}
	return container
}

func stringSliceAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func (w workloadTarget) deploymentObject(restartedAt string) map[string]any {
	names := namesForApp(w.AppID)
	podAnnotations := map[string]any{
		configAnno:  strconv.Itoa(w.ConfigVersion),
		releaseAnno: w.ReleaseID,
	}
	if restartedAt != "" {
		podAnnotations[restartedAnno] = restartedAt
	}
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name": names.Deployment, "namespace": w.Namespace,
			"labels": anyMap(w.labels()),
		},
		"spec": map[string]any{
			"replicas": w.Replicas,
			"selector": map[string]any{"matchLabels": anyMap(w.selector())},
			"strategy": map[string]any{
				"type": "RollingUpdate",
				"rollingUpdate": map[string]any{
					"maxUnavailable": 0, "maxSurge": 1,
				},
			},
			"revisionHistoryLimit": 5,
			"template": map[string]any{
				"metadata": map[string]any{
					"labels": anyMap(w.labels()), "annotations": podAnnotations,
				},
				"spec": map[string]any{"containers": []any{w.container()}},
			},
		},
	}
}

func (w workloadTarget) serviceObject() map[string]any {
	names := namesForApp(w.AppID)
	selector := w.selector()
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name": names.Service, "namespace": w.Namespace, "labels": anyMap(w.labels()),
		},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": anyMap(selector),
			"ports": []any{map[string]any{
				"name": "http", "port": w.Spec.ServicePort, "targetPort": w.Spec.ServicePort,
				"protocol": "TCP",
			}},
		},
	}
}

func (w workloadTarget) secretObject(resourceVersion string) map[string]any {
	names := namesForApp(w.AppID)
	data := map[string]any{}
	for key, value := range w.SecretData {
		data[key] = base64.StdEncoding.EncodeToString([]byte(value))
	}
	metadata := map[string]any{
		"name": names.Secret, "namespace": w.Namespace, "labels": anyMap(w.labels()),
	}
	if resourceVersion != "" {
		metadata["resourceVersion"] = resourceVersion
	}
	return map[string]any{
		"apiVersion": "v1", "kind": "Secret", "metadata": metadata,
		"type": "Opaque", "data": data,
	}
}

func deploymentPath(namespace, name string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/deployments/" + name
}

func deploymentsPath(namespace string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/deployments"
}

func servicePath(namespace, name string) string {
	return "/api/v1/namespaces/" + namespace + "/services/" + name
}

func servicesPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/services"
}

func secretPath(namespace, name string) string {
	return "/api/v1/namespaces/" + namespace + "/secrets/" + name
}

func secretsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/secrets"
}

// getObject reads one object; 404 returns found=false and is not an error.
func getObject(ctx context.Context, client *infra.ClusterClient, path string) (map[string]any, bool, error) {
	var object map[string]any
	status, err := client.Do(ctx, http.MethodGet, path, nil, &object)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if status < 200 || status >= 300 {
		return nil, false, fmt.Errorf("读取对象返回 HTTP %d", status)
	}
	return object, true, nil
}

// applySecret writes the snapshot's secret references into a cluster Secret. With no secret references
// the old Secret is deleted so stale keys from a previous version cannot be picked up by later workloads.
func applySecret(ctx context.Context, client *infra.ClusterClient, target workloadTarget) (map[string]any, error) {
	names := namesForApp(target.AppID)
	if err := client.EnsureNamespace(ctx, target.Namespace, target.WorkspaceID); err != nil {
		return nil, err
	}
	if len(target.SecretKeys) == 0 {
		status, err := client.Do(ctx, http.MethodDelete, secretPath(target.Namespace, names.Secret), nil, nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"secret": names.Secret, "removed": status == http.StatusOK || status == http.StatusNotFound}, nil
	}
	existing, found, err := getObject(ctx, client, secretPath(target.Namespace, names.Secret))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	status := 0
	if !found {
		// A create must not carry a resourceVersion: the API server rejects such a request instead of
		// reporting a name conflict, which would fail every release after the first one.
		status, err = client.Do(ctx, http.MethodPost, secretsPath(target.Namespace), target.secretObject(""), &out)
		if err != nil {
			return nil, err
		}
		if status == http.StatusConflict {
			// Another writer created the Secret between the read and the write: update it instead.
			existing, found, err = getObject(ctx, client, secretPath(target.Namespace, names.Secret))
			if err != nil {
				return nil, err
			}
		}
	}
	if found {
		body := target.secretObject(metadataString(existing, "resourceVersion"))
		status, err = client.Do(ctx, http.MethodPut, secretPath(target.Namespace, names.Secret), body, &out)
		if err != nil {
			return nil, err
		}
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("写入应用 Secret 返回 HTTP %d", status)
	}
	return map[string]any{"secret": names.Secret, "keys": target.SecretKeys}, nil
}

// applyService creates or updates the Service. Updates keep the cluster-assigned clusterIP and change only ports and selector.
func applyService(ctx context.Context, client *infra.ClusterClient, target workloadTarget) (map[string]any, error) {
	names := namesForApp(target.AppID)
	desired := target.serviceObject()
	existing, found, err := getObject(ctx, client, servicePath(target.Namespace, names.Service))
	if err != nil {
		return nil, err
	}
	var object map[string]any
	status := 0
	if !found {
		status, err = client.Do(ctx, http.MethodPost, servicesPath(target.Namespace), desired, &object)
	} else {
		spec, _ := existing["spec"].(map[string]any)
		if spec != nil {
			spec["ports"] = desired["spec"].(map[string]any)["ports"]
			spec["selector"] = desired["spec"].(map[string]any)["selector"]
		}
		existing["metadata"] = mergeMetadata(existing["metadata"], desired["metadata"].(map[string]any)["labels"])
		status, err = client.Do(ctx, http.MethodPut, servicePath(target.Namespace, names.Service), existing, &object)
	}
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("写入应用 Service 返回 HTTP %d", status)
	}
	return map[string]any{"service": names.Service, "port": target.Spec.ServicePort}, nil
}

// applyDeployment creates or rolls out the Deployment.
func applyDeployment(ctx context.Context, client *infra.ClusterClient, target workloadTarget) (map[string]any, bool, error) {
	names := namesForApp(target.AppID)
	desired := target.deploymentObject("")
	existing, found, err := getObject(ctx, client, deploymentPath(target.Namespace, names.Deployment))
	if err != nil {
		return nil, false, err
	}
	var object map[string]any
	status := 0
	if !found {
		status, err = client.Do(ctx, http.MethodPost, deploymentsPath(target.Namespace), desired, &object)
	} else {
		restartedAt := ""
		if spec, ok := existing["spec"].(map[string]any); ok {
			if template, ok := spec["template"].(map[string]any); ok {
				if annotations, ok := template["metadata"].(map[string]any); ok {
					// Keep the existing restart marker so a normal release does not overwrite the last restart.
					if value, ok := annotations[restartedAnno].(string); ok {
						restartedAt = value
					}
				}
			}
		}
		updated := desired
		if resourceVersion := metadataString(existing, "resourceVersion"); resourceVersion != "" {
			updated["metadata"].(map[string]any)["resourceVersion"] = resourceVersion
		}
		if restartedAt != "" {
			annotations := updated["spec"].(map[string]any)["template"].(map[string]any)["metadata"].(map[string]any)["annotations"].(map[string]any)
			annotations[restartedAnno] = restartedAt
		}
		annotations := updated["spec"].(map[string]any)["template"].(map[string]any)["metadata"].(map[string]any)["annotations"].(map[string]any)
		annotations["podgents.io/revision"] = strconv.FormatInt(time.Now().UTC().UnixNano(), 10)
		status, err = client.Do(ctx, http.MethodPut, deploymentPath(target.Namespace, names.Deployment), updated, &object)
		if err == nil && status == http.StatusConflict {
			// Concurrent write conflict: re-read resourceVersion and write again, retrying at most once to avoid an unbounded loop.
			refetched, ok, refetchErr := getObject(ctx, client, deploymentPath(target.Namespace, names.Deployment))
			if refetchErr != nil {
				return nil, false, refetchErr
			}
			if ok {
				updated["metadata"].(map[string]any)["resourceVersion"] = metadataString(refetched, "resourceVersion")
				status, err = client.Do(ctx, http.MethodPut, deploymentPath(target.Namespace, names.Deployment), updated, &object)
			}
		}
	}
	if err != nil {
		return nil, found, err
	}
	if status < 200 || status >= 300 {
		return nil, found, fmt.Errorf("写入应用 Deployment 返回 HTTP %d", status)
	}
	return map[string]any{
		"deployment": names.Deployment, "namespace": target.Namespace,
		"replicas": target.Replicas, "image": target.Image,
	}, found, nil
}

// mergeMetadata overlays platform labels on top of existing labels.
func mergeMetadata(raw any, labels any) map[string]any {
	metadata := map[string]any{}
	if existing, ok := raw.(map[string]any); ok {
		for key, value := range existing {
			metadata[key] = value
		}
	}
	merged := map[string]any{}
	if existing, ok := metadata["labels"].(map[string]any); ok {
		for key, value := range existing {
			merged[key] = value
		}
	}
	if incoming, ok := labels.(map[string]any); ok {
		for key, value := range incoming {
			merged[key] = value
		}
	} else if incoming, ok := labels.(map[string]string); ok {
		for key, value := range incoming {
			merged[key] = value
		}
	}
	metadata["labels"] = merged
	return metadata
}

func metadataString(object map[string]any, key string) string {
	metadata, _ := object["metadata"].(map[string]any)
	value, _ := metadata[key].(string)
	return value
}

func metadataInt64(object map[string]any, key string) int64 {
	metadata, _ := object["metadata"].(map[string]any)
	switch typed := metadata[key].(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case int:
		return int64(typed)
	}
	return 0
}

// podSummary is a verifiable summary of one instance.
type podSummary struct {
	Name      string `json:"name"`
	Phase     string `json:"phase"`
	Ready     bool   `json:"ready"`
	Restarts  int    `json:"restarts"`
	Deleting  bool   `json:"deleting,omitempty"`
	NodeName  string `json:"node,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	// Reason comes from the container waiting reason; used to map deployment failures to stable codes matching the cluster.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// podSelector matches only the app's own pods. Pre-deploy Job pods carry the same app labels but
// component=pre-deploy, so the component term keeps one-shot tasks out of the instance list.
func podSelector(appID string) string {
	names := namesForApp(appID)
	return appNameLabel + "=" + names.Deployment + "," + managedByLabel + "=" + managedByValue +
		"," + componentLabel + "=app"
}

// listPods lists instances for a target. The selector is derived from platform labels, never user input.
func listPods(ctx context.Context, client *infra.ClusterClient, namespace, appID string) ([]podSummary, error) {
	var list struct {
		Items []map[string]any `json:"items"`
	}
	query := url.Values{}
	query.Set("labelSelector", podSelector(appID))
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

func summarizePod(item map[string]any) podSummary {
	pod := podSummary{Name: metadataString(item, "name")}
	if _, ok := item["metadata"].(map[string]any)["deletionTimestamp"]; ok {
		pod.Deleting = true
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
	readyCount := 0
	for _, raw := range containers {
		container, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if ready, ok := container["ready"].(bool); ok && ready {
			readyCount++
		}
		if restarts, ok := container["restartCount"].(float64); ok {
			pod.Restarts += int(restarts)
		}
		if state, ok := container["state"].(map[string]any); ok {
			if waiting, ok := state["waiting"].(map[string]any); ok {
				if reason, ok := waiting["reason"].(string); ok && pod.Reason == "" {
					pod.Reason = reason
				}
				if msg, ok := waiting["message"].(string); ok && pod.Message == "" {
					pod.Message = msg
				}
			}
			if running, ok := state["running"].(map[string]any); ok && pod.StartedAt == "" {
				if startedAt, ok := running["startedAt"].(string); ok {
					pod.StartedAt = startedAt
				}
			}
		}
	}
	pod.Ready = pod.Phase == "Running" && len(containers) > 0 && readyCount == len(containers)
	// Report a readable reason for unscheduled instances so resource shortages are visible (not faked as "still starting").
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

// rolloutState is the observed result of one rollout. health is only ready/not_ready/unknown;
// Stopped means "service stopped with 0 replicas", an explicit outcome treated as neither failure nor healthy.
type rolloutState struct {
	Health   string
	Detail   string
	Evidence map[string]any
	Failure  *Failure
	Stopped  bool
}

// observeRollout reads back Deployment status to decide whether it is truly ready.
// "Running but not Ready" is not success; unreadable status is unknown, not healthy.
func observeRollout(ctx context.Context, client *infra.ClusterClient, target workloadTarget,
	stage string, now time.Time) rolloutState {
	names := namesForApp(target.AppID)
	object, found, err := getObject(ctx, client, deploymentPath(target.Namespace, names.Deployment))
	if err != nil {
		return rolloutState{
			Health: "unknown", Detail: "读取 Deployment 失败，结果未知：" + err.Error(),
			Failure: &Failure{Stage: stage, Code: "cluster_unreachable", Message: "读取 Deployment 失败", At: now},
		}
	}
	if !found {
		return rolloutState{
			Health: "not_ready", Detail: "Deployment 不存在",
			Failure: &Failure{Stage: stage, Code: "workload_not_found", Message: "目标集群上没有该应用的 Deployment", At: now},
		}
	}
	desired := intFromAny(object, "spec", "replicas")
	statusMap, _ := object["status"].(map[string]any)
	ready := intFromMap(statusMap, "readyReplicas")
	available := intFromMap(statusMap, "availableReplicas")
	updated := intFromMap(statusMap, "updatedReplicas")
	total := intFromMap(statusMap, "replicas")
	generation := metadataInt64(object, "generation")
	observed := int64(intFromMap(statusMap, "observedGeneration"))
	evidence := map[string]any{
		"observed_at": now.Format(time.RFC3339), "desired_replicas": desired,
		"ready_replicas": ready, "available_replicas": available,
		"updated_replicas": updated, "replicas": total,
		"generation": generation, "observed_generation": observed,
	}
	if generation > 0 && observed > 0 && observed < generation {
		return rolloutState{
			Health: "not_ready", Detail: "控制器尚未处理最新配置", Evidence: evidence,
			Failure: &Failure{Stage: "verifying_health", Code: "rollout_not_observed", Message: "Deployment 尚未被控制器观察到最新 generation", At: now},
		}
	}
	if desired == 0 {
		// Zero replicas is an explicit stopped state: no instances and no available replicas, never "running healthy".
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
	if ready >= desired && available >= desired && updated >= desired && total <= desired {
		return rolloutState{Health: "ready", Detail: fmt.Sprintf("全部 %d 个实例就绪", desired), Evidence: evidence}
	}
	return rolloutState{
		Health:   "not_ready",
		Detail:   fmt.Sprintf("实例就绪 %d/%d（可用 %d，已更新 %d）", ready, desired, available, updated),
		Evidence: evidence,
		Failure:  &Failure{Stage: "verifying_health", Code: "instances_not_ready", Message: "实例未全部就绪", At: now},
	}
}

func intFromAny(object map[string]any, section, key string) int {
	value, _ := object[section].(map[string]any)
	return intFromMap(value, key)
}

func intFromMap(object map[string]any, key string) int {
	if object == nil {
		return 0
	}
	switch typed := object[key].(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case int64:
		return int(typed)
	}
	return 0
}

// exitWorkload tears down this app environment's workload and ingress backend objects on a cluster.
// It deletes only objects derived from this app ID in the platform namespace, never other apps or user workloads.
func exitWorkload(ctx context.Context, client *infra.ClusterClient, target workloadTarget,
	ingressIDs []string) map[string]any {
	names := namesForApp(target.AppID)
	deleted := make([]string, 0)
	failures := make([]string, 0)
	remove := func(path, label string) {
		status, err := client.Do(ctx, http.MethodDelete, path, nil, nil)
		if err != nil {
			failures = append(failures, label+": "+err.Error())
			return
		}
		if status == http.StatusNotFound {
			return
		}
		if status < 200 || status >= 300 {
			failures = append(failures, fmt.Sprintf("%s: HTTP %d", label, status))
			return
		}
		deleted = append(deleted, label)
	}
	remove(deploymentPath(target.Namespace, names.Deployment), "deployment")
	remove(servicePath(target.Namespace, names.Service), "service")
	remove(secretPath(target.Namespace, names.Secret), "secret")
	for _, ingressID := range ingressIDs {
		suffix := shortID(ingressID)
		remove("/apis/networking.k8s.io/v1/namespaces/"+target.Namespace+"/ingresses/podgents-ingress-"+suffix, "ingress/"+suffix)
		remove(secretPath(target.Namespace, "podgents-tls-"+suffix), "tls-secret/"+suffix)
	}
	// Teardown must be verified by reading back: if the Deployment still exists, it was not actually removed.
	_, stillThere, err := getObject(ctx, client, deploymentPath(target.Namespace, names.Deployment))
	if err != nil {
		failures = append(failures, "verify: "+err.Error())
	}
	if stillThere {
		failures = append(failures, "verify: Deployment 仍然存在")
	}
	return map[string]any{"deleted": deleted, "failures": failures, "verified": len(failures) == 0}
}

// parseQuantity parses a Kubernetes CPU/memory quantity (e.g. 250m, 1.5, 64Mi, 1Gi).
// It returns an integer in millicores or bytes; missing input gives 0 with ok=false rather than a guessed magnitude.
func parseQuantity(raw string, memory bool) (int64, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, false
	}
	units := map[string]float64{
		"n": 1e-9, "u": 1e-6, "m": 1e-3, "": 1,
		"k": 1e3, "K": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "P": 1e15, "E": 1e18,
		"Ki": 1024, "Mi": 1024 * 1024, "Gi": 1024 * 1024 * 1024,
		"Ti": 1024 * 1024 * 1024 * 1024, "Pi": 1024 * 1024 * 1024 * 1024 * 1024,
	}
	index := len(value)
	for index > 0 {
		ch := value[index-1]
		isDigit := ch >= '0' && ch <= '9'
		if isDigit || ch == '.' {
			break
		}
		index--
	}
	number, err := strconv.ParseFloat(value[:index], 64)
	if err != nil {
		return 0, false
	}
	multiplier, ok := units[value[index:]]
	if !ok {
		return 0, false
	}
	if memory {
		return int64(number * multiplier), true
	}
	// CPU: convert to cores first, then to millicores. Real metrics.k8s.io pod usage is often
	// reported in nanocores (e.g. "158204n"); truncating directly yields 0, and 0 is also a
	// legitimate sample value, so treating it as "no sample" produces memory but no CPU. Positive
	// values are rounded up to 1m to match kubectl top (same pod shows 1m); a real 0 still returns 0.
	cores := number * multiplier
	millicores := int64(cores * 1000)
	if millicores == 0 && cores > 0 {
		return 1, true
	}
	return millicores, true
}

func (w workloadTarget) preDeployJobObject(jobName string) map[string]any {
	container := map[string]any{
		"name":    "pre-deploy",
		"image":   w.Image,
		"command": stringSliceAny(w.Spec.PreDeployCommand),
	}
	if env := w.containerEnv(); len(env) > 0 {
		container["env"] = env
	}
	if resources := w.resources(); len(resources) > 0 {
		container["resources"] = resources
	}
	labels := anyMap(w.labels())
	labels[releaseLabel] = w.ReleaseID
	labels[componentLabel] = "pre-deploy"
	return map[string]any{
		"apiVersion": "batch/v1",
		"kind":       "Job",
		"metadata": map[string]any{
			"name":      jobName,
			"namespace": w.Namespace,
			"labels":    labels,
		},
		"spec": map[string]any{
			"backoffLimit":            0,
			"ttlSecondsAfterFinished": 3600,
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels},
				"spec": map[string]any{
					"restartPolicy": "Never",
					"containers":    []any{container},
				},
			},
		},
	}
}

// preDeployJobName derives the Job name from the release and its attempt number, so every retry gets
// a fresh object instead of colliding with the previous attempt's Job.
func (w workloadTarget) preDeployJobName() string {
	attempt := w.Attempt
	if attempt < 1 {
		attempt = 1
	}
	return "podgents-job-" + shortID(w.ReleaseID) + "-a" + strconv.Itoa(attempt)
}

// runPreDeployJob creates a one-shot batch/v1 Job for migrations/init tasks and waits until completion or timeout.
func runPreDeployJob(ctx context.Context, client *infra.ClusterClient, target workloadTarget, timeout, poll time.Duration) (string, error) {
	jobName := target.preDeployJobName()
	jobsPath := "/apis/batch/v1/namespaces/" + target.Namespace + "/jobs"
	jobPath := jobsPath + "/" + jobName

	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	_, found, err := getObject(callCtx, client, jobPath)
	cancel()
	if err != nil {
		return jobName, err
	}
	if found {
		if err := deleteJobObject(ctx, client, jobPath); err != nil {
			return jobName, err
		}
	}
	createCtx, createCancel := context.WithTimeout(ctx, client.Timeout())
	status, err := client.Do(createCtx, http.MethodPost, jobsPath, target.preDeployJobObject(jobName), nil)
	createCancel()
	if err != nil {
		return jobName, err
	}
	if status < 200 || status >= 300 {
		return jobName, fmt.Errorf("创建发布前迁移任务返回 HTTP %d", status)
	}

	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	if poll <= 0 {
		poll = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		getCtx, getCancel := context.WithTimeout(ctx, client.Timeout())
		obj, ok, getErr := getObject(getCtx, client, jobPath)
		getCancel()
		if getErr == nil && ok {
			statusMap, _ := obj["status"].(map[string]any)
			if intFromMap(statusMap, "succeeded") >= 1 {
				return jobName, nil
			}
			if intFromMap(statusMap, "failed") >= 1 {
				return jobName, fmt.Errorf("发布前迁移任务 %s 执行失败", jobName)
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return jobName, fmt.Errorf("发布前迁移任务 %s 在等待时间内未完成", jobName)
		}
		select {
		case <-ctx.Done():
			return jobName, fmt.Errorf("发布前迁移任务 %s 被取消", jobName)
		case <-time.After(poll):
		}
	}
}

// deleteJobObject removes a Job left by an earlier run of the same attempt and waits until the object
// is gone: a foreground delete plus this wait keeps the following create from failing with 409 while
// the old Job is still terminating.
func deleteJobObject(ctx context.Context, client *infra.ClusterClient, jobPath string) error {
	delCtx, delCancel := context.WithTimeout(ctx, client.Timeout())
	status, err := client.Do(delCtx, http.MethodDelete, jobPath+"?propagationPolicy=Foreground", nil, nil)
	delCancel()
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return nil
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("清理上次发布前任务返回 HTTP %d", status)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		getCtx, getCancel := context.WithTimeout(ctx, client.Timeout())
		_, exists, getErr := getObject(getCtx, client, jobPath)
		getCancel()
		if getErr != nil {
			return getErr
		}
		if !exists {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("上次发布前任务 %s 未在等待时间内删除", jobPath)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
