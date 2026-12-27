package workflow

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// TopicEvent starts every enabled event recipe bound to the topic's work group.
// The event is deduplicated per workflow, and a workflow with an active run
// records a skipped fire instead of stacking another execution.
func (s *Service) TopicEvent(ctx context.Context, workspaceID, topicID, event, eventKey string) error {
	if eventKey == "" {
		return nil
	}
	var groupID string
	var open bool
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(t.group_id::text, ''),
		       EXISTS(SELECT 1 FROM topic_rounds r
		              WHERE r.workspace_id = t.workspace_id AND r.topic_id = t.id AND r.state = 'open')
		FROM topics t
		WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
		workspaceID, topicID).Scan(&groupID, &open)
	if sqlkit.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return unavailable()
	}
	if groupID == "" {
		return nil
	}
	ids, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT id::text FROM workflows
		WHERE workspace_id = $1 AND enabled AND deleted_at IS NULL AND archived_at IS NULL
		  AND work_group_id = $2
		  AND trigger->>'kind' = 'event' AND trigger->>'event' = $3
		  AND NOT EXISTS (SELECT 1 FROM work_groups g
		                  WHERE g.id = workflows.work_group_id
		                    AND g.workspace_id = workflows.workspace_id
		                    AND g.archived_at IS NOT NULL)
		ORDER BY created_at`, workspaceID, groupID, event)
	if err != nil {
		return unavailable()
	}
	for _, workflowID := range ids {
		if err := s.startEventRun(ctx, workspaceID, workflowID, topicID, event, eventKey, open); err != nil {
			s.logger().Warn("workflow_event_start_failed",
				"workflow_id", workflowID, "event", event, "error", err)
		}
	}
	return nil
}

func (s *Service) startEventRun(ctx context.Context, workspaceID, workflowID, topicID, event, eventKey string, open bool) error {
	runID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		fireID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO workflow_event_fires (workspace_id, workflow_id, event_key, event, topic_id, status)
			VALUES ($1, $2, $3, $4, $5, 'started')
			ON CONFLICT (workflow_id, event_key) DO NOTHING
			RETURNING id::text`, workspaceID, workflowID, eventKey, event, topicID)
		if sqlkit.IsNotFound(err) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if !open {
			_, err := tx.Exec(ctx, `UPDATE workflow_event_fires
				SET status = 'skipped_round_ended', reason = 'round_ended' WHERE id = $1`, fireID)
			return "", err
		}
		// Lock the workflow before the active-run index, as in handoff and scheduling.
		createdBy, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT created_by::text FROM workflows
			WHERE workspace_id = $1 AND id = $2 AND enabled AND deleted_at IS NULL AND archived_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM work_groups g
			                  WHERE g.id = workflows.work_group_id
			                    AND g.workspace_id = workflows.workspace_id
			                    AND g.archived_at IS NOT NULL)
			FOR NO KEY UPDATE OF workflows`,
			workspaceID, workflowID)
		if sqlkit.IsNotFound(err) {
			_, updateErr := tx.Exec(ctx, `UPDATE workflow_event_fires
				SET status = 'failed', reason = 'workflow_unavailable' WHERE id = $1`, fireID)
			return "", updateErr
		}
		if err != nil {
			return "", err
		}
		allowed, err := canSpeakInTopic(ctx, tx, workspaceID, topicID, createdBy)
		if err != nil {
			return "", err
		}
		if !allowed {
			_, err := tx.Exec(ctx, `UPDATE workflow_event_fires
				SET status = 'skipped_identity', reason = 'creator_not_participant' WHERE id = $1`, fireID)
			return "", err
		}
		active, err := sqlkit.QueryScalar[bool](ctx, tx, `SELECT EXISTS(SELECT 1 FROM workflow_runs
			WHERE workflow_id = $1 AND status IN ('queued', 'running'))`, workflowID)
		if err != nil {
			return "", err
		}
		if active {
			_, err := tx.Exec(ctx, `UPDATE workflow_event_fires
				SET status = 'skipped_active', reason = 'run_active' WHERE id = $1`, fireID)
			return "", err
		}
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO workflow_runs (
				workspace_id, workflow_id, status, trigger, created_by, topic_id, definition_version, definition
			)
			SELECT $1, $2, 'queued', 'event', w.created_by, $3, w.version, `+workflowDefinitionJSON+`
			FROM workflows w
			WHERE w.workspace_id = $1 AND w.id = $2 AND w.enabled AND w.deleted_at IS NULL
			  AND w.archived_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM work_groups g
			                  WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
			                    AND g.archived_at IS NOT NULL)
			RETURNING id::text`, workspaceID, workflowID, topicID)
		if sqlkit.IsNotFound(err) {
			_, updateErr := tx.Exec(ctx, `UPDATE workflow_event_fires
				SET status = 'failed', reason = 'workflow_unavailable' WHERE id = $1`, fireID)
			return "", updateErr
		}
		if err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE workflow_event_fires SET run_id = $2 WHERE id = $1`, fireID, id); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE workflows SET last_run_at = now() WHERE workspace_id = $1 AND id = $2`, workspaceID, workflowID); err != nil {
			return "", err
		}
		return id, nil
	})
	if err != nil {
		return mapUnavailable(err)
	}
	if runID != "" {
		s.launchExecute(runID, workflowID, workspaceID)
	}
	return nil
}

