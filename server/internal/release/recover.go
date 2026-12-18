package release

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type envChangeKey struct {
	workspaceID   string
	appID         string
	environmentID string
}

type pendingRelease struct {
	releaseID     string
	workspaceID   string
	appID         string
	environmentID string
	intent        string
	snapshotRaw   []byte
	actor         Actor
	traceID       string
	appName       string
	appSvcName    string
}

func (s *Service) closeUnresumableRelease(ctx context.Context, workspaceID, releaseID, code, detail string) {
	if err := s.markReleaseFailed(ctx, workspaceID, releaseID, []Reason{{Code: code, Detail: detail}}); err != nil {
		s.opts.Logger.Error("release_recovery_finalize_failed", "error", err, "release_id", releaseID)
	}
}

// RecoverInFlight finalizes or completes in-flight releases and orphaned change locks left open across a restart.
func (s *Service) RecoverInFlight(ctx context.Context) {
	cutoff := s.now()
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT r.id::text, r.workspace_id::text, r.app_id::text, r.environment_id::text,
		       r.intent, r.snapshot, r.actor_kind, r.actor_id::text,
		       coalesce(CASE WHEN r.actor_kind = 'user' THEN r.actor_id::text ELSE a.owner_id::text END, ''),
		       coalesce(r.agent_run_id::text, ''), r.trace_id,
		       CASE WHEN a.deleted_at IS NULL THEN coalesce(a.name, '') ELSE '' END,
		       CASE WHEN a.deleted_at IS NULL THEN coalesce(a.service_name, '') ELSE '' END
		FROM releases r
		LEFT JOIN apps a ON a.id = r.app_id
		WHERE r.state IN ('created', 'deploying')
		ORDER BY r.created_at`,
		func(row sqlkit.Scanner) (pendingRelease, error) {
			var item pendingRelease
			err := row.Scan(&item.releaseID, &item.workspaceID, &item.appID, &item.environmentID,
				&item.intent, &item.snapshotRaw, &item.actor.Kind, &item.actor.ID, &item.actor.UserID,
				&item.actor.RunID, &item.traceID, &item.appName, &item.appSvcName)
			return item, err
		})
	if err != nil {
		if !sqlkit.IsNotFound(err) {
			s.opts.Logger.Error("release_recovery_query_failed", "error", err)
		}
		return
	}

	if len(items) > 0 {
		runningChanges := s.loadRunningChangesForPending(ctx, items)
		releaseIDs := make([]string, 0, len(items))
		for _, item := range items {
			releaseIDs = append(releaseIDs, item.releaseID)
		}
		targetsByRelease, targetsErr := s.loadTargetsByReleases(ctx, releaseIDs)

		for _, item := range items {
			changeID := runningChanges[envChangeKey{
				workspaceID: item.workspaceID, appID: item.appID, environmentID: item.environmentID,
			}]
			var snapshot Snapshot
			if err := json.Unmarshal(item.snapshotRaw, &snapshot); err != nil {
				s.opts.Logger.Error("release_recovery_snapshot_invalid", "error", err, "release_id", item.releaseID)
				s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "snapshot_invalid"})
				s.closeUnresumableRelease(ctx, item.workspaceID, item.releaseID, "snapshot_invalid", "发布快照无法读取，发布未完成")
				continue
			}
			if snapshot.Config.ServiceName == "" && (item.appSvcName != "" || item.appName != "") {
				snapshot.Config.ServiceName = firstNonEmpty(item.appSvcName, app.DeriveServiceName(item.appName, snapshot.AppID))
			}
			run := targetRun{
				ReleaseID: item.releaseID, AppID: item.appID, EnvironmentID: item.environmentID,
				Intent: item.intent, Actor: item.actor, Meta: RequestMeta{TraceID: item.traceID},
			}
			if targetsErr != nil {
				s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
				s.closeUnresumableRelease(ctx, item.workspaceID, item.releaseID, "targets_unavailable", "重启后无法读取发布目标，发布未完成")
				continue
			}
			targets := targetsByRelease[item.releaseID]
			replicas := replicasByCluster(snapshot.Targets)
			reasons := make([]Reason, 0)
			for _, target := range targets {
				switch target.State {
				case "succeeded", "exited":
					continue
				case "verifying":
					client, err := s.infra.ClusterClientFor(ctx, item.workspaceID, target.ClusterID)
					if err != nil {
						res := s.failTarget(ctx, item.workspaceID, run, target, "verifying_health",
							apiReason(err, "controlplane_restarted"), "控制端重启后无法连接目标集群："+err.Error())
						reasons = append(reasons, Reason{Code: failureCode(res.Error, "controlplane_restarted"), Target: res.ClusterID, Detail: res.Detail})
						continue
					}
					desired := target.Replicas
					if desired < 0 {
						desired = replicas[target.ClusterID]
					}
					workload := workloadTarget{
						WorkspaceID: item.workspaceID, AppID: snapshot.AppID, EnvironmentID: snapshot.EnvironmentID,
						ClusterID: target.ClusterID, Namespace: target.Namespace, ReleaseID: run.ReleaseID,
						ConfigVersion: snapshot.ConfigVersion, Spec: snapshot.Config, Image: snapshot.ImageRef,
						Replicas: desired, Attempt: target.Attempt,
					}
					res := s.verifyAndFinishTarget(ctx, item.workspaceID, client, run, target, snapshot, workload.units(nil), desired)
					if res.State != "succeeded" {
						reasons = append(reasons, Reason{Code: failureCode(res.Error, "target_failed"), Target: res.ClusterID, Detail: res.Detail})
					}
				default:
					detail := strings.TrimSpace("控制端在发布执行期间重启，目标状态未确认：" + target.State)
					res := s.failTarget(ctx, item.workspaceID, run, target, "deploying", "controlplane_restarted", detail)
					reasons = append(reasons, Reason{Code: "controlplane_restarted", Target: res.ClusterID, Detail: res.Detail})
				}
			}
			s.finishRelease(ctx, item.workspaceID, run, snapshot, changeID, reasons)
		}
	}

	now := s.now()
	if tag, execErr := s.pool.Exec(ctx, `
		UPDATE app_env_changes
		SET state = 'failed',
		    result = jsonb_build_object('reason', 'controlplane_restarted', 'detail', '控制端重启，在途变更已终止'),
		    finished_at = $1, updated_at = $1
		WHERE state = 'running' AND started_at <= $2`, now, cutoff); execErr != nil {
		s.opts.Logger.Error("release_recovery_changes_failed", "error", execErr)
	} else if tag.RowsAffected() > 0 {
		s.opts.Logger.Info("release_recovery_changes_reaped", "count", tag.RowsAffected())
	}
}

// loadRunningChangesForPending batch-loads the latest running change ID per (workspace, app, environment).
func (s *Service) loadRunningChangesForPending(ctx context.Context, items []pendingRelease) map[envChangeKey]string {
	wsIDs := make([]string, 0, len(items))
	appIDs := make([]string, 0, len(items))
	envIDs := make([]string, 0, len(items))
	for _, item := range items {
		wsIDs = append(wsIDs, item.workspaceID)
		appIDs = append(appIDs, item.appID)
		envIDs = append(envIDs, item.environmentID)
	}
	uWs, uApp, uEnv := uniqueUUIDs(wsIDs), uniqueUUIDs(appIDs), uniqueUUIDs(envIDs)
	if len(uWs) == 0 || len(uApp) == 0 || len(uEnv) == 0 {
		return map[envChangeKey]string{}
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT DISTINCT ON (workspace_id, app_id, environment_id)
		       workspace_id::text, app_id::text, environment_id::text, id::text
		FROM app_env_changes
		WHERE state = 'running'
		  AND workspace_id = ANY($1::uuid[])
		  AND app_id = ANY($2::uuid[])
		  AND environment_id = ANY($3::uuid[])
		ORDER BY workspace_id, app_id, environment_id, started_at DESC`,
		func(row sqlkit.Scanner) (envChangeKey, string, error) {
			var key envChangeKey
			var id string
			err := row.Scan(&key.workspaceID, &key.appID, &key.environmentID, &id)
			return key, id, err
		}, uWs, uApp, uEnv)
	if err != nil {
		return map[envChangeKey]string{}
	}
	return out
}
