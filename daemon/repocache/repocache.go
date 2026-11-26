// Package repocache manages workspace-level Git repository caches.
//
// Goal: within a workspace, the first topic to clone a repository performs the full
// object download once; later topics check out independent worktrees from the cached
// bare mirror without re-downloading the full repository.
//
// Layout (<workspace_root>/<workspace_id>/repos/):
//   - <key>.git/        bare mirror; Git objects are kept only here
//   - <key>.lock        lock for concurrent create/update of the same repository
//   - manifest.json     repository summary reportable to the control plane (no local absolute paths or credentials)
//
// Worktrees live in each topic's own Agent working directory and share no files. The mirror
// is maintained only by the platform; commits made by the Agent in a worktree are not written
// back to the mirror's HEAD until the next fetch.
package repocache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

const (
	// ManifestFile is the repository cache manifest file name.
	ManifestFile = "manifest.json"
	// manifestVersion is the manifest format version; unknown versions are treated as an empty manifest to avoid misreads during upgrades.
	manifestVersion = 1
	// maxRepositories caps repositories reported per workspace, keeping abnormal directories from bloating heartbeats.
	maxRepositories = 200
	// maxURLBytes limits the repository URL length.
	maxURLBytes = 2048
	// cloneTimeout is the hard limit for creating the initial bare mirror.
	cloneTimeout = 15 * time.Minute
	// fetchTimeout is the hard limit for incremental updates of an existing mirror; old commits remain usable on failure.
	fetchTimeout = 10 * time.Minute
	// worktreeTimeout is the hard limit for checking out a worktree.
	worktreeTimeout = 2 * time.Minute
)

// Entry is a reportable summary of a cached repository. It contains no local paths or remote credentials.
type Entry struct {
	URL           string    `json:"url"`
	Name          string    `json:"name"`
	DefaultBranch string    `json:"default_branch,omitempty"`
	WorktreeCount int       `json:"worktree_count"`
	LastUsedAt    time.Time `json:"last_used_at"`
	LastFetchedAt time.Time `json:"last_fetched_at,omitempty"`
}

// Manifest is the workspace repository cache summary.
type Manifest struct {
	Version      int     `json:"version"`
	Repositories []Entry `json:"repositories"`
}

// ReportedEntry holds stable fields for heartbeat reporting (same shape as Entry; named separately so callers don't depend on cache internals).
type ReportedEntry struct {
	URL           string
	Name          string
	DefaultBranch string
	WorktreeCount int
	LastUsedAt    time.Time
}

// ErrTargetExists means the target directory already exists and is not empty; callers should defer to the real git error output.
var ErrTargetExists = errors.New("clone target already exists and is not empty")

// CheckoutOptions holds parameters for checking out a worktree from the cache.
type CheckoutOptions struct {
	// Root is the workspace repository cache root directory.
	Root string
	// URL is the original clone URL; it may contain credentials but is never written to the manifest.
	URL string
	// Dir is the worktree target directory; it must be an absolute path.
	Dir string
	// Branch is the optional branch; empty means the remote default branch.
	Branch string
	// Git is the real git executable; empty uses git from PATH.
	Git string
}

// CheckoutResult describes the checkout result.
type CheckoutResult struct {
	Mirror   string
	Reused   bool
	Branch   string
	Warning  string
	Worktree string
}

// Load reads the manifest. A missing file or unknown format returns an empty manifest rather than
// an error: the manifest is only reporting data, so a corrupted file should not block cloning.
func Load(root string) Manifest {
	manifest := Manifest{Version: manifestVersion, Repositories: []Entry{}}
	if strings.TrimSpace(root) == "" {
		return manifest
	}
	data, err := os.ReadFile(filepath.Join(root, ManifestFile))
	if err != nil {
		return manifest
	}
	var stored Manifest
	if err := json.Unmarshal(data, &stored); err != nil || stored.Version != manifestVersion {
		return manifest
	}
	for _, entry := range stored.Repositories {
		if strings.TrimSpace(entry.URL) == "" || strings.TrimSpace(entry.Name) == "" {
			continue
		}
		if len(manifest.Repositories) >= maxRepositories {
			break
		}
		manifest.Repositories = append(manifest.Repositories, entry)
	}
	return manifest
}

