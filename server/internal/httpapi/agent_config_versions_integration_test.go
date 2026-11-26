package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// TestAgentConfigVersions covers Agent version history and restore.
//
// Expected behavior:
//   - Every save creates a version record with who changed what; the current version is identifiable.
//   - Restore appends a new version from a historical snapshot without deleting or rewriting history.
//   - Enabled/disabled state is not rolled back; secrets with unavailable ciphertext restore as "unconfigured" and are reported truthfully.
//   - Permission and concurrency preconditions match those for saving config.
func TestAgentConfigVersions(t *testing.T) {
	env := newAppEnv(t, "podgents_agent_versions_it")
	token, workspaceID, userID := env.bootstrap("版本记录空间")
	base := "/api/v1/workspaces/" + workspaceID
	machineID := seedAvatarMachine(t, env, workspaceID)

	created := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name": "版本助手", "visibility": "private", "machine_id": machineID, "tool": "claude-code",
		"model": "claude-sonnet-4-5", "role_prompt": "你是版本助手",
		"variables": []map[string]any{
			{"key": "GITLAB_TOKEN", "secret": true, "operation": "set", "value": "s3cret-value"},
			{"key": "PLAIN", "operation": "set", "value": "alpha"},
		},
	})
	expectStatus(t, created, http.StatusCreated, "create agent")
	agentID := str(created.body, "id")

	// Initial config: one record, marked current, with no reported changes.
	versions := listVersions(t, env, base, agentID, token)
	if len(versions) != 1 {
		t.Fatalf("versions after create = %d, want 1", len(versions))
	}
	if versions[0]["current"] != true {
		t.Fatalf("first version must be current: %v", versions[0])
	}
	if changes, _ := versions[0]["changes"].([]any); len(changes) != 0 {
		t.Fatalf("initial version must not report changes: %v", changes)
	}
	if versions[0]["created_by"] != userID {
		t.Fatalf("created_by = %v, want %v", versions[0]["created_by"], userID)
	}

	// Second save: change role prompt and remove secret variable, clearing its ciphertext; permissions are not part of config and remain unchanged.
	updated := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID, token, map[string]any{
		"name": "版本助手", "visibility": "private", "machine_id": machineID, "tool": "claude-code",
		"model": "claude-sonnet-4-5", "role_prompt": "你是新版版本助手",
		"variables": []map[string]any{
			{"key": "PLAIN", "operation": "set", "value": "alpha"},
		},
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, updated, http.StatusOK, "update agent")

	versions = listVersions(t, env, base, agentID, token)
	if len(versions) != 2 {
		t.Fatalf("versions after update = %d, want 2", len(versions))
	}
	if number(versions[0], "version") != 2 || versions[0]["current"] != true {
		t.Fatalf("newest version must be 2 and current: %v", versions[0])
	}
	if versions[1]["current"] != false {
		t.Fatalf("older version must not be current: %v", versions[1])
	}
	changes := changeKeys(t, versions[0])
	for _, want := range []string{"role_prompt", "variables"} {
		if !containsString(changes, want) {
			t.Fatalf("changes = %v, want %s", changes, want)
		}
	}
	if containsString(changes, "model") {
		t.Fatalf("model did not change but is reported: %v", changes)
	}

	// Restore first config: create version 3 and restore the historical role prompt and permission state.
	restored := env.requestWithHeaders(http.MethodPost, base+"/agents/"+agentID+"/versions/1/restore", token,
		nil, map[string]string{"If-Match": "2"})
	expectStatus(t, restored, http.StatusOK, "restore version")
	if number(restored.body, "config_version") != 3 {
		t.Fatalf("config_version after restore = %v, want 3", restored.body["config_version"])
	}
	if str(restored.body, "role_prompt") != "你是版本助手" {
		t.Fatalf("role_prompt not restored: %v", restored.body["role_prompt"])
	}
	if points, _ := restored.body["my_permission_points"].([]any); len(points) != 0 {
		t.Fatalf("restoring config must not grant permissions: %v", points)
	}
	// The second save cleared the ciphertext: restore does not fabricate it and reports the variable as unset.
	unrestored, _ := restored.body["unrestored_secrets"].([]any)
	if len(unrestored) != 1 || unrestored[0] != "GITLAB_TOKEN" {
		t.Fatalf("unrestored_secrets = %v, want [GITLAB_TOKEN]", unrestored)
	}
	secret := findVariable(t, restored.body, "GITLAB_TOKEN")
	if secret["configured"] != false {
		t.Fatalf("cleared secret must come back unconfigured: %v", secret)
	}
	plain := findVariable(t, restored.body, "PLAIN")
	if plain["configured"] != true {
		t.Fatalf("non-secret variable must be restored with its value: %v", plain)
	}

	// Restore also records a version with its source version; history remains intact.
	versions = listVersions(t, env, base, agentID, token)
	if len(versions) != 3 {
		t.Fatalf("versions after restore = %d, want 3", len(versions))
	}
	if number(versions[0], "restored_from") != 1 {
		t.Fatalf("restored_from = %v, want 1", versions[0]["restored_from"])
	}
	restoreChanges := changeKeys(t, versions[0])
	for _, want := range []string{"role_prompt", "variables"} {
		if !containsString(restoreChanges, want) {
			t.Fatalf("restore changes = %v, want %s", restoreChanges, want)
		}
	}

	// Restoring the current version is meaningless: reject it explicitly instead of doing nothing.
	current := env.requestWithHeaders(http.MethodPost, base+"/agents/"+agentID+"/versions/3/restore", token,
		nil, map[string]string{"If-Match": "3"})
	expectStatus(t, current, http.StatusBadRequest, "restore current version")
	expectCode(t, current, "invalid_argument", "restore current version")

	// Treat a missing version as not found.
	missing := env.requestWithHeaders(http.MethodPost, base+"/agents/"+agentID+"/versions/99/restore", token,
		nil, map[string]string{"If-Match": "3"})
	expectStatus(t, missing, http.StatusNotFound, "restore missing version")

	// Concurrency precondition matches save: a stale If-Match cannot be written after the version advances.
	stale := env.requestWithHeaders(http.MethodPost, base+"/agents/"+agentID+"/versions/2/restore", token,
		nil, map[string]string{"If-Match": "2"})
	expectStatus(t, stale, http.StatusPreconditionFailed, "restore with stale If-Match")
	expectCode(t, stale, "precondition_failed", "restore with stale If-Match")

	after := env.request(http.MethodGet, base+"/agents/"+agentID, token, nil)
	expectStatus(t, after, http.StatusOK, "get agent after rejected restore")
	if number(after.body, "config_version") != 3 {
		t.Fatalf("rejected restore must not change config: %v", after.body["config_version"])
	}
}

func listVersions(t *testing.T, env *t13Env, base, agentID, token string) []map[string]any {
	t.Helper()
	resp := env.request(http.MethodGet, base+"/agents/"+agentID+"/versions", token, nil)
	expectStatus(t, resp, http.StatusOK, "list agent versions")
	var items []map[string]any
	if err := json.Unmarshal(resp.raw, &items); err != nil {
		t.Fatalf("version list must be an array: %v (%s)", err, resp.raw)
	}
	return items
}

func number(body map[string]any, key string) int {
	value, _ := body[key].(float64)
	return int(value)
}

func changeKeys(t *testing.T, version map[string]any) []string {
	t.Helper()
	raw, ok := version["changes"].([]any)
	if !ok {
		t.Fatalf("changes must be a list: %v", version["changes"])
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		key, ok := item.(string)
		if !ok {
			t.Fatalf("change key must be a string: %v", item)
		}
		out = append(out, key)
	}
	return out
}

func findVariable(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	items, ok := body["variables"].([]any)
	if !ok {
		t.Fatalf("variables must be a list: %s", fmt.Sprint(body["variables"]))
	}
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if entry["key"] == key {
			return entry
		}
	}
	t.Fatalf("variable %s not found in %v", key, items)
	return nil
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
