package workflow

import (
	"context"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// PendingFailedRun summarizes an active automation whose most recent run failed.
type PendingFailedRun struct {
	RunID        string    `json:"run_id"`
	WorkflowID   string    `json:"workflow_id"`
	WorkflowName string    `json:"workflow_name"`
	TopicID      string    `json:"topic_id,omitempty"`
	Trigger      string    `json:"trigger"`
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	FinishedAt   time.Time `json:"finished_at"`
}

const (
	pendingFailureWindow       = 7 * 24 * time.Hour
	maxTriageWorkflowFailLimit = 1000
)

const pendingWorkflowFailuresFromWhere = `
		FROM workflows w
		CROSS JOIN LATERAL (
			SELECT wr.id, wr.topic_id, wr.trigger, wr.status, wr.error, wr.created_at, wr.finished_at
			FROM workflow_runs wr
			WHERE wr.workspace_id = w.workspace_id AND wr.workflow_id = w.id
			ORDER BY wr.created_at DESC, wr.id DESC
			LIMIT 1
		) r
		WHERE w.workspace_id = $1
		  AND w.deleted_at IS NULL
		  AND w.archived_at IS NULL
		  AND r.status = 'failed'
		  AND coalesce(r.finished_at, r.created_at) >= $2`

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
		var total int
		if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)::int `+pendingWorkflowFailuresFromWhere, workspaceID, since).Scan(&total); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return nil, total, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT
			r.id::text, w.id::text, w.name, coalesce(r.topic_id::text, ''),
			r.trigger, r.error, r.created_at, coalesce(r.finished_at, r.created_at),
			COUNT(*) OVER()::int
		`+pendingWorkflowFailuresFromWhere+`
		ORDER BY coalesce(r.finished_at, r.created_at) DESC, r.id::text ASC
		LIMIT $3`, workspaceID, since, limit)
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
			&item.Trigger, &item.Error, &item.CreatedAt, &item.FinishedAt,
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
