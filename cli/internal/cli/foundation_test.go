package cli_test

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

// TestFlagSetBooleanAnywhere verifies that boolean flags can appear anywhere and do not consume the next argument.
func TestFlagSetBooleanAnywhere(t *testing.T) {
	set := cli.NewFlagSet(
		cli.FlagDef{Name: "yes", Kind: cli.FlagBool},
		cli.FlagDef{Name: "all", Kind: cli.FlagBool},
		cli.FlagDef{Name: "limit", Kind: cli.FlagInt},
	)
	if err := set.Parse([]string{"--yes", "machine", "revoke", "--limit", "10", "abc", "--all"}); err != nil {
		t.Fatal(err)
	}
	positionals := set.Positionals()
	want := []string{"machine", "revoke", "abc"}
	if len(positionals) != len(want) {
		t.Fatalf("positionals = %v, want %v", positionals, want)
	}
	for index := range want {
		if positionals[index] != want[index] {
			t.Fatalf("positionals = %v, want %v", positionals, want)
		}
	}
	if !set.Bool("yes") || !set.Bool("all") {
		t.Fatalf("booleans not parsed: yes=%v all=%v", set.Bool("yes"), set.Bool("all"))
	}
	if set.Int("limit") != 10 {
		t.Fatalf("limit = %d", set.Int("limit"))
	}
}

// TestFlagSetUnknownAndMissingValue verifies stable error codes for unknown flags and missing values.
func TestFlagSetUnknownAndMissingValue(t *testing.T) {
	set := cli.NewFlagSet(cli.FlagDef{Name: "label", Kind: cli.FlagString})
	err := set.Parse([]string{"--nope"})
	var usage *cli.UsageError
	if !errors.As(err, &usage) || usage.Reason != "unknown_flag" {
		t.Fatalf("unknown flag error = %v", err)
	}
	set = cli.NewFlagSet(
		cli.FlagDef{Name: "label", Kind: cli.FlagString},
		cli.FlagDef{Name: "yes", Kind: cli.FlagBool},
	)
	err = set.Parse([]string{"--label", "--yes"})
	if !errors.As(err, &usage) || usage.Reason != "missing_flag_value" {
		t.Fatalf("missing value error = %v", err)
	}
	set = cli.NewFlagSet(cli.FlagDef{Name: "limit", Kind: cli.FlagInt})
	err = set.Parse([]string{"--limit", "abc"})
	if !errors.As(err, &usage) || usage.Reason != "invalid_flag_value" {
		t.Fatalf("invalid int error = %v", err)
	}
}

// TestFlagSetInlineAndTerminator verifies --flag=value and the `--` terminator.
func TestFlagSetInlineAndTerminator(t *testing.T) {
	set := cli.NewFlagSet(
		cli.FlagDef{Name: "label", Kind: cli.FlagString},
		cli.FlagDef{Name: "yes", Kind: cli.FlagBool},
	)
	if err := set.Parse([]string{"--label=ci", "--yes=false", "--", "--not-a-flag"}); err != nil {
		t.Fatal(err)
	}
	if set.String("label") != "ci" || set.Bool("yes") {
		t.Fatalf("label=%q yes=%v", set.String("label"), set.Bool("yes"))
	}
	if got := set.Positionals(); len(got) != 1 || got[0] != "--not-a-flag" {
		t.Fatalf("positionals after -- = %v", got)
	}
}

// TestExitCodeMapping verifies stable exit codes: 410 maps to 5, and 409/412 map to 4.
func TestExitCodeMapping(t *testing.T) {
	cases := map[int]int{
		http.StatusOK: cli.ExitOK, http.StatusAccepted: cli.ExitOK,
		http.StatusBadRequest: cli.ExitRejected, http.StatusUnauthorized: cli.ExitRejected,
		http.StatusForbidden: cli.ExitRejected, http.StatusTooManyRequests: cli.ExitRejected,
		http.StatusConflict: cli.ExitConflict, http.StatusPreconditionFailed: cli.ExitConflict,
		http.StatusNotFound: cli.ExitMissing, http.StatusGone: cli.ExitMissing,
		http.StatusInternalServerError: cli.ExitRemote, http.StatusServiceUnavailable: cli.ExitRemote,
	}
	for status, want := range cases {
		if got := cli.ExitCodeFor(status); got != want {
			t.Errorf("status %d → exit %d, want %d", status, got, want)
		}
	}
}

