package tools

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// PathResolver resolves the real location of tool executables.
//
// The process PATH alone is not enough: the daemon is usually started by launchd /
// systemd and does not inherit the PATH the user configured in an interactive shell
// (macOS launchd defaults to /usr/bin:/bin:/usr/sbin:/sbin), and where a tool lives
// depends on how it was installed — official scripts commonly use ~/.local/bin,
// Homebrew uses /opt/homebrew/bin, npm/pnpm/yarn global installs land in the Node
// version manager's bin, and bun, volta, asdf and mise each have their own directory.
// Resolution order:
//
//  1. process PATH (the most direct source when running in the foreground);
//  2. the user's own install directories (official script's ~/.local/bin, npm/bun/volta/asdf/mise,
//     plus nvm/fnm multi-version bins, newest version first);
//  3. the PATH of the user's interactive login shell (when the tool is installed elsewhere,
//     only the user's rc knows where);
//  4. system directories (Homebrew, /usr/local/bin, /usr/bin).
//
// User-level directories come before system ones: a machine may hold an old version in a
// system directory, while the user's own install is the one they mean to use.
//
// Probing and actual execution use the same resolver: a tool judged "installed" must
// really be launchable.
type PathResolver struct {
	// Shell is the shell used to read the user PATH; defaults to $SHELL, falling back to /bin/sh.
	Shell string
	// Home overrides the user home directory; defaults to os.UserHomeDir.
	Home string
	// Timeout caps reading the shell PATH: probing must continue even if the user's rc blocks.
	Timeout time.Duration
	// LookPathDirect looks up only via the process PATH (default exec.LookPath); injectable for tests.
	LookPathDirect func(string) (string, error)
	// SkipDirs are never searched, so a launcher the host process adds to PATH cannot hide a
	// copy the user installed elsewhere.
	SkipDirs []string

	once sync.Once
	dirs []string
}

// NewPathResolver builds a resolver.
func NewPathResolver() *PathResolver {
	return &PathResolver{Timeout: 5 * time.Second, LookPathDirect: exec.LookPath}
}

var defaultResolver = NewPathResolver()

// DefaultPathResolver returns the process-wide shared resolver: the shell PATH is read
// only once, so repeated heartbeat probes do not keep spawning a login shell.
func DefaultPathResolver() *PathResolver { return defaultResolver }

// LookPath returns the absolute path of an executable.
func (r *PathResolver) LookPath(binary string) (string, error) {
	binary = strings.TrimSpace(binary)
	if binary == "" {
		return "", &exec.Error{Name: binary, Err: exec.ErrNotFound}
	}
	// When configured as an explicit path, use it as configured and do not fall back to a
	// same-named program: user overrides must be respected.
	if filepath.IsAbs(binary) || strings.ContainsRune(binary, os.PathSeparator) {
		if executableFile(binary) {
			return binary, nil
		}
		return "", &exec.Error{Name: binary, Err: exec.ErrNotFound}
	}
	if r.LookPathDirect != nil {
		if path, err := r.LookPathDirect(binary); err == nil {
			return path, nil
		}
	}
	// A same-named file that exists but is not executable (permissions/ownership) is
	// different from "not installed"; report them separately.
	notExecutable := false
	for _, dir := range r.Dirs() {
		candidate := filepath.Join(dir, binary)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			if executableFile(candidate) {
				return candidate, nil
			}
			notExecutable = true
		}
	}
	if notExecutable {
		return "", &exec.Error{Name: binary, Err: fs.ErrPermission}
	}
	return "", &exec.Error{Name: binary, Err: exec.ErrNotFound}
}

// Dirs returns candidate directories in resolution priority order, deduplicated.
// The result is cached per process.
func (r *PathResolver) Dirs() []string {
	r.once.Do(func() { r.dirs = r.buildDirs() })
	return r.dirs
}