// Report returns heartbeat reporting entries, newest-used first so the latest repositories survive the cap.
// It returns nil when the manifest file is absent: callers should read that as "nothing to report this time",
// not "cache cleared".
func Report(root string) []ReportedEntry {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(root, ManifestFile)); err != nil {
		return nil
	}
	manifest := Load(root)
	entries := make([]ReportedEntry, 0, len(manifest.Repositories))
	for _, entry := range manifest.Repositories {
		entries = append(entries, ReportedEntry{
			URL: entry.URL, Name: entry.Name, DefaultBranch: entry.DefaultBranch,
			WorktreeCount: entry.WorktreeCount, LastUsedAt: entry.LastUsedAt,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].LastUsedAt.After(entries[j].LastUsedAt)
	})
	return entries
}

// NormalizeURL normalizes a repository URL and derives the repository name.
//
// Different spellings of the same repository must map to one cache key: scheme/host case,
// trailing slash, `.git` suffix, query string, fragment, and credentials in HTTP(S) URLs
// are ignored. SSH URLs keep the username (usually git); otherwise ssh://git@host/...
// would become the current system user and fail authentication.
func NormalizeURL(raw string) (normalized, name string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", errors.New("repository url is required")
	}
	if len(raw) > maxURLBytes {
		return "", "", fmt.Errorf("repository url exceeds %d bytes", maxURLBytes)
	}
	if strings.ContainsAny(raw, "\x00\r\n\t") {
		return "", "", errors.New("repository url contains control characters")
	}

	scheme := ""
	if index := strings.Index(raw, "://"); index > 0 {
		scheme = strings.ToLower(raw[:index])
	}
	if scheme == "" {
		// scp style: git@host:path (excluding Windows drive letters and local relative paths).
		at := strings.LastIndex(raw, "@")
		if at >= 0 && !looksLikeLocalPath(raw) {
			hostPart := raw[at+1:]
			if colon := strings.Index(hostPart, ":"); colon > 0 && !strings.Contains(hostPart, "://") {
				host := strings.ToLower(strings.TrimSpace(hostPart[:colon]))
				path := strings.TrimRight(strings.TrimSpace(hostPart[colon+1:]), "/")
				path = strings.TrimSuffix(path, ".git")
				if host == "" || path == "" {
					return "", "", errors.New("repository url is invalid")
				}
				normalized = raw[:at+1] + host + ":" + path
				return normalized, nameFromPath(path), nil
			}
		}
		cleaned := filepath.Clean(raw)
		if absolute, absErr := filepath.Abs(cleaned); absErr == nil {
			cleaned = absolute
		}
		return cleaned, nameFromPath(cleaned), nil
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return "", "", errors.New("repository url is invalid")
	}
	switch scheme {
	case "http", "https", "ssh", "git", "file":
	default:
		return "", "", fmt.Errorf("unsupported repository scheme %q", scheme)
	}
	parsed.Scheme = scheme
	if parsed.Host != "" {
		host := strings.ToLower(parsed.Hostname())
		if port := parsed.Port(); port != "" {
			host = net.JoinHostPort(host, port)
		}
		parsed.Host = host
	}
	if parsed.User != nil {
		// Keep the username only for SSH/Git schemes; HTTP(S) userinfo is usually an access token and must not be written to the manifest.
		if (scheme == "ssh" || scheme == "git") && !hasPassword(parsed.User) {
			parsed.User = url.User(parsed.User.Username())
		} else {
			parsed.User = nil
		}
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	path := strings.TrimRight(parsed.Path, "/")
	path = strings.TrimSuffix(path, ".git")
	parsed.Path = path
	normalized = parsed.String()
	return normalized, nameFromPath(path), nil
}

func hasPassword(user *url.Userinfo) bool {
	_, ok := user.Password()
	return ok
}

func looksLikeLocalPath(raw string) bool {
	return strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "./") ||
		strings.HasPrefix(raw, "../") || strings.HasPrefix(raw, "~") ||
		(len(raw) > 1 && raw[1] == ':') || !strings.Contains(raw, ":")
}

func nameFromPath(value string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(value), "/\\")
	trimmed = strings.TrimSuffix(trimmed, ".git")
	base := filepath.Base(filepath.FromSlash(trimmed))
	if base == "." || base == string(filepath.Separator) || base == "" {
		base = "repository"
	}
	runes := []rune(base)
	if len(runes) > 120 {
		base = string(runes[:120])
	}
	return base
}

func cacheKey(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:16])
}

