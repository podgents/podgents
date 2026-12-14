package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Multi-target release, partial success and retrying failed targets, scope exits, rollback,
// serialised changes, restart and replicas, instances, logs and samples, over real HTTP routes,
// a real PostgreSQL and a protocol-level fake Kubernetes API.

type t14Env struct {
	*t13Env
}

func newT14Env(t *testing.T) *t14Env {
	t.Helper()
	return &t14Env{newAppEnv(t, "podgents_t14_it")}
}

const (
	t14Digest1 = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	t14Digest2 = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	t14Digest3 = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

// seedVersion writes a succeeded app version directly; the build path is covered elsewhere.
func (e *t14Env) seedVersion(workspaceID, appID, digest string) string {
	e.t.Helper()
	var versionID string
	ref := "registry.example.dev/pay/checkout@" + digest
	err := e.pool.QueryRow(context.Background(), `
		INSERT INTO app_versions (workspace_id, app_id, source, image_digest, image_ref,
		                          architecture, os, created_by)
		VALUES ($1,$2,'image',$3,$4,'linux/amd64','linux',
		        (SELECT owner_id FROM apps WHERE workspace_id = $1 AND id = $2))
		RETURNING id::text`, workspaceID, appID, digest, ref).Scan(&versionID)
	if err != nil {
		e.t.Fatalf("seed version: %v", err)
	}
	return versionID
}

func (e *t14Env) createImageApp(token, workspaceID, name string) string {
	e.t.Helper()
	created := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name": name, "description": "checkout", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/pay/checkout:stable"},
	})
	expectStatus(e.t, created, http.StatusCreated, "create image app")
	return str(created.body, "id")
}

// saveConfig saves a config version; this suite only consumes its immutable snapshot.
func (e *t14Env) saveConfig(token, workspaceID, appID, environmentID string, body map[string]any) response {
	e.t.Helper()
	return e.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/config", token, body)
}

func (e *t14Env) publish(token, workspaceID, appID string, body map[string]any) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/releases",
		token, body)
}

func (e *t14Env) retryFailed(token, workspaceID, appID, releaseID string) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/releases/"+releaseID+"/retry-failed", token, map[string]any{})
}

func (e *t14Env) deploymentOn(fake *fakeKube, namespace, appID string) *fakeKubeDeployment {
	e.t.Helper()
	key := namespace + "/podgents-app-" + shortAppID(appID)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.deployments[key]
}

func shortAppID(appID string) string {
	trimmed := strings.ReplaceAll(appID, "-", "")
	if len(trimmed) > 8 {
		return trimmed[:8]
	}
	return trimmed
}

func (e *t14Env) namespaceOf(token, workspaceID, environmentID string) string {
	e.t.Helper()
	environment := e.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/environments/"+environmentID,
		token, nil)
	expectStatus(e.t, environment, http.StatusOK, "get environment")
	clusters, _ := environment.body["clusters"].([]any)
	if len(clusters) == 0 {
		e.t.Fatal("environment has no cluster mapping")
	}
	first, _ := clusters[0].(map[string]any)
	return str(first, "namespace")
}

func findTarget(t *testing.T, release map[string]any, clusterID string) map[string]any {
	t.Helper()
	for _, key := range []string{"targets", "exited_targets"} {
		items, _ := release[key].([]any)
		for _, item := range items {
			entry, _ := item.(map[string]any)
			if entry != nil && entry["cluster_id"] == clusterID {
				return entry
			}
		}
	}
	t.Fatalf("target for cluster %s not found in %v", clusterID, release)
	return nil
}

