package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// resolveOriginRun validates an explicitly associated origin run exists in the same workspace.
func (s *Service) resolveOriginRun(ctx context.Context, workspaceID, runID string) (string, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return "", nil
	}
	if _, err := uuid.Parse(runID); err != nil {
		return "", errInvalid("origin_run_id", "invalid")
	}
	exists, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (SELECT 1 FROM runs WHERE workspace_id = $1 AND id = $2)`,
		workspaceID, runID)
	if err != nil {
		return "", errUnavailable("")
	}
	if !exists {
		return "", errNotFound("")
	}
	return runID, nil
}

// CreateBuild queues a build or image resolution. Parameters are frozen at this point; if a commit is given it is pinned immediately.
func (s *Service) CreateBuild(ctx context.Context, workspaceID, appID, actorUserID string,
	in BuildInput, meta RequestMeta) (Build, error) {
	app, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return Build{}, err
	}
	var originRunID string
	if in.OriginRunID != nil {
		if originRunID, err = s.resolveOriginRun(ctx, workspaceID, *in.OriginRunID); err != nil {
			return Build{}, err
		}
	}
	params, commitSHA, err := s.buildParams(app, in)
	if err != nil {
		return Build{}, err
	}
	machineID, waiting, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Build{}, err
	}
	buildID := s.newID()
	if params.Kind == "build" && params.Git != nil && params.Git.ImageTag == "" {
		if commitSHA != "" {
			params.Git.ImageTag = "sha-" + shortSHA(commitSHA)
		} else {
			params.Git.ImageTag = "build-" + strings.ReplaceAll(buildID, "-", "")[:8]
		}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return Build{}, errInvalid("build", "invalid")
	}
	now := s.now()
	var pinnedAt any
	if commitSHA != "" {
		pinnedAt = now
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO app_builds (id, workspace_id, app_id, kind, state, stage, params,
		                        commit_sha, commit_pinned_at, machine_id, origin_run_id,
		                        created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'queued','queued',$5,NULLIF($6,''),$7,NULLIF($8,'')::uuid,NULLIF($9,'')::uuid,$10,$11,$11)`,
		buildID, workspaceID, appID, params.Kind, raw, commitSHA, pinnedAt, machineID,
		originRunID, actorUserID, now); err != nil {
		return Build{}, errUnavailable("")
	}
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.build.queued", TargetKind: "app_build", TargetID: buildID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"app_id": appID, "kind": params.Kind, "commit_pinned": commitSHA != ""},
	}); err != nil {
		return Build{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildStageChanged,
		Subject:     v1.Subject{AppID: appID, BuildID: buildID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: buildID},
		Payload:     mustPayload(v1.AppBuildStageChangedPayload{Stage: "queued", Kind: params.Kind}),
	})
	build, err := s.GetBuild(ctx, workspaceID, appID, buildID, 0)
	if err != nil {
		return Build{}, err
	}
	build.WaitingReason = waiting
	return build, nil
}

func (s *Service) buildParams(app App, in BuildInput) (BuildParams, string, error) {
	if app.Source == "image" {
		if app.Image == nil {
			return BuildParams{}, "", errUnavailable("app_source_missing")
		}
		image := *app.Image
		if image.ConnectionID == "" {
			image.ConnectionID = app.SourceConnectionID
		}
		if in.ImageRef != nil {
			image.Reference = strings.TrimSpace(*in.ImageRef)
		}
		if in.Platform != nil {
			image.Platform = strings.TrimSpace(*in.Platform)
		}
		if err := validateImageSource(&image); err != nil {
			return BuildParams{}, "", err
		}
		return BuildParams{Kind: "image", Image: &image}, "", nil
	}
	if app.Git == nil {
		return BuildParams{}, "", errUnavailable("app_source_missing")
	}
	git := *app.Git
	if git.ConnectionID == "" {
		git.ConnectionID = app.SourceConnectionID
	}
	if in.Branch != nil {
		git.Branch = strings.TrimSpace(*in.Branch)
	}
	if in.Commit != nil {
		git.Commit = strings.ToLower(strings.TrimSpace(*in.Commit))
	}
	if in.BuildArgs != nil {
		git.BuildArgs = cloneStringMap(in.BuildArgs)
	}
	if err := validateGitSource(&git); err != nil {
		return BuildParams{}, "", err
	}
	return BuildParams{Kind: "build", Git: &git}, git.Commit, nil
}

