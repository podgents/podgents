package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/toolchain"
)

// Agent platform access goes through the podgents CLI:
// the environment carries the CLI's own variables (PODGENTS_SERVER / PODGENTS_TOKEN), and the CLI directory is added to PATH.

type cliChannelClient struct {
	fakeControlPlane
	baseURL string
}

func (c *cliChannelClient) APIBaseURL() string { return c.baseURL }

// TestRunCredentialEnvUsesCLIContract verifies that one run credential is passed to the CLI
// using the variable names the CLI reads, with no separate "HTTP channel" variables.
func TestRunCredentialEnvUsesCLIContract(t *testing.T) {
	executor, _ := newTestExecutor(t, &cliChannelClient{baseURL: "http://127.0.0.1:18080/"}, &recordingEngine{})
	lease := testLease("ws-1")
	lease.RunToken = "run-token-1"

	env := executor.runCredentialEnv(lease, "ws-1")
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PODGENTS_SERVER=http://127.0.0.1:18080") {
		t.Fatalf("env must carry the CLI server variable: %v", env)
	}
	if !strings.Contains(joined, "PODGENTS_TOKEN=run-token-1") {
		t.Fatalf("env must carry the CLI token variable: %v", env)
	}
	// The CLI resolves the workspace from this variable: a run credential cannot read the session endpoint.
	if !strings.Contains(joined, "PODGENTS_WORKSPACE=ws-1") {
		t.Fatalf("env must carry the workspace: %v", env)
	}
	for _, legacy := range []string{"PODGENTS_API_URL", "PODGENTS_RUN_TOKEN"} {
		if strings.Contains(joined, legacy) {
			t.Fatalf("%s 应已移除，Agent 不再走 HTTP 通道：%v", legacy, env)
		}
	}
}

// TestRunCredentialEnvRequiresBothParts covers fail-closed behavior: without a token or control-plane URL
// nothing is injected, with no fallback that would let an agent call the platform without credentials.
func TestRunCredentialEnvRequiresBothParts(t *testing.T) {
	executor, _ := newTestExecutor(t, &cliChannelClient{baseURL: "http://127.0.0.1:18080"}, &recordingEngine{})
	lease := testLease("ws-1")
	if env := executor.runCredentialEnv(lease, "ws-1"); env != nil {
		t.Fatalf("缺令牌时不应注入：%v", env)
	}
	lease.RunToken = "run-token-1"
	noBase := &Executor{client: &fakeControlPlane{}}
	if env := noBase.runCredentialEnv(lease, "ws-1"); env != nil {
		t.Fatalf("缺控制端地址时不应注入：%v", env)
	}
	if env := executor.runCredentialEnv(nil, "ws-1"); env != nil {
		t.Fatalf("无租约时不应注入：%v", env)
	}
	// The token appears only in the child process environment; callers ensure it is not logged or recorded,
	// and this test fixes the shape that it is returned only as an environment variable.
	if env := executor.runCredentialEnv(lease, "ws-1"); len(env) != 3 {
		t.Fatalf("env = %v, want exactly three entries", env)
	}
}

// TestCLIDirResolution covers the CLI directory: add its directory to PATH only after resolving it to a file;
// if it cannot be resolved, keep it empty rather than adding the current directory.
func TestCLIDirResolution(t *testing.T) {
	dir := t.TempDir()
	cliPath := filepath.Join(dir, "podgents")
	if err := os.WriteFile(cliPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	executor := &Executor{opts: Options{CLIPath: cliPath}}
	if got := executor.cliDir(); got != dir {
		t.Fatalf("cliDir = %q, want %q", got, dir)
	}
	empty := &Executor{}
	if got := empty.cliDir(); got != "" {
		t.Fatalf("cliDir = %q, want empty (不能把当前目录放进 PATH)", got)
	}
}

// TestStartRequestCarriesCLIDir verifies the injection point: the CLI directory
// actually reaches the tool process layer with the start request.
func TestStartRequestCarriesCLIDir(t *testing.T) {
	dir := t.TempDir()
	cliPath := filepath.Join(dir, "podgents")
	if err := os.WriteFile(cliPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	client := &cliChannelClient{baseURL: "http://127.0.0.1:18080"}
	engine := &recordingEngine{session: newFakeSession()}
	executor, _ := newTestExecutorWithOptions(t, client, engine, Options{CLIPath: cliPath})
	lease := testLease("ws-1")
	lease.RunToken = "run-token-1"

	engine.session.(*fakeSession).events <- Event{Kind: toolchain.EventTurnCompleted}
	engine.session.(*fakeSession).finish(nil)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := executor.runLease(ctx, lease); err != nil {
		t.Fatalf("runLease: %v", err)
	}
	requests := engine.started()
	if len(requests) != 1 {
		t.Fatalf("start requests = %d, want 1", len(requests))
	}
	if requests[0].CLIDir != dir {
		t.Fatalf("CLIDir = %q, want %q", requests[0].CLIDir, dir)
	}
	joined := strings.Join(requests[0].Env, "\n")
	if !strings.Contains(joined, "PODGENTS_TOKEN=run-token-1") {
		t.Fatalf("start request must carry the CLI token: %v", requests[0].Env)
	}
}

