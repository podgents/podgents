package toolchain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

func mcpBindings() []McpBinding {
	return []McpBinding{
		{ConnectionID: "22222222-2222-4222-8222-222222222222", Name: "内部 工具", Endpoint: "http://127.0.0.1:18911/mcp", Transport: "http", Secret: "first-secret"},
		{ConnectionID: "11111111-1111-4111-8111-111111111111", Name: "docs", Endpoint: "https://mcp.example.com/mcp"},
	}
}

// TestResolveMcpIsDeterministic numbers bindings by connection_id and keeps
// names and token env names stable across retries, resumes, and diagnostics.
func TestResolveMcpIsDeterministic(t *testing.T) {
	first, err := ResolveMcp(mcpBindings())
	if err != nil {
		t.Fatalf("ResolveMcp: %v", err)
	}
	reversed := mcpBindings()
	reversed[0], reversed[1] = reversed[1], reversed[0]
	second, err := ResolveMcp(reversed)
	if err != nil {
		t.Fatalf("ResolveMcp(reversed): %v", err)
	}
	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("servers = %d/%d, want 2", len(first), len(second))
	}
	for i := range first {
		if first[i].Name != second[i].Name || first[i].TokenEnv != second[i].TokenEnv {
			t.Fatalf("index %d not stable: %+v vs %+v", i, first[i], second[i])
		}
	}
	// Connection 1111… sorts first with no secret, so it has no token env; 2222… gets the token variable.
	if first[0].Name != "podgents_docs_11111111" || first[0].TokenEnv != "" {
		t.Fatalf("first server = %+v", first[0])
	}
	if first[1].TokenEnv != "PODGENTS_MCP_2_TOKEN" {
		t.Fatalf("second token env = %q", first[1].TokenEnv)
	}
	if first[1].Name != "podgents_mcp_22222222" {
		t.Fatalf("chinese name must fall back to mcp slug, got %q", first[1].Name)
	}
	for _, server := range first {
		for _, r := range server.Name {
			if !(r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
				t.Fatalf("server name %q has a character Pi/Codex reject: %q", server.Name, r)
			}
		}
	}
	if strings.Contains(first[1].String(), "first-secret") {
		t.Fatal("McpServer.String must not leak the secret")
	}
}

func TestResolveMcpRejectsUnsupportedTransportAndEndpoint(t *testing.T) {
	if _, err := ResolveMcp([]McpBinding{{ConnectionID: "c1", Endpoint: "http://x/mcp", Transport: "sse"}}); !errors.Is(err, ErrMcpTransportUnsupported) {
		t.Fatalf("sse transport must be rejected explicitly, got %v", err)
	}
	if _, err := ResolveMcp([]McpBinding{{ConnectionID: "c1", Endpoint: "ftp://x/mcp"}}); !errors.Is(err, ErrMcpEndpointInvalid) {
		t.Fatalf("non-http endpoint must be rejected, got %v", err)
	}
	if _, err := ResolveMcp([]McpBinding{{ConnectionID: "c1", Endpoint: "http://user:pass@x/mcp?token=abc"}}); err != nil {
		t.Fatalf("http endpoint should be accepted: %v", err)
	}
}

// TestPrepareClaudeConfigKeepsSecretOutOfFiles verifies the config contains only placeholders and is deleted after the run.
func TestPrepareClaudeConfigKeepsSecretOutOfFiles(t *testing.T) {
	servers, err := ResolveMcp(mcpBindings())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mcpDir := filepath.Join(dir, "mcp")
	req := Request{Dir: filepath.Join(dir, "work"), Mcp: servers, McpDir: mcpDir}
	if err := os.MkdirAll(req.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	plan, err := prepareMcp(tools.ClaudeCode, req, "run-1")
	if err != nil {
		t.Fatalf("prepareMcp: %v", err)
	}
	if plan.file != filepath.Join(mcpDir, "claude-run-1.json") {
		t.Fatalf("config path = %q", plan.file)
	}
	data, err := os.ReadFile(plan.file)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(data), "first-secret") {
		t.Fatal("secret must never be written into the MCP config file")
	}
	if !strings.Contains(string(data), "Bearer ${PODGENTS_MCP_2_TOKEN}") {
		t.Fatalf("config must use the env placeholder, got %s", data)
	}
	var payload struct {
		McpServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("config is not valid JSON: %v", err)
	}
	if payload.McpServers["podgents_docs_11111111"].Type != "http" {
		t.Fatalf("transport type = %q", payload.McpServers["podgents_docs_11111111"].Type)
	}
	if info, err := os.Stat(plan.file); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode = %v (err %v), want 0600", info.Mode().Perm(), err)
	}
	if len(plan.env) != 1 || plan.env[0] != "PODGENTS_MCP_2_TOKEN=first-secret" {
		t.Fatalf("env = %v", plan.env)
	}
	plan.cleanup()
	if _, err := os.Stat(plan.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config file must be removed after the run: %v", err)
	}
	entries, err := os.ReadDir(mcpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("mcp dir must not keep temp files: %v", entries)
	}
}

