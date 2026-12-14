package tools

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	pathProbeBegin          = "__PODGENTS_PATH_BEGIN__"
	pathProbeEnd            = "__PODGENTS_PATH_END__"
	maxShellPathOutputBytes = 256 * 1024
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

	once      sync.Once
	dirs      []string
	shellOnce sync.Once
	shellDirs []string
}

// NewPathResolver builds a resolver.
func NewPathResolver() *PathResolver {
	return &PathResolver{Timeout: 5 * time.Second, LookPathDirect: exec.LookPath}
}

var defaultResolver = NewPathResolver()

// DefaultPathResolver returns the process-wide shared resolver: the shell PATH is read
// only once, so repeated heartbeat probes do not keep spawning a login shell.
func DefaultPathResolver() *PathResolver { return defaultResolver }

// CloneWithSkipDirs returns a resolver that reuses this resolver's cached login shell PATH
// while excluding skipDirs from LookPath results.
func (r *PathResolver) CloneWithSkipDirs(skipDirs ...string) *PathResolver {
	if r == nil {
		r = DefaultPathResolver()
	}
	shellDirs := r.shellPathDirs()
	clone := &PathResolver{
		Shell:          r.Shell,
		Home:           r.Home,
		Timeout:        r.Timeout,
		LookPathDirect: nil,
		SkipDirs:       append([]string(nil), skipDirs...),
		shellDirs:      append([]string(nil), shellDirs...),
	}
	clone.shellOnce.Do(func() {})
	return clone
}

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
	for _, dir := range r.systemFallbackDirs() {
		add(dir)
	}
	add("/usr/bin")
	add("/bin")
	return dirs
}

// shellPathDirs reads and caches the PATH of the user's interactive login shell.
//
// Interactive (-i) rather than login-only (-l): users typically put PATH extensions such as
// nvm or brew shellenv in .zshrc/.bashrc, which only take effect in an interactive shell.
// Try both flags once; if neither works, give up and fall back to the common install directories.
func (r *PathResolver) shellPathDirs() []string {
	r.shellOnce.Do(func() {
		r.shellDirs = r.probeShellPathDirs()
	})
	return r.shellDirs
}

func (r *PathResolver) probeShellPathDirs() []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	shell := strings.TrimSpace(r.Shell)
	if shell == "" {
		shell = defaultLoginShell(runtime.GOOS, os.Getenv("SHELL"), executableFile)
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	probeCmd := shellPathCommand(shell)
	for _, flag := range []string{"-ilc", "-lc"} {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		cmd := exec.CommandContext(ctx, shell, flag, probeCmd)
		cmd.Stdin = nil
		cmd.Stderr = nil
		stdout := &boundedOutputBuffer{limit: maxShellPathOutputBytes, onOverflow: cancel}
		cmd.Stdout = stdout
		configureShellProbe(cmd)
		_ = cmd.Run()
		cancel()
		if dirs := parseMarkedPathOutput(stdout.String()); len(dirs) > 0 {
			return dirs
		}
	}
	return nil
}

// boundedOutputBuffer caps captured shell stdout to prevent noisy or runaway rc files from
// exhausting memory; once the limit is exceeded, onOverflow cancels the probe immediately.
type boundedOutputBuffer struct {
	buf        bytes.Buffer
	limit      int
	overflow   bool
	onOverflow func()
}

func (b *boundedOutputBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			_, _ = b.buf.Write(p)
			return len(p), nil
		}
		_, _ = b.buf.Write(p[:remaining])
	}
	if !b.overflow {
		b.overflow = true
		if b.onOverflow != nil {
			b.onOverflow()
		}
	}
	return len(p), nil
}

func (b *boundedOutputBuffer) String() string {
	return b.buf.String()
}

// defaultLoginShell chooses the login shell binary from $SHELL or OS defaults.
func defaultLoginShell(goos, envShell string, exists func(string) bool) string {
	candidates := make([]string, 0, 4)
	if trimmed := strings.TrimSpace(envShell); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	if goos == "darwin" {
		candidates = append(candidates, "/bin/zsh", "/bin/bash", "/bin/sh")
	} else {
		candidates = append(candidates, "/bin/bash", "/bin/zsh", "/bin/sh")
	}
	for _, candidate := range candidates {
		if exists == nil || exists(candidate) {
			return candidate
		}
	}
	return "/bin/sh"
}

// shellPathCommand returns a shell command that prints PATH wrapped in sentinel markers
// so rc banners or prompts cannot pollute the extracted directories.
func shellPathCommand(shell string) string {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(shell)))
	if base == "fish" {
		return `printf '\n` + pathProbeBegin + `%s` + pathProbeEnd + `\n' (string join : $PATH)`
	}
	return `printf '\n` + pathProbeBegin + `%s` + pathProbeEnd + `\n' "$PATH"`
}

