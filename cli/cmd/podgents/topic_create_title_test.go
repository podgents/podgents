package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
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

// TestTopicAndSubtopicCreateSendRepeatableMentions verifies both topic create and subtopic create
// accept repeatable --mention flags and send normalized IDs in first_message.mentions.
func TestTopicAndSubtopicCreateSendRepeatableMentions(t *testing.T) {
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
	if err := os.WriteFile(bodyFile, []byte("请排查"), 0o600); err != nil {
		t.Fatal(err)
	}

	assertMentions := func(body map[string]any, want []string) {
		t.Helper()
		first, _ := body["first_message"].(map[string]any)
		raw, _ := first["mentions"].([]any)
		got := make([]string, 0, len(raw))
		for _, item := range raw {
			if value, ok := item.(string); ok {
				got = append(got, value)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("first_message.mentions = %v, want %v", got, want)
		}
	}

	_, stderr, code := runCapture(t, []string{
		"topic", "create", "--body-file", bodyFile,
		"--visibility", "public", "--mode", "directed",
		"--mention", "agent:a1", "--mention", "u2",
		"--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("topic create exit = %d stderr=%s", code, stderr)
	}
	assertMentions(lastRequest(t, rec).Body, []string{"a1", "u2"})

	_, stderr, code = runCapture(t, []string{
		"topic", "subtopic", "create", "t-parent", "--body-file", bodyFile,
		"--mode", "directed", "--owner", "agent:a1",
		"--participant", "agent:a1", "--participant", "agent:a2",
		"--mention", "agent:a2", "--mention", "user:u2",
		"--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("subtopic create exit = %d stderr=%s", code, stderr)
	}
	assertMentions(lastRequest(t, rec).Body, []string{"a2", "u2"})
}
