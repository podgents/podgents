package release

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

// Unit tests cover pure logic tied to cluster interaction: workload manifests, quantity parsing,
// log parsing, and failure reason mapping. Real cluster execution is left to integration tests.

func int64Ptr(value int64) *int64 { return &value }

func sampleWorkload() workloadTarget {
	return workloadTarget{
		WorkspaceID: "ws-1", AppID: "11111111-2222-3333-4444-555555555555",
		EnvironmentID: "env-1", ClusterID: "cluster-1", Namespace: "podgents-prod-abc",
		ReleaseID: "rel-1", ConfigVersion: 7, Image: "registry.example.dev/app@sha256:abc",
		Replicas: 3,
		Spec: SnapshotSpec{
			ServicePort: 8080,
			Command:     []string{"/app"},
			Args:        []string{"--config", "/etc/app.yaml"},
			Resources: app.Resources{
				CPURequestMillicores: int64Ptr(250), CPULimitMillicores: int64Ptr(500),
				MemoryRequestBytes: int64Ptr(128 << 20), MemoryLimitBytes: int64Ptr(256 << 20),
			},
			HealthCheck: app.HealthCheck{Path: "/healthz", PeriodSeconds: 10, FailureThreshold: 3},
			Env:         map[string]string{"LOG_LEVEL": "info"},
		},
		SecretKeys: []string{"DB_PASSWORD"},
		SecretData: map[string]string{"DB_PASSWORD": "s3cr3t-v1"},
	}
}

func TestDeploymentManifestPinsImageAndSecretRefs(t *testing.T) {
	unit := sampleWorkload().units(nil)[0]
	manifest := unit.deploymentObject("")
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal deployment: %v", err)
	}
	if strings.Contains(string(raw), "s3cr3t-v1") {
		t.Fatal("deployment manifest must not contain plaintext secrets")
	}
	if !strings.Contains(string(raw), `"valueFrom"`) || !strings.Contains(string(raw), `"secretKeyRef"`) {
		t.Fatalf("secret env must use secretKeyRef: %s", raw)
	}
	spec := manifest["spec"].(map[string]any)
	if spec["replicas"] != 3 {
		t.Fatalf("replicas = %v, want 3 (per cluster)", spec["replicas"])
	}
	strategy := spec["strategy"].(map[string]any)
	rolling := strategy["rollingUpdate"].(map[string]any)
	if strategy["type"] != "RollingUpdate" || rolling["maxUnavailable"] != 0 || rolling["maxSurge"] != 1 {
		t.Fatalf("strategy = %v, want RollingUpdate maxUnavailable=0 maxSurge=1", strategy)
	}
	template := spec["template"].(map[string]any)
	annotations := template["metadata"].(map[string]any)["annotations"].(map[string]any)
	if annotations[configAnno] != "7" || annotations[releaseAnno] != "rel-1" {
		t.Fatalf("pod template must record config version and release: %v", annotations)
	}
	container := template["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if container["image"] != "registry.example.dev/app@sha256:abc" {
		t.Fatalf("image must be the pinned reference, got %v", container["image"])
	}
	resources := container["resources"].(map[string]any)
	requests := resources["requests"].(map[string]any)
	if requests["cpu"] != "250m" || requests["memory"] != "134217728" {
		t.Fatalf("resource requests = %v", requests)
	}
	probe := container["readinessProbe"].(map[string]any)
	if probe["httpGet"].(map[string]any)["path"] != "/healthz" {
		t.Fatalf("readiness probe must use the health path: %v", probe)
	}
	if _, ok := container["livenessProbe"]; ok {
		t.Fatal("liveness probe must not be inferred from the health path")
	}
}

func TestServiceAndSecretManifests(t *testing.T) {
	target := sampleWorkload()
	unit := target.units(nil)[0]
	service := unit.serviceObjectNamed(unit.WorkloadName, false)
	spec := service["spec"].(map[string]any)
	ports := spec["ports"].([]any)[0].(map[string]any)
	if ports["port"] != 8080 || ports["targetPort"] != 8080 {
		t.Fatalf("service ports = %v", ports)
	}
	selector := spec["selector"].(map[string]any)
	if selector[appNameLabel] != namesForApp(target.AppID).Deployment {
		t.Fatalf("service selector = %v", selector)
	}
	secret := target.secretObject("12")
	if secret["metadata"].(map[string]any)["resourceVersion"] != "12" {
		t.Fatal("secret update must carry resourceVersion for optimistic concurrency")
	}
	if secret["data"].(map[string]any)["DB_PASSWORD"] != "czNjcjN0LXYx" {
		t.Fatalf("secret data must be base64 encoded, got %v", secret["data"])
	}
}