// Checkout checks out an independent worktree from the workspace cache. The first call creates
// the bare mirror; later calls only do an incremental fetch and worktree add. If the fetch fails,
// the cached old commits are used and a Warning explains it.
func Checkout(ctx context.Context, opts CheckoutOptions) (CheckoutResult, error) {
	normalized, name, err := NormalizeURL(opts.URL)
	if err != nil {
		return CheckoutResult{}, err
	}
	root := strings.TrimSpace(opts.Root)
	if root == "" {
		return CheckoutResult{}, errors.New("repository cache root is required")
	}
	target := strings.TrimSpace(opts.Dir)
	if target == "" {
		return CheckoutResult{}, errors.New("worktree target is required")
	}
	if !filepath.IsAbs(target) {
		return CheckoutResult{}, errors.New("worktree target must be absolute")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return CheckoutResult{}, fmt.Errorf("create repository cache: %w", err)
	}
	key := cacheKey(normalized)
	locksDir := filepath.Join(root, "locks")
	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return CheckoutResult{}, fmt.Errorf("create repository locks: %w", err)
	}
	lock := flock.New(filepath.Join(locksDir, key+".lock"))
	if err := lock.Lock(); err != nil {
		return CheckoutResult{}, fmt.Errorf("lock repository cache: %w", err)
	}
	defer func() { _ = lock.Unlock() }()

	mirror := filepath.Join(root, key+".git")
	_, statErr := os.Stat(mirror)
	reused := statErr == nil
	if statErr != nil && !os.IsNotExist(statErr) {
		return CheckoutResult{}, fmt.Errorf("inspect repository cache: %w", statErr)
	}
	if !reused {
		if err := cloneMirror(ctx, opts.Git, opts.URL, normalized, mirror); err != nil {
			return CheckoutResult{}, err
		}
	}

	warning := ""
	fetchedAt := time.Now().UTC()
	if reused {
		if err := fetchMirror(ctx, opts.Git, mirror); err != nil {
			warning = fmt.Sprintf("could not refresh cached repository: %v", err)
			fetchedAt = time.Time{}
		}
	}

	ref := "HEAD"
	branch := strings.TrimSpace(opts.Branch)
	if branch != "" {
		ref = "refs/heads/" + strings.TrimPrefix(branch, "refs/heads/")
	}
	git := realGit(opts.Git)
	if out, err := runGit(ctx, git, "", worktreeTimeout, "-C", mirror, "rev-parse", "--verify", ref+"^{commit}"); err != nil {
		return CheckoutResult{}, fmt.Errorf("resolve %s: %s", ref, firstLine(out, err))
	}

	if err := ensureEmptyTarget(target); err != nil {
		return CheckoutResult{}, err
	}
	// Prune worktree records left after directories were deleted manually, so the cached worktree count does not grow.
	_, _ = runGit(ctx, git, "", worktreeTimeout, "-C", mirror, "worktree", "prune")

	out, err := runGit(ctx, git, "", worktreeTimeout, "-C", mirror, "worktree", "add", "--detach", target, ref)
	if err != nil {
		return CheckoutResult{}, fmt.Errorf("create worktree: %s", firstLine(out, err))
	}

	defaultBranch := ""
	if value, err := runGit(ctx, git, "", worktreeTimeout, "-C", mirror, "symbolic-ref", "--short", "HEAD"); err == nil {
		defaultBranch = strings.TrimSpace(value)
	}
	worktrees := countWorktrees(ctx, git, mirror)
	if err := updateManifest(root, Entry{
		URL: normalized, Name: name, DefaultBranch: defaultBranch,
		WorktreeCount: worktrees, LastUsedAt: time.Now().UTC(),
		LastFetchedAt: fetchedAt,
	}); err != nil {
		warning = joinWarning(warning, "could not update repository manifest: "+err.Error())
	}
	return CheckoutResult{
		Mirror: mirror, Reused: reused, Branch: defaultBranch,
		Warning: warning, Worktree: target,
	}, nil
}

