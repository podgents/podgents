package workflow

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return unavailable()
	}
	if groupID == "" {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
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
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return unavailable()
		}
		ids = append(ids, id)
	}
	if rows.Err() != nil {
		rows.Close()
		return unavailable()
	}
	rows.Close()
	for _, workflowID := range ids {
		if err := s.startEventRun(ctx, workspaceID, workflowID, topicID, event, eventKey, open); err != nil {
			s.logger().Warn("workflow_event_start_failed",
				"workflow_id", workflowID, "event", event, "error", err)
		}
	}
	return nil
}

func (s *Service) startEventRun(ctx context.Context, workspaceID, workflowID, topicID, event, eventKey string, open bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var fireID string
	err = tx.QueryRow(ctx, `
		INSERT INTO workflow_event_fires (workspace_id, workflow_id, event_key, event, topic_id, status)
		VALUES ($1, $2, $3, $4, $5, 'started')
		ON CONFLICT (workflow_id, event_key) DO NOTHING
		RETURNING id::text`, workspaceID, workflowID, eventKey, event, topicID).Scan(&fireID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return unavailable()
	}
	if !open {
		if _, err := tx.Exec(ctx, `UPDATE workflow_event_fires
			SET status = 'skipped_round_ended', reason = 'round_ended' WHERE id = $1`, fireID); err != nil {
			return unavailable()
		}
		return tx.Commit(ctx)
	}
	var createdBy string
	err = tx.QueryRow(ctx, `
		SELECT created_by::text FROM workflows
		WHERE workspace_id = $1 AND id = $2 AND enabled AND deleted_at IS NULL AND archived_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM work_groups g
		                  WHERE g.id = workflows.work_group_id
		                    AND g.workspace_id = workflows.workspace_id
		                    AND g.archived_at IS NOT NULL)`,
		workspaceID, workflowID).Scan(&createdBy)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, updateErr := tx.Exec(ctx, `UPDATE workflow_event_fires
			SET status = 'failed', reason = 'workflow_unavailable' WHERE id = $1`, fireID); updateErr != nil {
			return unavailable()
		}
		return tx.Commit(ctx)
	}
	if err != nil {
		return unavailable()
	}
	allowed, err := canSpeakInTopic(ctx, tx, workspaceID, topicID, createdBy)
	if err != nil {
		return err
	}
	if !allowed {
		if _, err := tx.Exec(ctx, `UPDATE workflow_event_fires
			SET status = 'skipped_identity', reason = 'creator_not_participant' WHERE id = $1`, fireID); err != nil {
			return unavailable()
		}
		return tx.Commit(ctx)
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workflow_runs
		WHERE workflow_id = $1 AND status IN ('queued', 'running'))`, workflowID).Scan(&active); err != nil {
		return unavailable()
	}
	if active {
		if _, err := tx.Exec(ctx, `UPDATE workflow_event_fires
			SET status = 'skipped_active', reason = 'run_active' WHERE id = $1`, fireID); err != nil {
			return unavailable()
		}
		return tx.Commit(ctx)
	}

	var runID string
	err = tx.QueryRow(ctx, `
		INSERT INTO workflow_runs (
			workspace_id, workflow_id, status, trigger, created_by, topic_id, definition_version, definition
		)
		SELECT $1, $2, 'queued', 'event', w.created_by, $3, w.version,
		       jsonb_build_object(
		           'name', w.name,
		           'work_group_id', coalesce(w.work_group_id::text, ''),
		           'hide_topic', w.hide_topic,
		           'steps', w.steps
		       )
		FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.enabled AND w.deleted_at IS NULL
		  AND w.archived_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM work_groups g
		                  WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
		                    AND g.archived_at IS NOT NULL)
		RETURNING id::text`, workspaceID, workflowID, topicID).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, updateErr := tx.Exec(ctx, `UPDATE workflow_event_fires
			SET status = 'failed', reason = 'workflow_unavailable' WHERE id = $1`, fireID); updateErr != nil {
			return unavailable()
		}
		return tx.Commit(ctx)
	}
	if err != nil {
		return unavailable()
	}
	if _, err := tx.Exec(ctx, `UPDATE workflow_event_fires SET run_id = $2 WHERE id = $1`, fireID, runID); err != nil {
		return unavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return unavailable()
	}
	go s.execute(runID, workflowID, workspaceID)
	return nil
}

// StartAutomation launches a workflow from a routing decision in the current
// topic. The decision and the run are linked so a repeated request reuses the
// same run.
func (s *Service) StartAutomation(ctx context.Context, workspaceID, topicID, workflowID, decisionID string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var existing string
	err = tx.QueryRow(ctx, `SELECT coalesce(workflow_run_id::text, '')
		FROM topic_routing_decisions
		WHERE workspace_id = $1 AND topic_id = $2 AND id = $3 FOR UPDATE`,
		workspaceID, topicID, decisionID).Scan(&existing)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", notFound()
	}
	if err != nil {
		return "", unavailable()
	}
	if existing != "" {
		return existing, nil
	}
	var groupID string
	if err := tx.QueryRow(ctx, `SELECT coalesce(group_id::text, '') FROM topics
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, topicID).Scan(&groupID); err != nil {
		return "", unavailable()
	}
	var workflowGroup, createdBy string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(work_group_id::text, ''), created_by::text FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.enabled AND w.deleted_at IS NULL
		  AND w.archived_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM work_groups g
		                  WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
		                    AND g.archived_at IS NOT NULL)`,
		workspaceID, workflowID).Scan(&workflowGroup, &createdBy); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", conflict("automation_unavailable")
		}
		return "", unavailable()
	}
	if workflowGroup != "" && workflowGroup != groupID {
		return "", conflict("automation_unavailable")
	}
	allowed, err := canSpeakInTopic(ctx, tx, workspaceID, topicID, createdBy)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", conflict("automation_identity_unavailable")
	}
	var runID string
	err = tx.QueryRow(ctx, `
		INSERT INTO workflow_runs (
			workspace_id, workflow_id, status, trigger, created_by, topic_id, definition_version, definition
		)
		SELECT $1, $2, 'queued', 'handoff', w.created_by, $3, w.version,
		       jsonb_build_object(
		           'name', w.name,
		           'work_group_id', coalesce(w.work_group_id::text, ''),
		           'hide_topic', w.hide_topic,
		           'steps', w.steps
		       )
		FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.enabled AND w.deleted_at IS NULL
		  AND w.archived_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM work_groups g
		                  WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
		                    AND g.archived_at IS NOT NULL)
		RETURNING id::text`, workspaceID, workflowID, topicID).Scan(&runID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return "", conflict("workflow_run_active")
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return "", conflict("automation_unavailable")
		}
		return "", unavailable()
	}
	if _, err := tx.Exec(ctx, `UPDATE topic_routing_decisions SET workflow_run_id = $2 WHERE id = $1`,
		decisionID, runID); err != nil {
		return "", unavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return "", unavailable()
	}
	go s.execute(runID, workflowID, workspaceID)
	return runID, nil
}

// canSpeakInTopic checks the workflow creator's identity before a run starts:
// public topics need a workspace member, private topics need a participant.
func canSpeakInTopic(ctx context.Context, tx pgx.Tx, workspaceID, topicID, userID string) (bool, error) {
	var visibility string
	if err := tx.QueryRow(ctx, `SELECT visibility FROM topics
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, topicID).Scan(&visibility); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, unavailable()
	}
	var allowed bool
	if visibility == "public" {
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
			workspaceID, userID).Scan(&allowed)
		if err != nil {
			return false, unavailable()
		}
		return allowed, nil
	}
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM topic_participants
		WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = 'user'
		  AND participant_id = $3 AND removed_at IS NULL)`,
		workspaceID, topicID, userID).Scan(&allowed)
	if err != nil {
		return false, unavailable()
	}
	return allowed, nil
}