// StartAutomation launches a workflow from a routing decision in the current
// topic. The decision and the run are linked so a repeated request reuses the
// same run.
func (s *Service) StartAutomation(ctx context.Context, workspaceID, topicID, workflowID, decisionID string) (string, error) {
	type startResult struct {
		runID  string
		reused bool
	}
	res, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (startResult, error) {
		existing, err := sqlkit.QueryScalar[string](ctx, tx, `SELECT coalesce(workflow_run_id::text, '')
			FROM topic_routing_decisions
			WHERE workspace_id = $1 AND topic_id = $2 AND id = $3 FOR UPDATE`,
			workspaceID, topicID, decisionID)
		if sqlkit.IsNotFound(err) {
			return startResult{}, notFound()
		}
		if err != nil {
			return startResult{}, err
		}
		if existing != "" {
			return startResult{runID: existing, reused: true}, nil
		}
		groupID, err := sqlkit.QueryScalar[string](ctx, tx, `SELECT coalesce(group_id::text, '') FROM topics
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, topicID)
		if err != nil {
			return startResult{}, err
		}
		// Take the last_run_at update lock before contending for the active-run index.
		var workflowGroup, createdBy string
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(work_group_id::text, ''), created_by::text FROM workflows w
			WHERE w.workspace_id = $1 AND w.id = $2 AND w.enabled AND w.deleted_at IS NULL
			  AND w.archived_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM work_groups g
			                  WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
			                    AND g.archived_at IS NOT NULL)
			FOR NO KEY UPDATE OF w`,
			workspaceID, workflowID).Scan(&workflowGroup, &createdBy); err != nil {
			if sqlkit.IsNotFound(err) {
				return startResult{}, conflict("automation_unavailable")
			}
			return startResult{}, err
		}
		if workflowGroup != "" && workflowGroup != groupID {
			return startResult{}, conflict("automation_unavailable")
		}
		allowed, err := canSpeakInTopic(ctx, tx, workspaceID, topicID, createdBy)
		if err != nil {
			return startResult{}, err
		}
		if !allowed {
			return startResult{}, conflict("automation_identity_unavailable")
		}
		runID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO workflow_runs (
				workspace_id, workflow_id, status, trigger, created_by, topic_id, definition_version, definition
			)
			SELECT $1, $2, 'queued', 'handoff', w.created_by, $3, w.version, `+workflowDefinitionJSON+`
			FROM workflows w
			WHERE w.workspace_id = $1 AND w.id = $2 AND w.enabled AND w.deleted_at IS NULL
			  AND w.archived_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM work_groups g
			                  WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
			                    AND g.archived_at IS NOT NULL)
			RETURNING id::text`, workspaceID, workflowID, topicID)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return startResult{}, conflict("workflow_run_active")
			}
			if sqlkit.IsNotFound(err) {
				return startResult{}, conflict("automation_unavailable")
			}
			return startResult{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE topic_routing_decisions SET workflow_run_id = $2 WHERE id = $1`,
			decisionID, runID); err != nil {
			return startResult{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE workflows SET last_run_at = now() WHERE workspace_id = $1 AND id = $2`, workspaceID, workflowID); err != nil {
			return startResult{}, err
		}
		return startResult{runID: runID}, nil
	})
	if err != nil {
		return "", mapUnavailable(err)
	}
	if !res.reused {
		s.launchExecute(res.runID, workflowID, workspaceID)
	}
	return res.runID, nil
}

// canSpeakInTopic checks the workflow creator's identity before a run starts:
// public topics need a workspace member, private topics need a participant.
func canSpeakInTopic(ctx context.Context, tx pgx.Tx, workspaceID, topicID, userID string) (bool, error) {
	visibility, err := sqlkit.QueryScalar[string](ctx, tx, `SELECT visibility FROM topics
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, topicID)
	if sqlkit.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, unavailable()
	}
	if visibility == "public" {
		allowed, err := sqlkit.QueryScalar[bool](ctx, tx, `SELECT EXISTS(SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
			workspaceID, userID)
		if err != nil {
			return false, unavailable()
		}
		return allowed, nil
	}
	allowed, err := sqlkit.QueryScalar[bool](ctx, tx, `SELECT EXISTS(SELECT 1 FROM topic_participants
		WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = 'user'
		  AND participant_id = $3 AND removed_at IS NULL)`,
		workspaceID, topicID, userID)
	if err != nil {
		return false, unavailable()
	}
	return allowed, nil
}