// RegisterExisting registers a full worktree that the Agent cloned directly with git as a cache.
//
// Call it only after a real clone has succeeded; it builds the bare mirror from local objects
// without network access. Shallow clones are not registered, since a shallow repository is not
// a reliable source for later full worktrees.
func RegisterExisting(ctx context.Context, opts CheckoutOptions) error {
	normalized, name, err := NormalizeURL(opts.URL)
	if err != nil {
		return err
	}
	root := strings.TrimSpace(opts.Root)
	target := strings.TrimSpace(opts.Dir)
	if root == "" || target == "" {
		return errors.New("repository cache root and worktree target are required")
	}
	git := realGit(opts.Git)
	if out, err := runGit(ctx, git, "", worktreeTimeout, "-C", target, "rev-parse", "--is-inside-work-tree"); err != nil ||
		strings.TrimSpace(out) != "true" {
		return errors.New("worktree is not a git repository")
	}
	if out, err := runGit(ctx, git, "", worktreeTimeout, "-C", target, "rev-parse", "--is-shallow-repository"); err == nil &&
		strings.TrimSpace(out) == "true" {
		return errors.New("shallow clones are not cached")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	locksDir := filepath.Join(root, "locks")
	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return err
	}
	key := cacheKey(normalized)
	lock := flock.New(filepath.Join(locksDir, key+".lock"))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()

	mirror := filepath.Join(root, key+".git")
	if _, err := os.Stat(mirror); err == nil {
		// The mirror exists but its manifest entry may be missing (e.g. deleted manually): add a record without rebuilding the mirror.
		defaultBranch := ""
		if value, err := runGit(ctx, git, "", worktreeTimeout, "-C", mirror, "symbolic-ref", "--short", "HEAD"); err == nil {
			defaultBranch = strings.TrimSpace(value)
		}
		return updateManifest(root, Entry{
			URL: normalized, Name: name, DefaultBranch: defaultBranch,
			WorktreeCount: countWorktrees(ctx, git, mirror), LastUsedAt: time.Now().UTC(),
		})
	}
	tmp := mirror + ".tmp-" + fmt.Sprint(os.Getpid())
	_ = os.RemoveAll(tmp)
	defer func() { _ = os.RemoveAll(tmp) }()
	if _, err := runGit(ctx, git, "", cloneTimeout, "clone", "--mirror", "--local", target, tmp); err != nil {
		return fmt.Errorf("cache existing clone: %w", err)
	}
	// A local clone's origin points at the worktree path; it must be reset to the real remote or
	// the cache cannot update. Use the normalized URL: credentials in HTTP(S) userinfo / query
	// strings are not written to the repository config.
	if _, err := runGit(ctx, git, "", worktreeTimeout, "-C", tmp, "remote", "set-url", "origin", normalized); err != nil {
		return fmt.Errorf("set cache origin: %w", err)
	}
	_, _ = runGit(ctx, git, "", worktreeTimeout, "-C", tmp, "config", "remote.origin.fetch", "+refs/*:refs/*")
	if branchOut, err := runGit(ctx, git, "", worktreeTimeout, "-C", target, "symbolic-ref", "--short", "HEAD"); err == nil {
		branch := strings.TrimSpace(branchOut)
		if branch != "" {
			_, _ = runGit(ctx, git, "", worktreeTimeout, "-C", tmp, "symbolic-ref", "HEAD", "refs/heads/"+branch)
		}
	}
	if err := os.Rename(tmp, mirror); err != nil {
		return fmt.Errorf("install repository cache: %w", err)
	}
	defaultBranch := ""
	if value, err := runGit(ctx, git, "", worktreeTimeout, "-C", mirror, "symbolic-ref", "--short", "HEAD"); err == nil {
		defaultBranch = strings.TrimSpace(value)
	}
	return updateManifest(root, Entry{
		URL: normalized, Name: name, DefaultBranch: defaultBranch,
		WorktreeCount: 0, LastUsedAt: time.Now().UTC(), LastFetchedAt: time.Now().UTC(),
	})
}

func cloneMirror(ctx context.Context, git, source, normalized, mirror string) error {
	tmp := mirror + ".tmp-" + fmt.Sprint(os.Getpid())
	_ = os.RemoveAll(tmp)
	defer func() { _ = os.RemoveAll(tmp) }()
	out, err := runGit(ctx, realGit(git), "", cloneTimeout, "clone", "--mirror", "--", source, tmp)
	if err != nil {
		return fmt.Errorf("clone repository: %s", firstLine(out, err))
	}
	// The initial clone may use the original URL with credentials, but the origin written back to the cache must be the normalized URL.
	if _, err := runGit(ctx, realGit(git), "", worktreeTimeout, "-C", tmp, "remote", "set-url", "origin", normalized); err != nil {
		return fmt.Errorf("set cache origin: %s", firstLine("", err))
	}
	if err := os.Rename(tmp, mirror); err != nil {
		return fmt.Errorf("install repository cache: %w", err)
	}
	return nil
}

func fetchMirror(ctx context.Context, git, mirror string) error {
	out, err := runGit(ctx, realGit(git), "", fetchTimeout, "-C", mirror, "fetch", "--prune", "origin")
	if err != nil {
		return fmt.Errorf("%s", firstLine(out, err))
	}
	return nil
}

