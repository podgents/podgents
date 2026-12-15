package release

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/app"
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
	health := w.Spec.HealthCheck
	kind := app.ResolveHealthCheckType(health)
	if kind == "" {
		return nil
	}
	probe := map[string]any{}
	port := health.Port
	if port <= 0 {
		port = w.Spec.ServicePort
	}
	switch kind {
	case app.HealthCheckHTTP:
		probe["httpGet"] = map[string]any{
			"path": health.Path,
			"port": port,
		}
	case app.HealthCheckTCP:
		probe["tcpSocket"] = map[string]any{
			"port": port,
		}
	case app.HealthCheckExec:
		probe["exec"] = map[string]any{
			"command": stringSliceAny(health.Command),
		}
	default:
		return nil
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

func stringSliceAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func buildSecretObject(namespace, name, secretType, resourceVersion string, labels map[string]string, rawData map[string][]byte) map[string]any {
	data := map[string]any{}
	for key, value := range rawData {
		data[key] = base64.StdEncoding.EncodeToString(value)
	}
	metadata := map[string]any{
		"name": name, "namespace": namespace, "labels": anyMap(labels),
	}
	if resourceVersion != "" {
		metadata["resourceVersion"] = resourceVersion
	}
	return map[string]any{
		"apiVersion": "v1", "kind": "Secret", "metadata": metadata,
		"type": secretType, "data": data,
	}
}

func (w workloadTarget) secretObject(resourceVersion string) map[string]any {
	names := namesForApp(w.AppID)
	rawData := make(map[string][]byte, len(w.SecretData))
	for key, value := range w.SecretData {
		rawData[key] = []byte(value)
	}
	return buildSecretObject(w.Namespace, names.Secret, "Opaque", resourceVersion, w.labels(), rawData)
}

func dockerConfigServer(host, imageRef string) string {
	trimmed := strings.TrimSpace(host)
	if trimmed != "" {
		if strings.Contains(trimmed, "://") {
			if parsed, err := url.Parse(trimmed); err == nil && parsed.Host != "" {
				trimmed = parsed.Host
			}
		} else if idx := strings.Index(trimmed, "/"); idx > 0 {
			trimmed = trimmed[:idx]
		}
	}
	if trimmed == "" {
		trimmed = registryHostFromImage(imageRef)
	}
	lower := strings.ToLower(trimmed)
	if lower == "docker.io" || lower == "index.docker.io" || lower == "registry-1.docker.io" {
		return "https://index.docker.io/v1/"
	}
	return trimmed
}

func registryHostFromImage(image string) string {
	image = strings.TrimSpace(image)
	if at := strings.Index(image, "@"); at >= 0 {
		image = image[:at]
	}
	slash := strings.Index(image, "/")
	if slash < 0 {
		return "docker.io"
	}
	first := image[:slash]
	if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
		return first
	}
	return "docker.io"
}

