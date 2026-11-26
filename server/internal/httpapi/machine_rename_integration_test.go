package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Tests machine rename: admin succeeds, list returns display name and hostname, and unauthorized, invalid, missing, and revoked cases fail.
func TestMachineRename(t *testing.T) {
	env := newT04Env(t)

	owner := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("owner268@example.dev", "correct horse battery", "Owner"))
	expectStatus(t, owner, http.StatusCreated, "register owner")
	token := str(owner.body, "token")

	workspace := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "机器改名空间"})
	expectStatus(t, workspace, http.StatusCreated, "create workspace")
	workspaceID := str(workspace.body, "id")

	connect := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens", token, nil)
	expectStatus(t, connect, http.StatusCreated, "create connect token")
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "build-01", "hostname": "build-01.lan",
		"os": "linux", "arch": "amd64", "daemon_version": "0.1.0", "capacity": 2,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID := str(enrolled.body, "machine_id")

	renamed := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, token,
		map[string]any{"name": "  构建机  "})
	expectStatus(t, renamed, http.StatusOK, "rename machine")
	if str(renamed.body, "machine_id") != machineID || str(renamed.body, "name") != "构建机" {
		t.Fatalf("rename response = %s", renamed.raw)
	}

	// The list shows the updated display name; the hostname remains the one reported at enrollment.
	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/machines", token, nil)
	expectStatus(t, listed, http.StatusOK, "list machines")
	var machines []map[string]any
	if err := json.Unmarshal(listed.raw, &machines); err != nil {
		t.Fatalf("decode machine list: %v (%s)", err, listed.raw)
	}
	if len(machines) != 1 {
		t.Fatalf("machine count = %d, want 1 (%s)", len(machines), listed.raw)
	}
	if got := str(machines[0], "name"); got != "构建机" {
		t.Fatalf("listed name = %q, want 构建机", got)
	}
	if got := str(machines[0], "hostname"); got != "build-01.lan" {
		t.Fatalf("listed hostname = %q, want build-01.lan", got)
	}

	// A blank name is rejected rather than resetting to the default.
	blank := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, token,
		map[string]any{"name": "   "})
	expectStatus(t, blank, http.StatusBadRequest, "rename with blank name")
	expectCode(t, blank, "invalid_argument", "rename with blank name")

	// Reject overly long names; enrollment and display names are limited to 120 characters.
	tooLong := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, token,
		map[string]any{"name": strings.Repeat("名", 121)})
	expectStatus(t, tooLong, http.StatusBadRequest, "rename too long")
	expectCode(t, tooLong, "invalid_argument", "rename too long")

	// Missing machines and unauthorized access return 404/403 without leaking records from other workspaces.
	missing := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/machines/11111111-1111-4111-8111-111111111111", token,
		map[string]any{"name": "x"})
	expectStatus(t, missing, http.StatusNotFound, "rename missing machine")

	outsider := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("outsider268@example.dev", "correct horse battery", "Outsider"))
	expectStatus(t, outsider, http.StatusCreated, "register outsider")
	outsiderToken := str(outsider.body, "token")
	forbidden := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, outsiderToken,
		map[string]any{"name": "x"})
	expectCode(t, forbidden, "workspace_scope_mismatch", "outsider cannot rename")

	// A revoked enrollment is a historical record and no longer accepts renames.
	revoked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, token, nil)
	expectStatus(t, revoked, http.StatusOK, "revoke machine")
	afterRevoke := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, token,
		map[string]any{"name": "x"})
	expectStatus(t, afterRevoke, http.StatusConflict, "rename revoked machine")
	expectCode(t, afterRevoke, "conflict", "rename revoked machine")
}
