package run

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ReapWorkspace reclaims expired leases and unrunnable queued runs in a workspace.
//
// Semantics:
//   - Attempts that never started (no run.started): requeue after lease expiry, mark abandoned, not treated as executed.
//   - Attempts that started: move the run to waiting/reconciling for the executor to reconcile; never start a second execution.
//   - Queued runs of disabled/deleted agents: start no execution, close as non-retryable failure, keep history.
//
// Returns the number of runs handled. Idempotent: writes nothing when there is nothing to reap.
func (s *Service) ReapWorkspace(ctx context.Context, workspaceID string) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	events, affected, err := s.reapTx(ctx, tx, workspaceID, s.now())
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	for _, envelope := range events {
		s.emit(ctx, envelope)
	}
	return affected, nil
}

// reapTx reaps expired leases and queued runs of disabled agents, returns events to publish, and
// drops automation work whose recipe stopped or that waited past the expiry window.
func (s *Service) reapTx(ctx context.Context, tx pgx.Tx, workspaceID string, now time.Time) ([]v1.EventEnvelope, int, error) {
	events := make([]v1.EventEnvelope, 0)
	affected := 0

	n, err := s.reapDisabledAgentsTx(ctx, tx, workspaceID, now, &events)
	if err != nil {
		return nil, 0, err
	}
	affected += n

	n, err = s.reapExpiredLeasesTx(ctx, tx, workspaceID, now, &events)
	if err != nil {
		return nil, 0, err
	}
	affected += n

	n, err = s.reapOfflineReconcilingTx(ctx, tx, workspaceID, now, &events)
	if err != nil {
		return nil, 0, err
	}
	affected += n

	n, err = s.reapReconcileTimeoutTx(ctx, tx, workspaceID, now, &events)
	if err != nil {
		return nil, 0, err
	}
	affected += n

	// Drop pending automation work whose recipe stopped or that waited past the expiry window.
	cancelledAutomation, err := s.topics.CancelOrphanAutomationWorkTx(ctx, tx, workspaceID, s.automationExpiryCutoff(now))
	if err != nil {
		return nil, 0, err
	}
	if cancelledAutomation > 0 {
		s.logger().Info("automation_work_cancelled", "workspace_id", workspaceID, "count", cancelledAutomation,
			"detail", "automation work items were cancelled because their recipe stopped or they expired")
	}

	return events, affected, nil
}

// reapDisabledAgentsTx closes queued runs belonging to disabled or deleted agents as non-retryable failures.
func (s *Service) reapDisabledAgentsTx(ctx context.Context, tx pgx.Tx, workspaceID string, now time.Time, events *[]v1.EventEnvelope) (int, error) {
	runs, err := sqlkit.QueryAll(ctx, tx, `
		SELECT `+runColumnsAliased+`
		FROM runs r
		JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.state = 'queued'
		  AND (NOT a.enabled OR a.deleted_at IS NOT NULL)
		FOR UPDATE OF r SKIP LOCKED`, scanRun, workspaceID)
	if err != nil {
		return 0, unavailable()
	}
	affected := 0
	for _, run := range runs {
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'failed', failure_stage = 'auth', retryable = false,
			       continue_key = 'agent_disabled', current_attempt_id = NULL, updated_at = $3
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
				Code: v1.ErrConflict, FailureStage: "auth", Retryable: false,
				ContinueKey: "agent_disabled",
			}),
		})
	}
	return affected, nil
}

