package main

import (
	"net/http"
	"strings"
	"testing"
)

// TestInspectionCommandsMapExistingEndpoints covers the read-only surfaces that previously had no CLI entry:
// repository catalog, agent version history, topic attachments and workspace public links.
func TestInspectionCommandsMapExistingEndpoints(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case "/api/v1/workspaces/ws-1/repos":
			return http.StatusOK, nil, `[{"id":"repo-1","name":"podgents","url":"https://example.test/podgents"}]`
		case "/api/v1/workspaces/ws-1/agents/a-1/versions":
			return http.StatusOK, nil, `[{"version":2,"current":true,"created_by":"u1","created_at":"2026-11-16T00:00:00Z","changes":["model"]}]`
		case "/api/v1/workspaces/ws-1/topics/t-1/attachments":
			return http.StatusOK, nil, `[{"file_id":"f-1","name":"shot.png","content_type":"image/png","size_bytes":12,"status":"attached"}]`
		case "/api/v1/workspaces/ws-1/links":
			return http.StatusOK, nil, `[{"url":"https://example.test","created_at":"2026-11-16T00:00:00Z"}]`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")

	cases := []struct {
		args []string
		path string
	}{
		{[]string{"repo", "list"}, "/api/v1/workspaces/ws-1/repos"},
		{[]string{"agent", "versions", "a-1"}, "/api/v1/workspaces/ws-1/agents/a-1/versions"},
		{[]string{"topic", "attachments", "t-1"}, "/api/v1/workspaces/ws-1/topics/t-1/attachments"},
		{[]string{"workspace", "links"}, "/api/v1/workspaces/ws-1/links"},
	}
	for _, tc := range cases {
		args := append(append([]string{}, tc.args...), "--workspace", "ws-1", "--config", configPath, "--output", "json")
		_, stderr, code := runCapture(t, args)
		if code != 0 {
			t.Fatalf("%v exit = %d stderr=%s", tc.args, code, stderr)
		}
		request := lastRequest(t, rec)
		if request.Method != http.MethodGet || request.Path != tc.path {
			t.Fatalf("%v request = %s %s, want GET %s", tc.args, request.Method, request.Path, tc.path)
		}
	}
}

// TestRunLogsAndCancellation checks paged run logs and the confirmed cancellation endpoints.
func TestRunLogsAndCancellation(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case "/api/v1/workspaces/ws-1/runs/r-1/logs":
			return http.StatusOK, nil, `{"items":[{"id":3,"stream":"tool","content":"ok","created_at":"2026-11-16T00:00:00Z"}],"last_id":3,"has_more":false}`
		case "/api/v1/workspaces/ws-1/runs/r-1/cancel":
			return http.StatusOK, nil, `{"run":{"id":"r-1","state":"cancelled"},"settled":true}`
		case "/api/v1/workspaces/ws-1/topics/t-1/cancel":
			return http.StatusOK, nil, `{"cancel_requested":true}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")

	_, stderr, code := runCapture(t, []string{"run", "logs", "r-1", "--after", "2", "--tail", "--limit", "5",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("run logs exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Path != "/api/v1/workspaces/ws-1/runs/r-1/logs" {
		t.Fatalf("run logs path = %s", request.Path)
	}
	for _, want := range []string{"after=2", "tail=1", "limit=5"} {
		if !containsQuery(request.Query, want) {
			t.Fatalf("run logs query = %q, missing %q", request.Query, want)
		}
	}

	// Cancelling requires an explicit confirmation before any request is sent.
	_, _, code = runCapture(t, []string{"run", "cancel", "r-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code == 0 {
		t.Fatal("run cancel without --yes must fail")
	}
	_, stderr, code = runCapture(t, []string{"run", "cancel", "r-1", "--yes",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("run cancel exit = %d stderr=%s", code, stderr)
	}
	request = lastRequest(t, rec)
	if request.Method != http.MethodPost || request.Path != "/api/v1/workspaces/ws-1/runs/r-1/cancel" {
		t.Fatalf("run cancel request = %s %s", request.Method, request.Path)
	}

	_, stderr, code = runCapture(t, []string{"topic", "cancel", "t-1", "--yes",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("topic cancel exit = %d stderr=%s", code, stderr)
	}
	request = lastRequest(t, rec)
	if request.Method != http.MethodPost || request.Path != "/api/v1/workspaces/ws-1/topics/t-1/cancel" {
		t.Fatalf("topic cancel request = %s %s", request.Method, request.Path)
	}
}

func containsQuery(query, want string) bool {
	for _, part := range strings.Split(query, "&") {
		if part == want {
			return true
		}
	}
	return false
}
