package buildexec

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// Real build verification: uses the local git and docker to build source and push it to a local image registry.
//
// Skipped by default (requires local docker, git and a pushable local registry). To run:
//
//	docker run -d --rm -p 5055:5000 --name podgents-registry-test registry:2
//	PODGENTS_REAL_BUILD=1 PODGENTS_REAL_REGISTRY=127.0.0.1:5055 \
//	  go test ./internal/buildexec -run TestRealBuildPush -count=1 -v
//
// This case covers "real build and push on a user machine" and does not replace acceptance against external Git services, image registries or clusters.

type realClient struct {
	results  []controlplane.AppBuildResult
	progress []controlplane.AppBuildProgress
}

func (c *realClient) ClaimAppBuild(context.Context) (*controlplane.AppBuildTask, error) {
	return nil, nil
}

func (c *realClient) ReportAppBuildProgress(_ context.Context, _ string, in controlplane.AppBuildProgress) error {
	c.progress = append(c.progress, in)
	return nil
}

func (c *realClient) ReportAppBuildResult(_ context.Context, _ string, in controlplane.AppBuildResult) (json.RawMessage, error) {
	c.results = append(c.results, in)
	return nil, nil
}

func requireRealBuild(t *testing.T) string {
	t.Helper()
	if os.Getenv("PODGENTS_REAL_BUILD") == "" {
		t.Skip("skipped: PODGENTS_REAL_BUILD is not set; real git/docker build needs a local image registry")
	}
	registry := os.Getenv("PODGENTS_REAL_REGISTRY")
	if registry == "" {
		t.Skip("skipped: PODGENTS_REAL_REGISTRY is not set; e.g. 127.0.0.1:5055")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("skipped: git not available: %v", err)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skipf("skipped: docker not available: %v", err)
	}
	return registry
}

func createSourceRepo(t *testing.T, dockerfile string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) string {
		command := exec.Command("git", args...)
		command.Dir = dir
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	runGit("init", "--quiet", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("-c", "user.name=podgents-test", "-c", "user.email=test@example.dev", "commit", "--quiet", "-m", "initial")
	commit := runGit("rev-parse", "HEAD")
	return dir, commit
}

func realWorker(t *testing.T, client Client) *Worker {
	t.Helper()
	return New(client, Options{
		DataDir:          t.TempDir(),
		PollInterval:     time.Minute,
		ProgressInterval: time.Minute,
		BuildTimeout:     5 * time.Minute,
		CommandTimeout:   4 * time.Minute,
		Logger:           testLogger(),
	})
}

// registryManifestDigest returns the local registry manifest digest, or an empty string if it is missing or unreachable.
// The local test registry uses HTTP (localhost), so this calls the Registry v2 API directly instead of relying on docker CLI TLS configuration.
func registryManifestDigest(t *testing.T, registry, repository, tag string) string {
	t.Helper()
	url := "http://" + registry + "/v2/" + repository + "/manifests/" + tag
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", strings.Join([]string{
		"application/vnd.oci.image.index.v1+json",
		"application/vnd.oci.image.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
		"application/vnd.docker.distribution.manifest.v2+json",
	}, ", "))
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Logf("registry query failed: %v", err)
		return ""
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return ""
	}
	return response.Header.Get("Docker-Content-Digest")
}

func TestRealBuildPush(t *testing.T) {
	registry := requireRealBuild(t)
	repoDir, commit := createSourceRepo(t, "FROM postgres:16-alpine\nRUN echo podgents-build-check > /tmp/podgents-build-check\n")
	client := &realClient{}
	worker := realWorker(t, client)
	task := &controlplane.AppBuildTask{
		BuildID: "real-build-1", AppID: "app-real", WorkspaceID: "ws-real", Kind: "build",
		Params: controlplane.AppBuildTaskParams{
			Kind: "build",
			Git: &controlplane.AppBuildGit{
				Repository:      "file://" + repoDir,
				Branch:          "main",
				DockerfilePath:  "Dockerfile",
				ContextDir:      ".",
				ImageRepository: registry + "/team/app",
				ImageTag:        "t13-real-build",
			},
		},
	}
	worker.execute(context.Background(), task)
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want 1", len(client.results))
	}
	result := client.results[0]
	if result.State != "succeeded" {
		t.Fatalf("real build must succeed, got %s / %+v", result.State, result.Error)
	}
	if result.CommitSHA != commit {
		t.Fatalf("commit = %q, want %q", result.CommitSHA, commit)
	}
	if !strings.HasPrefix(result.ImageDigest, "sha256:") || len(result.ImageDigest) != 71 {
		t.Fatalf("digest = %q", result.ImageDigest)
	}
	// Verify against the registry content ID: the pushed manifest digest must match the reported digest.
	digest := registryManifestDigest(t, registry, "team/app", "t13-real-build")
	if digest != result.ImageDigest {
		t.Fatalf("registry digest %s != reported digest %s", digest, result.ImageDigest)
	}
	var pinned string
	for _, item := range client.progress {
		if value, ok := item.Attributes["commit_sha"].(string); ok {
			pinned = value
		}
	}
	if pinned != commit {
		t.Fatalf("commit must be reported before building, got %q", pinned)
	}
}

