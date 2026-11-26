package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// TestResourceSamplesComeFromClusterMetrics verifies CPU/memory samples:
// samples come from the real cluster metrics API (same path as /instances);
// available samples include values, units and sample time, while failures,
// missing targets and filtered-out targets use stable reason codes.
// Missing data is never reported as zero.
func TestResourceSamplesComeFromClusterMetrics(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("samples")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "gateway")
	versionID := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": versionID,
	}), http.StatusOK, "save config")
	expectStatus(t, env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": versionID,
	}), http.StatusCreated, "publish")

	namespace := env.namespaceOf(token, workspaceID, environmentID)
	deployment := env.deploymentOn(fake, namespace, appID)
	if deployment == nil {
		t.Fatal("publish must create a deployment on the target cluster")
	}
	// Fake cluster metrics return 25m CPU / 64Mi memory per replica.
	wantCPU := float64(deployment.Replicas) * 25 / 1000
	wantMemory := float64(deployment.Replicas) * 64 * 1024 * 1024

	// --- 1. Real samples: values, units and sample time come from this read ---
	body, raw := t16StatsOverview(t, env, token, workspaceID, "")
	resources := rawResources(t, body)
	if resources["cpu_unit"] != "cores" || resources["memory_unit"] != "bytes" {
		t.Fatalf("resource units must be explicit, got %v / %v",
			resources["cpu_unit"], resources["memory_unit"])
	}
	if got := num(body, "resources", "cpu_cores_used"); !closeEnough(got, wantCPU) {
		t.Fatalf("cpu cores = %v, want %v (%d replicas)", got, wantCPU, deployment.Replicas)
	}
	if got := num(body, "resources", "memory_bytes_used"); !closeEnough(got, wantMemory) {
		t.Fatalf("memory bytes = %v, want %v", got, wantMemory)
	}
	if got := num(body, "resources", "sample_targets_total"); got != 1 {
		t.Fatalf("sample targets total = %v, want 1", got)
	}
	if got := num(body, "resources", "sample_targets_sampled"); got != 1 {
		t.Fatalf("sample targets sampled = %v, want 1", got)
	}
	if resources["sample_sampled_at"] == nil {
		t.Fatalf("sampled_at must be reported with real samples: %v", resources)
	}
	if reason, _ := resources["sample_reason"].(string); reason != "" {
		t.Fatalf("complete samples must not carry a reason, got %q", reason)
	}
	if stale, _ := resources["sample_stale"].(bool); stale {
		t.Fatal("fresh samples must not be marked stale")
	}
	if got := num(body, "resources", "cpu_cores_used"); got == 0 {
		t.Fatalf("real samples must not be rendered as zero: %s", raw)
	}
	// Samples are stored: the same target is reused within its validity period without re-querying the cluster.
	var stored int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM resource_samples WHERE workspace_id = $1 AND app_id = $2`,
		workspaceID, appID).Scan(&stored); err != nil {
		t.Fatalf("count stored samples: %v", err)
	}
	if stored != 1 {
		t.Fatalf("want 1 stored sample row, got %d", stored)
	}

	// --- 2. Read failure: refetch after expiry fails -> null + metrics_unavailable, never 0 ---
	// Expire the samples to trigger a refetch; unavailable cluster metrics are reported as missing.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE resource_samples SET observed_at = now() - interval '1 hour' WHERE workspace_id = $1`,
		workspaceID); err != nil {
		t.Fatalf("expire samples: %v", err)
	}
	fake.mu.Lock()
	fake.metricsDisabled = true
	fake.mu.Unlock()
	body, raw = t16StatsOverview(t, env, token, workspaceID, "")
	resources = rawResources(t, body)
	if resources["cpu_cores_used"] != nil || resources["memory_bytes_used"] != nil {
		t.Fatalf("unavailable metrics must return null values, got %v / %v",
			resources["cpu_cores_used"], resources["memory_bytes_used"])
	}
	if got, _ := resources["sample_reason"].(string); got != "metrics_unavailable" {
		t.Fatalf("sample_reason = %q, want metrics_unavailable", got)
	}
	if got := num(body, "resources", "sample_targets_sampled"); got != 0 {
		t.Fatalf("sample targets sampled = %v, want 0", got)
	}
	if got := num(body, "resources", "cpu_cores_used"); got == 0 {
		t.Fatalf("missing samples must not be rendered as zero: %s", raw)
	}

	// --- 3. App filter: an app without a deployment target has nothing to sample, not 0 ---
	fake.mu.Lock()
	fake.metricsDisabled = false
	fake.mu.Unlock()
	otherApp := env.createImageApp(token, workspaceID, "billing")
	body, _ = t16StatsOverview(t, env, token, workspaceID, "&app_id="+otherApp)
	resources = rawResources(t, body)
	if got := num(body, "resources", "sample_targets_total"); got != 0 {
		t.Fatalf("app filter must exclude other apps, targets = %v", got)
	}
	if resources["cpu_cores_used"] != nil {
		t.Fatalf("no target means null, got %v", resources["cpu_cores_used"])
	}
	if got, _ := resources["sample_reason"].(string); got != "not_sampled" {
		t.Fatalf("sample_reason = %q, want not_sampled", got)
	}

	// --- 4. Recovery plus app and environment filters hit the same target; samples are available again ---
	// Failures also count toward the validity period (unavailable clusters are not retried repeatedly), so expire failure records before verifying recovery.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE resource_samples SET observed_at = now() - interval '1 hour' WHERE workspace_id = $1`,
		workspaceID); err != nil {
		t.Fatalf("expire samples: %v", err)
	}
	body, _ = t16StatsOverview(t, env, token, workspaceID,
		fmt.Sprintf("&app_id=%s&environment_id=%s", appID, environmentID))
	resources = rawResources(t, body)
	if got := num(body, "resources", "cpu_cores_used"); !closeEnough(got, wantCPU) {
		t.Fatalf("filtered cpu cores = %v, want %v", got, wantCPU)
	}
}

