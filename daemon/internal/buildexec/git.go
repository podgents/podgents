package buildexec

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

const (
	maxConflictFileBytes     = 256 * 1024
	binaryConflictKeepOurs   = "__podgents_binary__:ours"
	binaryConflictKeepTheirs = "__podgents_binary__:theirs"
)

type checkoutResult struct {
	WorkDir       string
	CommitSHA     string
	CommitMessage string
	CommitAuthor  string
	CommitAt      *time.Time
	MergeHeads    map[string]string
}

type readableFS interface {
	ReadFile(path string) ([]byte, error)
}

// checkoutSource checks out the source at a fixed commit (or performs a local multi-branch
// integration merge on top of the trunk baseline) and returns the working directory and commit metadata.
func (b *builder) checkoutSource(ctx context.Context, task *controlplane.AppBuildTask,
	report *reporter) (checkoutResult, *Failure) {
	git := task.Params.Git
	workDir := b.workDir(task.BuildID)
	if err := b.fs.RemoveAll(workDir); err != nil {
		return checkoutResult{}, &Failure{Stage: "preparing", Code: "workdir_unavailable", Message: "无法清理构建工作目录"}
	}
	if err := b.fs.MkdirAll(workDir, 0o700); err != nil {
		return checkoutResult{}, &Failure{Stage: "preparing", Code: "workdir_unavailable", Message: "无法创建构建工作目录"}
	}
	if _, failure := b.run(ctx, "preparing", report, Command{
		Name: "git", Args: []string{"--version"},
	}, report.redact); failure != nil {
		return checkoutResult{}, &Failure{Stage: "preparing", Code: "git_unavailable",
			Message: "构建执行目标上没有可用的 git"}
	}
	env, askpassPath, failure := b.ensureGitAuth(task, workDir)
	if failure != nil {
		return checkoutResult{}, failure
	}
	if askpassPath != "" {
		defer func() { _ = b.fs.RemoveAll(askpassPath) }()
	}
	runGit := func(args ...string) (CommandResult, *Failure) {
		return b.run(ctx, "resolving", report, Command{
			Name: "git", Args: args, Dir: workDir, Env: env,
		}, report.redact)
	}
	if _, failure := runGit("init", "--quiet", "."); failure != nil {
		return checkoutResult{}, failure
	}
	if _, failure := runGit("remote", "add", "origin", git.Repository); failure != nil {
		return checkoutResult{}, failure
	}

	var mergeHeads map[string]string
	if task.Params.Integration != nil && len(task.Params.Integration.MergeBranches) > 0 {
		var mergeFailure *Failure
		mergeHeads, mergeFailure = b.checkoutIntegration(ctx, workDir, env, task.Params.Integration, report)
		if mergeFailure != nil {
			return checkoutResult{}, mergeFailure
		}
	} else {
		commit := strings.TrimSpace(task.CommitSHA)
		if commit == "" {
			commit = strings.TrimSpace(git.Commit)
		}
		branch := strings.TrimSpace(git.Branch)
		if commit != "" {
			if _, failure := runGit("fetch", "--quiet", "--depth", "1", "origin", commit); failure != nil {
				// Some Git services reject shallow fetch by SHA: fall back to a full fetch and verify the commit.
				if branch != "" {
					if res, retry := runGit("fetch", "--quiet", "origin", branch); retry != nil {
						return checkoutResult{}, classifyGitFetchFailure("resolving", res, "git_fetch_failed",
							"无法从仓库取得指定 Commit")
					}
				} else if res, retry := runGit("fetch", "--quiet", "origin"); retry != nil {
					return checkoutResult{}, classifyGitFetchFailure("resolving", res, "git_fetch_failed",
						"无法从仓库取得指定 Commit")
				}
			}
			if _, failure := runGit("checkout", "--quiet", "--detach", commit); failure != nil {
				return checkoutResult{}, &Failure{Stage: "resolving", Code: "git_checkout_failed",
					Message: "指定 Commit 在仓库中不存在"}
			}
		} else {
			if branch == "" {
				return checkoutResult{}, &Failure{Stage: "resolving", Code: "branch_missing", Message: "构建参数缺少分支或 Commit"}
			}
			if res, failure := runGit("fetch", "--quiet", "--depth", "1", "origin", branch); failure != nil {
				return checkoutResult{}, classifyGitFetchFailure("resolving", res, "git_fetch_failed",
					"无法从仓库取得分支 "+branch)
			}
			if _, failure := runGit("checkout", "--quiet", "--detach", "FETCH_HEAD"); failure != nil {
				return checkoutResult{}, failure
			}
		}
	}

	resolved, failure := runGit("rev-parse", "HEAD")
	if failure != nil {
		return checkoutResult{}, failure
	}
	resolvedCommit := strings.ToLower(strings.TrimSpace(resolved.Stdout))
	if resolvedCommit == "" {
		return checkoutResult{}, &Failure{Stage: "resolving", Code: "commit_unresolved", Message: "无法解析当前 Commit"}
	}
	if task.Params.Integration == nil {
		commit := strings.TrimSpace(task.CommitSHA)
		if commit == "" {
			commit = strings.TrimSpace(git.Commit)
		}
		if commit != "" && !strings.HasPrefix(resolvedCommit, strings.ToLower(commit)) &&
			!strings.HasPrefix(strings.ToLower(commit), resolvedCommit) {
			return checkoutResult{}, &Failure{Stage: "resolving", Code: "commit_mismatch",
				Message: "检出的 Commit 与请求的 Commit 不一致"}
		}
	}

	commitMsg, commitAuthor, commitAt := b.readCommitMetadata(ctx, workDir, env)

	// Report the pinned commit to the control plane immediately: later branch movement
	// does not affect this build or its version record.
	report.report(ctx, controlplane.AppBuildProgress{
		Stage: "resolving", Message: "commit_pinned:" + resolvedCommit,
		Attributes: map[string]any{"commit_sha": resolvedCommit},
	})
	contextDir, dockerfile, ok := resolveBuildPaths(workDir, git.ContextDir, git.DockerfilePath)
	if !ok {
		return checkoutResult{}, &Failure{Stage: "resolving", Code: "path_invalid", Message: "构建上下文或 Dockerfile 路径越界"}
	}
	if !b.fs.Exists(dockerfile) {
		return checkoutResult{}, &Failure{Stage: "resolving", Code: "dockerfile_missing",
			Message: "仓库中找不到 Dockerfile: " + git.DockerfilePath}
	}
	if !b.fs.Exists(contextDir) {
		return checkoutResult{}, &Failure{Stage: "resolving", Code: "context_missing",
			Message: "仓库中找不到构建上下文目录: " + git.ContextDir}
	}
	return checkoutResult{
		WorkDir:       workDir,
		CommitSHA:     resolvedCommit,
		CommitMessage: commitMsg,
		CommitAuthor:  commitAuthor,
		CommitAt:      commitAt,
		MergeHeads:    mergeHeads,
	}, nil
}

