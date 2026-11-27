package main

import (
	"net/http"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestOpsAssignmentSetKeepsUnchangedFields(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/ops/assignments" {
			return http.StatusOK, nil, `[{"id":"as-1","object_kind":"machine","object_id":"m-1","agent_id":"a-1","autonomy_mode":"observe","alert_severities":["info"],"cooldown_seconds":900,"notify_on_action":false,"note":"runbook"}]`
		}
		return http.StatusOK, nil, `{"id":"as-1"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{
		"ops", "assignment", "set",
		"--object-kind", "machine",
		"--object-id", "m-1",
		"--agent", "a-1",
		"--cooldown", "300",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("assignment set exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPut || req.Path != "/api/v1/workspaces/ws-1/ops/assignments" {
		t.Fatalf("unexpected assignment set: %s %s", req.Method, req.Path)
	}
	if req.Body["autonomy_mode"] != "observe" || req.Body["notify_on_action"] != false || req.Body["note"] != "runbook" {
		t.Fatalf("unchanged assignment fields must be preserved, got %#v", req.Body)
	}
	severities, ok := req.Body["alert_severities"].([]any)
	if !ok || len(severities) != 1 || severities[0] != "info" {
		t.Fatalf("alert_severities must be preserved, got %#v", req.Body["alert_severities"])
	}
	if req.Body["cooldown_seconds"] != float64(300) {
		t.Fatalf("cooldown_seconds must reflect the flag, got %#v", req.Body["cooldown_seconds"])
	}
}