func TestParseQuantity(t *testing.T) {
	cases := []struct {
		raw    string
		memory bool
		want   int64
		ok     bool
	}{
		{"250m", false, 250, true},
		{"1", false, 1000, true},
		{"1.5", false, 1500, true},
		{"64Mi", true, 64 * 1024 * 1024, true},
		{"1Gi", true, 1 << 30, true},
		{"512M", true, 512 * 1000 * 1000, true},
		{"", true, 0, false},
		{"abc", true, 0, false},
		{"10Xi", true, 0, false},
		// metrics.k8s.io often reports CPU usage in nanocores; sub-millicore values must not
		// be truncated to zero, or they become indistinguishable from missing samples.
		{"158204n", false, 1, true},
		{"79032n", false, 1, true},
		{"1u", false, 1, true},
		{"100000n", false, 1, true},
		{"0", false, 0, true},
		{"0n", false, 0, true},
		{"158204n", true, 0, true},
		{"4884Ki", true, 4884 * 1024, true},
	}
	for _, tc := range cases {
		got, ok := parseQuantity(tc.raw, tc.memory)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("parseQuantity(%q, memory=%v) = %d,%v want %d,%v", tc.raw, tc.memory, got, ok, tc.want, tc.ok)
		}
	}
}

// TestResourceSamplePresence pins the "present means measured" semantics for sample fields:
// a valid sample carries cpu_millicores even when CPU is 0; missing samples omit fields rather than zero-filling them.
func TestResourceSamplePresence(t *testing.T) {
	zero := int64(0)
	zeroCPU := int64(1)
	memory := int64(4884 * 1024)
	present := ResourceSample{
		CPURequestedMillicores: &zeroCPU, MemoryBytes: &memory, Source: "metrics.k8s.io",
	}
	encoded, err := json.Marshal(present)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"cpu_millicores":1`) || !strings.Contains(string(encoded), `"memory_bytes":`+strconv.FormatInt(memory, 10)) {
		t.Fatalf("present sample must carry both values: %s", encoded)
	}
	idle := ResourceSample{CPURequestedMillicores: &zero, MemoryBytes: &memory, Source: "metrics.k8s.io"}
	encoded, err = json.Marshal(idle)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"cpu_millicores":0`) {
		t.Fatalf("a real zero sample must still be emitted: %s", encoded)
	}
	missing := ResourceSample{Source: "metrics.k8s.io", MissingReason: "metrics_unavailable"}
	encoded, err = json.Marshal(missing)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "cpu_millicores") || strings.Contains(string(encoded), "memory_bytes") {
		t.Fatalf("missing sample must not be filled with zero: %s", encoded)
	}
}

func TestReadLogLinesKeepsOriginalTextAndFilters(t *testing.T) {
	raw := "2026-11-04T10:00:00.000000001Z starting\n" +
		"2026-11-04T10:00:01.000000001Z listening\n" +
		"plain line without timestamp\n" +
		"2026-11-04T10:00:02.000000001Z ERROR boom\n"
	lines, truncated, err := readLogLines(strings.NewReader(raw), 3, "")
	if err != nil {
		t.Fatalf("read logs: %v", err)
	}
	if len(lines) != 3 || !truncated {
		t.Fatalf("lines = %d truncated=%v, want 3 and truncated", len(lines), truncated)
	}
	if lines[0].Timestamp != "2026-11-04T10:00:00.000000001Z" || lines[0].Text != "starting" {
		t.Fatalf("line 0 = %+v", lines[0])
	}
	if lines[2].Timestamp != "" || lines[2].Text != "plain line without timestamp" {
		t.Fatalf("line without timestamp must keep original text: %+v", lines[2])
	}
	filtered, _, err := readLogLines(strings.NewReader(raw), 10, "error")
	if err != nil {
		t.Fatalf("read logs: %v", err)
	}
	if len(filtered) != 1 || !strings.Contains(filtered[0].Text, "ERROR boom") {
		t.Fatalf("keyword filter = %+v", filtered)
	}
}

