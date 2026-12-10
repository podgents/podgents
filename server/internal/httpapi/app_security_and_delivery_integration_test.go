package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestCrossResourceSecretRefAndSyncIsolation(t *testing.T) {
	env := newAppEnv(t, "podgents_secret_scope_it")
	token, workspaceID, ownerID := env.bootstrap("secscope")
	devID := env.createEnvironment(token, workspaceID, "dev")
	prodID := env.createEnvironment(token, workspaceID, "prod")

	// Create a connection whose secret has purpose='connection.secret'.
	connRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/connections", token, map[string]any{
		"kind": "registry", "name": "reg-conn", "endpoint": "https://registry.example.dev",
		"config": map[string]any{"username": "bot"}, "secret": "registry-password-1",
	})
	expectStatus(t, connRes, http.StatusCreated, "create connection")
	connID := str(connRes.body, "id")
	var connSecretID string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT secret_id::text FROM connections WHERE workspace_id = $1 AND id = $2`,
		workspaceID, connID).Scan(&connSecretID); err != nil {
		t.Fatal(err)
	}

	appARes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name": "app-alpha", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/pay/alpha:latest"},
	})
	expectStatus(t, appARes, http.StatusCreated, "create app A")
	appAID := str(appARes.body, "id")

	appBRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name": "app-beta", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/pay/beta:latest"},
	})
	expectStatus(t, appBRes, http.StatusCreated, "create app B")
	appBID := str(appBRes.body, "id")

	seedVer := func(appID string) string {
		var id string
		if err := env.pool.QueryRow(context.Background(), `
			INSERT INTO app_versions (workspace_id, app_id, source, image_digest, image_ref, created_by)
			VALUES ($1, $2, 'image', $3, $4, $5) RETURNING id::text`,
			workspaceID, appID,
			"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"registry.example.dev/pay/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			ownerID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	verA := seedVer(appAID)
	verB := seedVer(appBID)

	devAPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appAID + "/environments/" + devID + "/config"
	prodAPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appAID + "/environments/" + prodID + "/config"
	devBPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appBID + "/environments/" + devID + "/config"

	// Save primary and component secrets in app A / dev.
	savedDevA := env.request(http.MethodPut, devAPath, token, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": verA,
		"secrets": []any{map[string]any{"key": "API_KEY", "operation": "set", "value": "alpha-dev-secret"}},
		"components": []any{map[string]any{
			"name": "worker", "workload_kind": "deployment", "service_port": 9000, "replicas": 1,
			"secret_ops": []any{map[string]any{"key": "WORKER_KEY", "operation": "set", "value": "worker-v1"}},
		}},
		"deploy_now": false,
	})
	expectStatus(t, savedDevA, http.StatusOK, "save app A dev secrets")
	devAPrimarySecretID := str(findSecret(t, savedDevA.body, "API_KEY"), "secret_id")

	// Cross-app secret_ref must be rejected.
	crossApp := env.request(http.MethodPut, devBPath, token, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": verB,
		"secrets":    []any{map[string]any{"key": "API_KEY", "operation": "set", "secret_ref": devAPrimarySecretID}},
		"deploy_now": false,
	})
	if crossApp.status == http.StatusOK {
		t.Fatalf("cross-app secret_ref must be rejected, got 200: %s", crossApp.raw)
	}

	// Cross-environment secret_ref must be rejected.
	crossEnv := env.request(http.MethodPut, prodAPath, token, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": verA,
		"secrets":    []any{map[string]any{"key": "API_KEY", "operation": "set", "secret_ref": devAPrimarySecretID}},
		"deploy_now": false,
	})
	if crossEnv.status == http.StatusOK {
		t.Fatalf("cross-environment secret_ref must be rejected, got 200: %s", crossEnv.raw)
	}

	// Non-app connection secret_ref must be rejected.
	crossPurpose := env.request(http.MethodPut, devBPath, token, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": verB,
		"secrets":    []any{map[string]any{"key": "STOLEN_REG", "operation": "set", "secret_ref": connSecretID}},
		"deploy_now": false,
	})
	if crossPurpose.status == http.StatusOK {
		t.Fatalf("connection secret_ref must be rejected, got 200: %s", crossPurpose.raw)
	}

	// Initialize app A / prod with matching component, then sync secrets from dev -> prod.
	expectStatus(t, env.request(http.MethodPut, prodAPath, token, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": verA,
		"components": []any{map[string]any{
			"name": "worker", "workload_kind": "deployment", "service_port": 9000, "replicas": 1,
		}},
		"deploy_now": false,
	}), http.StatusOK, "init app A prod")

	synced := env.request(http.MethodPost, prodAPath+"/sync", token, map[string]any{
		"source_environment_id":          devID,
		"source_config_version":          1,
		"expected_target_config_version": 1,
		"sections":                       []string{"secrets"},
		"dry_run":                        false,
	})
	expectStatus(t, synced, http.StatusOK, "sync secrets dev->prod")
	if int(synced.body["target_config_version"].(float64)) != 2 {
		t.Fatalf("target_config_version = %v, want 2", synced.body["target_config_version"])
	}
	syncedCfg, _ := synced.body["config"].(map[string]any)
	prodPrimarySecretID := str(findSecret(t, syncedCfg, "API_KEY"), "secret_id")
	if prodPrimarySecretID == "" || prodPrimarySecretID == devAPrimarySecretID {
		t.Fatalf("prod synced secret must be re-sealed with a distinct secret_id: dev=%s prod=%s", devAPrimarySecretID, prodPrimarySecretID)
	}

	// Rotate and clear component secret in dev; rotation must increment version to 2, clear must revoke DB row,
	// and clearing dev secrets must NEVER revoke prod's re-sealed secrets.
	comps, _ := savedDevA.body["components"].([]any)
	comp0, _ := comps[0].(map[string]any)
	comp0Secrets, _ := comp0["secrets"].([]any)
	if len(comp0Secrets) != 1 {
		t.Fatalf("expected 1 component secret in dev, got %v", comp0["secrets"])
	}
	workerSecretV1ID := str(comp0Secrets[0].(map[string]any), "secret_id")

	rotated := env.request(http.MethodPut, devAPath, token, map[string]any{
		"origin": map[string]any{"config_version": 1},
		"components": []any{map[string]any{
			"name": "worker", "workload_kind": "deployment", "service_port": 9000, "replicas": 1,
			"secrets":    comp0Secrets,
			"secret_ops": []any{map[string]any{"key": "WORKER_KEY", "operation": "set", "value": "worker-v2"}},
		}},
		"deploy_now": false,
	})
	expectStatus(t, rotated, http.StatusOK, "rotate component secret")
	rotComps, _ := rotated.body["components"].([]any)
	rotSecList, _ := rotComps[0].(map[string]any)["secrets"].([]any)
	rotSec0, _ := rotSecList[0].(map[string]any)
	if int(rotSec0["secret_version"].(float64)) != 2 {
		t.Fatalf("rotated component secret version = %v, want 2", rotSec0["secret_version"])
	}
	workerSecretV2ID := str(rotSec0, "secret_id")
	if workerSecretV2ID == workerSecretV1ID {
		t.Fatalf("rotated component secret must allocate a new secret_id")
	}

	// Clear both primary and component secrets in dev.
	clearedDev := env.request(http.MethodPut, devAPath, token, map[string]any{
		"origin":  map[string]any{"config_version": 2},
		"secrets": []any{map[string]any{"key": "API_KEY", "operation": "clear"}},
		"components": []any{map[string]any{
			"name": "worker", "workload_kind": "deployment", "service_port": 9000, "replicas": 1,
			"secrets":    rotSecList,
			"secret_ops": []any{map[string]any{"key": "WORKER_KEY", "operation": "clear"}},
		}},
		"deploy_now": false,
	})
	expectStatus(t, clearedDev, http.StatusOK, "clear dev primary and component secrets")

	var devWorkerCleared bool
	if err := env.pool.QueryRow(context.Background(), `
		SELECT cleared_at IS NOT NULL FROM secrets WHERE workspace_id = $1 AND id = $2`,
		workspaceID, workerSecretV2ID).Scan(&devWorkerCleared); err != nil {
		t.Fatal(err)
	}
	if !devWorkerCleared {
		t.Fatalf("cleared component secret row %s must be revoked in DB", workerSecretV2ID)
	}

	var prodPrimaryCleared bool
	if err := env.pool.QueryRow(context.Background(), `
		SELECT cleared_at IS NOT NULL FROM secrets WHERE workspace_id = $1 AND id = $2`,
		workspaceID, prodPrimarySecretID).Scan(&prodPrimaryCleared); err != nil {
		t.Fatal(err)
	}
	if prodPrimaryCleared {
		t.Fatalf("clearing dev secret must not revoke prod re-sealed secret %s", prodPrimarySecretID)
	}
	prodAfter := env.request(http.MethodGet, prodAPath, token, nil)
	expectStatus(t, prodAfter, http.StatusOK, "get prod config after dev clear")
	if strings.Contains(string(prodAfter.raw), `"unavailable_secret_keys":["`) {
		t.Fatalf("prod secrets must stay available after clearing dev: %s", prodAfter.raw)
	}
}

