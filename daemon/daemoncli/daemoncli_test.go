package daemoncli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/daemon/internal/config"
)

// TestLoadConfigLogFileFollowsDataDir verifies that without an explicit log_file,
// the log path follows the final data_dir instead of an unrelated default directory.
func TestLoadConfigLogFileFollowsDataDir(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "daemon-data")
	cfg, explicit, err := loadConfig("", dataDir)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if explicit {
		t.Fatal("default config path must not be treated as explicit")
	}
	if cfg.LogFile != filepath.Join(dataDir, "daemon.log") {
		t.Fatalf("log file = %q, want %q", cfg.LogFile, filepath.Join(dataDir, "daemon.log"))
	}
	if cfg.WorkspaceRoot != filepath.Join(dataDir, "workspaces") {
		t.Fatalf("workspace root = %q, want data dir child", cfg.WorkspaceRoot)
	}
}

// TestLoadConfigKeepsExplicitLogFile verifies explicit log_file overrides.
func TestLoadConfigKeepsExplicitLogFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "daemon.yaml")
	explicitLog := filepath.Join(dir, "logs", "custom.log")
	body := "data_dir: " + filepath.Join(dir, "data") + "\nlog_file: " + explicitLog + "\n"
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, explicit, err := loadConfig(configPath, filepath.Join(dir, "override"))
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if !explicit {
		t.Fatal("an explicit --config path must be reported as explicit")
	}
	if cfg.LogFile != explicitLog {
		t.Fatalf("log file = %q, want the configured %q", cfg.LogFile, explicitLog)
	}
	if cfg.DataDir != filepath.Join(dir, "override") {
		t.Fatalf("data dir = %q, want the --data-dir override", cfg.DataDir)
	}
}

// TestNewLoggerReportsOccupiedPath verifies actionable diagnostics when a file occupies the log path:
// the error identifies the unusable path and remedy, and preserves the existing file.
func TestNewLoggerReportsOccupiedPath(t *testing.T) {
	dir := t.TempDir()
	occupied := filepath.Join(dir, "logs")
	if err := os.WriteFile(occupied, []byte("user file"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := newLogger(filepath.Join(occupied, "daemon.log"), dir)
	if err == nil {
		t.Fatal("occupied log directory must fail explicitly")
	}
	message := err.Error()
	for _, want := range []string{occupied, "not a directory", "log_file"} {
		if !strings.Contains(message, want) {
			t.Fatalf("error %q must mention %q", message, want)
		}
	}
	payload, readErr := os.ReadFile(occupied)
	if readErr != nil || string(payload) != "user file" {
		t.Fatalf("existing file must be left untouched, got %q err=%v", string(payload), readErr)
	}
}

// TestNewLoggerWritesUnderDataDir verifies the normal path: the log defaults under data_dir with restrictive permissions.
func TestNewLoggerWritesUnderDataDir(t *testing.T) {
	dir := t.TempDir()
	logger, closeLog, err := newLogger("", dir)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}
	logger.Info("daemon_started")
	closeLog()
	path := filepath.Join(dir, "daemon.log")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("log file not created under data dir: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("log file mode = %v, want 0600", info.Mode().Perm())
	}
	payload, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(payload), "daemon_started") {
		t.Fatalf("log content not written, got %q err=%v", string(payload), err)
	}
}

// TestLoadConfigAppliesEnvWithoutConfigFile verifies config precedence:
// environment overrides still apply when the default config file is missing.
func TestLoadConfigAppliesEnvWithoutConfigFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("PODGENTS_DAEMON_WORKSPACE_ROOT", filepath.Join(dir, "workspace-root"))
	t.Setenv("PODGENTS_DAEMON_LOG_LEVEL", "debug")
	cfg, _, err := loadConfig(config.DefaultConfigPath(), filepath.Join(dir, "data"))
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.WorkspaceRoot != filepath.Join(dir, "workspace-root") {
		t.Fatalf("workspace root = %q, want the env override", cfg.WorkspaceRoot)
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("log level = %q, want debug from env", cfg.LogLevel)
	}
	if cfg.DataDir != filepath.Join(dir, "data") {
		t.Fatalf("data dir = %q, want the --data-dir override", cfg.DataDir)
	}
}

// TestLoadConfigExplainsProtectHomePermissionDenied verifies the missing --config case on system installs:
// reading the default config under the service account HOME with ProtectHome=true returns EACCES.
// The error must point to using --config with a readable path, not just report permission denied.
func TestLoadConfigExplainsProtectHomePermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	hidden := filepath.Join(t.TempDir(), "hidden")
	if err := os.MkdirAll(filepath.Join(hidden, "podgents"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", hidden)
	if err := os.Chmod(hidden, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hidden, 0o700) })

	_, _, err := loadConfig(config.DefaultConfigPath(), "")
	if err == nil {
		t.Fatal("unreadable default config must fail")
	}
	if !strings.Contains(err.Error(), "--config") {
		t.Fatalf("error must point at --config, got %v", err)
	}
}