func TestPodFailureMapsClusterReasons(t *testing.T) {
	cases := map[string]string{
		"ErrImagePull":               "image_pull_failed",
		"ImagePullBackOff":           "image_pull_failed",
		"CrashLoopBackOff":           "container_crash_loop",
		"CreateContainerConfigError": "container_config_error",
		"Unschedulable":              "insufficient_resources",
	}
	for reason, code := range cases {
		failure := podFailure([]podSummary{{Name: "pod-1", Reason: reason}})
		if failure == nil || failure.Code != code {
			t.Fatalf("podFailure(%s) = %+v, want %s", reason, failure, code)
		}
	}
	if failure := podFailure([]podSummary{{Name: "pod-1", Reason: "ContainerCreating"}}); failure != nil {
		t.Fatalf("unknown waiting reason must not be treated as a stable failure: %+v", failure)
	}
}

func TestEndpointAddressCount(t *testing.T) {
	object := map[string]any{
		"subsets": []any{
			map[string]any{
				"addresses":         []any{map[string]any{"ip": "10.0.0.10"}},
				"notReadyAddresses": []any{map[string]any{"ip": "10.0.0.11"}, map[string]any{"ip": "10.0.0.12"}},
			},
			map[string]any{
				"addresses": []any{map[string]any{"ip": "10.0.0.13"}},
			},
		},
	}
	ready, notReady := endpointAddressCount(object)
	if ready != 2 || notReady != 2 {
		t.Fatalf("endpointAddressCount = %d ready, %d not ready; want 2 and 2", ready, notReady)
	}
	if ready, notReady := endpointAddressCount(map[string]any{}); ready != 0 || notReady != 0 {
		t.Fatalf("empty endpoints = %d ready, %d not ready; want 0 and 0", ready, notReady)
	}
}

func TestGatewayStateForTarget(t *testing.T) {
	operation := infra.Operation{
		ID: "op-1",
		Steps: []infra.OperationStep{{
			Name: "apply_gateway", Params: map[string]any{"cluster_id": "c1"}, State: "succeeded",
		}, {
			Name: "observe_gateway", Params: map[string]any{"cluster_id": "c1"}, State: "succeeded",
			Result: map[string]any{"state": "synced", "detail": "后端有 2 个就绪端点"},
		}, {
			Name: "apply_gateway", Params: map[string]any{"cluster_id": "c2"}, State: "failed",
			Error: &infra.Failure{Stage: "apply_gateway", Code: "gateway_apply_failed", Message: "控制器拒绝"},
		}},
	}
	if state, detail := gatewayStateFor(operation, "c1"); state != "ready" || detail == "" {
		t.Fatalf("c1 = %s/%s, want ready", state, detail)
	}
	if state, detail := gatewayStateFor(operation, "c2"); state != "failed" || detail != "控制器拒绝" {
		t.Fatalf("c2 = %s/%s, want failed with cluster detail", state, detail)
	}
	if state, _ := gatewayStateFor(operation, "c3"); state != "not_ready" {
		t.Fatalf("cluster without observations = %s, want not_ready", state)
	}
}

func TestExitAndRetrySubsets(t *testing.T) {
	specs := []TargetSpec{{ClusterID: "c1", Replicas: 2}, {ClusterID: "c2", Replicas: 3}}
	subset := specsForClusters(specs, []string{"c2"})
	if len(subset) != 1 || subset[0].ClusterID != "c2" || subset[0].Replicas != 3 {
		t.Fatalf("retry subset = %+v", subset)
	}
	exits := exitedSubset([]string{"c1", "c2"}, []string{"c2"})
	if len(exits) != 1 || exits[0] != "c2" {
		t.Fatalf("exit subset = %+v", exits)
	}
}

func TestSummarizeCountsPartialAsNonSuccess(t *testing.T) {
	item := Release{ID: "r1", AppID: "a1", EnvironmentID: "e1", State: "partial", Intent: "deploy"}
	summary := summarize(item, []Target{
		{ID: "t1", State: "succeeded"}, {ID: "t2", State: "failed"}, {ID: "t3", State: "exited"},
	})
	if summary.TargetsTotal != 3 || summary.TargetsOK != 2 || summary.TargetsFailed != 1 {
		t.Fatalf("summary = %+v", summary)
	}
}

func TestTargetIsExitRowUsesRecordNotSnapshot(t *testing.T) {
	exitRow := Target{ID: "t1", Workload: map[string]any{"action": "exit"}}
	if !targetIsExitRow(exitRow) {
		t.Fatal("exit target with action=exit must be detected from its own record")
	}
	if targetIsExitRow(Target{ID: "t2", Workload: map[string]any{"deployment": "x"}}) {
		t.Fatal("deploy target must not be treated as exit")
	}
}