// reapExpiredLeasesTx requeues unstarted expired attempts and moves started expired attempts to waiting/reconciling.
func (s *Service) reapExpiredLeasesTx(ctx context.Context, tx pgx.Tx, workspaceID string, now time.Time, events *[]v1.EventEnvelope) (int, error) {
	type expiredAttempt struct {
		AttemptID string
		State     string
		Started   bool
		Daemon    string
		Run       Run
	}
	items, err := sqlkit.QueryAll(ctx, tx, `
		SELECT a.id, a.state, a.started_at IS NOT NULL, a.daemon_instance, `+runColumnsAliased+`
		FROM run_attempts a
		JOIN runs r ON r.id = a.run_id AND r.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.state IN ('leased', 'running')
		  AND a.lease_expires_at IS NOT NULL AND a.lease_expires_at <= $2
		FOR UPDATE OF a, r SKIP LOCKED`,
		func(sc sqlkit.Scanner) (expiredAttempt, error) {
			var item expiredAttempt
			var usage []byte
			dest := make([]any, 0, 35)
			dest = append(dest, &item.AttemptID, &item.State, &item.Started, &item.Daemon)
			dest = append(dest, runScanDest(&item.Run, &usage)...)
			if err := sc.Scan(dest...); err != nil {
				return expiredAttempt{}, err
			}
			finalizeRun(&item.Run, usage)
			return item, nil
		}, workspaceID, now)
	if err != nil {
		return 0, unavailable()
	}

	affected := 0
	for _, item := range items {
		run := item.Run
		if run.CurrentAttemptID != item.AttemptID {
			// Lease belongs to a superseded attempt: mark it abandoned only, leave the current run alone.
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       finished_at = $3, updated_at = $3
				WHERE workspace_id = $1 AND id = $2 AND state IN ('leased', 'running')`,
				workspaceID, item.AttemptID, now); err != nil {
				return 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			continue
		}
		if !item.Started {
			// Not started: requeue safely; the executor never began, so nothing succeeded or was consumed.
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       finished_at = $3, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, item.AttemptID, now); err != nil {
				return 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE runs SET state = 'queued', waiting_reason = '', machine_id = NULL,
				       target_slot_id = '', current_attempt_id = NULL,
				       next_attempt_at = NULL, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
				return 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := s.requeueInputsTx(ctx, tx, run); err != nil {
				return 0, err
			}
			affected++
			continue
		}
		// Started: the process may still be running, so do not rerun; move to waiting/reconciling for the executor to reconcile.
		if run.State == string(v1.RunWaiting) && run.WaitingReason == "reconciling" {
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE run_attempts SET lease_expires_at = NULL, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, item.AttemptID, now); err != nil {
			return 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'waiting', waiting_reason = 'reconciling', updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
			return 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		affected++
		*events = append(*events, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunWaiting,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload:   mustPayload(v1.RunWaitingPayload{Reason: "reconciling"}),
		})
	}
	return affected, nil
}

// offlineCloseGrace is how long a reconciling run waits on a machine that is already offline.
func (s *Service) offlineCloseGrace() time.Duration {
	return 4 * s.opts.HeartbeatTimeout
}

// automationExpiryCutoff turns the configured window into "cancel automation work older than this".
// A disabled window yields the zero time, which the topic query reads as no expiry.
func (s *Service) automationExpiryCutoff(now time.Time) time.Time {
	if s.opts.AutomationWorkExpiry <= 0 {
		return time.Time{}
	}
	return now.Add(-s.opts.AutomationWorkExpiry)
}

// RunReaperLoop periodically reaps expired leases. It performs bounded recovery only and retries no external actions.
// Returns when ctx is cancelled; the caller owns its place in the service lifecycle.
func (s *Service) RunReaperLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reapAllWorkspaces(ctx)
		}
	}
}

func (s *Service) reapAllWorkspaces(ctx context.Context) {
	// Pending automation work is included so workspaces with only automation requests still get swept.
	ids, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT DISTINCT workspace_id FROM runs
		WHERE state IN ('queued', 'leased', 'running', 'waiting')
		UNION
		SELECT DISTINCT workspace_id FROM topic_work_items
		WHERE state = 'pending' AND triggers && ARRAY['automation']::text[]`)
	if err != nil {
		s.logger().Error("run_reaper_scan_failed", "error", err)
		return
	}
	for _, workspaceID := range ids {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.ReapWorkspace(ctx, workspaceID); err != nil {
			s.logger().Error("run_reaper_failed", "error", err, "workspace_id", workspaceID)
		}
	}
}
