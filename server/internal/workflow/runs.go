package workflow

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// RunNow queues a manual execution. The HTTP request returns immediately; the engine runs
// in the background and streams progress through the run record.
func (s *Service) RunNow(ctx context.Context, workspaceID, workflowID, userID string) (Run, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Run{}, err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return Run{}, err
	}
	if !manage {
		return Run{}, forbidden("not_workflow_manager")
	}
	var archived, groupArchived bool
	if err := s.pool.QueryRow(ctx, `
		SELECT w.archived_at IS NOT NULL,
		       EXISTS (SELECT 1 FROM work_groups g
		               WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
		                 AND g.archived_at IS NOT NULL)
		FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL`,
		workspaceID, workflowID).Scan(&archived, &groupArchived); err != nil {
		if sqlkit.IsNotFound(err) {
			return Run{}, notFound()
		}
		return Run{}, unavailable()
	}
	if archived {
		return Run{}, conflict("workflow_archived")
	}
	if groupArchived {
		return Run{}, conflict("work_group_archived")
	}
	run, err := s.createRun(ctx, workspaceID, workflowID, "manual", userID)
	if err != nil {
		return Run{}, err
	}
	s.launchExecute(run.ID, workflowID, workspaceID)
	return run, nil
}

func (s *Service) createRun(ctx context.Context, workspaceID, workflowID, trigger, userID string) (Run, error) {
	run, err := sqlkit.QueryOne(ctx, s.pool, `
		INSERT INTO workflow_runs (workspace_id, workflow_id, status, trigger, created_by, definition_version, definition)
		SELECT $1, $2, 'queued', $3, $4, w.version, `+workflowDefinitionJSON+`
		FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL
		RETURNING id::text, workspace_id::text, workflow_id::text, status, trigger,
		          input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		          definition_version, definition, created_at, started_at, finished_at`,
		scanRun, workspaceID, workflowID, trigger, userID)
	if err != nil {
		if sqlkit.IsUniqueViolation(err) {
			return Run{}, conflict("workflow_run_active")
		}
		if sqlkit.IsNotFound(err) {
			return Run{}, notFound()
		}
		return Run{}, unavailable()
	}
	_, _ = s.pool.Exec(ctx, `UPDATE workflows SET last_run_at = now() WHERE workspace_id = $1 AND id = $2`,
		workspaceID, workflowID)
	return run, nil
}

// ListRuns returns recent executions newest first, without per-step traces.
func (s *Service) ListRuns(ctx context.Context, workspaceID, workflowID, viewerID string, limit int) ([]Run, error) {
	if _, err := s.Get(ctx, workspaceID, workflowID, viewerID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, workspace_id::text, workflow_id::text, `+runStatus+`, trigger,
		       input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		       definition_version, '{}'::jsonb, created_at, started_at, finished_at
		FROM workflow_runs
		WHERE workspace_id = $1 AND workflow_id = $2
		  AND `+gateVisible+`
		ORDER BY created_at DESC LIMIT $3`, scanRun, workspaceID, workflowID, limit, viewerID)
	if err != nil {
		return nil, unavailable()
	}
	return items, nil
}

// GetRun returns one execution with its step trace.
func (s *Service) GetRun(ctx context.Context, workspaceID, workflowID, runID, viewerID string) (Run, error) {
	return s.getRun(ctx, workspaceID, workflowID, runID, viewerID, nil)
}

func (s *Service) getRun(ctx context.Context, workspaceID, workflowID, runID, viewerID string, limit *int) (Run, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return Run{}, err
	}
	if _, err := uuid.Parse(workflowID); err != nil {
		return Run{}, notFound()
	}
	if _, err := uuid.Parse(runID); err != nil {
		return Run{}, notFound()
	}
	// Read access, status and trace against one snapshot so a concurrent gate
	// submission cannot split the run header from its step trace.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Run{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	run, err := sqlkit.QueryOne(ctx, tx, `
		SELECT id::text, workspace_id::text, workflow_id::text, `+runStatus+`, trigger,
		       input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		       definition_version, CASE WHEN $5 THEN definition ELSE '{}'::jsonb END, created_at, started_at, finished_at
		FROM workflow_runs
		WHERE workspace_id = $1 AND workflow_id = $2 AND id = $3 AND `+gateVisible,
		scanRun, workspaceID, workflowID, runID, viewerID, limit != nil)
	if sqlkit.IsNotFound(err) {
		return Run{}, notFound()
	}
	if err != nil {
		return Run{}, unavailable()
	}
	steps, err := sqlkit.QueryAll(ctx, tx, `
		SELECT id::text, step_id, parent_step_id, kind, status, iteration, input, output, error,
		       coalesce(decision_id::text, ''), created_at, started_at, finished_at
		FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2
		ORDER BY created_at LIMIT $3`, scanRunStep, workspaceID, runID, limit)
	if err != nil {
		return Run{}, unavailable()
	}
	run.Steps = steps
	return run, nil
}

func scanRun(row sqlkit.Scanner) (Run, error) {
	var item Run
	var definition []byte
	if err := row.Scan(&item.ID, &item.WorkspaceID, &item.WorkflowID, &item.Status, &item.Trigger,
		&item.Input, &item.Output, &item.Error, &item.TopicID, &item.CreatedBy,
		&item.DefinitionVersion, &definition, &item.CreatedAt,
		&item.StartedAt, &item.FinishedAt); err != nil {
		return Run{}, err
	}
	item.Definition = definition
	item.CreatedAt = item.CreatedAt.UTC()
	item.StartedAt = utcPtr(item.StartedAt)
	item.FinishedAt = utcPtr(item.FinishedAt)
	return item, nil
}

func scanRunStep(row sqlkit.Scanner) (RunStep, error) {
	var step RunStep
	if err := row.Scan(&step.ID, &step.StepID, &step.ParentStepID, &step.Kind, &step.Status,
		&step.Iteration, &step.Input, &step.Output, &step.Error, &step.DecisionID, &step.CreatedAt,
		&step.StartedAt, &step.FinishedAt); err != nil {
		return RunStep{}, err
	}
	step.CreatedAt = step.CreatedAt.UTC()
	step.StartedAt = utcPtr(step.StartedAt)
	step.FinishedAt = utcPtr(step.FinishedAt)
	if step.Kind == StepHumanGate {
		step.readGate()
	}
	return step, nil
}