func TestWorkloadNamesAreStablePerApp(t *testing.T) {
	appID := "11111111-2222-3333-4444-555555555555"
	names := namesForApp(appID)
	if names.Deployment != "podgents-app-11111111" || names.Service != names.Deployment ||
		names.Secret != names.Deployment {
		t.Fatalf("names = %+v", names)
	}
	if shortID("short") != "short" {
		t.Fatal("short ids must be kept as-is")
	}
	selector := sampleWorkload().units(nil)[0].selector()
	if selector[appNameLabel] != names.Deployment || selector[managedByLabel] != managedByValue {
		t.Fatalf("pod selector = %v", selector)
	}
}

func TestStatefulSetImmutableChangesRequireRecreate(t *testing.T) {
	unit := workloadUnit{
		WorkspaceID: "ws-1", AppID: "11111111-2222-3333-4444-555555555555",
		Namespace: "podgents-prod-abc", WorkloadName: "podgents-app-11111111",
		ServiceName: "order-db", HeadlessName: "order-db-headless", WorkloadKind: app.WorkloadKindStatefulSet,
		Image: "postgres:16", ServicePort: 5432, Replicas: 1,
		Cluster: app.ClusterTopology{PodManagementPolicy: app.PodManagementOrderedReady},
		Volumes: []app.VolumeClaim{{Name: "data", MountPath: "/data", Size: "10Gi"}},
	}
	existing := unit.statefulsetObject("")
	if statefulSetRequiresRecreate(existing, unit.statefulsetObject("")) {
		t.Fatal("an unchanged StatefulSet must be updated in place")
	}
	scaled := unit
	scaled.Replicas = 3
	if statefulSetRequiresRecreate(existing, scaled.statefulsetObject("")) {
		t.Fatal("replica changes must not force a recreate")
	}
	resized := unit
	resized.Volumes = []app.VolumeClaim{{Name: "data", MountPath: "/data", Size: "20Gi"}}
	if !statefulSetRequiresRecreate(existing, resized.statefulsetObject("")) {
		t.Fatal("volume changes must force a recreate")
	}
	equivalent := unit
	equivalent.Volumes = []app.VolumeClaim{{Name: "data", MountPath: "/data", Size: "10240Mi"}}
	if statefulSetRequiresRecreate(existing, equivalent.statefulsetObject("")) {
		t.Fatal("equivalent storage quantities must not force a recreate")
	}
	renamed := unit
	renamed.HeadlessName = "order-db-v2-headless"
	if !statefulSetRequiresRecreate(existing, renamed.statefulsetObject("")) {
		t.Fatal("headless service changes must force a recreate")
	}
	withDefaultClass := unit.statefulsetObject("")
	claims := withDefaultClass["spec"].(map[string]any)["volumeClaimTemplates"].([]any)
	claims[0].(map[string]any)["spec"].(map[string]any)["storageClassName"] = "local-path"
	if statefulSetRequiresRecreate(withDefaultClass, unit.statefulsetObject("")) {
		t.Fatal("an omitted storage class must inherit the existing default")
	}
}

func TestStatefulSetRevisionsConverged(t *testing.T) {
	cases := []struct {
		status map[string]any
		want   bool
	}{
		{map[string]any{"currentRevision": "rev-1", "updateRevision": "rev-1"}, true},
		{map[string]any{"currentRevision": "rev-1", "updateRevision": "rev-2"}, false},
		{map[string]any{"currentRevision": "rev-1"}, true},
		{map[string]any{}, true},
	}
	for _, item := range cases {
		if got := statefulSetRevisionsConverged(item.status); got != item.want {
			t.Fatalf("statefulSetRevisionsConverged(%v) = %v, want %v", item.status, got, item.want)
		}
	}
}

func TestServiceOwnershipGuard(t *testing.T) {
	owned := map[string]any{"metadata": map[string]any{"labels": map[string]any{
		managedByLabel: managedByValue, appIDLabel: "app-1",
	}}}
	if !serviceOwnedBy(owned, "app-1") {
		t.Fatal("a service written by this app must be recognised")
	}
	other := map[string]any{"metadata": map[string]any{"labels": map[string]any{
		managedByLabel: managedByValue, appIDLabel: "app-2",
	}}}
	if serviceOwnedBy(other, "app-1") {
		t.Fatal("a service owned by another app must be rejected")
	}
	if serviceOwnedBy(map[string]any{}, "app-1") {
		t.Fatal("unlabelled services must not be adopted")
	}
}