// TestMultiTargetReleasePartialAndRetry: multi-target rollout, per-target health,
// partial success, and retrying only failed targets with the original snapshot.
func TestMultiTargetReleasePartialAndRetry(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("release")
	fakeA := newFakeKube(t)
	fakeA.allowAllRequired()
	fakeB := newFakeKube(t)
	fakeB.allowAllRequired()
	clusterA := env.adoptCluster(token, workspaceID, "c1", fakeA)
	clusterB := env.adoptCluster(token, workspaceID, "c2", fakeB)
	environmentID := env.createEnvironment(token, workspaceID, "test", clusterA, clusterB)

	appID := env.createImageApp(token, workspaceID, "checkout-api")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	saved := env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1,
		"replicas": 2, "cluster_ids": []string{clusterA, clusterB}, "scope_mode": "selected",
		"env": []any{map[string]any{"key": "LOG_LEVEL", "value_operation": "set", "value": "info"}},
		"secrets": []any{map[string]any{
			"key": "DB_PASSWORD", "operation": "set", "value": "s3cr3t-v1",
		}},
		"deploy_now": true,
	})
	expectStatus(t, saved, http.StatusOK, "save config v1 with deploy intent")
	intent := nested(saved.body, "deploy_intent")
	if str(intent, "status") != "pending_release" {
		t.Fatalf("save-and-deploy must only record a pending_release intent: %s", saved.raw)
	}
	// Saving alone changes no runtime state: there are no deployment targets yet.
	var targetCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM deployment_targets WHERE workspace_id = $1 AND app_id = $2`,
		workspaceID, appID).Scan(&targetCount); err != nil {
		t.Fatalf("count deployment targets: %v", err)
	}
	if targetCount != 0 {
		t.Fatalf("saving must not create running targets, got %d", targetCount)
	}

	first := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, first, http.StatusCreated, "publish v1 to two clusters")
	release := first.body
	if str(release, "state") != "succeeded" {
		t.Fatalf("release state = %s, want succeeded (body %s)", str(release, "state"), first.raw)
	}
	if str(release, "snapshot_digest") == "" || str(nested(release, "snapshot"), "snapshot_digest") == "" {
		t.Fatalf("release must carry a stable snapshot digest: %s", first.raw)
	}
	// The save-and-deploy intent shares the release snapshot and is consumed by the release.
	if str(intent, "snapshot_digest") != str(release, "snapshot_digest") {
		t.Fatalf("deploy intent digest %s must equal release snapshot digest %s",
			str(intent, "snapshot_digest"), str(release, "snapshot_digest"))
	}
	consumed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/config", token, nil)
	expectStatus(t, consumed, http.StatusOK, "config after release")
	if intentAfter := nested(consumed.body, "deploy_intent"); str(intentAfter, "status") != "released" {
		t.Fatalf("deploy intent must be marked released after the real release: %s", consumed.raw)
	}
	targetA := findTarget(t, release, clusterA)
	if str(targetA, "health") != "ready" || str(targetA, "state") != "succeeded" {
		t.Fatalf("target A health/state = %s/%s, want ready/succeeded", str(targetA, "health"), str(targetA, "state"))
	}
	// An internal service without ingress reports not_configured instead of failing.
	if str(targetA, "ingress") != "not_configured" {
		t.Fatalf("target A ingress = %s, want not_configured", str(targetA, "ingress"))
	}
	namespace := str(targetA, "namespace")
	deploymentA := env.deploymentOn(fakeA, namespace, appID)
	deploymentB := env.deploymentOn(fakeB, namespace, appID)
	if deploymentA == nil || deploymentB == nil {
		t.Fatalf("deployment must be created on both clusters (A=%v B=%v)", deploymentA, deploymentB)
	}
	if deploymentA.Image != "registry.example.dev/pay/checkout@"+t14Digest1 {
		t.Fatalf("deployed image = %s, want pinned digest", deploymentA.Image)
	}
	if deploymentA.Replicas != 2 || deploymentB.Replicas != 2 {
		t.Fatalf("replicas A/B = %d/%d, want 2/2（每集群副本）", deploymentA.Replicas, deploymentB.Replicas)
	}
	// Sensitive values only reach the cluster Secret; workloads use secretKeyRef.
	secretData := fakeA.secretData(namespace, "podgents-app-"+shortAppID(appID))
	if secretData["DB_PASSWORD"] != "czNjcjN0LXYx" { // base64("s3cr3t-v1")
		t.Fatalf("cluster secret must hold the referenced value, got %v", secretData)
	}
	if envHasInlineSecret(deploymentA.Env, "s3cr3t-v1") {
		t.Fatal("plaintext secret must not appear in the Deployment spec")
	}
	if !envUsesSecretRef(deploymentA.Env, "DB_PASSWORD") {
		t.Fatalf("container env must use secretKeyRef, got %v", deploymentA.Env)
	}

	// Both targets are on config version 1, so nothing is pending.
	config := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/config", token, nil)
	expectStatus(t, config, http.StatusOK, "get config")
	if pending, _ := config.body["pending"].(bool); pending {
		t.Fatalf("config must not be pending after successful release: %s", config.raw)
	}

	// --- Second version: C2 fails to pull the image, so the release is partial ---
	version2 := env.seedVersion(workspaceID, appID, t14Digest2)
	saved = env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 1}, "app_version_id": version2, "replicas": 2,
		"secrets": []any{map[string]any{"key": "DB_PASSWORD", "operation": "keep"}},
	})
	expectStatus(t, saved, http.StatusOK, "save config v2")
	fakeB.failRollout = true
	second := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version2,
	})
	expectStatus(t, second, http.StatusCreated, "publish v2")
	if str(second.body, "state") != "partial" {
		t.Fatalf("release state = %s, want partial（不得整单成功）: %s", str(second.body, "state"), second.raw)
	}
	targetB := findTarget(t, second.body, clusterB)
	if str(targetB, "state") != "failed" {
		t.Fatalf("target B state = %s, want failed", str(targetB, "state"))
	}
	failure, _ := targetB["error"].(map[string]any)
	if str(failure, "code") != "image_pull_failed" {
		t.Fatalf("target B failure code = %s, want image_pull_failed (from cluster pod state)", str(failure, "code"))
	}
	// A failed target records no effective version: runtime stays on V1,
	// which is the "looks running but is not ready" case the platform must not accept.
	if version := effectiveVersion(t, env, token, workspaceID, appID, environmentID, clusterB); version != 1 {
		t.Fatalf("failed target effective config_version = %d, want 1", version)
	}
	if deploymentB.ReadyReplicas != 0 {
		t.Fatalf("failed target must not report ready instances, got %d", deploymentB.ReadyReplicas)
	}

	// --- Save V3, then retry only the failed target: C2 keeps V2, C1 is not redeployed ---
	version3 := env.seedVersion(workspaceID, appID, t14Digest3)
	saved = env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 2}, "app_version_id": version3,
	})
	expectStatus(t, saved, http.StatusOK, "save config v3")
	writesA := fakeA.deploymentWrites
	fakeB.failRollout = false
	retried := env.retryFailed(token, workspaceID, appID, str(second.body, "id"))
	expectStatus(t, retried, http.StatusAccepted, "retry failed targets")
	if str(retried.body, "state") != "succeeded" {
		t.Fatalf("retried release state = %s, want succeeded: %s", str(retried.body, "state"), retried.raw)
	}
	if fakeA.deploymentWrites != writesA {
		t.Fatalf("successful target must not be redeployed: writes %d -> %d", writesA, fakeA.deploymentWrites)
	}
	if deploymentB.Image != "registry.example.dev/pay/checkout@"+t14Digest2 {
		t.Fatalf("retry must reuse the original snapshot image, got %s", deploymentB.Image)
	}
	if deploymentB.Annotations["podgents.io/config-version"] != "2" {
		t.Fatalf("retry must reuse the original config version, got annotations %v", deploymentB.Annotations)
	}
	// V3 stays pending: the new edit does not overwrite runtime state.
	config = env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/config", token, nil)
	if pending, _ := config.body["pending"].(bool); !pending {
		t.Fatalf("V3 must stay pending after retrying the old snapshot: %s", config.raw)
	}
}

// TestReleaseHistoryCarriesVersionMetadata: release history rows expose the pinned version's
// source, branch, merge branches and commit metadata without re-reading the build at display time.
func TestReleaseHistoryCarriesVersionMetadata(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("history")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "history-app")
	versionID := env.seedVersion(workspaceID, appID, t14Digest1)
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE app_versions
		SET source = 'git', commit_sha = 'abc123', commit_message = 'deploy checkout v1',
		    commit_author = 'Chenpeman', commit_at = '2026-11-26T08:00:00Z',
		    build_params = '{"kind":"build","git":{"branch":"release/main"},"integration":{"merge_branches":["feat/a","feat/b"]}}'::jsonb
		WHERE id = $1`, versionID); err != nil {
		t.Fatalf("seed version metadata: %v", err)
	}
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": versionID,
	}), http.StatusOK, "save config")

	published := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": versionID,
	})
	expectStatus(t, published, http.StatusCreated, "publish version")

	history := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/releases?environment_id="+environmentID, token, nil)
	expectStatus(t, history, http.StatusOK, "list releases")
	var rows []map[string]any
	if err := json.Unmarshal(history.raw, &rows); err != nil {
		t.Fatalf("decode release history: %v", err)
	}
	var row map[string]any
	for _, item := range rows {
		if str(item, "id") == str(published.body, "id") {
			row = item
			break
		}
	}
	if row == nil {
		t.Fatalf("release missing from history: %s", history.raw)
	}
	if str(row, "source") != "git" || str(row, "branch") != "release/main" ||
		str(row, "commit_sha") != "abc123" || str(row, "commit_message") != "deploy checkout v1" ||
		str(row, "commit_author") != "Chenpeman" || str(row, "image_ref") == "" {
		t.Fatalf("release history must carry version metadata: %v", row)
	}
	merges, _ := row["merge_branches"].([]any)
	if len(merges) != 2 || merges[0] != "feat/a" || merges[1] != "feat/b" {
		t.Fatalf("release history must carry integration branches: %v", row["merge_branches"])
	}
}