// checkoutIntegration checks out the trunk baseline and sequentially merges each requested branch locally.
// On merge conflicts without user-provided resolutions, it extracts structured conflict files and pauses
// so the user can resolve them interactively and resume the deploy. Merge commits are never pushed back.
func (b *builder) checkoutIntegration(ctx context.Context, workDir string, env []string,
	spec *controlplane.AppBuildIntegration, report *reporter) (map[string]string, *Failure) {
	runStageGit := func(stage string, args ...string) (CommandResult, *Failure) {
		return b.run(ctx, stage, report, Command{
			Name: "git", Args: args, Dir: workDir, Env: env,
		}, report.redact)
	}
	runGitRaw := func(args ...string) (CommandResult, error) {
		return b.runner.Run(ctx, Command{
			Name: "git", Args: args, Dir: workDir, Env: env, Timeout: b.opts.CommandTimeout,
		}, nil)
	}

	trunkBranch := strings.TrimSpace(spec.TrunkBranch)
	if trunkBranch == "" {
		trunkBranch = "main"
	}
	_, _ = runStageGit("resolving", "config", "user.name", "PodGents Integration")
	_, _ = runStageGit("resolving", "config", "user.email", "integration@podgents.local")
	_, _ = runStageGit("resolving", "config", "core.quotePath", "false")

	if res, failure := runStageGit("resolving", "fetch", "--quiet", "origin", trunkBranch); failure != nil {
		return nil, classifyGitFetchFailure("resolving", res, "git_fetch_failed",
			"无法从仓库取得主干分支 "+trunkBranch)
	}
	trunkSHA := strings.ToLower(strings.TrimSpace(spec.TrunkSHA))
	if trunkSHA == "" {
		rev, failure := runStageGit("resolving", "rev-parse", "FETCH_HEAD")
		if failure != nil {
			return nil, failure
		}
		trunkSHA = strings.ToLower(strings.TrimSpace(rev.Stdout))
	}
	if _, failure := runStageGit("resolving", "checkout", "--quiet", "-B", "podgents-integration", trunkSHA); failure != nil {
		return nil, &Failure{Stage: "resolving", Code: "git_checkout_failed",
			Message: "无法检出主干提交 " + trunkSHA}
	}

	mergeHeads := map[string]string{}
	for k, v := range spec.MergeHeads {
		if strings.TrimSpace(v) != "" {
			mergeHeads[k] = strings.ToLower(strings.TrimSpace(v))
		}
	}

	// Fetch and pin all branch heads up front so conflict retries reproduce exact commits.
	for _, branch := range spec.MergeBranches {
		if res, failure := runStageGit("resolving", "fetch", "--quiet", "origin", branch); failure != nil {
			return nil, classifyGitFetchFailure("resolving", res, "git_fetch_failed",
				"无法从仓库取得分支 "+branch)
		}
		if mergeHeads[branch] == "" {
			rev, failure := runStageGit("resolving", "rev-parse", "FETCH_HEAD")
			if failure != nil {
				return nil, failure
			}
			mergeHeads[branch] = strings.ToLower(strings.TrimSpace(rev.Stdout))
		}
	}

	report.stageChanged(ctx, "merging")
	mergedBranches := make([]string, 0, len(spec.MergeBranches))

	for idx, branch := range spec.MergeBranches {
		targetSHA := mergeHeads[branch]
		report.log(ctx, "merging", "info", "merging branch "+branch+" ("+targetSHA[:minInt(len(targetSHA), 8)]+")")
		_, mergeErr := runGitRaw("merge", "--no-ff", "--no-edit",
			"-m", "Merge branch '"+branch+"' into "+trunkBranch, targetSHA)
		if mergeErr == nil {
			mergedBranches = append(mergedBranches, branch)
			continue
		}

		// Inspect unmerged files to distinguish a real merge conflict from other git errors.
		unmergedRes, diffErr := runGitRaw("-c", "core.quotePath=false", "diff", "--name-only", "--diff-filter=U")
		if diffErr != nil {
			return nil, &Failure{Stage: "merging", Code: "merge_failed", Message: "合并分支 " + branch + " 失败"}
		}
		var unmerged []string
		for _, line := range strings.Split(unmergedRes.Stdout, "\n") {
			p := strings.TrimSpace(line)
			if p != "" {
				unmerged = append(unmerged, p)
			}
		}
		if len(unmerged) == 0 {
			return nil, &Failure{Stage: "merging", Code: "merge_failed", Message: "合并分支 " + branch + " 失败"}
		}

		// Apply user-supplied conflict resolutions for this branch if every conflicting file is resolved.
		resolutions := spec.ConflictResolutions[branch]
		if len(resolutions) > 0 && allFilesResolved(unmerged, resolutions) {
			for _, relPath := range unmerged {
				absPath := filepath.Join(workDir, filepath.FromSlash(relPath))
				if !within(workDir, absPath) {
					return nil, &Failure{Stage: "merging", Code: "path_invalid", Message: "冲突文件路径越界: " + relPath}
				}
				resolvedValue := resolutions[relPath]
				switch resolvedValue {
				case binaryConflictKeepOurs:
					if _, coErr := runGitRaw("checkout", "--ours", "--", relPath); coErr != nil {
						return nil, &Failure{Stage: "merging", Code: "conflict_apply_failed", Message: "无法采用主干二进制文件: " + relPath}
					}
				case binaryConflictKeepTheirs:
					if _, coErr := runGitRaw("checkout", "--theirs", "--", relPath); coErr != nil {
						return nil, &Failure{Stage: "merging", Code: "conflict_apply_failed", Message: "无法采用分支二进制文件: " + relPath}
					}
				default:
					if err := b.fs.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
						return nil, &Failure{Stage: "merging", Code: "conflict_apply_failed", Message: "无法写入冲突解决结果"}
					}
					if err := b.fs.WriteFile(absPath, []byte(resolvedValue), 0o644); err != nil {
						return nil, &Failure{Stage: "merging", Code: "conflict_apply_failed", Message: "无法写入冲突解决结果: " + relPath}
					}
				}
				if _, addErr := runGitRaw("add", "--", relPath); addErr != nil {
					return nil, &Failure{Stage: "merging", Code: "conflict_apply_failed", Message: "无法暂存冲突解决文件: " + relPath}
				}
			}
			if _, commitErr := runGitRaw("commit", "--no-edit",
				"-m", "Merge branch '"+branch+"' into "+trunkBranch+" (resolved)"); commitErr != nil {
				return nil, &Failure{Stage: "merging", Code: "conflict_apply_failed", Message: "提交冲突解决结果失败"}
			}
			report.log(ctx, "merging", "info", "applied conflict resolution for branch "+branch)
			mergedBranches = append(mergedBranches, branch)
			continue
		}

		// Pause build and return structured conflict files for interactive user resolution.
		files := b.collectConflictFiles(ctx, workDir, env, unmerged)
		remaining := []string{}
		if idx+1 < len(spec.MergeBranches) {
			remaining = append(remaining, spec.MergeBranches[idx+1:]...)
		}
		return nil, &Failure{
			Stage:   "conflict",
			Code:    "merge_conflict",
			Message: "合并分支 " + branch + " 时存在冲突，等待处理",
			Conflict: &controlplane.AppBuildMergeConflict{
				Branch:            branch,
				BranchSHA:         targetSHA,
				TrunkBranch:       trunkBranch,
				TrunkSHA:          trunkSHA,
				MergedBranches:    mergedBranches,
				RemainingBranches: remaining,
				MergeHeads:        mergeHeads,
				Files:             files,
			},
		}
	}
	return mergeHeads, nil
}

