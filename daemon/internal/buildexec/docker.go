package buildexec

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

var digestPattern = regexp.MustCompile(`sha256:[0-9a-f]{64}`)

// buildFromSource runs a source build: checkout pinned commit, build, push, obtain digest.
func (b *builder) buildFromSource(ctx context.Context, task *controlplane.AppBuildTask,
	report *reporter) (Outcome, *Failure) {
	if err := ensureParams(task); err != nil {
		return Outcome{}, &Failure{Stage: "preparing", Code: "invalid_params", Message: err.Error()}
	}
	git := task.Params.Git
	checked, failure := b.checkoutSource(ctx, task, report)
	if failure != nil {
		return Outcome{}, failure
	}
	workDir := checked.WorkDir
	dockerEnv, prepFail := b.prepareDockerEnv(task.BuildID)
	if prepFail != nil {
		return Outcome{}, prepFail
	}
	if _, failure := b.dockerReady(ctx, dockerEnv, report); failure != nil {
		return Outcome{}, failure
	}
	contextDir, dockerfile, ok := resolveBuildPaths(workDir, git.ContextDir, git.DockerfilePath)
	if !ok {
		return Outcome{}, &Failure{Stage: "preparing", Code: "path_invalid", Message: "构建上下文或 Dockerfile 路径越界"}
	}
	report.stageChanged(ctx, "building")
	if command := strings.TrimSpace(git.BuildCommand); command != "" {
		if _, failure := b.run(ctx, "building", report, Command{
			Name: "sh", Args: []string{"-c", command}, Dir: contextDir,
		}, report.redact); failure != nil {
			return Outcome{}, &Failure{Stage: "building", Code: "build_command_failed",
				Message: withFailureDetail("构建命令执行失败", failure.Message)}
		}
	}
	image := strings.TrimSuffix(git.ImageRepository, "/") + ":" + git.ImageTag
	if git.ImageTag == "" {
		image = strings.TrimSuffix(git.ImageRepository, "/") + ":latest"
	}
	if failure := b.registryLogin(ctx, dockerEnv, task.RegistryAuth, image, report); failure != nil {
		return Outcome{}, failure
	}
	args := []string{"build", "--file", dockerfile, "--tag", image}
	keys := make([]string, 0, len(git.BuildArgs))
	for key := range git.BuildArgs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		args = append(args, "--build-arg", key+"="+git.BuildArgs[key])
	}
	args = append(args, contextDir)
	if _, failure := b.run(ctx, "building", report, Command{Name: "docker", Args: args, Env: dockerEnv}, report.redact); failure != nil {
		return Outcome{}, &Failure{Stage: "building", Code: "build_failed",
			Message: withFailureDetail("镜像构建失败", failure.Message)}
	}
	defer b.removeLocalImage(context.WithoutCancel(ctx), dockerEnv, image)
	report.stageChanged(ctx, "pushing")
	pushed, failure := b.run(ctx, "pushing", report, Command{Name: "docker", Args: []string{"push", image}, Env: dockerEnv},
		report.redact)
	if failure != nil {
		return Outcome{}, &Failure{Stage: "pushing", Code: "push_failed",
			Message: withFailureDetail("镜像推送失败", failure.Message)}
	}
	digest := digestPattern.FindString(pushed.Stdout + "\n" + pushed.Stderr)
	if digest == "" {
		digest = b.imageDigest(ctx, dockerEnv, image, report)
	}
	if digest == "" {
		return Outcome{}, &Failure{Stage: "pushing", Code: "digest_unavailable",
			Message: "推送完成但无法取得镜像 digest，不能生成可部署版本"}
	}
	architecture, osName := b.imagePlatform(ctx, dockerEnv, image, report)
	return Outcome{
		CommitSHA:     checked.CommitSHA,
		CommitMessage: checked.CommitMessage,
		CommitAuthor:  checked.CommitAuthor,
		CommitAt:      checked.CommitAt,
		MergeHeads:    checked.MergeHeads,
		ImageDigest:   digest,
		Architecture:  architecture,
		OS:            osName,
	}, nil
}

// resolveImage verifies access and architecture of an existing image and pins its actual digest; no source build is triggered.
func (b *builder) resolveImage(ctx context.Context, task *controlplane.AppBuildTask,
	report *reporter) (Outcome, *Failure) {
	if err := ensureParams(task); err != nil {
		return Outcome{}, &Failure{Stage: "preparing", Code: "invalid_params", Message: err.Error()}
	}
	image := task.Params.Image
	report.stageChanged(ctx, "inspecting")
	dockerEnv, prepFail := b.prepareDockerEnv(task.BuildID)
	if prepFail != nil {
		return Outcome{}, prepFail
	}
	if _, failure := b.dockerReady(ctx, dockerEnv, report); failure != nil {
		return Outcome{}, failure
	}
	if failure := b.registryLogin(ctx, dockerEnv, task.RegistryAuth, image.Reference, report); failure != nil {
		return Outcome{}, failure
	}
	args := []string{"pull"}
	if strings.TrimSpace(image.Platform) != "" {
		args = append(args, "--platform", image.Platform)
	}
	args = append(args, image.Reference)
	if _, failure := b.run(ctx, "inspecting", report, Command{Name: "docker", Args: args, Env: dockerEnv}, report.redact); failure != nil {
		return Outcome{}, &Failure{Stage: "inspecting", Code: "image_pull_failed",
			Message: withFailureDetail("镜像不可访问，或没有与目标架构匹配的清单", failure.Message)}
	}
	defer b.removeLocalImage(context.WithoutCancel(ctx), dockerEnv, image.Reference)
	digest := ""
	if at := strings.Index(image.Reference, "@"); at >= 0 {
		digest = image.Reference[at+1:]
	}
	if !digestPattern.MatchString(digest) {
		digest = b.imageDigest(ctx, dockerEnv, image.Reference, report)
	}
	if digest == "" {
		return Outcome{}, &Failure{Stage: "inspecting", Code: "digest_unavailable",
			Message: "镜像已拉取但无法取得 digest，不能生成可追溯版本"}
	}
	architecture, osName := b.imagePlatform(ctx, dockerEnv, image.Reference, report)
	return Outcome{ImageDigest: digest, Architecture: architecture, OS: osName}, nil
}

