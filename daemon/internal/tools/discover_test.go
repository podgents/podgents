package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
	// Fake shell exports custom PATH (simulating user rc) and evaluates the probe command.
	shell := filepath.Join(home, "fake-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nPATH=\""+custom+"\"\neval \"$2\"\n"), 0o755); err != nil {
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

func TestParseMarkedPathOutputIgnoresShellNoise(t *testing.T) {
	noisy := "\x1b[32mWelcome banner without newline" +
		pathProbeBegin +
		"/Users/example/.nvm/versions/node/v24.3.0/bin:/opt/homebrew/bin:/Users/example/Library/Application Support/PodGents/runtime/bin:/opt/homebrew/bin/:relative/dir" +
		pathProbeEnd +
		"goodbye footer\n"
	got := parseMarkedPathOutput(noisy)
	want := []string{
		"/Users/example/.nvm/versions/node/v24.3.0/bin",
		"/opt/homebrew/bin",
		"/Users/example/Library/Application Support/PodGents/runtime/bin",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("parseMarkedPathOutput = %v, want %v", got, want)
	}
	if dirs := parseMarkedPathOutput("no markers here\n/usr/bin:/bin\n"); len(dirs) != 0 {
		t.Fatalf("output without markers must return empty, got %v", dirs)
	}
}

func TestShellPathDirsFallsBackFromInteractiveToLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	custom := filepath.Join(home, "brew-bin")
	shell := filepath.Join(home, "fake-shell")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-ilc\" ]; then\n" +
		"  printf 'noisy rc error without markers\\n'\n" +
		"  exit 1\n" +
		"fi\n" +
		"printf 'banner%s%s%sfooter\\n' '" + pathProbeBegin + "' '" + custom + ":/usr/bin:/bin' '" + pathProbeEnd + "'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 2 * time.Second}
	got := resolver.shellPathDirs()
	want := []string{custom, "/usr/bin", "/bin"}
	if !slices.Equal(got, want) {
		t.Fatalf("shellPathDirs = %v, want %v", got, want)
	}
}

func TestShellPathDirsRejectsUnmarkedAbsolutePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	custom := filepath.Join(home, "real-shell-bin")
	shell := filepath.Join(home, "early-exit-shell")
	// Simulates an interactive rc file printing "/tmp" and exiting 0 before running the probe command.
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-ilc\" ]; then\n" +
		"  printf '/tmp\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"printf '%s%s%s\\n' '" + pathProbeBegin + "' '" + custom + ":/usr/bin' '" + pathProbeEnd + "'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 2 * time.Second}
	got := resolver.shellPathDirs()
	want := []string{custom, "/usr/bin"}
	if !slices.Equal(got, want) {
		t.Fatalf("shellPathDirs = %v, want %v (must reject unmarked /tmp)", got, want)
	}
}

func TestShellPathDirsCapsRunawayStdout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	shell := filepath.Join(home, "runaway-shell")
	script := "#!/bin/sh\nyes 'noisy-rc-line-0123456789012345678901234567890123456789'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 3 * time.Second}
	start := time.Now()
	got := resolver.shellPathDirs()
	elapsed := time.Since(start)
	if len(got) != 0 {
		t.Fatalf("runaway stdout shell must yield no dirs, got %v", got)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("runaway stdout was not canceled promptly on buffer limit: took %v", elapsed)
	}
}

func TestShellPathDirsTimeoutFallsBackCleanly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	shell := filepath.Join(home, "hanging-shell")
	script := "#!/bin/sh\nprintf 'banner before hang'\nsleep 10 &\nwait\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 200 * time.Millisecond}

	start := time.Now()
	gotShell := resolver.shellPathDirs()
	elapsed := time.Since(start)
	if len(gotShell) != 0 {
		t.Fatalf("timed-out shell must return no dirs, got %v", gotShell)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("shell probe did not respect timeout: took %v", elapsed)
	}

	enriched := resolver.EnrichedPath("/usr/bin:/bin:/usr/sbin:/sbin", "/app/runtime/bin")
	parts := filepath.SplitList(enriched)
	if len(parts) == 0 || parts[0] != "/app/runtime/bin" {
		t.Fatalf("first PATH entry = %v, want /app/runtime/bin", parts)
	}
	if !slices.Contains(parts, "/usr/local/bin") {
		t.Fatalf("enriched PATH missing /usr/local/bin fallback: %s", enriched)
	}
	if runtime.GOOS == "darwin" && !slices.Contains(parts, "/opt/homebrew/bin") {
		t.Fatalf("enriched PATH missing /opt/homebrew/bin fallback on darwin: %s", enriched)
	}
}

