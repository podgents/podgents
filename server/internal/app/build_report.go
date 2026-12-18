package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ReportBuildProgress appends logs, updates the stage, and renews the lease.
func (s *Service) ReportBuildProgress(ctx context.Context, workspaceID, machineID, buildID string, in BuildProgress) error {
	now := s.now()
	var appID, state, currentStage, commitSHA string
	var lease *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT app_id::text, state, stage, coalesce(commit_sha, ''), lease_expires_at
		FROM app_builds WHERE workspace_id = $1 AND id = $2 AND machine_id = $3`,
		workspaceID, buildID, machineID).Scan(&appID, &state, &currentStage, &commitSHA, &lease)
	if sqlkit.IsNotFound(err) {
		return errNotFound("")
	}
	if err != nil {
		return errUnavailable("")
	}
	if state != "running" {
		return errConflict("build_not_running")
	}
	if lease != nil && lease.Before(now) {
		return v1.NewAPIError(v1.ErrLeaseLost, nil)
	}
	stage := strings.TrimSpace(in.Stage)
	if stage == "" {
		stage = currentStage
	}
	if !validBuildStage(stage) {
		return errInvalid("stage", "unknown_stage")
	}
	if message := strings.TrimSpace(in.Message); message != "" {
		if err := s.appendBuildLog(ctx, buildID, in.Level, stage, message); err != nil {
			return errUnavailable("")
		}
	}
	if raw, ok := in.Attributes["commit_sha"].(string); ok && raw != "" {
		commit := strings.ToLower(strings.TrimSpace(raw))
		if !gitCommitSHA.MatchString(commit) {
			return errInvalid("commit_sha", "invalid")
		}
		if !commitMatchesPinned(commitSHA, commit) {
			return errConflict("commit_already_pinned")
		}
		if commitSHA == "" || (len(commit) > len(commitSHA) && strings.HasPrefix(commit, commitSHA)) {
			if _, err := s.pool.Exec(ctx, `
				UPDATE app_builds SET commit_sha = $3, commit_pinned_at = coalesce(commit_pinned_at, $4),
				       updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND id = $2
				  AND (commit_sha IS NULL OR commit_sha = $5)`,
				workspaceID, buildID, commit, now, commitSHA); err != nil {
				return errUnavailable("")
			}
		}
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_builds SET stage = $3, lease_expires_at = $4, updated_at = $5, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, buildID, stage, now.Add(s.opts.BuildLeaseTTL), now); err != nil {
		return errUnavailable("")
	}
	if stage != currentStage {
		s.emitBuildStage(ctx, workspaceID, appID, buildID, stage, "", "")
	}
	return nil
}

// ReportBuildResult submits the terminal build state. A deployable version is written only on success with a digest.
func (s *Service) ReportBuildResult(ctx context.Context, workspaceID, machineID, buildID string, in BuildResult) (Build, error) {
	now := s.now()
	build, err := s.buildByMachine(ctx, workspaceID, machineID, buildID)
	if err != nil {
		return Build{}, err
	}
	if build.State != "running" {
		if build.State == in.State {
			return build, nil
		}
		return Build{}, errConflict("build_already_finished")
	}
	switch in.State {
	case "succeeded":
		return s.finishBuildSucceeded(ctx, workspaceID, build, in, now)
	case "conflict":
		return s.finishBuildConflict(ctx, workspaceID, build, in, now)
	case "failed", "unknown":
		return s.finishBuildTerminal(ctx, workspaceID, build, in, now)
	default:
		return Build{}, errInvalid("state", "must_be_succeeded_conflict_failed_or_unknown")
	}
}

func (s *Service) buildByMachine(ctx context.Context, workspaceID, machineID, buildID string) (Build, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(""), `
		SELECT `+buildSelectCols+`
		FROM app_builds
		WHERE workspace_id = $1 AND id = $2 AND machine_id = $3`,
		scanBuild, workspaceID, buildID, machineID)
	if err != nil {
		return Build{}, dbOrAPI(err)
	}
	return item, nil
}

func (s *Service) finishBuildSucceeded(ctx context.Context, workspaceID string, build Build, in BuildResult, now time.Time) (Build, error) {
	digest := strings.ToLower(strings.TrimSpace(in.ImageDigest))
	if !imageDigestRe.MatchString(digest) {
		return s.failBuild(ctx, workspaceID, build, "pushing", "artifact_digest_missing",
			"构建成功回报缺少有效镜像 digest，不能生成可部署版本", now)
	}
	commit := build.CommitSHA
	if in.CommitSHA != "" {
		candidate := strings.ToLower(strings.TrimSpace(in.CommitSHA))
		if !gitCommitSHA.MatchString(candidate) {
			return s.failBuild(ctx, workspaceID, build, "resolving", "commit_invalid", "Commit 格式无效", now)
		}
		if !commitMatchesPinned(commit, candidate) {
			return s.failBuild(ctx, workspaceID, build, "resolving", "commit_mismatch", "回报 Commit 与已固定 Commit 不一致", now)
		}
		commit = candidate
	}
	if build.Kind == "build" && commit == "" {
		return s.failBuild(ctx, workspaceID, build, "resolving", "commit_missing", "源码构建缺少固定 Commit，不能生成版本", now)
	}
	imageRef, err := s.versionImageRef(build, digest)
	if err != nil {
		return s.failBuild(ctx, workspaceID, build, "pushing", "image_ref_invalid", err.Error(), now)
	}
	architecture := strings.TrimSpace(in.Architecture)
	osName := strings.TrimSpace(in.OS)
	if architecture != "" && !validArchitecture(architecture) {
		return s.failBuild(ctx, workspaceID, build, "inspecting", "architecture_invalid", "架构标识无效", now)
	}
	commitMessage := strings.TrimSpace(in.CommitMessage)
	if len(commitMessage) > 500 {
		commitMessage = commitMessage[:500]
	}
	commitAuthor := strings.TrimSpace(in.CommitAuthor)
	if len(commitAuthor) > 200 {
		commitAuthor = commitAuthor[:200]
	}
	var commitAt any
	if in.CommitAt != nil {
		commitAt = in.CommitAt.UTC()
	}
	params, _ := json.Marshal(build.Params)
	source := "git"
	if build.Kind == "image" {
		source = "image"
	}
	versionID, err := runTxValue(ctx, s, func(tx pgx.Tx) (string, error) {
		vID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO app_versions (workspace_id, app_id, source, commit_sha, commit_message, commit_author, commit_at,
			                          image_digest, image_ref, architecture, os, build_id, build_params, created_by)
			VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
			ON CONFLICT (workspace_id, app_id, image_digest, coalesce(commit_sha, '')) DO NOTHING
			RETURNING id::text`,
			workspaceID, build.AppID, source, commit, commitMessage, commitAuthor, commitAt,
			digest, imageRef, architecture, osName, build.ID, params, build.CreatedBy)
		if sqlkit.IsNotFound(err) {
			if vID, err = sqlkit.QueryScalar[string](ctx, tx, `
				SELECT id::text FROM app_versions
				WHERE workspace_id = $1 AND app_id = $2 AND image_digest = $3
				  AND coalesce(commit_sha, '') = coalesce(NULLIF($4,''), '')`,
				workspaceID, build.AppID, digest, commit); err != nil {
				return "", errUnavailable("")
			}
		} else if err != nil {
			return "", errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE app_builds
			SET state = 'succeeded', stage = 'succeeded', commit_sha = NULLIF($3,''),
			    commit_message = $4, commit_author = $5, commit_at = $6,
			    commit_pinned_at = coalesce(commit_pinned_at, $7),
			    image_digest = $8, image_ref = $9, architecture = $10, os = $11,
			    app_version_id = $12, lease_expires_at = NULL, finished_at = $7, updated_at = $7,
			    version = version + 1
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, build.ID, commit, commitMessage, commitAuthor, commitAt, now,
			digest, imageRef, architecture, osName, vID); err != nil {
			return "", errUnavailable("")
		}
		return vID, nil
	})
	if err != nil {
		return Build{}, err
	}
	if in.Message != "" {
		_ = s.appendBuildLog(ctx, build.ID, "info", "succeeded", in.Message)
	}
	_ = s.appendBuildLog(ctx, build.ID, "info", "succeeded", "build_succeeded")
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppVersionCreated,
		Subject:     v1.Subject{AppID: build.AppID, AppVersionID: versionID, BuildID: build.ID},
		Causality:   v1.Causality{TraceID: build.ID, CorrelationID: build.ID},
		Payload: mustPayload(v1.AppVersionCreatedPayload{
			Source: build.Kind, CommitSHA: commit, ImageDigest: digest,
			ImageRef: imageRef, Architecture: architecture, OS: osName, BuildID: build.ID,
		}),
	})
	s.emitBuildFinished(ctx, workspaceID, build.ID, "succeeded", "succeeded", versionID, "", "")
	finished, err := s.GetBuild(ctx, workspaceID, build.AppID, build.ID, 100)
	if err != nil {
		return Build{}, err
	}
	s.advanceDeployForBuild(ctx, workspaceID, finished, in.MergeHeads)
	return finished, nil
}

