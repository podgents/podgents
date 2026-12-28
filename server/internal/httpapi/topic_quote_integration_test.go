package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

// TestTopicMessageQuoteReplyAndSafety verifies quote-reply creation, viewer-scoped hydration,
// withdrawal redaction, cross-topic isolation, and non-propagation of mentions/attachments.
func TestTopicMessageQuoteReplyAndSafety(t *testing.T) {
	env := newT07Env(t)
	ownerToken, ownerID := env.registerUser("quote-owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("quote-member@example.dev", "Member")
	outsiderToken, _ := env.registerUser("quote-outsider@example.dev", "Outsider")

	workspaceID := env.createWorkspace(ownerToken, "Quote Workspace")
	env.invite(ownerToken, workspaceID, "quote-member@example.dev", "member", memberToken)
	env.invite(ownerToken, workspaceID, "quote-outsider@example.dev", "member", outsiderToken)
	machineID := env.seedT07Machine(workspaceID)
	agentID := env.createAgent(ownerToken, workspaceID, machineID, "ReviewBot", "public", nil)

	// Upload a file attached only to the original message.
	fileID := env.uploadFile(ownerToken, workspaceID, "spec.txt", "architecture specification")

	// Create a private directed topic with owner, member, and agent.
	createdTopic := env.createTopic(ownerToken, workspaceID, map[string]any{
		"title":      "Quote Thread",
		"visibility": "private",
		"mode":       "directed",
		"owner":      map[string]any{"kind": "user", "id": ownerID},
		"participants": []map[string]any{
			{"kind": "user", "id": ownerID},
			{"kind": "user", "id": memberID},
			{"kind": "agent", "id": agentID},
		},
		"first_message": map[string]any{
			"body_format":    "markdown",
			"body":           "Initial proposal @ReviewBot with [spec.txt](attachment:" + fileID + ")",
			"mentions":       []string{agentID},
			"attachment_ids": []string{fileID},
		},
	})
	expectStatus(t, createdTopic, http.StatusCreated, "create topic")
	topicID := str(createdTopic.body, "id")

	// Also create a second private topic owned by outsider to verify cross-topic rejection.
	otherTopic := env.createTopic(outsiderToken, workspaceID, map[string]any{
		"title":      "Secret Topic",
		"visibility": "private",
		"mode":       "directed",
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "Confidential secret",
		},
	})
	expectStatus(t, otherTopic, http.StatusCreated, "create other topic")
	otherTopicID := str(otherTopic.body, "id")
	otherMsgs := env.messages(outsiderToken, workspaceID, otherTopicID)
	otherMsgID := str(otherMsgs[0], "id")

	msgs := env.messages(ownerToken, workspaceID, topicID)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	origMsgID := str(msgs[0], "id")

	// Post a second message by owner that mentions the agent so it can later be withdrawn (unread).
	msg2Res := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown",
		"body":        "Sensitive draft note @ReviewBot",
		"mentions":    []string{agentID},
	})
	expectStatus(t, msg2Res, http.StatusOK, "post message 2")
	msg2ID := str(msg2Res.body, "id")

	workBefore := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/work-items", ownerToken, nil)
	expectStatus(t, workBefore, http.StatusOK, "list work before quote")
	workItemsBefore, _ := workBefore.body["items"].([]any)

	// Member quotes message #1 without mentioning anyone or attaching any files.
	replyRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", memberToken, map[string]any{
		"body_format":         "markdown",
		"body":                "Agreed on the proposal",
		"reply_to_message_id": origMsgID,
	})
	expectStatus(t, replyRes, http.StatusOK, "post quote reply")

	// Verify quote preview is hydrated without raw attachment references and without copying attachments or mentions.
	quoteObj, _ := replyRes.body["quote"].(map[string]any)
	if str(quoteObj, "message_id") != origMsgID {
		t.Fatalf("quote.message_id = %q, want %q", str(quoteObj, "message_id"), origMsgID)
	}
	if seq, _ := quoteObj["sequence"].(float64); int64(seq) != 1 {
		t.Fatalf("quote.sequence = %v, want 1", quoteObj["sequence"])
	}
	if strings.Contains(str(quoteObj, "excerpt"), "attachment:") {
		t.Fatalf("quote excerpt must not leak raw attachment ref: %q", str(quoteObj, "excerpt"))
	}
	if attCount, _ := quoteObj["attachment_count"].(float64); int(attCount) != 1 {
		t.Fatalf("quote.attachment_count = %v, want 1", quoteObj["attachment_count"])
	}
	if replyAtts, _ := replyRes.body["attachments"].([]any); len(replyAtts) != 0 {
		t.Fatalf("quote reply must not re-attach original files, got %d", len(replyAtts))
	}
	if replyMentions, _ := replyRes.body["mentions"].([]any); len(replyMentions) != 0 {
		t.Fatalf("quote reply must not copy original mentions, got %v", replyMentions)
	}

	// Verify no new work item was triggered by quoting a message that mentioned @ReviewBot.
	workAfter := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/work-items", ownerToken, nil)
	expectStatus(t, workAfter, http.StatusOK, "list work after quote")
	workItemsAfter, _ := workAfter.body["items"].([]any)
	if len(workItemsAfter) != len(workItemsBefore) {
		t.Fatalf("quoting message must not wake mentioned agent: work items %d -> %d", len(workItemsBefore), len(workItemsAfter))
	}

	// Reject cross-topic quoting without leaking secret topic existence.
	crossRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", memberToken, map[string]any{
		"body_format":         "markdown",
		"body":                "Trying cross-topic quote",
		"reply_to_message_id": otherMsgID,
	})
	expectCode(t, crossRes, "invalid_argument", "reject cross-topic quote")

	// Quote message #2 with an explicit Idempotency-Key so we can test replay safety after withdrawal
	// and after removing the caller from the private topic.
	quoteMsg2Key := "quote-replay-safety-key-001"
	quoteMsg2Payload := map[string]any{
		"body_format":         "markdown",
		"body":                "Replying to message 2",
		"reply_to_message_id": msg2ID,
	}
	quoteMsg2Headers := map[string]string{"Idempotency-Key": quoteMsg2Key}
	quoteMsg2Res := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", memberToken, quoteMsg2Payload, quoteMsg2Headers)
	expectStatus(t, quoteMsg2Res, http.StatusOK, "quote message 2")
	quoteMsg2ReplyID := str(quoteMsg2Res.body, "id")

	withdrawRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+msg2ID+"/withdraw", ownerToken, nil)
	expectStatus(t, withdrawRes, http.StatusOK, "withdraw message 2")

	// Single-message GET must hide withdrawn messages.
	expectStatus(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+msg2ID, ownerToken, nil), http.StatusNotFound, "get withdrawn message returns 404")

	// Fetch the reply via GetMessage; original text and author must be hidden.
	fetchedReply := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+quoteMsg2ReplyID, memberToken, nil)
	expectStatus(t, fetchedReply, http.StatusOK, "get reply after withdraw")
	redactedQuote, _ := fetchedReply.body["quote"].(map[string]any)
	if withdrawn, _ := redactedQuote["withdrawn"].(bool); !withdrawn {
		t.Fatalf("expected quote.withdrawn=true after withdrawal, got %+v", redactedQuote)
	}
	if str(redactedQuote, "excerpt") != "" || str(redactedQuote, "author_name") != "" {
		t.Fatalf("withdrawn quote must hide excerpt and author, got %+v", redactedQuote)
	}

	// Replaying the same Idempotency-Key after withdrawal must re-hydrate the redacted quote without re-writing.
	replayedRes := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", memberToken, quoteMsg2Payload, quoteMsg2Headers)
	expectStatus(t, replayedRes, http.StatusOK, "replay quote reply after withdraw")
	if str(replayedRes.body, "id") != quoteMsg2ReplyID {
		t.Fatalf("replay created duplicate message: got %q, want %q", str(replayedRes.body, "id"), quoteMsg2ReplyID)
	}
	replayedQuote, _ := replayedRes.body["quote"].(map[string]any)
	if withdrawn, _ := replayedQuote["withdrawn"].(bool); !withdrawn || str(replayedQuote, "excerpt") != "" {
		t.Fatalf("replayed quote must reflect withdrawal, got %+v", replayedQuote)
	}

	// Reject new replies quoting an already-withdrawn message.
	quoteWithdrawn := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", memberToken, map[string]any{
		"body_format":         "markdown",
		"body":                "Too late",
		"reply_to_message_id": msg2ID,
	})
	expectCode(t, quoteWithdrawn, "invalid_argument", "reject quoting withdrawn message")

	// Outsider cannot read messages or quotes from the private topic.
	expectStatus(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages/"+quoteMsg2ReplyID, outsiderToken, nil), http.StatusNotFound, "outsider denied")

	// Removing member from the private topic must also block idempotent replay of their earlier reply.
	topicRow := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, ownerToken, nil)
	expectStatus(t, topicRow, http.StatusOK, "get topic version")
	removeMember := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, ownerToken, map[string]any{
		"participants": []map[string]any{
			{"kind": "user", "id": ownerID},
			{"kind": "agent", "id": agentID},
		},
	})
	expectStatus(t, removeMember, http.StatusOK, "remove member from private topic")
	removedReplay := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", memberToken, quoteMsg2Payload, quoteMsg2Headers)
	expectStatus(t, removedReplay, http.StatusNotFound, "removed member replay denied")
}