// TestOutputJSONErrorIsSingleDocument verifies that JSON mode writes a single document to stdout,
// sends human diagnostics only to stderr, and omits private fields other than http_status.
func TestOutputJSONErrorIsSingleDocument(t *testing.T) {
	var stdout, stderr bytes.Buffer
	out := cli.NewOutput("json", cli.NewMessages(cli.LangEN), &stdout, &stderr)
	err := &cli.ServerError{Status: http.StatusForbidden, Code: "forbidden",
		MessageKey: "error.forbidden", Details: map[string]any{"reason": "scope_required"}, RequestID: "req-1"}
	code := out.Error(err)
	if code != cli.ExitRejected {
		t.Fatalf("exit code = %d, want %d", code, cli.ExitRejected)
	}
	body := stdout.String()
	if !strings.HasPrefix(strings.TrimSpace(body), "{") || !strings.Contains(body, `"error"`) {
		t.Fatalf("stdout must contain one JSON document: %q", body)
	}
	if strings.Contains(body, "server error") {
		t.Fatalf("human text leaked into stdout: %q", body)
	}
	if strings.Contains(body, "http_status") {
		t.Fatalf("APIError must not gain http_status: %q", body)
	}
	if !strings.Contains(body, `"scope_required"`) || !strings.Contains(body, `"req-1"`) {
		t.Fatalf("details/request_id missing: %q", body)
	}
	if !strings.Contains(stderr.String(), "server error forbidden") {
		t.Fatalf("diagnostics must go to stderr: %q", stderr.String())
	}
}

// TestOutputUsageErrorIsJSON verifies the JSON structure for usage errors (exit 2, cli.usage).
func TestOutputUsageErrorIsJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	out := cli.NewOutput("json", cli.NewMessages(cli.LangEN), &stdout, &stderr)
	code := out.Error(&cli.UsageError{Code: "cli.usage", Reason: "unknown_flag",
		Details: map[string]any{"flag": "--nope", "reason": "unknown_flag"}})
	if code != cli.ExitUsage {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stdout.String(), `"cli.usage"`) || !strings.Contains(stdout.String(), `"--nope"`) {
		t.Fatalf("usage JSON = %q", stdout.String())
	}
}

// TestOutputListEnvelope verifies the shared list envelope.
func TestOutputListEnvelope(t *testing.T) {
	var stdout bytes.Buffer
	out := cli.NewOutput("json", cli.NewMessages(cli.LangEN), &stdout, &bytes.Buffer{})
	out.List([]string{"a"}, "cursor-1", true)
	body := stdout.String()
	for _, want := range []string{`"items"`, `"next_cursor": "cursor-1"`, `"truncated": true`} {
		if !strings.Contains(body, want) {
			t.Fatalf("list envelope missing %q: %s", want, body)
		}
	}
}

// TestConfigPathRefusesSharedTempDir verifies that a missing HOME does not fall back to /tmp.
func TestConfigPathRefusesSharedTempDir(t *testing.T) {
	env := func(key string) string { return "" }
	if path, err := cli.ConfigPath(env); err == nil {
		t.Fatalf("ConfigPath must fail without HOME, got %q", path)
	}
	explicit := func(key string) string {
		if key == "PODGENTS_CLI_CONFIG" {
			return "/tmp/explicit/cli.json"
		}
		return ""
	}
	if path, err := cli.ConfigPath(explicit); err != nil || path != "/tmp/explicit/cli.json" {
		t.Fatalf("explicit config path must win: %q err=%v", path, err)
	}
	xdg := func(key string) string {
		if key == "XDG_CONFIG_HOME" {
			return "/home/u/.config"
		}
		return ""
	}
	if path, err := cli.ConfigPath(xdg); err != nil || path != filepath.Join("/home/u/.config", "podgents", "cli.json") {
		t.Fatalf("XDG path = %q err=%v", path, err)
	}
	// Windows USERPROFILE fallback and full precedence: PODGENTS_CLI_CONFIG > XDG_CONFIG_HOME > HOME > USERPROFILE.
	userProfileOnly := func(key string) string {
		if key == "USERPROFILE" {
			return `C:\Users\dev`
		}
		return ""
	}
	if path, err := cli.ConfigPath(userProfileOnly); err != nil || path != filepath.Join(`C:\Users\dev`, ".config", "podgents", "cli.json") {
		t.Fatalf("USERPROFILE fallback = %q err=%v", path, err)
	}
	homeBeatsProfile := func(key string) string {
		switch key {
		case "HOME":
			return "/home/u"
		case "USERPROFILE":
			return `C:\Users\dev`
		default:
			return ""
		}
	}
	if path, err := cli.ConfigPath(homeBeatsProfile); err != nil || path != filepath.Join("/home/u", ".config", "podgents", "cli.json") {
		t.Fatalf("HOME must beat USERPROFILE: %q err=%v", path, err)
	}
	xdgBeatsHome := func(key string) string {
		switch key {
		case "XDG_CONFIG_HOME":
			return "/xdg"
		case "HOME":
			return "/home/u"
		case "USERPROFILE":
			return `C:\Users\dev`
		default:
			return ""
		}
	}
	if path, err := cli.ConfigPath(xdgBeatsHome); err != nil || path != filepath.Join("/xdg", "podgents", "cli.json") {
		t.Fatalf("XDG_CONFIG_HOME must beat HOME/USERPROFILE: %q err=%v", path, err)
	}
	explicitBeatsAll := func(key string) string {
		switch key {
		case "PODGENTS_CLI_CONFIG":
			return "/explicit/cli.json"
		case "XDG_CONFIG_HOME":
			return "/xdg"
		case "HOME":
			return "/home/u"
		case "USERPROFILE":
			return `C:\Users\dev`
		default:
			return ""
		}
	}
	if path, err := cli.ConfigPath(explicitBeatsAll); err != nil || path != "/explicit/cli.json" {
		t.Fatalf("PODGENTS_CLI_CONFIG must beat all env vars: %q err=%v", path, err)
	}
}

