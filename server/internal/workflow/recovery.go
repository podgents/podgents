package workflow

import (
	"context"
	"encoding/json"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// reconcileInterrupted resumes runs whose owner process exited while budget remains, and
// concludes runs that detached or exhausted their budget. Queued runs stranded by a restart
// before execution began are also re-dispatched.
func (s *Service) reconcileInterrupted(ctx context.Context) {
	s.resumeOrphanedRuns(ctx)

	grace := s.opts.RunTimeout + 5*time.Minute
	type orphan struct{ workspaceID, runID string }
	orphans, err := sqlkit.QueryAllCap(ctx, s.pool, 20, `
		SELECT workspace_id::text, id::text FROM workflow_runs
		WHERE status = 'running'
		  AND (
		      (detached_at IS NOT NULL AND (lease_expires_at IS NULL OR lease_expires_at <= now()))
		      OR (lease_expires_at IS NOT NULL AND lease_expires_at <= now()
		          AND `+budgetStart+` <= now() - make_interval(secs => $1))
		      OR (lease_expires_at IS NULL AND NOT `+waitingGate+` AND `+budgetStart+` < now() - make_interval(secs => $2))
		  )
		ORDER BY started_at LIMIT 20`, func(r sqlkit.Scanner) (orphan, error) {
		var item orphan
		err := r.Scan(&item.workspaceID, &item.runID)
		return item, err
	}, s.opts.RunTimeout.Seconds(), grace.Seconds())
	if err != nil {
		s.logger().Error("workflow_run_recovery_failed", "error", err)
		return
	}
	for _, item := range orphans {
		s.settleInterrupted(ctx, item.workspaceID, item.runID)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE workflow_runs
		SET status = 'failed', error = 'run_never_started', finished_at = now(),
		    lease_owner = '', lease_expires_at = NULL
		WHERE status = 'queued' AND started_at IS NULL AND created_at < now() - interval '1 hour'`); err != nil {
		s.logger().Error("workflow_queue_recovery_failed", "error", err)
	}
	s.resumeOrphanedQueued(ctx)
}

type runCandidate struct {
	workspaceID, workflowID, runID string
}

func scanRunCandidate(r sqlkit.Scanner) (runCandidate, error) {
	var item runCandidate
	err := r.Scan(&item.workspaceID, &item.workflowID, &item.runID)
	return item, err
}

// resumeOrphanedRuns claims running workflow executions whose lease expired while time
// remains in their RunTimeout budget and resumes them from persisted step state. A
// concurrency slot is acquired before claiming the lease so a full pool never leaves a
// claimed lease unrenewed while waiting for capacity.
func (s *Service) resumeOrphanedRuns(ctx context.Context) {
	if s.isShuttingDown() {
		return
	}
	candidates, err := sqlkit.QueryAllCap(ctx, s.pool, 20, `
		SELECT workspace_id::text, workflow_id::text, id::text
		FROM workflow_runs
		WHERE status = 'running'
		  AND detached_at IS NULL
		  AND lease_expires_at IS NOT NULL
		  AND lease_expires_at <= now()
		  AND `+budgetStart+` > now() - make_interval(secs => $1)
		ORDER BY started_at LIMIT 20`, scanRunCandidate, s.opts.RunTimeout.Seconds())
	if err != nil {
		s.logger().Error("workflow_run_resume_scan_failed", "error", err)
		return
	}
	for _, item := range candidates {
		if s.isRunActive(item.runID) {
			continue
		}
		if !s.tryAcquireSlot() {
			return
		}
		leaseToken := s.newLeaseToken()
		tag, err := s.pool.Exec(ctx, `
			UPDATE workflow_runs
			SET lease_owner = $2, lease_expires_at = now() + make_interval(secs => $3)
			WHERE workspace_id = $1 AND id = $4
			  AND status = 'running' AND detached_at IS NULL
			  AND lease_expires_at IS NOT NULL AND lease_expires_at <= now()`,
			item.workspaceID, leaseToken, s.opts.LeaseTTL.Seconds(), item.runID)
		if err != nil {
			<-s.slots
			s.logger().Error("workflow_run_resume_claim_failed", "run_id", item.runID, "error", err)
			continue
		}
		if tag.RowsAffected() != 1 {
			<-s.slots
			continue
		}
		s.logger().Info("workflow_run_resuming", "run_id", item.runID, "workflow_id", item.workflowID)
		s.launchResume(item.runID, item.workflowID, item.workspaceID, leaseToken)
	}
}

// resumeOrphanedQueued launches queued runs that were persisted just before a restart and
// never reached execute. execute claims queued -> running atomically, so duplicate launches
// are harmless.
func (s *Service) resumeOrphanedQueued(ctx context.Context) {
	if s.isShuttingDown() {
		return
	}
	items, err := sqlkit.QueryAllCap(ctx, s.pool, 20, `
		SELECT workspace_id::text, workflow_id::text, id::text
		FROM workflow_runs
		WHERE status = 'queued'
		  AND (started_at IS NOT NULL OR created_at < now() - make_interval(secs => $1))
		ORDER BY created_at LIMIT 20`, scanRunCandidate, queuedRecoveryAge.Seconds())
	if err != nil {
		s.logger().Error("workflow_queued_resume_scan_failed", "error", err)
		return
	}
	for _, item := range items {
		s.launchExecute(item.runID, item.workflowID, item.workspaceID)
	}
}

// openStep is a step record left running by the lost execution.
type openStep struct {
	id, stepID, parentID, kind, workItemID string
}

// settleInterrupted closes one orphaned run from its final step. The step must be the
// recipe's last root step: that is the only position where nothing is left to execute,
// so the outcome can be adopted instead of re-running work that already happened.
func (s *Service) settleInterrupted(ctx context.Context, workspaceID, runID string) {
	var definition []byte
	var startedAt time.Time
	var detached bool
	if err := s.pool.QueryRow(ctx, `
		SELECT coalesce(definition, '{}'::jsonb), `+budgetStart+`, detached_at IS NOT NULL
		FROM workflow_runs
		WHERE workspace_id = $1 AND id = $2 AND status = 'running'`, workspaceID, runID).
		Scan(&definition, &startedAt, &detached); err != nil {
		if !sqlkit.IsNotFound(err) {
			s.logger().Error("workflow_run_settle_failed", "run_id", runID, "error", err)
		}
		return
	}
	open, err := sqlkit.QueryAllCap(ctx, s.pool, 2, `
		SELECT id::text, step_id, coalesce(parent_step_id, ''), kind, coalesce(work_item_id::text, '')
		FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2 AND status = 'running'
		ORDER BY created_at`, func(r sqlkit.Scanner) (openStep, error) {
		var item openStep
		err := r.Scan(&item.id, &item.stepID, &item.parentID, &item.kind, &item.workItemID)
		return item, err
	}, workspaceID, runID)
	if err != nil {
		s.logger().Error("workflow_run_settle_failed", "run_id", runID, "error", err)
		return
	}
	reason := interruptReason(detached)
	if len(open) != 1 {
		s.interruptRun(ctx, runID, open, reason)
		return
	}
	step := open[0]
	if step.parentID != "" || step.workItemID == "" ||
		(step.kind != StepAgent && step.kind != StepHandoff) || !lastRootStep(definition, step.stepID) {
		s.interruptRun(ctx, runID, open, reason)
		return
	}
	pending, active, runs, err := s.chainState(ctx, workspaceID, step.workItemID)
	if err != nil {
		s.logger().Error("workflow_run_settle_failed", "run_id", runID, "error", err)
		return
	}
	if pending > 0 || active > 0 {
		if time.Since(startedAt) <= 2*s.opts.RunTimeout {
			return
		}
		s.interruptRun(ctx, runID, open, "run_never_settled")
		return
	}
	if runs == 0 {
		s.finishStep(step.id, StatusFailed, "", "workflow: no agent was triggered", time.Time{})
		s.finishRun(ctx, runID, "", StatusFailed, "", "workflow: no agent was triggered", time.Time{})
		return
	}
	endedAt := s.chainEndedAt(ctx, workspaceID, step.workItemID)
	output, failure := s.collectRuns(ctx, workspaceID, step.workItemID)
	if failure != nil {
		s.finishStep(step.id, StatusFailed, "", errorText(failure), endedAt)
		s.finishRun(ctx, runID, "", StatusFailed, "", errorText(failure), endedAt)
		return
	}
	s.finishStep(step.id, StatusSucceeded, output, "", endedAt)
	s.finishRun(ctx, runID, "", StatusSucceeded, output, "", endedAt)
}

// interruptRun closes a run whose work cannot be adopted because the process stopped mid-recipe.
func (s *Service) interruptRun(ctx context.Context, runID string, steps []openStep, reason string) {
	if len(steps) > 0 {
		ids := make([]string, len(steps))
		for i, step := range steps {
			ids[i] = step.id
		}
		s.finishStepsWithLease(ids, StatusFailed, "", reason, time.Time{}, "")
	}
	s.finishRun(ctx, runID, "", StatusFailed, "", reason, time.Time{})
	s.logger().Info("workflow_run_interrupted", "run_id", runID, "reason", reason)
}

// chainEndedAt returns the timestamp when the last run in a settled chain finished.
func (s *Service) chainEndedAt(ctx context.Context, workspaceID, workID string) time.Time {
	endedAt, err := sqlkit.QueryScalar[*time.Time](ctx, s.pool, chainRunsCTE+`
		SELECT max(r.updated_at)
		FROM runs r
		JOIN chain_runs cr ON cr.id = r.id
		WHERE r.workspace_id = $1`, workspaceID, workID)
	if err != nil || endedAt == nil {
		return time.Time{}
	}
	return *endedAt
}

func interruptReason(detached bool) string {
	if detached {
		return "run_timed_out"
	}
	return "control_plane_restarted"
}

// lastRootStep reports whether stepID is the recipe's final root step.
func lastRootStep(definition []byte, stepID string) bool {
	var pinned runDefinition
	if err := json.Unmarshal(definition, &pinned); err != nil || len(pinned.Steps) == 0 {
		return false
	}
	return pinned.Steps[len(pinned.Steps)-1].ID == stepID
}
