package buildexec

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

const testDigest = "sha256:8f3a2c1d4e5f60718f3a2c1d4e5f60718f3a2c1d4e5f60718f3a2c1d4e5f6071"
const testCommit = "8f3a2c1d4e5f60718f3a2c1d4e5f60718f3a2c1d"

type fakeRunner struct {
	mu      sync.Mutex
	results map[string]CommandResult
	fail    map[string]error
	calls   []string
	lines   map[string][]string
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{
		results: map[string]CommandResult{},
		fail:    map[string]error{},
		lines:   map[string][]string{},
	}
}

func (r *fakeRunner) key(name string, args []string) string {
	if len(args) == 0 {
		return name
	}
	return name + " " + strings.Join(args, " ")
}

func (r *fakeRunner) set(name string, args []string, result CommandResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results[r.key(name, args)] = result
}

func (r *fakeRunner) setFailure(name string, args []string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail[r.key(name, args)] = err
}

func (r *fakeRunner) Run(_ context.Context, command Command, onLine LineHandler) (CommandResult, error) {
	key := r.key(command.Name, command.Args)
	r.mu.Lock()
	r.calls = append(r.calls, key)
	result := r.results[key]
	failure := r.fail[key]
	lines := r.lines[key]
	r.mu.Unlock()
	for _, line := range lines {
		if onLine != nil {
			onLine(line)
		}
	}
	if failure != nil {
		return result, failure
	}
	return result, nil
}

func (r *fakeRunner) called(name string, args ...string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := r.key(name, args)
	for _, call := range r.calls {
		if call == key {
			return true
		}
	}
	return false
}

type fakeFS struct {
	files map[string]bool
	dirs  map[string]bool
	// persist marks test files created by git after checkout; cleanup keeps them.
	persist map[string]bool
}

func newFakeFS() *fakeFS {
	return &fakeFS{files: map[string]bool{}, dirs: map[string]bool{}, persist: map[string]bool{}}
}

func (f *fakeFS) WriteFile(path string, _ []byte, _ os.FileMode) error {
	f.files[path] = true
	return nil
}

func (f *fakeFS) MkdirAll(path string, _ os.FileMode) error {
	f.dirs[path] = true
	return nil
}

func (f *fakeFS) RemoveAll(path string) error {
	for file := range f.files {
		if strings.HasPrefix(file, path) && !f.persist[file] {
			delete(f.files, file)
		}
	}
	for dir := range f.dirs {
		if strings.HasPrefix(dir, path) && !f.persist[dir] {
			delete(f.dirs, dir)
		}
	}
	return nil
}

func (f *fakeFS) Exists(path string) bool { return f.files[path] || f.dirs[path] }

type fakeClient struct {
	mu       sync.Mutex
	progress []controlplane.AppBuildProgress
	results  []controlplane.AppBuildResult
	failWith error
}

func (c *fakeClient) ClaimAppBuild(context.Context) (*controlplane.AppBuildTask, error) {
	return nil, nil
}

func (c *fakeClient) ReportAppBuildProgress(_ context.Context, _ string, in controlplane.AppBuildProgress) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.progress = append(c.progress, in)
	return nil
}

func (c *fakeClient) ReportAppBuildResult(_ context.Context, _ string, in controlplane.AppBuildResult) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.results = append(c.results, in)
	return nil, c.failWith
}