func countWorktrees(ctx context.Context, git, mirror string) int {
	out, err := runGit(ctx, git, "", worktreeTimeout, "-C", mirror, "worktree", "list", "--porcelain")
	if err != nil {
		return 0
	}
	count := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "worktree ") {
			count++
		}
	}
	if count > 0 {
		count-- // the bare mirror itself is also listed
	}
	if count < 0 {
		return 0
	}
	return count
}

func ensureEmptyTarget(target string) error {
	info, err := os.Stat(target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect clone target: %w", err)
	}
	if !info.IsDir() {
		return ErrTargetExists
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return fmt.Errorf("inspect clone target: %w", err)
	}
	if len(entries) > 0 {
		return ErrTargetExists
	}
	return nil
}

func updateManifest(root string, entry Entry) error {
	lock := flock.New(filepath.Join(root, "manifest.lock"))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()

	manifest := Load(root)
	replaced := false
	for index := range manifest.Repositories {
		if manifest.Repositories[index].URL != entry.URL {
			continue
		}
		if entry.LastFetchedAt.IsZero() {
			entry.LastFetchedAt = manifest.Repositories[index].LastFetchedAt
		}
		manifest.Repositories[index] = entry
		replaced = true
		break
	}
	if !replaced {
		if len(manifest.Repositories) >= maxRepositories {
			// When over the cap, drop the least recently used entry to keep the new repository.
			sort.SliceStable(manifest.Repositories, func(i, j int) bool {
				return manifest.Repositories[i].LastUsedAt.After(manifest.Repositories[j].LastUsedAt)
			})
			manifest.Repositories = manifest.Repositories[:maxRepositories-1]
		}
		manifest.Repositories = append(manifest.Repositories, entry)
	}
	manifest.Version = manifestVersion
	sort.SliceStable(manifest.Repositories, func(i, j int) bool {
		return manifest.Repositories[i].LastUsedAt.After(manifest.Repositories[j].LastUsedAt)
	})
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(root, ".manifest-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(root, ManifestFile))
}

func runGit(ctx context.Context, git, dir string, timeout time.Duration, args ...string) (string, error) {
	binary := realGit(git)
	if binary == "" {
		// Never fall back to the bare name: inside an Agent process `git` resolves to the platform shim,
		// and the cache code driving the shim would call itself without bound.
		return "", errors.New("git binary is not configured")
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	command := exec.CommandContext(ctx, binary, args...)
	if dir != "" {
		command.Dir = dir
	}
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	err := command.Run()
	return output.String(), err
}

// realGit resolves the git binary to run: the explicit value, then PODGENTS_REAL_GIT. It returns an
// empty string when neither is set, which callers treat as fatal instead of guessing `git` from PATH.
func realGit(value string) string {
	if trimmed := strings.TrimSpace(value); trimmed != "" && trimmed != "git" {
		return trimmed
	}
	return strings.TrimSpace(os.Getenv("PODGENTS_REAL_GIT"))
}

func firstLine(output string, err error) string {
	text := strings.TrimSpace(output)
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		text = text[:index]
	}
	if text == "" && err != nil {
		text = err.Error()
	}
	if len(text) > 500 {
		text = text[:500]
	}
	return text
}

func joinWarning(current, next string) string {
	if current == "" {
		return next
	}
	if next == "" {
		return current
	}
	return current + "; " + next
}

// EnsureGitShim places a git entry in dir that points at the current podgents executable.
//
// This routes plain `git clone` in Agent processes through the platform; other git subcommands
// are passed through to real git unchanged. Windows lacks reliable unprivileged symlinks, so it
// falls back to a hard link or copy.
func EnsureGitShim(dir, executable string) (string, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(executable) == "" {
		return "", errors.New("shim directory and executable are required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "git"
	if runtime.GOOS == "windows" {
		name = "git.exe"
	}
	target := filepath.Join(dir, name)
	if executableInfo, err := os.Stat(executable); err == nil {
		if targetInfo, targetErr := os.Stat(target); targetErr == nil && os.SameFile(executableInfo, targetInfo) {
			return dir, nil
		}
	}
	_ = os.Remove(target)
	if runtime.GOOS == "windows" {
		if err := os.Link(executable, target); err == nil {
			return dir, nil
		}
		return dir, copyExecutable(executable, target)
	}
	if err := os.Symlink(executable, target); err != nil {
		return "", err
	}
	return dir, nil
}

func copyExecutable(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Chmod(target, 0o755)
	}
	return nil
}