// TestMergePiConfigKeepsAndRestoresExistingFile verifies existing project config is merged and restored byte-for-byte after the run.
func TestMergePiConfigKeepsAndRestoresExistingFile(t *testing.T) {
	servers, err := ResolveMcp(mcpBindings())
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	piDir := filepath.Join(work, ".pi")
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		t.Fatal(err)
	}
	original := []byte("{\n  \"mcpServers\": {\"mine\": {\"url\": \"http://127.0.0.1:9/mcp\"}}\n}\n")
	if err := os.WriteFile(filepath.Join(piDir, "mcp.json"), original, 0o600); err != nil {
		t.Fatal(err)
	}
	path, cleanup, err := mergePiMcpConfig(work, servers)
	if err != nil {
		t.Fatalf("mergePiMcpConfig: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "first-secret") {
		t.Fatal("secret must never be written into the pi config")
	}
	var payload struct {
		McpServers map[string]struct {
			URL      string            `json:"url"`
			Exposure string            `json:"exposure"`
			Headers  map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("merged config is not valid JSON: %v", err)
	}
	if _, ok := payload.McpServers["mine"]; !ok {
		t.Fatal("existing project server must be preserved")
	}
	entry, ok := payload.McpServers["podgents_mcp_22222222"]
	if !ok {
		t.Fatalf("injected server missing: %s", data)
	}
	if entry.Exposure != "direct" {
		t.Fatalf("pi exposure = %q, want direct so the model can call the tool", entry.Exposure)
	}
	if entry.Headers["Authorization"] != "Bearer ${PODGENTS_MCP_2_TOKEN}" {
		t.Fatalf("pi headers = %v", entry.Headers)
	}
	cleanup()
	restored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("original must be restored: %v", err)
	}
	if string(restored) != string(original) {
		t.Fatalf("restored bytes differ:\n%s", restored)
	}
}

func TestMergePiConfigRemovesFileAndDirWhenAbsent(t *testing.T) {
	servers, err := ResolveMcp(mcpBindings())
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	path, cleanup, err := mergePiMcpConfig(work, servers)
	if err != nil {
		t.Fatalf("mergePiMcpConfig: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config must exist during the run: %v", err)
	}
	cleanup()
	if _, err := os.Stat(filepath.Join(work, ".pi")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created .pi dir must be removed: %v", err)
	}
}

