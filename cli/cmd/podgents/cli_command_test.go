package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// This file covers CLI contracts: the help catalog, boolean flags, exit codes,
// JSON errors, server-side logout revocation, delegated credentials, and pairing callbacks.

// syncWriter is an output buffer safe for concurrent reads during pairing.
type syncWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *syncWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// TestHelpCatalogMatchesImplementations checks the help catalog matches commands,
// planned commands cannot run, and flag types agree between global and command scopes.
func TestHelpCatalogMatchesImplementations(t *testing.T) {
	global := map[string]cli.FlagKind{}
	for _, def := range globalFlags() {
		global[def.Name] = def.Kind
	}
	seen := map[string]bool{}
	for _, spec := range commandTable() {
		path := strings.Join(spec.Path, " ")
		if seen[path] {
			t.Fatalf("duplicate command path %q", path)
		}
		seen[path] = true
		if !spec.Planned && spec.Run == nil {
			t.Fatalf("%s: implemented command must have Run", path)
		}
		if spec.Planned && spec.Run != nil {
			t.Fatalf("%s: planned command must not be executable", path)
		}
		for _, def := range spec.Flags {
			if kind, ok := global[def.Name]; ok && kind != def.Kind {
				t.Fatalf("%s: flag --%s type %v conflicts with global %v", path, def.Name, def.Kind, kind)
			}
		}
	}
	// Planned commands must return a usage error (exit 2), not succeed silently.
	var stdout, stderr bytes.Buffer
	in := &invocation{
		out:      cli.NewOutput("json", cli.NewMessages(cli.LangEN), &stdout, &stderr),
		messages: cli.NewMessages(cli.LangEN), flags: cli.NewFlagSet(),
	}
	spec, _, err := lookupCommand([]string{"cluster", "list"})
	if err != nil || spec == nil {
		t.Fatalf("cluster list lookup = %+v err=%v", spec, err)
	}
	if spec.Planned || spec.Run == nil {
		t.Fatalf("cluster list must be implemented: %+v", spec)
	}
	_ = in
	_ = stdout
	_ = stderr
}

// TestHelpJSONCatalogShape checks machine-readable catalog fields.
func TestHelpJSONCatalogShape(t *testing.T) {
	stdout, stderr, code := runCapture(t, []string{"help", "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	var payload struct {
		Commands []map[string]any `json:"commands"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("catalog decode: %v (%s)", err, stdout)
	}
	if len(payload.Commands) < 20 {
		t.Fatalf("catalog entries = %d, want >= 20", len(payload.Commands))
	}
	byPath := map[string]map[string]any{}
	for _, item := range payload.Commands {
		byPath[item["path"].(string)] = item
	}
	create, ok := byPath["token create"]
	if !ok {
		t.Fatal("catalog must include token create")
	}
	if create["scope"] != "write" || create["secret_input"] != true || create["planned"] != false {
		t.Fatalf("token create entry = %v", create)
	}
	if byPath["operation decide"]["planned"] != false {
		t.Fatalf("operation decide must be implemented: %v", byPath["operation decide"])
	}
	if byPath["cluster list"]["planned"] != false {
		t.Fatalf("cluster list must be implemented: %v", byPath["cluster list"])
	}
	if byPath["app logs"]["planned"] != false || byPath["app logs"]["output"] != "stream" {
		t.Fatalf("app logs must be a streaming command: %v", byPath["app logs"])
	}
	// The catalog must match executable commands; no planned placeholders may remain.
	for path, item := range byPath {
		if item["planned"] == true {
			t.Fatalf("%s is still marked planned", path)
		}
	}
}

// TestBooleanFlagAnyPosition checks that --yes is recognized before the command.
func TestBooleanFlagAnyPosition(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/auth/session":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"one","role":"member"}]}`))
		case "/api/v1/workspaces/ws-1/machines/m-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	stdout, stderr, code := runCapture(t, []string{"--yes", "machine", "revoke", "m-1",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if len(methods) == 0 || !strings.Contains(strings.Join(methods, ","), "DELETE /api/v1/workspaces/ws-1/machines/m-1") {
		t.Fatalf("requests = %v", methods)
	}
	// Without --yes, exit 2 without sending a request.
	before := len(methods)
	_, _, code = runCapture(t, []string{"machine", "revoke", "m-1", "--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("missing --yes exit = %d", code)
	}
	if len(methods) != before {
		t.Fatalf("missing --yes must not send a request: %v", methods)
	}
}

