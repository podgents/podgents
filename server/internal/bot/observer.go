package bot

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// HandleEvent implements events.Observer to keep agent_bot_wakeups synchronized with run lifecycle
// transitions. Autonomous NO_REPLY turns settle directly as status='silent' with no chat message
// and no notification.
func (s *Service) HandleEvent(ctx context.Context, envelope v1.EventEnvelope) {
	if s == nil || s.pool == nil || envelope.Subject.RunID == "" {
		return
	}
	switch envelope.Type {
	case v1.EventRunQueued,
		v1.EventRunLeased,
		v1.EventRunStarted,
		v1.EventRunSucceeded,
		v1.EventRunNoReply,
		v1.EventRunFailed,
		v1.EventRunResultUnknown,
		v1.EventRunCancelled:
	default:
		return
	}

	obsCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()

	var workItemID, runState, failureReason string
	err := s.pool.QueryRow(obsCtx, `
		SELECT coalesce(work_item_id::text, ''), state, coalesce(failure_reason, '')
		FROM runs
		WHERE workspace_id = $1 AND id = $2`,
		envelope.WorkspaceID, envelope.Subject.RunID).Scan(&workItemID, &runState, &failureReason)
	if err != nil {
		return
	}

	now := s.now().UTC()
	var updated Wakeup
	switch envelope.Type {
	case v1.EventRunQueued:
		updated, err = scanWakeup(s.pool.QueryRow(obsCtx, `
			UPDATE agent_bot_wakeups
			SET run_id = coalesce(run_id, $3::uuid), status = 'queued'
			WHERE workspace_id = $1
			  AND (run_id = $3::uuid OR (work_item_id IS NOT NULL AND work_item_id = NULLIF($2, '')::uuid))
			  AND status IN ('queued', 'running')
			  AND (run_id IS NULL OR status <> 'queued')
			RETURNING `+wakeupColumns,
			envelope.WorkspaceID, workItemID, envelope.Subject.RunID))

	case v1.EventRunLeased, v1.EventRunStarted:
		updated, err = scanWakeup(s.pool.QueryRow(obsCtx, `
			UPDATE agent_bot_wakeups
			SET run_id = $3::uuid, status = 'running'
			WHERE workspace_id = $1
			  AND (run_id = $3::uuid OR (work_item_id IS NOT NULL AND work_item_id = NULLIF($2, '')::uuid))
			  AND status IN ('queued', 'running')
			  AND (run_id IS DISTINCT FROM $3::uuid OR status <> 'running')
			RETURNING `+wakeupColumns,
			envelope.WorkspaceID, workItemID, envelope.Subject.RunID))

	case v1.EventRunSucceeded:
		if envelope.Subject.AgentID != "" {
			s.maybeDistillRunTurn(envelope.WorkspaceID, envelope.Subject.AgentID, envelope.Subject.RunID, envelope.Causality.TraceID)
		}
		updated, err = scanWakeup(s.pool.QueryRow(obsCtx, `
			UPDATE agent_bot_wakeups
			SET run_id = $3::uuid, status = 'completed', finished_at = coalesce(finished_at, $4)
			WHERE workspace_id = $1
			  AND (run_id = $3::uuid OR (work_item_id IS NOT NULL AND work_item_id = NULLIF($2, '')::uuid))
			  AND status IN ('scheduled', 'queued', 'running')
			RETURNING `+wakeupColumns,
			envelope.WorkspaceID, workItemID, envelope.Subject.RunID, now))

	case v1.EventRunNoReply:
		updated, err = scanWakeup(s.pool.QueryRow(obsCtx, `
			UPDATE agent_bot_wakeups
			SET run_id = $3::uuid, status = 'silent', finished_at = coalesce(finished_at, $4)
			WHERE workspace_id = $1
			  AND (run_id = $3::uuid OR (work_item_id IS NOT NULL AND work_item_id = NULLIF($2, '')::uuid))
			  AND status IN ('scheduled', 'queued', 'running')
			RETURNING `+wakeupColumns,
			envelope.WorkspaceID, workItemID, envelope.Subject.RunID, now))

	case v1.EventRunFailed, v1.EventRunResultUnknown:
		// Ignore intermediate retryable or failover attempts that returned the run to queued.
		if runState == "queued" {
			return
		}
		reason := nonEmpty(failureReason, "run_failed")
		if envelope.Type == v1.EventRunResultUnknown {
			reason = nonEmpty(failureReason, "run_result_unknown")
		}
		updated, err = scanWakeup(s.pool.QueryRow(obsCtx, `
			UPDATE agent_bot_wakeups
			SET run_id = $3::uuid, status = 'failed', reason = $4, finished_at = coalesce(finished_at, $5)
			WHERE workspace_id = $1
			  AND (run_id = $3::uuid OR (work_item_id IS NOT NULL AND work_item_id = NULLIF($2, '')::uuid))
			  AND status IN ('scheduled', 'queued', 'running')
			RETURNING `+wakeupColumns,
			envelope.WorkspaceID, workItemID, envelope.Subject.RunID, reason, now))

	case v1.EventRunCancelled:
		updated, err = scanWakeup(s.pool.QueryRow(obsCtx, `
			UPDATE agent_bot_wakeups
			SET run_id = $3::uuid, status = 'cancelled', reason = 'run_cancelled', finished_at = coalesce(finished_at, $4)
			WHERE workspace_id = $1
			  AND (run_id = $3::uuid OR (work_item_id IS NOT NULL AND work_item_id = NULLIF($2, '')::uuid))
			  AND status IN ('scheduled', 'queued', 'running')
			RETURNING `+wakeupColumns,
			envelope.WorkspaceID, workItemID, envelope.Subject.RunID, now))
	}

	if envelope.Type == v1.EventRunSucceeded || envelope.Type == v1.EventRunNoReply {
		if envelope.Subject.AgentID != "" {
			s.ScheduleProactiveCompaction(envelope.WorkspaceID, envelope.Subject.AgentID)
		}
	}

	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		return
	}
	s.emitWakeupUpdated(obsCtx, envelope.WorkspaceID, systemSource(), updated, RequestMeta{
		TraceID: envelope.Causality.TraceID,
	})
}
