package release

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) markExited(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	target Target) error {
	if _, err := s.pool.Exec(ctx, `
		UPDATE deployment_targets
		SET state = 'exited', exited_at = $4, updated_at = $4, last_release_id = $5::uuid
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND cluster_id = $6`,
		workspaceID, snapshot.AppID, snapshot.EnvironmentID, s.now(), run.ReleaseID, target.ClusterID); err != nil {
		return errUnavailable("")
	}
	return nil
}

// appServiceName reads the app's in-cluster service name, deriving one if unset.
func (s *Service) appServiceName(ctx context.Context, workspaceID, appID string) string {
	var name, serviceName string
	if err := s.pool.QueryRow(ctx, `
		SELECT name, service_name FROM apps
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, appID).Scan(&name, &serviceName); err != nil {
		return ""
	}
	return firstNonEmpty(serviceName, app.DeriveServiceName(name, appID))
}

// loadTargetWorkloads batch-loads stored workload JSON records keyed by cluster_id.
func (s *Service) loadTargetWorkloads(ctx context.Context, workspaceID, appID, environmentID string, clusterIDs []string) map[string]map[string]any {
	validIDs := uniqueUUIDs(clusterIDs)
	if len(validIDs) == 0 {
		return map[string]map[string]any{}
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT cluster_id::text, workload FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND cluster_id = ANY($4::uuid[])`,
		func(row sqlkit.Scanner) (string, map[string]any, error) {
			var clusterID string
			var raw []byte
			if err := row.Scan(&clusterID, &raw); err != nil {
				return "", nil, err
			}
			if len(raw) == 0 {
				return clusterID, nil, nil
			}
			var parsed map[string]any
			if err := json.Unmarshal(raw, &parsed); err != nil {
				return clusterID, nil, nil
			}
			return clusterID, parsed, nil
		}, workspaceID, appID, environmentID, validIDs)
	if err != nil {
		return map[string]map[string]any{}
	}
	return out
}

func (s *Service) failTarget(ctx context.Context, workspaceID string, run targetRun, target Target,
	stage, code, detail string) Target {
	finished := s.now()
	target.State = "failed"
	target.Detail = detail
	target.FinishedAt = &finished
	target.Error = &Failure{Stage: stage, Code: code, Message: detail, At: finished}
	s.saveTarget(ctx, workspaceID, target)
	s.emitTarget(ctx, workspaceID, run, target)
	return target
}

