package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
)

// Deploy represents a unified build-and-deploy request targeting an app environment.
type Deploy struct {
	ID                  string                       `json:"id"`
	AppID               string                       `json:"app_id"`
	EnvironmentID       string                       `json:"environment_id"`
	Mode                string                       `json:"mode"`
	State               string                       `json:"state"`
	Ref                 string                       `json:"ref,omitempty"`
	CommitSHA           string                       `json:"commit_sha,omitempty"`
	CommitMessage       string                       `json:"commit_message,omitempty"`
	CommitAuthor        string                       `json:"commit_author,omitempty"`
	CommitAt            *time.Time                   `json:"commit_at,omitempty"`
	TrunkBranch         string                       `json:"trunk_branch,omitempty"`
	TrunkSHA            string                       `json:"trunk_sha,omitempty"`
	MergeBranches       []string                     `json:"merge_branches,omitempty"`
	MergeHeads          map[string]string            `json:"merge_heads,omitempty"`
	ImageRef            string                       `json:"image_ref,omitempty"`
	Platform            string                       `json:"platform,omitempty"`
	Conflict            *MergeConflict               `json:"conflict,omitempty"`
	ConflictResolutions map[string]map[string]string `json:"-"`
	ResolvedBranches    []string                     `json:"resolved_branches,omitempty"`
	BuildID             string                       `json:"build_id,omitempty"`
	BuildStage          string                       `json:"build_stage,omitempty"`
	AppVersionID        string                       `json:"app_version_id,omitempty"`
	ReleaseID           string                       `json:"release_id,omitempty"`
	Error               *BuildFailure                `json:"error,omitempty"`
	ActorKind           string                       `json:"actor_kind"`
	ActorID             string                       `json:"actor_id"`
	AgentRunID          string                       `json:"agent_run_id,omitempty"`
	TraceID             string                       `json:"trace_id,omitempty"`
	CreatedAt           time.Time                    `json:"created_at"`
	UpdatedAt           time.Time                    `json:"updated_at"`
	FinishedAt          *time.Time                   `json:"finished_at,omitempty"`
}

// CreateDeployInput starts a unified deploy (trunk, ref, integration, or image tag).
type CreateDeployInput struct {
	EnvironmentID string   `json:"environment_id"`
	Mode          string   `json:"mode"`
	Ref           string   `json:"ref"`
	Commit        string   `json:"commit"`
	MergeBranches []string `json:"merge_branches"`
	ImageTag      string   `json:"image_tag"`
	ImageRef      string   `json:"image_ref"`
	Platform      string   `json:"platform"`
}

// ResolveConflictInput submits resolved file contents for the currently conflicting branch.
type ResolveConflictInput struct {
	Branch string            `json:"branch"`
	Files  map[string]string `json:"files"`
}

