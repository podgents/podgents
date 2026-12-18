package release

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) launch(ctx context.Context, workspaceID, appID, intent string, snapshot Snapshot,
	actor Actor, meta RequestMeta, acknowledge bool, deployOf string) (Release, error) {
	return s.launchWithSource(ctx, workspaceID, appID, intent, snapshot, actor, meta, acknowledge, "", "", deployOf, "")
}

// launchWithSource persists the release and target rows, acquires the change lock, and runs targets serially.
func (s *Service) launchWithSource(ctx context.Context, workspaceID, appID, intent string, snapshot Snapshot,
	actor Actor, meta RequestMeta, acknowledge bool, rollbackOf, retryOf, deployOf, healthID string) (Release, error) {
	releaseID := s.newID()
	now := s.now()
	scopeTargets := clusterIDsOf(snapshot.Targets)
	changeTarget := map[string]any{
		"cluster_ids": scopeTargets, "exited_cluster_ids": snapshot.ExitedTargets,
		"replica_choice": snapshot.ReplicaChoice, "replica_baseline": snapshot.ReplicaBaseline,
		"replicas": replicasByCluster(snapshot.Targets), "scope": snapshot.Scope,
		"acknowledge_scope_change": acknowledge,
	}
	changeKind := "release"
	if intent == "rollback" {
		changeKind = "rollback"
	}
	var changeID string
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO releases (id, workspace_id, app_id, environment_id, intent, state, app_version_id,
			                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
			                      rollback_of_release_id, retry_of_release_id, deploy_id, actor_kind, actor_id,
			                      agent_run_id, trace_id, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,'created',NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,
			        NULLIF($12,'')::uuid, NULLIF($13,'')::uuid, NULLIF($14,'')::uuid, $15,$16,NULLIF($17,'')::uuid,$18,$19,$19)`,
			releaseID, workspaceID, appID, snapshot.EnvironmentID, intent, snapshot.AppVersionID,
			snapshot.ConfigVersion, snapshot.ImageRef, snapshot.ImageDigest, marshaled(snapshot),
			snapshot.SnapshotDigest, rollbackOf, retryOf, deployOf, actor.Kind, actor.ID, actor.RunID,
			traceOr(meta.TraceID, meta.RequestID), now); err != nil {
			return errUnavailable("")
		}
		batch := &pgx.Batch{}
		for _, spec := range snapshot.Targets {
			queueInsertTarget(batch, workspaceID, releaseID, appID, snapshot.EnvironmentID, spec.ClusterID, "", spec.Replicas, now)
		}
		for _, clusterID := range snapshot.ExitedTargets {
			queueInsertTarget(batch, workspaceID, releaseID, appID, snapshot.EnvironmentID, clusterID, "exit", 0, now)
		}
		if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
			return errUnavailable("")
		}
		if healthID != "" {
			changeID = s.newID()
			if err := s.insertChange(ctx, tx, changeID, workspaceID, appID, snapshot.EnvironmentID, changeKind, releaseID, actor, changeTarget, meta); err != nil {
				if sqlkit.IsUniqueViolation(err) {
					return v1.NewAPIError(v1.ErrOperationInFlight, map[string]any{"reason": "change_in_flight"})
				}
				return errUnavailable("")
			}
			current, err := currentChange(ctx, tx, healthID, changeID)
			if err != nil {
				return errUnavailable("")
			}
			if !current {
				return errConflict("stale_receipt", nil)
			}
		}
		return nil
	}); err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			return Release{}, err
		}
		return Release{}, errUnavailable("")
	}
	if changeID == "" {
		var err error
		changeID, err = s.beginChange(ctx, workspaceID, appID, snapshot.EnvironmentID, changeKind, releaseID, actor, changeTarget, meta)
		if err != nil {
			if markErr := s.markReleaseFailed(ctx, workspaceID, releaseID, []Reason{{
				Code:   "operation_in_progress",
				Detail: "同一应用环境已有在途变更，本次发布未执行",
			}}); markErr != nil {
				return Release{}, markErr
			}
			s.auditChange(ctx, workspaceID, "app.release.blocked", "release", releaseID, actor, meta, map[string]any{
				"app_id": appID, "environment_id": snapshot.EnvironmentID, "reason": "operation_in_progress",
			})
			return Release{}, err
		}
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseCreated,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload: mustPayload(v1.ReleaseCreatedPayload{
			AppID: appID, EnvironmentID: snapshot.EnvironmentID, AppVersionID: snapshot.AppVersionID,
			AppConfigVersion: int64(snapshot.ConfigVersion), TargetIDs: targetIDsOf(snapshot),
			Intent: intent, SnapshotDigest: snapshot.SnapshotDigest,
		}),
	})
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleasePrecheckDone,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload:   mustPayload(v1.ReleasePrecheckDonePayload{OK: true}),
	})
	s.auditChange(ctx, workspaceID, "app.release."+intent, "release", releaseID, actor, meta, map[string]any{
		"app_id": appID, "environment_id": snapshot.EnvironmentID,
		"app_version_id": snapshot.AppVersionID, "config_version": snapshot.ConfigVersion,
		"snapshot_digest": snapshot.SnapshotDigest, "targets": scopeTargets,
		"exited_targets": snapshot.ExitedTargets, "replica_choice": snapshot.ReplicaChoice,
		"rollback_of": rollbackOf, "retry_of": retryOf,
	})
	s.execute(ctx, workspaceID, targetRun{
		ReleaseID: releaseID, AppID: appID, EnvironmentID: snapshot.EnvironmentID,
		Intent: intent, Actor: actor, Meta: meta,
	}, snapshot, changeID)
	return s.loadRelease(ctx, workspaceID, appID, releaseID)
}

func queueInsertTarget(batch *pgx.Batch, workspaceID, releaseID, appID, environmentID,
	clusterID, action string, replicas int, now time.Time) {
	workload := map[string]any{}
	if action == "exit" {
		workload["action"] = "exit"
	}
	batch.Queue(`
		INSERT INTO release_targets (workspace_id, release_id, app_id, environment_id, cluster_id,
		                             namespace, state, replicas, workload, updated_at)
		VALUES ($1,$2,$3,$4,$5,'',$6,$7,$8,$9)`,
		workspaceID, releaseID, appID, environmentID, clusterID, "pending", replicas, marshaled(workload), now)
}

// markReleaseFailed finalizes the release and its pending targets as failed without touching clusters.
func (s *Service) markReleaseFailed(ctx context.Context, workspaceID, releaseID string, reasons []Reason) error {
	now := s.now()
	detail, code := "", "release_failed"
	if len(reasons) > 0 {
		detail = reasons[0].Detail
		code = firstNonEmpty(reasons[0].Code, code)
	}
	batch := &pgx.Batch{}
	batch.Queue(`
		UPDATE releases SET state = 'failed', reasons = $2, finished_at = $3, updated_at = $3
		WHERE id = $1 AND state IN ('created', 'deploying')`,
		releaseID, marshaled(reasons), now)
	batch.Queue(`
		UPDATE release_targets
		SET state = 'failed', detail = $2, error = $3, finished_at = $4, updated_at = $4
		WHERE workspace_id = $5 AND release_id = $1 AND state = 'pending'`,
		releaseID, detail, marshaled(&Failure{Stage: "preparing", Code: code, Message: detail, At: now}), now, workspaceID)
	if err := sqlkit.ExecBatch(ctx, s.pool, batch); err != nil {
		return errUnavailable("")
	}
	return nil
}

// persistPrecheckFailure records a failed release with per-item precheck reasons and no external actions.
func (s *Service) persistPrecheckFailure(ctx context.Context, workspaceID, appID, intent string,
	actor Actor, meta RequestMeta, result precheck, rollbackOf string) (Release, error) {
	releaseID := s.newID()
	now := s.now()
	snapshot := result.snapshot
	reasons := append([]Reason{}, result.reasons...)
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO releases (id, workspace_id, app_id, environment_id, intent, state, app_version_id,
		                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
		                      rollback_of_release_id, reasons, actor_kind, actor_id, agent_run_id,
		                      trace_id, created_at, updated_at, finished_at)
		VALUES ($1,$2,$3,$4,$5,'failed',NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,NULLIF($12,'')::uuid,$13,$14,$15,
		        NULLIF($16,'')::uuid,$17,$18,$18,$18)`,
		releaseID, workspaceID, appID, snapshot.EnvironmentID, intent, snapshot.AppVersionID,
		snapshot.ConfigVersion, snapshot.ImageRef, snapshot.ImageDigest, marshaled(snapshot),
		snapshot.SnapshotDigest, rollbackOf, marshaled(reasons), actor.Kind, actor.ID, actor.RunID,
		traceOr(meta.TraceID, meta.RequestID), now); err != nil {
		return Release{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleasePrecheckDone,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload:   mustPayload(v1.ReleasePrecheckDonePayload{OK: false, Reasons: reasonCodes(result.reasons)}),
	})
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseFinished,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload: mustPayload(v1.ReleaseFinishedPayload{
			State: v1.ReleaseFailed, Reasons: reasonCodes(result.reasons),
		}),
	})
	s.auditChange(ctx, workspaceID, "app.release.precheck_failed", "release", releaseID, actor, meta, map[string]any{
		"app_id": appID, "environment_id": snapshot.EnvironmentID, "intent": intent,
		"reasons": reasonCodes(result.reasons),
	})
	return s.loadRelease(ctx, workspaceID, appID, releaseID)
}

