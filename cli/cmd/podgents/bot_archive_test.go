package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestBotArchiveAndMessageFilterCLI(t *testing.T) {
	var seen []recordedRequest
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		seen = append(seen, req)
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/archives":
			return http.StatusOK, nil, `[{"id":"ar-1","session_epoch":1,"tool":"claude-code","start_sequence":1,"end_sequence":12,"message_count":12,"summary_kind":"extractive","title":"Cache design","ended_at":"2026-12-09T02:00:00Z"}]`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/archives/1/messages":
			return http.StatusOK, nil, `{"items":[{"id":"m1","sequence":3,"author_kind":"user","author_id":"u1","body":"needle detail","body_format":"markdown","state":"processed","created_at":"2026-12-09T01:00:00Z"}],"has_more":false}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/topics/t-1/messages":
			return http.StatusOK, nil, `{"items":[{"id":"m2","sequence":7,"author_kind":"user","author_id":"u1","body":"alpha","body_format":"markdown","state":"processed","created_at":"2026-12-09T01:05:00Z"}],"has_more":false}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")
	base := []string{"--workspace", "ws-1", "--config", configPath, "--output", "json"}

	stdout, stderr, code := runCapture(t, append([]string{"bot", "archive", "list", "a-1"}, base...))
	if code != cli.ExitOK || !strings.Contains(stdout, "Cache design") {
		t.Fatalf("archive list failed: code=%d stderr=%s stdout=%s", code, stderr, stdout)
	}

	stdout, stderr, code = runCapture(t, append([]string{"bot", "archive", "search", "a-1", "--query", "cache"}, base...))
	if code != cli.ExitOK || !strings.Contains(stdout, "ar-1") {
		t.Fatalf("archive search failed: code=%d stderr=%s stdout=%s", code, stderr, stdout)
	}
	if last := seen[len(seen)-1]; !strings.Contains(last.Query, "query=cache") {
		t.Fatalf("archive search query = %q, want query=cache", last.Query)
	}

	stdout, stderr, code = runCapture(t, append([]string{
		"bot", "archive", "messages", "a-1", "--epoch", "1", "--tool", "claude-code", "--after-sequence", "2", "--query", "needle",
	}, base...))
	if code != cli.ExitOK || !strings.Contains(stdout, "needle detail") {
		t.Fatalf("archive messages failed: code=%d stderr=%s stdout=%s", code, stderr, stdout)
	}
	lastArchMsg := seen[len(seen)-1]
	for _, part := range []string{"tool=claude-code", "after_sequence=2", "query=needle"} {
		if !strings.Contains(lastArchMsg.Query, part) {
			t.Fatalf("archive messages query = %q, missing %q", lastArchMsg.Query, part)
		}
	}

	stdout, stderr, code = runCapture(t, append([]string{
		"topic", "message", "list", "t-1", "--after-sequence", "5", "--to-sequence", "12", "--query", "alpha",
	}, base...))
	if code != cli.ExitOK || !strings.Contains(stdout, "alpha") {
		t.Fatalf("topic message list failed: code=%d stderr=%s stdout=%s", code, stderr, stdout)
	}
	lastTopicMsg := seen[len(seen)-1]
	for _, part := range []string{"after_sequence=5", "to_sequence=12", "query=alpha"} {
		if !strings.Contains(lastTopicMsg.Query, part) {
			t.Fatalf("topic message list query = %q, missing %q", lastTopicMsg.Query, part)
		}
	}
}