func TestRealBuildFailureProducesNoDigest(t *testing.T) {
	registry := requireRealBuild(t)
	repoDir, _ := createSourceRepo(t, "FROM postgres:16-alpine\nRUN exit 7\n")
	client := &realClient{}
	worker := realWorker(t, client)
	task := &controlplane.AppBuildTask{
		BuildID: "real-build-2", AppID: "app-real", WorkspaceID: "ws-real", Kind: "build",
		Params: controlplane.AppBuildTaskParams{
			Kind: "build",
			Git: &controlplane.AppBuildGit{
				Repository:      "file://" + repoDir,
				Branch:          "main",
				DockerfilePath:  "Dockerfile",
				ContextDir:      ".",
				ImageRepository: registry + "/team/app-fail",
				ImageTag:        "t13-real-build-fail",
			},
		},
	}
	worker.execute(context.Background(), task)
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want 1", len(client.results))
	}
	result := client.results[0]
	if result.State != "failed" || result.Stage != "building" || result.ImageDigest != "" {
		t.Fatalf("failing build must not produce a digest: %+v", result)
	}
	if digest := registryManifestDigest(t, registry, "team/app-fail", "t13-real-build-fail"); digest != "" {
		t.Fatalf("failed build must not push an image, got %s", digest)
	}
}

func TestRealImageResolve(t *testing.T) {
	registry := requireRealBuild(t)
	// First ensure a resolvable image exists in the registry by reusing the tag pushed by a real build.
	repoDir, _ := createSourceRepo(t, "FROM postgres:16-alpine\nLABEL podgents.role=image-resolve\n")
	client := &realClient{}
	worker := realWorker(t, client)
	buildTask := &controlplane.AppBuildTask{
		BuildID: "real-build-3", AppID: "app-real", WorkspaceID: "ws-real", Kind: "build",
		Params: controlplane.AppBuildTaskParams{
			Kind: "build",
			Git: &controlplane.AppBuildGit{
				Repository:      "file://" + repoDir,
				Branch:          "main",
				DockerfilePath:  "Dockerfile",
				ContextDir:      ".",
				ImageRepository: registry + "/team/app-resolve",
				ImageTag:        "t13-real-image",
			},
		},
	}
	worker.execute(context.Background(), buildTask)
	if len(client.results) != 1 || client.results[0].State != "succeeded" {
		t.Fatalf("precondition build failed: %+v", client.results)
	}
	builtDigest := client.results[0].ImageDigest

	resolveClient := &realClient{}
	resolveWorker := realWorker(t, resolveClient)
	resolveTask := &controlplane.AppBuildTask{
		BuildID: "real-build-4", AppID: "app-real", WorkspaceID: "ws-real", Kind: "image",
		Params: controlplane.AppBuildTaskParams{
			Kind: "image",
			Image: &controlplane.AppBuildImageRef{
				Reference: registry + "/team/app-resolve:t13-real-image",
			},
		},
	}
	resolveWorker.execute(context.Background(), resolveTask)
	if len(resolveClient.results) != 1 {
		t.Fatalf("results = %d, want 1", len(resolveClient.results))
	}
	result := resolveClient.results[0]
	if result.State != "succeeded" {
		t.Fatalf("image resolve must succeed: %+v", result.Error)
	}
	if result.ImageDigest != builtDigest {
		t.Fatalf("resolved digest %s != pushed digest %s", result.ImageDigest, builtDigest)
	}
	if result.Architecture == "" || result.OS == "" {
		t.Fatalf("image platform missing: %+v", result)
	}
	// Container images always report linux as OS; architecture follows the build machine.
	if result.Architecture != runtime.GOARCH || result.OS != "linux" {
		t.Fatalf("resolved platform = %s/%s, want linux/%s", result.OS, result.Architecture, runtime.GOARCH)
	}

	// Architecture mismatches must fail explicitly instead of returning an image that cannot run on that architecture.
	mismatch := "linux/amd64"
	if runtime.GOARCH == "amd64" {
		mismatch = "linux/arm64"
	}
	mismatchClient := &realClient{}
	mismatchWorker := realWorker(t, mismatchClient)
	mismatchTask := &controlplane.AppBuildTask{
		BuildID: "real-build-5", AppID: "app-real", WorkspaceID: "ws-real", Kind: "image",
		Params: controlplane.AppBuildTaskParams{
			Kind: "image",
			Image: &controlplane.AppBuildImageRef{
				Reference: registry + "/team/app-resolve:t13-real-image",
				Platform:  mismatch,
			},
		},
	}
	mismatchWorker.execute(context.Background(), mismatchTask)
	if len(mismatchClient.results) != 1 {
		t.Fatalf("mismatch results = %d", len(mismatchClient.results))
	}
	if mismatchClient.results[0].State != "failed" || mismatchClient.results[0].ImageDigest != "" {
		t.Fatalf("architecture mismatch must fail without a digest: %+v", mismatchClient.results[0])
	}
}