func (c *fakeClient) pinnedCommit() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, item := range c.progress {
		if value, ok := item.Attributes["commit_sha"].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

func newTestBuilder(t *testing.T, runner Runner, fs HostFS) *builder {
	t.Helper()
	return &builder{
		runner: runner,
		fs:     fs,
		opts: Options{
			DataDir:        t.TempDir(),
			CommandTimeout: time.Minute,
			BuildTimeout:   time.Minute,
			Logger:         testLogger(),
			Runner:         runner,
			FS:             fs,
			Now:            func() time.Time { return time.Now().UTC() },
		},
	}
}

func gitTask() *controlplane.AppBuildTask {
	return &controlplane.AppBuildTask{
		BuildID: "build-1", AppID: "app-1", WorkspaceID: "ws-1", Kind: "build",
		Params: controlplane.AppBuildTaskParams{
			Kind: "build",
			Git: &controlplane.AppBuildGit{
				Repository:      "https://git.example.dev/pay/checkout.git",
				Branch:          "main",
				DockerfilePath:  "deploy/Dockerfile",
				ContextDir:      ".",
				ImageRepository: "registry.example.dev/pay/checkout",
				ImageTag:        "sha-8f3a2c1d",
			},
		},
	}
}

func imageTask() *controlplane.AppBuildTask {
	return &controlplane.AppBuildTask{
		BuildID: "build-2", AppID: "app-1", WorkspaceID: "ws-1", Kind: "image",
		Params: controlplane.AppBuildTaskParams{
			Kind:  "image",
			Image: &controlplane.AppBuildImageRef{Reference: "registry.example.dev/pay/payment-gw:latest", Platform: "linux/amd64"},
		},
	}
}

func prepareGitFS(t *testing.T, fs *fakeFS, workDir string) {
	t.Helper()
	fs.dirs[workDir] = true
	fs.persist[workDir] = true
	dockerfile := filepath.Join(workDir, "deploy", "Dockerfile")
	fs.files[dockerfile] = true
	fs.persist[dockerfile] = true
}

func TestBuildFromSourcePinsCommitAndProducesDigest(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	prepareGitFS(t, fs, builder.workDir(task.BuildID))

	runner.set("git", []string{"--version"}, CommandResult{Stdout: "git version 2.43.0"})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"}, CommandResult{})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{Stdout: "27.0.0"})
	runner.set("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)}, CommandResult{})
	runner.set("docker", []string{"push", "registry.example.dev/pay/checkout:sha-8f3a2c1d"},
		CommandResult{Stdout: "latest: digest: " + testDigest + " size: 1234"})
	runner.set("docker", []string{"image", "inspect", "--format", "{{.Architecture}}|{{.Os}}",
		"registry.example.dev/pay/checkout:sha-8f3a2c1d"}, CommandResult{Stdout: "amd64|linux"})

	client := &fakeClient{}
	report := &reporter{client: client, buildID: task.BuildID, stage: "preparing"}
	outcome, failure := builder.execute(context.Background(), task, report)
	if failure != nil {
		t.Fatalf("unexpected failure: %v", failure)
	}
	if outcome.CommitSHA != testCommit {
		t.Fatalf("commit = %q", outcome.CommitSHA)
	}
	if outcome.ImageDigest != testDigest {
		t.Fatalf("digest = %q", outcome.ImageDigest)
	}
	if outcome.Architecture != "amd64" || outcome.OS != "linux" {
		t.Fatalf("platform = %s/%s", outcome.Architecture, outcome.OS)
	}
	if client.pinnedCommit() != testCommit {
		t.Fatalf("commit must be reported for pinning, got %q", client.pinnedCommit())
	}
	if !runner.called("git", "checkout", "--quiet", "--detach", "FETCH_HEAD") {
		t.Fatalf("branch build must check out the resolved commit, calls = %v", runner.calls)
	}
	if runner.called("docker", "login", "registry.example.dev") {
		t.Fatal("public registry must not require login")
	}
}

func TestBuildFromSourceExplicitCommitChecksOutThatCommit(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	task.CommitSHA = testCommit
	prepareGitFS(t, fs, builder.workDir(task.BuildID))

	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", testCommit}, CommandResult{})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.set("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)}, CommandResult{})
	runner.set("docker", []string{"push", "registry.example.dev/pay/checkout:sha-8f3a2c1d"},
		CommandResult{Stdout: "digest: " + testDigest})

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	outcome, failure := builder.execute(context.Background(), task, report)
	if failure != nil {
		t.Fatalf("unexpected failure: %v", failure)
	}
	if !runner.called("git", "checkout", "--quiet", "--detach", testCommit) {
		t.Fatalf("must check out the pinned commit, calls = %v", runner.calls)
	}
	if outcome.CommitSHA != testCommit {
		t.Fatalf("commit = %q", outcome.CommitSHA)
	}
}

func TestBuildFailureKeepsStageAndProducesNoOutcome(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	prepareGitFS(t, fs, builder.workDir(task.BuildID))

	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"}, CommandResult{})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.setFailure("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)},
		errors.New("exit status 1"))

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	_, failure := builder.execute(context.Background(), task, report)
	if failure == nil {
		t.Fatal("build failure must be reported")
	}
	if failure.Stage != "building" || failure.Code != "build_failed" {
		t.Fatalf("failure = %+v", failure)
	}
	if runner.called("docker", "push", "registry.example.dev/pay/checkout:sha-8f3a2c1d") {
		t.Fatal("failed build must not push")
	}
}

