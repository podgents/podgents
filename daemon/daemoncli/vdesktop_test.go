package daemoncli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/config"
)

func captureRunVDesktop(t *testing.T, args []string) (int, string, error) {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	code, runErr := runVDesktop(args)
	_ = w.Close()
	os.Stdout = origStdout
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return code, buf.String(), runErr
}

// TestRunVDesktopMissingConfigFallback verifies that an explicit non-existent daemon.yaml path
// falls back to defaults for status and creates daemon.yaml on demand for config patches.
func TestRunVDesktopMissingConfigFallback(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "runtime")
	configPath := filepath.Join(dataDir, "daemon.yaml")

	code, out, err := captureRunVDesktop(t, []string{"--config", configPath, "--data-dir", dataDir, "status"})
	if err != nil || code != 0 {
		t.Fatalf("status with missing daemon.yaml failed: code=%d err=%v out=%q", code, err, out)
	}
	var st v1.VirtualDesktopStatus
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("decode status JSON %q: %v", out, err)
	}
	if st.Enabled || st.State == "" {
		t.Fatalf("unexpected default status: %+v", st)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("status must not create missing daemon.yaml, stat err=%v", statErr)
	}

	code, out, err = captureRunVDesktop(t, []string{
		"--config", configPath,
		"--data-dir", dataDir,
		"config", "--json", `{"enabled":true,"idle_sleep_minutes":15}`,
	})
	if err != nil || code != 0 {
		t.Fatalf("config --json with missing daemon.yaml failed: code=%d err=%v out=%q", code, err, out)
	}
	var updated v1.VirtualDesktopStatus
	if err := json.Unmarshal([]byte(out), &updated); err != nil {
		t.Fatalf("decode updated status JSON %q: %v", out, err)
	}
	if !updated.Enabled || updated.IdleSleepMinutes != 15 {
		t.Fatalf("unexpected updated status: %+v", updated)
	}
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("expected daemon.yaml to be created: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("daemon.yaml mode = %o, want 0600", info.Mode().Perm())
	}
	reloaded, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("reload created daemon.yaml: %v", err)
	}
	if !reloaded.VirtualDesktop.Enabled || reloaded.VirtualDesktop.IdleSleepMinutes == nil || *reloaded.VirtualDesktop.IdleSleepMinutes != 15 {
		t.Fatalf("unexpected reloaded virtual_desktop config: %+v", reloaded.VirtualDesktop)
	}
	if reloaded.VirtualDesktop.Image != "" {
		t.Fatalf("unrelated config patch must not freeze default image in daemon.yaml, got %q", reloaded.VirtualDesktop.Image)
	}

	// Explicitly pinning an image persists it, and patching image to "" clears it back to follow defaults.
	code, out, err = captureRunVDesktop(t, []string{
		"--config", configPath,
		"--data-dir", dataDir,
		"config", "--json", `{"image":"ghcr.io/podgents/podgents-vdesktop:0.2.0"}`,
	})
	if err != nil || code != 0 {
		t.Fatalf("pin image failed: code=%d err=%v out=%q", code, err, out)
	}
	reloaded, err = config.Load(configPath)
	if err != nil || reloaded.VirtualDesktop.Image != "ghcr.io/podgents/podgents-vdesktop:0.2.0" {
		t.Fatalf("expected pinned image in daemon.yaml, got %q err=%v", reloaded.VirtualDesktop.Image, err)
	}
	code, out, err = captureRunVDesktop(t, []string{
		"--config", configPath,
		"--data-dir", dataDir,
		"config", "--json", `{"image":""}`,
	})
	if err != nil || code != 0 {
		t.Fatalf("clear image failed: code=%d err=%v out=%q", code, err, out)
	}
	reloaded, err = config.Load(configPath)
	if err != nil || reloaded.VirtualDesktop.Image != "" {
		t.Fatalf("expected cleared image in daemon.yaml, got %q err=%v", reloaded.VirtualDesktop.Image, err)
	}
	shimName := "vdesktop"
	if runtime.GOOS == "windows" {
		shimName = "vdesktop.exe"
	}
	if _, err := os.Stat(filepath.Join(dataDir, "bin", shimName)); err != nil {
		t.Fatalf("expected vdesktop shim after enabling: %v", err)
	}
}

// TestRunVDesktopInvalidConfigFails verifies that malformed explicit YAML is not masked by the missing-file fallback.
func TestRunVDesktopInvalidConfigFails(t *testing.T) {
	dataDir := t.TempDir()
	configPath := filepath.Join(dataDir, "daemon.yaml")
	if err := os.WriteFile(configPath, []byte("virtual_desktop: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, err := captureRunVDesktop(t, []string{"--config", configPath, "--data-dir", dataDir, "status"})
	if err == nil || code == 0 {
		t.Fatalf("expected error for malformed daemon.yaml, got code=%d err=%v", code, err)
	}
}