// CreateDeploy queues a build according to the deploy mode and creates a tracked app_deploy record.
func (s *Service) CreateDeploy(ctx context.Context, workspaceID, appID, actorKind, actorID, agentRunID, actorUserID string,
	in CreateDeployInput, meta RequestMeta) (Deploy, error) {
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return Deploy{}, err
	}
	envID := strings.TrimSpace(in.EnvironmentID)
	if _, err := uuid.Parse(envID); err != nil {
		return Deploy{}, errInvalid("environment_id", "invalid_uuid")
	}
	if err := s.requireEnvironment(ctx, workspaceID, envID); err != nil {
		return Deploy{}, err
	}
	if actorKind == "" {
		actorKind = "user"
	}

	mode := strings.TrimSpace(in.Mode)
	if item.Source == "image" {
		if mode == "" {
			mode = "image"
		}
		if mode != "image" {
			return Deploy{}, errInvalid("mode", "image_app_requires_image_mode")
		}
	} else {
		if mode == "" {
			mode = "trunk"
		}
		if mode != "trunk" && mode != "ref" && mode != "integration" {
			return Deploy{}, errInvalid("mode", "must_be_trunk_ref_or_integration")
		}
	}

	deployID := s.newID()
	var (
		params        BuildParams
		commitSHA     string
		ref           string
		trunkBranch   string
		mergeBranches []string
		imageRef      string
		platform      string
	)

	switch mode {
	case "trunk":
		trunkBranch = firstNonEmptyStr(item.TrunkBranch, item.Git.Branch, "main")
		ref = trunkBranch
		git := *item.Git
		git.Branch = trunkBranch
		git.Commit = ""
		if err := validateGitSource(&git); err != nil {
			return Deploy{}, err
		}
		params = BuildParams{Kind: "build", Git: &git}

	case "ref":
		branch := strings.TrimSpace(in.Ref)
		commit := strings.ToLower(strings.TrimSpace(in.Commit))
		if branch == "" && commit == "" {
			return Deploy{}, errInvalid("ref", "branch_or_commit_required")
		}
		git := *item.Git
		git.Branch = branch
		git.Commit = commit
		if err := validateGitSource(&git); err != nil {
			return Deploy{}, err
		}
		ref = branch
		commitSHA = commit
		params = BuildParams{Kind: "build", Git: &git}

	case "integration":
		trunkBranch = firstNonEmptyStr(item.TrunkBranch, item.Git.Branch, "main")
		mergeBranches = normalizeBranchList(in.MergeBranches, trunkBranch)
		if len(mergeBranches) == 0 {
			return Deploy{}, errInvalid("merge_branches", "at_least_one_branch_required")
		}
		git := *item.Git
		git.Branch = trunkBranch
		git.Commit = ""
		git.ImageTag = "int-" + strings.ReplaceAll(deployID, "-", "")[:8]
		if err := validateGitSource(&git); err != nil {
			return Deploy{}, err
		}
		ref = trunkBranch
		params = BuildParams{
			Kind: "build",
			Git:  &git,
			Integration: &IntegrationSpec{
				TrunkBranch:   trunkBranch,
				MergeBranches: mergeBranches,
			},
		}

	case "image":
		if item.Image == nil {
			return Deploy{}, errUnavailable("app_source_missing")
		}
		img := *item.Image
		if refInput := strings.TrimSpace(in.ImageRef); refInput != "" {
			img.Reference = refInput
		} else if tag := strings.TrimSpace(in.ImageTag); tag != "" {
			repo := stripImageTagOrDigest(img.Reference)
			img.Reference = repo + ":" + tag
		}
		if platform := strings.TrimSpace(in.Platform); platform != "" {
			img.Platform = platform
		}
		if err := validateImageSource(&img); err != nil {
			return Deploy{}, err
		}
		imageRef = img.Reference
		platform = img.Platform
		params = BuildParams{Kind: "image", Image: &img}
	}

	// Resolve build target before starting the deploy transaction so we never acquire nested pool connections.
	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Deploy{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Deploy{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	buildID, err := s.queueBuildTx(ctx, tx, workspaceID, appID, actorUserID, machineID, params, commitSHA)
	if err != nil {
		return Deploy{}, err
	}

	now := s.now()
	if mergeBranches == nil {
		mergeBranches = []string{}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO app_deploys (
			id, workspace_id, app_id, environment_id, mode, state, ref, commit_sha,
			trunk_branch, merge_branches, image_ref, platform, build_id,
			actor_kind, actor_id, agent_run_id, trace_id, created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,'building',$6,$7,
			$8,$9,$10,$11,$12,
			$13,$14,NULLIF($15,'')::uuid,$16,$17,$17
		)`,
		deployID, workspaceID, appID, envID, mode, ref, commitSHA,
		trunkBranch, mergeBranches, imageRef, platform, buildID,
		actorKind, actorID, agentRunID, traceOr(meta.TraceID, meta.RequestID), now); err != nil {
		return Deploy{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Deploy{}, errUnavailable("")
	}

	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "app.deploy.created", TargetKind: "app_deploy", TargetID: deployID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"app_id": appID, "environment_id": envID, "mode": mode, "build_id": buildID,
		},
	})
	return s.GetDeploy(ctx, workspaceID, appID, deployID)
}

func (s *Service) queueBuildTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, actorUserID, machineID string,
	params BuildParams, commitSHA string) (string, error) {
	buildID := s.newID()
	if params.Kind == "build" && params.Git != nil && params.Git.ImageTag == "" {
		if params.Integration != nil {
			params.Git.ImageTag = "int-" + strings.ReplaceAll(buildID, "-", "")[:8]
		} else if commitSHA != "" {
			params.Git.ImageTag = "sha-" + shortSHA(commitSHA)
		} else {
			params.Git.ImageTag = "build-" + strings.ReplaceAll(buildID, "-", "")[:8]
		}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return "", errInvalid("build", "invalid")
	}
	now := s.now()
	var pinnedAt any
	if commitSHA != "" {
		pinnedAt = now
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO app_builds (id, workspace_id, app_id, kind, state, stage, params,
		                        commit_sha, commit_pinned_at, machine_id,
		                        created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'queued','queued',$5,NULLIF($6,''),$7,NULLIF($8,'')::uuid,$9,$10,$10)`,
		buildID, workspaceID, appID, params.Kind, raw, commitSHA, pinnedAt, machineID, actorUserID, now); err != nil {
		return "", errUnavailable("")
	}
	return buildID, nil
}

const (
	binaryConflictKeepOurs   = "__podgents_binary__:ours"
	binaryConflictKeepTheirs = "__podgents_binary__:theirs"
)

// ResolveDeployConflict stores user-resolved file contents for the conflicting branch and resumes the build.
func (s *Service) ResolveDeployConflict(ctx context.Context, workspaceID, appID, deployID, actorUserID string,
	in ResolveConflictInput, meta RequestMeta) (Deploy, error) {
	if _, err := uuid.Parse(deployID); err != nil {
		return Deploy{}, errNotFound("")
	}
	if len(in.Files) == 0 {
		return Deploy{}, errInvalid("files", "resolutions_required")
	}
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return Deploy{}, err
	}
	if item.Git == nil {
		return Deploy{}, errUnavailable("app_source_missing")
	}
	// Resolve build target before taking the row lock so we never borrow nested pool connections inside the transaction.
	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Deploy{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Deploy{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		state, trunkBranch, trunkSHA          string
		mergeBranches                         []string
		headsRaw, conflictRaw, resolutionsRaw []byte
	)
	err = tx.QueryRow(ctx, `
		SELECT state, trunk_branch, trunk_sha, merge_branches, merge_heads, conflict, conflict_resolutions
		FROM app_deploys
		WHERE workspace_id = $1 AND app_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, appID, deployID).Scan(
		&state, &trunkBranch, &trunkSHA, &mergeBranches, &headsRaw, &conflictRaw, &resolutionsRaw,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Deploy{}, errNotFound("")
	}
	if err != nil {
		return Deploy{}, errUnavailable("")
	}
	var conflict *MergeConflict
	if len(conflictRaw) > 0 {
		var parsed MergeConflict
		if json.Unmarshal(conflictRaw, &parsed) == nil {
			conflict = &parsed
		}
	}
	if state != "conflict" || conflict == nil {
		return Deploy{}, errConflict("deploy_not_in_conflict")
	}
	branch := strings.TrimSpace(in.Branch)
	if branch == "" {
		branch = conflict.Branch
	}
	if branch != conflict.Branch {
		return Deploy{}, errInvalid("branch", "conflict_branch_mismatch")
	}
	for _, cf := range conflict.Files {
		content, ok := in.Files[cf.Path]
		if !ok {
			return Deploy{}, errInvalid("files", "missing_resolution_for_"+cf.Path)
		}
		if cf.Binary {
			if content != binaryConflictKeepOurs && content != binaryConflictKeepTheirs {
				return Deploy{}, errInvalid("files", "binary_conflict_requires_side_selection")
			}
			continue
		}
		if hasConflictMarkers(content) {
			return Deploy{}, errInvalid("files", "conflict_markers_remaining")
		}
	}

	existingResolutions := map[string]map[string]string{}
	if len(resolutionsRaw) > 0 {
		_ = json.Unmarshal(resolutionsRaw, &existingResolutions)
	}
	resolutions := cloneNestedStringMap(existingResolutions)
	if resolutions[branch] == nil {
		resolutions[branch] = map[string]string{}
	}
	for path, content := range in.Files {
		resolutions[branch][path] = content
	}

	git := *item.Git
	git.Branch = firstNonEmptyStr(trunkBranch, item.TrunkBranch, item.Git.Branch, "main")
	git.Commit = ""
	git.ImageTag = "int-" + strings.ReplaceAll(deployID, "-", "")[:8]

	existingHeads := map[string]string{}
	if len(headsRaw) > 0 {
		_ = json.Unmarshal(headsRaw, &existingHeads)
	}
	resolvedTrunkSHA := firstNonEmptyStr(trunkSHA, conflict.TrunkSHA)
	mergeHeads := mergeStringMaps(existingHeads, conflict.MergeHeads)
	params := BuildParams{
		Kind: "build",
		Git:  &git,
		Integration: &IntegrationSpec{
			TrunkBranch:         git.Branch,
			TrunkSHA:            resolvedTrunkSHA,
			MergeBranches:       mergeBranches,
			MergeHeads:          mergeHeads,
			ConflictResolutions: resolutions,
		},
	}

	buildID, err := s.queueBuildTx(ctx, tx, workspaceID, appID, actorUserID, machineID, params, "")
	if err != nil {
		return Deploy{}, err
	}

	resRaw, _ := json.Marshal(resolutions)
	newHeadsRaw, _ := json.Marshal(mergeHeads)
	now := s.now()
	tag, err := tx.Exec(ctx, `
		UPDATE app_deploys
		SET state = 'building', build_id = $3, conflict = NULL, error = NULL,
		    trunk_sha = $4, merge_heads = $5, conflict_resolutions = $6,
		    finished_at = NULL, updated_at = $7
		WHERE workspace_id = $1 AND id = $2 AND state = 'conflict'`,
		workspaceID, deployID, buildID, resolvedTrunkSHA, newHeadsRaw, resRaw, now)
	if err != nil {
		return Deploy{}, errUnavailable("")
	}
	if tag.RowsAffected() == 0 {
		return Deploy{}, errConflict("deploy_not_in_conflict")
	}
	if err := tx.Commit(ctx); err != nil {
		return Deploy{}, errUnavailable("")
	}

	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.deploy.conflict_resolved", TargetKind: "app_deploy", TargetID: deployID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"branch": branch, "file_count": len(in.Files), "build_id": buildID},
	})
	return s.GetDeploy(ctx, workspaceID, appID, deployID)
}

// CancelDeploy aborts a building or conflicted deploy, or closes a deploy whose release already ended.
func (s *Service) CancelDeploy(ctx context.Context, workspaceID, appID, deployID, actorUserID string,
	meta RequestMeta) (Deploy, error) {
	deploy, err := s.GetDeploy(ctx, workspaceID, appID, deployID)
	if err != nil {
		return Deploy{}, err
	}
	// A deploy is written to "deploying" before the release starts and keeps that state until the
	// release returns, so an interrupted process leaves a row that retry and cancel both reject.
	// Once the release ended nothing can advance it any more: close it with the release outcome.
	if deploy.State == "deploying" {
		closed, err := s.finalizeDeploysFromReleases(ctx, s.now(), deployID, time.Time{})
		if err != nil {
			s.opts.Logger.Error("close_deploy_failed", "error", err, "deploy_id", deployID)
			return Deploy{}, errUnavailable("")
		}
		if closed == 0 {
			return Deploy{}, errConflict("deploy_not_cancellable")
		}
		_ = audit.Write(ctx, s.pool, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
			Action: "app.deploy.closed", TargetKind: "app_deploy", TargetID: deployID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		})
		return s.GetDeploy(ctx, workspaceID, appID, deployID)
	}
	if deploy.State != "building" && deploy.State != "conflict" {
		return Deploy{}, errConflict("deploy_not_cancellable")
	}
	now := s.now()
	var buildID string
	err = s.pool.QueryRow(ctx, `
		UPDATE app_deploys
		SET state = 'cancelled', finished_at = $3, updated_at = $3
		WHERE workspace_id = $1 AND id = $2 AND state IN ('building', 'conflict')
		RETURNING coalesce(build_id::text, '')`,
		workspaceID, deployID, now).Scan(&buildID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Deploy{}, errConflict("deploy_not_cancellable")
	}
	if err != nil {
		return Deploy{}, errUnavailable("")
	}
	if buildID != "" {
		_, _ = s.pool.Exec(ctx, `
			UPDATE app_builds
			SET state = 'cancelled', stage = 'cancelled', lease_expires_at = NULL,
			    finished_at = coalesce(finished_at, $3), updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND id = $2 AND state IN ('queued', 'running', 'conflict')`,
			workspaceID, buildID, now)
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.deploy.cancelled", TargetKind: "app_deploy", TargetID: deployID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	})
	return s.GetDeploy(ctx, workspaceID, appID, deployID)
}

// RecoverInterruptedDeploys closes deploys left in "deploying" by a control plane that stopped before
// this one started.
//
// The release stage owns the outcome and the deploy row is only written after the release returns, so
// an interrupted process leaves the row open with nothing left to drive it. Call it at startup after
// in-flight releases are finalized: a deploy whose release ended takes the release outcome, and the
// rest are marked failed because no deploy step survives a restart. Rows created after startedAt
// belong to a deploy this process is running and keep their state.
func (s *Service) RecoverInterruptedDeploys(ctx context.Context, startedAt time.Time) {
	now := s.now()
	closed, err := s.finalizeDeploysFromReleases(ctx, now, "", startedAt)
	if err != nil {
		s.opts.Logger.Error("recover_interrupted_deploys_failed", "error", err)
		return
	}
	failed, err := s.failDeploysWithoutRelease(ctx, now, startedAt)
	if err != nil {
		s.opts.Logger.Error("recover_interrupted_deploys_failed", "error", err)
		return
	}
	if closed > 0 || failed > 0 {
		s.opts.Logger.Info("recover_interrupted_deploys", "closed", closed, "failed", failed)
	}
}

// finalizeDeploysFromReleases gives deploy rows the outcome of their release; an empty deployID
// covers every row and a zero createdBefore drops the age bound. The link is read from either side
// because only the shorter of the two writes happens before a release returns.
func (s *Service) finalizeDeploysFromReleases(ctx context.Context, now time.Time, deployID string, createdBefore time.Time) (int64, error) {
	args := []any{now}
	filters := ""
	if deployID != "" {
		args = append(args, deployID)
		filters += fmt.Sprintf(" AND d.id = $%d", len(args))
	}
	if !createdBefore.IsZero() {
		args = append(args, createdBefore)
		filters += fmt.Sprintf(" AND d.created_at < $%d", len(args))
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE app_deploys d
		SET release_id = r.id, state = r.state,
		    error = CASE WHEN r.state = 'succeeded' THEN NULL
		                 ELSE jsonb_build_object('stage', 'deploying', 'code', 'release_interrupted',
		                                         'message', '部署在发布执行期间中断，结果以发布记录为准')
		            END,
		    finished_at = coalesce(r.finished_at, $1), updated_at = $1
		FROM releases r
		WHERE (d.release_id = r.id OR r.deploy_id = d.id) AND d.state = 'deploying'
		  AND r.state IN ('succeeded', 'partial', 'failed')`+filters, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// failDeploysWithoutRelease closes deploys whose release never reached a final state, which only an
// interrupted process could still have advanced.
func (s *Service) failDeploysWithoutRelease(ctx context.Context, now time.Time, createdBefore time.Time) (int64, error) {
	args := []any{now}
	bound := ""
	if !createdBefore.IsZero() {
		args = append(args, createdBefore)
		bound = fmt.Sprintf(" AND d.created_at < $%d", len(args))
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE app_deploys d
		SET state = 'failed',
		    error = jsonb_build_object('stage', 'deploying', 'code', 'deploy_interrupted',
		                               'message', '部署在发布执行期间中断，未产生发布结果'),
		    finished_at = $1, updated_at = $1
		WHERE d.state = 'deploying'`+bound+`
		  AND NOT EXISTS (
		      SELECT 1 FROM releases r
		      WHERE (r.id = d.release_id OR r.deploy_id = d.id)
		        AND r.state IN ('succeeded', 'partial', 'failed')
		  )`, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// RetryDeploy creates a new deploy attempt using the same parameters (and pinned integration heads if any).
func (s *Service) RetryDeploy(ctx context.Context, workspaceID, appID, deployID, actorUserID string,
	meta RequestMeta) (Deploy, error) {
	prev, err := s.GetDeploy(ctx, workspaceID, appID, deployID)
	if err != nil {
		return Deploy{}, err
	}
	if prev.State != "failed" && prev.State != "cancelled" && prev.State != "partial" {
		return Deploy{}, errConflict("deploy_not_retryable")
	}
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return Deploy{}, err
	}
	newID := s.newID()
	var params BuildParams
	commitSHA := prev.CommitSHA
	var platform string
	if prev.Mode == "image" {
		if item.Image == nil {
			return Deploy{}, errUnavailable("app_source_missing")
		}
		img := *item.Image
		if prev.ImageRef != "" {
			img.Reference = prev.ImageRef
		}
		if prev.Platform != "" {
			img.Platform = prev.Platform
		}
		platform = img.Platform
		params = BuildParams{Kind: "image", Image: &img}
	} else {
		if item.Git == nil {
			return Deploy{}, errUnavailable("app_source_missing")
		}
		git := *item.Git
		if prev.Mode == "integration" {
			git.Branch = firstNonEmptyStr(prev.TrunkBranch, item.TrunkBranch, item.Git.Branch, "main")
			git.Commit = ""
			git.ImageTag = "int-" + strings.ReplaceAll(newID, "-", "")[:8]
			commitSHA = ""
			params = BuildParams{
				Kind: "build",
				Git:  &git,
				Integration: &IntegrationSpec{
					TrunkBranch:         git.Branch,
					TrunkSHA:            prev.TrunkSHA,
					MergeBranches:       prev.MergeBranches,
					MergeHeads:          prev.MergeHeads,
					ConflictResolutions: prev.ConflictResolutions,
				},
			}
		} else {
			git.Branch = firstNonEmptyStr(prev.Ref, item.TrunkBranch, item.Git.Branch)
			git.Commit = prev.CommitSHA
			params = BuildParams{Kind: "build", Git: &git}
		}
	}

	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Deploy{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Deploy{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	buildID, err := s.queueBuildTx(ctx, tx, workspaceID, appID, actorUserID, machineID, params, commitSHA)
	if err != nil {
		return Deploy{}, err
	}
	now := s.now()
	headsRaw, _ := json.Marshal(prev.MergeHeads)
	resRaw, _ := json.Marshal(prev.ConflictResolutions)
	branches := prev.MergeBranches
	if branches == nil {
		branches = []string{}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO app_deploys (
			id, workspace_id, app_id, environment_id, mode, state, ref, commit_sha,
			trunk_branch, trunk_sha, merge_branches, merge_heads, image_ref, platform,
			conflict_resolutions, build_id, actor_kind, actor_id, trace_id, created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,'building',$6,$7,
			$8,$9,$10,$11,$12,$13,
			$14,$15,'user',$16,$17,$18,$18
		)`,
		newID, workspaceID, appID, prev.EnvironmentID, prev.Mode, prev.Ref, commitSHA,
		prev.TrunkBranch, prev.TrunkSHA, branches, headsRaw, prev.ImageRef, platform,
		resRaw, buildID, actorUserID, traceOr(meta.TraceID, meta.RequestID), now); err != nil {
		return Deploy{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Deploy{}, errUnavailable("")
	}
	return s.GetDeploy(ctx, workspaceID, appID, newID)
}

// advanceDeployForBuild updates any app_deploy tracking this build and triggers release execution on success.
func (s *Service) advanceDeployForBuild(ctx context.Context, workspaceID string, build Build, mergeHeads map[string]string) {
	var deployID, envID, actorKind, actorID, agentRunID, traceID string
	var existingHeadsRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, environment_id::text, actor_kind, actor_id::text,
		       coalesce(agent_run_id::text, ''), trace_id, merge_heads
		FROM app_deploys
		WHERE workspace_id = $1 AND build_id = $2`,
		workspaceID, build.ID).Scan(&deployID, &envID, &actorKind, &actorID, &agentRunID, &traceID, &existingHeadsRaw)
	if err != nil {
		return
	}

	existingHeads := map[string]string{}
	_ = json.Unmarshal(existingHeadsRaw, &existingHeads)
	mergedHeads := mergeStringMaps(existingHeads, mergeHeads)
	headsRaw, _ := json.Marshal(mergedHeads)
	now := s.now()

	switch build.State {
	case "conflict":
		conflictRaw, _ := json.Marshal(build.Conflict)
		errRaw, _ := json.Marshal(build.Error)
		trunkSHA := ""
		if build.Conflict != nil {
			trunkSHA = build.Conflict.TrunkSHA
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE app_deploys
			SET state = 'conflict', conflict = $3, error = $4,
			    trunk_sha = CASE WHEN $5 <> '' THEN $5 ELSE trunk_sha END,
			    merge_heads = $6, updated_at = $7
			WHERE workspace_id = $1 AND id = $2 AND state = 'building'`,
			workspaceID, deployID, conflictRaw, errRaw, trunkSHA, headsRaw, now)
		return

	case "failed", "unknown", "cancelled":
		state := "failed"
		if build.State == "cancelled" {
			state = "cancelled"
		}
		errRaw, _ := json.Marshal(build.Error)
		_, _ = s.pool.Exec(ctx, `
			UPDATE app_deploys
			SET state = $3, error = $4, merge_heads = $5, finished_at = $6, updated_at = $6
			WHERE workspace_id = $1 AND id = $2 AND state = 'building'`,
			workspaceID, deployID, state, errRaw, headsRaw, now)
		return

	case "succeeded":
		tag, updateErr := s.pool.Exec(ctx, `
			UPDATE app_deploys
			SET state = 'deploying', commit_sha = coalesce(NULLIF($3,''), commit_sha),
			    commit_message = CASE WHEN $4 <> '' THEN $4 ELSE commit_message END,
			    commit_author = CASE WHEN $5 <> '' THEN $5 ELSE commit_author END,
			    commit_at = coalesce($6, commit_at),
			    app_version_id = NULLIF($7,'')::uuid, merge_heads = $8, updated_at = $9
			WHERE workspace_id = $1 AND id = $2 AND state = 'building'`,
			workspaceID, deployID, build.CommitSHA, build.CommitMessage, build.CommitAuthor,
			build.CommitAt, build.AppVersionID, headsRaw, now)
		if updateErr != nil || tag.RowsAffected() == 0 {
			return
		}

		if s.deployRelease == nil {
			return
		}
		req := DeployReleaseRequest{
			WorkspaceID:   workspaceID,
			AppID:         build.AppID,
			EnvironmentID: envID,
			DeployID:      deployID,
			AppVersionID:  build.AppVersionID,
			ActorKind:     actorKind,
			ActorID:       actorID,
			ActorRunID:    agentRunID,
			Meta:          RequestMeta{TraceID: traceID},
		}
		runDeploy := func(runCtx context.Context) {
			outcome, relErr := s.deployRelease(runCtx, req)
			doneAt := s.now()
			if relErr != nil {
				failure := &BuildFailure{Stage: "deploying", Code: "release_failed", Message: relErr.Error()}
				if outcome.Error != nil {
					failure = outcome.Error
				}
				errRaw, _ := json.Marshal(failure)
				_, _ = s.pool.Exec(runCtx, `
					UPDATE app_deploys
					SET state = 'failed', release_id = NULLIF($3,'')::uuid, error = $4,
					    finished_at = $5, updated_at = $5
					WHERE workspace_id = $1 AND id = $2`,
					workspaceID, deployID, outcome.ReleaseID, errRaw, doneAt)
				return
			}
			finalState := outcome.State
			switch finalState {
			case "succeeded", "partial", "failed":
			default:
				finalState = "succeeded"
			}
			var errRaw []byte
			if outcome.Error != nil {
				errRaw, _ = json.Marshal(outcome.Error)
			}
			_, _ = s.pool.Exec(runCtx, `
				UPDATE app_deploys
				SET state = $3, release_id = NULLIF($4,'')::uuid, error = $5,
				    finished_at = $6, updated_at = $6
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, deployID, finalState, outcome.ReleaseID, errRaw, doneAt)
		}
		if s.syncDeploy {
			runDeploy(context.WithoutCancel(ctx))
		} else {
			go runDeploy(context.WithoutCancel(ctx))
		}
	}
}

// GetDeploy returns a single deploy with build stage and conflict metadata.
func (s *Service) GetDeploy(ctx context.Context, workspaceID, appID, deployID string) (Deploy, error) {
	if _, err := uuid.Parse(deployID); err != nil {
		return Deploy{}, errNotFound("")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT d.id::text, d.app_id::text, d.environment_id::text, d.mode, d.state,
		       d.ref, d.commit_sha, d.commit_message, d.commit_author, d.commit_at,
		       d.trunk_branch, d.trunk_sha, d.merge_branches, d.merge_heads, d.image_ref, d.platform,
		       d.conflict, d.conflict_resolutions,
		       coalesce(d.build_id::text, ''), coalesce(b.stage, ''),
		       coalesce(d.app_version_id::text, ''), coalesce(d.release_id::text, (
		           SELECT r.id::text FROM releases r WHERE r.deploy_id = d.id ORDER BY r.created_at DESC LIMIT 1
		       ), ''),
		       d.error, d.actor_kind, d.actor_id::text, coalesce(d.agent_run_id::text, ''),
		       d.trace_id, d.created_at, d.updated_at, d.finished_at
		FROM app_deploys d
		LEFT JOIN app_builds b ON b.id = d.build_id
		WHERE d.workspace_id = $1 AND d.app_id = $2 AND d.id = $3`,
		workspaceID, appID, deployID)
	if err != nil {
		return Deploy{}, errUnavailable("")
	}
	defer rows.Close()
	if !rows.Next() {
		return Deploy{}, errNotFound("")
	}
	return scanDeploy(rows)
}

// ListDeploys returns recent deploys for an app, optionally filtered by environment.
func (s *Service) ListDeploys(ctx context.Context, workspaceID, appID, environmentID string, limit int) ([]Deploy, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > listWindowMax {
		limit = listWindowMax
	}
	rows, err := s.pool.Query(ctx, `
		SELECT d.id::text, d.app_id::text, d.environment_id::text, d.mode, d.state,
		       d.ref, d.commit_sha, d.commit_message, d.commit_author, d.commit_at,
		       d.trunk_branch, d.trunk_sha, d.merge_branches, d.merge_heads, d.image_ref, d.platform,
		       d.conflict, d.conflict_resolutions,
		       coalesce(d.build_id::text, ''), coalesce(b.stage, ''),
		       coalesce(d.app_version_id::text, ''), coalesce(d.release_id::text, (
		           SELECT r.id::text FROM releases r WHERE r.deploy_id = d.id ORDER BY r.created_at DESC LIMIT 1
		       ), ''),
		       d.error, d.actor_kind, d.actor_id::text, coalesce(d.agent_run_id::text, ''),
		       d.trace_id, d.created_at, d.updated_at, d.finished_at
		FROM app_deploys d
		LEFT JOIN app_builds b ON b.id = d.build_id
		WHERE d.workspace_id = $1 AND d.app_id = $2
		  AND ($3 = '' OR d.environment_id = NULLIF($3,'')::uuid)
		ORDER BY d.created_at DESC, d.id DESC
		LIMIT $4`,
		workspaceID, appID, strings.TrimSpace(environmentID), limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Deploy, 0, limit)
	for rows.Next() {
		item, err := scanDeploy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanDeploy(row rowScanner) (Deploy, error) {
	var item Deploy
	var headsRaw, conflictRaw, resolutionsRaw, errRaw []byte
	if err := row.Scan(
		&item.ID, &item.AppID, &item.EnvironmentID, &item.Mode, &item.State,
		&item.Ref, &item.CommitSHA, &item.CommitMessage, &item.CommitAuthor, &item.CommitAt,
		&item.TrunkBranch, &item.TrunkSHA, &item.MergeBranches, &headsRaw, &item.ImageRef, &item.Platform,
		&conflictRaw, &resolutionsRaw,
		&item.BuildID, &item.BuildStage, &item.AppVersionID, &item.ReleaseID,
		&errRaw, &item.ActorKind, &item.ActorID, &item.AgentRunID,
		&item.TraceID, &item.CreatedAt, &item.UpdatedAt, &item.FinishedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Deploy{}, errNotFound("")
		}
		return Deploy{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.CommitAt != nil {
		utc := item.CommitAt.UTC()
		item.CommitAt = &utc
	}
	if item.FinishedAt != nil {
		utc := item.FinishedAt.UTC()
		item.FinishedAt = &utc
	}
	if len(headsRaw) > 0 {
		_ = json.Unmarshal(headsRaw, &item.MergeHeads)
	}
	if len(conflictRaw) > 0 {
		var conflict MergeConflict
		if err := json.Unmarshal(conflictRaw, &conflict); err == nil {
			item.Conflict = &conflict
		}
	}
	if len(resolutionsRaw) > 0 {
		var res map[string]map[string]string
		if err := json.Unmarshal(resolutionsRaw, &res); err == nil {
			item.ConflictResolutions = res
			for branch := range res {
				item.ResolvedBranches = append(item.ResolvedBranches, branch)
			}
		}
	}
	if len(errRaw) > 0 {
		var failure BuildFailure
		if err := json.Unmarshal(errRaw, &failure); err == nil {
			item.Error = &failure
		}
	}
	return item, nil
}

func normalizeBranchList(branches []string, trunk string) []string {
	out := make([]string, 0, len(branches))
	seen := map[string]bool{trunk: true}
	for _, raw := range branches {
		b := strings.TrimSpace(raw)
		if b == "" || seen[b] {
			continue
		}
		seen[b] = true
		out = append(out, b)
	}
	return out
}

func stripImageTagOrDigest(reference string) string {
	ref := strings.TrimSpace(reference)
	if at := strings.Index(ref, "@"); at >= 0 {
		return ref[:at]
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon]
	}
	return ref
}

func hasConflictMarkers(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "<<<<<<< ") || line == "=======" || strings.HasPrefix(line, ">>>>>>> ") {
			return true
		}
	}
	return false
}

func cloneNestedStringMap(in map[string]map[string]string) map[string]map[string]string {
	out := map[string]map[string]string{}
	for k, v := range in {
		inner := make(map[string]string, len(v))
		for fk, fv := range v {
			inner[fk] = fv
		}
		out[k] = inner
	}
	return out
}

func mergeStringMaps(base, overlay map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overlay {
		if strings.TrimSpace(v) != "" {
			out[k] = v
		}
	}
	return out
}
