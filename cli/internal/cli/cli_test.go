package cli_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestResolveLanguagePrecedence(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	if got := cli.ResolveLanguage("zh-CN", env(map[string]string{"LANG": "en_US.UTF-8"})); got != cli.LangZH {
		t.Errorf("explicit selection must win: %s", got)
	}
	if got := cli.ResolveLanguage("fr", env(map[string]string{"LANG": "zh_CN.UTF-8"})); got != cli.LangEN {
		t.Errorf("unsupported explicit language must fall back to en, not environment: %s", got)
	}
	if got := cli.ResolveLanguage("", env(map[string]string{"LANG": "zh_CN.UTF-8"})); got != cli.LangZH {
		t.Errorf("environment preference: %s", got)
	}
	if got := cli.ResolveLanguage("", env(map[string]string{"LANG": "fr_FR.UTF-8"})); got != cli.LangEN {
		t.Errorf("unsupported language must fall back to en: %s", got)
	}
	if got := cli.ResolveLanguage("", nil); got != cli.LangEN {
		t.Errorf("missing environment must fall back to en: %s", got)
	}
}

func TestMissingTranslationFallsBackWithoutLeakingKeys(t *testing.T) {
	messages := cli.NewMessages(cli.LangEN)
	text := messages.Msg("cli.login.saved")
	if text == "" || strings.Contains(text, "cli.login.") {
		t.Fatalf("text = %q", text)
	}
	unknown := messages.Msg("cli.not.exists")
	if strings.Contains(unknown, "cli.not.exists") {
		t.Fatalf("raw key must not be displayed: %q", unknown)
	}
	if missing := messages.MissingKeys(); len(missing) != 1 || missing[0] != "cli.not.exists@en" {
		t.Errorf("missing keys = %v", missing)
	}
	// Interpolation does not change behavior beyond language.
	rendered := messages.Msg("cli.error.server", "unsupported", "unsupported")
	if !strings.Contains(rendered, "unsupported") {
		t.Errorf("rendered = %q", rendered)
	}
}

func TestConfigFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "cli.json")
	cfg := cli.Config{ControlPlaneURL: "https://podgents.test", Token: "secret-token", Language: cli.LangZH}
	if err := cli.SaveConfig(path, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config permission = %o, want 600", perm)
	}
	loaded, err := cli.LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Token != "secret-token" {
		t.Error("token not persisted")
	}
	redacted := loaded.Redacted()
	if _, leaks := redacted["token"]; leaks {
		t.Error("redacted config must not contain the token")
	}
	if redacted["token_configured"] != true {
		t.Error("redacted config should report token presence")
	}
	if _, err := cli.LoadConfig(filepath.Join(t.TempDir(), "missing.json")); err != nil {
		t.Errorf("missing config should not be an error: %v", err)
	}
}

func TestClientErrorEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"code":"unsupported","message_key":"error.unsupported","schema_version":"v1","retryable":false,"request_id":"req-9"}}`))
	}))
	defer server.Close()

	client := cli.NewClient(server.URL, "token")
	_, err := client.ListWorkspaces(context.Background())
	serverErr, ok := err.(*cli.ServerError)
	if !ok {
		t.Fatalf("expected ServerError, got %v", err)
	}
	if serverErr.Code != "unsupported" || serverErr.Status != http.StatusUnprocessableEntity {
		t.Fatalf("error = %+v", serverErr)
	}
	if serverErr.RequestID != "req-9" {
		t.Errorf("request id = %s", serverErr.RequestID)
	}
}

func TestClientTrimsBaseURL(t *testing.T) {
	var seenPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()
	client := cli.NewClient(server.URL+"/", "token")
	if _, err := client.ListWorkspaces(context.Background()); err != nil {
		t.Fatal(err)
	}
	if seenPath != "/api/v1/workspaces" {
		t.Errorf("path = %q", seenPath)
	}
}

func TestFlagSetAllowsFlagsAfterPositionalArgs(t *testing.T) {
	set := cli.NewFlagSet(
		cli.FlagDef{Name: "output", Kind: cli.FlagString, Default: "table"},
		cli.FlagDef{Name: "config", Kind: cli.FlagString},
	)
	if err := set.Parse([]string{"show", "--output", "json", "--config=/tmp/x.json"}); err != nil {
		t.Fatal(err)
	}
	if positional := set.Positionals(); len(positional) != 1 || positional[0] != "show" {
		t.Fatalf("positional = %v", positional)
	}
	if set.String("output") != "json" || set.String("config") != "/tmp/x.json" {
		t.Fatalf("values = output %q config %q", set.String("output"), set.String("config"))
	}
}

// TestClientSendsOperationHeaderForApprovedRetry covers the one-time elevation CLI path:
// after approval, retry the same operation with --operation-id, sent as X-PodGents-Operation-Id;
// without it, no extra header is sent.
func TestClientSendsOperationHeaderForApprovedRetry(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-PodGents-Operation-Id"))
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()

	client := cli.NewClient(server.URL, "token")
	if _, err := client.ListWorkspaces(context.Background()); err != nil {
		t.Fatal(err)
	}
	client.OperationID = "op-123"
	if _, err := client.ListWorkspaces(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 {
		t.Fatalf("requests = %d, want 2", len(seen))
	}
	if seen[0] != "" {
		t.Fatalf("未使用提权时不应带 operation 头：%q", seen[0])
	}
	if seen[1] != "op-123" {
		t.Fatalf("operation header = %q, want op-123", seen[1])
	}
}