func TestShellPathDirsCachesAcrossCallsAndClones(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	counterFile := filepath.Join(home, "count")
	custom := filepath.Join(home, "custom-bin")
	shell := filepath.Join(home, "counting-shell")
	script := "#!/bin/sh\n" +
		"printf 'x' >> '" + counterFile + "'\n" +
		"printf '%s%s%s\\n' '" + pathProbeBegin + "' '" + custom + ":/usr/bin' '" + pathProbeEnd + "'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 2 * time.Second}
	_ = resolver.Dirs()
	_ = resolver.EnrichedPath("/usr/bin:/bin")
	clone := resolver.CloneWithSkipDirs("/app/runtime/bin")
	_ = clone.EnrichedPath("/usr/bin:/bin")

	data, err := os.ReadFile(counterFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 1 {
		t.Fatalf("login shell invoked %d times, want 1", len(data))
	}
}

func TestMergePathPriorityAndDeduplication(t *testing.T) {
	t.Run("macOS GUI launch places runtime first, then shell PATH, then fallbacks, deduplicated", func(t *testing.T) {
		got := mergePathForOS(
			"darwin", ':',
			"/Applications/PodGents.app/Contents/Resources/runtime/bin:/usr/bin:/bin:/usr/sbin:/sbin",
			[]string{"/data/runtime/bin", "/Applications/PodGents.app/Contents/Resources/runtime/bin", "/Users/me/.agy/bin"},
			[]string{"/Users/me/.nvm/versions/node/v24.3.0/bin", "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"},
			[]string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/local/sbin"},
		)
		want := strings.Join([]string{
			"/data/runtime/bin",
			"/Applications/PodGents.app/Contents/Resources/runtime/bin",
			"/Users/me/.agy/bin",
			"/Users/me/.nvm/versions/node/v24.3.0/bin",
			"/opt/homebrew/bin",
			"/usr/local/bin",
			"/usr/bin",
			"/bin",
			"/opt/homebrew/sbin",
			"/usr/local/sbin",
			"/usr/sbin",
			"/sbin",
		}, ":")
		if got != want {
			t.Fatalf("mergePathForOS(darwin) =\n  %s\nwant:\n  %s", got, want)
		}
	})

	t.Run("macOS fallback beats /usr/bin when login shell fails", func(t *testing.T) {
		got := mergePathForOS(
			"darwin", ':',
			"/usr/bin:/bin:/usr/sbin:/sbin",
			[]string{"/app/runtime/bin"},
			nil,
			[]string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin"},
		)
		parts := strings.Split(got, ":")
		if parts[0] != "/app/runtime/bin" || parts[1] != "/opt/homebrew/bin" {
			t.Fatalf("unexpected fallback ordering: %v", parts)
		}
		if slices.Index(parts, "/opt/homebrew/bin") >= slices.Index(parts, "/usr/bin") {
			t.Fatalf("/opt/homebrew/bin must precede /usr/bin on fallback: %v", parts)
		}
	})

	t.Run("preserves existing order without hoisting relative entries or fallback dirs on repeated merges", func(t *testing.T) {
		withDot := mergePathForOS(
			"darwin", ':',
			"/usr/bin:/bin:.",
			[]string{"/app/runtime/bin"},
			[]string{"/opt/homebrew/bin", "/usr/bin", "/bin"},
			[]string{"/opt/homebrew/bin", "/usr/local/bin"},
		)
		dotParts := strings.Split(withDot, ":")
		if slices.Index(dotParts, ".") <= slices.Index(dotParts, "/usr/bin") ||
			slices.Index(dotParts, ".") <= slices.Index(dotParts, "/bin") {
			t.Fatalf("relative entry '.' must never be hoisted ahead of system dirs: %v", dotParts)
		}

		// Consecutive merges (e.g. Desktop -> Daemon -> Executor) must be idempotent and never
		// hoist entries that originally came after /usr/bin.
		first := mergePathForOS(
			"darwin", ':',
			"/usr/bin:/bin:/usr/sbin:/sbin",
			[]string{"/app/runtime/bin"},
			[]string{"/Users/me/.nvm/bin", "/opt/homebrew/bin", "/usr/bin", "/bin"},
			[]string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/local/sbin"},
		)
		second := mergePathForOS(
			"darwin", ':',
			first,
			nil,
			[]string{"/Users/me/.nvm/bin", "/opt/homebrew/bin", "/usr/bin", "/bin"},
			[]string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/local/sbin"},
		)
		if second != first {
			t.Fatalf("consecutive merge was not idempotent:\nfirst:  %s\nsecond: %s", first, second)
		}
		secondParts := strings.Split(second, ":")
		if slices.Index(secondParts, "/opt/homebrew/sbin") <= slices.Index(secondParts, "/usr/bin") {
			t.Fatalf("fallback dir after /usr/bin must not be hoisted on repeated merge: %v", secondParts)
		}
	})

	t.Run("custom process PATH entries preserve their exact order", func(t *testing.T) {
		got := mergePathForOS(
			"linux", ':',
			"/custom/venv/bin:/usr/bin:/bin",
			[]string{"/app/runtime/bin"},
			[]string{"/home/user/.nvm/bin", "/usr/local/bin", "/usr/bin"},
			[]string{"/usr/local/bin"},
		)
		parts := strings.Split(got, ":")
		if !slices.Equal(parts[:5], []string{"/app/runtime/bin", "/custom/venv/bin", "/usr/bin", "/bin", "/home/user/.nvm/bin"}) {
			t.Fatalf("unexpected custom override ordering: %v", parts)
		}
		if slices.Contains(parts, "/opt/homebrew/bin") {
			t.Fatalf("linux PATH must not include macOS /opt/homebrew/bin: %v", parts)
		}
	})

	t.Run("Windows uses semicolons, deduplicates case-insensitively, and omits Unix paths", func(t *testing.T) {
		got := mergePathForOS(
			"windows", ';',
			`C:\Tools\;C:\Windows\System32;c:\tools`,
			[]string{`C:\PodGents\runtime\bin`},
			[]string{"/opt/homebrew/bin"},
			[]string{`C:\Users\me\AppData\Roaming\npm`, `c:\windows\system32\`},
		)
		want := `C:\PodGents\runtime\bin;C:\Tools;C:\Windows\System32;C:\Users\me\AppData\Roaming\npm`
		if got != want {
			t.Fatalf("mergePathForOS(windows) = %q, want %q", got, want)
		}
	})
}

func TestPrependPathDeduplicatesExistingEntry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX separator test")
	}
	env := []string{"FOO=bar", "PATH=/first:/target:/second:/target/"}
	got := pathFromEnv(PrependPath(env, "/target"))
	if got != "/target:/first:/second" {
		t.Fatalf("PrependPath = %q, want /target:/first:/second", got)
	}
}

func TestEnvWithResolvedPathAndInheritProcessPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	shellDir := filepath.Join(home, "homebrew-fake", "bin")
	shell := filepath.Join(home, "fake-shell")
	script := "#!/bin/sh\nprintf '%s%s%s\\n' '" + pathProbeBegin + "' '" + shellDir + ":/usr/bin:/bin' '" + pathProbeEnd + "'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	runtimeBin := filepath.Join(home, "app", "runtime", "bin")
	shimDir := filepath.Join(home, "data", "bin")
	agyBin := filepath.Join(home, ".gemini", "antigravity-cli", "bin", "agy")

	t.Setenv("PATH", runtimeBin+":/usr/bin:/bin:/usr/sbin:/sbin")
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 2 * time.Second}

	env := EnvWithResolvedPath(resolver, agyBin, shimDir, "", runtimeBin)
	parts := filepath.SplitList(pathFromEnv(env))
	if len(parts) < 4 || parts[0] != shimDir || parts[1] != runtimeBin || parts[2] != filepath.Dir(agyBin) || parts[3] != shellDir {
		t.Fatalf("unexpected resolved PATH order: %v", parts)
	}
	seen := map[string]bool{}
	for _, p := range parts {
		if seen[p] {
			t.Fatalf("duplicate PATH entry %q in %v", p, parts)
		}
		seen[p] = true
	}

	inherited := resolver.InheritProcessPath()
	inheritedParts := filepath.SplitList(inherited)
	if inheritedParts[0] != runtimeBin || !slices.Contains(inheritedParts, shellDir) {
		t.Fatalf("InheritProcessPath = %v, want %s first and %s included", inheritedParts, runtimeBin, shellDir)
	}
}

func TestDetectProbeInheritsUserShellPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	nodeDir := filepath.Join(home, "opt-homebrew-bin")
	writeTool(t, filepath.Join(nodeDir, "node"), 0o755)

	shell := filepath.Join(home, "fake-shell")
	shellScript := "#!/bin/sh\nprintf '%s%s%s\\n' '" + pathProbeBegin + "' '" + nodeDir + ":/usr/bin:/bin' '" + pathProbeEnd + "'\n"
	if err := os.WriteFile(shell, []byte(shellScript), 0o755); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(home, ".local", "bin")
	toolScript := "#!/bin/sh\n" +
		"command -v node >/dev/null 2>&1 || { echo 'node not found' >&2; exit 127; }\n" +
		"case \"$1\" in\n" +
		"  --version) echo '1.5.0' ;;\n" +
		"  --help) echo '--mode --model --resume --skill mcp' ;;\n" +
		"  *) echo '' ;;\n" +
		"esac\n"
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(toolScript), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", "/usr/bin:/bin")
	resolver := &PathResolver{Home: home, Shell: shell, Timeout: 2 * time.Second, LookPathDirect: exec.LookPath}
	detector := New(nil, nil, 5*time.Second)
	detector.LookPath = resolver.LookPath
	detector.PathResolver = resolver

	detection := detector.Detect(context.Background(), Pi)
	if !detection.Installed || detection.Version != "1.5.0" {
		t.Fatalf("probe must resolve node from login shell PATH, got %+v", detection)
	}
}
