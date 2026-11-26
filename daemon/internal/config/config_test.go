package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
)

func TestDefaultConfig(t *testing.T) {
	cfg := config.Default()
	if cfg.Capacity <= 0 {
		t.Fatal("default capacity must be positive")
	}
	if cfg.WorkspaceRoot == "" || !strings.HasSuffix(cfg.WorkspaceRoot, "workspaces") {
		t.Errorf("workspace root = %q", cfg.WorkspaceRoot)
	}
	redacted := cfg.Redacted()
	if _, leaks := redacted["token"]; leaks {
		t.Error("redacted config must not contain tokens")
	}
}

func TestLegacyRegistrationsAreRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.yaml")
	if err := os.WriteFile(path, []byte("registrations:\n  - workspace_id: ws-jia\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err == nil || !strings.Contains(err.Error(), "registrations moved out of YAML") {
		t.Fatalf("legacy registrations must fail explicitly, got %v", err)
	}
}

func TestLoadWithEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.yaml")
	yaml := `
capacity: 4
heartbeat: 5s
min_versions:
  claude-code: "2.1.270"
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(dir, "data")
	t.Setenv("PODGENTS_DAEMON_DATA_DIR", dataDir)
	t.Setenv("PODGENTS_DAEMON_DESKTOP", "1")

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Capacity != 4 {
		t.Errorf("capacity = %d", cfg.Capacity)
	}
	if !strings.HasPrefix(cfg.WorkspaceRoot, dataDir) {
		t.Errorf("workspace root %q should follow the data dir override", cfg.WorkspaceRoot)
	}
	if cfg.MinVersions["claude-code"] != "2.1.270" {
		t.Errorf("min versions not loaded: %+v", cfg.MinVersions)
	}
	if !cfg.Desktop {
		t.Error("the desktop host flag must come from the environment")
	}
	if _, leaks := cfg.Redacted()["token"]; leaks {
		t.Error("redacted config must not contain tokens")
	}
}

// TestRunTimeoutIsSeparateFromToolTimeout checks that the communication budget
// differs from the execution budget: tool_timeout (default 30s) covers one HTTP
// round trip and must never be used as agent run time; the execution budget has
// no wall-clock cap by default (run_timeout=0), and stalls are detected by the
// idle watchdog, so a valid long-running task is not killed for elapsed time.
func TestRunTimeoutIsSeparateFromToolTimeout(t *testing.T) {
	cfg := config.Default()
	if cfg.ToolTimeout != 30*time.Second {
		t.Fatalf("tool_timeout default = %s, want 30s", cfg.ToolTimeout)
	}
	if cfg.RunTimeout != 0 {
		t.Fatalf("run_timeout default = %s, want 0 (no wall-clock cap)", cfg.RunTimeout)
	}
	if cfg.RunIdleTimeout != 2*time.Hour {
		t.Fatalf("run_idle_timeout default = %s, want 2h", cfg.RunIdleTimeout)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.yaml")
	if err := os.WriteFile(path, []byte("run_timeout: 2h\nrun_idle_timeout: 45m\ntool_timeout: 20s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.RunTimeout != 2*time.Hour || loaded.ToolTimeout != 20*time.Second {
		t.Fatalf("loaded timeouts = run %s / tool %s", loaded.RunTimeout, loaded.ToolTimeout)
	}
	if loaded.RunIdleTimeout != 45*time.Minute {
		t.Fatalf("loaded run_idle_timeout = %s", loaded.RunIdleTimeout)
	}

	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("run_timeout: -1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(bad); err == nil {
		t.Fatal("negative run_timeout must be rejected")
	}

	badIdle := filepath.Join(dir, "bad-idle.yaml")
	if err := os.WriteFile(badIdle, []byte("run_idle_timeout: -1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(badIdle); err == nil {
		t.Fatal("negative run_idle_timeout must be rejected")
	}
}