func allFilesResolved(unmerged []string, resolutions map[string]string) bool {
	for _, p := range unmerged {
		if _, ok := resolutions[p]; !ok {
			return false
		}
	}
	return true
}

func (b *builder) collectConflictFiles(ctx context.Context, workDir string, env []string, paths []string) []controlplane.AppBuildConflictFile {
	showStage := func(stage, relPath string) string {
		res, err := b.runner.Run(ctx, Command{
			Name: "git", Args: []string{"show", stage + ":" + relPath}, Dir: workDir, Env: env, Timeout: 15 * time.Second,
		}, nil)
		if err != nil {
			return ""
		}
		return truncateText(res.Stdout, maxConflictFileBytes)
	}
	readWorkFile := func(absPath string) ([]byte, error) {
		if rfs, ok := b.fs.(readableFS); ok {
			return rfs.ReadFile(absPath)
		}
		return os.ReadFile(absPath)
	}

	files := make([]controlplane.AppBuildConflictFile, 0, len(paths))
	for _, relPath := range paths {
		absPath := filepath.Join(workDir, filepath.FromSlash(relPath))
		raw, _ := readWorkFile(absPath)
		binary := bytes.IndexByte(raw, 0) >= 0
		if binary {
			files = append(files, controlplane.AppBuildConflictFile{
				Path:   relPath,
				Binary: true,
			})
			continue
		}
		files = append(files, controlplane.AppBuildConflictFile{
			Path:            relPath,
			Base:            showStage(":1", relPath),
			Ours:            showStage(":2", relPath),
			Theirs:          showStage(":3", relPath),
			ConflictContent: truncateText(string(raw), maxConflictFileBytes),
		})
	}
	return files
}

