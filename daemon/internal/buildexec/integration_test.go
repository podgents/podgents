package buildexec

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

type noopBuildClient struct{}

func (noopBuildClient) ClaimAppBuild(context.Context) (*controlplane.AppBuildTask, error) {
	return nil, nil
}
func (noopBuildClient) ReportAppBuildProgress(context.Context, string, controlplane.AppBuildProgress) error {
	return nil
}
func (noopBuildClient) ReportAppBuildResult(context.Context, string, controlplane.AppBuildResult) (json.RawMessage, error) {
	return nil, nil
}

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestCheckoutIntegrationConflictAndResolution(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary required")
	}

	tmp := t.TempDir()
	remote := filepath.Join(tmp, "remote.git")
	seed := filepath.Join(tmp, "seed")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, remote, "init", "--bare", "--initial-branch=main")
	runTestGit(t, seed, "init", "--initial-branch=main")
	runTestGit(t, seed, "remote", "add", "origin", remote)

	if err := os.WriteFile(filepath.Join(seed, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "config.txt"), []byte("port=8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", ".")
	runTestGit(t, seed, "commit", "-m", "initial commit")
	runTestGit(t, seed, "push", "-u", "origin", "main")
	trunkBaseSHA := runTestGit(t, seed, "rev-parse", "HEAD")

	// Branch A modifies config.txt cleanly against main.
	runTestGit(t, seed, "checkout", "-b", "feat/a")
	if err := os.WriteFile(filepath.Join(seed, "config.txt"), []byte("port=9000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "settings.txt"), []byte("env=a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", ".")
	runTestGit(t, seed, "commit", "-am", "feat a port 9000")
	runTestGit(t, seed, "push", "-u", "origin", "feat/a")

	// Branch B modifies config.txt and settings.txt differently from the same base, guaranteeing a merge conflict with feat/a.
	runTestGit(t, seed, "checkout", "main")
	runTestGit(t, seed, "checkout", "-b", "feat/b")
	if err := os.WriteFile(filepath.Join(seed, "config.txt"), []byte("port=9090\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "settings.txt"), []byte("env=b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", ".")
	runTestGit(t, seed, "commit", "-am", "feat b port 9090")
	runTestGit(t, seed, "push", "-u", "origin", "feat/b")

	b := &builder{
		runner: execRunner{},
		fs:     osFS{},
		opts:   Options{DataDir: filepath.Join(tmp, "work")},
	}
	report := &reporter{client: noopBuildClient{}, buildID: "build-1"}

	// First attempt: feat/a merges cleanly, feat/b hits a conflict and returns structured conflict files.
	task1 := &controlplane.AppBuildTask{
		BuildID: "build-1",
		Kind:    "build",
		Params: controlplane.AppBuildTaskParams{
			Kind: "build",
			Git: &controlplane.AppBuildGit{
				Repository:     remote,
				Branch:         "main",
				DockerfilePath: "Dockerfile",
				ContextDir:     ".",
			},
			Integration: &controlplane.AppBuildIntegration{
				TrunkBranch:   "main",
				MergeBranches: []string{"feat/a", "feat/b"},
			},
		},
	}
	_, failure := b.checkoutSource(context.Background(), task1, report)
	if failure == nil || failure.Conflict == nil {
		t.Fatalf("expected merge conflict failure, got %+v", failure)
	}
	if failure.Conflict.Branch != "feat/b" {
		t.Fatalf("expected conflict on feat/b, got %q", failure.Conflict.Branch)
	}
	if len(failure.Conflict.Files) != 2 || failure.Conflict.Files[0].Path != "config.txt" || failure.Conflict.Files[1].Path != "settings.txt" {
		t.Fatalf("unexpected conflict files: %+v", failure.Conflict.Files)
	}
	cf := failure.Conflict.Files[0]
	if !strings.Contains(cf.ConflictContent, "<<<<<<<") || !strings.Contains(cf.Ours, "9000") || !strings.Contains(cf.Theirs, "9090") {
		t.Fatalf("expected conflict markers and ours/theirs content, got %+v", cf)
	}

	// Second attempt: user resolves config.txt and settings.txt and resumes build with pinned heads and resolutions.
	task2 := &controlplane.AppBuildTask{
		BuildID: "build-2",
		Kind:    "build",
		Params: controlplane.AppBuildTaskParams{
			Kind: "build",
			Git:  task1.Params.Git,
			Integration: &controlplane.AppBuildIntegration{
				TrunkBranch:   "main",
				TrunkSHA:      failure.Conflict.TrunkSHA,
				MergeBranches: []string{"feat/a", "feat/b"},
				MergeHeads:    failure.Conflict.MergeHeads,
				ConflictResolutions: map[string]map[string]string{
					"feat/b": {
						"config.txt":   "port=9090\n# merged from feat/a and feat/b\n",
						"settings.txt": "env=merged\n",
					},
				},
			},
		},
	}
	checked, failure2 := b.checkoutSource(context.Background(), task2, report)
	if failure2 != nil {
		t.Fatalf("expected resolved integration checkout to succeed, got %+v", failure2)
	}
	resolvedData, err := os.ReadFile(filepath.Join(checked.WorkDir, "config.txt"))
	if err != nil {
		t.Fatalf("read resolved file: %v", err)
	}
	if !strings.Contains(string(resolvedData), "merged from feat/a and feat/b") {
		t.Fatalf("expected user resolution applied, got %q", string(resolvedData))
	}

	// Verify remote main was never mutated by local integration merges.
	remoteMainSHA := runTestGit(t, remote, "rev-parse", "refs/heads/main")
	if remoteMainSHA != trunkBaseSHA {
		t.Fatalf("remote main must not change: expected %s, got %s", trunkBaseSHA, remoteMainSHA)
	}
}
