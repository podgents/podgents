package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

/**
 * Tools may be installed anywhere, and the daemon is usually started by
 * launchd/systemd without the PATH from the user's shell. These tests assert
 * that the real install location is found from the process PATH alone.
 */

// writeTool writes an executable placeholder file simulating a tool installed in a directory.
func writeTool(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), mode); err != nil {
		t.Fatal(err)
	}
}

// testResolver builds a resolver that does not read the real user shell, keeping tests repeatable.
func testResolver(home string, shellPath ...string) *PathResolver {
	resolver := &PathResolver{Home: home, Shell: "/usr/bin/false", LookPathDirect: exec.LookPath}
	if len(shellPath) > 0 {
		resolver.dirs = append(resolver.dirs, shellPath...)
		resolver.once.Do(func() {})
	}
	return resolver
}

func TestLookPathFindsToolOutsideProcessPath(t *testing.T) {
	home := t.TempDir()
	// The process PATH from launchd/systemd lacks user-level install dirs.
	t.Setenv("PATH", "/usr/bin:/bin")
	toolPath := filepath.Join(home, ".local", "bin", "podgents-test-tool")
	writeTool(t, toolPath, 0o755)

	resolver := testResolver(home)
	got, err := resolver.LookPath("podgents-test-tool")
	if err != nil {
		t.Fatalf("installed tool was not discovered: %v", err)
	}
	if got != toolPath {
		t.Fatalf("LookPath = %q, want %q", got, toolPath)
	}
}

func TestLookPathPrefersNewestVersionManagerDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	old := filepath.Join(home, ".nvm", "versions", "node", "v18.2.0", "bin", "podgents-test-node-tool")
	newest := filepath.Join(home, ".nvm", "versions", "node", "v24.3.0", "bin", "podgents-test-node-tool")
	writeTool(t, old, 0o755)
	writeTool(t, newest, 0o755)

	got, err := testResolver(home).LookPath("podgents-test-node-tool")
	if err != nil {
		t.Fatal(err)
	}
	if got != newest {
		t.Fatalf("LookPath = %q, want the newest node version %q", got, newest)
	}
}

func TestLookPathUsesLoginShellPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	// The tool is installed in a custom directory known only to the user's shell config.
	custom := filepath.Join(home, "custom-tools")
	toolPath := filepath.Join(custom, "podgents-test-shell-tool")
	writeTool(t, toolPath, 0o755)

	got, err := testResolver(home, custom).LookPath("podgents-test-shell-tool")
	if err != nil {
		t.Fatalf("tool in login shell PATH was not discovered: %v", err)
	}
	if got != toolPath {
		t.Fatalf("LookPath = %q, want %q", got, toolPath)
	}
}

func TestLookPathReportsNotExecutableSeparately(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	// File exists but is not executable: a permission problem, not a missing install.
	writeTool(t, filepath.Join(home, ".local", "bin", "podgents-test-noexec"), 0o644)

	_, err := testResolver(home).LookPath("podgents-test-noexec")
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v, want permission error", err)
	}
	if errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("non-executable file must not be reported as not installed: %v", err)
	}
}

func TestLookPathKeepsExplicitPathAuthoritative(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	// A same-named tool exists in a default dir, but the explicit path is missing: must report an error.
	writeTool(t, filepath.Join(home, ".local", "bin", "podgents-test-explicit"), 0o755)

	missing := filepath.Join(home, "explicit", "podgents-test-explicit")
	if _, err := testResolver(home).LookPath(missing); err == nil {
		t.Fatal("explicit binary path must not fall back to a same-named tool on PATH")
	}
}

func TestParsePathOutputIgnoresShellBannerLines(t *testing.T) {
	output := "Last login: Thu Nov  6 11:00:00 on ttys001\n/Users/example/.nvm/versions/node/v24.3.0/bin:/usr/bin:/bin\n"
	dirs := parsePathOutput(output)
	if len(dirs) != 3 || dirs[0] != "/Users/example/.nvm/versions/node/v24.3.0/bin" {
		t.Fatalf("parsePathOutput = %v, want the PATH line only", dirs)
	}
	if dirs := parsePathOutput("   \n\n"); len(dirs) != 0 {
		t.Fatalf("empty shell output must yield no dirs, got %v", dirs)
	}
}