func (b *builder) readCommitMetadata(ctx context.Context, workDir string, env []string) (string, string, *time.Time) {
	res, err := b.runner.Run(ctx, Command{
		Name: "git", Args: []string{"log", "-1", "--format=%s\x1f%an\x1f%cI", "HEAD"}, Dir: workDir, Env: env, Timeout: 10 * time.Second,
	}, nil)
	if err != nil {
		return "", "", nil
	}
	parts := strings.Split(strings.TrimSpace(res.Stdout), "\x1f")
	if len(parts) < 2 {
		return "", "", nil
	}
	msg := strings.TrimSpace(parts[0])
	author := strings.TrimSpace(parts[1])
	var ts *time.Time
	if len(parts) >= 3 {
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(parts[2])); err == nil {
			utc := parsed.UTC()
			ts = &utc
		}
	}
	return msg, author, ts
}

func truncateText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// classifyGitFetchFailure distinguishes authentication failures from generic network/ref fetch failures.
func classifyGitFetchFailure(stage string, result CommandResult, fallbackCode, fallbackMsg string) *Failure {
	combined := strings.ToLower(result.Stderr + "\n" + result.Stdout)
	authPatterns := []string{
		"could not read username",
		"authentication failed",
		"invalid username or token",
		"invalid username or password",
		"terminal prompts disabled",
		"http basic: access denied",
		"permission denied",
		"the requested url returned error: 403",
		"the requested url returned error: 401",
	}
	for _, pat := range authPatterns {
		if strings.Contains(combined, pat) {
			return &Failure{
				Stage:   stage,
				Code:    "git_auth_failed",
				Message: "Git 仓库认证失败，请绑定或检查应用的 Git 连接凭据",
			}
		}
	}
	return &Failure{Stage: stage, Code: fallbackCode, Message: fallbackMsg}
}