func (s *Service) finishBuildConflict(ctx context.Context, workspaceID string, build Build, in BuildResult, now time.Time) (Build, error) {
	if in.Conflict == nil || strings.TrimSpace(in.Conflict.Branch) == "" {
		return s.failBuild(ctx, workspaceID, build, "merging", "merge_conflict",
			firstNonEmptyStr(in.Message, "集成合并存在冲突"), now)
	}
	conflictRaw, err := json.Marshal(in.Conflict)
	if err != nil {
		return Build{}, errInvalid("conflict", "invalid")
	}
	failure := in.Error
	if failure == nil {
		failure = &BuildFailure{
			Stage: "merging", Code: "merge_conflict",
			Message: fmt.Sprintf("合并分支 %s 时发生冲突", in.Conflict.Branch),
		}
	}
	errRaw, _ := json.Marshal(failure)
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_builds
		SET state = 'conflict', stage = 'conflict', error = $3, conflict = $4,
		    lease_expires_at = NULL, finished_at = $5, updated_at = $5, version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, build.ID, errRaw, conflictRaw, now); err != nil {
		return Build{}, errUnavailable("")
	}
	_ = s.appendBuildLog(ctx, build.ID, "warn", "merging", failure.Message)
	s.emitBuildFinished(ctx, workspaceID, build.ID, "conflict", "conflict", "", "merge_conflict", failure.Message)
	finished, err := s.GetBuild(ctx, workspaceID, build.AppID, build.ID, 100)
	if err != nil {
		return Build{}, err
	}
	s.advanceDeployForBuild(ctx, workspaceID, finished, in.Conflict.MergeHeads)
	return finished, nil
}

