package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

func TestWithdrawInteractionReply(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_withdraw_interaction")
	token, userID := env.registerUser("owner@example.dev", "Owner")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Replies"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	ws := str(created.body, "id")
	machineID, _ := env.enrollMachine(token, ws, 1)
	agentID := env.createRunAgent(token, ws, machineID, "Agent")
	grant := env.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/permissions", token,
		map[string]any{"permission_points": []string{string(v1.PermTopicMessage)}})
	expectStatus(t, grant, http.StatusOK, "grant topic messages")
	id := str(env.createMentionTopic(token, ws, agentID, "Review", "Check status"), "id")
	question, err := env.topics.PostMessage(t.Context(), ws, id, topic.AgentActor(agentID, userID), topic.MessageInput{
		Body: "Proceed?", Blocks: []topic.MessageBlock{{"id": "check", "type": "confirm", "title": "Proceed"}},
	}, topic.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	messages := "/api/v1/workspaces/" + ws + "/topics/" + id + "/messages/"
	submit := func() response {
		return env.requestWithHeaders(http.MethodPost, messages+question.ID+"/interactions/check/submit", token,
			map[string]any{"payload": map[string]any{"decision": "confirmed", "note": "private explanation"}},
			map[string]string{"Idempotency-Key": "confirm-reply"})
	}
	posted := submit()
	expectStatus(t, posted, http.StatusOK, "submit interaction")
	reply := str(posted.body["reply_message"].(map[string]any), "id")
	expectStatus(t, env.request(http.MethodPost, messages+reply+"/withdraw", token, nil), http.StatusOK, "withdraw reply")
	expectStatus(t, submit(), http.StatusNotFound, "replay hidden reply")
	source := env.request(http.MethodGet, messages+question.ID, token, nil)
	expectStatus(t, source, http.StatusOK, "source message")
	if strings.Contains(string(source.raw), "private explanation") {
		t.Fatal("source leaked withdrawn reply")
	}
}

