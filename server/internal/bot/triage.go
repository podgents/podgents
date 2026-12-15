package bot

import (
	"context"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ActiveTakeover enriches an open Bot human takeover card with agent/topic metadata and caller capabilities.
type ActiveTakeover struct {
	Takeover
	AgentName   string `json:"agent_name,omitempty"`
	AgentAvatar string `json:"agent_avatar,omitempty"`
	TopicTitle  string `json:"topic_title,omitempty"`
	CanAct      bool   `json:"can_act"`
	CanManage   bool   `json:"can_manage"`
}

const maxTriageTakeoverLimit = 1000

const activeTakeoverJoinsAndWhere = `
		INNER JOIN agents a ON a.workspace_id = tk.workspace_id AND a.id = tk.agent_id AND a.archived_at IS NULL
		INNER JOIN topics t ON t.workspace_id = tk.workspace_id AND t.id = tk.topic_id AND t.deleted_at IS NULL
		WHERE tk.workspace_id = $1
		  AND tk.status IN ('pending', 'in_control')
		  AND tk.expires_at > $2
		  AND (a.visibility = 'public' OR a.created_by = $3::uuid OR $4::bool)
		  AND (
		      t.visibility = 'public'
		      OR EXISTS (
		          SELECT 1 FROM topic_participants tp
		          WHERE tp.workspace_id = t.workspace_id
		            AND tp.topic_id = t.id
		            AND tp.participant_kind = 'user'
		            AND tp.participant_id = $3::uuid
		            AND tp.removed_at IS NULL
		      )
		  )`

// ListActiveTakeovers returns unexpired pending or in-control Bot takeover requests across the workspace
// that are visible to the caller under both agent access and topic visibility rules, along with the total
// matching count before applying limit. Passing limit <= 0 returns only the exact count.
func (s *Service) ListActiveTakeovers(ctx context.Context, workspaceID string, actor Actor, limit int) ([]ActiveTakeover, int, error) {
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return []ActiveTakeover{}, 0, nil
	}
	if limit > maxTriageTakeoverLimit {
		limit = maxTriageTakeoverLimit
	}
	now := s.now().UTC()

	if limit <= 0 {
		var total int
		if err := s.pool.QueryRow(ctx, `
			SELECT COUNT(*)::int
			FROM agent_bot_takeovers tk
			`+activeTakeoverJoinsAndWhere, workspaceID, now, actor.UserID, actor.ManagesAny).Scan(&total); err != nil {
			return nil, 0, unavailable()
		}
		return nil, total, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT `+takeoverSelectColumns+`,
		       coalesce(a.name, ''), coalesce(a.avatar, ''),
		       a.visibility, coalesce(a.created_by::text, ''),
		       coalesce(t.title, ''),
		       COUNT(*) OVER()::int
		`+takeoverFromClause+activeTakeoverJoinsAndWhere+`
		ORDER BY tk.created_at DESC, tk.id::text ASC
		LIMIT $5`, workspaceID, now, actor.UserID, actor.ManagesAny, limit)
	if err != nil {
		return nil, 0, unavailable()
	}
	defer rows.Close()

	out := make([]ActiveTakeover, 0)
	total := 0
	for rows.Next() {
		var item ActiveTakeover
		var agentVisibility, agentCreatedBy string
		if err := rows.Scan(
			&item.ID, &item.WorkspaceID, &item.AgentID, &item.TopicID,
			&item.RunID, &item.MessageID,
			&item.Reason, &item.TargetURL, &item.SessionName, &item.Status,
			&item.ControllerUserID, &item.ControllerName,
			&item.ResolvedByUserID, &item.ResolvedByName,
			&item.Note, &item.ResumeWakeupID, &item.Provenance,
			&item.CreatedByKind, &item.CreatedByID, &item.OriginUserID,
			&item.Version, &item.ExpiresAt, &item.TakenOverAt, &item.ResolvedAt,
			&item.CreatedAt, &item.UpdatedAt,
			&item.AgentName, &item.AgentAvatar,
			&agentVisibility, &agentCreatedBy,
			&item.TopicTitle,
			&total,
		); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.ExpiresAt = item.ExpiresAt.UTC()
		item.TakenOverAt = utcPtr(item.TakenOverAt)
		item.ResolvedAt = utcPtr(item.ResolvedAt)
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()

		canUse := agentVisibility == "public" || agentCreatedBy == actor.UserID
		canManage := actor.ManagesAny || agentCreatedBy == actor.UserID
		controlledByOther := item.Status == TakeoverInControl && item.ControllerUserID != "" && item.ControllerUserID != actor.UserID
		item.CanManage = canManage
		item.CanAct = actor.Kind == "user" && canUse && (!controlledByOther || canManage)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, unavailable()
	}
	return out, total, nil
}
