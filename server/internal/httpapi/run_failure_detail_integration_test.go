package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

// TestFailureReasonAndDetailRoundTrip checks that the daemon's stable failure reason
// and redacted detail are persisted and readable from run detail; non-retryable
// deterministic failures produce only one attempt regardless of the retry limit.
func TestFailureReasonAndDetailRoundTrip(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin22@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "路径过长", "请执行发布")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim for path failure")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	detail := "start pi: workdir_too_long: working directory /Users/x/deep/path encodes to a 320-byte Pi session directory name"
	failed := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "failed",
		"duration_ms": 12,
		"failure": map[string]any{
			"stage": "spawn", "reason": "workdir_too_long", "retryable": false,
			"detail": detail,
		},
	})
	expectStatus(t, failed, http.StatusOK, "report failed result")

	run := env.runDetail(linToken, workspaceID, runID)
	if str(run, "state") != "failed" {
		t.Fatalf("run state = %s, want failed (%s)", str(run, "state"), mustJSON(run))
	}
	if str(run, "failure_stage") != "spawn" {
		t.Fatalf("failure_stage = %q, want spawn", str(run, "failure_stage"))
	}
	if str(run, "failure_reason") != "workdir_too_long" {
		t.Fatalf("failure_reason = %q, want workdir_too_long (%s)", str(run, "failure_reason"), mustJSON(run))
	}
	if !strings.Contains(str(run, "failure_detail"), "320-byte") {
		t.Fatalf("failure_detail must be exposed to the client: %s", mustJSON(run))
	}
	if run["retryable"] != false {
		t.Fatalf("deterministic failure must not be retryable: %s", mustJSON(run))
	}
	if count, _ := run["attempt_count"].(float64); count != 1 {
		t.Fatalf("attempt_count = %v, want 1 (no meaningless retry)", run["attempt_count"])
	}
	attempts, _ := run["attempts"].([]any)
	if len(attempts) != 1 {
		t.Fatalf("attempts = %d, want 1", len(attempts))
	}
	attempt, _ := attempts[0].(map[string]any)
	if str(attempt, "failure_reason") != "workdir_too_long" || !strings.Contains(str(attempt, "failure_detail"), "320-byte") {
		t.Fatalf("attempt must carry the same reason/detail: %s", mustJSON(attempt))
	}
	if str(attempt, "continue_key") != "" {
		t.Fatalf("deterministic failure must not offer a continue entry: %s", mustJSON(attempt))
	}
}