func TestQueuedMessageInputsWithdrawAndInterrupt(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_queued_msg_ctrl_it")
	ownerToken, _ := env.registerUser("owner@example.dev", "Owner")
	createdWS := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "QueueWS"})
	expectStatus(t, createdWS, http.StatusCreated, "create workspace")
	workspaceID := str(createdWS.body, "id")

	otherToken, _ := env.registerUser("member@example.dev", "Member")
	inv := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken, map[string]any{
		"email": "member@example.dev", "role": "member",
	})
	expectStatus(t, inv, http.StatusCreated, "invite member")
	accept := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", otherToken, map[string]any{
		"token": str(inv.body, "token"),
	})
	expectStatus(t, accept, http.StatusCreated, "accept invitation")

	// Enroll a machine with a non-appendable tool (cursor).
	connect := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens", ownerToken, nil)
	expectStatus(t, connect, http.StatusCreated, "create connect token")
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "mac-cursor", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0", "capacity": 2,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID, machineToken := str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
	yes := true
	heartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 2,
		"tools": []map[string]any{{
			"tool": "cursor", "installed": true, "version": "1.0.0",
			"authenticated": yes, "version_supported": yes,
			"capabilities": []map[string]any{
				{"name": "append_input", "status": "unsupported"},
				{"name": "resume_session", "status": "supported"},
				{"name": "tool_events", "status": "supported"},
				{"name": "usage_report", "status": "supported"},
				{"name": "model_select", "status": "supported"},
				{"name": "mcp", "status": "supported"},
				{"name": "skills", "status": "unsupported"},
			},
		}},
	})
	expectStatus(t, heartbeat, http.StatusOK, "heartbeat")

	body := agentBody(machineID, "CursorBot", "public", "cursor")
	body["role_prompt"] = "Handle topic messages."
	createdAgent := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", ownerToken, body)
	expectStatus(t, createdAgent, http.StatusCreated, "create cursor agent")
	agentID := str(createdAgent.body, "id")

	topicBody := env.createMentionTopic(ownerToken, workspaceID, agentID, "Queued control", "First task")
	topicID := str(topicBody, "id")

	// Claim and start Run 1.
	lease1 := leaseOf(t, env.claim(machineToken), "claim run 1")
	run1ID := str(lease1, "run_id")
	attempt1ID := str(lease1, "attempt_id")
	expectStatus(t, env.startRun(machineToken, run1ID, attempt1ID, map[string]any{
		"tool": "cursor", "tool_version": "1.0.0", "session_reuse": "new", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	}), http.StatusOK, "start run 1")

	// First message is already claimed by Run 1 -> withdrawing it must return 409 message_already_read.
	listBefore := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", ownerToken, nil)
	expectStatus(t, listBefore, http.StatusOK, "list messages")
	msgItems, _ := listBefore.body["items"].([]any)
	firstMsgID := str(msgItems[0].(map[string]any), "id")
	withdrawRead := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+firstMsgID+"/withdraw", ownerToken, nil)
	if withdrawRead.status != http.StatusConflict {
		t.Fatalf("withdrawing already-claimed message = %d (%v), want 409", withdrawRead.status, withdrawRead.body)
	}

	// Post Message 2 while Run 1 is active -> next claim attaches it as queued input visible on ListTopicRuns.
	messages := "/api/v1/workspaces/" + workspaceID + "/topics/" + topicID + "/messages"
	payload := map[string]any{
		"body_format": "markdown", "body": "Queued follow-up to withdraw", "mentions": []string{agentID},
		"client_message_id": "queued-follow-up",
	}
	headers := map[string]string{"Idempotency-Key": "queued-follow-up-key"}
	msg2 := env.requestWithHeaders(http.MethodPost, messages, ownerToken, payload, headers)
	expectStatus(t, msg2, http.StatusOK, "post follow-up")
	msg2ID := str(msg2.body, "id")
	cached := env.requestWithHeaders(http.MethodPost, messages, ownerToken, payload, headers)
	expectStatus(t, cached, http.StatusOK, "replay visible message")
	if str(cached.body, "id") != msg2ID || str(cached.body, "body") != payload["body"] {
		t.Fatal("visible receipt changed on replay")
	}
	retry := env.request(http.MethodPost, messages, ownerToken, payload)
	expectStatus(t, retry, http.StatusOK, "retry with a new HTTP key")
	if str(retry.body, "id") != msg2ID {
		t.Fatal("client message retry created a duplicate")
	}
	visible := env.request(http.MethodGet, messages+"/"+msg2ID, otherToken, nil)
	expectStatus(t, visible, http.StatusOK, "visible follow-up")
	if _, ok := visible.body["client_message_id"]; ok {
		t.Fatal("message detail disclosed the author's client ID")
	}
	_ = env.claim(machineToken)

	runsResp := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/runs", ownerToken, nil)
	expectStatus(t, runsResp, http.StatusOK, "list topic runs")
	var runsList []map[string]any
	if err := json.Unmarshal([]byte(runsResp.raw), &runsList); err != nil {
		t.Fatalf("unmarshal runs: %v (%s)", err, runsResp.raw)
	}
	if len(runsList) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runsList))
	}
	inputs, _ := runsList[0]["inputs"].([]any)
	if len(inputs) != 1 {
		t.Fatalf("ListTopicRuns must include queued run_inputs, got %v", runsList[0])
	}
	input0 := inputs[0].(map[string]any)
	if str(input0, "message_id") != msg2ID || str(input0, "mode") != v1.InputModeQueued || str(input0, "state") != "delivered" {
		t.Fatalf("unexpected queued input payload: %v", input0)
	}

	// Another user cannot withdraw Owner's message.
	forbiddenWithdraw := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+msg2ID+"/withdraw", otherToken, nil)
	if forbiddenWithdraw.status != http.StatusForbidden {
		t.Fatalf("non-author withdraw = %d, want 403", forbiddenWithdraw.status)
	}

	// Owner withdraws unread Message 2 -> succeeds, removes from ListMessages, cancels work item and run_input.
	withdraw := func(token string) response {
		return env.requestWithHeaders(http.MethodPost, messages+"/"+msg2ID+"/withdraw", token, nil, map[string]string{"Idempotency-Key": "withdraw-follow-up"})
	}
	withdraw2 := withdraw(ownerToken)
	expectStatus(t, withdraw2, http.StatusOK, "withdraw unread message")
	if str(withdraw2.body, "withdrawn_at") == "" {
		t.Fatalf("withdrawn_at must be populated: %v", withdraw2.body)
	}
	for caller, token := range map[string]string{
		"another member":     otherToken,
		"the author's agent": str(lease1, "run_token"),
	} {
		denied := withdraw(token)
		expectStatus(t, denied, http.StatusForbidden, "replay withdrawal as "+caller)
		if strings.Contains(string(denied.raw), "client_message_id") {
			t.Fatalf("withdrawal replay disclosed the author's client ID to %s", caller)
		}
	}
	cachedWithdrawal := withdraw(ownerToken)
	expectStatus(t, cachedWithdrawal, http.StatusOK, "replay withdrawal")
	if cachedWithdrawal.headers.Get("Idempotent-Replay") != "true" {
		t.Fatal("expected the author's cached withdrawal receipt")
	}
	if str(cachedWithdrawal.body, "id") != msg2ID || str(cachedWithdrawal.body, "body") != "" {
		t.Fatal("unexpected cached withdrawal")
	}
	// Idempotent second withdraw returns 200.
	withdraw2Again := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+msg2ID+"/withdraw", ownerToken, nil)
	expectStatus(t, withdraw2Again, http.StatusOK, "idempotent withdraw")
	if str(withdraw2Again.body, "withdrawn_at") != str(withdraw2.body, "withdrawn_at") || str(withdraw2Again.body, "id") != msg2ID {
		t.Fatal("withdrawal receipt changed on retry")
	}
	for _, receipt := range []response{withdraw2, cachedWithdrawal, withdraw2Again} {
		if str(receipt.body, "client_message_id") != payload["client_message_id"] {
			t.Fatal("withdrawal did not identify the original client message")
		}
	}
	for _, token := range []string{ownerToken, otherToken} {
		expectStatus(t, env.request(http.MethodGet, messages+"/"+msg2ID, token, nil), http.StatusNotFound, "withdrawn detail")
	}
	search := env.request(http.MethodGet, messages+"?query=follow-up", otherToken, nil)
	expectStatus(t, search, http.StatusOK, "search after withdrawal")
	if len(search.body["items"].([]any)) != 0 {
		t.Fatal("search found a withdrawn message")
	}
	for _, h := range []map[string]string{headers, nil} {
		replay := env.requestWithHeaders(http.MethodPost, messages, ownerToken, payload, h)
		expectStatus(t, replay, http.StatusNotFound, "retry after withdrawal")
		if h == nil {
			details, _ := replay.body["error"].(map[string]any)["details"].(map[string]any)
			if str(details, "reason") != "message_withdrawn" {
				t.Fatalf("expected terminal client ID rejection, got %v", replay.body)
			}
		}
	}
	if strings.Contains(string(withdraw2.raw)+string(withdraw2Again.raw), "Queued follow-up") {
		t.Fatal("withdrawal returned message content")
	}

	listAfterWithdraw := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", ownerToken, nil)
	expectStatus(t, listAfterWithdraw, http.StatusOK, "list messages after withdraw")
	afterItems, _ := listAfterWithdraw.body["items"].([]any)
	for _, raw := range afterItems {
		if str(raw.(map[string]any), "id") == msg2ID {
			t.Fatalf("withdrawn message %s must not appear in ListMessages", msg2ID)
		}
	}

	// Post Message 3 with delivery_mode="interrupt" -> cancels Run 1 and runs immediately after Run 1 settles.
	msg3Resp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "Urgent interrupt", "mentions": []string{agentID},
		"delivery_mode": "interrupt",
	})
	expectStatus(t, msg3Resp, http.StatusOK, "post interrupt message")
	msg3ID := str(msg3Resp.body, "id")

	// Control endpoint reports cancel_requested=true for Run 1.
	ctrl := env.request(http.MethodGet, "/api/v1/machines/runs/"+run1ID+"/control?attempt_id="+attempt1ID, machineToken, nil)
	expectStatus(t, ctrl, http.StatusOK, "check run 1 control")
	if cancelReq, _ := ctrl.body["cancel_requested"].(bool); !cancelReq {
		t.Fatalf("delivery_mode=interrupt must request cancellation of active run 1: %v", ctrl.body)
	}

	// Claim while Run 1 is cancelling must NOT attach Message 3 to dying Run 1.
	_ = env.claim(machineToken)
	runsAfterInterrupt := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/runs", ownerToken, nil)
	expectStatus(t, runsAfterInterrupt, http.StatusOK, "list runs after interrupt")
	var afterIntList []map[string]any
	if err := json.Unmarshal([]byte(runsAfterInterrupt.raw), &afterIntList); err != nil {
		t.Fatalf("unmarshal runs after interrupt: %v", err)
	}
	afterIntInputs, _ := afterIntList[0]["inputs"].([]any)
	if len(afterIntInputs) != 0 {
		t.Fatalf("cancelling run must not receive new run_inputs: %v", runsAfterInterrupt.body)
	}

	// Run 1 finishes as cancelled -> next claim immediately starts Run 2 for Message 3 (without withdrawn Message 2 in prompt).
	reportCancel := env.reportResult(machineToken, run1ID, map[string]any{
		"attempt_id": attempt1ID, "daemon_instance": "daemon-test-1", "state": "cancelled",
	})
	expectStatus(t, reportCancel, http.StatusOK, "report run 1 cancelled")

	lease2 := leaseOf(t, env.claim(machineToken), "claim run 2 after interrupt "+msg3ID)
	dyn := str(lease2, "dynamic_context")
	if dyn == "" {
		t.Fatalf("expected non-empty dynamic_context")
	}
	if strings.Contains(dyn, "Queued follow-up to withdraw") {
		t.Fatalf("withdrawn message leaked into agent prompt context: %s", dyn)
	}
	if !strings.Contains(dyn, "Urgent interrupt") {
		t.Fatalf("interrupt message missing from agent prompt context: %s", dyn)
	}
}