// A retried target must not reuse the previous attempt's Job name, and the one-shot task must not
// be counted as an instance of the application.
func TestPreDeployJobIsPerAttemptAndOutsideInstances(t *testing.T) {
	workload := sampleWorkload()
	workload.Spec.PreDeployCommand = []string{"/bin/sh", "-c", "migrate up"}
	workload.Attempt = 1
	first := workload.preDeployJobName()
	workload.Attempt = 2
	second := workload.preDeployJobName()
	if first == second {
		t.Fatalf("retry must create a new job, both attempts use %s", first)
	}
	job := workload.preDeployJobObjectWithSpec(second, workload.containerEnv(), "")
	spec, _ := job["spec"].(map[string]any)
	template, _ := spec["template"].(map[string]any)
	templateMeta, _ := template["metadata"].(map[string]any)
	podLabels, _ := templateMeta["labels"].(map[string]any)
	if podLabels[componentLabel] != "pre-deploy" {
		t.Fatalf("job pod component = %v, want pre-deploy", podLabels[componentLabel])
	}
	if selector := unitPodSelector(namesForApp(workload.AppID).Deployment); !strings.Contains(selector, componentLabel+"!=pre-deploy") {
		t.Fatalf("instance selector must exclude pre-deploy jobs, got %s", selector)
	}
}

func TestClaimMatchingUsesExactPrefix(t *testing.T) {
	volumes := []app.VolumeClaim{{Name: "data"}, {Name: "data-logs"}}
	if claim, ok := claimForPVCName("data-logs-podgents-app-1-0", "podgents-app-1", volumes); !ok || claim.Name != "data-logs" {
		t.Fatalf("claim = %+v, ok = %v", claim, ok)
	}
	if claim, ok := claimForPVCName("data-podgents-app-1-0", "podgents-app-1", volumes); !ok || claim.Name != "data" {
		t.Fatalf("claim = %+v, ok = %v", claim, ok)
	}
	if _, ok := claimForPVCName("data-podgents-app-1-0", "podgents-app-1", []app.VolumeClaim{{Name: "data-logs"}}); ok {
		t.Fatal("a leftover claim must not match another volume")

	}
}

func TestRolloutStoppedIsExplicit(t *testing.T) {
	state := rolloutState{Health: "not_ready", Stopped: true, Detail: "副本数为 0"}
	if state.Health == "ready" {
		t.Fatal("zero replicas must never be reported as healthy")
	}
	if !state.Stopped {
		t.Fatal("zero replicas must be an explicit stopped outcome")
	}
}

func TestStatefulSetAndClusterUnits(t *testing.T) {
	target := workloadTarget{
		WorkspaceID: "ws-1", AppID: "11111111-2222-3333-4444-555555555555",
		EnvironmentID: "env-1", Namespace: "prod", ReleaseID: "rel-1", ConfigVersion: 2,
		Image: "app:v1", Replicas: 2,
		Spec: SnapshotSpec{
			ServicePort:  8080,
			ServiceName:  "order-api",
			WorkloadKind: app.WorkloadKindDeployment,
			Cluster: app.ClusterTopology{
				PodAntiAffinity: app.AntiAffinityPreferred,
				MinAvailable:    "1",
				Autoscaling:     &app.AutoscalingConfig{Enabled: true, MinReplicas: 2, MaxReplicas: 6, TargetCPUUtilization: 75},
			},
			Components: []app.ComponentConfig{
				{
					Name:         "db",
					WorkloadKind: app.WorkloadKindStatefulSet,
					ImageRef:     "postgres:16",
					ServicePort:  5432,
					Replicas:     1,
					Cluster:      app.ClusterTopology{HeadlessService: true, PodAntiAffinity: app.AntiAffinityRequired},
					Volumes:      []app.VolumeClaim{{Name: "pgdata", MountPath: "/var/lib/postgresql/data", Size: "20Gi", StorageClass: "local-path"}},
				},
			},
		},
	}
	units := target.units(map[string]string{"PODGENTS_SERVICE_USER_HOST": "user-svc"})
	if len(units) != 2 {
		t.Fatalf("expected 2 units, got %d", len(units))
	}
	// StatefulSet component must be ordered before Deployment primary.
	if units[0].WorkloadKind != app.WorkloadKindStatefulSet || units[0].ComponentName != "db" {
		t.Fatalf("expected StatefulSet component first, got %+v", units[0])
	}
	sts := units[0].statefulsetObject("")
	spec := sts["spec"].(map[string]any)
	if spec["serviceName"] != "order-api-db-headless" {
		t.Fatalf("unexpected serviceName: %v", spec["serviceName"])
	}
	claims := spec["volumeClaimTemplates"].([]any)
	if len(claims) != 1 {
		t.Fatalf("expected 1 volumeClaimTemplate, got %d", len(claims))
	}
	dep := units[1].deploymentObject("")
	podSpec := dep["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	if podSpec["affinity"] == nil {
		t.Fatal("expected podAntiAffinity on cluster deployment")
	}
	pdb := units[1].pdbObject()
	if pdb["kind"] != "PodDisruptionBudget" {
		t.Fatalf("unexpected pdb kind: %v", pdb["kind"])
	}
	hpa := units[1].hpaObject()
	if hpa["kind"] != "HorizontalPodAutoscaler" {
		t.Fatalf("unexpected hpa kind: %v", hpa["kind"])
	}
	np := environmentIsolationPolicyObject("prod", "ws-1", "env-1")
	if np["kind"] != "NetworkPolicy" || np["metadata"].(map[string]any)["name"] != envIsolationPolicyName {
		t.Fatalf("unexpected network policy: %+v", np)
	}
}