// effectiveVersion reads the config version actually running on a cluster.
func effectiveVersion(t *testing.T, env *t14Env, token, workspaceID, appID, environmentID, clusterID string) int {
	t.Helper()
	config := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/config", token, nil)
	expectStatus(t, config, http.StatusOK, "get config")
	items, _ := config.body["effective"].([]any)
	for _, raw := range items {
		entry, _ := raw.(map[string]any)
		if str(entry, "cluster_id") == clusterID {
			return int(entry["config_version"].(float64))
		}
	}
	t.Fatalf("cluster %s has no effective config: %s", clusterID, config.raw)
	return 0
}

func envHasInlineSecret(env []any, plaintext string) bool {
	for _, item := range env {
		entry, _ := item.(map[string]any)
		if entry == nil {
			continue
		}
		if value, ok := entry["value"].(string); ok && strings.Contains(value, plaintext) {
			return true
		}
	}
	return false
}

func envUsesSecretRef(env []any, key string) bool {
	for _, item := range env {
		entry, _ := item.(map[string]any)
		if entry == nil || entry["name"] != key {
			continue
		}
		valueFrom, _ := entry["valueFrom"].(map[string]any)
		secretRef, _ := valueFrom["secretKeyRef"].(map[string]any)
		if secretRef != nil && secretRef["key"] == key {
			return true
		}
	}
	return false
}

// nested reads a nested object, used to check snapshot and error detail fields.
func nested(body map[string]any, key string) map[string]any {
	value, _ := body[key].(map[string]any)
	if value == nil {
		return map[string]any{}
	}
	return value
}

// TestScopeShrinkExitsOnlyThisApp: saving a smaller scope changes no runtime state,
// a release without confirming the scope change is rejected, and confirming exits only this app.
func TestScopeShrinkExitsOnlyThisApp(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("scope")
	fakeA := newFakeKube(t)
	fakeA.allowAllRequired()
	fakeB := newFakeKube(t)
	fakeB.allowAllRequired()
	clusterA := env.adoptCluster(token, workspaceID, "c1", fakeA)
	clusterB := env.adoptCluster(token, workspaceID, "c2", fakeB)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterA, clusterB)
	appID := env.createImageApp(token, workspaceID, "orders")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1,
		"cluster_ids": []string{clusterA, clusterB}, "scope_mode": "selected",
	}), http.StatusOK, "save config with two clusters")
	first := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, first, http.StatusCreated, "publish to two clusters")
	namespace := str(findTarget(t, first.body, clusterA), "namespace")
	if env.deploymentOn(fakeB, namespace, appID) == nil {
		t.Fatal("second cluster must receive a deployment")
	}

	// Saving a smaller scope leaves runtime untouched and C2 stays effective.
	saved := env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 1}, "cluster_ids": []string{clusterA},
		"scope_mode": "selected",
	})
	expectStatus(t, saved, http.StatusOK, "save smaller scope")
	if env.deploymentOn(fakeB, namespace, appID) == nil {
		t.Fatal("saving a smaller scope must not change running instances")
	}

	unconfirmed := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, unconfirmed, http.StatusUnprocessableEntity, "publish with unacknowledged exits")
	expectCode(t, unconfirmed, "precheck_failed", "unacknowledged exits")
	if !strings.Contains(string(unconfirmed.raw), "scope_change_acknowledgement_required") {
		t.Fatalf("precheck must list the exit reason: %s", unconfirmed.raw)
	}
	if env.deploymentOn(fakeB, namespace, appID) == nil {
		t.Fatal("rejected release must not exit any target")
	}

	// A failed exit means the release cannot succeed.
	fakeB.failDeploymentDelete = true
	failedExit := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
		"acknowledge_scope_change": true,
	})
	expectStatus(t, failedExit, http.StatusCreated, "publish with exit failure")
	if str(failedExit.body, "state") == "succeeded" {
		t.Fatalf("exit failure must not produce a succeeded release: %s", failedExit.raw)
	}
	exitTarget := findTarget(t, failedExit.body, clusterB)
	failure, _ := exitTarget["error"].(map[string]any)
	if str(failure, "code") != "workload_exit_failed" {
		t.Fatalf("exit failure code = %s, want workload_exit_failed", str(failure, "code"))
	}
	if env.deploymentOn(fakeA, namespace, appID) == nil {
		t.Fatal("other targets must keep running when an exit fails")
	}

	// After a fix the retry exits only the remaining target without redeploying C1.
	fakeB.failDeploymentDelete = false
	writesA := fakeA.deploymentWrites
	retried := env.retryFailed(token, workspaceID, appID, str(failedExit.body, "id"))
	expectStatus(t, retried, http.StatusAccepted, "retry exited target")
	if str(retried.body, "state") != "succeeded" {
		t.Fatalf("retried exit release state = %s, want succeeded: %s", str(retried.body, "state"), retried.raw)
	}
	if env.deploymentOn(fakeB, namespace, appID) != nil {
		t.Fatal("retry must actually remove the workload on the exited cluster")
	}
	if fakeA.deploymentWrites != writesA {
		t.Fatal("retry must not redeploy the target that already succeeded")
	}

	// Only C1 remains effective, and the exited target keeps its state for dependency checks.
	targets := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/environments/"+environmentID+
		"/deployment-targets", token, nil)
	expectStatus(t, targets, http.StatusOK, "list deployment targets")
	var targetItems []map[string]any
	if err := json.Unmarshal(targets.raw, &targetItems); err != nil {
		t.Fatalf("decode deployment targets: %v (%s)", err, targets.raw)
	}
	exited := 0
	for _, item := range targetItems {
		if str(item, "app_id") != appID {
			continue
		}
		if str(item, "state") == "exited" {
			exited++
		}
	}
	if exited != 1 {
		t.Fatalf("exited targets = %d, want 1 (body %s)", exited, targets.raw)
	}
	scope := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/scope", token, nil)
	expectStatus(t, scope, http.StatusOK, "get scope")
	if pending, ok := scope.body["pending"].(map[string]any); ok && pending != nil {
		t.Fatalf("scope must be adopted after the successful shrink release: %s", scope.raw)
	}
	if deltas, ok := scope.body["deltas"].(map[string]any); ok {
		if exits, _ := deltas["exit"].([]any); len(exits) != 0 {
			t.Fatalf("scope deltas must be empty after adoption: %s", scope.raw)
		}
	}
}