func reasonCodes(reasons []Reason) []v1.ErrorCode {
	out := make([]v1.ErrorCode, 0, len(reasons))
	for _, reason := range reasons {
		out = append(out, v1.ErrorCode(reason.Code))
	}
	return out
}

func precheckError(intent string, rel Release, result precheck) error {
	return v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
		"release_id": rel.ID, "intent": intent, "reasons": result.reasons,
		"warnings": result.warnings, "scope": result.scope,
		"acknowledge_scope_change_required": len(result.scope.Exit) > 0,
		"replica_choice_required":           hasReason(result.reasons, "replica_choice_required"),
		"detail":                            "预校验未通过：本次发布没有对任何集群执行变更",
	})
}

func blockingError(intent string, rel Release, result precheck) error {
	for _, reason := range result.reasons {
		switch reason.Code {
		case "secret_ref_unavailable":
			return v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{
				"release_id": rel.ID, "key": reason.Target, "reasons": result.reasons,
				"detail": "历史敏感引用已不可用，回滚不会套用当前秘密",
			})
		case "target_gone":
			return v1.NewAPIError(v1.ErrTargetGone, map[string]any{
				"release_id": rel.ID, "cluster_id": reason.Target, "reasons": result.reasons,
				"detail": "历史目标集群已不存在，无法回滚到该目标",
			})
		}
	}
	return precheckError(intent, rel, result)
}

func hasReason(reasons []Reason, code string) bool {
	for _, reason := range reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

func secretRefStrings(refs []app.SecretRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Key+"@"+fmt.Sprint(ref.SecretVersion))
	}
	sort.Strings(out)
	return out
}

func clusterIDsOf(specs []TargetSpec) []string {
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		out = append(out, spec.ClusterID)
	}
	return out
}

func targetIDsOf(snapshot Snapshot) []string {
	out := make([]string, 0, len(snapshot.Targets)+len(snapshot.ExitedTargets))
	out = append(out, clusterIDsOf(snapshot.Targets)...)
	out = append(out, snapshot.ExitedTargets...)
	return out
}

func replicasByCluster(specs []TargetSpec) map[string]int {
	out := make(map[string]int, len(specs))
	for _, spec := range specs {
		out[spec.ClusterID] = spec.Replicas
	}
	return out
}
