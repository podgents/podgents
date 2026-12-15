package run

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Retry queues a failed or unverified run again. The retry reuses the same logical work and
// input watermark and produces a new attempt, so history stays on one run instead of a
// duplicate execution. A run that is still active is returned unchanged, which makes the
// action idempotent for repeated clicks.
func (s *Service) Retry(ctx context.Context, workspaceID, runID, actorUserID string) (Run, error) {
	visible, err := s.loadRun(ctx, s.pool, workspaceID, runID, false)
	if err != nil {
		return Run{}, err
	}
	canView, err := s.topics.CanViewTopic(ctx, workspaceID, visible.TopicID, actorUserID)
	if err != nil {
		return Run{}, err
	}
	if !canView {
		return Run{}, notFound()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Run{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.loadRun(ctx, tx, workspaceID, runID, true)
	if err != nil {
		return Run{}, err
	}
	if !v1.IsTerminalRun(v1.RunState(run.State)) {
		return run, nil
	}
	if run.State == string(v1.RunCancelled) || run.State == string(v1.RunSucceeded) {
		// A cancelled run is a human decision and a succeeded run already produced its reply;
		// neither is a failure the retry entry is meant for.
		return Run{}, retryConflict("run_not_retryable", run.ID)
	}

	enabled, err := s.agentUsable(ctx, tx, workspaceID, run.AgentID)
	if err != nil {
		return Run{}, err
	}
	if !enabled {
		return Run{}, retryConflict("agent_disabled", run.ID)
	}

	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'queued', waiting_reason = '', failure_stage = '', failure_reason = '',
		       failure_detail = '', retryable = false, continue_key = '',
		       result_outcome = '', result_message_id = NULL, current_attempt_id = NULL,
		       target_slot_id = '', attempted_slot_ids = '{}',
		       next_attempt_at = NULL, cancel_requested_at = NULL, cancel_requested_by = NULL,
		       triage_dismissed_at = NULL, triage_dismissed_by = NULL,
		       updated_at = $3
		WHERE workspace_id = $1 AND id = $2 AND state IN ('failed', 'unknown')`,
		workspaceID, run.ID, now); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// The agent already has another non-terminal run in this topic.
			return Run{}, retryConflict("run_active", run.ID)
		}
		return Run{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := s.topics.ReopenWorkTx(ctx, tx, workspaceID, run.WorkItemID); err != nil {
		return Run{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Run{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	queuePosition := 1
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'pending'`,
		workspaceID, run.TopicID, run.AgentID).Scan(&queuePosition); err != nil {
		queuePosition = 1
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventRunQueued,
		Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
			AgentID: run.AgentID},
		Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID,
			InputWatermark: run.InputWatermark},
		Payload: mustPayload(v1.RunQueuedPayload{
			CorrelationID: run.CorrelationID, QueuePosition: queuePosition, Reason: "retried",
		}),
	})
	run.State = string(v1.RunQueued)
	run.FailureStage = ""
	run.FailureReason = ""
	run.Retryable = false
	run.UpdatedAt = now
	return run, nil
}

// agentUsable reports whether the agent can still run work in this workspace. A disabled or
// deleted agent would only fail again, so the retry is refused instead of starting a doomed run.
func (s *Service) agentUsable(ctx context.Context, tx pgx.Tx, workspaceID, agentID string) (bool, error) {
	var usable bool
	if err := tx.QueryRow(ctx, `
		SELECT enabled AND deleted_at IS NULL FROM agents
		WHERE workspace_id = $1 AND id = $2`, workspaceID, agentID).Scan(&usable); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, unavailable()
	}
	return usable, nil
}

func retryConflict(reason, runID string) error {
	return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": reason, "run_id": runID})
}
