package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// TestAgentListArchivedKeepsPagingParameters covers the archived view of `agent list`:
// the view travels as a query parameter, so paging parameters must survive next to it.
func TestAgentListArchivedKeepsPagingParameters(t *testing.T) {
	var (
		mu   sync.Mutex
		seen []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-PodGents-Has-More", "false")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")

	stdout, stderr, code := runCapture(t, []string{"agent", "list", "--workspace", "ws-1", "--archived",
		"--limit", "10", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("requests = %v, want one page", seen)
	}
	parsed, err := url.Parse("http://cli.test" + seen[0])
	if err != nil {
		t.Fatalf("parse recorded request: %v", err)
	}
	if parsed.Path != "/api/v1/workspaces/ws-1/agents" {
		t.Fatalf("path = %s, want the agents collection", parsed.Path)
	}
	query := parsed.Query()
	if query.Get("archived") != "true" {
		t.Fatalf("archived = %q, want true (query: %s)", query.Get("archived"), parsed.RawQuery)
	}
	if query.Get("limit") != "10" {
		t.Fatalf("limit = %q, want 10 (query: %s)", query.Get("limit"), parsed.RawQuery)
	}
	if strings.Count(seen[0], "?") != 1 {
		t.Fatalf("query string must be built once: %s", seen[0])
	}
}
