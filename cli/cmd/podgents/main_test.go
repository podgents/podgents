package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func sessionServer(t *testing.T, workspaces string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/session" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"user":{"id":"u1"},"workspaces":` + workspaces + `}`))
	}))
}

// invocationFor builds a minimal output-only invocation for testing --workspace resolution.
func invocationFor(serverURL, explicit string) *invocation {
	messages := cli.NewMessages(cli.LangEN)
	flags := cli.NewFlagSet(cli.FlagDef{Name: "workspace", Kind: cli.FlagString})
	if explicit != "" {
		_ = flags.Parse([]string{"--workspace", explicit})
	}
	return &invocation{
		out:      cli.NewOutput("json", messages, io.Discard, io.Discard),
		messages: messages, flags: flags,
		endpoint: cli.Endpoint{URL: serverURL, Token: "t"},
	}
}

// TestResolveWorkspaceFromRunEnvironment covers run credentials: the daemon injects the run's
// workspace, and the CLI must use it instead of the session endpoint, which rejects run credentials.
func TestResolveWorkspaceFromRunEnvironment(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	messages := cli.NewMessages(cli.LangEN)
	inv := &invocation{
		out:      cli.NewOutput("json", messages, io.Discard, io.Discard),
		messages: messages, flags: cli.NewFlagSet(cli.FlagDef{Name: "workspace", Kind: cli.FlagString}),
		endpoint: cli.Endpoint{URL: server.URL, Token: "trc_run"},
		env:      func(key string) string { return map[string]string{"PODGENTS_WORKSPACE": "ws-run"}[key] },
	}
	id, err := inv.resolveWorkspace()
	if err != nil || id != "ws-run" {
		t.Fatalf("workspace = %q err=%v, want ws-run", id, err)
	}
	if called {
		t.Fatal("run credentials must not call the session endpoint")
	}
}

func TestResolveWorkspaceSingleAndMultiple(t *testing.T) {
	single := sessionServer(t, `[{"id":"ws-1","name":"one","role":"member","member_count":1}]`)
	defer single.Close()
	if id, err := invocationFor(single.URL, "").resolveWorkspace(); err != nil || id != "ws-1" {
		t.Fatalf("single workspace should resolve, got %q err=%v", id, err)
	}

	multiple := sessionServer(t, `[{"id":"ws-1","name":"one","role":"member","member_count":1},{"id":"ws-2","name":"two","role":"member","member_count":1}]`)
	defer multiple.Close()
	if _, err := invocationFor(multiple.URL, "").resolveWorkspace(); err == nil {
		t.Fatal("multiple workspaces must require an explicit --workspace")
	}
	if id, err := invocationFor(multiple.URL, "ws-2").resolveWorkspace(); err != nil || id != "ws-2" {
		t.Fatalf("explicit workspace should be used, got %q err=%v", id, err)
	}
}
