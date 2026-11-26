package httpapi_test

import (
	"context"
	"net/http"
	"testing"
)

// TestRetryAfterFailureKeepsTheAgentsOwnReply covers the natural "failed, retried, succeeded"
// path: the failure notice is authored by the Agent but is not its reply, so the successful
// attempt still stores and links its own answer instead of pointing at the failure.
func TestRetryAfterFailureKeepsTheAgentsOwnReply(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("retry-flow@example.dev", "重试")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "重试空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "回答助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "失败后重试", "请给出结论")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "first claim")
	runID, firstAttempt := str(lease, "run_id"), str(lease, "attempt_id")
	expectStatus(t, env.startRun(machineToken, runID, firstAttempt, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	}), http.StatusOK, "start first attempt")
	failed := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": firstAttempt, "daemon_instance": "daemon-test-1", "state": "failed",
		"failure": map[string]any{"stage": "tool", "code": "tool_exited", "retryable": false},
	})
	expectStatus(t, failed, http.StatusOK, "report failure")

	// The control plane announces the failure as the Agent's own message.
	if err := env.topics.PostRunFailureNoticeByRunID(context.Background(), workspaceID, runID); err != nil {
		t.Fatalf("post failure notice: %v", err)
	}
	failureMessageID := ""
	for _, message := range env.messages(linToken, workspaceID, topicID) {
		meta, _ := message["meta"].(map[string]any)
		if meta["type"] != "run_failed" || meta["run_id"] != runID {
			continue
		}
		if str(message, "author_kind") != "agent" || str(message, "author_id") != agentID {
			t.Fatalf("failure message must be authored by the Agent: %s", mustJSON(message))
		}
		failureMessageID = str(message, "id")
	}
	if failureMessageID == "" {
		t.Fatal("failure message missing from the topic")
	}

	retried := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/retry", linToken, nil)
	expectStatus(t, retried, http.StatusOK, "retry the failed run")

	second := leaseOf(t, env.claim(machineToken), "claim retried run")
	if str(second, "run_id") != runID {
		t.Fatalf("retry must reuse the same run, got %s", mustJSON(second))
	}
	secondAttempt := str(second, "attempt_id")
	if secondAttempt == firstAttempt {
		t.Fatal("retry must create a new attempt")
	}
	expectStatus(t, env.startRun(machineToken, runID, secondAttempt, map[string]any{
		"session_reuse": "new", "dir_reuse": "recreated", "dir_ref": dirRef(workspaceID, topicID, agentID),
		"context_gap": "previous attempt failed before it could record its context",
	}), http.StatusOK, "start second attempt")
	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": secondAttempt, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied",
		"reply":   map[string]any{"body_format": "markdown", "body": "重试后的结论"},
	})
	expectStatus(t, result, http.StatusOK, "report success")

	resultMessageID := str(result.body, "result_message_id")
	if resultMessageID == "" || resultMessageID == failureMessageID {
		t.Fatalf("successful reply must be its own message, got %q (failure %q)", resultMessageID, failureMessageID)
	}
	replyStored := false
	for _, message := range env.messages(linToken, workspaceID, topicID) {
		if str(message, "id") == resultMessageID && str(message, "body") == "重试后的结论" {
			replyStored = true
		}
	}
	if !replyStored {
		t.Fatalf("reply body was not stored with the run result: %s",
			mustJSON(env.messages(linToken, workspaceID, topicID)))
	}
	detail := env.runDetail(linToken, workspaceID, runID)
	if str(detail, "state") != "succeeded" || str(detail, "result_outcome") != "replied" {
		t.Fatalf("run must end succeeded with a reply: %s", mustJSON(detail))
	}
}
