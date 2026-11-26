package httpapi_test

import (
	"context"
	"net/http"
	"testing"
)

func TestCancelFreeDiscussion(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_free_discussion_it")
	token, _ := env.registerUser("free-discussion@example.dev", "Chen Peng")
	ws := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "话题体验"})
	expectStatus(t, ws, http.StatusCreated, "create workspace")
	workspaceID := str(ws.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 1)
	agentID := env.createRunAgent(token, workspaceID, machineID, "pi")
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "自由讨论", "mode": "free", "visibility": "public",
		"participants":  []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{"body_format": "markdown", "body": "请开始检查", "mentions": []string{agentID}},
	})
	expectStatus(t, created, http.StatusCreated, "create free discussion")
	topicID := str(created.body, "id")
	lease := leaseOf(t, env.claim(machineToken), "claim free discussion")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	expectStatus(t, env.startRun(machineToken, runID, attemptID, map[string]any{"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID)}), http.StatusOK, "start")
	env.postMention(token, workspaceID, topicID, agentID, "还有一个明确请求")
	// Other topics are outside the cancellation scope.
	other := env.createMentionTopic(token, workspaceID, agentID, "另一个话题", "不要取消")
	otherID := str(other, "id")
	path := "/api/v1/workspaces/" + workspaceID + "/topics/" + topicID + "/cancel"
	expectStatus(t, env.request(http.MethodPost, path, token, nil), http.StatusOK, "cancel all")
	detail := env.runDetail(token, workspaceID, runID)
	if str(detail, "cancel_requested_at") == "" || str(detail, "state") != "running" {
		t.Fatalf("live run must have a request, not a fake terminal: %s", mustJSON(detail))
	}
	var pending int
	if err := env.pool.QueryRow(context.Background(), "SELECT count(*) FROM topic_work_items WHERE topic_id = $1 AND state = 'pending'", topicID).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("explicit pending work was not cancelled: %d", pending)
	}
	expectStatus(t, env.request(http.MethodPost, path, token, nil), http.StatusOK, "idempotent cancel")
	control := env.request(http.MethodGet, "/api/v1/machines/runs/"+runID+"/control?attempt_id="+attemptID, machineToken, nil)
	expectStatus(t, control, http.StatusOK, "control")
	if control.body["cancel_requested"] != true {
		t.Fatalf("control: %s", mustJSON(control.body))
	}
	cancelled := env.reportResult(machineToken, runID, map[string]any{"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "cancelled", "duration_ms": 2500, "result_key": "free-discussion-cancel"})
	expectStatus(t, cancelled, http.StatusOK, "execution acknowledges cancellation")
	if str(env.runDetail(token, workspaceID, runID), "state") != "cancelled" {
		t.Fatal("run did not settle")
	}
	// Neither a new run nor another automatic response may be created in this topic.
	next := leaseOf(t, env.claim(machineToken), "other topic still runs")
	if str(next, "topic_id") != otherID {
		t.Fatalf("cancel leaked or restarted: %s", mustJSON(next))
	}
	if err := env.pool.QueryRow(context.Background(), "SELECT count(*) FROM topic_work_items WHERE topic_id = $1 AND state = 'pending'", topicID).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("cancelled work restarted: %d", pending)
	}
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+otherID+"/cancel", token, nil), http.StatusBadRequest, "directed mode has no cancel-all")
	// Public visibility does not grant a non-participant the right to stop work.
	outsider, _ := env.registerUser("free-discussion-viewer@example.dev", "Observer")
	env.invite(token, workspaceID, "free-discussion-viewer@example.dev", "member", outsider)
	expectStatus(t, env.request(http.MethodPost, path, outsider, nil), http.StatusForbidden, "non-participant")
	topic := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, token, nil)
	expectStatus(t, topic, http.StatusOK, "topic remains")
	if str(topic.body, "status") == "cancelled" {
		t.Fatal("cancelling work must not cancel the topic")
	}
	// Pending-only discussions cancel without needing a run; a later explicit
	// user message starts fresh work rather than reviving the cancelled item.
	pendingTopic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "尚未开始", "mode": "free", "visibility": "private",
		"participants":  []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{"body_format": "markdown", "body": "先排队", "mentions": []string{agentID}},
	})
	expectStatus(t, pendingTopic, http.StatusCreated, "pending-only topic")
	pendingID := str(pendingTopic.body, "id")
	pendingPath := "/api/v1/workspaces/" + workspaceID + "/topics/" + pendingID + "/cancel"
	expectStatus(t, env.request(http.MethodPost, pendingPath, outsider, nil), http.StatusNotFound, "private topic hidden")
	expectStatus(t, env.request(http.MethodPost, pendingPath, token, nil), http.StatusOK, "pending-only cancellation")
	expectStatus(t, env.request(http.MethodPost, pendingPath, token, nil), http.StatusOK, "pending-only retry")
	env.postMention(token, workspaceID, pendingID, agentID, "这是取消后新发的请求")
	if err := env.pool.QueryRow(context.Background(), "SELECT count(*) FROM topic_work_items WHERE topic_id = $1 AND state = 'pending'", pendingID).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 1 {
		t.Fatalf("new request must remain pending: %d", pending)
	}
}
