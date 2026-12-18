package run

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// FailureVersion returns an opaque version token identifying a specific failure occurrence on a run.
func FailureVersion(attemptCount int, updatedAt time.Time) string {
	return fmt.Sprintf("%d:%d", attemptCount, updatedAt.UTC().UnixMicro())
}

// PendingFailedRun summarizes an unresolved failed or unverified agent run on an active topic.
type PendingFailedRun struct {
	ID             string    `json:"id"`
	TopicID        string    `json:"topic_id"`
	TopicTitle     string    `json:"topic_title"`
	AgentID        string    `json:"agent_id"`
	AgentName      string    `json:"agent_name"`
	AgentAvatar    string    `json:"agent_avatar,omitempty"`
	State          string    `json:"state"`
	FailureStage   string    `json:"failure_stage,omitempty"`
	FailureReason  string    `json:"failure_reason,omitempty"`
	FailureDetail  string    `json:"failure_detail,omitempty"`
	FailureVersion string    `json:"failure_version,omitempty"`
	Retryable      bool      `json:"retryable"`
	AttemptCount   int       `json:"attempt_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

const (
	pendingFailureWindow    = 7 * 24 * time.Hour
	maxTriageFailedRunLimit = 1000
)

const pendingFailedRunsCTE = `
		WITH latest_runs AS (
			SELECT DISTINCT ON (r.topic_id, r.agent_id)
				r.id, r.topic_id, r.agent_id, r.state,
				r.failure_stage, r.failure_reason, r.failure_detail,
				r.retryable, r.attempt_count, r.created_at, r.updated_at,
				r.triage_dismissed_at,
				t.title AS topic_title
			FROM runs r
			INNER JOIN topics t ON t.workspace_id = r.workspace_id AND t.id = r.topic_id
			WHERE r.workspace_id = $1
			  AND t.deleted_at IS NULL
			  AND t.archived_at IS NULL
			  AND t.status NOT IN ('done', 'cancelled')
			  AND NOT (t.hidden = true AND t.automation_id IS NOT NULL)
			  AND (
			      t.visibility = 'public'
			      OR EXISTS (
			          SELECT 1 FROM topic_participants tp
			          WHERE tp.workspace_id = t.workspace_id
			            AND tp.topic_id = t.id
			            AND tp.participant_kind = 'user'
			            AND tp.participant_id = $2::uuid
			            AND tp.removed_at IS NULL
			      )
			  )
			ORDER BY r.topic_id, r.agent_id, r.created_at DESC, r.id DESC
		)`

// ListPendingFailedRuns returns the latest unresolved failed or unknown-outcome runs per (topic, agent)
// across active topics visible to viewerID within the recent triage window, along with the total
// matching count before applying limit. Passing limit <= 0 returns only the exact count.
func (s *Service) ListPendingFailedRuns(ctx context.Context, workspaceID, viewerID string, limit int) ([]PendingFailedRun, int, error) {
	if _, err := uuid.Parse(viewerID); err != nil {
		return []PendingFailedRun{}, 0, nil
	}
	if limit > maxTriageFailedRunLimit {
		limit = maxTriageFailedRunLimit
	}
	since := s.now().UTC().Add(-pendingFailureWindow)

	if limit <= 0 {
		total, err := sqlkit.QueryScalar[int](ctx, s.pool, pendingFailedRunsCTE+`
			SELECT COUNT(*)::int
			FROM latest_runs lr
			WHERE lr.state IN ('failed', 'unknown')
			  AND lr.triage_dismissed_at IS NULL
			  AND lr.updated_at >= $3`, workspaceID, viewerID, since)
		if err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return nil, total, nil
	}

	rows, err := s.pool.Query(ctx, pendingFailedRunsCTE+`
		SELECT
			lr.id::text, lr.topic_id::text, lr.topic_title,
			lr.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
			lr.state, lr.failure_stage, lr.failure_reason, lr.failure_detail,
			lr.retryable, lr.attempt_count, lr.created_at, lr.updated_at,
			COUNT(*) OVER()::int
		FROM latest_runs lr
		LEFT JOIN agents a ON a.workspace_id = $1 AND a.id = lr.agent_id
		WHERE lr.state IN ('failed', 'unknown')
		  AND lr.triage_dismissed_at IS NULL
		  AND lr.updated_at >= $3
		ORDER BY lr.updated_at DESC, lr.id::text ASC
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
			&item.ID, &item.TopicID, &item.TopicTitle,
			&item.AgentID, &item.AgentName, &item.AgentAvatar,
			&item.State, &item.FailureStage, &item.FailureReason, &item.FailureDetail,
			&item.Retryable, &item.AttemptCount, &item.CreatedAt, &item.UpdatedAt,
			&total,
		); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		item.FailureVersion = FailureVersion(item.AttemptCount, item.UpdatedAt)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, total, nil
}

// DismissFailedRun marks a specific failed or unknown-outcome agent run occurrence as dismissed
// from the triage inbox without altering its execution state or timestamps.
// Callers must pass expectedFailureVersion so a stale card cannot dismiss a newer failure after retry.
func (s *Service) DismissFailedRun(ctx context.Context, workspaceID, runID, expectedFailureVersion, actorUserID string) error {
	expectedFailureVersion = strings.TrimSpace(expectedFailureVersion)
	if expectedFailureVersion == "" {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "failure_version"})
	}
	visible, err := s.loadRun(ctx, s.pool, workspaceID, runID, false)
	if err != nil {
		return err
	}
	canView, err := s.topics.CanViewTopic(ctx, workspaceID, visible.TopicID, actorUserID)
	if err != nil {
		return err
	}
	if !canView {
		return notFound()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	locked, err := s.loadRun(ctx, tx, workspaceID, runID, true)
	if err != nil {
		return err
	}
	if locked.State != string(v1.RunFailed) && locked.State != string(v1.RunUnknown) {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "run_not_failed", "run_id": locked.ID})
	}
	if FailureVersion(locked.AttemptCount, locked.UpdatedAt) != expectedFailureVersion {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stale_failure_version", "run_id": locked.ID})
	}

	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE runs
		SET triage_dismissed_at = coalesce(triage_dismissed_at, $3),
		    triage_dismissed_by = coalesce(triage_dismissed_by, nullif($4, '')::uuid)
		WHERE workspace_id = $1 AND id = $2 AND state IN ('failed', 'unknown')`,
		workspaceID, locked.ID, now, actorUserID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}
