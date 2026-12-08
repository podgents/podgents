package run

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
)

// Run cancellation.
//
// Semantics:
//   - Cancellation is a human decision, separate from execution failure: the final state is
//     cancelled, no retry is shown, and no reply is produced.
//   - The control plane cannot kill the process of a running run directly: it only writes
//     cancel_requested_at; the executor sees it on the next input polling tick, stops the
//     process, and reports cancelled, at which point the state settles.
//   - A run with no executor running it (queued, or lease expired/attempt finished) settles
//     immediately without waiting for an executor.
//   - Repeated requests are idempotent; if a request is pending but the executor times out
//     without reporting, a new request settles the run so it does not wait forever.

// Cancel requests cancellation of a run. It returns the run snapshot and whether the run settled as cancelled.
func (s *Service) Cancel(ctx context.Context, workspaceID, runID, actorUserID string) (Run, bool, error) {
	visibleRun, err := s.loadRun(ctx, s.pool, workspaceID, runID, false)
	if err != nil {
		return Run{}, false, err
	}
	visible, err := s.topics.CanViewTopic(ctx, workspaceID, visibleRun.TopicID, actorUserID)
	if err != nil {
		return Run{}, false, err
	}
	if !visible {
		return Run{}, false, notFound()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Run{}, false, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.loadRun(ctx, tx, workspaceID, runID, true)
	if err != nil {
		return Run{}, false, err
	}
	if v1.IsTerminalRun(v1.RunState(run.State)) {
		// Already terminal (including cancelled): return the current facts without replaying side effects.
		return run, run.State == string(v1.RunCancelled), nil
	}

	now := s.now()
	attempt, err := s.currentAttempt(ctx, tx, workspaceID, run)
	if err != nil {
		return Run{}, false, err
	}
	inFlight := attempt != nil && (attempt.State == "leased" || attempt.State == "running") &&
		attempt.LeaseExpiresAt != nil && now.Before(*attempt.LeaseExpiresAt)
	if run.CancelRequestedAt != nil && inFlight && now.Sub(*run.CancelRequestedAt) < s.opts.HeartbeatTimeout {
		// Already waiting for the executor to settle: return idempotently without rewriting the timestamp.
		return run, false, nil
	}

	if run.CancelRequestedAt == nil {
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET cancel_requested_at = $3, cancel_requested_by = $4, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now, actorUserID); err != nil {
			return Run{}, false, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if inFlight {
		if err := tx.Commit(ctx); err != nil {
			return Run{}, false, v1.NewAPIError(v1.ErrInternal, nil)
		}
		run.CancelRequestedAt = &now
		run.CancelRequestedBy = actorUserID
		return run, false, nil
	}

	settled, err := s.finalizeCancelTx(ctx, tx, run, attempt, actorUserID, now)
	if err != nil {
		return Run{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Run{}, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitCancelled(ctx, settled, attemptIDOf(attempt), actorUserID, false, run)
	return settled, true, nil
}

// InterruptActiveForMessage requests cancellation of prior active runs for the given target agents
// so a newly posted message (at beforeSequence) is claimed immediately once the interrupted run settles.
func (s *Service) InterruptActiveForMessage(ctx context.Context, workspaceID, topicID, actorUserID string,
	agentIDs []string, beforeSequence int64) error {
	if len(agentIDs) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text FROM runs
		WHERE workspace_id = $1 AND topic_id = $2
		  AND agent_id = ANY($3::uuid[])
		  AND state IN ('leased', 'running', 'waiting')
		  AND input_watermark < $4
		ORDER BY created_at`, workspaceID, topicID, agentIDs, beforeSequence)
	if err != nil {
		return unavailable()
	}
	ids := make([]string, 0, len(agentIDs))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return unavailable()
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return unavailable()
	}
	rows.Close()
	for _, runID := range ids {
		if _, _, err := s.Cancel(ctx, workspaceID, runID, actorUserID); err != nil {
			return err
		}
	}
	return nil
}

// Control is the executor's lightweight control-plane query: it only reports whether the run should be cancelled.
// It writes no lease, needs no idempotency key, and grants no ability to advance the run.
func (s *Service) Control(ctx context.Context, m machine.Credential, runID, attemptID string) (v1.RunControlResponse, error) {
	run, err := s.loadRun(ctx, s.pool, m.WorkspaceID, runID, false)
	if err != nil {
		return v1.RunControlResponse{}, err
	}
	if run.MachineID != "" && run.MachineID != m.MachineID {
		return v1.RunControlResponse{}, notFound()
	}
	if v1.IsTerminalRun(v1.RunState(run.State)) {
		return v1.RunControlResponse{RunState: run.State}, nil
	}
	if attemptID != "" && run.CurrentAttemptID != "" && attemptID != run.CurrentAttemptID {
		return v1.RunControlResponse{RunState: run.State}, nil
	}
	return v1.RunControlResponse{
		RunState:        run.State,
		CancelRequested: run.CancelRequestedAt != nil,
	}, nil
}

// finalizeCancelTx settles the run as cancelled, closing the attempt, work item, and unconsumed inputs.
// When the run has no side effects in flight, the control plane can settle it unilaterally (inFlight=false).
func (s *Service) finalizeCancelTx(ctx context.Context, tx pgx.Tx, run Run, attempt *Attempt,
	cancelledBy string, now time.Time) (Run, error) {
	if attempt != nil && (attempt.State == "leased" || attempt.State == "running") {
		if _, err := tx.Exec(ctx, `
			UPDATE run_attempts SET state = 'cancelled', lease_expires_at = NULL,
			       finished_at = $3, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, run.WorkspaceID, attempt.ID, now); err != nil {
			return Run{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'cancelled', waiting_reason = '', current_attempt_id = NULL,
		       retryable = false, continue_key = '', cancel_requested_at = coalesce(cancel_requested_at, $3),
		       cancel_requested_by = coalesce(cancel_requested_by, nullif($4, '')::uuid), updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, run.WorkspaceID, run.ID, now, cancelledBy); err != nil {
		return Run{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := s.topics.CancelWorkTx(ctx, tx, run.WorkspaceID, run.WorkItemID); err != nil {
		return Run{}, err
	}
	if err := s.requeueInputsTx(ctx, tx, run); err != nil {
		return Run{}, err
	}
	run.State = string(v1.RunCancelled)
	run.CurrentAttemptID = ""
	run.Retryable = false
	run.ContinueKey = ""
	run.UpdatedAt = now
	if run.CancelRequestedAt == nil {
		run.CancelRequestedAt = &now
	}
	if cancelledBy != "" {
		run.CancelRequestedBy = cancelledBy
	}
	return run, nil
}

// currentAttempt returns the run's current attempt, or nil if there is none.
func (s *Service) currentAttempt(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, workspaceID string, run Run) (*Attempt, error) {
	if run.CurrentAttemptID == "" {
		return nil, nil
	}
	attempt, err := scanAttempt(q.QueryRow(ctx, `SELECT `+attemptColumns+`
		FROM run_attempts WHERE workspace_id = $1 AND id = $2`, workspaceID, run.CurrentAttemptID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, unavailable()
	}
	return &attempt, nil
}

func attemptIDOf(attempt *Attempt) string {
	if attempt == nil {
		return ""
	}
	return attempt.ID
}

// emitCancelled emits a run.cancelled fact event. cancelled_by is the user who requested cancellation.
func (s *Service) emitCancelled(ctx context.Context, run Run, attemptID, cancelledBy string,
	inFlight bool, source Run) {
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: run.WorkspaceID, Type: v1.EventRunCancelled,
		Source:  v1.EventSource{Kind: v1.SourceKindUser, ID: cancelledBy},
		Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID, AttemptID: attemptID},
		Causality: v1.Causality{CorrelationID: run.CorrelationID,
			InputWatermark: source.InputWatermark},
		Payload: mustPayload(v1.RunCancelledPayload{
			AttemptID: attemptID, CancelledBy: cancelledBy, InFlight: inFlight,
		}),
	})
}

// AuthorizeAttachment checks whether the executor may fetch an attachment from this run's context.
//
// Rules: the run belongs to this machine; the file is attached to a message in this topic with
// sequence at or below the run's input watermark, and is still attached. There is no generic
// download by file ID — the executor can only get files from its own context.
func (s *Service) AuthorizeAttachment(ctx context.Context, m machine.Credential, runID, fileID string) error {
	run, err := s.loadRun(ctx, s.pool, m.WorkspaceID, runID, false)
	if err != nil {
		return err
	}
	if run.MachineID != "" && run.MachineID != m.MachineID {
		return notFound()
	}
	var allowed bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM topic_message_attachments a
			JOIN topic_messages msg ON msg.id = a.message_id AND msg.workspace_id = a.workspace_id
			WHERE a.workspace_id = $1 AND a.file_id = $2 AND a.status = 'attached'
			  AND msg.topic_id = $3 AND msg.sequence <= $4)`,
		m.WorkspaceID, fileID, run.TopicID, run.InputWatermark).Scan(&allowed); err != nil {
		return unavailable()
	}
	if !allowed {
		return notFound()
	}
	return nil
}
