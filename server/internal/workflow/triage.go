package workflow

import (
	"context"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// PendingFailedRun summarizes an active automation whose most recent run failed.
type PendingFailedRun struct {
	RunID        string    `json:"run_id"`
	WorkflowID   string    `json:"workflow_id"`
	WorkflowName string    `json:"workflow_name"`
	TopicID      string    `json:"topic_id,omitempty"`
	Trigger      string    `json:"trigger"`
	Error        string    `json:"error,omitempty"`
	CanManage    bool      `json:"can_manage"`
	CreatedAt    time.Time `json:"created_at"`
	FinishedAt   time.Time `json:"finished_at"`
}

const (
	pendingFailureWindow       = 7 * 24 * time.Hour
	maxTriageWorkflowFailLimit = 1000
)

const pendingWorkflowFailuresFromWhere = `
		FROM workflows w
		JOIN workspace_members m ON m.workspace_id = w.workspace_id AND m.user_id = $2::uuid AND m.removed_at IS NULL
		CROSS JOIN LATERAL (
			SELECT wr.id, wr.topic_id, wr.trigger, wr.status, wr.error, wr.created_at, wr.finished_at, wr.triage_dismissed_at
			FROM workflow_runs wr
			WHERE wr.workspace_id = w.workspace_id AND wr.workflow_id = w.id
			ORDER BY wr.created_at DESC, wr.id DESC
			LIMIT 1
		) r
		WHERE w.workspace_id = $1
		  AND w.deleted_at IS NULL
		  AND w.archived_at IS NULL
		  AND r.status = 'failed'
		  AND r.triage_dismissed_at IS NULL
		  AND coalesce(r.finished_at, r.created_at) >= $3`

// ListPendingFailedRuns returns active automations whose latest execution failed within the recent triage window,
// along with the exact matching count before applying limit. Passing limit <= 0 returns only the exact count.
func (s *Service) ListPendingFailedRuns(ctx context.Context, workspaceID, viewerID string, limit int) ([]PendingFailedRun, int, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return nil, 0, err
	}
	if limit > maxTriageWorkflowFailLimit {
		limit = maxTriageWorkflowFailLimit
	}
	since := s.now().UTC().Add(-pendingFailureWindow)

	if limit <= 0 {
		total, err := sqlkit.QueryScalar[int](ctx, s.pool, `SELECT COUNT(*)::int `+pendingWorkflowFailuresFromWhere, workspaceID, viewerID, since)
		if err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return nil, total, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT
			r.id::text, w.id::text, w.name, coalesce(r.topic_id::text, ''),
			r.trigger, r.error,
			(w.created_by = $2::uuid OR m.role IN ('admin', 'superadmin')),
			r.created_at, coalesce(r.finished_at, r.created_at),
			COUNT(*) OVER()::int
		`+pendingWorkflowFailuresFromWhere+`
		ORDER BY coalesce(r.finished_at, r.created_at) DESC, r.id::text ASC
		LIMIT $4`, workspaceID, viewerID, since, limit)
	if err != nil {
		return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]PendingFailedRun, 0)
	total := 0
	for rows.Next() {
		var item PendingFailedRun
		if err := rows.Scan(
			&item.RunID, &item.WorkflowID, &item.WorkflowName, &item.TopicID,
			&item.Trigger, &item.Error, &item.CanManage, &item.CreatedAt, &item.FinishedAt,
			&total,
		); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.FinishedAt = item.FinishedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, total, nil
}

// DismissFailedRun marks a failed workflow run as dismissed from the triage inbox without altering its execution status.
func (s *Service) DismissFailedRun(ctx context.Context, workspaceID, workflowID, runID, userID string) error {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return err
	}
	if _, err := uuid.Parse(workflowID); err != nil {
		return notFound()
	}
	if _, err := uuid.Parse(runID); err != nil {
		return notFound()
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return err
	}
	if !manage {
		return forbidden("not_workflow_manager")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	var dismissedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT wr.status, wr.triage_dismissed_at
		FROM workflow_runs wr
		JOIN workflows w ON w.workspace_id = wr.workspace_id AND w.id = wr.workflow_id
		WHERE wr.workspace_id = $1 AND wr.workflow_id = $2 AND wr.id = $3 AND w.deleted_at IS NULL
		FOR UPDATE OF wr`, workspaceID, workflowID, runID).Scan(&status, &dismissedAt)
	if sqlkit.IsNotFound(err) {
		return notFound()
	}
	if err != nil {
		return unavailable()
	}
	if status != StatusFailed {
		return conflict("run_not_failed")
	}
	if dismissedAt != nil {
		return nil
	}

	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE workflow_runs
		SET triage_dismissed_at = $4, triage_dismissed_by = nullif($5, '')::uuid
		WHERE workspace_id = $1 AND workflow_id = $2 AND id = $3
		  AND status = 'failed' AND triage_dismissed_at IS NULL`,
		workspaceID, workflowID, runID, now, userID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}
