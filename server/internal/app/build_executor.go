package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

type expiredBuild struct {
	ID          string
	WorkspaceID string
	AppID       string
}

// ClaimBuild claims one queued build for an executor machine; returns nil when there is no task.
func (s *Service) ClaimBuild(ctx context.Context, workspaceID, machineID string) (*ClaimedBuild, error) {
	now := s.now()
	expired, err := s.expireBuildLeases(ctx, workspaceID, machineID, now)
	if err != nil {
		return nil, err
	}
	for _, item := range expired {
		if err := s.appendBuildLog(ctx, item.ID, "warn", "lease", "lease_expired"); err != nil {
			return nil, errUnavailable("")
		}
		s.emitBuildFinished(ctx, item.WorkspaceID, item.ID, "unknown", "", "", "lease_expired", "")
		if finished, gErr := s.GetBuild(ctx, item.WorkspaceID, item.AppID, item.ID, 0); gErr == nil {
			s.advanceDeployForBuild(ctx, item.WorkspaceID, finished, nil)
		}
	}

	type claimOutcome struct {
		claimed   *ClaimedBuild
		authFail  bool
		buildID   string
		appID     string
		authError string
	}
	res, err := runTxValue(ctx, s, func(tx pgx.Tx) (claimOutcome, error) {
		var buildID, appID, kind, commitSHA string
		var params []byte
		var attempt int
		leaseUntil := now.Add(s.opts.BuildLeaseTTL)
		err := tx.QueryRow(ctx, `
			WITH candidate AS (
				SELECT id FROM app_builds
				WHERE workspace_id = $1 AND state = 'queued'
				  AND (machine_id = $2 OR (machine_id IS NULL AND EXISTS (
					SELECT 1 FROM workspace_build_machines w
					WHERE w.workspace_id = app_builds.workspace_id AND w.machine_id = $2
				  )))
				  AND NOT EXISTS (
					SELECT 1 FROM app_builds running
					WHERE running.machine_id = $2 AND running.state = 'running'
				  )
				ORDER BY created_at
				LIMIT 1
				FOR UPDATE SKIP LOCKED
			)
			UPDATE app_builds b
			SET state = 'running', stage = 'preparing', started_at = coalesce(b.started_at, $3),
			    lease_expires_at = $4, updated_at = $3, version = b.version + 1, machine_id = $2
			FROM candidate WHERE b.id = candidate.id
			RETURNING b.id, b.app_id, b.kind, coalesce(b.commit_sha, ''), b.params, b.attempt`,
			workspaceID, machineID, now, leaseUntil).Scan(&buildID, &appID, &kind, &commitSHA, &params, &attempt)
		if sqlkit.IsNotFound(err) {
			return claimOutcome{}, nil
		}
		if err != nil {
			return claimOutcome{}, errUnavailable("")
		}
		var stored BuildParams
		if err := json.Unmarshal(params, &stored); err != nil {
			return claimOutcome{}, errUnavailable("invalid_stored_params")
		}
		claimed := &ClaimedBuild{
			BuildID: buildID, WorkspaceID: workspaceID, AppID: appID, Kind: kind,
			Params: map[string]any{"kind": kind}, CommitSHA: commitSHA, Attempt: attempt,
			LeaseExpiresAt: leaseUntil,
		}
		if stored.Git != nil {
			claimed.Params["git"] = stored.Git
		}
		if stored.Image != nil {
			claimed.Params["image"] = stored.Image
		}
		if stored.Integration != nil {
			claimed.Params["integration"] = stored.Integration
		}
		gitAuth, registryAuth, authErr := s.resolveBuildCredentials(ctx, tx, workspaceID, &stored)
		if authErr != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE app_builds SET state = 'failed', stage = 'preparing', finished_at = $3,
				       updated_at = $3, lease_expires_at = NULL, version = version + 1,
				       error = jsonb_build_object('code','connection_unavailable','message',$4,'stage','preparing')
				WHERE id = $1 AND workspace_id = $2`, buildID, workspaceID, now, authErr.Error()); err != nil {
				return claimOutcome{}, errUnavailable("")
			}
			return claimOutcome{authFail: true, buildID: buildID, appID: appID, authError: authErr.Error()}, nil
		}
		claimed.GitAuth = gitAuth
		claimed.RegistryAuth = registryAuth
		return claimOutcome{claimed: claimed}, nil
	})
	if err != nil {
		return nil, err
	}
	if res.authFail {
		_ = s.appendBuildLog(ctx, res.buildID, "error", "preparing", "connection_unavailable")
		s.emitBuildFinished(ctx, workspaceID, res.buildID, "failed", "preparing", "", "connection_unavailable", res.authError)
		if finished, gErr := s.GetBuild(ctx, workspaceID, res.appID, res.buildID, 0); gErr == nil {
			s.advanceDeployForBuild(ctx, workspaceID, finished, nil)
		}
		return nil, nil
	}
	if res.claimed == nil {
		return nil, nil
	}
	_ = s.appendBuildLog(ctx, res.claimed.BuildID, "info", "preparing", "build_claimed")
	s.emitBuildStage(ctx, workspaceID, res.claimed.AppID, res.claimed.BuildID, "preparing", res.claimed.Kind, "")
	return res.claimed, nil
}

// ReapExpiredBuilds marks running builds whose leases expired across all workspaces as unknown
// and advances any tracked app_deploys.
func (s *Service) ReapExpiredBuilds(ctx context.Context) (int, error) {
	expired, err := s.expireBuildLeases(ctx, "", "", s.now())
	if err != nil {
		return 0, err
	}
	for _, item := range expired {
		_ = s.appendBuildLog(ctx, item.ID, "warn", "lease", "lease_expired")
		s.emitBuildFinished(ctx, item.WorkspaceID, item.ID, "unknown", "", "", "lease_expired", "")
		if finished, gErr := s.GetBuild(ctx, item.WorkspaceID, item.AppID, item.ID, 0); gErr == nil {
			s.advanceDeployForBuild(ctx, item.WorkspaceID, finished, nil)
		}
	}
	return len(expired), nil
}

// StartBuildLeaseReaper runs a periodic background loop expiring abandoned build leases until ctx is cancelled.
func (s *Service) StartBuildLeaseReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if count, err := s.ReapExpiredBuilds(ctx); err != nil {
					s.opts.Logger.Warn("build_lease_reap_failed", "error", err)
				} else if count > 0 {
					s.opts.Logger.Info("build_leases_reaped", "count", count)
				}
			}
		}
	}()
}

func (s *Service) expireBuildLeases(ctx context.Context, workspaceID, machineID string, now time.Time) ([]expiredBuild, error) {
	return runTxValue(ctx, s, func(tx pgx.Tx) ([]expiredBuild, error) {
		scanExpired := func(row sqlkit.Scanner) (expiredBuild, error) {
			var item expiredBuild
			err := row.Scan(&item.ID, &item.WorkspaceID, &item.AppID)
			return item, err
		}
		var (
			items []expiredBuild
			err   error
		)
		if workspaceID != "" && machineID != "" {
			items, err = sqlkit.QueryAll(ctx, tx, `
				UPDATE app_builds
				SET state = 'unknown', lease_expires_at = NULL, finished_at = $3, updated_at = $3,
				    version = version + 1,
				    error = jsonb_build_object('code','lease_expired','message','构建租约到期，结果不明；请重试',
				                               'stage', stage, 'at', to_jsonb($3::timestamptz))
				WHERE workspace_id = $1 AND machine_id = $2 AND state = 'running'
				  AND lease_expires_at IS NOT NULL AND lease_expires_at < $3
				RETURNING id::text, workspace_id::text, app_id::text`,
				scanExpired, workspaceID, machineID, now)
		} else {
			items, err = sqlkit.QueryAll(ctx, tx, `
				UPDATE app_builds
				SET state = 'unknown', lease_expires_at = NULL, finished_at = $1, updated_at = $1,
				    version = version + 1,
				    error = jsonb_build_object('code','lease_expired','message','构建租约到期，结果不明；请重试',
				                               'stage', stage, 'at', to_jsonb($1::timestamptz))
				WHERE state = 'running'
				  AND lease_expires_at IS NOT NULL AND lease_expires_at < $1
				RETURNING id::text, workspace_id::text, app_id::text`,
				scanExpired, now)
		}
		if err != nil {
			return nil, errUnavailable("")
		}
		return items, nil
	})
}
