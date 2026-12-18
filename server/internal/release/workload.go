package release

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

const (
	managedByLabel         = "app.kubernetes.io/managed-by"
	managedByValue         = "podgents"
	appNameLabel           = "app.kubernetes.io/name"
	workspaceLabel         = "podgents.io/workspace-id"
	appIDLabel             = "podgents.io/app-id"
	releaseLabel           = "podgents.io/release-id"
	configAnno             = "podgents.io/config-version"
	releaseAnno            = "podgents.io/release-id"
	restartedAnno          = "podgents.io/restarted-at"
	componentLabel         = "app.kubernetes.io/component"
	envIsolationPolicyName = "podgents-env-isolation"
	environmentIDLabel     = "podgents.io/environment-id"
)

// workloadNames holds stable Kubernetes object names derived from an app ID.
type workloadNames struct {
	Deployment string
	Service    string
	Secret     string
}

func namesForApp(appID string) workloadNames {
	suffix := shortID(appID)
	name := "podgents-app-" + suffix
	return workloadNames{Deployment: name, Service: name, Secret: name}
}

func shortID(id string) string {
	trimmed := strings.ReplaceAll(id, "-", "")
	if len(trimmed) > 8 {
		return trimmed[:8]
	}
	return trimmed
}

// workloadTarget holds the snapshot-derived inputs for deploying one target cluster.
type workloadTarget struct {
	WorkspaceID   string
	AppID         string
	EnvironmentID string
	ClusterID     string
	Namespace     string
	ReleaseID     string
	ConfigVersion int
	Attempt       int
	Spec          SnapshotSpec
	Image         string
	Replicas      int
	SecretKeys    []string
	SecretData    map[string]string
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

func anyMap(values map[string]string) map[string]any {
	out := make(map[string]any, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func stringSliceAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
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
		probe["httpGet"] = map[string]any{"path": health.Path, "port": port}
	case app.HealthCheckTCP:
		probe["tcpSocket"] = map[string]any{"port": port}
	case app.HealthCheckExec:
		probe["exec"] = map[string]any{"command": stringSliceAny(health.Command)}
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

func deploymentPath(namespace, name string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/deployments/" + name
}

func deploymentsPath(namespace string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/deployments"
}

func statefulsetPath(namespace, name string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/statefulsets/" + name
}

func statefulsetsPath(namespace string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/statefulsets"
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

func networkPolicyPath(namespace, name string) string {
	return "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/networkpolicies/" + name
}

func networkPoliciesPath(namespace string) string {
	return "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/networkpolicies"
}

func pdbPath(namespace, name string) string {
	return "/apis/policy/v1/namespaces/" + namespace + "/poddisruptionbudgets/" + name
}

func pdbsPath(namespace string) string {
	return "/apis/policy/v1/namespaces/" + namespace + "/poddisruptionbudgets"
}

func hpaPath(namespace, name string) string {
	return "/apis/autoscaling/v2/namespaces/" + namespace + "/horizontalpodautoscalers/" + name
}

func hpasPath(namespace string) string {
	return "/apis/autoscaling/v2/namespaces/" + namespace + "/horizontalpodautoscalers"
}

func pvcPath(namespace, name string) string {
	return "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims/" + name
}

func pvcsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims"
}

// getObject reads one Kubernetes object; 404 returns found=false without error.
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

// mergeMetadata overlays platform labels on top of existing object metadata labels.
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

// parseQuantity parses a Kubernetes CPU or memory quantity into millicores or bytes.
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
		if (ch >= '0' && ch <= '9') || ch == '.' {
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
	cores := number * multiplier
	millicores := int64(cores * 1000)
	if millicores == 0 && cores > 0 {
		return 1, true
	}
	return millicores, true
}
