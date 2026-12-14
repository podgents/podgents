package topic

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// AutomationLink binds a workflow step to its dispatch before commit. A terminal
// routing decision has a decision ID but no work item. Errors abort the dispatch.
type AutomationLink func(tx pgx.Tx, topicID, workItemID, decisionID string) error

func (s *Service) linkAutomationMessageTx(ctx context.Context, tx pgx.Tx, workspaceID string, msg Message, link AutomationLink) error {
	if len(msg.Mentions) != 1 {
		return invalid("mentions", "automation_target_required")
	}
	work, found, err := s.workBySourceKey(ctx, tx, workspaceID, msg.TopicID, msg.Mentions[0], "message:"+msg.ID)
	if err != nil {
		return err
	}
	if !found {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "automation_work_missing"})
	}
	return link(tx, msg.TopicID, work.ID, "")
}

// Cancelling automation work that nobody wants anymore.
//
// An automation message creates a pending work item like any other trigger, and the dispatcher
// claims it whenever the machine has capacity. Nothing in that path knows whether the recipe that
// produced the message is still relevant, so a request queued while the machine was busy would
// start hours later — after the recipe was archived, deleted, or its run cancelled. The two
// methods here close that gap: the run package calls the first while reaping (before it claims),
// and the workflow package calls the second when a recipe stops.
//
// Both read the same link: an automation trigger's message carries meta.automation_run_id, the same
// value automationRunForSource follows when it refuses recursion. Only `pending` items are touched.
// A claimed item belongs to an attempt that is already running, and stopping that is a human
// decision made per run, not a side effect of stopping a schedule.

// CancelOrphanAutomationWorkTx cancels pending automation work that cannot run as intended any
// more: its workflow run was cancelled or failed, or it waited past olderThan (zero disables the
// expiry check). It returns how many items were cancelled.
//
// Expiry belongs here rather than in a separate sweeper: the claim transaction reaps before it
// claims, so a machine that comes back after a long absence drops its stale backlog instead of
// executing it all at once.
func (s *Service) CancelOrphanAutomationWorkTx(ctx context.Context, tx pgx.Tx, workspaceID string, olderThan time.Time) (int, error) {
	now := s.now()
	var cancelled int
	err := tx.QueryRow(ctx, `
		WITH cancelled AS (
			UPDATE topic_work_items w
			SET state = 'cancelled', completed_at = $2
			WHERE w.workspace_id = $1 AND w.state = 'pending'
			  AND w.triggers && ARRAY['automation']::text[]
			  AND (
			      EXISTS (
			          SELECT 1 FROM topic_messages m
			          JOIN workflow_runs wr ON wr.workspace_id = m.workspace_id
			                               AND wr.id::text = m.meta->>'automation_run_id'
			          WHERE m.workspace_id = w.workspace_id AND m.id = w.trigger_message_id
			            AND (wr.status IN ('cancelled', 'failed')
			                 OR ($3::timestamptz IS NOT NULL AND w.created_at < $3))
			      )
			      OR EXISTS (
			          SELECT 1 FROM workflow_runs wr
			          WHERE wr.workspace_id = w.workspace_id
			            AND w.source_event_key LIKE ('automation_run:' || wr.id::text || ':%')
			            AND (wr.status IN ('cancelled', 'failed')
			                 OR ($3::timestamptz IS NOT NULL AND w.created_at < $3))
			      )
			  )
			RETURNING w.id
		), updated_wakeups AS (
			UPDATE agent_bot_wakeups bw
			SET status = 'cancelled', reason = 'automation_cancelled', finished_at = $2
			WHERE bw.workspace_id = $1 AND bw.work_item_id IN (SELECT id FROM cancelled)
			  AND bw.status = 'queued'
		)
		SELECT count(*) FROM cancelled`,
		workspaceID, now, expiryCutoff(olderThan)).Scan(&cancelled)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return cancelled, nil
}

// CancelWorkflowWorkTx cancels the pending automation work one recipe already created, so
// archiving or deleting it stops what it queued instead of only stopping the next schedule tick.
func (s *Service) CancelWorkflowWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workflowID string) (int, error) {
	now := s.now()
	var cancelled int
	err := tx.QueryRow(ctx, `
		WITH cancelled AS (
			UPDATE topic_work_items w
			SET state = 'cancelled', completed_at = $2
			WHERE w.workspace_id = $1 AND w.state = 'pending'
			  AND w.triggers && ARRAY['automation']::text[]
			  AND (
			      EXISTS (
			          SELECT 1 FROM topic_messages m
			          JOIN workflow_runs wr ON wr.workspace_id = m.workspace_id
			                               AND wr.id::text = m.meta->>'automation_run_id'
			          WHERE m.workspace_id = w.workspace_id AND m.id = w.trigger_message_id
			            AND wr.workflow_id = $3::uuid
			      )
			      OR EXISTS (
			          SELECT 1 FROM workflow_runs wr
			          WHERE wr.workspace_id = w.workspace_id
			            AND wr.workflow_id = $3::uuid
			            AND w.source_event_key LIKE ('automation_run:' || wr.id::text || ':%')
			      )
			  )
			RETURNING w.id
		), updated_wakeups AS (
			UPDATE agent_bot_wakeups bw
			SET status = 'cancelled', reason = 'automation_stopped', finished_at = $2
			WHERE bw.workspace_id = $1 AND bw.work_item_id IN (SELECT id FROM cancelled)
			  AND bw.status = 'queued'
		)
		SELECT count(*) FROM cancelled`,
		workspaceID, now, workflowID).Scan(&cancelled)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return cancelled, nil
}

// expiryCutoff turns "no expiry configured" into a NULL cutoff so the SQL comparison stays a single
// statement instead of branching on configuration.
func expiryCutoff(olderThan time.Time) any {
	if olderThan.IsZero() {
		return nil
	}
	return olderThan
}
