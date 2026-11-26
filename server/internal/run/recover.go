package run

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ReapWorkspace reclaims expired leases and unrunnable queued runs in a workspace.
//
// Semantics (docs/ARCHITECTURE.md#5-state-machines):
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

	// 1) Queued runs of disabled/deleted agents: fail explicitly with a continue key, no new execution.
	rows, err := tx.Query(ctx, `
		SELECT r.id FROM runs r
		JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.state = 'queued'
		  AND (NOT a.enabled OR a.deleted_at IS NOT NULL)
		FOR UPDATE OF r SKIP LOCKED`, workspaceID)
	if err != nil {
		return nil, 0, unavailable()
	}
	pendingIDs := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, 0, unavailable()
		}
		pendingIDs = append(pendingIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, unavailable()
	}
	rows.Close()
	for _, runID := range pendingIDs {
		run, err := s.loadRun(ctx, tx, workspaceID, runID, true)
		if err != nil {
			return nil, 0, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'failed', failure_stage = 'auth', retryable = false,
			       continue_key = 'agent_disabled', current_attempt_id = NULL, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.topics.FailWorkTx(ctx, tx, workspaceID, run.WorkItemID, false); err != nil {
			return nil, 0, err
		}
		if err := s.requeueInputsTx(ctx, tx, run); err != nil {
			return nil, 0, err
		}
		affected++
		events = append(events, v1.EventEnvelope{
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

	// 2) Expired leases.
	type expired struct {
		AttemptID string
		RunID     string
		State     string
		Started   bool
		Daemon    string
	}
	rows, err = tx.Query(ctx, `
		SELECT a.id, a.run_id, a.state, a.started_at IS NOT NULL, a.daemon_instance
		FROM run_attempts a
		JOIN runs r ON r.id = a.run_id AND r.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.state IN ('leased', 'running')
		  AND a.lease_expires_at IS NOT NULL AND a.lease_expires_at <= $2
		FOR UPDATE OF a, r SKIP LOCKED`, workspaceID, now)
	if err != nil {
		return nil, 0, unavailable()
	}
	expiredItems := make([]expired, 0)
	for rows.Next() {
		var item expired
		if err := rows.Scan(&item.AttemptID, &item.RunID, &item.State, &item.Started, &item.Daemon); err != nil {
			rows.Close()
			return nil, 0, unavailable()
		}
		expiredItems = append(expiredItems, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, unavailable()
	}
	rows.Close()

	for _, item := range expiredItems {
		run, err := s.loadRun(ctx, tx, workspaceID, item.RunID, true)
		if err != nil {
			return nil, 0, err
		}
		if run.CurrentAttemptID != item.AttemptID {
			// Lease belongs to a superseded attempt: mark it abandoned only, leave the current run alone.
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       finished_at = $3, updated_at = $3
				WHERE workspace_id = $1 AND id = $2 AND state IN ('leased', 'running')`,
				workspaceID, item.AttemptID, now); err != nil {
				return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			continue
		}
		if !item.Started {
			// Not started: requeue safely; the executor never began, so nothing succeeded or was consumed.
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       finished_at = $3, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, item.AttemptID, now); err != nil {
				return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE runs SET state = 'queued', waiting_reason = '', machine_id = NULL,
				       target_slot_id = '', current_attempt_id = NULL,
				       next_attempt_at = NULL, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
				return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := s.requeueInputsTx(ctx, tx, run); err != nil {
				return nil, 0, err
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
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'waiting', waiting_reason = 'reconciling', updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		affected++
		events = append(events, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunWaiting,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload:   mustPayload(v1.RunWaitingPayload{Reason: "reconciling"}),
		})
	}
	// 3) Machines that stopped reporting while they hold a started attempt.
	//
	// A started attempt is normally left waiting for the executor to reconcile, so a brief
	// network gap does not turn into a failure. When the machine itself has been offline for
	// well beyond the heartbeat threshold, nothing can report anymore: the run is closed as
	// result-unknown (never a fake success, never an automatic rerun) and keeps a manual
	// retry entry, instead of occupying capacity until the reconcile timeout.
	offlineCutoff := now.Add(-s.offlineCloseGrace())
	offlineRows, err := tx.Query(ctx, `
		SELECT r.id, coalesce(r.current_attempt_id::text, '')
		FROM runs r
		JOIN machines m ON m.workspace_id = r.workspace_id AND m.id = r.machine_id
		WHERE r.workspace_id = $1 AND r.state = 'waiting' AND r.waiting_reason = 'reconciling'
		  AND m.daemon_state = 'offline' AND r.updated_at <= $2
		FOR UPDATE OF r SKIP LOCKED`, workspaceID, offlineCutoff)
	if err != nil {
		return nil, 0, unavailable()
	}
	type offlineRun struct {
		RunID     string
		AttemptID string
	}
	offlineRuns := make([]offlineRun, 0)
	for offlineRows.Next() {
		var item offlineRun
		if err := offlineRows.Scan(&item.RunID, &item.AttemptID); err != nil {
			offlineRows.Close()
			return nil, 0, unavailable()
		}
		offlineRuns = append(offlineRuns, item)
	}
	if err := offlineRows.Err(); err != nil {
		offlineRows.Close()
		return nil, 0, unavailable()
	}
	offlineRows.Close()

	for _, item := range offlineRuns {
		run, err := s.loadRun(ctx, tx, workspaceID, item.RunID, true)
		if err != nil {
			return nil, 0, err
		}
		if item.AttemptID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       failure_stage = 'reconcile', failure_reason = 'machine_offline',
				       retryable = true, finished_at = coalesce(finished_at, $4), updated_at = $4
				WHERE workspace_id = $1 AND run_id = $2 AND id = $3`,
				workspaceID, run.ID, item.AttemptID, now); err != nil {
				return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'unknown', waiting_reason = '', failure_stage = 'reconcile',
			       failure_reason = 'machine_offline', retryable = true, continue_key = 'retry_run',
			       current_attempt_id = NULL, next_attempt_at = NULL, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.topics.FailWorkTx(ctx, tx, workspaceID, run.WorkItemID, false); err != nil {
			return nil, 0, err
		}
		if err := s.requeueInputsTx(ctx, tx, run); err != nil {
			return nil, 0, err
		}
		affected++
		events = append(events, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunResultUnknown,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload: mustPayload(v1.RunResultUnknownPayload{
				AttemptID: item.AttemptID, VerifyKey: "run.verify_external_state",
			}),
		})
	}

	// 4) Reconciliation timeout.
	//
	// A started attempt whose lease expires moves to waiting/reconciling until the
	// executor reports the result. If the executor loses its ledger or the machine is
	// reinstalled, nobody ever reconciles and the run stays in waiting forever.
	// Capacity accounting counts waiting as in-flight, so it permanently occupies a
	// concurrency slot (with Capacity=2, two such runs wedge the machine). If no
	// reconciliation happens within limits.run_reconcile_timeout, close it as
	// "unknown result": do not rerun (the process may still run), do not fake success.
	reconcileCutoff := now.Add(-s.opts.ReconcileTimeout)
	staleRows, err := tx.Query(ctx, `
		SELECT r.id, coalesce(r.current_attempt_id::text, '')
		FROM runs r
		WHERE r.workspace_id = $1 AND r.state = 'waiting' AND r.waiting_reason = 'reconciling'
		  AND r.updated_at <= $2
		FOR UPDATE SKIP LOCKED`, workspaceID, reconcileCutoff)
	if err != nil {
		return nil, 0, unavailable()
	}
	type staleRun struct {
		RunID     string
		AttemptID string
	}
	stale := make([]staleRun, 0)
	for staleRows.Next() {
		var item staleRun
		if err := staleRows.Scan(&item.RunID, &item.AttemptID); err != nil {
			staleRows.Close()
			return nil, 0, unavailable()
		}
		stale = append(stale, item)
	}
	if err := staleRows.Err(); err != nil {
		staleRows.Close()
		return nil, 0, unavailable()
	}
	staleRows.Close()

	for _, item := range stale {
		run, err := s.loadRun(ctx, tx, workspaceID, item.RunID, true)
		if err != nil {
			return nil, 0, err
		}
		// Unknown result but retryable: the executor has been unreachable for the whole
		// window, so that process is most likely gone. Resuming once in the same session
		// is closer to "the task eventually finishes" than asking the user to resend;
		// the count is bounded so a broken machine cannot loop one work item forever.
		retryable := run.AttemptCount < s.opts.RetryMaxAttempts
		if item.AttemptID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
				       failure_stage = 'reconcile', failure_reason = 'reconcile_timeout',
				       retryable = $5, finished_at = coalesce(finished_at, $4), updated_at = $4
				WHERE workspace_id = $1 AND run_id = $2 AND id = $3`,
				workspaceID, run.ID, item.AttemptID, now, retryable); err != nil {
				return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if retryable {
			// Back to the queue: leave the work item untouched and emit no terminal event
			// (this run has no conclusion yet); the next claim starts a new attempt in this session.
			nextAttemptAt := now.Add(s.retryBackoff(run.AttemptCount))
			if _, err := tx.Exec(ctx, `
				UPDATE runs SET state = 'queued', waiting_reason = '', failure_stage = 'reconcile',
				       failure_reason = 'reconcile_timeout', retryable = true,
				       continue_key = 'retry_run', current_attempt_id = NULL,
				       next_attempt_at = $3, updated_at = $4
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, run.ID, nextAttemptAt, now); err != nil {
				return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := s.requeueInputsTx(ctx, tx, run); err != nil {
				return nil, 0, err
			}
			affected++
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'failed', waiting_reason = '', failure_stage = 'reconcile',
			       failure_reason = 'reconcile_timeout', retryable = true, continue_key = 'retry_run',
			       current_attempt_id = NULL, next_attempt_at = NULL, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, run.ID, now); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.topics.FailWorkTx(ctx, tx, workspaceID, run.WorkItemID, false); err != nil {
			return nil, 0, err
		}
		if err := s.requeueInputsTx(ctx, tx, run); err != nil {
			return nil, 0, err
		}
		affected++
		events = append(events, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunFailed,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload: mustPayload(v1.RunFailedPayload{
				Code: v1.ErrConflict, FailureStage: "reconcile", Retryable: true, ContinueKey: "retry_run",
			}),
		})
	}

	// 4) Pending automation work that nobody wants any more: the recipe was archived, deleted or its
	// run cancelled, or the request waited past the expiry window. Reaping it before claiming keeps a
	// long-idle machine from waking up to execute a stale backlog.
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

// offlineCloseGrace is how long a reconciling run waits on a machine that is already offline.
// It derives from the heartbeat threshold so the wait scales with the lease, not with the
// multi-hour reconciliation window meant for a reachable executor.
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
	// Pending automation work is included: a workspace whose only leftovers are automation requests
	// still needs the expiry sweep, even when no run is in flight to look at.
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT workspace_id FROM runs
		WHERE state IN ('queued', 'leased', 'running', 'waiting')
		UNION
		SELECT DISTINCT workspace_id FROM topic_work_items
		WHERE state = 'pending' AND triggers && ARRAY['automation']::text[]`)
	if err != nil {
		s.logger().Error("run_reaper_scan_failed", "error", err)
		return
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			s.logger().Error("run_reaper_scan_failed", "error", err)
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, workspaceID := range ids {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.ReapWorkspace(ctx, workspaceID); err != nil {
			s.logger().Error("run_reaper_failed", "error", err, "workspace_id", workspaceID)
		}
	}
}
