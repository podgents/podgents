package repocache

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realGitPath returns a git binary that is not the platform shim. Inside an Agent process the shim
// occupies PATH, and driving it from tests would spawn shim after shim.
func realGitPath(t *testing.T) string {
	t.Helper()
	if value := strings.TrimSpace(os.Getenv("PODGENTS_REAL_GIT")); value != "" {
		return value
	}
	path, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	return path
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command(realGitPath(t), args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=PodGents", "GIT_AUTHOR_EMAIL=podgents@example.com",
		"GIT_COMMITTER_NAME=PodGents", "GIT_COMMITTER_EMAIL=podgents@example.com")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func TestNormalizeURL(t *testing.T) {
	cases := []struct {
		raw, normalized, name string
	}{
		{"https://GitHub.com/Org/Repo.git", "https://github.com/Org/Repo", "Repo"},
		{"https://user:secret@github.com/Org/Repo.git?token=x#readme", "https://github.com/Org/Repo", "Repo"},
		{"git@GitHub.com:Org/Repo.git", "git@github.com:Org/Repo", "Repo"},
		{"ssh://git@GitHub.com/Org/Repo.git", "ssh://git@github.com/Org/Repo", "Repo"},
	}
	for _, testCase := range cases {
		normalized, name, err := NormalizeURL(testCase.raw)
		if err != nil {
			t.Fatalf("NormalizeURL(%q): %v", testCase.raw, err)
		}
		if normalized != testCase.normalized || name != testCase.name {
			t.Fatalf("NormalizeURL(%q) = (%q, %q), want (%q, %q)",
				testCase.raw, normalized, name, testCase.normalized, testCase.name)
		}
	}
}

func TestCheckoutReusesMirrorAndCreatesWorktrees(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("PODGENTS_REAL_GIT", realGitPath(t))
	base := t.TempDir()
	source := filepath.Join(base, "source")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, source, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(source, "README.md"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, source, "add", "README.md")
	git(t, source, "commit", "-qm", "one")

	root := filepath.Join(base, "workspace", "repos")
	first := filepath.Join(base, "topic-a", "repo")
	result, err := Checkout(context.Background(), CheckoutOptions{Root: root, URL: source, Dir: first})
	if err != nil {
		t.Fatalf("first checkout: %v", err)
	}
	if result.Reused {
		t.Fatal("first checkout must create a mirror")
	}
	if data, err := os.ReadFile(filepath.Join(first, "README.md")); err != nil || string(data) != "one\n" {
		t.Fatalf("first worktree content = %q, %v", data, err)
	}

	second := filepath.Join(base, "topic-b", "repo")
	result, err = Checkout(context.Background(), CheckoutOptions{Root: root, URL: source, Dir: second})
	if err != nil {
		t.Fatalf("second checkout: %v", err)
	}
	if !result.Reused {
		t.Fatal("second checkout must reuse the mirror")
	}
	if data, err := os.ReadFile(filepath.Join(second, "README.md")); err != nil || string(data) != "one\n" {
		t.Fatalf("second worktree content = %q, %v", data, err)
	}
	// Both worktrees must share the object store, not the working directory.
	firstHead := git(t, first, "rev-parse", "HEAD")
	secondHead := git(t, second, "rev-parse", "HEAD")
	if firstHead != secondHead {
		t.Fatalf("worktree heads differ: %s vs %s", firstHead, secondHead)
	}
	list := git(t, result.Mirror, "worktree", "list", "--porcelain")
	if count := strings.Count(list, "worktree "); count != 3 {
		t.Fatalf("mirror + two worktrees expected, list = %s", list)
	}

	manifest := Load(root)
	if len(manifest.Repositories) != 1 {
		t.Fatalf("manifest entries = %d, want 1", len(manifest.Repositories))
	}
	if manifest.Repositories[0].WorktreeCount != 2 {
		t.Fatalf("worktree count = %d, want 2", manifest.Repositories[0].WorktreeCount)
	}
	if manifest.Repositories[0].URL != source {
		t.Fatalf("manifest url = %q, want %q", manifest.Repositories[0].URL, source)
	}
}

func TestCheckoutBranchAndTargetGuard(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("PODGENTS_REAL_GIT", realGitPath(t))
	base := t.TempDir()
	source := filepath.Join(base, "source")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, source, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(source, "f"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, source, "add", "f")
	git(t, source, "commit", "-qm", "main")
	git(t, source, "switch", "-qc", "feature")
	if err := os.WriteFile(filepath.Join(source, "f"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, source, "commit", "-qam", "feature")

	root := filepath.Join(base, "repos")
	target := filepath.Join(base, "worktree")
	result, err := Checkout(context.Background(), CheckoutOptions{
		Root: root, URL: source, Dir: target, Branch: "feature",
	})
	if err != nil {
		t.Fatalf("checkout branch: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "f")); string(data) != "feature\n" {
		t.Fatalf("branch content = %q", data)
	}
	if result.Branch == "" {
		t.Fatal("default branch should be reported")
	}

	if _, err := Checkout(context.Background(), CheckoutOptions{
		Root: root, URL: source, Dir: target,
	}); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("existing target must be rejected, got %v", err)
	}
}

func TestParseCloneArgs(t *testing.T) {
	cases := []struct {
		args []string
		ok   bool
		url  string
		dir  string
	}{
		{[]string{"https://example.com/a.git", "repo"}, true, "https://example.com/a.git", "repo"},
		{[]string{"--branch", "dev", "--depth", "1", "https://example.com/a.git"}, false, "", ""},
		{[]string{"-b", "dev", "https://example.com/a.git"}, true, "https://example.com/a.git", ""},
		{[]string{"--filter=blob:none", "https://example.com/a.git"}, false, "", ""},
		{[]string{"--recurse-submodules", "https://example.com/a.git"}, false, "", ""},
		{[]string{"--", "https://example.com/a.git", "repo"}, true, "https://example.com/a.git", "repo"},
	}
	for _, testCase := range cases {
		spec, ok := ParseCloneArgs(testCase.args)
		if ok != testCase.ok || spec.URL != testCase.url || spec.Dir != testCase.dir {
			t.Fatalf("ParseCloneArgs(%v) = (%+v, %v), want url=%q dir=%q ok=%v",
				testCase.args, spec, ok, testCase.url, testCase.dir, testCase.ok)
		}
	}
}

func TestRunGitShimInterceptsClone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	realGit := realGitPath(t)
	base := t.TempDir()
	source := filepath.Join(base, "source")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, source, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(source, "f"), []byte("shim\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, source, "add", "f")
	git(t, source, "commit", "-qm", "shim")

	work := filepath.Join(base, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(previous) }()

	root := filepath.Join(base, "repos")
	t.Setenv("PODGENTS_REPO_ROOT", root)
	t.Setenv("PODGENTS_REAL_GIT", realGit)

	if code := RunGitShim([]string{"clone", source, "one"}); code != 0 {
		t.Fatalf("first shim clone exit code = %d", code)
	}
	if code := RunGitShim([]string{"clone", "--quiet", source, "two"}); code != 0 {
		t.Fatalf("second shim clone exit code = %d", code)
	}
	for _, name := range []string{"one", "two"} {
		data, err := os.ReadFile(filepath.Join(work, name, "f"))
		if err != nil || string(data) != "shim\n" {
			t.Fatalf("%s content = %q, %v", name, data, err)
		}
	}
	entries := Report(root)
	if len(entries) != 1 || entries[0].WorktreeCount != 2 {
		t.Fatalf("report = %+v", entries)
	}
}

// TestRunGitShimRejectsSelfAsRealGit covers recursion protection: the shim is a link to the platform
// binary, so a real-git setting that points back at the shim must fail instead of spawning shim after shim.
func TestRunGitShimRejectsSelfAsRealGit(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PODGENTS_REPO_ROOT", t.TempDir())
	t.Setenv("PODGENTS_REAL_GIT", self)
	if code := RunGitShim([]string{"clone", "https://example.com/r.git", "one"}); code != 128 {
		t.Fatalf("exit code = %d, want 128", code)
	}
}

// TestRunGitShimRejectsBareRealGit covers the other way back into the shim: a bare name is resolved
// through PATH, where `git` is the shim itself.
func TestRunGitShimRejectsBareRealGit(t *testing.T) {
	t.Setenv("PODGENTS_REPO_ROOT", t.TempDir())
	t.Setenv("PODGENTS_REAL_GIT", "git")
	if code := RunGitShim([]string{"clone", "https://example.com/r.git", "one"}); code != 128 {
		t.Fatalf("exit code = %d, want 128", code)
	}
}

// TestRunGitRefusesUnconfiguredGit asserts the cache code does not guess `git` from PATH, which in an
// Agent process is the shim and would recurse.
func TestRunGitRefusesUnconfiguredGit(t *testing.T) {
	t.Setenv("PODGENTS_REAL_GIT", "")
	if _, err := runGit(context.Background(), "", "", 0, "--version"); err == nil {
		t.Fatal("runGit must fail when no git binary is configured")
	}
}