// prepareDockerEnv creates a per-build isolated DOCKER_CONFIG directory outside the source checkout directory
// so registry credentials are never copied into docker build contexts or host config.
func (b *builder) prepareDockerEnv(buildID string) ([]string, *Failure) {
	dir := b.dockerConfigDir(buildID)
	if err := b.fs.MkdirAll(dir, 0o700); err != nil {
		return nil, &Failure{Stage: "preparing", Code: "workdir_unavailable", Message: "无法创建构建 Docker 配置目录"}
	}
	return []string{"DOCKER_CONFIG=" + dir}, nil
}

// removeLocalImage deletes the temporary built or pulled image tag so build hosts do not accumulate orphaned artifacts.
func (b *builder) removeLocalImage(ctx context.Context, dockerEnv []string, image string) {
	if strings.TrimSpace(image) == "" {
		return
	}
	_, _ = b.runner.Run(ctx, Command{
		Name: "docker", Args: []string{"rmi", "-f", image}, Env: dockerEnv, Timeout: b.opts.CommandTimeout,
	}, nil)
}

func withFailureDetail(prefix, detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return prefix
	}
	return prefix + ": " + detail
}

func (b *builder) dockerReady(ctx context.Context, dockerEnv []string, report *reporter) (CommandResult, *Failure) {
	result, failure := b.run(ctx, "preparing", report, Command{
		Name: "docker", Args: []string{"version", "--format", "{{.Server.Version}}"}, Env: dockerEnv,
	}, report.redact)
	if failure != nil {
		return result, &Failure{Stage: "preparing", Code: "docker_unavailable",
			Message: "构建执行目标上没有可用的 Docker，或当前账号无权访问 Docker daemon"}
	}
	return result, nil
}

// registryLogin logs in to the registry with the credentials injected for this build; without credentials it treats the registry as public.
func (b *builder) registryLogin(ctx context.Context, dockerEnv []string, auth *controlplane.AppBuildAuth, image string,
	report *reporter) *Failure {
	if auth == nil || auth.Password == "" {
		return nil
	}
	host := strings.TrimSpace(auth.Host)
	if host == "" {
		host = registryHost(image)
	}
	username := strings.TrimSpace(auth.Username)
	if username == "" {
		username = "token"
	}
	if _, failure := b.run(ctx, "preparing", report, Command{
		Name: "docker", Args: []string{"login", host, "--username", username, "--password-stdin"},
		Env: dockerEnv, Stdin: auth.Password + "\n",
	}, report.redact); failure != nil {
		return &Failure{Stage: "preparing", Code: "registry_login_failed",
			Message: withFailureDetail("镜像仓库凭据不可用，未回退匿名或其他空间凭据", failure.Message)}
	}
	return nil
}

// imageDigest reads the content identifier from the local image's RepoDigests.
func (b *builder) imageDigest(ctx context.Context, dockerEnv []string, image string, report *reporter) string {
	result, failure := b.run(ctx, "pushing", report, Command{
		Name: "docker", Args: []string{"image", "inspect", "--format", "{{index .RepoDigests 0}}", image}, Env: dockerEnv,
	}, report.redact)
	if failure != nil {
		return ""
	}
	value := strings.TrimSpace(result.Stdout)
	if at := strings.Index(value, "@"); at >= 0 {
		value = value[at+1:]
	}
	if digestPattern.MatchString(value) {
		return digestPattern.FindString(value)
	}
	return ""
}

// imagePlatform reads the image architecture and OS; a read failure does not block the build and leaves them empty.
func (b *builder) imagePlatform(ctx context.Context, dockerEnv []string, image string, report *reporter) (string, string) {
	result, failure := b.run(ctx, "inspecting", report, Command{
		Name: "docker", Args: []string{"image", "inspect", "--format", "{{.Architecture}}|{{.Os}}", image}, Env: dockerEnv,
	}, report.redact)
	if failure != nil {
		return "", ""
	}
	parts := strings.Split(strings.TrimSpace(result.Stdout), "|")
	if len(parts) != 2 {
		return "", ""
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
}

// registryHost resolves the registry host from an image reference; defaults to Docker Hub when no host is given.
func registryHost(image string) string {
	image = strings.TrimSpace(image)
	if at := strings.Index(image, "@"); at >= 0 {
		image = image[:at]
	}
	slash := strings.Index(image, "/")
	if slash < 0 {
		return "docker.io"
	}
	first := image[:slash]
	if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
		return first
	}
	return "docker.io"
}