// TestSaveConfigIsPrivateAndRejectsSymlink verifies config writes: 0600, atomic replacement, and rejection of symlinks.
func TestSaveConfigIsPrivateAndRejectsSymlink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "cli.json")
	if err := cli.SaveConfig(path, cli.Config{ControlPlaneURL: "https://a", Token: "ts_sess_x"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config mode = %04o, want 0600", perm)
	}
	if dirInfo, err := os.Stat(dir); err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("config dir mode = %v", dirInfo.Mode().Perm())
	}
	target := filepath.Join(dir, "target.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := cli.SaveConfig(link, cli.Config{Token: "ts_sess_y"}); err == nil {
		t.Fatal("SaveConfig must refuse a symlink target")
	}
	if err := cli.SaveConfig(path, cli.Config{Token: "ts_sess_z"}); err != nil {
		t.Fatal(err)
	}
	loaded, err := cli.LoadConfig(path)
	if err != nil || loaded.Token != "ts_sess_z" {
		t.Fatalf("reload = %+v err=%v", loaded, err)
	}
}

// TestLoadConfigRejectsSymlink verifies the read path does not follow symlinks.
func TestLoadConfigRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	if err := os.WriteFile(target, []byte(`{"token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.LoadConfig(link); err == nil {
		t.Fatal("LoadConfig must refuse a symlink")
	}
}

// TestReadSecretChannels verifies secret channels: stdin/file/env mutual exclusion and file permission checks.
func TestReadSecretChannels(t *testing.T) {
	dir := t.TempDir()
	secretFile := filepath.Join(dir, "secret")
	if err := os.WriteFile(secretFile, []byte("file-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	value, err := cli.ReadSecret(cli.SecretSources{File: secretFile}, "password", strings.NewReader(""), func(string) string { return "" })
	if err != nil || value != "file-secret" {
		t.Fatalf("file secret = %q err=%v", value, err)
	}
	value, err = cli.ReadSecret(cli.SecretSources{Stdin: true}, "password", strings.NewReader("stdin-secret\n"), func(string) string { return "" })
	if err != nil || value != "stdin-secret" {
		t.Fatalf("stdin secret = %q err=%v", value, err)
	}
	value, err = cli.ReadSecret(cli.SecretSources{Env: "PW"}, "password", strings.NewReader(""), func(key string) string {
		if key == "PW" {
			return "env-secret"
		}
		return ""
	})
	if err != nil || value != "env-secret" {
		t.Fatalf("env secret = %q err=%v", value, err)
	}
	// Multiple channels are mutually exclusive.
	if _, err := cli.ReadSecret(cli.SecretSources{Stdin: true, Env: "PW"}, "password", strings.NewReader("x"), func(string) string { return "y" }); err == nil {
		t.Fatal("multiple channels must be rejected")
	}
	// No channel.
	if _, err := cli.ReadSecret(cli.SecretSources{}, "password", strings.NewReader(""), func(string) string { return "" }); err == nil {
		t.Fatal("missing channel must be rejected")
	}
	// Permissions too broad.
	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.ReadSecret(cli.SecretSources{File: loose}, "password", strings.NewReader(""), func(string) string { return "" }); err == nil {
		t.Fatal("secret file with 0644 must be rejected")
	}
	// Symlink.
	link := filepath.Join(dir, "secretlink")
	if err := os.Symlink(secretFile, link); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.ReadSecret(cli.SecretSources{File: link}, "password", strings.NewReader(""), func(string) string { return "" }); err == nil {
		t.Fatal("symlinked secret file must be rejected")
	}
}
