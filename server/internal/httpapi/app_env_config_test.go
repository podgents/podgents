package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestAppEnvConfigSyncAndHistory(t *testing.T) {
	env := newAppEnv(t, "podgents_app_config_it")
	ownerToken, workspaceID, ownerID := env.bootstrap("appcfg")
	devID := env.createEnvironment(ownerToken, workspaceID, "dev")
	prodID := env.createEnvironment(ownerToken, workspaceID, "prod")

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", ownerToken, map[string]any{
		"name": "cfg-app", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/pay/cfg-app:latest"},
	})
	expectStatus(t, created, http.StatusCreated, "create app")
	appID := str(created.body, "id")

	var versionID string
	if err := env.pool.QueryRow(context.Background(), `
		INSERT INTO app_versions (workspace_id, app_id, source, image_digest, image_ref, created_by)
		VALUES ($1, $2, 'image', $3, $4, $5) RETURNING id::text`,
		workspaceID, appID, "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"registry.example.dev/pay/cfg-app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ownerID).Scan(&versionID); err != nil {
		t.Fatal(err)
	}

	devPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/environments/" + devID + "/config"
	prodPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/environments/" + prodID + "/config"

	dev1 := env.request(http.MethodPut, devPath, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": versionID,
		"service_port": 8080, "replicas": 2,
		"env": []any{
			map[string]any{"key": "LOG_LEVEL", "value_operation": "set", "value": "debug"},
			map[string]any{"key": "SHARED", "value_operation": "set", "value": "dev"},
		},
		"secrets": []any{
			map[string]any{"key": "TOKEN", "operation": "set", "value": "dev-secret"},
		},
		"deploy_now": false,
	})
	expectStatus(t, dev1, http.StatusOK, "dev config v1")
	summary, _ := dev1.body["change_summary"].(map[string]any)
	if summary == nil || summary["initial"] != true {
		t.Fatalf("initial change summary = %v", dev1.body["change_summary"])
	}
	if strings.Contains(string(dev1.raw), "dev-secret") {
		t.Fatalf("secret plaintext leaked: %s", dev1.raw)
	}

	dev2 := env.request(http.MethodPut, devPath, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 1},
		"env": []any{
			map[string]any{"key": "LOG_LEVEL", "value_operation": "set", "value": "info"},
			map[string]any{"key": "NEW_FLAG", "value_operation": "set", "value": "1"},
			map[string]any{"key": "SHARED", "value_operation": "clear"},
		},
		"secrets": []any{
			map[string]any{"key": "TOKEN", "operation": "set", "value": "dev-secret-2"},
		},
		"deploy_now": false,
	})
	expectStatus(t, dev2, http.StatusOK, "dev config v2")

	history := env.request(http.MethodGet, devPath+"/versions", ownerToken, nil)
	expectStatus(t, history, http.StatusOK, "config history")
	if !strings.Contains(string(history.raw), `"initial"`) && !strings.Contains(string(history.raw), `"config_version"`) {
		t.Fatalf("history missing metadata: %s", history.raw)
	}

	diff := env.request(http.MethodGet, devPath+"/diff?from=1&to=2", ownerToken, nil)
	expectStatus(t, diff, http.StatusOK, "config diff")
	if !strings.Contains(string(diff.raw), "NEW_FLAG") || !strings.Contains(string(diff.raw), "SHARED") {
		t.Fatalf("diff must list variable changes: %s", diff.raw)
	}

	variables := env.request(http.MethodGet, devPath+"/variables/LOG_LEVEL/history", ownerToken, nil)
	expectStatus(t, variables, http.StatusOK, "variable history")
	if !strings.Contains(string(variables.raw), "debug") || !strings.Contains(string(variables.raw), "info") {
		t.Fatalf("variable history = %s", variables.raw)
	}

	keys := env.request(http.MethodGet, devPath+"/keys", ownerToken, nil)
	expectStatus(t, keys, http.StatusOK, "config keys")
	if !strings.Contains(string(keys.raw), "SHARED") || !strings.Contains(string(keys.raw), "TOKEN") {
		t.Fatalf("config keys must include removed keys: %s", keys.raw)
	}

	secrets := env.request(http.MethodGet, devPath+"/secrets/TOKEN/history", ownerToken, nil)
	expectStatus(t, secrets, http.StatusOK, "secret history")
	if strings.Contains(string(secrets.raw), "dev-secret") {
		t.Fatalf("secret history leaked plaintext: %s", secrets.raw)
	}
	if !strings.Contains(string(secrets.raw), `"operation":"rotate"`) && !strings.Contains(string(secrets.raw), `"operation": "rotate"`) {
		t.Fatalf("secret history must show rotation: %s", secrets.raw)
	}

	prod1 := env.request(http.MethodPut, prodPath, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": versionID,
		"env":        []any{map[string]any{"key": "PROD_ONLY", "value_operation": "set", "value": "1"}},
		"deploy_now": false,
	})
	expectStatus(t, prod1, http.StatusOK, "prod config v1")

	environments := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments", ownerToken, nil)
	expectStatus(t, environments, http.StatusOK, "list app environments")
	if !strings.Contains(string(environments.raw), devID) || !strings.Contains(string(environments.raw), prodID) {
		t.Fatalf("environment summary = %s", environments.raw)
	}

	preview := env.request(http.MethodPost, prodPath+"/sync", ownerToken, map[string]any{
		"source_environment_id": devID, "source_config_version": 2,
		"expected_target_config_version": 1, "sections": []string{"runtime", "env"}, "dry_run": true,
	})
	expectStatus(t, preview, http.StatusOK, "sync preview")
	if preview.body["changed"] != true {
		t.Fatalf("sync preview = %s", preview.raw)
	}
	if !strings.Contains(string(preview.raw), "NEW_FLAG") || !strings.Contains(string(preview.raw), "PROD_ONLY") {
		t.Fatalf("sync preview diff = %s", preview.raw)
	}
	if !strings.Contains(string(preview.raw), "target_config_pending") {
		t.Fatalf("sync preview must warn about the pending target config: %s", preview.raw)
	}

	applied := env.request(http.MethodPost, prodPath+"/sync", ownerToken, map[string]any{
		"source_environment_id": devID, "source_config_version": 2,
		"expected_target_config_version": 1, "sections": []string{"runtime", "env"}, "dry_run": false,
	})
	expectStatus(t, applied, http.StatusOK, "sync apply")
	appliedConfig, _ := applied.body["config"].(map[string]any)
	if appliedConfig == nil || int(appliedConfig["config_version"].(float64)) != 2 {
		t.Fatalf("sync result = %s", applied.raw)
	}
	envMap, _ := appliedConfig["env"].(map[string]any)
	if envMap["LOG_LEVEL"] != "info" || envMap["NEW_FLAG"] != "1" {
		t.Fatalf("synced env = %v", appliedConfig["env"])
	}
	if _, exists := envMap["PROD_ONLY"]; exists {
		t.Fatalf("variable sync must replace the target set: %v", appliedConfig["env"])
	}
	if strings.Contains(string(applied.raw), "dev-secret") {
		t.Fatalf("sync leaked secret plaintext: %s", applied.raw)
	}

	secretPreview := env.request(http.MethodPost, prodPath+"/sync", ownerToken, map[string]any{
		"source_environment_id": devID, "source_config_version": 2,
		"expected_target_config_version": 2, "sections": []string{"secrets"}, "dry_run": true,
	})
	expectStatus(t, secretPreview, http.StatusOK, "secret sync preview")
	if strings.Contains(string(secretPreview.raw), "dev-secret") {
		t.Fatalf("secret preview leaked plaintext: %s", secretPreview.raw)
	}

	secretApplied := env.request(http.MethodPost, prodPath+"/sync", ownerToken, map[string]any{
		"source_environment_id": devID, "source_config_version": 2,
		"expected_target_config_version": 2, "sections": []string{"secrets"}, "dry_run": false,
	})
	expectStatus(t, secretApplied, http.StatusOK, "secret sync apply")
	secretConfig, _ := secretApplied.body["config"].(map[string]any)
	if secretConfig == nil || findSecretOptional(secretConfig, "TOKEN") == nil {
		t.Fatalf("secret sync result = %s", secretApplied.raw)
	}

	// Source remains untouched and syncing a config version never creates a release.
	devAfter := env.request(http.MethodGet, devPath, ownerToken, nil)
	expectStatus(t, devAfter, http.StatusOK, "source config after sync")
	if int(devAfter.body["config_version"].(float64)) != 2 {
		t.Fatalf("source config changed during sync: %s", devAfter.raw)
	}
	var releases int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM releases WHERE workspace_id = $1 AND app_id = $2`,
		workspaceID, appID).Scan(&releases); err != nil {
		t.Fatal(err)
	}
	if releases != 0 {
		t.Fatalf("sync must not create releases, got %d", releases)
	}
}

func TestAppEnvConfigConcurrentSave(t *testing.T) {
	env := newAppEnv(t, "podgents_app_config_race")
	ownerToken, workspaceID, ownerID := env.bootstrap("appcfgrace")
	environmentID := env.createEnvironment(ownerToken, workspaceID, "dev")
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", ownerToken, map[string]any{
		"name": "race-app", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/pay/race-app:latest"},
	})
	expectStatus(t, created, http.StatusCreated, "create race app")
	appID := str(created.body, "id")
	var versionID string
	if err := env.pool.QueryRow(context.Background(), `
		INSERT INTO app_versions (workspace_id, app_id, source, image_digest, image_ref, created_by)
		VALUES ($1, $2, 'image', $3, $4, $5) RETURNING id::text`,
		workspaceID, appID, "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		"registry.example.dev/pay/race-app@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		ownerID).Scan(&versionID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/environments/" + environmentID + "/config"
	type result struct{ status int }
	results := make(chan result, 5)
	for index := 0; index < 5; index++ {
		go func(index int) {
			response := env.request(http.MethodPut, path, ownerToken, map[string]any{
				"origin": map[string]any{"config_version": 0}, "app_version_id": versionID,
				"replicas": index + 1, "deploy_now": false,
			})
			results <- result{status: response.status}
		}(index)
	}
	ok, precondition := 0, 0
	for index := 0; index < 5; index++ {
		switch (<-results).status {
		case http.StatusOK:
			ok++
		case http.StatusPreconditionFailed:
			precondition++
		default:
			t.Fatalf("unexpected concurrent save status")
		}
	}
	if ok != 1 || precondition != 4 {
		t.Fatalf("concurrent save results: ok=%d precondition=%d", ok, precondition)
	}
	latest := env.request(http.MethodGet, path, ownerToken, nil)
	expectStatus(t, latest, http.StatusOK, "latest after concurrent save")
	if int(latest.body["config_version"].(float64)) != 1 {
		t.Fatalf("concurrent save created extra versions: %s", latest.raw)
	}
}

func TestAppEnvConfigUnavailableSecret(t *testing.T) {
	env := newAppEnv(t, "podgents_app_config_secret")
	ownerToken, workspaceID, ownerID := env.bootstrap("appcfgsecret")
	environmentID := env.createEnvironment(ownerToken, workspaceID, "dev")
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", ownerToken, map[string]any{
		"name": "secret-app", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/pay/secret-app:latest"},
	})
	expectStatus(t, created, http.StatusCreated, "create secret app")
	appID := str(created.body, "id")
	var versionID string
	if err := env.pool.QueryRow(context.Background(), `
		INSERT INTO app_versions (workspace_id, app_id, source, image_digest, image_ref, created_by)
		VALUES ($1, $2, 'image', $3, $4, $5) RETURNING id::text`,
		workspaceID, appID, "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		"registry.example.dev/pay/secret-app@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		ownerID).Scan(&versionID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/environments/" + environmentID + "/config"
	first := env.request(http.MethodPut, path, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": versionID,
		"secrets":    []any{map[string]any{"key": "TOKEN", "operation": "set", "value": "secret-v1"}},
		"deploy_now": false,
	})
	expectStatus(t, first, http.StatusOK, "save secret v1")
	ref := findSecret(t, first.body, "TOKEN")
	secretID := str(ref, "secret_id")

	cleared := env.request(http.MethodPut, path, ownerToken, map[string]any{
		"origin":     map[string]any{"config_version": 1},
		"secrets":    []any{map[string]any{"key": "TOKEN", "operation": "clear"}},
		"deploy_now": false,
	})
	expectStatus(t, cleared, http.StatusOK, "clear secret")

	old := env.request(http.MethodGet, path+"/versions/1", ownerToken, nil)
	expectStatus(t, old, http.StatusOK, "read historical config")
	if !strings.Contains(string(old.raw), `"unavailable_secret_keys":["TOKEN"]`) && !strings.Contains(string(old.raw), "TOKEN") {
		t.Fatalf("historical config must report the unavailable secret: %s", old.raw)
	}
	if !strings.Contains(string(old.raw), "unavailable_secret_keys") {
		t.Fatalf("historical config missing unavailable_secret_keys: %s", old.raw)
	}

	restore := env.request(http.MethodPut, path, ownerToken, map[string]any{
		"origin":     map[string]any{"config_version": 2},
		"secrets":    []any{map[string]any{"key": "TOKEN", "operation": "set", "secret_ref": secretID}},
		"deploy_now": false,
	})
	if restore.status == http.StatusOK || !strings.Contains(string(restore.raw), "secret_ref_unavailable") {
		t.Fatalf("cleared secret ref must be rejected on restore: %s", restore.raw)
	}
}
