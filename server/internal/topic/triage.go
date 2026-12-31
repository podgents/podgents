package topic

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// PendingInteraction represents an unanswered interactive message block (form, confirm, or interactive checklist)
// in an active topic visible to the viewer.
type PendingInteraction struct {
	TopicID        string       `json:"topic_id"`
	TopicTitle     string       `json:"topic_title"`
	TopicOwnerKind string       `json:"topic_owner_kind,omitempty"`
	TopicOwnerID   string       `json:"topic_owner_id,omitempty"`
	MessageID      string       `json:"message_id"`
	BlockID        string       `json:"block_id"`
	BlockType      string       `json:"block_type"`
	Block          MessageBlock `json:"block"`
	AuthorKind     string       `json:"author_kind"`
	AuthorID       string       `json:"author_id,omitempty"`
	AuthorName     string       `json:"author_name,omitempty"`
	AuthorAvatar   string       `json:"author_avatar,omitempty"`
	CanRespond     bool         `json:"can_respond"`
	CreatedAt      time.Time    `json:"created_at"`
}

const maxTriageInteractionLimit = 1000

const pendingInteractionsFromWhere = `
		FROM topic_messages m
		INNER JOIN topics t ON t.workspace_id = m.workspace_id AND t.id = m.topic_id
		CROSS JOIN LATERAL jsonb_array_elements(m.blocks) AS blk
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		WHERE m.workspace_id = $1
		  AND m.withdrawn_at IS NULL
		  AND jsonb_typeof(m.blocks) = 'array'
		  AND jsonb_array_length(m.blocks) > 0
		  AND t.deleted_at IS NULL
		  AND t.archived_at IS NULL
		  AND t.status NOT IN ('done', 'cancelled')
		  AND t.kind <> 'project_task'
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
		  AND (
		      blk->>'type' IN ('form', 'confirm')
		      OR (blk->>'type' = 'checklist' AND coalesce((blk->>'interactive')::boolean, false) = true)
		  )
		  AND coalesce(blk->>'id', '') <> ''
		  AND NOT EXISTS (
		      SELECT 1 FROM topic_message_interactions i
		      WHERE i.workspace_id = m.workspace_id
		        AND i.message_id = m.id
		        AND i.block_id = blk->>'id'
		  )`

// ListPendingInteractions returns unanswered interactive blocks from active topics visible to viewerID,
// newest first, along with the exact matching count before applying limit. Passing limit <= 0 returns
// only the exact count.
func (s *Service) ListPendingInteractions(ctx context.Context, workspaceID, viewerID string, limit int) ([]PendingInteraction, int, error) {
	if _, err := uuid.Parse(viewerID); err != nil {
		return []PendingInteraction{}, 0, nil
	}
	role, err := memberRole(ctx, s.pool, workspaceID, viewerID)
	if err != nil {
		return nil, 0, err
	}
	if role == "" {
		return nil, 0, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	if limit > maxTriageInteractionLimit {
		limit = maxTriageInteractionLimit
	}

	if limit <= 0 {
		var total int
		if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)::int `+pendingInteractionsFromWhere, workspaceID, viewerID).Scan(&total); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return nil, total, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT
			t.id::text, t.title, t.owner_kind, coalesce(t.owner_id::text, ''),
			m.id::text, blk->>'id', blk->>'type', blk,
			m.author_kind, coalesce(m.author_id::text, ''),
			CASE
				WHEN m.author_kind = 'agent' THEN coalesce(a.name, '')
				WHEN m.author_kind = 'user' THEN coalesce(nullif(u.display_name, ''), u.email, '')
				ELSE ''
			END,
			CASE
				WHEN m.author_kind = 'agent' THEN coalesce(a.avatar, '')
				WHEN m.author_kind = 'user' THEN coalesce(u.avatar, '')
				ELSE ''
			END,
			m.created_at,
			COUNT(*) OVER()::int
		`+pendingInteractionsFromWhere+`
		ORDER BY
			CASE WHEN blk->>'type' = 'confirm' AND btrim(coalesce(blk->>'severity', '')) = 'danger' THEN 1 ELSE 2 END ASC,
			m.created_at DESC,
			m.id::text ASC,
			(blk->>'id') ASC
		LIMIT $3`, workspaceID, viewerID, limit)
	if err != nil {
		return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]PendingInteraction, 0)
	total := 0
	for rows.Next() {
		var item PendingInteraction
		var rawBlock []byte
		if err := rows.Scan(
			&item.TopicID, &item.TopicTitle, &item.TopicOwnerKind, &item.TopicOwnerID,
			&item.MessageID, &item.BlockID, &item.BlockType, &rawBlock,
			&item.AuthorKind, &item.AuthorID, &item.AuthorName, &item.AuthorAvatar,
			&item.CreatedAt,
			&total,
		); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		if len(rawBlock) > 0 {
			_ = json.Unmarshal(rawBlock, &item.Block)
		}
		if item.Block == nil {
			item.Block = MessageBlock{}
		}
		item.CanRespond = true
		if strVal(item.Block["respondent"]) == "owner" {
			item.CanRespond = item.TopicOwnerKind == "user" && item.TopicOwnerID == viewerID
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, total, nil
}