// TestRollbackUsesHistoricalSnapshot: rollback reuses the historical image and config without
// building, keeps pending edits, and blocks clearly when a historical secret is gone.
func TestRollbackUsesHistoricalSnapshot(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("rollback")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "billing")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	version2 := env.seedVersion(workspaceID, appID, t14Digest2)

	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1,
		"secrets": []any{map[string]any{"key": "S1", "operation": "set", "value": "secret-one"}},
	}), http.StatusOK, "save config v1")
	first := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, first, http.StatusCreated, "publish v1")
	if str(first.body, "state") != "succeeded" {
		t.Fatalf("v1 release failed: %s", first.raw)
	}
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 1}, "app_version_id": version2,
		"secrets": []any{map[string]any{"key": "S1", "operation": "keep"}},
	}), http.StatusOK, "save config v2")
	second := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version2,
	})
	expectStatus(t, second, http.StatusCreated, "publish v2")
	if str(second.body, "state") != "succeeded" {
		t.Fatalf("v2 release failed: %s", second.raw)
	}
	// V3 is saved but not deployed.
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 2}, "app_version_id": version2, "replicas": 3,
	}), http.StatusOK, "save config v3 only")

	namespace := str(findTarget(t, first.body, clusterID), "namespace")
	writesBefore := fake.deploymentWrites
	rolled := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "intent": "rollback", "rollback_of_release_id": str(first.body, "id"),
	})
	expectStatus(t, rolled, http.StatusCreated, "rollback to v1")
	if str(rolled.body, "intent") != "rollback" || str(rolled.body, "rollback_of_release_id") != str(first.body, "id") {
		t.Fatalf("rollback record must reference the historical release: %s", rolled.raw)
	}
	if str(rolled.body, "state") != "succeeded" {
		t.Fatalf("rollback state = %s, want succeeded: %s", str(rolled.body, "state"), rolled.raw)
	}
	deployment := env.deploymentOn(fake, namespace, appID)
	if deployment.Image != "registry.example.dev/pay/checkout@"+t14Digest1 {
		t.Fatalf("rollback must restore the historical image, got %s", deployment.Image)
	}
	if deployment.Replicas != 1 {
		t.Fatalf("rollback must reuse the historical replica count, got %d", deployment.Replicas)
	}
	if fake.deploymentWrites == writesBefore {
		t.Fatal("rollback must actually deploy (not only write a record)")
	}
	if snapshot := nested(rolled.body, "snapshot"); !strings.Contains(str(snapshot, "database_notice"), "不逆转") {
		t.Fatalf("rollback must state that database changes are not reverted: %s", rolled.raw)
	}
	// The pending V3 edit survives: the release does not rewrite the config version.
	config := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/config", token, nil)
	expectStatus(t, config, http.StatusOK, "get config after rollback")
	if config.body["config_version"].(float64) != 3 {
		t.Fatalf("rollback must not rewrite the pending edit, config_version = %v", config.body["config_version"])
	}
	if pending, _ := config.body["pending"].(bool); !pending {
		t.Fatalf("V3 must remain pending after rolling back to V1: %s", config.raw)
	}

	// After revoking the secret V1 references, rollback blocks instead of reusing current values.
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin":  map[string]any{"config_version": 3},
		"secrets": []any{map[string]any{"key": "S1", "operation": "clear"}},
	}), http.StatusOK, "clear historical secret")
	writesBefore = fake.deploymentWrites
	blocked := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "intent": "rollback", "rollback_of_release_id": str(first.body, "id"),
	})
	expectStatus(t, blocked, http.StatusConflict, "rollback with revoked secret")
	expectCode(t, blocked, "secret_ref_unavailable", "rollback with revoked secret")
	if fake.deploymentWrites != writesBefore {
		t.Fatal("blocked rollback must not touch the cluster")
	}
	if current := env.deploymentOn(fake, namespace, appID); current == nil || current.Image != deploymentsImage(1) {
		t.Fatalf("blocked rollback must keep the current instance untouched: %v", current)
	}
}

func deploymentsImage(index int) string {
	digests := []string{t14Digest1, t14Digest2, t14Digest3}
	return "registry.example.dev/pay/checkout@" + digests[index-1]
}

// TestChangesAreSerialized: releases, restarts and replica changes on one app environment run
// in sequence, and a conflicting request returns the in-flight record.
func TestChangesAreSerialized(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("serial")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "gateway")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1,
	}), http.StatusOK, "save config")
	first := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, first, http.StatusCreated, "first release")

	// Simulates an in-flight change from another request.
	ownerRow := env.request(http.MethodGet, "/api/v1/auth/session", token, nil)
	expectStatus(t, ownerRow, http.StatusOK, "session")
	userID := str(ownerRow.body["user"].(map[string]any), "id")
	changeID := uuid.NewString()
	if _, err := env.pool.Exec(context.Background(), `
		INSERT INTO app_env_changes (id, workspace_id, app_id, environment_id, kind, state,
		                             actor_kind, actor_id, target)
		VALUES ($1,$2,$3,$4,'restart','running','user',$5,'{}'::jsonb)`,
		changeID, workspaceID, appID, environmentID, userID); err != nil {
		t.Fatalf("seed in-flight change: %v", err)
	}
	blocked := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, blocked, http.StatusConflict, "publish during in-flight change")
	expectCode(t, blocked, "operation_in_progress", "publish during in-flight change")
	if !strings.Contains(string(blocked.raw), changeID) {
		t.Fatalf("conflict must point at the in-flight record: %s", blocked.raw)
	}
	restart := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/restart", token, map[string]any{})
	expectStatus(t, restart, http.StatusConflict, "restart during in-flight change")
	scale := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/replicas", token, map[string]any{"replicas": 2})
	expectStatus(t, scale, http.StatusConflict, "scale during in-flight change")
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE app_env_changes SET state = 'succeeded', finished_at = now() WHERE id = $1`,
		changeID); err != nil {
		t.Fatalf("finish in-flight change: %v", err)
	}
	unblocked := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, unblocked, http.StatusCreated, "publish after in-flight change finishes")
	// The failed release is recorded as failed rather than left looking in flight.
	failedID := str(nested(blocked.body, "error"), "release_id")
	if failedID != "" {
		history := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
			"/releases/"+failedID, token, nil)
		expectStatus(t, history, http.StatusOK, "blocked release record")
		if str(history.body, "state") != "failed" {
			t.Fatalf("blocked release must be recorded as failed: %s", history.raw)
		}
	}
	var failedCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM releases WHERE workspace_id = $1 AND app_id = $2 AND state = 'failed'`,
		workspaceID, appID).Scan(&failedCount); err != nil {
		t.Fatalf("count failed releases: %v", err)
	}
	if failedCount != 1 {
		t.Fatalf("blocked release must be recorded as failed, count = %d", failedCount)
	}
}