func TestBuildPushFailureDoesNotSucceed(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	prepareGitFS(t, fs, builder.workDir(task.BuildID))
	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"}, CommandResult{})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.set("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)}, CommandResult{})
	runner.setFailure("docker", []string{"push", "registry.example.dev/pay/checkout:sha-8f3a2c1d"},
		errors.New("unauthorized"))

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	_, failure := builder.execute(context.Background(), task, report)
	if failure == nil || failure.Stage != "pushing" || failure.Code != "push_failed" {
		t.Fatalf("failure = %+v", failure)
	}
}

func TestBuildWithoutDigestFails(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	prepareGitFS(t, fs, builder.workDir(task.BuildID))
	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"}, CommandResult{})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.set("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)}, CommandResult{})
	runner.set("docker", []string{"push", "registry.example.dev/pay/checkout:sha-8f3a2c1d"},
		CommandResult{Stdout: "pushed"})
	runner.setFailure("docker", []string{"image", "inspect", "--format", "{{index .RepoDigests 0}}",
		"registry.example.dev/pay/checkout:sha-8f3a2c1d"}, errors.New("no repo digests"))

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	_, failure := builder.execute(context.Background(), task, report)
	if failure == nil || failure.Code != "digest_unavailable" {
		t.Fatalf("failure = %+v", failure)
	}
}

func TestImageResolveUsesPulledDigest(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := imageTask()
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.set("docker", []string{"pull", "--platform", "linux/amd64", "registry.example.dev/pay/payment-gw:latest"}, CommandResult{})
	runner.set("docker", []string{"image", "inspect", "--format", "{{index .RepoDigests 0}}",
		"registry.example.dev/pay/payment-gw:latest"},
		CommandResult{Stdout: "registry.example.dev/pay/payment-gw@" + testDigest})
	runner.set("docker", []string{"image", "inspect", "--format", "{{.Architecture}}|{{.Os}}",
		"registry.example.dev/pay/payment-gw:latest"}, CommandResult{Stdout: "arm64|linux"})

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	outcome, failure := builder.execute(context.Background(), task, report)
	if failure != nil {
		t.Fatalf("unexpected failure: %v", failure)
	}
	if outcome.ImageDigest != testDigest || outcome.Architecture != "arm64" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if outcome.CommitSHA != "" {
		t.Fatal("image resolve must not report a commit")
	}
	if runner.called("git", "--version") {
		t.Fatal("image resolve must not run git")
	}
}

func TestImageResolveRejectsPullFailure(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := imageTask()
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.setFailure("docker", []string{"pull", "--platform", "linux/amd64", "registry.example.dev/pay/payment-gw:latest"},
		errors.New("manifest unknown"))

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	_, failure := builder.execute(context.Background(), task, report)
	if failure == nil || failure.Stage != "inspecting" || failure.Code != "image_pull_failed" {
		t.Fatalf("failure = %+v", failure)
	}
}

func TestBuildRejectsEscapingPaths(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	task.Params.Git.ContextDir = "../../.."
	prepareGitFS(t, fs, builder.workDir(task.BuildID))
	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"}, CommandResult{})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	_, failure := builder.execute(context.Background(), task, report)
	if failure == nil || failure.Code != "path_invalid" {
		t.Fatalf("failure = %+v", failure)
	}
}

func TestBuildCredentialsAreNotLogged(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	task.GitAuth = &controlplane.AppBuildAuth{Host: "git.example.dev", Username: "oauth2", Password: "s3cret-token"}
	prepareGitFS(t, fs, builder.workDir(task.BuildID))
	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"},
		CommandResult{Stdout: "remote: authenticated with s3cret-token"})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.set("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)}, CommandResult{})
	runner.set("docker", []string{"push", "registry.example.dev/pay/checkout:sha-8f3a2c1d"},
		CommandResult{Stdout: "digest: " + testDigest})
	runner.set("docker", []string{"image", "inspect", "--format", "{{.Architecture}}|{{.Os}}",
		"registry.example.dev/pay/checkout:sha-8f3a2c1d"}, CommandResult{Stdout: "amd64|linux"})

	client := &fakeClient{}
	report := &reporter{client: client, buildID: task.BuildID, stage: "preparing", secrets: authSecrets(task)}
	if _, failure := builder.execute(context.Background(), task, report); failure != nil {
		t.Fatalf("unexpected failure: %v", failure)
	}
	report.flush(context.Background())
	for _, item := range client.progress {
		if strings.Contains(item.Message, "s3cret-token") {
			t.Fatalf("progress leaked the credential: %+v", item)
		}
	}
	// The askpass script only references environment variables and contains no plaintext token.
	for path := range fs.files {
		if strings.HasSuffix(path, ".git-askpass.sh") {
			t.Fatalf("askpass script must be removed after checkout: %s", path)
		}
	}
}

