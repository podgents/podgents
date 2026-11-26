package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// A run that posts its own message owns the reply: the tool's final output is a summary then, and
// reporting it must not append a second message to the topic.
func TestRunPostedMessageIsTheReply(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_agent_posted_reply")
	token, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 2)
	agentID := env.createRunAgent(token, workspaceID, machineID, "甲智能体")
	granted := env.request(http.MethodPut,
		"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", token,
		map[string]any{"permission_points": []string{string(v1.PermAppRelease), string(v1.PermTopicMessage)}})
	expectStatus(t, granted, http.StatusOK, "grant topic message")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "发布前检查", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "看下发布前还有什么风险", "mentions": []string{agentID},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create topic")
	topicID := str(topic.body, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim run")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	runToken := str(lease, "run_token")
	if runToken == "" {
		t.Fatal("lease must carry a run token")
	}

	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	posted := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", runToken,
		map[string]any{"body_format": "markdown", "body": "风险有三条：…"})
	expectStatus(t, posted, http.StatusOK, "post as the run")
	postedID := str(posted.body, "id")

	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 300,
		"reply": map[string]any{"body_format": "markdown", "body": "我已经把结论发在上面了。"},
	})
	expectStatus(t, result, http.StatusOK, "report result")
	if got := str(result.body, "result_message_id"); got != postedID {
		t.Fatalf("result_message_id = %q, want the posted message %q", got, postedID)
	}

	agentMessages := 0
	for _, item := range env.messages(token, workspaceID, topicID) {
		if str(item, "author_kind") == "agent" && str(item, "author_id") == agentID {
			agentMessages++
			if str(item, "body") != "风险有三条：…" {
				t.Fatalf("unexpected agent message body: %v", item["body"])
			}
		}
	}
	if agentMessages != 1 {
		t.Fatalf("agent messages = %d, want exactly the one the run posted", agentMessages)
	}

	// The run's own message is its reply: it must close the work item, or the agent can never
	// claim another message in this topic and the UI keeps showing a queued reply.
	workItems := env.workItems(token, workspaceID, topicID)
	if len(workItems) != 1 {
		t.Fatalf("work items = %d, want 1", len(workItems))
	}
	if state, outcome := str(workItems[0], "state"), str(workItems[0], "outcome"); state != "completed" || outcome != "replied" {
		t.Fatalf("work item state = %q outcome = %q, want completed/replied", state, outcome)
	}
	topicDetail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, token, nil)
	expectStatus(t, topicDetail, http.StatusOK, "read topic")
	if pending := num(topicDetail.body, "pending_work"); pending != 0 {
		t.Fatalf("pending_work = %v, want 0", pending)
	}
	for _, item := range env.messages(token, workspaceID, topicID) {
		if str(item, "author_kind") == "user" && str(item, "state") != "processed" {
			t.Fatalf("triggering message state = %q, want processed", str(item, "state"))
		}
	}

	detail := env.runDetail(token, workspaceID, runID)
	if str(detail, "result_outcome") != "replied" {
		t.Fatalf("result_outcome = %q, want replied", str(detail, "result_outcome"))
	}
}

// A run that posted nothing still publishes its final output, but an oversized body is replaced by
// a notice instead of pasting a stream dump into the topic.
func TestOversizedFallbackReplyIsNotPublished(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_agent_oversized_reply")
	token, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 2)
	agentID := env.createRunAgent(token, workspaceID, machineID, "甲智能体")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "长输出", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "跑一下", "mentions": []string{agentID},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create topic")
	topicID := str(topic.body, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim run")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	dump := strings.Repeat("tool call: read /tmp/file\n", 600)
	expectStatus(t, env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 300,
		"reply": map[string]any{"body_format": "markdown", "body": dump},
	}), http.StatusOK, "report oversized result")

	var published string
	for _, item := range env.messages(token, workspaceID, topicID) {
		if str(item, "author_kind") == "agent" && str(item, "author_id") == agentID {
			published = str(item, "body")
		}
	}
	if published == "" {
		t.Fatal("a run without its own message must still publish something")
	}
	if strings.Contains(published, "tool call") {
		t.Fatalf("raw stream output must not be published:\n%s", published)
	}
	if !strings.Contains(published, "没有原样发布") {
		t.Fatalf("published body should explain why it was not posted: %q", published)
	}
}
