package bot

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const takeoverSelectColumns = `
	tk.id::text, tk.workspace_id::text, tk.agent_id::text, tk.topic_id::text,
	coalesce(tk.run_id::text, ''), coalesce(tk.message_id::text, ''),
	tk.reason, tk.target_url, tk.session_name, tk.status,
	coalesce(tk.controller_user_id::text, ''),
	coalesce(nullif(cu.display_name, ''), cu.email, ''),
	coalesce(tk.resolved_by_user_id::text, ''),
	coalesce(nullif(ru.display_name, ''), ru.email, ''),
	tk.note, coalesce(tk.resume_wakeup_id::text, ''), tk.provenance,
	tk.created_by_kind, tk.created_by_id, coalesce(tk.origin_user_id::text, ''),
	tk.version, tk.expires_at, tk.taken_over_at, tk.resolved_at,
	tk.created_at, tk.updated_at`

const takeoverFromClause = `
	FROM agent_bot_takeovers tk
	LEFT JOIN users cu ON cu.id = tk.controller_user_id
	LEFT JOIN users ru ON ru.id = tk.resolved_by_user_id`

const takeoverUsersJoin = `
	LEFT JOIN users cu ON cu.id = tk.controller_user_id
	LEFT JOIN users ru ON ru.id = tk.resolved_by_user_id`

func scanTakeover(row sqlkit.Scanner) (Takeover, error) {
	var item Takeover
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.AgentID, &item.TopicID,
		&item.RunID, &item.MessageID,
		&item.Reason, &item.TargetURL, &item.SessionName, &item.Status,
		&item.ControllerUserID, &item.ControllerName,
		&item.ResolvedByUserID, &item.ResolvedByName,
		&item.Note, &item.ResumeWakeupID, &item.Provenance,
		&item.CreatedByKind, &item.CreatedByID, &item.OriginUserID,
		&item.Version, &item.ExpiresAt, &item.TakenOverAt, &item.ResolvedAt,
		&item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return Takeover{}, err
	}
	item.ExpiresAt = item.ExpiresAt.UTC()
	item.TakenOverAt = utcPtr(item.TakenOverAt)
	item.ResolvedAt = utcPtr(item.ResolvedAt)
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func loadTakeoverByID(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, takeoverID string, forUpdate bool) (Takeover, error) {
	query := `SELECT ` + takeoverSelectColumns + takeoverFromClause + `
		WHERE tk.workspace_id = $1 AND tk.agent_id = $2 AND tk.id = $3`
	if forUpdate {
		query += ` FOR UPDATE OF tk`
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, notFound("takeover"), query, scanTakeover, workspaceID, agentID, takeoverID)
	if err != nil {
		return Takeover{}, mapAPITxErr(err, false)
	}
	return item, nil
}

func validateTakeoverURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > MaxTakeoverURLBytes {
		return "", invalid("target_url", "too_long")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", invalid("target_url", "invalid_url")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", invalid("target_url", "unsupported_scheme")
	}
	if parsed.User != nil {
		return "", invalid("target_url", "userinfo_not_allowed")
	}
	return trimmed, nil
}

func isTakeoverActive(status string) bool {
	return status == TakeoverPending || status == TakeoverInControl
}

func isAgentManager(item agent.Agent, actor Actor) bool {
	return actor.ManagesAny || (actor.UserID != "" && item.CreatedBy == actor.UserID)
}

func takeoverNoticeBody(reason, targetURL string) string {
	if targetURL != "" {
		return fmt.Sprintf("请求人工接管：%s（%s）", reason, targetURL)
	}
	return fmt.Sprintf("请求人工接管：%s", reason)
}