// markEffective records the effective deployment target and confirmed replica baseline after a cluster succeeds.
func (s *Service) markEffective(ctx context.Context, workspaceID string, run targetRun, target Target,
	snapshot Snapshot, replicas int) error {
	workload := target.Workload
	if workload == nil {
		workload = map[string]any{}
	}
	now := s.now()
	workload["observed_at"] = now.Format(time.RFC3339)
	batch := &pgx.Batch{}
	batch.Queue(`
		INSERT INTO deployment_targets (workspace_id, app_id, environment_id, cluster_id, state,
		                                workload, last_release_id, app_version_id, config_version, updated_at)
		VALUES ($1,$2,$3,$4,'succeeded',$5,$6::uuid,$7,$8,$9)
		ON CONFLICT (workspace_id, app_id, environment_id, cluster_id) DO UPDATE
		SET state = 'succeeded', workload = EXCLUDED.workload, last_release_id = EXCLUDED.last_release_id,
		    app_version_id = EXCLUDED.app_version_id, config_version = EXCLUDED.config_version,
		    updated_at = EXCLUDED.updated_at, exited_at = NULL`,
		workspaceID, snapshot.AppID, snapshot.EnvironmentID, target.ClusterID, marshaled(workload),
		run.ReleaseID, snapshot.AppVersionID, snapshot.ConfigVersion, now)
	batch.Queue(`
		INSERT INTO app_env_replica_baselines (workspace_id, app_id, environment_id, cluster_id,
		                                       replicas, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (workspace_id, app_id, environment_id, cluster_id) DO UPDATE
		SET replicas = EXCLUDED.replicas, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		workspaceID, snapshot.AppID, snapshot.EnvironmentID, target.ClusterID, replicas,
		run.Actor.UserID, now)
	if err := sqlkit.ExecBatch(ctx, s.pool, batch); err != nil {
		return errUnavailable("")
	}
	return nil
}

// finishRelease aggregates per-target results and persists the terminal release and change state.
func (s *Service) finishRelease(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	changeID string, reasons []Reason) {
	targets, err := s.loadTargets(ctx, workspaceID, run.ReleaseID)
	if err != nil {
		s.opts.Logger.Error("release_summary_failed", "error", err, "release_id", run.ReleaseID)
		s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
		return
	}
	succeeded, failed, exited := 0, 0, 0
	for _, target := range targets {
		switch target.State {
		case "succeeded":
			succeeded++
		case "exited":
			exited++
		default:
			failed++
		}
	}
	state := "failed"
	switch {
	case failed == 0 && len(targets) > 0:
		state = "succeeded"
	case succeeded+exited > 0:
		state = "partial"
	}
	if len(reasons) == 0 && state == "failed" {
		reasons = append(reasons, Reason{Code: "target_failed", Detail: "所有目标均未成功"})
	}
	now := s.now()
	if _, err := s.pool.Exec(ctx, `
		UPDATE releases SET state = $2, reasons = $3, finished_at = $4, updated_at = $4
		WHERE workspace_id = $1 AND id = $5`,
		workspaceID, state, marshaled(reasons), now, run.ReleaseID); err != nil {
		s.opts.Logger.Error("release_finish_failed", "error", err, "release_id", run.ReleaseID)
	}
	exitedIDs := make([]string, 0, exited)
	deployClusters := make([]string, 0, succeeded)
	for _, target := range targets {
		if target.State == "exited" {
			exitedIDs = append(exitedIDs, target.ID)
			continue
		}
		if !targetIsExitRow(target) {
			deployClusters = append(deployClusters, target.ClusterID)
		}
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseFinished,
		Subject:   v1.Subject{ReleaseID: run.ReleaseID, AppID: snapshot.AppID},
		Causality: v1.Causality{TraceID: traceOr(run.Meta.TraceID, run.Meta.RequestID), CorrelationID: run.ReleaseID},
		Payload: mustPayload(v1.ReleaseFinishedPayload{
			State: v1.ReleaseState(state), Exited: exitedIDs, Reasons: reasonCodes(reasons),
		}),
	})
	summary := map[string]any{
		"state": state, "targets_total": len(targets), "targets_succeeded": succeeded,
		"targets_exited": exited, "targets_failed": failed, "reasons": reasonCodes(reasons),
	}
	if state == "succeeded" {
		s.adoptScope(ctx, workspaceID, snapshot, run.ReleaseID, summary, deployClusters)
		s.markIntentReleased(ctx, workspaceID, snapshot, run.ReleaseID)
	}
	if succeeded > 0 && changeID != "" {
		summary["health_receipt"] = HealthReceipt{ID: changeID, Status: "observing", StartedAt: now, EndsAt: now.Add(s.opts.HealthWindow)}
		summary["health_pending"] = true
	}
	s.finishChange(ctx, changeID, state, summary)
	if summary["health_pending"] == true {
		s.enqueueHealth(changeID)
	}
	s.auditChange(ctx, workspaceID, "app.release.finished", "release", run.ReleaseID, run.Actor, run.Meta, summary)
}

// adoptScope promotes pending scope to effective only when it still matches the targets deployed by this release.
func (s *Service) adoptScope(ctx context.Context, workspaceID string, snapshot Snapshot, releaseID string,
	summary map[string]any, deployClusters []string) {
	scope, err := s.infra.GetScope(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID)
	if err != nil {
		summary["scope"] = map[string]any{"state": "unavailable", "detail": "读取部署范围失败"}
		return
	}
	if scope.Pending == nil {
		summary["scope"] = map[string]any{"state": "unchanged", "detail": "没有待生效范围"}
		return
	}
	pending := stringSet(scope.Pending.ClusterIDs)
	if len(pending) != len(deployClusters) {
		summary["scope"] = map[string]any{
			"state":  "pending_newer_edit",
			"detail": "待生效范围与本次发布目标不一致（保存了更新的编辑），保留待生效，不覆盖用户编辑",
		}
		return
	}
	for _, clusterID := range deployClusters {
		if !pending[clusterID] {
			summary["scope"] = map[string]any{
				"state":  "pending_newer_edit",
				"detail": "待生效范围与本次发布目标不一致，保留待生效",
			}
			return
		}
	}
	if _, err := s.infra.ApplyScope(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, releaseID); err != nil {
		summary["scope"] = map[string]any{"state": "failed", "detail": apiReason(err, "unavailable")}
		return
	}
	summary["scope"] = map[string]any{"state": "applied", "detail": "部署范围已按本次发布目标生效"}
}

func (s *Service) markIntentReleased(ctx context.Context, workspaceID string, snapshot Snapshot, releaseID string) {
	if s.apps == nil {
		return
	}
	if err := s.apps.MarkDeployIntentReleased(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID,
		snapshot.ConfigVersion, releaseID); err != nil {
		s.opts.Logger.Warn("release_intent_mark_failed", "error", err, "release_id", releaseID)
	}
}

func scanTarget(row sqlkit.Scanner) (Target, error) {
	var item Target
	var workload, evidence, failure []byte
	if err := row.Scan(&item.ID, &item.ClusterID, &item.ClusterName, &item.Namespace, &item.State,
		&item.Health, &item.Ingress, &item.Detail, &item.ConfigVersion, &item.Replicas,
		&workload, &evidence, &failure, &item.Attempt, &item.StartedAt, &item.FinishedAt); err != nil {
		return Target{}, err
	}
	item.Workload = unmarshaledMap(workload)
	item.Evidence = unmarshaledMap(evidence)
	if len(failure) > 0 && string(failure) != "null" {
		var parsed Failure
		if err := json.Unmarshal(failure, &parsed); err == nil {
			item.Error = &parsed
		}
	}
	item.StartedAt = utcPointer(item.StartedAt)
	item.FinishedAt = utcPointer(item.FinishedAt)
	return item, nil
}

// loadTargets reads all per-cluster target rows for a single release.
func (s *Service) loadTargets(ctx context.Context, workspaceID, releaseID string) ([]Target, error) {
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT t.id::text, t.cluster_id::text, coalesce(c.name, ''), t.namespace, t.state,
		       t.health, t.ingress, t.detail, coalesce(t.config_version, 0), t.replicas,
		       t.workload, t.evidence, t.error, t.attempt, t.started_at, t.finished_at
		FROM release_targets t LEFT JOIN clusters c ON c.id = t.cluster_id
		WHERE t.workspace_id = $1 AND t.release_id = $2
		ORDER BY t.started_at NULLS LAST, t.id`, scanTarget, workspaceID, releaseID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// loadTargetsByReleases batch-loads per-cluster target rows grouped by release ID.
func (s *Service) loadTargetsByReleases(ctx context.Context, releaseIDs []string) (map[string][]Target, error) {
	validIDs := uniqueUUIDs(releaseIDs)
	if len(validIDs) == 0 {
		return map[string][]Target{}, nil
	}
	return sqlkit.QueryGrouped(ctx, s.pool, `
		SELECT t.release_id::text, t.id::text, t.cluster_id::text, coalesce(c.name, ''), t.namespace, t.state,
		       t.health, t.ingress, t.detail, coalesce(t.config_version, 0), t.replicas,
		       t.workload, t.evidence, t.error, t.attempt, t.started_at, t.finished_at
		FROM release_targets t LEFT JOIN clusters c ON c.id = t.cluster_id
		WHERE t.release_id = ANY($1::uuid[])
		ORDER BY t.started_at NULLS LAST, t.id`,
		func(row sqlkit.Scanner) (string, Target, error) {
			var releaseID string
			var item Target
			var workload, evidence, failure []byte
			if err := row.Scan(&releaseID, &item.ID, &item.ClusterID, &item.ClusterName, &item.Namespace, &item.State,
				&item.Health, &item.Ingress, &item.Detail, &item.ConfigVersion, &item.Replicas,
				&workload, &evidence, &failure, &item.Attempt, &item.StartedAt, &item.FinishedAt); err != nil {
				return "", Target{}, err
			}
			item.Workload = unmarshaledMap(workload)
			item.Evidence = unmarshaledMap(evidence)
			if len(failure) > 0 && string(failure) != "null" {
				var parsed Failure
				if err := json.Unmarshal(failure, &parsed); err == nil {
					item.Error = &parsed
				}
			}
			item.StartedAt = utcPointer(item.StartedAt)
			item.FinishedAt = utcPointer(item.FinishedAt)
			return releaseID, item, nil
		}, validIDs)
}

func (s *Service) saveTarget(ctx context.Context, workspaceID string, target Target) {
	var failure any
	if target.Error != nil {
		failure = marshaled(target.Error)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE release_targets
		SET namespace = $3, state = $4, health = $5, ingress = $6, detail = $7,
		    config_version = CASE WHEN $8 = 0 THEN NULL ELSE $8 END, replicas = $9,
		    workload = $10, evidence = $11, error = $12, started_at = $13, finished_at = $14,
		    updated_at = $15
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, target.ID, target.Namespace, target.State, target.Health, target.Ingress,
		target.Detail, target.ConfigVersion, target.Replicas, marshaled(target.Workload),
		marshaled(target.Evidence), failure, target.StartedAt, target.FinishedAt, s.now()); err != nil {
		s.opts.Logger.Error("release_target_save_failed", "error", err, "target_id", target.ID)
	}
}

func (s *Service) emitTarget(ctx context.Context, workspaceID string, run targetRun, target Target) {
	payload := v1.ReleaseTargetChangedPayload{
		TargetState:     v1.TargetState(target.State),
		Health:          target.Health,
		Ingress:         target.Ingress,
		EffectiveConfig: int64(target.ConfigVersion),
		RetryOfTarget:   target.Attempt > 1,
	}
	if target.Error != nil {
		payload.Code = v1.ErrorCode(target.Error.Code)
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseTargetChanged,
		Subject:   v1.Subject{ReleaseID: run.ReleaseID, TargetID: target.ID, AppID: run.AppID},
		Causality: v1.Causality{TraceID: traceOr(run.Meta.TraceID, run.Meta.RequestID), CorrelationID: target.ID},
		Payload:   mustPayload(payload),
	})
}

func (s *Service) emitStage(ctx context.Context, workspaceID string, run targetRun, stage string) {
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseStageChanged,
		Subject:   v1.Subject{ReleaseID: run.ReleaseID, AppID: run.AppID},
		Causality: v1.Causality{TraceID: traceOr(run.Meta.TraceID, run.Meta.RequestID), CorrelationID: run.ReleaseID},
		Payload:   mustPayload(v1.ReleaseStageChangedPayload{Stage: stage}),
	})
}