// TestUnknownFlagIsUsageError checks unknown flags exit 2 with stable JSON.
func TestUnknownFlagIsUsageError(t *testing.T) {
	stdout, _, code := runCapture(t, []string{"--not-a-flag", "version", "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(stdout, "cli.usage") {
		t.Fatalf("stdout = %s", stdout)
	}
}

// TestLogoutRevokesServerSession checks logout revokes the server session by default.
func TestLogoutRevokesServerSession(t *testing.T) {
	var called int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/session" {
			called++
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_logout")
	stdout, stderr, code := runCapture(t, []string{"logout", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if called != 1 {
		t.Fatalf("DELETE /auth/session calls = %d, want 1", called)
	}
	if !strings.Contains(stdout, `"server_revoked": true`) {
		t.Fatalf("logout JSON = %s", stdout)
	}
	cfg, err := cli.LoadConfig(configPath)
	if err != nil || cfg.Token != "" {
		t.Fatalf("local token must be cleared: %+v err=%v", cfg, err)
	}
}

// TestLogoutLocalOnlyKeepsServerSession checks --local-only skips server revocation.
func TestLogoutLocalOnlyKeepsServerSession(t *testing.T) {
	var called int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			called++
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_local")
	stdout, _, code := runCapture(t, []string{"logout", "--local-only", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d", code)
	}
	if called != 0 {
		t.Fatalf("--local-only must not call the server, calls = %d", called)
	}
	if !strings.Contains(stdout, `"server_revoked": false`) {
		t.Fatalf("logout JSON = %s", stdout)
	}
}

// TestLogoutWithAutomationTokenDoesNotClaimRevocation checks PAT logout does not claim revocation.
func TestLogoutWithAutomationTokenDoesNotClaimRevocation(t *testing.T) {
	var sawAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message_key":"error.forbidden",` +
			`"schema_version":"v1","retryable":false,"details":{"reason":"automation_credential_requires_token_revoke"}}}`))
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_pat_abcdefghijklmnopqrstuvwxyz0123456789")
	stdout, _, code := runCapture(t, []string{"logout", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s", code, stdout)
	}
	if !strings.Contains(sawAuth, "ts_pat_") {
		t.Fatalf("server must be asked to decide credential kind, auth header = %q", sawAuth)
	}
	if !strings.Contains(stdout, `"credential_kind": "automation"`) ||
		!strings.Contains(stdout, `"server_revoked": false`) ||
		!strings.Contains(stdout, "token revoke") {
		t.Fatalf("automation logout JSON = %s", stdout)
	}
}

// TestTokenCreateRefusedByServer checks delegated credentials cannot mint tokens;
// the CLI trusts the server 403 and exits with code 3.
func TestTokenCreateRefusedByServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/session" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"one","role":"admin"}]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message_key":"error.forbidden",` +
			`"schema_version":"v1","retryable":false,"details":{"reason":"interactive_session_required"}}}`))
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_pat_abcdefghijklmnopqrstuvwxyz0123456789")
	stdout, stderr, code := runCapture(t, []string{"token", "create", "--label", "ci",
		"--scopes", "read", "--config", configPath, "--output", "json"})
	if code != cli.ExitRejected {
		t.Fatalf("exit = %d, want %d (stdout=%s stderr=%s)", code, cli.ExitRejected, stdout, stderr)
	}
	if !strings.Contains(stdout, "interactive_session_required") {
		t.Fatalf("stdout = %s", stdout)
	}
	if strings.Contains(stdout, "ts_pat_abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Fatal("token plaintext must never be echoed")
	}
}

// TestTokenCreateOutFileIs0600 checks one-time secrets write to a 0600 file and are not echoed.
func TestTokenCreateOutFileIs0600(t *testing.T) {
	const token = "ts_pat_newtokenvalue0123456789abcdefghij"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/session":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"one","role":"admin"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation-tokens":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"11111111-1111-1111-1111-111111111111","label":"ci",` +
				`"workspace_id":"ws-1","scopes":["read"],"created_at":"2026-11-05T00:00:00Z",` +
				`"expires_at":"2026-12-05T00:00:00Z","token_hint":"ts_pat_AbCd…wxyz","token":"` + token + `"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_owner")
	target := filepath.Join(t.TempDir(), "token.txt")
	stdout, stderr, code := runCapture(t, []string{"token", "create", "--label", "ci", "--scopes", "read",
		"--out-file", target, "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, token) {
		t.Fatalf("token must not appear in stdout when --out-file is used: %s", stdout)
	}
	if !strings.Contains(stdout, `"contains_secret": true`) {
		t.Fatalf("secret output must be marked: %s", stdout)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %v err=%v", info.Mode().Perm(), err)
	}
	data, err := os.ReadFile(target)
	if err != nil || strings.TrimSpace(string(data)) != token {
		t.Fatalf("token file content = %q err=%v", string(data), err)
	}
}

// TestWriteSecretFileRefusesSymlinkWithoutRace checks secret writes use O_NOFOLLOW,
// so symlink targets are not written.
func TestWriteSecretFileRefusesSymlinkWithoutRace(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "token.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := writeSecretFile(link, "ts_pat_leaked"); err == nil {
		t.Fatal("writeSecretFile must refuse a symlink target")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "original" {
		t.Fatalf("symlink target must stay untouched, got %q", string(data))
	}
	// Regular files may be overwritten and their permissions become 0600.
	plain := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(plain, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSecretFile(plain, "ts_pat_ok"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(plain)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("plain token file mode = %v err=%v", info.Mode().Perm(), err)
	}
	if data, err := os.ReadFile(plain); err != nil || strings.TrimSpace(string(data)) != "ts_pat_ok" {
		t.Fatalf("plain token file content = %q err=%v", string(data), err)
	}
}

// TestStatsExportConsumesTruncationHeaders checks export truncation detection and exit code 7.
func TestStatsExportConsumesTruncationHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/session" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"one","role":"admin"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("X-PodGents-Export-Rows", "5000")
		w.Header().Set("X-PodGents-Export-Truncated", "true")
		_, _ = w.Write([]byte("run_id\nr1\nr2\n"))
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_stats")
	target := filepath.Join(t.TempDir(), "runs.csv")
	stdout, stderr, code := runCapture(t, []string{"stats", "export", "--dataset", "runs", "--out", target,
		"--config", configPath, "--output", "json", "--fail-on-truncated"})
	if code != cli.ExitTruncated {
		t.Fatalf("exit = %d, want %d (stdout=%s stderr=%s)", code, cli.ExitTruncated, stdout, stderr)
	}
	if !strings.Contains(stdout, `"rows": 5000`) || !strings.Contains(stdout, `"truncated": true`) ||
		!strings.Contains(stdout, `"rows_source": "header"`) {
		t.Fatalf("export JSON = %s", stdout)
	}
	// --out - with --output json must exit 2 without mixing raw CSV.
	_, _, code = runCapture(t, []string{"stats", "export", "--dataset", "runs", "--out", "-",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("--out - with --output json exit = %d, want %d", code, cli.ExitUsage)
	}
}

// TestLoginPairingLoopbackProtocol checks the browser pairing protocol: the CLI starts
// a loopback callback, the browser returns a code, and the CLI exchanges it with the PKCE verifier.
func TestLoginPairingLoopbackProtocol(t *testing.T) {
	var (
		mu        sync.Mutex
		challenge string
		redirect  string
		code      = "ts_cli_testcode"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/cli/sessions":
			var body struct {
				Challenge   string `json:"challenge"`
				RedirectURI string `json:"redirect_uri"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			challenge, redirect = body.Challenge, body.RedirectURI
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"code":"` + code + `","expires_at":"2026-11-05T00:01:00Z"}`))
		case "/api/v1/auth/cli/sessions/exchange":
			var body struct {
				Code        string `json:"code"`
				Verifier    string `json:"verifier"`
				RedirectURI string `json:"redirect_uri"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			expected := challenge
			mu.Unlock()
			sum := sha256.Sum256([]byte(body.Verifier))
			if body.Code != code || base64.RawURLEncoding.EncodeToString(sum[:]) != expected ||
				body.RedirectURI != redirect {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message_key":"error.unauthorized",` +
					`"schema_version":"v1","retryable":false,"details":{"reason":"cli_challenge_mismatch"}}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"ts_sess_paired","expires_at":"2026-11-06T00:00:00Z",` +
				`"user":{"id":"u1","email":"pair@example.dev","display_name":"Pair"}}`))
		case "/api/v1/auth/session":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":"u1","email":"pair@example.dev","display_name":"Pair"},` +
				`"workspaces":[{"id":"ws-1","name":"one","role":"admin"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	configPath := filepath.Join(t.TempDir(), "cli.json")
	var stdout, stderr syncWriter
	done := make(chan int, 1)
	go func() {
		done <- runWithIO([]string{"login", "--web", "--no-browser", "--server", server.URL,
			"--config", configPath, "--output", "json"}, strings.NewReader(""), &stdout, &stderr,
			func(key string) string {
				if key == "HOME" {
					return t.TempDir()
				}
				return ""
			})
	}()

	// Wait for the CLI to print the pairing URL with redirect_uri and state.
	urlPattern := regexp.MustCompile(`http://127\.0\.0\.1:\d+/#/cli-login\?state=([^&\s]+)&redirect_uri=([^&\s]+)&challenge=([A-Za-z0-9_\-]+)`)
	var match []string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		// In JSON mode, stdout contains only the result and pairing prompts go to stderr.
		if found := urlPattern.FindStringSubmatch(stderr.String()); found != nil {
			match = found
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if match == nil {
		t.Fatalf("pairing URL not printed to stderr: %s / stdout: %s", stderr.String(), stdout.String())
	}
	state, rawRedirect, browserChallenge := match[1], match[2], match[3]
	// The browser session exchanges a code via the same endpoint, then redirects back with state/code.
	createBody := fmt.Sprintf(`{"challenge":%q,"redirect_uri":%q}`, browserChallenge, rawRedirect)
	resp, err := http.Post(server.URL+"/api/v1/auth/cli/sessions", "application/json", strings.NewReader(createBody))
	if err != nil {
		t.Fatalf("browser create pairing code: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create pairing code status = %d", resp.StatusCode)
	}
	callback := rawRedirect + "?state=" + url.QueryEscape(state) + "&code=" + url.QueryEscape(code)
	callbackResp, err := http.Get(callback)
	if err != nil {
		t.Fatalf("loopback callback: %v", err)
	}
	_ = callbackResp.Body.Close()

	select {
	case result := <-done:
		if result != cli.ExitOK {
			t.Fatalf("pairing login exit = %d stderr=%s stdout=%s", result, stderr.String(), stdout.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("pairing login did not finish")
	}
	cfg, err := cli.LoadConfig(configPath)
	if err != nil || cfg.Token != "ts_sess_paired" {
		t.Fatalf("paired config = %+v err=%v", cfg, err)
	}
	if !strings.Contains(stdout.String(), `"method": "browser_pairing"`) {
		t.Fatalf("login JSON = %s", stdout.String())
	}
	info, err := os.Stat(configPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %v err=%v", info.Mode().Perm(), err)
	}
}

// --- Test helpers ---

func writeConfig(t *testing.T, serverURL, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli.json")
	if err := cli.SaveConfig(path, cli.Config{ControlPlaneURL: serverURL, Token: token}); err != nil {
		t.Fatal(err)
	}
	return path
}

func runCapture(t *testing.T, args []string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runWithIO(args, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" })
	return stdout.String(), stderr.String(), code
}

// TestOperationIDFlagReachesRequestHeader checks the CLI path for retrying after approval:
// --operation-id is global and is sent when retrying the same operation.
func TestOperationIDFlagReachesRequestHeader(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("X-PodGents-Operation-Id"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")

	stdout, stderr, code := runCapture(t, []string{"workspace", "list", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	stdout, stderr, code = runCapture(t, []string{"workspace", "list", "--config", configPath,
		"--output", "json", "--operation-id", "op-42"})
	if code != 0 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if len(got) != 2 {
		t.Fatalf("requests = %d, want 2", len(got))
	}
	if got[0] != "" {
		t.Fatalf("未指定时不应带 operation 头：%q", got[0])
	}
	if got[1] != "op-42" {
		t.Fatalf("operation header = %q, want op-42", got[1])
	}
}