// TestRestartScaleAndReplicaBaseline: per-cluster replicas, the confirmed baseline,
// explicit choice of pending edits, zero replicas stopping the service and per-target restarts.
func TestRestartScaleAndReplicaBaseline(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("ops")
	fakeA := newFakeKube(t)
	fakeA.allowAllRequired()
	fakeB := newFakeKube(t)
	fakeB.allowAllRequired()
	clusterA := env.adoptCluster(token, workspaceID, "c1", fakeA)
	clusterB := env.adoptCluster(token, workspaceID, "c2", fakeB)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterA, clusterB)
	appID := env.createImageApp(token, workspaceID, "search")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1, "replicas": 2,
		"cluster_ids": []string{clusterA, clusterB}, "scope_mode": "selected",
	}), http.StatusOK, "save config replicas=2")
	first := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, first, http.StatusCreated, "publish replicas=2")
	if str(first.body, "state") != "succeeded" {
		t.Fatalf("initial release failed: %s", first.raw)
	}
	namespace := str(findTarget(t, first.body, clusterA), "namespace")

	// Scaling each cluster to 3 updates the baseline.
	scaled := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/replicas", token, map[string]any{"replicas": 3})
	expectStatus(t, scaled, http.StatusOK, "scale to 3 per cluster")
	if str(scaled.body, "state") != "succeeded" {
		t.Fatalf("scale state = %s, want succeeded: %s", str(scaled.body, "state"), scaled.raw)
	}
	if env.deploymentOn(fakeA, namespace, appID).Replicas != 3 ||
		env.deploymentOn(fakeB, namespace, appID).Replicas != 3 {
		t.Fatal("scale must apply the per-cluster replica count on every selected cluster")
	}

	// Saving a replica edit of 2 requires an explicit choice and never falls back to 2 silently.
	version2 := env.seedVersion(workspaceID, appID, t14Digest2)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 1}, "app_version_id": version2, "replicas": 2,
	}), http.StatusOK, "save config with replica difference")
	undecided := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version2,
	})
	expectStatus(t, undecided, http.StatusUnprocessableEntity, "publish with replica difference")
	if !strings.Contains(string(undecided.raw), "replica_choice_required") {
		t.Fatalf("precheck must require an explicit replica choice: %s", undecided.raw)
	}
	if env.deploymentOn(fakeA, namespace, appID).Replicas != 3 {
		t.Fatal("rejected release must not change replicas")
	}
	// Reusing the confirmed baseline of 3 keeps the new release from slipping back to 2.
	byBaseline := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version2, "replica_choice": "baseline",
	})
	expectStatus(t, byBaseline, http.StatusCreated, "publish with baseline replicas")
	if str(byBaseline.body, "state") != "succeeded" {
		t.Fatalf("baseline release failed: %s", byBaseline.raw)
	}
	if env.deploymentOn(fakeA, namespace, appID).Replicas != 3 {
		t.Fatalf("baseline release must keep 3 replicas, got %d",
			env.deploymentOn(fakeA, namespace, appID).Replicas)
	}
	// Explicitly taking the config value of 2.
	byConfig := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version2, "replica_choice": "config",
	})
	expectStatus(t, byConfig, http.StatusCreated, "publish with config replicas")
	if env.deploymentOn(fakeA, namespace, appID).Replicas != 2 {
		t.Fatalf("config choice must use the saved replica count, got %d",
			env.deploymentOn(fakeA, namespace, appID).Replicas)
	}

	// Restart touches only the selected target.
	writesBefore := fakeB.deploymentWrites
	restarted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/restart", token, map[string]any{"cluster_ids": []string{clusterA}})
	expectStatus(t, restarted, http.StatusOK, "restart one target")
	if str(restarted.body, "state") != "succeeded" {
		t.Fatalf("restart state = %s, want succeeded: %s", str(restarted.body, "state"), restarted.raw)
	}
	if fakeB.deploymentWrites != writesBefore {
		t.Fatal("restart must only touch the selected cluster")
	}

	// Zero replicas stops the service, with no healthy instances shown.
	stopped := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/replicas", token, map[string]any{"replicas": 0})
	expectStatus(t, stopped, http.StatusOK, "scale to zero")
	result := stopped.body["result"].(map[string]any)
	targets, _ := result["targets"].([]any)
	if len(targets) == 0 {
		t.Fatalf("scale result must list targets: %s", stopped.raw)
	}
	firstTarget, _ := targets[0].(map[string]any)
	if detail := str(firstTarget, "detail"); !strings.Contains(detail, "停服") {
		t.Fatalf("zero replicas must explain downtime, got %q", detail)
	}
	if health := str(firstTarget, "health"); health == "ready" {
		t.Fatalf("zero replicas must not report healthy instances: %s", stopped.raw)
	}
	negative := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/replicas", token, map[string]any{"replicas": -1})
	expectStatus(t, negative, http.StatusBadRequest, "negative replicas rejected")

	// An unreachable target fails the restart honestly.
	fakeA.failDeployment = true
	broken := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/restart", token, map[string]any{"cluster_ids": []string{clusterA}})
	expectStatus(t, broken, http.StatusOK, "restart with cluster failure")
	if str(broken.body, "state") == "succeeded" {
		t.Fatalf("restart must not claim success when the cluster rejects writes: %s", broken.raw)
	}
}

