package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

	deployID := s.newID()
	spec, err := buildDeploySpec(item, deployID, in)
	if err != nil {
		return Deploy{}, err
	}

	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Deploy{}, err
	}

	var buildID string
	if err := s.runTx(ctx, func(tx pgx.Tx) error {
		var err error
		buildID, err = s.queueBuildTx(ctx, tx, workspaceID, appID, actorUserID, machineID, spec.params, spec.commitSHA)
		if err != nil {
			return err
		}
		now := s.now()
		branches := nonNilSlice(spec.mergeBranches)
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
			deployID, workspaceID, appID, envID, spec.mode, spec.ref, spec.commitSHA,
			spec.trunkBranch, branches, spec.imageRef, spec.platform, buildID,
			actorKind, actorID, agentRunID, traceOr(meta.TraceID, meta.RequestID), now); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Deploy{}, err
	}

	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "app.deploy.created", TargetKind: "app_deploy", TargetID: deployID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"app_id": appID, "environment_id": envID, "mode": spec.mode, "build_id": buildID,
		},
	})
	return s.GetDeploy(ctx, workspaceID, appID, deployID)
}

type deploySpec struct {
	mode          string
	params        BuildParams
	commitSHA     string
	ref           string
	trunkBranch   string
	mergeBranches []string
	imageRef      string
	platform      string
}

func buildDeploySpec(item App, deployID string, in CreateDeployInput) (deploySpec, error) {
	mode := strings.TrimSpace(in.Mode)
	if item.Source == "image" {
		if mode == "" {
			mode = "image"
		}
		if mode != "image" {
			return deploySpec{}, errInvalid("mode", "image_app_requires_image_mode")
		}
	} else {
		if mode == "" {
			mode = "trunk"
		}
		if mode != "trunk" && mode != "ref" && mode != "integration" {
			return deploySpec{}, errInvalid("mode", "must_be_trunk_ref_or_integration")
		}
	}
	spec := deploySpec{mode: mode}
	switch mode {
	case "trunk":
		spec.trunkBranch = firstNonEmptyStr(item.TrunkBranch, item.Git.Branch, "main")
		spec.ref = spec.trunkBranch
		git := *item.Git
		git.Branch, git.Commit = spec.trunkBranch, ""
		if err := validateGitSource(&git); err != nil {
			return deploySpec{}, err
		}
		spec.params = BuildParams{Kind: "build", Git: &git}
	case "ref":
		branch := strings.TrimSpace(in.Ref)
		commit := strings.ToLower(strings.TrimSpace(in.Commit))
		if branch == "" && commit == "" {
			return deploySpec{}, errInvalid("ref", "branch_or_commit_required")
		}
		git := *item.Git
		git.Branch, git.Commit = branch, commit
		if err := validateGitSource(&git); err != nil {
			return deploySpec{}, err
		}
		spec.ref, spec.commitSHA = branch, commit
		spec.params = BuildParams{Kind: "build", Git: &git}
	case "integration":
		spec.trunkBranch = firstNonEmptyStr(item.TrunkBranch, item.Git.Branch, "main")
		spec.mergeBranches = normalizeBranchList(in.MergeBranches, spec.trunkBranch)
		if len(spec.mergeBranches) == 0 {
			return deploySpec{}, errInvalid("merge_branches", "at_least_one_branch_required")
		}
		git := *item.Git
		git.Branch, git.Commit = spec.trunkBranch, ""
		git.ImageTag = "int-" + strings.ReplaceAll(deployID, "-", "")[:8]
		if err := validateGitSource(&git); err != nil {
			return deploySpec{}, err
		}
		spec.ref = spec.trunkBranch
		spec.params = BuildParams{
			Kind: "build", Git: &git,
			Integration: &IntegrationSpec{TrunkBranch: spec.trunkBranch, MergeBranches: spec.mergeBranches},
		}
	case "image":
		if item.Image == nil {
			return deploySpec{}, errUnavailable("app_source_missing")
		}
		img := *item.Image
		if refInput := strings.TrimSpace(in.ImageRef); refInput != "" {
			img.Reference = refInput
		} else if tag := strings.TrimSpace(in.ImageTag); tag != "" {
			img.Reference = stripImageTagOrDigest(img.Reference) + ":" + tag
		}
		if platform := strings.TrimSpace(in.Platform); platform != "" {
			img.Platform = platform
		}
		if err := validateImageSource(&img); err != nil {
			return deploySpec{}, err
		}
		spec.imageRef, spec.platform = img.Reference, img.Platform
		spec.params = BuildParams{Kind: "image", Image: &img}
	}
	return spec, nil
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

// CancelDeploy aborts a building or conflicted deploy, or closes a deploy whose release already ended.
func (s *Service) CancelDeploy(ctx context.Context, workspaceID, appID, deployID, actorUserID string,
	meta RequestMeta) (Deploy, error) {
	deploy, err := s.GetDeploy(ctx, workspaceID, appID, deployID)
	if err != nil {
		return Deploy{}, err
	}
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
	buildID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		UPDATE app_deploys
		SET state = 'cancelled', finished_at = $3, updated_at = $3
		WHERE workspace_id = $1 AND id = $2 AND state IN ('building', 'conflict')
		RETURNING coalesce(build_id::text, '')`,
		workspaceID, deployID, now)
	if sqlkit.IsNotFound(err) {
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