// TestResourceSampleWithoutClusterAccess verifies no app access: CPU/memory are not 0 but no_app_access.
func TestResourceSampleWithoutClusterAccess(t *testing.T) {
	env := newT16Env(t)
	fixture := env.seedFixture()
	body := env.overview(fixture.outsiderToken, "")
	resources := rawResources(t, body)
	if resources["cpu_cores_used"] != nil || resources["memory_bytes_used"] != nil {
		t.Fatalf("no app access must not produce numbers: %v", resources)
	}
	if got, _ := resources["sample_reason"].(string); got != "no_app_access" {
		t.Fatalf("sample_reason = %q, want no_app_access", got)
	}
	if resources["cpu_unit"] != "cores" || resources["memory_unit"] != "bytes" {
		t.Fatalf("units must stay explicit even without access: %v", resources)
	}
}

// t16StatsOverview calls the overview endpoint with an absolute time window covering now and returns the parsed response and raw body.
func t16StatsOverview(t *testing.T, env *t14Env, token, workspaceID, extra string) (map[string]any, string) {
	t.Helper()
	now := time.Now().UTC()
	from := now.Add(-time.Hour).Format(time.RFC3339)
	to := now.Add(time.Hour).Format(time.RFC3339)
	resp := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+
		"/stats/overview?from="+from+"&to="+to+extra, token, nil)
	expectStatus(t, resp, http.StatusOK, "stats overview "+extra)
	return resp.body, string(resp.raw)
}

func rawResources(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	resources, ok := body["resources"].(map[string]any)
	if !ok {
		t.Fatalf("overview must contain resources: %v", body)
	}
	return resources
}

func closeEnough(got, want float64) bool {
	diff := got - want
	if diff < 0 {
		diff = -diff
	}
	return diff < 0.0001
}