// parseMarkedPathOutput extracts PATH entries enclosed between the probe sentinel markers.
func parseMarkedPathOutput(output string) []string {
	start := strings.LastIndex(output, pathProbeBegin)
	if start < 0 {
		return nil
	}
	rest := output[start+len(pathProbeBegin):]
	end := strings.Index(rest, pathProbeEnd)
	if end < 0 {
		return nil
	}
	raw := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(rest[:end], "\r", ""), "\n", ""))
	if raw == "" {
		return nil
	}
	return filterAbsPathDirs(filepath.SplitList(raw))
}

// parsePathOutput extracts PATH from shell output: prefers sentinel-delimited output and
// falls back to the last non-empty line for simple or stubbed shells.
func parsePathOutput(output string) []string {
	if dirs := parseMarkedPathOutput(output); len(dirs) > 0 {
		return dirs
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line != "" {
			if dirs := filterAbsPathDirs(filepath.SplitList(line)); len(dirs) > 0 {
				return dirs
			}
		}
	}
	return nil
}

func filterAbsPathDirs(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	dirs := make([]string, 0, len(raw))
	for _, entry := range raw {
		entry = strings.TrimSpace(entry)
		if entry == "" || !filepath.IsAbs(entry) {
			continue
		}
		clean := filepath.Clean(entry)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		dirs = append(dirs, clean)
	}
	return dirs
}

func (r *PathResolver) systemFallbackDirs() []string {
	switch runtime.GOOS {
	case "windows":
		var dirs []string
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			dirs = append(dirs, filepath.Join(appData, "npm"))
		}
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			dirs = append(dirs, filepath.Join(localAppData, "Programs"))
		}
		return dirs
	case "darwin":
		return []string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/local/sbin"}
	default:
		return []string{"/usr/local/bin", "/usr/local/sbin"}
	}
}

// childFallbackDirs returns fallback directories appended to child PATH values when not already
// present in the process or login shell PATH. User-level directories are included only when they
// exist on disk, while standard package-manager directories are always retained as fallbacks.
func (r *PathResolver) childFallbackDirs() []string {
	var dirs []string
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
			candidate := filepath.Join(home, rel)
			if dirExists(candidate) {
				dirs = append(dirs, candidate)
			}
		}
		dirs = append(dirs, versionedBinDirs(filepath.Join(home, ".nvm", "versions", "node"), "bin")...)
		dirs = append(dirs, versionedBinDirs(filepath.Join(home, ".fnm", "node-versions"), filepath.Join("installation", "bin"))...)
	}
	dirs = append(dirs, r.systemFallbackDirs()...)
	return dirs
}

func dirExists(target string) bool {
	info, err := os.Stat(target)
	return err == nil && info.IsDir()
}

// EnrichedPath merges prependDirs, currentPath, the user's cached login shell PATH, and platform
// fallback directories in priority order with deduplication.
func (r *PathResolver) EnrichedPath(currentPath string, prependDirs ...string) string {
	return MergePath(currentPath, prependDirs, r.shellPathDirs(), r.childFallbackDirs())
}

// InheritProcessPath enriches the current process's PATH with the user's login shell PATH and
// fallback directories while preserving any higher-priority directories already present.
func (r *PathResolver) InheritProcessPath() string {
	current := os.Getenv("PATH")
	enriched := r.EnrichedPath(current)
	if enriched != "" && enriched != current {
		_ = os.Setenv("PATH", enriched)
	}
	return enriched
}

// MergePath builds an ordered, deduplicated PATH string combining priority directories,
// current process PATH entries, login shell PATH entries, and platform fallback directories.
func MergePath(currentPath string, prependDirs, shellDirs, fallbackDirs []string) string {
	return mergePathForOS(runtime.GOOS, os.PathListSeparator, currentPath, prependDirs, shellDirs, fallbackDirs)
}

