package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestIntegrationAndAlertChannelCLICommands(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/workspaces/ws-1/agents/agent-1/integrations":
			if req.Method == http.MethodGet {
				return http.StatusOK, nil, `{"items":[{"id":"int-1","provider":"feishu","name":"Feishu Ops","enabled":true,"connection_mode":"websocket","status":"connected"}],"providers":[]}`
			}
			return http.StatusCreated, nil, `{"id":"int-1","provider":"feishu","name":"Feishu Ops"}`
		case "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1/threads":
			return http.StatusOK, nil, `{"items":[{"id":"thr-1","chat_type":"p2p","external_chat_id":"oc_1","topic_id":"top-1","active":true}]}`
		default:
			return http.StatusOK, nil, `{"ok":true,"id":"res-1"}`
		}
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	cfgFile := filepath.Join(t.TempDir(), "cfg.json")
	if err := os.WriteFile(cfgFile, []byte(`{"app_id":"cli_a1","region":"feishu"}`), 0600); err != nil {
		t.Fatal(err)
	}
	secFile := filepath.Join(t.TempDir(), "sec.json")
	if err := os.WriteFile(secFile, []byte(`{"app_secret":"sec_123"}`), 0600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		args       []string
		wantMethod string
		wantPath   string
	}{
		{
			args:       []string{"integration", "catalog"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/workspaces/ws-1/integrations/catalog",
		},
		{
			args:       []string{"integration", "list", "agent-1"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations",
		},
		{
			args:       []string{"integration", "create", "agent-1", "--provider", "feishu", "--name", "Feishu Ops", "--mode", "websocket", "--config-file", cfgFile, "--secrets-file", secFile, "--skip-verify"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations",
		},
		{
			args:       []string{"integration", "update", "agent-1", "int-1", "--disable"},
			wantMethod: http.MethodPatch,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1",
		},
		{
			args:       []string{"integration", "test", "agent-1", "int-1", "--receive-id", "oc_1"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1/test",
		},
		{
			args:       []string{"integration", "reconnect", "agent-1", "int-1"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1/reconnect",
		},
		{
			args:       []string{"integration", "send", "self", "int-1", "--title", "Deploy Done", "--text", "Release v2 live", "--format", "card"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/agents/self/integrations/int-1/send",
		},
		{
			args:       []string{"integration", "threads", "agent-1", "int-1"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1/threads",
		},
		{
			args:       []string{"integration", "unbind-thread", "agent-1", "int-1", "thr-1"},
			wantMethod: http.MethodDelete,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1/threads/thr-1",
		},
		{
			args:       []string{"integration", "delete", "agent-1", "int-1", "--yes"},
			wantMethod: http.MethodDelete,
			wantPath:   "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1",
		},
		{
			args:       []string{"alert", "channel", "create", "--type", "feishu", "--name", "On-call Feishu", "--config-file", cfgFile, "--secrets-file", secFile},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/channels",
		},
		{
			args:       []string{"alert", "channel", "test", "ch-feishu-1"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/channels/ch-feishu-1/test",
		},
		{
			args:       []string{"alert", "channel", "delete", "ch-feishu-1", "--yes"},
			wantMethod: http.MethodDelete,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/channels/ch-feishu-1",
		},
	}

	for _, tc := range cases {
		args := append(tc.args, "--workspace", "ws-1", "--config", configPath, "--output", "json")
		stdout, stderr, code := runCapture(t, args)
		if code != cli.ExitOK {
			t.Fatalf("%v exit = %d stdout=%s stderr=%s", tc.args, code, stdout, stderr)
		}
		req := lastRequest(t, rec)
		if req.Method != tc.wantMethod || req.Path != tc.wantPath {
			t.Fatalf("%v request = %s %s, want %s %s", tc.args, req.Method, req.Path, tc.wantMethod, tc.wantPath)
		}
	}
}
