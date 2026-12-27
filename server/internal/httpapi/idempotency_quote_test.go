package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestSanitizeIdempotentPayloadStripsQuotePreviews(t *testing.T) {
	postBody := []byte(`{"id":"m2","body":"Reply","quote":{"message_id":"m1","sequence":1,"author_name":"Secret","excerpt":"Confidential text"}}`)
	sanitizedPost := sanitizeIdempotentPayload(idempotentRoutePostMessage, postBody)
	if strings.Contains(string(sanitizedPost), "Confidential text") || strings.Contains(string(sanitizedPost), `"quote"`) {
		t.Fatalf("post message cache must not retain quote preview: %s", string(sanitizedPost))
	}
	var postOut map[string]any
	if err := json.Unmarshal(sanitizedPost, &postOut); err != nil || postOut["id"] != "m2" {
		t.Fatalf("sanitized post payload lost message id: %s", string(sanitizedPost))
	}

	submitBody := []byte(`{"interaction":{"id":"i1"},"message":{"id":"m1","quote":{"excerpt":"Secret parent"}},"reply_message":{"id":"m2","quote":{"excerpt":"Secret reply"}}}`)
	sanitizedSubmit := sanitizeIdempotentPayload(idempotentRouteSubmitInteraction, submitBody)
	if strings.Contains(string(sanitizedSubmit), "Secret parent") || strings.Contains(string(sanitizedSubmit), "Secret reply") {
		t.Fatalf("submit interaction cache must not retain quote previews: %s", string(sanitizedSubmit))
	}

	other := []byte(`{"id":"x","quote":{"excerpt":"keep"}}`)
	if string(sanitizeIdempotentPayload(idempotentRouteOther, other)) != string(other) {
		t.Fatalf("unrelated routes should pass through untouched")
	}
}

func TestDetectIdempotentMessageRoute(t *testing.T) {
	makeReq := func(method, pattern string) *http.Request {
		req := httptest.NewRequest(method, "/api/v1/workspaces/ws1/topics/t1/messages", nil)
		rctx := chi.NewRouteContext()
		rctx.RoutePatterns = []string{pattern}
		return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	}

	if got := detectIdempotentMessageRoute(makeReq(http.MethodPost, "/api/v1/workspaces/{workspace_id}/topics/{topic_id}/messages")); got != idempotentRoutePostMessage {
		t.Fatalf("got %v, want idempotentRoutePostMessage", got)
	}
	if got := detectIdempotentMessageRoute(makeReq(http.MethodPost, "/api/v1/workspaces/{workspace_id}/topics/{topic_id}/messages/{message_id}/interactions/{block_id}/submit")); got != idempotentRouteSubmitInteraction {
		t.Fatalf("got %v, want idempotentRouteSubmitInteraction", got)
	}
	if got := detectIdempotentMessageRoute(makeReq(http.MethodGet, "/api/v1/workspaces/{workspace_id}/topics/{topic_id}/messages")); got != idempotentRouteOther {
		t.Fatalf("got %v, want idempotentRouteOther", got)
	}
}