func (r *PathResolver) buildDirs() []string {
	seen := make(map[string]bool, 24)
	dirs := make([]string, 0, 24)
	skipped := make(map[string]bool, len(r.SkipDirs))
	for _, dir := range r.SkipDirs {
		skipped[filepath.Clean(strings.TrimSpace(dir))] = true
	}
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" || !filepath.IsAbs(dir) || seen[dir] || skipped[filepath.Clean(dir)] {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		add(dir)
	}
	home := strings.TrimSpace(r.Home)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home != "" {
		for _, rel := range []string{
			".local/bin",
			"bin",
			".npm-global/bin",
			".bun/bin",
			".volta/bin",
			".asdf/shims",
			".local/share/pnpm",
			"Library/pnpm",
			".local/share/mise/shims",
			".claude/local",
		} {
			add(filepath.Join(home, rel))
		}
		// Version manager directories carry version numbers; newest version first.
		for _, dir := range versionedBinDirs(filepath.Join(home, ".nvm", "versions", "node"), "bin") {
			add(dir)
		}
		for _, dir := range versionedBinDirs(filepath.Join(home, ".fnm", "node-versions"), filepath.Join("installation", "bin")) {
			add(dir)
		}
	}
	for _, dir := range r.shellPathDirs() {
		add(dir)
	}
	switch runtime.GOOS {
	case "windows":
		add(filepath.Join(os.Getenv("APPDATA"), "npm"))
		add(filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"))
	case "darwin":
		add("/opt/homebrew/bin")
		add("/opt/homebrew/sbin")
	}
	add("/usr/local/bin")
	add("/usr/bin")
	add("/bin")
	return dirs
}

// shellPathDirs reads the PATH of the user's interactive login shell.
//
// Interactive (-i) rather than login-only (-l): users typically put PATH extensions such as
// nvm or brew shellenv in .zshrc/.bashrc, which only take effect in an interactive shell.
// Try both flags once; if neither works, give up and fall back to the common install directories.
func (r *PathResolver) shellPathDirs() []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	shell := strings.TrimSpace(r.Shell)
	if shell == "" {
		shell = strings.TrimSpace(os.Getenv("SHELL"))
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	for _, flag := range []string{"-ilc", "-lc"} {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		output, err := exec.CommandContext(ctx, shell, flag, `printf %s "$PATH"`).Output()
		cancel()
		if err != nil && len(output) == 0 {
			continue
		}
		if dirs := parsePathOutput(string(output)); len(dirs) > 0 {
			return dirs
		}
	}
	return nil
}

// parsePathOutput extracts PATH from shell output: interactive shell banners/prompts mix
// into stdout, so only the last non-empty line is used.
func parsePathOutput(output string) []string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line != "" {
			return filepath.SplitList(line)
		}
	}
	return nil
}

// versionedBinDirs returns directories of the form <root>/<version>/<suffix>, newest version first.
func versionedBinDirs(root, suffix string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	type candidate struct {
		version string
		dir     string
	}
	found := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name(), suffix)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		found = append(found, candidate{version: entry.Name(), dir: dir})
	}
	sort.SliceStable(found, func(i, j int) bool {
		return compareVersions(found[i].version, found[j].version) > 0
	})
	dirs := make([]string, 0, len(found))
	for _, item := range found {
		dirs = append(dirs, item.dir)
	}
	return dirs
}

// EnvWithBinaryPath returns the inherited environment with the tool's own directory placed
// first in PATH.
//
// npm-installed codex/pi are `#!/usr/bin/env node` scripts and node lives in the same directory;
// when the daemon's PATH has been trimmed by launchd/systemd, even the version cannot be read
// without this entry. Probing and execution must both use this environment, otherwise a found
// executable may fail to run.
func EnvWithBinaryPath(binary string) []string {
	env := os.Environ()
	dir := filepath.Dir(strings.TrimSpace(binary))
	if dir == "" || dir == "." {
		return env
	}
	sep := string(os.PathListSeparator)
	for index, item := range env {
		if !strings.HasPrefix(item, "PATH=") {
			continue
		}
		current := strings.TrimPrefix(item, "PATH=")
		if current == dir || strings.HasPrefix(current, dir+sep) {
			return env
		}
		if current == "" {
			env[index] = "PATH=" + dir
		} else {
			env[index] = "PATH=" + dir + sep + current
		}
		return env
	}
	return append(env, "PATH="+dir)
}

// PrependPath puts dir first in the PATH entry of env; replaces an existing entry and never
// duplicates. Returns env unchanged when dir is empty. Used to make the platform git shim
// visible to Agent tool processes.
func PrependPath(env []string, dir string) []string {
	if dir == "" {
		return env
	}
	sep := string(os.PathListSeparator)
	for index, item := range env {
		if !strings.HasPrefix(item, "PATH=") {
			continue
		}
		current := strings.TrimPrefix(item, "PATH=")
		if current == dir || strings.HasPrefix(current, dir+sep) {
			return env
		}
		if current == "" {
			env[index] = "PATH=" + dir
		} else {
			env[index] = "PATH=" + dir + sep + current
		}
		return env
	}
	return append(env, "PATH="+dir)
}

// executableFile reports whether path is an executable file; Windows does not check the execute bit.
func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}
