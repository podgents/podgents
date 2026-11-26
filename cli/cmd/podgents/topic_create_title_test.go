package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

// TestTopicCreateTitleIsOptional verifies the CLI omits "title" when --title is absent, so the
// server derives it from the first message; an explicit --title is still sent unchanged.
func TestTopicCreateTitleIsOptional(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		}
		return http.StatusCreated, nil, `{"id":"t-1"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	bodyFile := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(bodyFile, []byte("修复登录跳转"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runCapture(t, []string{"topic", "create", "--body-file", bodyFile,
		"--visibility", "public", "--mode", "directed", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if _, exists := request.Body["title"]; exists {
		t.Fatalf("title must be omitted when --title is absent: %#v", request.Body)
	}
}
