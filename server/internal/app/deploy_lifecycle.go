package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

const deploySelectCols = `
	d.id::text, d.app_id::text, d.environment_id::text, d.mode, d.state,
	d.ref, d.commit_sha, d.commit_message, d.commit_author, d.commit_at,
	d.trunk_branch, d.trunk_sha, d.merge_branches, d.merge_heads, d.image_ref, d.platform,
	d.conflict, d.conflict_resolutions,
	coalesce(d.build_id::text, ''), coalesce(b.stage, ''),
	coalesce(d.app_version_id::text, ''), coalesce(d.release_id::text, (
	    SELECT r.id::text FROM releases r WHERE r.deploy_id = d.id ORDER BY r.created_at DESC LIMIT 1
	), ''),
	d.error, d.actor_kind, d.actor_id::text, coalesce(d.agent_run_id::text, ''),
	d.trace_id, d.created_at, d.updated_at, d.finished_at`

// RecoverInterruptedDeploys closes deploys left in "deploying" by a control plane that stopped before startedAt.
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

	existingHeads := sqlkit.UnmarshalJSONOr(existingHeadsRaw, map[string]string{})
	headsRaw, _ := json.Marshal(mergeStringMaps(existingHeads, mergeHeads))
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
		if updateErr != nil || tag.RowsAffected() == 0 || s.deployRelease == nil {
			return
		}
		req := DeployReleaseRequest{
			WorkspaceID: workspaceID, AppID: build.AppID, EnvironmentID: envID,
			DeployID: deployID, AppVersionID: build.AppVersionID,
			ActorKind: actorKind, ActorID: actorID, ActorRunID: agentRunID,
			Meta: RequestMeta{TraceID: traceID},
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
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(""), `
		SELECT `+deploySelectCols+`
		FROM app_deploys d
		LEFT JOIN app_builds b ON b.id = d.build_id
		WHERE d.workspace_id = $1 AND d.app_id = $2 AND d.id = $3`,
		scanDeploy, workspaceID, appID, deployID)
	if err != nil {
		return Deploy{}, dbOrAPI(err)
	}
	return item, nil
}

// ListDeploys returns recent deploys for an app, optionally filtered by environment.
func (s *Service) ListDeploys(ctx context.Context, workspaceID, appID, environmentID string, limit int) ([]Deploy, error) {
	limit = sqlkit.ClampLimit(limit, 50, listWindowMax)
	out, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT `+deploySelectCols+`
		FROM app_deploys d
		LEFT JOIN app_builds b ON b.id = d.build_id
		WHERE d.workspace_id = $1 AND d.app_id = $2
		  AND ($3 = '' OR d.environment_id = NULLIF($3,'')::uuid)
		ORDER BY d.created_at DESC, d.id DESC
		LIMIT $4`,
		scanDeploy, workspaceID, appID, strings.TrimSpace(environmentID), limit)
	if err != nil {
		return nil, dbOrAPI(err)
	}
	return out, nil
}

func scanDeploy(row sqlkit.Scanner) (Deploy, error) {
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
		if sqlkit.IsNotFound(err) {
			return Deploy{}, err
		}
		return Deploy{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.CommitAt = utcPtr(item.CommitAt)
	item.FinishedAt = utcPtr(item.FinishedAt)
	if len(headsRaw) > 0 {
		_ = json.Unmarshal(headsRaw, &item.MergeHeads)
	}
	if len(conflictRaw) > 0 {
		var conflict MergeConflict
		if json.Unmarshal(conflictRaw, &conflict) == nil {
			item.Conflict = &conflict
		}
	}
	if len(resolutionsRaw) > 0 {
		var res map[string]map[string]string
		if json.Unmarshal(resolutionsRaw, &res) == nil {
			item.ConflictResolutions = res
			for branch := range res {
				item.ResolvedBranches = append(item.ResolvedBranches, branch)
			}
		}
	}
	if len(errRaw) > 0 {
		var failure BuildFailure
		if json.Unmarshal(errRaw, &failure) == nil {
			item.Error = &failure
		}
	}
	return item, nil
}
