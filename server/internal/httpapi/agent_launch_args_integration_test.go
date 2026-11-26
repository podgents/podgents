package httpapi_test

import (
	"net/http"
	"testing"
)

// TestAgentLaunchArgs verifies that custom agent launch args are saved with the config version,
// read back in order, replaced as a whole, and rejected when invalid.
func TestAgentLaunchArgs(t *testing.T) {
	env := newAppEnv(t, "podgents_launch_args_it")
	token, workspaceID, _ := env.bootstrap("启动参数空间")
	base := "/api/v1/workspaces/" + workspaceID
	machineID := seedAvatarMachine(t, env, workspaceID)

	args := []string{"--max-turns", "12", "--append-system-prompt=keep it short"}
	created := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name": "启动参数助手", "visibility": "private", "machine_id": machineID,
		"tool": "claude-code", "launch_args": args,
	})
	expectStatus(t, created, http.StatusCreated, "create agent with launch args")
	agentID := str(created.body, "id")
	if got := stringList(created.body, "launch_args"); !sameStrings(got, args) {
		t.Fatalf("created launch_args = %v, want %v", got, args)
	}

	// Readback preserves saved order and returns a list, not a joined string.
	fetched := env.request(http.MethodGet, base+"/agents/"+agentID, token, nil)
	expectStatus(t, fetched, http.StatusOK, "get agent")
	if got := stringList(fetched.body, "launch_args"); !sameStrings(got, args) {
		t.Fatalf("persisted launch_args = %v, want %v", got, args)
	}

	// Update replaces the full list; old arguments not in the new list are removed.
	updated := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID, token, map[string]any{
		"name": "启动参数助手", "visibility": "private", "machine_id": machineID,
		"tool": "claude-code", "launch_args": []string{"--verbose"},
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, updated, http.StatusOK, "replace launch args")
	if got := stringList(updated.body, "launch_args"); !sameStrings(got, []string{"--verbose"}) {
		t.Fatalf("updated launch_args = %v, want [--verbose]", got)
	}

	// Clearing returns an empty array, not a missing field, so the UI shows no args configured.
	cleared := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID, token, map[string]any{
		"name": "启动参数助手", "visibility": "private", "machine_id": machineID,
		"tool": "claude-code", "launch_args": []string{},
	}, map[string]string{"If-Match": "2"})
	expectStatus(t, cleared, http.StatusOK, "clear launch args")
	if got, ok := cleared.body["launch_args"].([]any); !ok || len(got) != 0 {
		t.Fatalf("cleared launch_args = %v, want empty list", cleared.body["launch_args"])
	}

	// Empty arguments and newlines are rejected without saving, and the field is named.
	for _, bad := range []any{
		[]string{"--flag", ""},
		[]string{"--flag\n--other"},
	} {
		resp := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID, token, map[string]any{
			"name": "启动参数助手", "visibility": "private", "machine_id": machineID,
			"tool": "claude-code", "launch_args": bad,
		}, map[string]string{"If-Match": "3"})
		expectStatus(t, resp, http.StatusBadRequest, "reject invalid launch args")
		envelope, _ := resp.body["error"].(map[string]any)
		details, _ := envelope["details"].(map[string]any)
		if details["field"] != "launch_args" {
			t.Fatalf("invalid launch args must name the field: %s", resp.raw)
		}
	}

	// Non-list values are rejected instead of being treated as one argument.
	typeMismatch := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID, token, map[string]any{
		"name": "启动参数助手", "visibility": "private", "machine_id": machineID,
		"tool": "claude-code", "launch_args": "--verbose",
	}, map[string]string{"If-Match": "3"})
	expectStatus(t, typeMismatch, http.StatusBadRequest, "reject non-list launch args")
	expectCode(t, typeMismatch, "invalid_argument", "reject non-list launch args")

	// Rejected writes leave the saved configuration unchanged.
	after := env.request(http.MethodGet, base+"/agents/"+agentID, token, nil)
	expectStatus(t, after, http.StatusOK, "get agent after rejection")
	if got, ok := after.body["launch_args"].([]any); !ok || len(got) != 0 {
		t.Fatalf("rejected writes must not change config: %v", after.body["launch_args"])
	}
}

func stringList(body map[string]any, key string) []string {
	values, _ := body[key].([]any)
	out := make([]string, 0, len(values))
	for _, value := range values {
		item, _ := value.(string)
		out = append(out, item)
	}
	return out
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}
