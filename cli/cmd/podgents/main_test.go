package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

func TestRequireEndpointSurfacesCorruptConfigInsteadOfNotConfigured(t *testing.T) {
	dir := t.TempDir()
	corruptPath := filepath.Join(dir, "cli.json")
	if err := os.WriteFile(corruptPath, []byte("{not-valid-json"), 0o600); err != nil {
		t.Fatalf("write corrupt config: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := runWithIO(
		[]string{"workspace", "list", "--config", corruptPath, "--output", "json"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		func(string) string { return "" },
	)
	if code != cli.ExitLocal {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, cli.ExitLocal, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "not_configured") {
		t.Fatalf("corrupt config must not be disguised as not_configured: stdout=%q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "parse cli config") {
		t.Fatalf("expected parse error in stderr, got %q", stderr.String())
	}

	// Missing config file still reports not_configured (ExitUsage).
	missingPath := filepath.Join(dir, "missing.json")
	stdout.Reset()
	stderr.Reset()
	code = runWithIO(
		[]string{"workspace", "list", "--config", missingPath, "--output", "json"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		func(string) string { return "" },
	)
	if code != cli.ExitUsage {
		t.Fatalf("missing config exit = %d, want %d (stdout=%q stderr=%q)", code, cli.ExitUsage, stdout.String(), stderr.String())
	}

	// --config takes precedence over PODGENTS_CLI_CONFIG, XDG_CONFIG_HOME, HOME, and USERPROFILE.
	stdout.Reset()
	stderr.Reset()
	code = runWithIO(
		[]string{"workspace", "list", "--config", corruptPath, "--output", "json"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		func(key string) string {
			switch key {
			case "PODGENTS_CLI_CONFIG":
				return missingPath
			case "XDG_CONFIG_HOME", "HOME", "USERPROFILE":
				return dir
			default:
				return ""
			}
		},
	)
	if code != cli.ExitLocal || !strings.Contains(stderr.String(), "parse cli config") {
		t.Fatalf("--config must override env config vars: code=%d stderr=%q", code, stderr.String())
	}
}

func TestEventWatchBackoffResetsAfterConnectionAndCapsAtMax(t *testing.T) {
	var sleeps []time.Duration
	origSleep := streamSleep
	streamSleep = func(d time.Duration) {
		sleeps = append(sleeps, d)
	}
	defer func() { streamSleep = origSleep }()

	// Sequence of responses:
	// 1-6: HTTP 503 (tests exponential backoff capping at 30s: 1s, 2s, 4s, 8s, 16s, 30s)
	// 7:   HTTP 200 with stream.reset (successful connection resets backoff and attempts)
	// 8:   HTTP 503 (must back off starting from 1s again)
	// 9:   HTTP 200 with event frame then EOF (connected=true resets backoff to 1s)
	// 10:  HTTP 403 (terminates watch cleanly)
	var reqCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqCount.Add(1)
		switch {
		case n <= 6:
			w.WriteHeader(http.StatusServiceUnavailable)
		case n == 7:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, "event: stream.reset\ndata: {\"reason\":\"lag\",\"latest_sequence\":10}\n\n")
		case n == 8:
			w.WriteHeader(http.StatusServiceUnavailable)
		case n == 9:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, "id: 11\nevent: topic.created\ndata: {\"ok\":true}\n\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"code":"forbidden","message_key":"error.forbidden"}}`)
		}
	}))
	defer server.Close()

	var stdout, stderr bytes.Buffer
	code := runWithIO(
		[]string{"event", "watch", "--workspace", "ws-1", "--reconnect", "10", "--output", "json"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		func(key string) string {
			switch key {
			case "PODGENTS_SERVER":
				return server.URL
			case "PODGENTS_TOKEN":
				return "tok-test"
			default:
				return ""
			}
		},
	)
	if code != cli.ExitRejected {
		t.Fatalf("exit = %d, want %d (stderr=%q)", code, cli.ExitRejected, stderr.String())
	}
	want := []time.Duration{
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		// After req #7 (stream.reset), req #8 fails -> backoff reset to 1s.
		1 * time.Second,
		// After req #9 (connected 200 + event + EOF), backoff reset to 1s again.
		1 * time.Second,
	}
	if len(sleeps) != len(want) {
		t.Fatalf("sleeps = %v, want %v", sleeps, want)
	}
	for i := range want {
		if sleeps[i] != want[i] {
			t.Fatalf("sleep[%d] = %s, want %s (all=%v)", i, sleeps[i], want[i], sleeps)
		}
	}
}
