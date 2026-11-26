package httpapi_test

import (
	"net/http"
	"testing"
)

// TestHiddenTopicStaysReachableByID checks that a hidden automation run topic is absent from the
// topic list while its owner can still open it, which is how the run record links to it.
func TestHiddenTopicStaysReachableByID(t *testing.T) {
	env := newT16Env(t)
	visibleID, _ := env.seedTopic("visible", "private", "")
	hiddenID, _ := env.seedTopic("hidden", "private", "")
	env.execNoReturn(`UPDATE topics SET hidden = true WHERE id = $1`, hiddenID)

	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+env.workspace+"/topics", env.ownerToken, nil)
	expectStatus(t, listed, http.StatusOK, "list topics")
	items, _ := listed.body["items"].([]any)
	ids := make([]string, 0, len(items))
	for _, value := range items {
		if item, ok := value.(map[string]any); ok {
			ids = append(ids, str(item, "id"))
		}
	}
	if len(ids) != 1 || ids[0] != visibleID {
		t.Fatalf("listed topics = %v, want only %s", ids, visibleID)
	}

	detail := env.request(http.MethodGet, "/api/v1/workspaces/"+env.workspace+"/topics/"+hiddenID,
		env.ownerToken, nil)
	expectStatus(t, detail, http.StatusOK, "open hidden topic by id")
	if got := str(detail.body, "id"); got != hiddenID {
		t.Fatalf("topic detail = %s, want %s", got, hiddenID)
	}
}