// TestInstancesLogsAndMetrics: instance lists and sample times, missing samples left unfilled,
// keyword and tail log filtering, and follow streams reconnecting mid-stream.
func TestInstancesLogsAndMetrics(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("observability")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "profile")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1, "replicas": 2,
	}), http.StatusOK, "save config")
	released := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, released, http.StatusCreated, "publish")
	if str(released.body, "state") != "succeeded" {
		t.Fatalf("release failed: %s", released.raw)
	}
	namespace := str(findTarget(t, released.body, clusterID), "namespace")
	podName := "podgents-app-" + shortAppID(appID) + "-0"
	fake.mu.Lock()
	fake.podLogs[namespace+"/"+podName] = "" +
		"2026-11-04T10:00:00.000000001Z starting application\n" +
		"2026-11-04T10:00:01.000000001Z listening on :8080\n" +
		"2026-11-04T10:00:02.000000001Z WARN slow query\n"
	fake.mu.Unlock()

	instances := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/instances", token, nil)
	expectStatus(t, instances, http.StatusOK, "list instances")
	if str(instances.body, "completeness") != "complete" {
		t.Fatalf("completeness = %s, want complete (body %s)", str(instances.body, "completeness"), instances.raw)
	}
	clusters, _ := instances.body["clusters"].([]any)
	firstCluster, _ := clusters[0].(map[string]any)
	pods, _ := firstCluster["pods"].([]any)
	if len(pods) != 2 {
		t.Fatalf("pods = %d, want 2 (body %s)", len(pods), instances.raw)
	}
	firstPod, _ := pods[0].(map[string]any)
	if ready, _ := firstPod["ready"].(bool); !ready {
		t.Fatalf("pod must be ready: %v", firstPod)
	}
	metrics, _ := firstPod["metrics"].(map[string]any)
	if metrics == nil || metrics["cpu_millicores"] == nil || metrics["memory_bytes"] == nil {
		t.Fatalf("metrics sample must be present: %v", firstPod)
	}
	if sampledAt := str(metrics, "sampled_at"); sampledAt == "" {
		t.Fatalf("metrics must carry sampled_at: %v", metrics)
	}

	// Missing metrics are marked, not filled with zero.
	fake.mu.Lock()
	fake.metricsDisabled = true
	fake.mu.Unlock()
	noMetrics := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/instances", token, nil)
	expectStatus(t, noMetrics, http.StatusOK, "instances without metrics")
	cluster := noMetrics.body["clusters"].([]any)[0].(map[string]any)
	pod := cluster["pods"].([]any)[0].(map[string]any)
	sample, _ := pod["metrics"].(map[string]any)
	if sample == nil || str(sample, "missing_reason") != "metrics_unavailable" {
		t.Fatalf("missing metrics must be reported with a reason: %v", pod["metrics"])
	}
	if sample["cpu_millicores"] != nil {
		t.Fatalf("missing metrics must not be filled with zero: %v", sample)
	}

	// Logs filter by tail and keyword, with timestamps from kubelet.
	logs := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/instances/"+podName+"/logs?cluster_id="+clusterID+"&keyword=slow", token, nil)
	expectStatus(t, logs, http.StatusOK, "query logs with keyword")
	if logs.body["returned"].(float64) != 1 {
		t.Fatalf("keyword filter returned %v lines, want 1 (body %s)", logs.body["returned"], logs.raw)
	}
	line := logs.body["lines"].([]any)[0].(map[string]any)
	if str(line, "timestamp") == "" || !strings.Contains(str(line, "text"), "slow query") {
		t.Fatalf("log line must keep the original text with timestamp: %v", line)
	}
	if str(logs.body, "retention_note") == "" {
		t.Fatal("log response must state the retention boundary")
	}

	// Follow streams SSE lines and ends with eof; the id is a timestamp usable for resume.
	stream := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/instances/"+podName+"/logs?cluster_id="+clusterID+"&follow=true",
		token, nil)
	expectStatus(t, stream, http.StatusOK, "follow logs")
	raw := string(stream.raw)
	if !strings.Contains(raw, "event: line") || !strings.Contains(raw, "id: 2026-11-04T10:00:00.000000001Z") {
		t.Fatalf("follow stream must push lines with timestamps as ids: %s", raw)
	}
	if !strings.Contains(raw, "event: eof") {
		t.Fatalf("follow stream must close with eof: %s", raw)
	}
	// Reconnect with Last-Event-ID reads only later lines, with no gaps or duplicates.
	resumed := env.requestWithHeaders(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/instances/"+podName+"/logs?cluster_id="+clusterID+"&follow=true",
		token, nil, map[string]string{"Last-Event-ID": "2026-11-04T10:00:00.000000001Z"})
	expectStatus(t, resumed, http.StatusOK, "resume logs after disconnect")
	resumedRaw := string(resumed.raw)
	if strings.Contains(resumedRaw, "starting application") {
		t.Fatalf("resumed stream must not replay lines before the cursor: %s", resumedRaw)
	}
	if !strings.Contains(resumedRaw, "listening on :8080") {
		t.Fatalf("resumed stream must continue from the cursor: %s", resumedRaw)
	}

	// An unauthorized member is refused for instances and logs, so nothing leaks.
	second := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("viewer@example.dev", "correct horse battery", "Viewer"))
	expectStatus(t, second, http.StatusCreated, "register viewer")
	viewerToken := str(second.body, "token")
	viewerID := str(second.body["user"].(map[string]any), "id")
	invitation := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", token,
		map[string]any{"email": "viewer@example.dev", "role": "member"})
	expectStatus(t, invitation, http.StatusCreated, "invite viewer")
	expectStatus(t, env.request(http.MethodPost, "/api/v1/auth/invitations/accept", viewerToken,
		map[string]any{"token": str(invitation.body, "token")}), http.StatusCreated, "accept invitation")
	viewerInstances := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/instances", viewerToken, nil)
	expectStatus(t, viewerInstances, http.StatusForbidden, "instances without app authorization")
	expectCode(t, viewerInstances, "app_not_authorized", "instances without app authorization")
	viewerLogs := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/environments/"+environmentID+"/instances/"+podName+"/logs?cluster_id="+clusterID, viewerToken, nil)
	expectStatus(t, viewerLogs, http.StatusForbidden, "logs without app authorization")
	_ = viewerID
}