func (s *Service) versionImageRef(build Build, digest string) (string, error) {
	repository := ""
	if build.Kind == "build" && build.Params.Git != nil {
		repository = build.Params.Git.ImageRepository
	}
	if build.Kind == "image" && build.Params.Image != nil {
		repository = stripImageTagOrDigest(build.Params.Image.Reference)
	}
	repository = strings.TrimSpace(repository)
	if repository == "" || strings.ContainsAny(repository, "@ \t\r\n\x00") {
		return "", fmt.Errorf("镜像仓库地址无效")
	}
	return repository + "@" + digest, nil
}

func (s *Service) failBuild(ctx context.Context, workspaceID string, build Build, stage, code, message string, now time.Time) (Build, error) {
	return s.finishBuildTerminal(ctx, workspaceID, build, BuildResult{
		State: "failed", Stage: stage,
		Error: &BuildFailure{Stage: stage, Code: code, Message: message},
	}, now)
}

func (s *Service) finishBuildTerminal(ctx context.Context, workspaceID string, build Build, in BuildResult, now time.Time) (Build, error) {
	stage := strings.TrimSpace(in.Stage)
	if stage == "" {
		stage = build.Stage
	}
	if !validBuildStage(stage) {
		stage = "failed"
	}
	failure := in.Error
	if failure == nil && in.State != "succeeded" {
		failure = &BuildFailure{Stage: stage, Code: "build_failed", Message: strings.TrimSpace(in.Message)}
	}
	if failure != nil {
		if failure.Stage == "" {
			failure.Stage = stage
		}
		if len(failure.Message) > 2000 {
			failure.Message = failure.Message[:2000]
		}
	}
	raw := sqlkit.MarshalJSONOr(failure, []byte(`{"code":"build_failed"}`))
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_builds
		SET state = $3, stage = $4, error = $5, lease_expires_at = NULL,
		    finished_at = $6, updated_at = $6, version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, build.ID, in.State, stage, raw, now); err != nil {
		return Build{}, errUnavailable("")
	}
	if in.Message != "" {
		_ = s.appendBuildLog(ctx, build.ID, "error", stage, in.Message)
	}
	code, message := "", ""
	if failure != nil {
		code, message = failure.Code, failure.Message
	}
	s.emitBuildFinished(ctx, workspaceID, build.ID, in.State, stage, "", code, message)
	finished, err := s.GetBuild(ctx, workspaceID, build.AppID, build.ID, 100)
	if err != nil {
		return Build{}, err
	}
	s.advanceDeployForBuild(ctx, workspaceID, finished, in.MergeHeads)
	return finished, nil
}