func buildTakeoverResumePrompt(tk Takeover, outcome, note, resolverName string) string {
	var b strings.Builder
	who := strings.TrimSpace(resolverName)
	if who == "" {
		who = "用户"
	}
	if outcome == TakeoverSkipped {
		fmt.Fprintf(&b, "%s已跳过人工接管请求，请调整策略或继续后续任务。\n", who)
	} else {
		fmt.Fprintf(&b, "%s已完成人工接管操作，请验证页面状态并继续后续任务。\n", who)
	}
	fmt.Fprintf(&b, "原请求原因：%s\n", tk.Reason)
	if tk.TargetURL != "" {
		fmt.Fprintf(&b, "目标页面：%s\n", tk.TargetURL)
	}
	if tk.SessionName != "" {
		fmt.Fprintf(&b, "浏览器会话：%s\n", tk.SessionName)
	}
	if trimmed := strings.TrimSpace(note); trimmed != "" {
		fmt.Fprintf(&b, "用户说明：%s\n", trimmed)
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) listTakeoversQuery(ctx context.Context, w *sqlkit.WhereBuilder, filter TakeoverFilter) ([]Takeover, error) {
	limit := sqlkit.ClampLimit(filter.Limit, 50, 200)
	now := s.now().UTC()
	st := strings.TrimSpace(filter.Status)
	switch st {
	case "", "all":
	case "active":
		w.And("tk.status IN ('pending', 'in_control') AND tk.expires_at > ?", now)
	default:
		if !validTakeoverStatus[st] {
			return nil, invalid("status", "invalid_status")
		}
		w.AndEq("tk.status", st)
	}
	limitArg := w.AddArg(limit)

	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+takeoverSelectColumns+takeoverFromClause+`
		`+w.Clause()+`
		ORDER BY tk.created_at DESC, tk.id DESC
		LIMIT `+limitArg, scanTakeover, w.Args()...)
	if err != nil {
		return nil, unavailable()
	}
	for i := range out {
		applyLazyTakeoverExpiry(&out[i], now)
	}
	return out, nil
}

func applyLazyTakeoverExpiry(item *Takeover, now time.Time) {
	if isTakeoverActive(item.Status) && !item.ExpiresAt.After(now) {
		item.Status = TakeoverExpired
		item.ControllerUserID = ""
		item.ControllerName = ""
	}
}

// ListTakeovers lists human takeover cards for a Bot, newest first.
func (s *Service) ListTakeovers(ctx context.Context, workspaceID, agentID string, actor Actor, filter TakeoverFilter) ([]Takeover, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	w := sqlkit.NewWhere().AndEq("tk.workspace_id", workspaceID).AndEq("tk.agent_id", agentID)
	if topicID := strings.TrimSpace(filter.TopicID); topicID != "" {
		if _, err := uuid.Parse(topicID); err != nil {
			return nil, invalid("topic_id", "invalid_uuid")
		}
		w.AndEq("tk.topic_id", topicID)
	}
	return s.listTakeoversQuery(ctx, w, filter)
}

// ListTopicTakeovers lists Bot human takeover cards posted in a topic, newest first.
func (s *Service) ListTopicTakeovers(ctx context.Context, workspaceID, topicID string, actor Actor, filter TakeoverFilter) ([]Takeover, error) {
	if _, err := uuid.Parse(topicID); err != nil {
		return nil, notFound("topic")
	}
	var visibility string
	var isParticipant bool
	if actor.Kind == "agent" {
		err := s.pool.QueryRow(ctx, `
			SELECT t.visibility,
			       (
			         EXISTS (
			           SELECT 1 FROM topic_participants tp
			           WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
			             AND tp.participant_kind = 'agent' AND tp.participant_id = $3 AND tp.removed_at IS NULL
			         )
			         OR EXISTS (
			           SELECT 1 FROM runs r
			           WHERE r.workspace_id = t.workspace_id AND r.topic_id = t.id AND r.agent_id = $3
			         )
			       )
			FROM topics t
			WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
			workspaceID, topicID, actor.ID).Scan(&visibility, &isParticipant)
		if sqlkit.IsNotFound(err) {
			return nil, notFound("topic")
		}
		if err != nil {
			return nil, unavailable()
		}
	} else {
		if _, err := uuid.Parse(actor.UserID); err != nil {
			return nil, forbidden("origin_user_required")
		}
		err := s.pool.QueryRow(ctx, `
			SELECT t.visibility,
			       EXISTS (
			         SELECT 1 FROM topic_participants tp
			         WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
			           AND tp.participant_kind = 'user' AND tp.participant_id = $3 AND tp.removed_at IS NULL
			       )
			FROM topics t
			WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
			workspaceID, topicID, actor.UserID).Scan(&visibility, &isParticipant)
		if sqlkit.IsNotFound(err) {
			return nil, notFound("topic")
		}
		if err != nil {
			return nil, unavailable()
		}
	}
	if visibility == "private" && !isParticipant {
		return nil, notFound("topic")
	}
	w := sqlkit.NewWhere().AndEq("tk.workspace_id", workspaceID).AndEq("tk.topic_id", topicID)
	return s.listTakeoversQuery(ctx, w, filter)
}

// GetTakeover loads one takeover record after checking workspace and agent visibility.
func (s *Service) GetTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor) (Takeover, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}
	item, err := loadTakeoverByID(ctx, s.pool, workspaceID, agentID, takeoverID, false)
	if err != nil {
		return Takeover{}, err
	}
	applyLazyTakeoverExpiry(&item, s.now().UTC())
	return item, nil
}
