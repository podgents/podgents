package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestTopicMessagePostWithRichBlocksFlags(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		}
		return http.StatusOK, nil, `{"id":"m-1","sequence":2}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	dir := t.TempDir()
	blocksFile := filepath.Join(dir, "blocks.json")
	if err := os.WriteFile(blocksFile, []byte(`[{"type":"callout","tone":"info","body":"Ready"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	formFile := filepath.Join(dir, "form.json")
	if err := os.WriteFile(formFile, []byte(`{"title":"Deploy","fields":[{"name":"env","label":"Env","type":"text","required":true}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runCapture(t, []string{
		"topic", "message", "post", "t-1",
		"--blocks-file", blocksFile,
		"--form-file", formFile,
		"--card", "app:app-1:compact",
		"--card", "cluster:cls-2",
		"--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	rawBlocks, ok := req.Body["blocks"].([]any)
	if !ok || len(rawBlocks) != 4 {
		t.Fatalf("blocks = %#v, want 4 entries", req.Body["blocks"])
	}
	formBlock, _ := rawBlocks[1].(map[string]any)
	if formBlock["type"] != "form" {
		t.Fatalf("form block missing inferred type: %#v", formBlock)
	}
	appCard, _ := rawBlocks[2].(map[string]any)
	if appCard["type"] != "entity_card" || appCard["kind"] != "app" || appCard["target_id"] != "app-1" || appCard["size"] != "compact" {
		t.Fatalf("unexpected app card: %#v", appCard)
	}
	clusterCard, _ := rawBlocks[3].(map[string]any)
	if clusterCard["kind"] != "cluster" || clusterCard["target_id"] != "cls-2" {
		t.Fatalf("unexpected cluster card: %#v", clusterCard)
	}
}

func TestTopicMessagePostRejectsEmptyPayloadAndBadCard(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	if _, _, code := runCapture(t, []string{
		"topic", "message", "post", "t-1", "--config", configPath, "--output", "json",
	}); code == cli.ExitOK {
		t.Fatal("expected usage error when no body, blocks, form, card, or attach flag is provided")
	}

	if _, _, code := runCapture(t, []string{
		"topic", "message", "post", "t-1", "--card", "invalid", "--config", configPath, "--output", "json",
	}); code == cli.ExitOK {
		t.Fatal("expected usage error for malformed --card flag")
	}
}