func TestConnectionRotationClearsOldSecretAndDeleteChecksReferences(t *testing.T) {
	env := newAppEnv(t, "podgents_conn_security_it")
	token, workspaceID, _ := env.bootstrap("connsec")
	devID := env.createEnvironment(token, workspaceID, "dev")

	// Create connection and rotate its secret.
	connRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/connections", token, map[string]any{
		"kind": "registry", "name": "ghcr-prod", "endpoint": "https://ghcr.io",
		"config": map[string]any{"username": "ci"}, "secret": "token-v1",
	})
	expectStatus(t, connRes, http.StatusCreated, "create registry connection")
	connID := str(connRes.body, "id")
	var oldSecretID string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT secret_id::text FROM connections WHERE workspace_id = $1 AND id = $2`,
		workspaceID, connID).Scan(&oldSecretID); err != nil {
		t.Fatal(err)
	}

	updRes := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/connections/"+connID, token, map[string]any{
		"secret_operation": "set", "secret": "token-v2",
	})
	expectStatus(t, updRes, http.StatusOK, "rotate connection secret")

	var oldCleared bool
	if err := env.pool.QueryRow(context.Background(), `
		SELECT cleared_at IS NOT NULL FROM secrets WHERE workspace_id = $1 AND id = $2`,
		workspaceID, oldSecretID).Scan(&oldCleared); err != nil {
		t.Fatal(err)
	}
	if !oldCleared {
		t.Fatalf("rotating connection secret must mark old secret %s cleared_at", oldSecretID)
	}

	// Reference connection from an app; deleting connection must fail with 409 connection_in_use.
	appRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name": "img-app", "source": "image", "service_port": 8080,
		"image": map[string]any{"connection_id": connID, "reference": "ghcr.io/acme/img-app:v1"},
	})
	expectStatus(t, appRes, http.StatusCreated, "create app referencing connection")
	appID := str(appRes.body, "id")

	delBlocked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/connections/"+connID, token, nil)
	expectStatus(t, delBlocked, http.StatusConflict, "delete referenced connection must fail with 409")
	if !strings.Contains(string(delBlocked.raw), "connection_in_use") {
		t.Fatalf("expected connection_in_use reason, got: %s", delBlocked.raw)
	}

	// Second connection referenced only by a component in app_env_configs must also block deletion.
	compConnRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/connections", token, map[string]any{
		"kind": "registry", "name": "ghcr-comp", "endpoint": "https://ghcr.io",
		"config": map[string]any{"username": "ci"}, "secret": "comp-token-v1",
	})
	expectStatus(t, compConnRes, http.StatusCreated, "create component connection")
	compConnID := str(compConnRes.body, "id")

	cfgRes := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments/"+devID+"/config", token, map[string]any{
		"origin": map[string]any{"config_version": 0},
		"components": []any{map[string]any{
			"name": "cache", "workload_kind": "deployment", "service_port": 6379, "replicas": 1,
			"image_ref": "ghcr.io/acme/redis:7", "registry_connection_id": compConnID,
		}},
		"deploy_now": false,
	})
	expectStatus(t, cfgRes, http.StatusOK, "save component referencing connection")

	delCompBlocked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/connections/"+compConnID, token, nil)
	expectStatus(t, delCompBlocked, http.StatusConflict, "delete component-referenced connection must fail with 409")
	if !strings.Contains(string(delCompBlocked.raw), "connection_in_use") {
		t.Fatalf("expected connection_in_use for component reference, got: %s", delCompBlocked.raw)
	}
}

func TestCancelledDeployDoesNotAdvanceOnBuildSuccess(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("cancel-guard")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c-cancel", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	machineID, machineToken := env.enrollMachine(workspaceID, token, "builder-cancel")

	expectStatus(t, env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/build-target", token, map[string]any{
		"strategy": "auto", "machine_ids": []string{machineID},
	}), http.StatusOK, "set build target")

	appRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name": "cancel-svc", "source": "git", "trunk_branch": "main", "service_port": 8080,
		"git": map[string]any{
			"repository": "https://github.com/acme/cancel-svc.git", "branch": "main",
			"dockerfile_path": "Dockerfile", "context_dir": ".",
			"image_repository": "registry.example.dev/acme/cancel-svc",
		},
	})
	expectStatus(t, appRes, http.StatusCreated, "create git app")
	appID := str(appRes.body, "id")

	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "replicas": 1,
	}), http.StatusOK, "save env config")

	depRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys", token, map[string]any{
		"environment_id": environmentID, "mode": "trunk",
	})
	expectStatus(t, depRes, http.StatusAccepted, "create deploy")
	deployID := str(depRes.body, "id")
	buildID := str(depRes.body, "build_id")

	// Claim build so it is running.
	claim := env.request(http.MethodPost, "/api/v1/machines/app-builds/claim", machineToken, map[string]any{})
	expectStatus(t, claim, http.StatusOK, "claim build")

	// Cancel the deploy while build is running.
	cancelled := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys/"+deployID+"/cancel", token, map[string]any{})
	expectStatus(t, cancelled, http.StatusOK, "cancel deploy")
	if str(cancelled.body, "state") != "cancelled" {
		t.Fatalf("cancelled deploy state = %q, want cancelled", str(cancelled.body, "state"))
	}

	// Even if a stale build result arrives as succeeded, deploy must remain cancelled and never trigger a release.
	_ = env.request(http.MethodPost, "/api/v1/machines/app-builds/"+buildID+"/result", machineToken, map[string]any{
		"state": "succeeded", "stage": "succeeded",
		"commit_sha":   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"image_digest": t14Digest1, "architecture": "amd64", "os": "linux",
	})

	after := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys/"+deployID, token, nil)
	expectStatus(t, after, http.StatusOK, "get deploy after build result")
	if str(after.body, "state") != "cancelled" || str(after.body, "release_id") != "" {
		t.Fatalf("cancelled deploy must not advance to deploying/release: %s", after.raw)
	}
	var releaseCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM releases WHERE workspace_id = $1 AND app_id = $2`,
		workspaceID, appID).Scan(&releaseCount); err != nil {
		t.Fatal(err)
	}
	if releaseCount != 0 {
		t.Fatalf("expected 0 releases for cancelled deploy, got %d", releaseCount)
	}
}

func TestPodLogsNon2xxDoesNotPanic(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("logs-non2xx")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "logs-c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "logs-err-app")
	version1 := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version1, "replicas": 1,
	}), http.StatusOK, "save config")
	released := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version1,
	})
	expectStatus(t, released, http.StatusCreated, "publish")
	podName := "podgents-app-" + shortAppID(appID) + "-0"

	// Force kube API to return 500 so ClusterClient.Stream returns (nil, 500, nil).
	fake.mu.Lock()
	fake.podLogStatus = http.StatusInternalServerError
	fake.mu.Unlock()

	snap := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments/"+environmentID+"/instances/"+podName+"/logs?cluster_id="+clusterID,
		token, nil)
	if snap.status == http.StatusOK {
		t.Fatalf("expected non-200 error for 500 kube log response, got 200: %s", snap.raw)
	}

	stream := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments/"+environmentID+"/instances/"+podName+"/logs?cluster_id="+clusterID+"&follow=true",
		token, nil)
	expectStatus(t, stream, http.StatusOK, "follow logs on 500 kube response")
	if !strings.Contains(string(stream.raw), "event: error") {
		t.Fatalf("expected SSE error event on 500 kube log response, got: %s", stream.raw)
	}
}