// TestPrecheckCollectsAllBlockers: missing prerequisites are listed at once and nothing is written.
func TestPrecheckCollectsAllBlockers(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("precheck")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "notify")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1,
	}), http.StatusOK, "save config")

	// A config version that disagrees with the image version is rejected, not guessed.
	mismatch := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": uuid.NewString(),
	})
	expectStatus(t, mismatch, http.StatusBadRequest, "app version mismatch")

	// An unreachable cluster is reported by the precheck, which performs no writes.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE clusters SET state = 'unreachable' WHERE workspace_id = $1 AND id = $2`,
		workspaceID, clusterID); err != nil {
		t.Fatalf("mark cluster unreachable: %v", err)
	}
	writes := fake.deploymentWrites
	blocked := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, blocked, http.StatusUnprocessableEntity, "publish to unreachable cluster")
	expectCode(t, blocked, "precheck_failed", "publish to unreachable cluster")
	reasons := string(blocked.raw)
	if !strings.Contains(reasons, "cluster_not_deployable") {
		t.Fatalf("precheck must explain why the target cannot be used: %s", blocked.raw)
	}
	if fake.deploymentWrites != writes {
		t.Fatal("precheck failure must not write to the cluster")
	}
}

// TestAgentInitiatedReleaseAttribution: agent-initiated releases record the acting user and agent,
// and a forged run id is rejected.
func TestAgentInitiatedReleaseAttribution(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("agent")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "audit-app")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1,
	}), http.StatusOK, "save config")

	agentID, runID, _ := seedAgentRun(t, env, token, workspaceID)
	forged := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/releases", token, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	}, map[string]string{
		"X-PodGents-Agent-Id": agentID,
		"X-PodGents-Run-Id":   uuid.NewString(),
	})
	expectStatus(t, forged, http.StatusBadRequest, "release with unknown run")

	released := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/releases", token, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	}, map[string]string{
		"X-PodGents-Agent-Id": agentID,
		"X-PodGents-Run-Id":   runID,
	})
	expectStatus(t, released, http.StatusCreated, "agent-initiated release")
	actor, _ := released.body["actor"].(map[string]any)
	if str(actor, "kind") != "agent" || str(actor, "id") != agentID || str(actor, "run_id") != runID {
		t.Fatalf("release must record agent attribution: %v", released.body["actor"])
	}
	var recordedAgent, recordedRun, recordedKind string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT actor_kind, actor_id::text, coalesce(agent_run_id::text, '') FROM releases
		WHERE workspace_id = $1 AND app_id = $2`, workspaceID, appID).
		Scan(&recordedKind, &recordedAgent, &recordedRun); err != nil {
		t.Fatalf("read release actor: %v", err)
	}
	if recordedKind != "agent" || recordedAgent != agentID || recordedRun != runID {
		t.Fatalf("stored actor = %s/%s/%s, want agent/%s/%s",
			recordedKind, recordedAgent, recordedRun, agentID, runID)
	}
}

// seedAgentRun builds the real machine, agent, mention and claimed-run path
// so the test has a verifiable agent and run owned by the current user.
func seedAgentRun(t *testing.T, env *t14Env, token, workspaceID string) (string, string, string) {
	t.Helper()
	machineID, machineToken := enrollMachineWithTools(t, env, token, workspaceID, "audit-machine")
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", token,
		agentBody(machineID, "audit-agent", "public", "claude-code"))
	expectStatus(t, created, http.StatusCreated, "create audit agent")
	agentID := str(created.body, "id")
	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "发布实验", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "请发布当前版本", "mentions": []string{agentID},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create release topic")
	claimed := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken,
		map[string]any{"daemon_instance": "release-daemon"})
	expectStatus(t, claimed, http.StatusOK, "claim release run")
	lease := leaseOf(t, claimed.body, "release run lease")
	return agentID, str(lease, "run_id"), str(lease, "run_token")
}

// enrollMachineWithTools enrols a machine with a logged-in Claude Code, required to create an agent.
func enrollMachineWithTools(t *testing.T, env *t14Env, token, workspaceID, name string) (string, string) {
	t.Helper()
	connect := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens",
		token, nil)
	expectStatus(t, connect, http.StatusCreated, "create connect token")
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": name, "os": "linux", "arch": "amd64",
		"daemon_version": "0.1.0", "capacity": 1,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID, machineToken := str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
	yes := true
	heartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 1,
		"tools": []map[string]any{{
			"tool": "claude-code", "installed": true, "version": "2.1.0",
			"authenticated": yes, "version_supported": yes,
			"capabilities": []map[string]any{
				{"name": "append_input", "status": "supported"},
				{"name": "resume_session", "status": "supported"},
				{"name": "tool_events", "status": "supported"},
				{"name": "usage_report", "status": "supported"},
				{"name": "model_select", "status": "supported"},
				{"name": "mcp", "status": "supported"},
				{"name": "skills", "status": "supported"},
			},
		}},
	})
	expectStatus(t, heartbeat, http.StatusOK, "machine heartbeat")
	return machineID, machineToken
}

// TestIngressLayerIsSeparateFromInstances: a release updates the ingress backend,
// and instance readiness is judged apart from ingress readiness.
func TestIngressLayerIsSeparateFromInstances(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("ingress")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "web")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1, "replicas": 1,
	}), http.StatusOK, "save config")
	route := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token,
		map[string]any{
			"app_id": appID, "environment_id": environmentID, "host": "web.example.dev",
			"path": "/", "path_type": "prefix", "service_port": 8080,
		})
	expectStatus(t, route, http.StatusCreated, "create ingress")

	released := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, released, http.StatusCreated, "publish with ingress")
	if str(released.body, "state") != "succeeded" {
		t.Fatalf("release with ingress must succeed: %s", released.raw)
	}
	target := findTarget(t, released.body, clusterID)
	if str(target, "health") != "ready" || str(target, "ingress") != "ready" {
		t.Fatalf("target health/ingress = %s/%s, want ready/ready (body %s)",
			str(target, "health"), str(target, "ingress"), released.raw)
	}
	namespace := str(target, "namespace")
	serviceName := "podgents-app-" + shortAppID(appID)
	fake.mu.Lock()
	ingress := fake.ingresses[namespace+"/podgents-ingress-"+shortAppID(str(route.body, "id"))]
	fake.mu.Unlock()
	if ingress == nil {
		t.Fatalf("ingress object must be written to the cluster, namespaces=%v", namespace)
	}
	if ingress.ServiceName != serviceName || ingress.ServicePort != 8080 {
		t.Fatalf("ingress backend = %s:%d, want %s:8080（发布自动更新后端）",
			ingress.ServiceName, ingress.ServicePort, serviceName)
	}
	// The ingress backend follows the release, so the UI never maintains instance addresses.
	updated := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/ingresses/"+str(route.body, "id"),
		token, nil)
	expectStatus(t, updated, http.StatusOK, "get ingress")
	backend := nested(updated.body, "backend")
	if str(backend, "service_name") != serviceName {
		t.Fatalf("ingress backend record = %v, want %s", backend, serviceName)
	}

	// Ready instances with a failed ingress write mean the release cannot succeed.
	fake.dropIngress(namespace, "podgents-ingress-"+shortAppID(str(route.body, "id")))
	fake.mu.Lock()
	fake.failIngressCreate = true
	fake.mu.Unlock()
	failed := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, failed, http.StatusCreated, "publish with gateway failure")
	if str(failed.body, "state") == "succeeded" {
		t.Fatalf("gateway failure must not produce a succeeded release: %s", failed.raw)
	}
	failedTarget := findTarget(t, failed.body, clusterID)
	errorDetail, _ := failedTarget["error"].(map[string]any)
	if str(errorDetail, "code") != "ingress_not_ready" {
		t.Fatalf("target failure code = %s, want ingress_not_ready（健康与入口分层）", str(errorDetail, "code"))
	}
	if str(failedTarget, "health") != "ready" {
		t.Fatalf("instance health must stay ready while ingress failed, got %s", str(failedTarget, "health"))
	}
	if str(failedTarget, "ingress") != "not_ready" {
		t.Fatalf("ingress state = %s, want not_ready", str(failedTarget, "ingress"))
	}
}

func TestReleaseAppVersionRequiredAndPreDeployJob(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("release-fixes")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c-rel", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "svc")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)

	// Save config without app_version_id; releasing without app_version_id must return 422 precheck_failed, never 503.
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "cluster_ids": []string{clusterID}, "scope_mode": "selected",
	}), http.StatusOK, "save config without app_version_id")
	missingVersion := env.publish(token, workspaceID, appID, map[string]any{"environment_id": environmentID})
	expectStatus(t, missingVersion, http.StatusUnprocessableEntity, "release without app_version_id")
	expectCode(t, missingVersion, "precheck_failed", "missing app_version_id must fail precheck")
	if !strings.Contains(string(missingVersion.raw), "app_version_required") {
		t.Fatalf("missing app_version_id must report app_version_required: %s", missingVersion.raw)
	}

	// Pre-deploy command creates a batch/v1 Job and fails release when the Job fails.
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin":             map[string]any{"config_version": 1},
		"app_version_id":     version1,
		"pre_deploy_command": []string{"/bin/sh", "-c", "migrate up"},
	}), http.StatusOK, "save config with pre_deploy_command")
	fake.mu.Lock()
	fake.failPreDeployJob = true
	fake.mu.Unlock()
	jobFailed := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, jobFailed, http.StatusCreated, "publish with failing pre-deploy job")
	if str(jobFailed.body, "state") != "failed" {
		t.Fatalf("failing pre-deploy job must fail release: %s", jobFailed.raw)
	}
	failedTarget := findTarget(t, jobFailed.body, clusterID)
	if str(nested(failedTarget, "error"), "code") != "pre_deploy_job_failed" {
		t.Fatalf("target failure code = %v, want pre_deploy_job_failed", failedTarget["error"])
	}

	fake.mu.Lock()
	fake.failPreDeployJob = false
	fake.mu.Unlock()
	jobOK := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, jobOK, http.StatusCreated, "publish with succeeding pre-deploy job")
	if str(jobOK.body, "state") != "succeeded" {
		t.Fatalf("succeeding pre-deploy job must allow release to succeed: %s", jobOK.raw)
	}

	// Simulate interrupted deployment left in deploying/verifying on restart and run RecoverInFlight.
	releaseID := str(jobOK.body, "id")
	if _, err := env.pool.Exec(context.Background(), `UPDATE releases SET state = 'deploying', finished_at = NULL WHERE id = $1::uuid`, releaseID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(context.Background(), `UPDATE release_targets SET state = 'verifying', finished_at = NULL WHERE release_id = $1::uuid`, releaseID); err != nil {
		t.Fatal(err)
	}
	env.releases.RecoverInFlight(context.Background())
	recovered := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/releases/"+releaseID, token, nil)
	expectStatus(t, recovered, http.StatusOK, "get recovered release")
	if str(recovered.body, "state") != "succeeded" {
		t.Fatalf("RecoverInFlight must complete interrupted verifying release: %s", recovered.raw)
	}
}

// A repeat release resolves the same Secret name. The API server rejects a create that carries a
// resourceVersion, so the second release must update the existing Secret instead of re-creating it.
func TestReleaseUpdatesExistingAppSecret(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("release-secret-update")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c-secret", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "svc")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)

	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin":         map[string]any{"config_version": 0},
		"app_version_id": version1,
		"secrets":        []any{map[string]any{"key": "DB_PASSWORD", "operation": "set", "value": "s3cr3t-v1"}},
	}), http.StatusOK, "save config with a secret")
	first := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, first, http.StatusCreated, "first publish")
	if str(first.body, "state") != "succeeded" {
		t.Fatalf("first publish must succeed: %s", first.raw)
	}
	fake.mu.Lock()
	created := fake.secretWrites
	fake.mu.Unlock()
	if created != 0 {
		t.Fatalf("first release must create the Secret, not update it: %d updates", created)
	}

	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin":         map[string]any{"config_version": 1},
		"app_version_id": version1,
		"secrets":        []any{map[string]any{"key": "DB_PASSWORD", "operation": "keep"}},
	}), http.StatusOK, "save config keeping the secret")
	second := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, second, http.StatusCreated, "second publish")
	if str(second.body, "state") != "succeeded" {
		t.Fatalf("repeat publish must update the existing Secret: %s", second.raw)
	}
	fake.mu.Lock()
	updated := fake.secretWrites
	fake.mu.Unlock()
	if updated == 0 {
		t.Fatal("repeat release must update the existing Secret")
	}
}
