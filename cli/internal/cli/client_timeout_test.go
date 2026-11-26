package cli_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// TestDoUsesExplicitDeadlineNotDefaultHTTPTimeout verifies that an explicit
// context deadline overrides http.Client.Timeout, while calls without a deadline
// still use the default client timeout.
func TestDoUsesExplicitDeadlineNotDefaultHTTPTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer slow.Close()

	client := cli.NewClient(slow.URL, "token")
	// Use 40ms as a shorter hard client timeout (scaled down from the real 20s default).
	client.HTTP.Timeout = 40 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var payload map[string]any
	if _, err := client.Do(ctx, cli.Request{Method: http.MethodGet, Path: "/slow"}, &payload); err != nil {
		t.Fatalf("explicit deadline must govern the request, got %v", err)
	}
	if payload["ok"] != true {
		t.Fatalf("payload = %v", payload)
	}

	// Without a deadline, the default client timeout still applies: slow responses must fail instead of waiting indefinitely.
	if _, err := client.Do(context.Background(), cli.Request{Method: http.MethodGet, Path: "/slow"}, &payload); err == nil {
		t.Fatal("default client timeout must still apply when the context has no deadline")
	}
}
