package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestTopicDecisionsCRUDAndProvenance covers the decision ledger lifecycle:
//   - recording decisions linked to a topic message and a subtopic conclusion, with PR/resource links;
//   - filtering by status, updating fields, clearing provenance, and deleting;
//   - enforcing strict private topic visibility and redacting private subtopic provenance for non-participants;
//   - rejecting cross-topic and withdrawn message provenance without leaking private topic existence.
func TestTopicDecisionsCRUDAndProvenance(t *testing.T) {
	env := newT07Env(t)
	ownerToken, ownerID := env.registerUser("decision-owner@example.dev", "林澈")
	memberToken, memberID := env.registerUser("decision-member@example.dev", "苏安")
	outsiderToken, _ := env.registerUser("decision-outsider@example.dev", "顾远")

	workspaceID := env.createWorkspace(ownerToken, "决定簿空间")
	env.invite(ownerToken, workspaceID, "decision-member@example.dev", "member", memberToken)
	env.invite(ownerToken, workspaceID, "decision-outsider@example.dev", "member", outsiderToken)
	machineID := env.seedT07Machine(workspaceID)
	agentID := env.createAgent(ownerToken, workspaceID, machineID, "架构助手", "public", nil)

	// Create a private topic with owner + member + agent (outsider is excluded).
	privTopic := env.createTopic(ownerToken, workspaceID, map[string]any{
		"title":      "存储方案评审",
		"visibility": "private",
		"mode":       "directed",
		"owner":      map[string]any{"kind": "user", "id": ownerID},
		"participants": []map[string]any{
			{"kind": "user", "id": ownerID},
			{"kind": "user", "id": memberID},
			{"kind": "agent", "id": agentID},
		},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "定稿：使用 PostgreSQL 独立表保存决定簿，详见 https://github.com/podgents/podgents/pull/165",
		},
	})
	expectStatus(t, privTopic, http.StatusCreated, "create private topic")
	topicID := str(privTopic.body, "id")

	msgs := env.messages(ownerToken, workspaceID, topicID)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	firstMsgID := str(msgs[0], "id")

	// Create a separate private topic owned only by outsider to verify cross-topic isolation.
	otherTopic := env.createTopic(outsiderToken, workspaceID, map[string]any{
		"title":      "无关私有话题",
		"visibility": "private",
		"mode":       "directed",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentID},
		},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "机密消息",
		},
	})
	expectStatus(t, otherTopic, http.StatusCreated, "create unrelated private topic")
	otherTopicID := str(otherTopic.body, "id")
	otherMsgs := env.messages(outsiderToken, workspaceID, otherTopicID)
	otherMsgID := str(otherMsgs[0], "id")

	decisionsPath := "/api/v1/workspaces/" + workspaceID + "/topics/" + topicID + "/decisions"

	// 1. Create a decision bound to message #1 with a PR reference.
	created := env.request(http.MethodPost, decisionsPath, ownerToken, map[string]any{
		"title":             "采用独立 topic_decisions 表存储决定簿",
		"rationale":         "避免污染消息正文，便于按状态筛选与权限隔离",
		"source_message_id": firstMsgID,
		"references": []map[string]any{
			{"url": "https://github.com/podgents/podgents/pull/165", "title": "Decision Ledger PR"},
		},
	})
	expectStatus(t, created, http.StatusCreated, "create decision")
	decisionID := str(created.body, "id")
	if got := str(created.body, "status"); got != "active" {
		t.Fatalf("status = %q, want active", got)
	}
	if got := str(created.body, "source_message_id"); got != firstMsgID {
		t.Fatalf("source_message_id = %q, want %q", got, firstMsgID)
	}
	if seq, ok := created.body["source_sequence"].(float64); !ok || int64(seq) != 1 {
		t.Fatalf("source_sequence = %v, want 1", created.body["source_sequence"])
	}
	if got := str(created.body, "source_kind"); got != "message" {
		t.Fatalf("source_kind = %q, want message", got)
	}
	if got := str(created.body, "source_excerpt"); got == "" {
		t.Fatalf("expected auto-derived source_excerpt, got empty")
	}
	decidedBy, _ := created.body["decided_by"].(map[string]any)
	if str(decidedBy, "id") != ownerID || str(decidedBy, "name") != "林澈" {
		t.Fatalf("unexpected decided_by: %v", decidedBy)
	}
	refs, _ := created.body["references"].([]any)
	if len(refs) != 1 || str(refs[0].(map[string]any), "kind") != "pull_request" {
		t.Fatalf("unexpected references: %v", refs)
	}

	// 2. Outsider cannot view, create, update, or delete decisions on a private topic (returns 404).
	expectStatus(t, env.request(http.MethodGet, decisionsPath, outsiderToken, nil), http.StatusNotFound, "outsider list private decisions")
	expectStatus(t, env.request(http.MethodGet, decisionsPath+"/"+decisionID, outsiderToken, nil), http.StatusNotFound, "outsider get private decision")
	expectStatus(t, env.request(http.MethodPost, decisionsPath, outsiderToken, map[string]any{"title": "越权"}), http.StatusNotFound, "outsider create private decision")
	expectStatus(t, env.request(http.MethodPatch, decisionsPath+"/"+decisionID, outsiderToken, map[string]any{"title": "越权"}), http.StatusNotFound, "outsider patch private decision")
	expectStatus(t, env.request(http.MethodDelete, decisionsPath+"/"+decisionID, outsiderToken, nil), http.StatusNotFound, "outsider delete private decision")

	// 3. Reject cross-topic message provenance uniformly without leaking existence.
	crossTopic := env.request(http.MethodPost, decisionsPath, ownerToken, map[string]any{
		"title":             "跨话题出处",
		"source_message_id": otherMsgID,
	})
	expectCode(t, crossTopic, "invalid_argument", "reject cross-topic source_message_id")

	// 4. Create a private subtopic that includes ONLY owner + agent (member is NOT in the subtopic).
	sub := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/subtopics", ownerToken, map[string]any{
		"title": "私密子话题评审",
		"mode":  "directed",
		"owner": map[string]any{"kind": "user", "id": ownerID},
		"participants": []map[string]any{
			{"kind": "user", "id": ownerID},
			{"kind": "agent", "id": agentID},
		},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "子话题内部敏感讨论：确认保留旧表兼容一周",
		},
	})
	expectStatus(t, sub, http.StatusCreated, "create private subtopic")
	subID := str(sub.body, "id")
	subMsgs := env.messages(ownerToken, workspaceID, subID)
	subMsgID := str(subMsgs[0], "id")

	// Owner records a parent decision citing the private subtopic message directly.
	subCited := env.request(http.MethodPost, decisionsPath, ownerToken, map[string]any{
		"title":             "保留旧表兼容窗口一周",
		"source_message_id": subMsgID,
	})
	expectStatus(t, subCited, http.StatusCreated, "create decision citing private subtopic message")
	subCitedID := str(subCited.body, "id")
	if str(subCited.body, "source_topic_id") != subID || str(subCited.body, "source_topic_title") != "私密子话题评审" {
		t.Fatalf("owner should see subtopic provenance, got %v", subCited.body)
	}

	// Member (in parent, NOT in private subtopic) sees the decision title, but subtopic provenance is redacted.
	memberRead := env.request(http.MethodGet, decisionsPath+"/"+subCitedID, memberToken, nil)
	expectStatus(t, memberRead, http.StatusOK, "member reads parent decision")
	if restricted, _ := memberRead.body["source_restricted"].(bool); !restricted {
		t.Fatalf("expected source_restricted=true for non-subtopic participant, got %v", memberRead.body)
	}
	for _, secretField := range []string{"source_topic_id", "source_topic_title", "source_message_id", "source_sequence", "source_excerpt"} {
		if val, exists := memberRead.body[secretField]; exists && val != "" && val != nil {
			t.Fatalf("expected %s to be redacted, got %v", secretField, val)
		}
	}

	// 4b. Rebinding a decision from a private subtopic message to a parent message must derive excerpt from the new message,
	// and a stale edit form saving rationale + old source_excerpt without source_message_id must not overwrite it.
	rebound := env.request(http.MethodPatch, decisionsPath+"/"+subCitedID, memberToken, map[string]any{
		"source_message_id": firstMsgID,
		"source_excerpt":    "子话题内部敏感讨论：确认保留旧表兼容一周",
	})
	expectStatus(t, rebound, http.StatusOK, "rebind decision from private subtopic to parent message")
	if str(rebound.body, "source_message_id") != firstMsgID {
		t.Fatalf("rebound source_message_id = %q, want %q", str(rebound.body, "source_message_id"), firstMsgID)
	}
	reboundExcerpt := str(rebound.body, "source_excerpt")
	if reboundExcerpt == "" || reboundExcerpt == "子话题内部敏感讨论：确认保留旧表兼容一周" {
		t.Fatalf("rebound source_excerpt leaked or empty: %q", reboundExcerpt)
	}

	staleFormSave := env.request(http.MethodPatch, decisionsPath+"/"+subCitedID, ownerToken, map[string]any{
		"rationale":      "补充说明",
		"source_excerpt": "子话题内部敏感讨论：确认保留旧表兼容一周",
	})
	expectStatus(t, staleFormSave, http.StatusOK, "stale form save after rebind")
	if got := str(staleFormSave.body, "source_excerpt"); got != reboundExcerpt {
		t.Fatalf("stale form save overwrote source_excerpt: got %q, want %q", got, reboundExcerpt)
	}

	unbound := env.request(http.MethodPatch, decisionsPath+"/"+subCitedID, memberToken, map[string]any{
		"source_message_id": "",
		"source_excerpt":    "should be cleared on unbind",
	})
	expectStatus(t, unbound, http.StatusOK, "unbind decision provenance")
	if got := str(unbound.body, "source_excerpt"); got != "" {
		t.Fatalf("expected source_excerpt cleared on unbind, got %q", got)
	}

	// 5. Post a subtopic conclusion to parent topic, and record a decision citing that conclusion message.
	conclusion := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+subID+"/conclusions", ownerToken, map[string]any{
		"body": "子话题结论：灰度窗口定为 7 天",
	})
	expectStatus(t, conclusion, http.StatusCreated, "post subtopic conclusion")
	conclusionMsgID := str(conclusion.body, "id")

	fromConclusion := env.request(http.MethodPost, decisionsPath, memberToken, map[string]any{
		"title":             "灰度窗口定为 7 天",
		"source_message_id": conclusionMsgID,
	})
	expectStatus(t, fromConclusion, http.StatusCreated, "create decision from conclusion message")
	if got := str(fromConclusion.body, "source_kind"); got != "conclusion" {
		t.Fatalf("source_kind = %q, want conclusion", got)
	}
	if restricted, _ := fromConclusion.body["source_restricted"].(bool); restricted {
		t.Fatalf("conclusion posted to parent must not be restricted for parent member")
	}

	// 5b. Record a decision on a message that is later withdrawn: read and update must hide withdrawn provenance,
	// and new decisions must reject linking the withdrawn message.
	posted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", memberToken, map[string]any{
		"body_format": "markdown",
		"body":        "这条消息稍后撤回，不应继续暴露摘录",
		"mentions":    []string{agentID},
	})
	expectStatus(t, posted, http.StatusOK, "post message to withdraw")
	withdrawnMsgID := str(posted.body, "id")

	recordDecision := func() response {
		return env.requestWithHeaders(http.MethodPost, decisionsPath, memberToken, map[string]any{
			"title":             "先记决定后撤回原话",
			"source_message_id": withdrawnMsgID,
		}, map[string]string{"Idempotency-Key": "decision-before-withdraw"})
	}
	recordedBeforeWithdraw := recordDecision()
	expectStatus(t, recordedBeforeWithdraw, http.StatusCreated, "create decision before message withdraw")
	withdrawnDecisionID := str(recordedBeforeWithdraw.body, "id")

	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+withdrawnMsgID+"/withdraw", memberToken, nil), http.StatusOK, "withdraw message")

	replayed := recordDecision()
	expectStatus(t, replayed, http.StatusCreated, "replay decision after withdrawal")
	if str(replayed.body, "source_excerpt") != "" || str(replayed.body, "id") != withdrawnDecisionID {
		t.Fatalf("unexpected decision replay: %s", replayed.raw)
	}
	for label, resp := range map[string]response{
		"get after withdraw":   env.request(http.MethodGet, decisionsPath+"/"+withdrawnDecisionID, ownerToken, nil),
		"patch after withdraw": env.request(http.MethodPatch, decisionsPath+"/"+withdrawnDecisionID, ownerToken, map[string]any{"rationale": "更新说明"}),
	} {
		expectStatus(t, resp, http.StatusOK, label)
		for _, field := range []string{"source_topic_id", "source_message_id", "source_sequence", "source_kind", "source_excerpt"} {
			if val, exists := resp.body[field]; exists && val != "" && val != nil {
				t.Fatalf("%s: expected %s hidden after withdraw, got %v", label, field, val)
			}
		}
	}
	listAfterWithdraw := env.request(http.MethodGet, decisionsPath, ownerToken, nil)
	expectStatus(t, listAfterWithdraw, http.StatusOK, "list decisions after withdraw")
	var listedAfterWithdraw []map[string]any
	if err := json.Unmarshal(listAfterWithdraw.raw, &listedAfterWithdraw); err != nil {
		t.Fatalf("decode list after withdraw: %v", err)
	}
	for _, item := range listedAfterWithdraw {
		if str(item, "id") != withdrawnDecisionID {
			continue
		}
		for _, field := range []string{"source_topic_id", "source_message_id", "source_sequence", "source_kind", "source_excerpt"} {
			if val, exists := item[field]; exists && val != "" && val != nil {
				t.Fatalf("list after withdraw: expected %s hidden, got %v", field, val)
			}
		}
	}

	withdrawnRef := env.request(http.MethodPost, decisionsPath, ownerToken, map[string]any{
		"title":             "引用已撤回消息",
		"source_message_id": withdrawnMsgID,
	})
	expectCode(t, withdrawnRef, "invalid_argument", "reject withdrawn source message")

	// 6. Update status & filter by status, then clear provenance, then delete.
	patched := env.request(http.MethodPatch, decisionsPath+"/"+decisionID, memberToken, map[string]any{
		"status":            "superseded",
		"rationale":         "已由后续决策覆盖",
		"source_message_id": "",
	})
	expectStatus(t, patched, http.StatusOK, "patch decision")
	if got := str(patched.body, "status"); got != "superseded" {
		t.Fatalf("patched status = %q, want superseded", got)
	}
	if _, hasMsg := patched.body["source_message_id"]; hasMsg {
		t.Fatalf("expected cleared source_message_id, got %v", patched.body)
	}

	supersededList := env.request(http.MethodGet, decisionsPath+"?status=superseded", ownerToken, nil)
	expectStatus(t, supersededList, http.StatusOK, "list superseded decisions")
	var supersededItems []map[string]any
	if err := json.Unmarshal(supersededList.raw, &supersededItems); err != nil {
		t.Fatalf("decode superseded list: %v", err)
	}
	if len(supersededItems) != 1 || str(supersededItems[0], "id") != decisionID {
		t.Fatalf("unexpected superseded list: %v", supersededItems)
	}

	expectStatus(t, env.request(http.MethodDelete, decisionsPath+"/"+decisionID, ownerToken, nil), http.StatusNoContent, "delete decision")
	expectStatus(t, env.request(http.MethodGet, decisionsPath+"/"+decisionID, ownerToken, nil), http.StatusNotFound, "get deleted decision")
}