func TestMergePiConfigRejectsInvalidExistingJSON(t *testing.T) {
	servers, _ := ResolveMcp(mcpBindings())
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	broken := []byte("{not json")
	path := filepath.Join(work, ".pi", "mcp.json")
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mergePiMcpConfig(work, servers); !errors.Is(err, ErrMcpConfigConflict) {
		t.Fatalf("invalid project config must fail explicitly, got %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(broken) {
		t.Fatalf("invalid file must be left untouched: %s err=%v", data, err)
	}
}

// TestMergePiConfigConvergesAfterCrashResidue verifies valid .pi/mcp.json residue
// from a crash can be merged and restored on the next run.
func TestMergePiConfigConvergesAfterCrashResidue(t *testing.T) {
	servers, _ := ResolveMcp(mcpBindings())
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	residue := []byte("{\n  \"mcpServers\": {\n    \"podgents_docs_11111111\": {\n      \"url\": \"http://127.0.0.1:1/mcp\",\n      \"type\": \"http\",\n      \"exposure\": \"direct\"\n    }\n  }\n}\n")
	path := filepath.Join(work, ".pi", "mcp.json")
	if err := os.WriteFile(path, residue, 0o600); err != nil {
		t.Fatal(err)
	}
	merged, cleanup, err := mergePiMcpConfig(work, servers)
	if err != nil {
		t.Fatalf("valid residue must not hard-fail: %v", err)
	}
	data, _ := os.ReadFile(merged)
	if !strings.Contains(string(data), "https://mcp.example.com/mcp") {
		t.Fatalf("residue must be replaced by the current binding: %s", data)
	}
	cleanup()
	restored, _ := os.ReadFile(path)
	if string(restored) != string(residue) {
		t.Fatalf("residue restored as-is:\n%s", restored)
	}
}

func TestProbeMcpClassifiesFailures(t *testing.T) {
	var mu sync.Mutex
	seenAuth := ""
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenAuth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"podgents-probe","result":{"protocolVersion":"2025-06-18"}}`))
	}))
	defer okServer.Close()
	sseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n\n"))
	}))
	defer sseServer.Close()
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer unauthorized.Close()
	notMcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	}))
	defer notMcp.Close()
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()

	secret := "probe-secret-value"
	cases := []struct {
		name    string
		server  McpServer
		wantErr error
	}{
		{"ok", McpServer{Name: "a", Endpoint: okServer.URL, TokenEnv: "PODGENTS_MCP_1_TOKEN", Secret: secret}, nil},
		{"sse", McpServer{Name: "b", Endpoint: sseServer.URL}, nil},
		{"unauthorized", McpServer{Name: "c", Endpoint: unauthorized.URL}, ErrMcpUnauthorized},
		{"forbidden", McpServer{Name: "c", Endpoint: unauthorized.URL, TokenEnv: "PODGENTS_MCP_1_TOKEN", Secret: secret}, ErrMcpUnauthorized},
		{"not-mcp", McpServer{Name: "d", Endpoint: notMcp.URL}, ErrMcpUnavailable},
		{"unreachable", McpServer{Name: "e", Endpoint: closedURL}, ErrMcpUnreachable},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := ProbeMcp(context.Background(), []McpServer{test.server}, time.Second)
			if test.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("error = %v, want %v", err, test.wantErr)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatal("probe error must not contain the connection secret")
			}
		})
	}
	mu.Lock()
	defer mu.Unlock()
	if seenAuth != "Bearer "+secret {
		t.Fatalf("probe must send the bearer token, got %q", seenAuth)
	}
}

func TestPrepareMcpForCodexWritesNoFile(t *testing.T) {
	servers, _ := ResolveMcp(mcpBindings())
	work := t.TempDir()
	plan, err := prepareMcp(tools.Codex, Request{Dir: work, Mcp: servers, McpDir: t.TempDir()}, "run-2")
	if err != nil {
		t.Fatalf("prepareMcp: %v", err)
	}
	if plan.file != "" {
		t.Fatalf("codex must not use a config file, got %q", plan.file)
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("codex run must not write into the working directory: %v", entries)
	}
}

// TestSweepMcpConfigDirRemovesOnlyOwnFiles verifies restart cleanup removes only files written by this layer and leaves others untouched.
func TestSweepMcpConfigDirRemovesOnlyOwnFiles(t *testing.T) {
	dir := t.TempDir()
	own := []string{"claude-run-1.json", ".podgents-mcp-123456"}
	foreign := []string{"notes.json", "pi-keep.json"}
	for _, name := range append(own, foreign...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := SweepMcpConfigDir(dir)
	if err != nil || removed != len(own) {
		t.Fatalf("sweep = %d, %v; want %d", removed, err, len(own))
	}
	for _, name := range own {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s must be swept", name)
		}
	}
	for _, name := range foreign {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s must be kept: %v", name, err)
		}
	}
	if removed, err := SweepMcpConfigDir(filepath.Join(dir, "missing")); err != nil || removed != 0 {
		t.Fatalf("missing dir must be a no-op: %d %v", removed, err)
	}
}

// TestPrepareMcpWithoutBindingsWritesNothing verifies no bindings means no files are written and the working directory is unchanged.
func TestPrepareMcpWithoutBindingsWritesNothing(t *testing.T) {
	work := t.TempDir()
	mcpDir := filepath.Join(t.TempDir(), "mcp")
	for _, tool := range []tools.Tool{tools.ClaudeCode, tools.Codex, tools.Pi} {
		plan, err := prepareMcp(tool, Request{Dir: work, McpDir: mcpDir}, "run-3")
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if plan.file != "" || len(plan.env) != 0 {
			t.Fatalf("%s: unexpected plan %+v", tool, plan)
		}
		plan.cleanup()
	}
	if entries, err := os.ReadDir(work); err != nil || len(entries) != 0 {
		t.Fatalf("working directory must stay untouched: %v %v", entries, err)
	}
	if _, err := os.Stat(mcpDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mcp dir must not be created without bindings: %v", err)
	}
}
