package workflow

import (
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/topic"
)

// Each visit to a step, including a nested loop iteration, has its own durable row.
func (ex *execution) dispatchKey(recordID string) string {
	return fmt.Sprintf("automation_run:%s:step:%s", ex.run.ID, recordID)
}

// linkDispatch runs in the topic writer's transaction. Locking the run serializes
// publication with lease takeover: a successor either sees the complete binding
// or the stale writer rolls back the topic, message, decision and work together.
func (ex *execution) linkDispatch(recordID string, workID *string) topic.AutomationLink {
	return func(tx pgx.Tx, topicID, workItemID, decisionID string) error {
		tag, err := tx.Exec(ex.ctx, `
			WITH owned AS (
				UPDATE workflow_runs SET topic_id = $3
				WHERE workspace_id = $1 AND id = $2 AND status = 'running'
				  AND lease_owner = $4 AND lease_expires_at > clock_timestamp()
				  AND (topic_id IS NULL OR topic_id = $3)
				RETURNING id
			)
			UPDATE workflow_run_steps s
			SET work_item_id = NULLIF($6, '')::uuid, decision_id = NULLIF($7, '')::uuid
			FROM owned
			WHERE s.workspace_id = $1 AND s.run_id = owned.id AND s.id = $5 AND s.status = 'running'
			  AND (s.work_item_id IS NULL OR s.work_item_id = NULLIF($6, '')::uuid)
			  AND (s.decision_id IS NULL OR s.decision_id = NULLIF($7, '')::uuid)`,
			ex.run.WorkspaceID, ex.run.ID, topicID, ex.leaseToken, recordID, workItemID, decisionID)
		if err != nil {
			return unavailable()
		}
		if tag.RowsAffected() != 1 {
			return errLostLease
		}
		if workID != nil {
			*workID = workItemID
		}
		return nil
	}
}
