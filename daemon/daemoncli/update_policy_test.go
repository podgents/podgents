package daemoncli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/selfupdate"
)

// Policy write-back must preserve other content and comments: daemon.yaml is hand-edited,
// and a full rewrite would erase comments and unrecognized fields.
func TestWriteUpdatePolicyPreservesRestOfFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.yaml")
	original := `# 手工注释
data_dir: /var/lib/podgents
capacity: 4

update:
  mode: notify
  window: "02:00-05:00"

tools:
  pi: ""
`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeUpdatePolicy(path, config.UpdateModeOff); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "mode: off") {
		t.Fatalf("mode not rewritten:\n%s", text)
	}
	if strings.Contains(text, "mode: notify") {
		t.Fatalf("old mode left behind:\n%s", text)
	}
	if !strings.Contains(text, "# 手工注释") || !strings.Contains(text, `window: "02:00-05:00"`) || !strings.Contains(text, `pi: ""`) {
		t.Fatalf("unrelated content lost:\n%s", text)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("rewritten file must still parse: %v", err)
	}
	if cfg.Update.Mode != config.UpdateModeOff {
		t.Fatalf("parsed mode = %q", cfg.Update.Mode)
	}
}

func TestWriteUpdatePolicyAddsSectionWhenMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.yaml")
	if err := os.WriteFile(path, []byte("data_dir: /tmp/podgents\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeUpdatePolicy(path, config.UpdateModeAuto); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Update.Mode != config.UpdateModeAuto {
		t.Fatalf("mode = %q", cfg.Update.Mode)
	}
}

// One-time migration must place the current binary in versions/ and write the selector:
// only then does the first activation have a rollback target.
func TestBootstrapManagedCreatesSelector(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "podgents-src")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(dir, "data")
	if err := bootstrapManaged(dataDir, "0.4.2", binary, false); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dataDir, "bin", "state.json")
	state, err := selfupdate.LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if state.Current == "" {
		t.Fatal("selector must point at the staged current binary")
	}
	if _, err := os.Stat(state.Current); err != nil {
		t.Fatalf("staged binary missing: %v", err)
	}
	// Rerunning with an existing selector must not modify it: reinstall must not erase the rollback target or quarantine list.
	if err := bootstrapManaged(dataDir, "0.4.9", binary, false); err != nil {
		t.Fatal(err)
	}
	again, err := selfupdate.LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if again.Current != state.Current {
		t.Fatalf("existing selector must not be overwritten: %s -> %s", state.Current, again.Current)
	}
}

// Managed migration must also create a selector for the privileged executor: otherwise the infra unit
// remains "fixed binary + on-failure" and the first platform push would stop it.
func TestBootstrapManagedCreatesInfraSelector(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "podgents-src")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(dir, "data")
	if err := bootstrapManaged(dataDir, "0.4.2", binary, true); err != nil {
		t.Fatal(err)
	}
	infraState := filepath.Join(dataDir, "bin", "state.infra.json")
	state, err := selfupdate.LoadState(infraState)
	if err != nil {
		t.Fatal(err)
	}
	if state.Current == "" {
		t.Fatal("privileged executor selector must exist")
	}
	if _, err := os.Stat(state.Current); err != nil {
		t.Fatalf("privileged executor binary missing: %v", err)
	}
	// Do not create it without withInfra: machines without the privileged executor should not get an empty infra selector.
	other := filepath.Join(dir, "data2")
	if err := bootstrapManaged(other, "0.4.2", binary, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(other, "bin", "state.infra.json")); err == nil {
		t.Fatal("infra selector must not be created when the privileged executor is absent")
	}
}

// Policy write-back must preserve file permissions: a system-installed daemon.yaml is written by root
// and read by the service account, and overwriting it as 0600 makes the next service start fail with permission denied.
func TestWriteUpdatePolicyPreservesFileMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.yaml")
	if err := os.WriteFile(path, []byte("data_dir: /var/lib/podgents\nupdate:\n  mode: notify\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeUpdatePolicy(path, config.UpdateModeOff); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o, want 644", info.Mode().Perm())
	}
}