func TestShellPathDirsReadsInteractiveLoginShell(t *testing.T) {
	home := t.TempDir()
	custom := filepath.Join(home, "custom-tools")
	writeTool(t, filepath.Join(custom, "podgents-test-shell-tool"), 0o755)
	// Fake shell ignores args and prints its PATH, simulating dirs added by the user's rc.
	shell := filepath.Join(home, "fake-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf %s \""+custom+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 2 * time.Second, LookPathDirect: exec.LookPath}

	dirs := resolver.shellPathDirs()
	if len(dirs) != 1 || dirs[0] != custom {
		t.Fatalf("shellPathDirs = %v, want [%s]", dirs, custom)
	}
	if got, err := resolver.LookPath("podgents-test-shell-tool"); err != nil || got != filepath.Join(custom, "podgents-test-shell-tool") {
		t.Fatalf("LookPath = %q, %v", got, err)
	}
}

func TestShellPathDirsSurvivesBrokenShell(t *testing.T) {
	home := t.TempDir()
	resolver := &PathResolver{Home: home, Shell: "/usr/bin/false", Timeout: time.Second, LookPathDirect: exec.LookPath}
	if dirs := resolver.shellPathDirs(); len(dirs) != 0 {
		t.Fatalf("broken shell must not yield dirs, got %v", dirs)
	}
	// When the shell is unusable, common install dirs must still resolve installed tools.
	writeTool(t, filepath.Join(home, ".local", "bin", "podgents-test-fallback"), 0o755)
	if _, err := resolver.LookPath("podgents-test-fallback"); err != nil {
		t.Fatalf("fallback dirs must still resolve tools: %v", err)
	}
}

// TestDetectFindsToolOutsideProcessPath is end-to-end: a tool in ~/.local/bin
// must be detected under a minimal launchd-style PATH, with its real version.
func TestDetectFindsToolOutsideProcessPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	binDir := filepath.Join(home, ".local", "bin")
	script := "#!/bin/sh\ncase \"$1\" in\n  --version) echo '1.4.0' ;;\n  --help) echo '--mode --model --resume --skill mcp' ;;\n  *) echo '' ;;\nesac\n"
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	detector := New(nil, nil, 5*time.Second)
	detector.LookPath = testResolver(home).LookPath
	detection := detector.Detect(context.Background(), Pi)
	if !detection.Installed {
		t.Fatalf("tool installed in %s must be detected, got %+v", binDir, detection)
	}
	if detection.Version != "1.4.0" {
		t.Fatalf("version = %q, want 1.4.0", detection.Version)
	}
}

// TestEnvWithBinaryPathPrependsToolDir: detection and execution must put the tool dir
// first in PATH; npm-installed codex/pi are `#!/usr/bin/env node` scripts with node alongside.
func TestEnvWithBinaryPathPrependsToolDir(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	dir := "/Users/example/.nvm/versions/node/v24.3.0/bin"
	if got := pathFromEnv(EnvWithBinaryPath(dir + "/pi")); got != dir+":/usr/bin:/bin" {
		t.Fatalf("PATH = %q, want the tool dir first", got)
	}
	// Already first: not prepended again.
	if got := pathFromEnv(EnvWithBinaryPath(dir + "/pi")); got != dir+":/usr/bin:/bin" {
		t.Fatalf("PATH must stay stable, got %q", got)
	}
	t.Setenv("PATH", "")
	if got := pathFromEnv(EnvWithBinaryPath("/opt/tools/pi")); got != "/opt/tools" {
		t.Fatalf("empty PATH = %q, want only the tool dir", got)
	}
}

func pathFromEnv(env []string) string {
	for _, item := range env {
		if strings.HasPrefix(item, "PATH=") {
			return strings.TrimPrefix(item, "PATH=")
		}
	}
	return ""
}


func TestLookPathSkipsBundledLauncherDir(t *testing.T) {
	home := t.TempDir()
	bundledDir := filepath.Join(home, "app", "runtime", "bin")
	userDir := filepath.Join(home, "own", "bin")
	separator := string(os.PathListSeparator)
	t.Setenv("PATH", bundledDir+separator+userDir+separator+"/usr/bin:/bin")
	writeTool(t, filepath.Join(bundledDir, "pi"), 0o755)
	userPi := filepath.Join(userDir, "pi")
	writeTool(t, userPi, 0o755)

	// The desktop app puts its launcher directory on PATH; skipping it must reveal the user's copy.
	resolver := &PathResolver{Home: home, Shell: "/usr/bin/false", SkipDirs: []string{bundledDir}}
	got, err := resolver.LookPath("pi")
	if err != nil {
		t.Fatal(err)
	}
	if got != userPi {
		t.Fatalf("LookPath = %q, want the user's Pi %q", got, userPi)
	}
}