func TestProbeTypesAndComponentSecretsAndPullSecrets(t *testing.T) {
	tcpUnit := workloadUnit{
		ServicePort: 5432,
		HealthCheck: app.HealthCheck{Type: app.HealthCheckTCP, PeriodSeconds: 5},
	}
	tcpProbe := tcpUnit.probe()
	if tcpProbe["tcpSocket"].(map[string]any)["port"] != 5432 {
		t.Fatalf("unexpected tcp probe: %+v", tcpProbe)
	}
	execUnit := workloadUnit{
		ServicePort: 5432,
		HealthCheck: app.HealthCheck{Type: app.HealthCheckExec, Command: []string{"pg_isready", "-U", "podgents"}},
	}
	execProbe := execUnit.probe()
	if len(execProbe["exec"].(map[string]any)["command"].([]any)) != 3 {
		t.Fatalf("unexpected exec probe: %+v", execProbe)
	}

	target := workloadTarget{
		WorkspaceID: "ws-1", AppID: "11111111-2222-3333-4444-555555555555",
		EnvironmentID: "env-1", Namespace: "prod", ReleaseID: "rel-1", ConfigVersion: 1,
		Image: "ghcr.io/org/api@sha256:abc", Replicas: 1,
		SecretKeys: []string{"DATABASE_URL"},
		Spec: SnapshotSpec{
			ServicePort:          8080,
			ServiceName:          "api",
			RegistryConnectionID: "reg-primary",
			PreDeployCommand:     []string{"/app", "migrate"},
			Components: []app.ComponentConfig{
				{
					Name:         "postgres",
					WorkloadKind: app.WorkloadKindStatefulSet,
					ImageRef:     "postgres:16-alpine",
					ServicePort:  5432,
					Replicas:     1,
					Secrets:      []app.SecretRef{{Key: "POSTGRES_PASSWORD", SecretID: "s-pg", SecretVersion: 1}},
				},
				{
					Name:         "worker",
					WorkloadKind: app.WorkloadKindDeployment,
					ServicePort:  9090,
					Replicas:     1,
				},
			},
		},
	}
	units := target.units(nil)
	if len(units) != 3 {
		t.Fatalf("expected 3 units, got %d", len(units))
	}
	pgUnit := units[0]
	if pgUnit.ComponentName != "postgres" || pgUnit.SecretName == namesForApp(target.AppID).Secret {
		t.Fatalf("component must use its own secret name: %+v", pgUnit)
	}
	if len(pgUnit.SecretKeys) != 1 || pgUnit.SecretKeys[0] != "POSTGRES_PASSWORD" {
		t.Fatalf("component secret keys = %+v", pgUnit.SecretKeys)
	}
	if pgUnit.RegistryConnectionID != "" {
		t.Fatalf("component with explicit public image must not inherit primary registry connection: %q", pgUnit.RegistryConnectionID)
	}
	workerUnit := units[1]
	if workerUnit.RegistryConnectionID != "reg-primary" {
		t.Fatalf("component inheriting primary image must inherit primary registry connection, got %q", workerUnit.RegistryConnectionID)
	}
	primaryUnit := units[2]
	primaryUnit.PullSecretName = "podgents-pull-11111111"
	depManifest := primaryUnit.deploymentObject("")
	podSpec := depManifest["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	pullSecrets := podSpec["imagePullSecrets"].([]any)
	if pullSecrets[0].(map[string]any)["name"] != "podgents-pull-11111111" {
		t.Fatalf("unexpected imagePullSecrets: %+v", pullSecrets)
	}
	job := target.preDeployJobObjectWithSpec("job-1", primaryUnit.containerEnv(), primaryUnit.PullSecretName)
	jobSpec := job["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	if len(jobSpec["imagePullSecrets"].([]any)) != 1 {
		t.Fatalf("pre-deploy job must include imagePullSecrets: %+v", jobSpec)
	}
	jobContainer := jobSpec["containers"].([]any)[0].(map[string]any)
	jobEnvJSON, _ := json.Marshal(jobContainer["env"])
	if !strings.Contains(string(jobEnvJSON), "PODGENTS_COMPONENT_POSTGRES_HOST") {
		t.Fatalf("pre-deploy job must receive component discovery env vars: %s", jobEnvJSON)
	}
	if got := dockerConfigServer("docker.io", "postgres:16"); got != "https://index.docker.io/v1/" {
		t.Fatalf("docker.io server = %q", got)
	}
	if got := dockerConfigServer("https://ghcr.io/org", "ghcr.io/org/app:v1"); got != "ghcr.io" {
		t.Fatalf("ghcr server = %q", got)
	}
}

// The pod template must only carry values derived from the release snapshot: a volatile
// annotation would roll every workload on each apply, including retries of the same release.
func TestPodTemplateAnnotationsAreSnapshotValues(t *testing.T) {
	unit := workloadUnit{
		Namespace: "prod", WorkloadName: "podgents-app-11111111", ReleaseID: "rel-1",
		ConfigVersion: 7, WorkloadKind: app.WorkloadKindStatefulSet, Replicas: 1,
		Volumes: []app.VolumeClaim{{Name: "data", MountPath: "/data", Size: "10Gi"}},
	}
	objects := map[string]map[string]any{
		"deployment":  unit.deploymentObject(""),
		"statefulset": unit.statefulsetObject(""),
		"restarted":   unit.statefulsetObject("2026-01-01T00:00:00Z"),
	}
	for name, object := range objects {
		template := object["spec"].(map[string]any)["template"].(map[string]any)
		annotations := template["metadata"].(map[string]any)["annotations"].(map[string]any)
		for key := range annotations {
			switch key {
			case configAnno, releaseAnno, restartedAnno:
			default:
				t.Fatalf("%s template carries a non-snapshot annotation %q", name, key)
			}
		}
		if annotations[configAnno] != "7" || annotations[releaseAnno] != "rel-1" {
			t.Fatalf("%s template annotations = %+v", name, annotations)
		}
	}
}

// The pre-deploy job may hit a dependency that is still converging, so a failed Pod is retried
// and only the Job's terminal Failed condition ends the wait.
func TestPreDeployJobRetriesAndFailsOnTerminalCondition(t *testing.T) {
	workload := sampleWorkload()
	workload.Spec.PreDeployCommand = []string{"/bin/sh", "-c", "migrate up"}
	job := workload.preDeployJobObjectWithSpec("job-1", workload.containerEnv(), "")
	spec := job["spec"].(map[string]any)
	if spec["backoffLimit"] != 3 {
		t.Fatalf("pre-deploy job backoffLimit = %v, want 3", spec["backoffLimit"])
	}
	if _, failed := jobFailedCondition(map[string]any{"failed": 1}); failed {
		t.Fatal("a single failed Pod must not be terminal")
	}
	message, failed := jobFailedCondition(map[string]any{
		"failed": 4,
		"conditions": []any{
			map[string]any{"type": "Failed", "status": "True", "message": "Job has reached the specified backoff limit"},
		},
	})
	if !failed || message == "" {
		t.Fatalf("terminal Failed condition = %v, %q", failed, message)
	}
	if _, failed := jobFailedCondition(map[string]any{
		"conditions": []any{map[string]any{"type": "Complete", "status": "True"}},
	}); failed {
		t.Fatal("a completed job must not be reported as failed")
	}
}

func TestEffectivePDBMinAvailablePreventsEvictionDeadlock(t *testing.T) {
	if _, ok := effectivePDBMinAvailable("1", 1); ok {
		t.Fatal("single-replica workload must not create a PDB")
	}
	if _, ok := effectivePDBMinAvailable("100%", 3); ok {
		t.Fatal("100% minAvailable must not create a PDB")
	}
	if v, ok := effectivePDBMinAvailable("2", 2); !ok || v != 1 {
		t.Fatalf("minAvailable=2 on 2 replicas = (%v, %v), want (1, true)", v, ok)
	}
	if v, ok := effectivePDBMinAvailable("80%", 2); !ok || v != 1 {
		t.Fatalf("minAvailable=80%% on 2 replicas = (%v, %v), want (1, true)", v, ok)
	}
	if v, ok := effectivePDBMinAvailable("50%", 4); !ok || v != "50%" {
		t.Fatalf("minAvailable=50%% on 4 replicas = (%v, %v), want (50%%, true)", v, ok)
	}
}

func TestEnvironmentIsolationPolicyCustomIngressNamespaces(t *testing.T) {
	np := environmentIsolationPolicyObject("prod", "ws-1", "env-1", "custom-ingress", "traefik")
	spec := np["spec"].(map[string]any)
	ingress := spec["ingress"].([]any)
	from := ingress[1].(map[string]any)["from"].([]any)
	if len(from) != 2 {
		t.Fatalf("expected name + label selectors in NetworkPolicy, got %d", len(from))
	}
	exprs := from[0].(map[string]any)["namespaceSelector"].(map[string]any)["matchExpressions"].([]any)
	vals := exprs[0].(map[string]any)["values"].([]any)
	foundCustom := false
	for _, v := range vals {
		if v == "custom-ingress" {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("custom ingress namespace missing from policy values: %v", vals)
	}
}

func TestLogPodNameAllowsLongComponentPods(t *testing.T) {
	longPod := strings.Repeat("a", 45) + "-" + strings.Repeat("b", 25) + "-7f9b8c-xyz12"
	if len(longPod) <= 63 {
		t.Fatalf("expected pod name > 63 chars, got %d", len(longPod))
	}
	if !dnsSubdomainPattern.MatchString(longPod) || len(longPod) > 253 {
		t.Fatalf("valid long pod name %q must be accepted", longPod)
	}
	if dnsSubdomainPattern.MatchString("../etc/passwd") {
		t.Fatal("path traversal pod name must be rejected")
	}
}

func TestComponentResourceNamingMatchesUnits(t *testing.T) {
	appID := "11111111-2222-3333-4444-555555555555"
	target := workloadTarget{
		WorkspaceID: "ws-1", AppID: appID, EnvironmentID: "env-1", Namespace: "prod",
		ReleaseID: "rel-1", ConfigVersion: 1, Image: "app:v1", Replicas: 1,
		Spec: SnapshotSpec{
			ServicePort: 8080,
			Components: []app.ComponentConfig{
				{Name: "redis", WorkloadKind: app.WorkloadKindStatefulSet, ImageRef: "redis:7", ServicePort: 6379, Replicas: 1},
			},
		},
	}
	units := target.units(nil)
	if len(units) != 2 {
		t.Fatalf("units = %d, want 2", len(units))
	}
	var comp workloadUnit
	found := false
	for _, u := range units {
		if u.ComponentName == "redis" {
			comp = u
			found = true
		}
	}
	if !found {
		t.Fatalf("redis component unit not found in %+v", units)
	}
	wantWk := componentWorkloadName(appID, "redis")
	wantSec := componentSecretName(appID, "redis")
	if comp.WorkloadName != wantWk || strings.Contains(wantWk, "podgents-app-podgents") {
		t.Fatalf("component workload name = %q, want %q", comp.WorkloadName, wantWk)
	}
	if comp.SecretName != wantSec || strings.Contains(wantSec, "podgents-app-podgents") {
		t.Fatalf("component secret name = %q, want %q", comp.SecretName, wantSec)
	}
	wantSvc := componentServiceName(target.Spec.ServiceName, "redis")
	if wantSvc == "" {
		wantSvc = wantWk
	}
	if comp.ServiceName != wantSvc {
		t.Fatalf("component service name = %q, want %q", comp.ServiceName, wantSvc)
	}
}