func buildDockerConfigJSON(server, username, password string) ([]byte, error) {
	authToken := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
	payload := map[string]any{
		"auths": map[string]any{
			server: map[string]any{
				"username": username,
				"password": password,
				"auth":     authToken,
			},
		},
	}
	return json.Marshal(payload)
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

func applyNamedSecret(ctx context.Context, client *infra.ClusterClient, namespace, workspaceID, secretName, secretType string,
	labels map[string]string, rawData map[string][]byte) (map[string]any, error) {
	if err := client.EnsureNamespace(ctx, namespace, workspaceID); err != nil {
		return nil, err
	}
	if len(rawData) == 0 {
		status, err := client.Do(ctx, http.MethodDelete, secretPath(namespace, secretName), nil, nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"secret": secretName, "removed": status == http.StatusOK || status == http.StatusNotFound}, nil
	}
	existing, found, err := getObject(ctx, client, secretPath(namespace, secretName))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	status := 0
	if !found {
		// A create must not carry a resourceVersion: the API server rejects such a request instead of
		// reporting a name conflict, which would fail every release after the first one.
		body := buildSecretObject(namespace, secretName, secretType, "", labels, rawData)
		status, err = client.Do(ctx, http.MethodPost, secretsPath(namespace), body, &out)
		if err != nil {
			return nil, err
		}
		if status == http.StatusConflict {
			// Another writer created the Secret between the read and the write: update it instead.
			existing, found, err = getObject(ctx, client, secretPath(namespace, secretName))
			if err != nil {
				return nil, err
			}
		}
	}
	if found {
		body := buildSecretObject(namespace, secretName, secretType, metadataString(existing, "resourceVersion"), labels, rawData)
		status, err = client.Do(ctx, http.MethodPut, secretPath(namespace, secretName), body, &out)
		if err != nil {
			return nil, err
		}
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("写入应用 Secret 返回 HTTP %d", status)
	}
	return map[string]any{"secret": secretName}, nil
}

// applySecret writes the snapshot's secret references into a cluster Secret. With no secret references
// the old Secret is deleted so stale keys from a previous version cannot be picked up by later workloads.
func applySecret(ctx context.Context, client *infra.ClusterClient, target workloadTarget) (map[string]any, error) {
	names := namesForApp(target.AppID)
	rawData := make(map[string][]byte, len(target.SecretData))
	if len(target.SecretKeys) > 0 {
		for key, value := range target.SecretData {
			rawData[key] = []byte(value)
		}
	}
	meta, err := applyNamedSecret(ctx, client, target.Namespace, target.WorkspaceID, names.Secret, "Opaque", target.labels(), rawData)
	if err != nil {
		return nil, err
	}
	if len(target.SecretKeys) > 0 {
		meta["keys"] = target.SecretKeys
	}
	return meta, nil
}

func applyComponentSecret(ctx context.Context, client *infra.ClusterClient, namespace, workspaceID, secretName string,
	labels map[string]string, secretData map[string]string) error {
	rawData := make(map[string][]byte, len(secretData))
	for key, value := range secretData {
		rawData[key] = []byte(value)
	}
	_, err := applyNamedSecret(ctx, client, namespace, workspaceID, secretName, "Opaque", labels, rawData)
	return err
}

func applyPullSecret(ctx context.Context, client *infra.ClusterClient, namespace, workspaceID, secretName string,
	labels map[string]string, server, username, password string) (bool, error) {
	if username == "" && password == "" {
		_, err := applyNamedSecret(ctx, client, namespace, workspaceID, secretName, "kubernetes.io/dockerconfigjson", labels, nil)
		return false, err
	}
	cfg, err := buildDockerConfigJSON(server, username, password)
	if err != nil {
		return false, err
	}
	_, err = applyNamedSecret(ctx, client, namespace, workspaceID, secretName, "kubernetes.io/dockerconfigjson", labels,
		map[string][]byte{".dockerconfigjson": cfg})
	if err != nil {
		return false, err
	}
	return true, nil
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

func (w workloadTarget) preDeployJobObjectWithSpec(jobName string, env []any, pullSecretName string) map[string]any {
	container := map[string]any{
		"name":    "pre-deploy",
		"image":   w.Image,
		"command": stringSliceAny(w.Spec.PreDeployCommand),
	}
	if len(env) > 0 {
		container["env"] = env
	}
	if resources := w.resources(); len(resources) > 0 {
		container["resources"] = resources
	}
	podSpec := map[string]any{
		"restartPolicy": "Never",
		"containers":    []any{container},
	}
	if pullSecretName != "" {
		podSpec["imagePullSecrets"] = []any{map[string]any{"name": pullSecretName}}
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
			// The job may start while a dependency Service is still converging; a few container retries
			// absorb a short connection-refused window instead of failing the whole release.
			"backoffLimit":            3,
			"ttlSecondsAfterFinished": 3600,
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels},
				"spec":     podSpec,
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
func runPreDeployJob(ctx context.Context, client *infra.ClusterClient, target workloadTarget,
	env []any, pullSecretName string, timeout, poll time.Duration) (string, error) {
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
	status, err := client.Do(createCtx, http.MethodPost, jobsPath, target.preDeployJobObjectWithSpec(jobName, env, pullSecretName), nil)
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
	attempts := ""
	for {
		getCtx, getCancel := context.WithTimeout(ctx, client.Timeout())
		obj, ok, getErr := getObject(getCtx, client, jobPath)
		getCancel()
		if getErr == nil && ok {
			statusMap, _ := obj["status"].(map[string]any)
			if intFromMap(statusMap, "succeeded") >= 1 {
				return jobName, nil
			}
			// A failed Pod is retried until backoffLimit is exhausted, so only the Job's terminal
			// Failed condition fails the release.
			if message, failed := jobFailedCondition(statusMap); failed {
				if message != "" {
					return jobName, fmt.Errorf("发布前迁移任务 %s 执行失败：%s", jobName, message)
				}
				return jobName, fmt.Errorf("发布前迁移任务 %s 执行失败", jobName)
			}
			if failed := intFromMap(statusMap, "failed"); failed > 0 {
				attempts = fmt.Sprintf("，已失败 %d 次", failed)
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			// Terminate the timed-out or canceled Job so migrations do not keep running in the background.
			_ = deleteJobObject(context.WithoutCancel(ctx), client, jobPath)
			return jobName, fmt.Errorf("发布前迁移任务 %s 在等待时间内未完成%s", jobName, attempts)
		}
		select {
		case <-ctx.Done():
			_ = deleteJobObject(context.WithoutCancel(ctx), client, jobPath)
			return jobName, fmt.Errorf("发布前迁移任务 %s 被取消", jobName)
		case <-time.After(poll):
		}
	}
}

// jobFailedCondition reports whether the Job reached its terminal Failed condition and returns
// the condition message for diagnostics.
func jobFailedCondition(status map[string]any) (string, bool) {
	conditions, _ := status["conditions"].([]any)
	for _, raw := range conditions {
		condition, _ := raw.(map[string]any)
		if fmt.Sprint(condition["type"]) != "Failed" || fmt.Sprint(condition["status"]) != "True" {
			continue
		}
		message, _ := condition["message"].(string)
		return message, true
	}
	return "", false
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
