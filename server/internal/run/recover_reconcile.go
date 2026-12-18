package run

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// reapOfflineReconcilingTx closes reconciling runs whose machine has been offline past the grace period
// as result-unknown (never faking success or auto-rerunning), preserving manual retry.
func (s *Service) reapOfflineReconcilingTx(ctx context.Context, tx pgx.Tx, workspaceID string, now time.Time, events *[]v1.EventEnvelope) (int, error) {
	offlineCutoff := now.Add(-s.offlineCloseGrace())
	runs, err := sqlkit.QueryAll(ctx, tx, `
		SELECT `+runColumnsAliased+`
		FROM runs r
		JOIN machines m ON m.workspace_id = r.workspace_id AND m.id = r.machine_id
		WHERE r.workspace_id = $1 AND r.state = 'waiting' AND r.waiting_reason = 'reconciling'
		  AND m.daemon_state = 'offline' AND r.updated_at <= $2
		FOR UPDATE OF r SKIP LOCKED`, scanRun, workspaceID, offlineCutoff)
	if err != nil {
		return 0, unavailable()
	}

	affected := 0
	for _, run := range runs {
		attemptID := run.CurrentAttemptID
		if attemptID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       failure_stage = 'reconcile', failure_reason = 'machine_offline',
				       retryable = true, finished_at = coalesce(finished_at, $4), updated_at = $4
				WHERE workspace_id = $1 AND run_id = $2 AND id = $3`,
				workspaceID, run.ID, attemptID, now); err != nil {
				return 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'unknown', waiting_reason = '', failure_stage = 'reconcile',
			       failure_reason = 'machine_offline', retryable = true, continue_key = 'retry_run',
			       current_attempt_id = NULL, next_attempt_at = NULL, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
			return 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.topics.FailWorkTx(ctx, tx, workspaceID, run.WorkItemID, false); err != nil {
			return 0, err
		}
		if err := s.requeueInputsTx(ctx, tx, run); err != nil {
			return 0, err
		}
		affected++
		*events = append(*events, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunResultUnknown,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload: mustPayload(v1.RunResultUnknownPayload{
				AttemptID: attemptID, VerifyKey: "run.verify_external_state",
			}),
		})
	}
	return affected, nil
}

// reapReconcileTimeoutTx closes or requeues runs stuck in waiting/reconciling beyond ReconcileTimeout
// so lost executors cannot permanently wedge machine concurrency slots.
func (s *Service) reapReconcileTimeoutTx(ctx context.Context, tx pgx.Tx, workspaceID string, now time.Time, events *[]v1.EventEnvelope) (int, error) {
	reconcileCutoff := now.Add(-s.opts.ReconcileTimeout)
	runs, err := sqlkit.QueryAll(ctx, tx, `
		SELECT `+runColumnsAliased+`
		FROM runs r
		WHERE r.workspace_id = $1 AND r.state = 'waiting' AND r.waiting_reason = 'reconciling'
		  AND r.updated_at <= $2
		FOR UPDATE SKIP LOCKED`, scanRun, workspaceID, reconcileCutoff)
	if err != nil {
		return 0, unavailable()
	}

	affected := 0
	for _, run := range runs {
		attemptID := run.CurrentAttemptID
		retryable := run.AttemptCount < s.opts.RetryMaxAttempts
		if attemptID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       failure_stage = 'reconcile', failure_reason = 'reconcile_timeout',
				       retryable = $5, finished_at = coalesce(finished_at, $4), updated_at = $4
				WHERE workspace_id = $1 AND run_id = $2 AND id = $3`,
				workspaceID, run.ID, attemptID, now, retryable); err != nil {
				return 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if retryable {
			nextAttemptAt := now.Add(s.retryBackoff(run.AttemptCount))
			if _, err := tx.Exec(ctx, `
				UPDATE runs SET state = 'queued', waiting_reason = '', failure_stage = 'reconcile',
				       failure_reason = 'reconcile_timeout', retryable = true,
				       continue_key = 'retry_run', current_attempt_id = NULL,
				       next_attempt_at = $3, updated_at = $4
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, run.ID, nextAttemptAt, now); err != nil {
				return 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := s.requeueInputsTx(ctx, tx, run); err != nil {
				return 0, err
			}
			affected++
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'failed', waiting_reason = '', failure_stage = 'reconcile',
			       failure_reason = 'reconcile_timeout', retryable = true, continue_key = 'retry_run',
			       current_attempt_id = NULL, next_attempt_at = NULL, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
			return 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.topics.FailWorkTx(ctx, tx, workspaceID, run.WorkItemID, false); err != nil {
			return 0, err
		}
		if err := s.requeueInputsTx(ctx, tx, run); err != nil {
			return 0, err
		}
		affected++
		*events = append(*events, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunFailed,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload: mustPayload(v1.RunFailedPayload{
				Code: v1.ErrConflict, FailureStage: "reconcile", Retryable: true, ContinueKey: "retry_run",
			}),
		})
	}
	return affected, nil
}