// RetryBuild queues again with the same parameter snapshot; the original build record is not modified.
func (s *Service) RetryBuild(ctx context.Context, workspaceID, appID, buildID, actorUserID string, meta RequestMeta) (Build, error) {
	previous, err := s.GetBuild(ctx, workspaceID, appID, buildID, 0)
	if err != nil {
		return Build{}, err
	}
	switch previous.State {
	case "failed", "unknown", "cancelled", "queued":
	default:
		return Build{}, errConflict("build_not_retryable")
	}
	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Build{}, err
	}
	if previous.State == "queued" {
		now := s.now()
		tag, err := s.pool.Exec(ctx, `
			UPDATE app_builds
			SET state = 'cancelled', stage = 'cancelled', lease_expires_at = NULL,
			    finished_at = $3, updated_at = $3, version = version + 1,
			    error = jsonb_build_object('code','build_cancelled','message','重试时取消排队中的构建')
			WHERE workspace_id = $1 AND id = $2 AND state = 'queued'`,
			workspaceID, previous.ID, now)
		if err != nil {
			return Build{}, errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return Build{}, errConflict("build_not_retryable")
		}
		if err := s.appendBuildLog(ctx, previous.ID, "warn", "queued", "build_cancelled_by_retry"); err != nil {
			return Build{}, errUnavailable("")
		}
		s.emitBuildFinished(ctx, workspaceID, previous.ID, "cancelled", "queued", "", "build_cancelled", "")
		previous.State = "cancelled"
	}
	raw, err := json.Marshal(previous.Params)
	if err != nil {
		return Build{}, errInvalid("build", "invalid")
	}
	newID := s.newID()
	now := s.now()
	var pinnedAt any
	if previous.CommitSHA != "" {
		pinnedAt = now
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO app_builds (id, workspace_id, app_id, kind, state, stage, params,
		                        commit_sha, commit_pinned_at, machine_id, attempt, retry_of_build_id,
		                        origin_run_id, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'queued','queued',$5,NULLIF($6,''),$7,NULLIF($8,'')::uuid,$9,$10,NULLIF($11,'')::uuid,$12,$13,$13)`,
		newID, workspaceID, appID, previous.Kind, raw, previous.CommitSHA, pinnedAt, machineID,
		previous.Attempt+1, previous.ID, previous.OriginRunID, actorUserID, now); err != nil {
		return Build{}, errUnavailable("")
	}
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.build.retried", TargetKind: "app_build", TargetID: newID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"app_id": appID, "retry_of": previous.ID, "attempt": previous.Attempt + 1},
	}); err != nil {
		return Build{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildStageChanged,
		Subject:     v1.Subject{AppID: appID, BuildID: newID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: newID},
		Payload:     mustPayload(v1.AppBuildStageChangedPayload{Stage: "queued", Kind: previous.Kind, RetryOf: previous.ID}),
	})
	return s.GetBuild(ctx, workspaceID, appID, newID, 0)
}

func (s *Service) buildRow(ctx context.Context, q sqlkit.Querier, workspaceID, appID, buildID string) (Build, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, errNotFound(""), `
		SELECT `+buildSelectCols+`
		FROM app_builds
		WHERE workspace_id = $1 AND app_id = $2 AND id = $3`,
		scanBuild, workspaceID, appID, buildID)
	if err != nil {
		return Build{}, err
	}
	return item, nil
}

// GetBuild returns build details; when logLimit > 0 it includes recent logs.
func (s *Service) GetBuild(ctx context.Context, workspaceID, appID, buildID string, logLimit int) (Build, error) {
	item, err := s.buildRow(ctx, s.pool, workspaceID, appID, buildID)
	if err != nil {
		return Build{}, err
	}
	if item.State == "queued" {
		item.WaitingReason = s.waitingReason(ctx, workspaceID, item.MachineID)
	}
	if logLimit > 0 {
		logs, err := s.buildLogs(ctx, buildID, logLimit)
		if err != nil {
			return Build{}, err
		}
		item.Logs = logs
	}
	return item, nil
}

// ListBuilds returns the app's build history (without log bodies), optionally filtered by originRunID.
func (s *Service) ListBuilds(ctx context.Context, workspaceID, appID, originRunID string, limit int) ([]Build, error) {
	limit = sqlkit.ClampLimit(limit, 50, listWindowMax)
	originRunID = strings.TrimSpace(originRunID)
	if originRunID != "" {
		if _, err := uuid.Parse(originRunID); err != nil {
			return nil, errInvalid("origin_run_id", "invalid")
		}
	}
	out, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT `+buildSelectCols+`
		FROM app_builds
		WHERE workspace_id = $1 AND app_id = $2
		  AND ($3 = '' OR origin_run_id = NULLIF($3,'')::uuid)
		ORDER BY created_at DESC, id DESC LIMIT $4`,
		scanBuild, workspaceID, appID, originRunID, limit)
	if err != nil {
		return nil, dbOrAPI(err)
	}
	s.populateWaitingReasons(ctx, workspaceID, out)
	return out, nil
}

// ListBuildsByOriginRun returns builds explicitly associated with a run across the caller's visible apps.
func (s *Service) ListBuildsByOriginRun(ctx context.Context, workspaceID, runID string,
	visibleAppIDs []string, limit int) ([]Build, error) {
	if _, err := uuid.Parse(strings.TrimSpace(runID)); err != nil {
		return nil, errInvalid("run_id", "invalid")
	}
	if len(visibleAppIDs) == 0 {
		return []Build{}, nil
	}
	limit = sqlkit.ClampLimit(limit, 50, listWindowMax)
	out, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT `+buildSelectCols+`
		FROM app_builds
		WHERE workspace_id = $1 AND origin_run_id = $2 AND app_id::text = ANY($3::text[])
		ORDER BY created_at DESC, id DESC LIMIT $4`,
		scanBuild, workspaceID, runID, visibleAppIDs, limit)
	if err != nil {
		return nil, dbOrAPI(err)
	}
	return out, nil
}