// resolveBuildPaths joins relative paths onto the checkout directory and verifies the result stays inside it.
func resolveBuildPaths(workDir, contextDir, dockerfile string) (string, string, bool) {
	contextDir = strings.TrimSpace(contextDir)
	if contextDir == "" {
		contextDir = "."
	}
	dockerfile = strings.TrimSpace(dockerfile)
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}
	base, err := filepath.Abs(workDir)
	if err != nil {
		return "", "", false
	}
	contextPath, err := filepath.Abs(filepath.Join(base, contextDir))
	if err != nil || !within(base, contextPath) {
		return "", "", false
	}
	dockerfilePath := dockerfile
	if !filepath.IsAbs(dockerfilePath) {
		dockerfilePath = filepath.Join(base, dockerfile)
	}
	dockerfilePath, err = filepath.Abs(dockerfilePath)
	if err != nil || !within(base, dockerfilePath) {
		return "", "", false
	}
	return contextPath, dockerfilePath, true
}

func within(base, target string) bool {
	relative, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// ensureGitAuth writes an askpass script when the claimed task carries credentials; the token is passed only
// through environment variables, never command-line arguments.
func (b *builder) ensureGitAuth(task *controlplane.AppBuildTask, workDir string) ([]string, string, *Failure) {
	if task.GitAuth == nil || task.GitAuth.Password == "" {
		return nil, "", nil
	}
	path := filepath.Join(workDir, ".git-askpass.sh")
	script := "#!/bin/sh\ncase \"$1\" in\n  *Username*) printf '%s\\n' \"$PODGENTS_GIT_USERNAME\" ;;\n  *) printf '%s\\n' \"$PODGENTS_GIT_PASSWORD\" ;;\nesac\n"
	if err := b.fs.WriteFile(path, []byte(script), 0o700); err != nil {
		return nil, "", &Failure{Stage: "preparing", Code: "git_auth_setup_failed", Message: "无法准备 Git 凭据"}
	}
	username := task.GitAuth.Username
	if username == "" {
		username = "oauth2"
	}
	return []string{
		"GIT_ASKPASS=" + path,
		"GIT_TERMINAL_PROMPT=0",
		"PODGENTS_GIT_USERNAME=" + username,
		"PODGENTS_GIT_PASSWORD=" + task.GitAuth.Password,
	}, path, nil
}