func TestBuildGitAuthFailureReturnsActionableCode(t *testing.T) {
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	prepareGitFS(t, fs, builder.workDir(task.BuildID))
	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"},
		CommandResult{Stderr: "fatal: could not read Username for 'https://github.com': terminal prompts disabled"})
	runner.setFailure("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"}, errors.New("exit status 128"))

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing"}
	_, failure := builder.execute(context.Background(), task, report)
	if failure == nil || failure.Code != "git_auth_failed" {
		t.Fatalf("failure = %+v, want code=git_auth_failed", failure)
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestResolveBuildPathsResolvesDockerfileFromRepoRoot(t *testing.T) {
	workDir := t.TempDir()
	ctxDir, dockerfile, ok := resolveBuildPaths(workDir, "services/api", "deploy/Dockerfile")
	if !ok {
		t.Fatal("resolveBuildPaths returned ok=false")
	}
	wantCtx := filepath.Join(workDir, "services", "api")
	wantDF := filepath.Join(workDir, "deploy", "Dockerfile")
	if ctxDir != wantCtx {
		t.Fatalf("contextDir = %q, want %q", ctxDir, wantCtx)
	}
	if dockerfile != wantDF {
		t.Fatalf("dockerfile = %q, want %q", dockerfile, wantDF)
	}
}

func TestReporterBatchesWithoutDroppingAndRedactsBothSecrets(t *testing.T) {
	client := &fakeClient{}
	task := gitTask()
	task.GitAuth = &controlplane.AppBuildAuth{Password: "git-secret-123"}
	task.RegistryAuth = &controlplane.AppBuildAuth{Password: "reg-secret-456"}
	report := &reporter{client: client, buildID: task.BuildID, stage: "building", secrets: authSecrets(task)}

	for i := 0; i < 5; i++ {
		report.log(context.Background(), "building", "info", "step with git-secret-123 and reg-secret-456 line "+string(rune('A'+i)))
	}
	report.flush(context.Background())

	var combined strings.Builder
	for _, p := range client.progress {
		combined.WriteString(p.Message)
		combined.WriteByte('\n')
	}
	out := combined.String()
	for i := 0; i < 5; i++ {
		want := "line " + string(rune('A'+i))
		if !strings.Contains(out, want) {
			t.Fatalf("batched log dropped %q; got %q", want, out)
		}
	}
	if strings.Contains(out, "git-secret-123") || strings.Contains(out, "reg-secret-456") {
		t.Fatalf("batched log leaked credentials: %q", out)
	}
}

func TestBuildPreservesStderrUsesIsolatedDockerConfigAndCleansImage(t *testing.T) {
	var seenDockerConfig bool
	runner := newFakeRunner()
	fs := newFakeFS()
	builder := newTestBuilder(t, runner, fs)
	task := gitTask()
	task.RegistryAuth = &controlplane.AppBuildAuth{Host: "registry.example.dev", Username: "ci", Password: "reg-password-xyz"}
	prepareGitFS(t, fs, builder.workDir(task.BuildID))

	// Intercept env via wrapper runner to verify DOCKER_CONFIG isolation outside the source build context.
	orig := runner
	wantDockerConfig := builder.dockerConfigDir(task.BuildID)
	workPrefix := builder.workDir(task.BuildID) + string(filepath.Separator)
	envRunner := envCapturingRunner{inner: orig, onRun: func(cmd Command) {
		if cmd.Name == "docker" {
			for _, e := range cmd.Env {
				if val, ok := strings.CutPrefix(e, "DOCKER_CONFIG="); ok {
					if val == wantDockerConfig && val != builder.workDir(task.BuildID) && !strings.HasPrefix(val, workPrefix) {
						seenDockerConfig = true
					}
				}
			}
		}
	}}
	builder.runner = envRunner

	runner.set("git", []string{"--version"}, CommandResult{})
	runner.set("git", []string{"fetch", "--quiet", "--depth", "1", "origin", "main"}, CommandResult{})
	runner.set("git", []string{"rev-parse", "HEAD"}, CommandResult{Stdout: testCommit})
	runner.set("docker", []string{"version", "--format", "{{.Server.Version}}"}, CommandResult{})
	runner.set("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)},
		CommandResult{Stderr: "ERROR: failed to solve with reg-password-xyz"})
	runner.setFailure("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)},
		errors.New("exit status 1"))

	report := &reporter{client: &fakeClient{}, buildID: task.BuildID, stage: "preparing", secrets: authSecrets(task)}
	_, failure := builder.execute(context.Background(), task, report)
	if failure == nil || failure.Code != "build_failed" {
		t.Fatalf("failure = %+v", failure)
	}
	if !strings.Contains(failure.Message, "failed to solve") {
		t.Fatalf("stderr detail missing from failure message: %q", failure.Message)
	}
	if strings.Contains(failure.Message, "reg-password-xyz") {
		t.Fatalf("registry secret leaked in failure message: %q", failure.Message)
	}
	if !seenDockerConfig {
		t.Fatal("docker commands must run with isolated DOCKER_CONFIG")
	}

	// Verify successful build cleans up built local image with docker rmi -f.
	delete(runner.fail, runner.key("docker", []string{"build", "--file", filepath.Join(builder.workDir(task.BuildID), "deploy", "Dockerfile"),
		"--tag", "registry.example.dev/pay/checkout:sha-8f3a2c1d", builder.workDir(task.BuildID)}))
	runner.set("docker", []string{"push", "registry.example.dev/pay/checkout:sha-8f3a2c1d"},
		CommandResult{Stdout: "digest: " + testDigest})
	if _, failure := builder.execute(context.Background(), task, report); failure != nil {
		t.Fatalf("unexpected failure on retry: %v", failure)
	}
	if !runner.called("docker", "rmi", "-f", "registry.example.dev/pay/checkout:sha-8f3a2c1d") {
		t.Fatalf("expected docker rmi -f cleanup, calls = %v", runner.calls)
	}
	builder.cleanup(task.BuildID)
	if fs.Exists(wantDockerConfig) {
		t.Fatalf("cleanup must remove isolated DOCKER_CONFIG directory %q", wantDockerConfig)
	}
}

func TestReporterSerializesConcurrentProgressAndTruncatesUTF8(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	client := &serializedProgressClient{
		onReport: func() {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			inFlight.Add(-1)
		},
	}
	report := &reporter{client: client, buildID: "b-serial", stage: "preparing"}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				report.log(context.Background(), "building", "info", "line")
				if j%3 == 0 {
					report.heartbeat(context.Background())
				}
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		report.stageChanged(context.Background(), "building")
		report.stageChanged(context.Background(), "pushing")
	}()
	wg.Wait()
	report.flush(context.Background())

	if maxInFlight.Load() > 1 {
		t.Fatalf("ReportAppBuildProgress ran concurrently (%d in-flight), want serialized calls", maxInFlight.Load())
	}

	chinese := strings.Repeat("构建日志测试", 600)
	prefix := truncateUTF8Prefix(chinese, 3000)
	if len(prefix) > 3000 || !utf8.ValidString(prefix) {
		t.Fatalf("prefix truncation produced invalid UTF-8 (len=%d)", len(prefix))
	}
	suffix := truncateUTF8Suffix(chinese, 1200)
	if len(suffix) > 1200 || !utf8.ValidString(suffix) {
		t.Fatalf("suffix truncation produced invalid UTF-8 (len=%d)", len(suffix))
	}
}

type serializedProgressClient struct {
	fakeClient
	onReport func()
}

func (c *serializedProgressClient) ReportAppBuildProgress(ctx context.Context, buildID string, in controlplane.AppBuildProgress) error {
	if c.onReport != nil {
		c.onReport()
	}
	return c.fakeClient.ReportAppBuildProgress(ctx, buildID, in)
}

type envCapturingRunner struct {
	inner Runner
	onRun func(Command)
}

func (e envCapturingRunner) Run(ctx context.Context, cmd Command, onLine LineHandler) (CommandResult, error) {
	if e.onRun != nil {
		e.onRun(cmd)
	}
	return e.inner.Run(ctx, cmd, onLine)
}
