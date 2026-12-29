package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestDirectModelCLICommands(t *testing.T) {
	rec := &recorder{}
	rec.handler = func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"superadmin"}]}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/direct-models":
			return http.StatusOK, nil, `{"default_runtime_kind":"machine","default_machine_id":"m-1","default_tool":"claude-code","default_thinking_level":"high","default_fast_mode":false,"default_model_id":"opus","models":[]}`
		case req.Method == http.MethodPut && req.Path == "/api/v1/workspaces/ws-1/direct-models":
			return http.StatusOK, nil, `{"default_runtime_kind":"machine","default_machine_id":"m-1","default_tool":"claude-code","default_thinking_level":"high","default_fast_mode":false,"default_model_id":"opus","models":[]}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/topics":
			return http.StatusCreated, nil, `{"id":"t-1","title":"Direct","visibility":"public","mode":"free","status":"todo"}`
		case req.Method == http.MethodPatch && req.Path == "/api/v1/workspaces/ws-1/topics/t-1":
			return http.StatusOK, nil, `{"id":"t-1","title":"Direct","visibility":"public","mode":"free","status":"todo"}`
		default:
			return http.StatusNotFound, nil, `{"code":"not_found"}`
		}
	}
	srv := rec.serve(t)
	defer srv.Close()

	configPath := writeConfig(t, srv.URL, "ts_sess_test")
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "direct.json")
	bodyFile := filepath.Join(dir, "msg.md")
	if err := os.WriteFile(cfgFile, []byte(`{"default_runtime_kind":"machine","models":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bodyFile, []byte("hello model"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, stderr, code := runCapture(t, []string{"direct-model", "get", "--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("direct-model get failed (%d): %s", code, stderr)
	}
	if _, stderr, code := runCapture(t, []string{"direct-model", "set", "--file", cfgFile, "--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("direct-model set failed (%d): %s", code, stderr)
	}
	if _, stderr, code := runCapture(t, []string{"topic", "create",
		"--visibility", "public", "--mode", "free", "--body-file", bodyFile,
		"--direct-model-preset", "opus", "--direct-thinking", "xhigh", "--direct-fast",
		"--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("topic create with direct model failed (%d): %s", code, stderr)
	}
	if _, stderr, code := runCapture(t, []string{"topic", "update", "t-1",
		"--direct-model", "gpt-5.4", "--direct-tool", "codex",
		"--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("topic update with direct model failed (%d): %s", code, stderr)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	var apiReqs []recordedRequest
	for _, r := range rec.requests {
		if r.Path != "/api/v1/auth/session" {
			apiReqs = append(apiReqs, r)
		}
	}
	if len(apiReqs) != 4 {
		t.Fatalf("recorded %d API requests, want 4", len(apiReqs))
	}
	createDM, _ := apiReqs[2].Body["direct_model"].(map[string]any)
	if createDM["preset_id"] != "opus" || createDM["thinking_level"] != "xhigh" || createDM["fast_mode"] != true {
		t.Fatalf("unexpected topic create direct_model payload: %#v", createDM)
	}
	updateDM, _ := apiReqs[3].Body["direct_model"].(map[string]any)
	if updateDM["model"] != "gpt-5.4" || updateDM["tool"] != "codex" {
		t.Fatalf("unexpected topic update direct_model payload: %#v", updateDM)
	}
}
