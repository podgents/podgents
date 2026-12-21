package topic

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const workColumns = `
	id::text, workspace_id::text, topic_id::text, round_id::text, agent_id::text,
	source_event_key, triggers, coalesce(trigger_message_id::text, ''),
	coalesce(trigger_handoff_id::text, ''), input_watermark, origin_user_id::text,
	state, outcome, created_at, claimed_at, completed_at`

func scanWorkItem(row sqlkit.Scanner) (WorkItem, error) {
	var item WorkItem
	var claimedAt, completedAt *time.Time
	err := row.Scan(&item.ID, &item.WorkspaceID, &item.TopicID, &item.RoundID, &item.AgentID,
		&item.SourceEventKey, &item.Triggers, &item.TriggerMessageID, &item.TriggerHandoffID,
		&item.InputWatermark, &item.OriginUserID, &item.State, &item.Outcome, &item.CreatedAt,
		&claimedAt, &completedAt)
	if err != nil {
		return WorkItem{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if claimedAt != nil {
		utc := claimedAt.UTC()
		item.ClaimedAt = &utc
	}
	if completedAt != nil {
		utc := completedAt.UTC()
		item.CompletedAt = &utc
	}
	if item.Triggers == nil {
		item.Triggers = []string{}
	}
	return item, nil
}

func (s *Service) lockWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) (WorkItem, error) {
	if _, err := uuid.Parse(workID); err != nil {
		return WorkItem{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+workColumns+` FROM topic_work_items WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		scanWorkItem, workspaceID, workID)
	if err != nil {
		return WorkItem{}, mapDBErr(err, v1.ErrUnavailable)
	}
	return item, nil
}

func (s *Service) completeWorkTx(ctx context.Context, tx pgx.Tx, work WorkItem, outcome string) (int64, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'completed', outcome = $3, completed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state IN ('claimed', 'pending')`,
		work.WorkspaceID, work.ID, outcome); err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.advanceWatermarkTx(ctx, tx, work.WorkspaceID, work.TopicID, work.AgentID, work.InputWatermark)
}

func (s *Service) workBySourceKey(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, agentID, sourceKey string) (WorkItem, bool, error) {
	item, err := scanWorkItem(q.QueryRow(ctx, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND source_event_key = $4`,
		workspaceID, topicID, agentID, sourceKey))
	if sqlkit.IsNotFound(err) {
		return WorkItem{}, false, nil
	}
	if err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, true, nil
}

// ClaimWorkTx claims a specific pending work item inside the caller's transaction,
// enforcing at most one claimed item per topic and agent.
func (s *Service) ClaimWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) (WorkItem, bool, error) {
	item, err := scanWorkItem(tx.QueryRow(ctx, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND id = $2 AND state = 'pending'
		FOR UPDATE SKIP LOCKED`, workspaceID, workID))
	if sqlkit.IsNotFound(err) {
		return WorkItem{}, false, nil
	}
	if err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'claimed', claimed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state = 'pending'`, workspaceID, item.ID); err != nil {
		if sqlkit.IsUniqueViolation(err) {
			return WorkItem{}, false, nil
		}
		return WorkItem{}, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.State = "claimed"
	now := s.now().UTC()
	item.ClaimedAt = &now
	return item, true, nil
}

// FailWorkTx transitions a claimed work item to pending (retry) or terminal failed inside tx.
func (s *Service) FailWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string, retry bool) error {
	if _, err := uuid.Parse(workID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	query := `
		UPDATE topic_work_items SET state = 'completed', outcome = 'failed', completed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`
	if retry {
		query = `
			UPDATE topic_work_items SET state = 'pending', claimed_at = NULL
			WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`
	}
	if _, err := tx.Exec(ctx, query, workspaceID, workID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// CancelWorkTx marks a claimed work item as cancelled inside tx.
func (s *Service) CancelWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) error {
	if _, err := uuid.Parse(workID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'cancelled', completed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`, workspaceID, workID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// ClaimNextWork claims the oldest pending work item for (topicID, agentID) if none is already claimed.
func (s *Service) ClaimNextWork(ctx context.Context, workspaceID, topicID, agentID string) (WorkItem, bool, error) {
	type claimOut struct {
		item    WorkItem
		claimed bool
	}
	res, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (claimOut, error) {
		busy, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS (
				SELECT 1 FROM topic_work_items
				WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'claimed')`,
			workspaceID, topicID, agentID)
		if err != nil {
			return claimOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if busy {
			return claimOut{}, nil
		}
		item, err := scanWorkItem(tx.QueryRow(ctx, `SELECT `+workColumns+`
			FROM topic_work_items
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'pending'
			ORDER BY input_watermark, created_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED`, workspaceID, topicID, agentID))
		if sqlkit.IsNotFound(err) {
			return claimOut{}, nil
		}
		if err != nil {
			return claimOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE topic_work_items SET state = 'claimed', claimed_at = now()
			WHERE workspace_id = $1 AND id = $2 AND state = 'pending'`, workspaceID, item.ID); err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return claimOut{}, nil
			}
			return claimOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.State = "claimed"
		now := s.now().UTC()
		item.ClaimedAt = &now
		return claimOut{item: item, claimed: true}, nil
	})
	if err != nil {
		return WorkItem{}, false, err
	}
	return res.item, res.claimed, nil
}

// ListWork returns all work items in a topic visible to viewerID.
func (s *Service) ListWork(ctx context.Context, workspaceID, topicID, viewerID string) ([]WorkItem, error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return nil, err
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2
		ORDER BY created_at, id`, scanWorkItem, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}
