package httpapi_test

import (
	"net/http"
	"testing"
)

// TestTopicPinAndArchive covers topic list pinning and archiving:
//   - pinned topics sort before unpinned ones, and cursor pagination keeps the same order;
//   - archiving only records a timestamp and hides the topic from the default view (filtered by clients), leaving messages and the topic unchanged;
//   - restoring clears the archive marker; non-participants cannot change others' pin/archive state.
func TestTopicPinAndArchive(t *testing.T) {
	env := newT07Env(t)
	token, _ := env.registerUser("pin@example.dev", "陈可")
	otherToken, _ := env.registerUser("pin-other@example.dev", "何筝")
	workspaceID := env.createWorkspace(token, "置顶归档空间")
	env.invite(token, workspaceID, "pin-other@example.dev", "member", otherToken)
	machineID := env.seedT07Machine(workspaceID)
	agentID := env.createAgent(token, workspaceID, machineID, "整理助手", "public", nil)

	first := env.createTopic(token, workspaceID, t07TopicBody("先建的话题", "public", "directed", []string{agentID}))
	expectStatus(t, first, http.StatusCreated, "create first topic")
	firstID := str(first.body, "id")
	second := env.createTopic(token, workspaceID, t07TopicBody("后建的话题", "public", "directed", []string{agentID}))
	expectStatus(t, second, http.StatusCreated, "create second topic")
	secondID := str(second.body, "id")

	list := func(query string) map[string]any {
		t.Helper()
		resp := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics"+query, token, nil)
		expectStatus(t, resp, http.StatusOK, "list topics "+query)
		return resp.body
	}
	firstItem := func(body map[string]any) map[string]any {
		t.Helper()
		items, _ := body["items"].([]any)
		if len(items) == 0 {
			t.Fatalf("list returned no items: %v", body)
		}
		return items[0].(map[string]any)
	}
	patch := func(topicID string, body map[string]any) response {
		t.Helper()
		return env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, token, body)
	}

	// Default order is newest first; the newest topic is not pinned or archived.
	newest := firstItem(list("?limit=1"))
	if str(newest, "id") != secondID {
		t.Fatalf("default order must be newest first, got %v", newest)
	}
	if _, ok := newest["pinned_at"]; ok {
		t.Fatalf("new topic must not be pinned: %v", newest)
	}

	// Pin the older topic: it becomes first on page one; the cursor still returns the newer topic on page two.
	expectStatus(t, patch(firstID, map[string]any{"pinned": true}), http.StatusOK, "pin topic")
	pinnedPage := list("?limit=1")
	pinned := firstItem(pinnedPage)
	if str(pinned, "id") != firstID || str(pinned, "pinned_at") == "" {
		t.Fatalf("pinned topic must lead the list with pinned_at, got %v", pinned)
	}
	cursor, _ := pinnedPage["next_cursor"].(string)
	if cursor == "" {
		t.Fatalf("first page must carry a cursor: %v", pinnedPage)
	}
	nextPage := list("?limit=1&cursor=" + cursor)
	if got := str(firstItem(nextPage), "id"); got != secondID {
		t.Fatalf("second page after a pinned row = %s, want %s", got, secondID)
	}

	// Unpinning restores newest-first order.
	expectStatus(t, patch(firstID, map[string]any{"pinned": false}), http.StatusOK, "unpin topic")
	if got := str(firstItem(list("?limit=1")), "id"); got != secondID {
		t.Fatalf("after unpin the newest topic must lead, got %s", got)
	}

	// Archiving keeps the topic listed with archived_at (clients hide it) and leaves messages untouched.
	expectStatus(t, patch(secondID, map[string]any{"archived": true}), http.StatusOK, "archive topic")
	archived := firstItem(list("?limit=1"))
	if str(archived, "id") != secondID || str(archived, "archived_at") == "" {
		t.Fatalf("archived topic must stay listed with archived_at, got %v", archived)
	}
	if got := env.messages(token, workspaceID, secondID); len(got) != 1 {
		t.Fatalf("archiving must not touch messages, got %d", len(got))
	}

	// A non-participant workspace member cannot archive a topic they do not participate in.
	forbidden := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+secondID,
		otherToken, map[string]any{"archived": false})
	expectCode(t, forbidden, "forbidden", "archive by non-participant")

	// Restoring clears the archive marker and returns the topic to the default view.
	expectStatus(t, patch(secondID, map[string]any{"archived": false}), http.StatusOK, "restore topic")
	restored := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+secondID, token, nil)
	expectStatus(t, restored, http.StatusOK, "get restored topic")
	if _, ok := restored.body["archived_at"]; ok {
		t.Fatalf("restored topic must not carry archived_at: %v", restored.body)
	}
}
