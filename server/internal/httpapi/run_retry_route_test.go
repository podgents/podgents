package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// TestRetryRunRouteIsWired checks the retry endpoint is registered with the run permission
// path: without a run service it answers unavailable instead of falling through to 404, and
// an unauthenticated call is rejected first.
func TestRetryRunRouteIsWired(t *testing.T) {
	server, _ := newTestServer(t, newFakeJournal())
	url := server.URL + "/api/v1/workspaces/" + workspaceJia + "/runs/" + uuid.NewString() + "/retry"

	request, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+tokenJia)
	request.Header.Set("Idempotency-Key", uuid.NewString())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var body map[string]any
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("decode body %q: %v", string(data), err)
	}
	if code := errorCode(t, body); code != "unavailable" {
		t.Fatalf("code = %q, want unavailable (route must exist, service absent)", code)
	}

	if response, body := doRequest(t, http.MethodPost, url, ""); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d (%v), want 401", response.StatusCode, body)
	}
}