func mergePathForOS(goos string, sep rune, currentPath string, prependDirs, shellDirs, fallbackDirs []string) string {
	seen := make(map[string]bool, 32)
	result := make([]string, 0, 32)
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		key, cleaned := normalizePathEntry(goos, trimmed)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		result = append(result, cleaned)
	}

	currentEntries := splitPathList(sep, currentPath)
	if goos == "windows" {
		for _, dir := range prependDirs {
			add(dir)
		}
		for _, dir := range currentEntries {
			add(dir)
		}
		for _, dir := range fallbackDirs {
			add(dir)
		}
		return strings.Join(result, string(sep))
	}

	prependKeys := make(map[string]bool, len(prependDirs))
	for _, dir := range prependDirs {
		if key, _ := normalizePathEntry(goos, dir); key != "" {
			prependKeys[key] = true
		}
	}

	// Only treat currentPath as a bare GUI/launchd PATH when every entry is either a base system
	// directory or already covered by prependDirs. Otherwise preserve currentPath's existing order
	// verbatim so relative entries (such as ".") and user-ordered directories are never hoisted
	// ahead of system directories, and repeated merges stay idempotent.
	minimalCurrent := isMinimalUnixPath(goos, currentEntries, prependKeys)

	for _, dir := range prependDirs {
		add(dir)
	}
	if minimalCurrent {
		for _, dir := range shellDirs {
			add(dir)
		}
		for _, dir := range fallbackDirs {
			add(dir)
		}
		for _, dir := range currentEntries {
			add(dir)
		}
	} else {
		for _, dir := range currentEntries {
			add(dir)
		}
		for _, dir := range shellDirs {
			add(dir)
		}
		for _, dir := range fallbackDirs {
			add(dir)
		}
	}
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		add(dir)
	}
	return strings.Join(result, string(sep))
}

func isMinimalUnixPath(goos string, entries []string, prependKeys map[string]bool) bool {
	for _, entry := range entries {
		key, cleaned := normalizePathEntry(goos, entry)
		if key == "" {
			continue
		}
		if prependKeys[key] || isUnixBaseSystemDir(cleaned) {
			continue
		}
		return false
	}
	return true
}

func splitPathList(sep rune, raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, string(sep))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func normalizePathEntry(goos, raw string) (key string, cleaned string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	if goos == "windows" {
		cleaned = strings.ReplaceAll(trimmed, "/", `\`)
		for len(cleaned) > 3 && strings.HasSuffix(cleaned, `\`) {
			cleaned = strings.TrimSuffix(cleaned, `\`)
		}
		return strings.ToLower(cleaned), cleaned
	}
	cleaned = path.Clean(trimmed)
	return cleaned, cleaned
}

func isUnixBaseSystemDir(cleanDir string) bool {
	switch cleanDir {
	case "/usr/bin", "/bin", "/usr/sbin", "/sbin":
		return true
	default:
		return false
	}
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

// EnvWithResolvedPath returns the inherited environment with PATH enriched from resolver's
// login shell PATH and fallback directories, keeping prependDirs and the binary's directory first
// in order without duplicates.
func EnvWithResolvedPath(resolver *PathResolver, binary string, prependDirs ...string) []string {
	if resolver == nil {
		resolver = DefaultPathResolver()
	}
	env := os.Environ()
	priority := make([]string, 0, len(prependDirs)+1)
	for _, dir := range prependDirs {
		if trimmed := strings.TrimSpace(dir); trimmed != "" {
			priority = append(priority, trimmed)
		}
	}
	if binDir := filepath.Dir(strings.TrimSpace(binary)); binDir != "" && binDir != "." {
		priority = append(priority, binDir)
	}
	merged := resolver.EnrichedPath(envPathValue(env), priority...)
	return setEnvPath(env, merged)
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
	return PrependPath(env, dir)
}

// PrependPath puts dir first in the PATH entry of env, removing any duplicate occurrences while
// preserving the order of remaining entries. Returns env unchanged when dir is empty.
func PrependPath(env []string, dir string) []string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return env
	}
	current := envPathValue(env)
	entries := append([]string{dir}, splitPathList(os.PathListSeparator, current)...)
	seen := make(map[string]bool, len(entries))
	deduped := make([]string, 0, len(entries))
	for _, entry := range entries {
		key, cleaned := normalizePathEntry(runtime.GOOS, entry)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, cleaned)
	}
	return setEnvPath(env, strings.Join(deduped, string(os.PathListSeparator)))
}

func isPathEnvEntry(item string) bool {
	key, _, ok := strings.Cut(item, "=")
	if !ok {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(key, "PATH")
	}
	return key == "PATH"
}

func envPathValue(env []string) string {
	for _, item := range env {
		if isPathEnvEntry(item) {
			_, value, _ := strings.Cut(item, "=")
			return value
		}
	}
	return ""
}

func setEnvPath(env []string, value string) []string {
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, item := range env {
		if isPathEnvEntry(item) {
			if !replaced {
				key, _, _ := strings.Cut(item, "=")
				out = append(out, key+"="+value)
				replaced = true
			}
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, "PATH="+value)
	}
	return out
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
