package bot

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/topic"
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

func scanTakeover(row pgx.Row) (Takeover, error) {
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

func loadTakeoverByID(ctx context.Context, q rowQuerier, workspaceID, agentID, takeoverID string, forUpdate bool) (Takeover, error) {
	query := `SELECT ` + takeoverSelectColumns + takeoverFromClause + `
		WHERE tk.workspace_id = $1 AND tk.agent_id = $2 AND tk.id = $3`
	if forUpdate {
		query += ` FOR UPDATE OF tk`
	}
	item, err := scanTakeover(q.QueryRow(ctx, query, workspaceID, agentID, takeoverID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Takeover{}, notFound("takeover")
	}
	if err != nil {
		return Takeover{}, unavailable()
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

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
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
		b.WriteString(fmt.Sprintf("%s已跳过人工接管请求，请调整策略或继续后续任务。\n", who))
	} else {
		b.WriteString(fmt.Sprintf("%s已完成人工接管操作，请验证页面状态并继续后续任务。\n", who))
	}
	b.WriteString(fmt.Sprintf("原请求原因：%s\n", tk.Reason))
	if tk.TargetURL != "" {
		b.WriteString(fmt.Sprintf("目标页面：%s\n", tk.TargetURL))
	}
	if tk.SessionName != "" {
		b.WriteString(fmt.Sprintf("浏览器会话：%s\n", tk.SessionName))
	}
	if strings.TrimSpace(note) != "" {
		b.WriteString(fmt.Sprintf("用户说明：%s\n", strings.TrimSpace(note)))
	}
	return strings.TrimSpace(b.String())
}

// ListTakeovers lists human takeover cards for a Bot, newest first.
// Lazily excludes expired rows when filtering by "active" so stale items never masquerade as open.
func (s *Service) ListTakeovers(ctx context.Context, workspaceID, agentID string, actor Actor, filter TakeoverFilter) ([]Takeover, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	now := s.now().UTC()
	args := []any{workspaceID, agentID}
	conds := []string{"tk.workspace_id = $1", "tk.agent_id = $2"}

	if topicID := strings.TrimSpace(filter.TopicID); topicID != "" {
		if _, err := uuid.Parse(topicID); err != nil {
			return nil, invalid("topic_id", "invalid_uuid")
		}
		args = append(args, topicID)
		conds = append(conds, "tk.topic_id = $"+strconv.Itoa(len(args)))
	}

	st := strings.TrimSpace(filter.Status)
	switch st {
	case "", "all":
	case "active":
		args = append(args, now)
		conds = append(conds, "tk.status IN ('pending', 'in_control') AND tk.expires_at > $"+strconv.Itoa(len(args)))
	default:
		if !validTakeoverStatus[st] {
			return nil, invalid("status", "invalid_status")
		}
		args = append(args, st)
		conds = append(conds, "tk.status = $"+strconv.Itoa(len(args)))
	}
	args = append(args, limit)

	rows, err := s.pool.Query(ctx, `
		SELECT `+takeoverSelectColumns+takeoverFromClause+`
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY tk.created_at DESC, tk.id DESC
		LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	out := make([]Takeover, 0)
	for rows.Next() {
		item, err := scanTakeover(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if isTakeoverActive(item.Status) && !item.ExpiresAt.After(now) {
			item.Status = TakeoverExpired
			item.ControllerUserID = ""
			item.ControllerName = ""
		}
		out = append(out, item)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return out, nil
}

// ListTopicTakeovers lists Bot human takeover cards posted in a topic, newest first.
func (s *Service) ListTopicTakeovers(ctx context.Context, workspaceID, topicID string, actor Actor, filter TakeoverFilter) ([]Takeover, error) {
	if _, err := uuid.Parse(topicID); err != nil {
		return nil, notFound("topic")
	}
	var visibility string
	var userIsParticipant, agentIsParticipant bool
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
			workspaceID, topicID, actor.ID).Scan(&visibility, &agentIsParticipant)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound("topic")
		}
		if err != nil {
			return nil, unavailable()
		}
		if visibility == "private" && !agentIsParticipant {
			return nil, notFound("topic")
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
			workspaceID, topicID, actor.UserID).Scan(&visibility, &userIsParticipant)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound("topic")
		}
		if err != nil {
			return nil, unavailable()
		}
		if visibility == "private" && !userIsParticipant {
			return nil, notFound("topic")
		}
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	now := s.now().UTC()
	args := []any{workspaceID, topicID}
	conds := []string{"tk.workspace_id = $1", "tk.topic_id = $2"}

	st := strings.TrimSpace(filter.Status)
	switch st {
	case "", "all":
	case "active":
		args = append(args, now)
		conds = append(conds, "tk.status IN ('pending', 'in_control') AND tk.expires_at > $"+strconv.Itoa(len(args)))
	default:
		if !validTakeoverStatus[st] {
			return nil, invalid("status", "invalid_status")
		}
		args = append(args, st)
		conds = append(conds, "tk.status = $"+strconv.Itoa(len(args)))
	}
	args = append(args, limit)

	rows, err := s.pool.Query(ctx, `
		SELECT `+takeoverSelectColumns+takeoverFromClause+`
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY tk.created_at DESC, tk.id DESC
		LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	out := make([]Takeover, 0)
	for rows.Next() {
		item, err := scanTakeover(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if isTakeoverActive(item.Status) && !item.ExpiresAt.After(now) {
			item.Status = TakeoverExpired
			item.ControllerUserID = ""
			item.ControllerName = ""
		}
		out = append(out, item)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return out, nil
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
	if isTakeoverActive(item.Status) && !item.ExpiresAt.After(s.now().UTC()) {
		item.Status = TakeoverExpired
		item.ControllerUserID = ""
		item.ControllerName = ""
	}
	return item, nil
}

// RequestTakeover creates a non-blocking takeover card in the Bot's persistent home topic,
// notifies responsible members, and flips derived Bot status to needs_you.
func (s *Service) RequestTakeover(ctx context.Context, workspaceID, agentID string, actor Actor, in TakeoverCreateInput, meta RequestMeta) (Takeover, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Takeover{}, err
	}
	if item.ArchivedAt != nil {
		return Takeover{}, conflict("agent_archived")
	}
	if !item.Enabled {
		return Takeover{}, conflict("agent_disabled")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return Takeover{}, invalid("reason", "required")
	}
	if utf8.RuneCountInString(reason) > MaxTakeoverReasonRunes {
		return Takeover{}, invalid("reason", "too_long")
	}
	targetURL, err := validateTakeoverURL(in.TargetURL)
	if err != nil {
		return Takeover{}, err
	}
	sessionName := strings.TrimSpace(in.SessionName)
	if sessionName == "" {
		sessionName = BrowserSessionName(agentID)
	}
	if !ValidateBrowserSessionName(sessionName) {
		return Takeover{}, invalid("session_name", "invalid_session_name")
	}
	ttlSeconds := in.ExpiresInSeconds
	if ttlSeconds == 0 {
		ttlSeconds = DefaultTakeoverTTLSeconds
	}
	if ttlSeconds < MinTakeoverTTLSeconds || ttlSeconds > MaxTakeoverTTLSeconds {
		return Takeover{}, invalid("expires_in_seconds", "out_of_range")
	}
	requestedTopicID := strings.TrimSpace(in.TopicID)
	if requestedTopicID != "" {
		if _, err := uuid.Parse(requestedTopicID); err != nil {
			return Takeover{}, invalid("topic_id", "invalid_uuid")
		}
	}

	now := s.now().UTC()
	expiresAt := now.Add(time.Duration(ttlSeconds) * time.Second)
	var runIDArg *string
	if _, err := uuid.Parse(strings.TrimSpace(actor.RunID)); err == nil {
		r := strings.TrimSpace(actor.RunID)
		runIDArg = &r
	}
	var originUserArg *string
	if _, err := uuid.Parse(strings.TrimSpace(actor.UserID)); err == nil {
		u := strings.TrimSpace(actor.UserID)
		originUserArg = &u
	}
	provenance := ""
	if actor.IsExternalProvenance() {
		provenance = actor.Provenance
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Takeover{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return Takeover{}, err
	}
	if !found || !cfg.Enabled || cfg.HomeTopicID == "" {
		return Takeover{}, conflict("bot_disabled")
	}

	var activeCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)
		FROM agent_bot_takeovers
		WHERE workspace_id = $1 AND agent_id = $2
		  AND status IN ('pending', 'in_control') AND expires_at > $3`,
		workspaceID, agentID, now).Scan(&activeCount); err != nil {
		return Takeover{}, unavailable()
	}
	if activeCount >= MaxActiveTakeoversPerBot {
		return Takeover{}, conflict("takeover_limit_reached", map[string]any{"limit": MaxActiveTakeoversPerBot})
	}

	targetTopicID := requestedTopicID
	if targetTopicID == "" && runIDArg != nil {
		var runTopicID string
		if qErr := tx.QueryRow(ctx, `
			SELECT topic_id::text FROM runs
			WHERE workspace_id = $1 AND id = $2 AND agent_id = $3`,
			workspaceID, *runIDArg, agentID).Scan(&runTopicID); qErr == nil && runTopicID != "" {
			targetTopicID = runTopicID
		} else if qErr != nil && !errors.Is(qErr, pgx.ErrNoRows) {
			return Takeover{}, unavailable()
		}
	}
	if targetTopicID == "" {
		targetTopicID = cfg.HomeTopicID
	}
	if targetTopicID != cfg.HomeTopicID {
		var topicVisibility string
		var agentInTopic, userInTopic bool
		qErr := tx.QueryRow(ctx, `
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
			       ),
			       CASE WHEN $4::uuid IS NULL THEN true ELSE EXISTS (
			         SELECT 1 FROM topic_participants tp
			         WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
			           AND tp.participant_kind = 'user' AND tp.participant_id = $4::uuid AND tp.removed_at IS NULL
			       ) END
			FROM topics t
			WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
			workspaceID, targetTopicID, agentID, originUserArg).Scan(&topicVisibility, &agentInTopic, &userInTopic)
		if errors.Is(qErr, pgx.ErrNoRows) {
			return Takeover{}, notFound("topic")
		}
		if qErr != nil {
			return Takeover{}, unavailable()
		}
		if !agentInTopic {
			return Takeover{}, notFound("topic")
		}
		if actor.Kind == "user" && topicVisibility == "private" && !userInTopic {
			return Takeover{}, notFound("topic")
		}
	}

	takeoverID := uuid.NewString()
	var noticePost topic.BotNoticePost
	var messageIDArg *string
	if s.topics != nil {
		causedBy := actor.UserID
		if causedBy == "" {
			causedBy = cfg.DelegatedBy
		}
		noticeMeta := map[string]any{
			"type":         "bot_takeover",
			"takeover_id":  takeoverID,
			"agent_id":     agentID,
			"topic_id":     targetTopicID,
			"reason":       reason,
			"target_url":   targetURL,
			"session_name": sessionName,
			"run_id":       strings.TrimSpace(actor.RunID),
		}
		noticePost, err = s.topics.PostBotNoticeTx(ctx, tx, workspaceID, targetTopicID, causedBy,
			takeoverNoticeBody(reason, targetURL), noticeMeta)
		if err != nil {
			return Takeover{}, err
		}
		if msgID := noticePost.MessageID(); msgID != "" {
			messageIDArg = &msgID
		}
	}

	createdByKind := actor.Kind
	if createdByKind != "user" && createdByKind != "agent" {
		createdByKind = "system"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_bot_takeovers (
			id, workspace_id, agent_id, topic_id, run_id, message_id,
			reason, target_url, session_name, status, provenance,
			created_by_kind, created_by_id, origin_user_id, version,
			expires_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5::uuid, $6::uuid,
			$7, $8, $9, 'pending', $10,
			$11, $12, $13::uuid, 1,
			$14, $15, $15
		)`,
		takeoverID, workspaceID, agentID, targetTopicID, runIDArg, messageIDArg,
		reason, targetURL, sessionName, provenance,
		createdByKind, actor.ID, originUserArg,
		expiresAt, now); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	created, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, false)
	if err != nil {
		return Takeover{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   createdByKind,
		ActorID:     actor.ID,
		Action:      "bot.takeover.requested",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"takeover_id":  created.ID,
			"topic_id":     created.TopicID,
			"message_id":   created.MessageID,
			"session_name": created.SessionName,
			"target_url":   created.TargetURL,
			"expires_at":   created.ExpiresAt.Format(time.RFC3339),
		},
	}); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if s.topics != nil {
		s.topics.EmitBotNotice(ctx, noticePost, meta)
	}
	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), created, "requested", meta)
	s.notifyTakeoverRequested(ctx, workspaceID, item, cfg, actor, created)
	return created, nil
}

// StartTakeover acquires exclusive human control for a pending takeover request.
// Enforces a single active controller per Bot across all concurrent takeover cards.
func (s *Service) StartTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, meta RequestMeta) (Takeover, error) {
	if actor.Kind != "user" {
		return Takeover{}, forbidden("takeover_human_only")
	}
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Takeover{}, forbidden("origin_user_required")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Takeover{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true); err != nil {
		return Takeover{}, err
	} else if !found {
		return Takeover{}, notFound("bot")
	}

	current, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, true)
	if err != nil {
		return Takeover{}, err
	}
	if isTakeoverActive(current.Status) && !current.ExpiresAt.After(now) {
		expired, expErr := s.markTakeoverExpiredTx(ctx, tx, current, now, meta)
		if expErr != nil {
			return Takeover{}, expErr
		}
		if err := tx.Commit(ctx); err != nil {
			return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitTakeoverUpdated(ctx, workspaceID, systemSource(), expired, "expired", meta)
		return Takeover{}, conflict("takeover_expired")
	}
	if current.Status == TakeoverInControl {
		if current.ControllerUserID == actor.UserID {
			return current, nil
		}
		return Takeover{}, conflict("takeover_already_controlled", map[string]any{
			"controller_user_id": current.ControllerUserID,
			"controller_name":    current.ControllerName,
		})
	}
	if current.Status != TakeoverPending {
		return Takeover{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
	}

	// Expire any stale in_control takeover for this Bot before checking single-controller mutex.
	var otherID, otherUserID, otherUserName string
	otherErr := tx.QueryRow(ctx, `
		SELECT tk.id::text, coalesce(tk.controller_user_id::text, ''),
		       coalesce(nullif(u.display_name, ''), u.email, '')
		FROM agent_bot_takeovers tk
		LEFT JOIN users u ON u.id = tk.controller_user_id
		WHERE tk.workspace_id = $1 AND tk.agent_id = $2
		  AND tk.status = 'in_control' AND tk.id <> $3
		  AND tk.expires_at > $4
		LIMIT 1`, workspaceID, agentID, takeoverID, now).Scan(&otherID, &otherUserID, &otherUserName)
	if otherErr == nil {
		return Takeover{}, conflict("takeover_already_controlled", map[string]any{
			"takeover_id":        otherID,
			"controller_user_id": otherUserID,
			"controller_name":    otherUserName,
		})
	}
	if !errors.Is(otherErr, pgx.ErrNoRows) {
		return Takeover{}, unavailable()
	}
	// Clear any expired in_control row so the partial unique index stays clean.
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_takeovers
		SET status = 'expired', controller_user_id = NULL, resolved_at = $3,
		    version = version + 1, updated_at = $3
		WHERE workspace_id = $1 AND agent_id = $2
		  AND status = 'in_control' AND expires_at <= $3`,
		workspaceID, agentID, now); err != nil {
		return Takeover{}, unavailable()
	}

	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_takeovers
		SET status = 'in_control', controller_user_id = $4::uuid,
		    taken_over_at = coalesce(taken_over_at, $5),
		    version = version + 1, updated_at = $5
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, takeoverID, actor.UserID, now); err != nil {
		if isUniqueViolation(err) {
			return Takeover{}, conflict("takeover_already_controlled")
		}
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	updated, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, false)
	if err != nil {
		return Takeover{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   "user",
		ActorID:     actor.UserID,
		Action:      "bot.takeover.started",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"takeover_id":  updated.ID,
			"session_name": updated.SessionName,
		},
	}); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), updated, "started", meta)
	return updated, nil
}

// ReleaseTakeover hands exclusive control back to pending without resolving the takeover request.
// Only the active controller or an agent manager may release control.
func (s *Service) ReleaseTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, meta RequestMeta) (Takeover, error) {
	if actor.Kind != "user" {
		return Takeover{}, forbidden("takeover_human_only")
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Takeover{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, true)
	if err != nil {
		return Takeover{}, err
	}
	if isTakeoverActive(current.Status) && !current.ExpiresAt.After(now) {
		expired, expErr := s.markTakeoverExpiredTx(ctx, tx, current, now, meta)
		if expErr != nil {
			return Takeover{}, expErr
		}
		if err := tx.Commit(ctx); err != nil {
			return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitTakeoverUpdated(ctx, workspaceID, systemSource(), expired, "expired", meta)
		return Takeover{}, conflict("takeover_expired")
	}
	if current.Status == TakeoverPending {
		return current, nil
	}
	if current.Status != TakeoverInControl {
		return Takeover{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
	}
	if current.ControllerUserID != "" && current.ControllerUserID != actor.UserID && !isAgentManager(item, actor) {
		return Takeover{}, conflict("takeover_controlled_by_other", map[string]any{
			"controller_user_id": current.ControllerUserID,
			"controller_name":    current.ControllerName,
		})
	}

	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_takeovers
		SET status = 'pending', controller_user_id = NULL,
		    version = version + 1, updated_at = $4
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, takeoverID, now); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	updated, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, false)
	if err != nil {
		return Takeover{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   "user",
		ActorID:     actor.UserID,
		Action:      "bot.takeover.released",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"takeover_id": updated.ID,
		},
	}); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), updated, "released", meta)
	return updated, nil
}

// ReleaseTakeoverOnDisconnect reverts an in_control takeover back to pending when the controlling
// viewer's remote stage stream disconnects or times out.
func (s *Service) ReleaseTakeoverOnDisconnect(ctx context.Context, workspaceID, agentID, takeoverID, controllerUserID, reason string) {
	if s == nil || s.pool == nil || takeoverID == "" || controllerUserID == "" {
		return
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return
	}
	rCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	now := s.now().UTC()
	tx, err := s.pool.Begin(rCtx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback(rCtx) }()

	tag, err := tx.Exec(rCtx, `
		UPDATE agent_bot_takeovers
		SET status = 'pending', controller_user_id = NULL,
		    version = version + 1, updated_at = $5
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		  AND status = 'in_control' AND controller_user_id = $4::uuid`,
		workspaceID, agentID, takeoverID, controllerUserID, now)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	updated, err := loadTakeoverByID(rCtx, tx, workspaceID, agentID, takeoverID, false)
	if err != nil {
		return
	}
	_ = audit.Write(rCtx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   "system",
		ActorID:     "bot-stage",
		Action:      "bot.takeover.released",
		TargetKind:  "agent",
		TargetID:    agentID,
		Details: map[string]any{
			"takeover_id":        takeoverID,
			"controller_user_id": controllerUserID,
			"reason":             reason,
		},
	})
	if err := tx.Commit(rCtx); err != nil {
		return
	}
	s.emitTakeoverUpdated(rCtx, workspaceID, systemSource(), updated, "released", RequestMeta{})
}

// CompleteTakeover marks an active takeover completed and enqueues a resume wakeup carrying the user note.
func (s *Service) CompleteTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	return s.resolveTakeover(ctx, workspaceID, agentID, takeoverID, actor, TakeoverCompleted, in, meta)
}

// SkipTakeover marks an active takeover skipped and enqueues a resume wakeup so the Bot can proceed.
func (s *Service) SkipTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	return s.resolveTakeover(ctx, workspaceID, agentID, takeoverID, actor, TakeoverSkipped, in, meta)
}

func (s *Service) resolveTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, outcome string, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	if actor.Kind != "user" {
		return Takeover{}, forbidden("takeover_human_only")
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Takeover{}, forbidden("origin_user_required")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > MaxTakeoverNoteRunes {
		return Takeover{}, invalid("note", "too_long")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Takeover{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cfg, cfgFound, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return Takeover{}, err
	}
	current, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, true)
	if err != nil {
		return Takeover{}, err
	}
	if isTakeoverActive(current.Status) && !current.ExpiresAt.After(now) {
		expired, expErr := s.markTakeoverExpiredTx(ctx, tx, current, now, meta)
		if expErr != nil {
			return Takeover{}, expErr
		}
		if err := tx.Commit(ctx); err != nil {
			return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitTakeoverUpdated(ctx, workspaceID, systemSource(), expired, "expired", meta)
		return Takeover{}, conflict("takeover_expired")
	}
	if !isTakeoverActive(current.Status) {
		return Takeover{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
	}
	if current.Status == TakeoverInControl && current.ControllerUserID != "" &&
		current.ControllerUserID != actor.UserID && !isAgentManager(item, actor) {
		return Takeover{}, conflict("takeover_controlled_by_other", map[string]any{
			"controller_user_id": current.ControllerUserID,
			"controller_name":    current.ControllerName,
		})
	}

	var resolverName string
	_ = tx.QueryRow(ctx, `
		SELECT coalesce(nullif(display_name, ''), email, '')
		FROM users WHERE id = $1`, actor.UserID).Scan(&resolverName)

	var resumeWakeup *Wakeup
	var resumeWakeupIDArg *string
	if s.topics != nil && cfgFound && cfg.Enabled && item.Enabled && item.ArchivedAt == nil {
		resumeTopicID := strings.TrimSpace(current.TopicID)
		if resumeTopicID != "" {
			var alive bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM topics
					WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
				)`, workspaceID, resumeTopicID).Scan(&alive); err != nil {
				return Takeover{}, unavailable()
			}
			if !alive {
				resumeTopicID = ""
			}
		}
		if resumeTopicID == "" {
			resumeTopicID = cfg.HomeTopicID
		}
		if resumeTopicID != "" {
			wakeupID := uuid.NewString()
			work, wErr := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, resumeTopicID, agentID,
				actor.UserID, "bot_takeover_resume:"+current.ID, []string{topic.TriggerDirect})
			if wErr != nil {
				return Takeover{}, wErr
			}
			childProvenance := "human"
			if IsExternalProvenance(current.Provenance) {
				childProvenance = current.Provenance
			}
			resumePrompt := buildTakeoverResumePrompt(current, outcome, note, resolverName)
			w, insErr := scanWakeup(tx.QueryRow(ctx, `
				INSERT INTO agent_bot_wakeups (
					id, workspace_id, agent_id, source, source_id, provenance,
					created_by_kind, created_by_id, origin_user_id,
					prompt, slot_id, scheduled_at, status, work_item_id, reason, created_at
				) VALUES (
					$1, $2, $3, $4, $5, $6,
					'user', $7, $8::uuid,
					$9, '', $10, 'queued', $11, $12, $10
				)
				RETURNING `+wakeupColumns,
				wakeupID, workspaceID, agentID, SourceTakeover, current.ID, childProvenance,
				actor.UserID, actor.UserID, resumePrompt, now, work.ID, "takeover_"+outcome))
			if insErr != nil {
				return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			resumeWakeup = &w
			resumeWakeupIDArg = &w.ID
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_takeovers
		SET status = $4, controller_user_id = NULL, resolved_by_user_id = $5::uuid,
		    note = $6, resume_wakeup_id = $7::uuid, resolved_at = $8,
		    version = version + 1, updated_at = $8
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, takeoverID, outcome, actor.UserID, note, resumeWakeupIDArg, now); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	updated, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, false)
	if err != nil {
		return Takeover{}, err
	}
	auditAction := "bot.takeover.completed"
	if outcome == TakeoverSkipped {
		auditAction = "bot.takeover.skipped"
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   "user",
		ActorID:     actor.UserID,
		Action:      auditAction,
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"takeover_id":      updated.ID,
			"resume_wakeup_id": updated.ResumeWakeupID,
			"has_note":         note != "",
		},
	}); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), updated, outcome, meta)
	if resumeWakeup != nil {
		s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), *resumeWakeup, meta)
	}
	return updated, nil
}

// CancelTakeover cancels an active takeover without enqueuing a resume wakeup.
// Agents may cancel their own pending takeovers, but cannot interrupt a human currently in control.
func (s *Service) CancelTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > MaxTakeoverNoteRunes {
		return Takeover{}, invalid("note", "too_long")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Takeover{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, true)
	if err != nil {
		return Takeover{}, err
	}
	if isTakeoverActive(current.Status) && !current.ExpiresAt.After(now) {
		expired, expErr := s.markTakeoverExpiredTx(ctx, tx, current, now, meta)
		if expErr != nil {
			return Takeover{}, expErr
		}
		if err := tx.Commit(ctx); err != nil {
			return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitTakeoverUpdated(ctx, workspaceID, systemSource(), expired, "expired", meta)
		return Takeover{}, conflict("takeover_expired")
	}
	if !isTakeoverActive(current.Status) {
		return Takeover{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
	}
	if current.Status == TakeoverInControl {
		if actor.Kind == "agent" {
			return Takeover{}, conflict("takeover_in_control")
		}
		if current.ControllerUserID != "" && current.ControllerUserID != actor.UserID && !isAgentManager(item, actor) {
			return Takeover{}, conflict("takeover_controlled_by_other", map[string]any{
				"controller_user_id": current.ControllerUserID,
				"controller_name":    current.ControllerName,
			})
		}
	}

	var resolvedByArg *string
	if actor.Kind == "user" {
		if _, err := uuid.Parse(actor.UserID); err == nil {
			u := actor.UserID
			resolvedByArg = &u
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_takeovers
		SET status = 'cancelled', controller_user_id = NULL, resolved_by_user_id = $4::uuid,
		    note = CASE WHEN $5 <> '' THEN $5 ELSE note END,
		    resolved_at = $6, version = version + 1, updated_at = $6
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, takeoverID, resolvedByArg, note, now); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	updated, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, false)
	if err != nil {
		return Takeover{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.takeover.cancelled",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"takeover_id": updated.ID,
		},
	}); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), updated, "cancelled", meta)
	return updated, nil
}

func (s *Service) markTakeoverExpiredTx(ctx context.Context, tx pgx.Tx, current Takeover, now time.Time, meta RequestMeta) (Takeover, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_takeovers
		SET status = 'expired', controller_user_id = NULL, resolved_at = $4,
		    version = version + 1, updated_at = $4
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		current.WorkspaceID, current.AgentID, current.ID, now); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	updated, err := loadTakeoverByID(ctx, tx, current.WorkspaceID, current.AgentID, current.ID, false)
	if err != nil {
		return Takeover{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: current.WorkspaceID,
		ActorKind:   "system",
		ActorID:     "bot-scheduler",
		Action:      "bot.takeover.expired",
		TargetKind:  "agent",
		TargetID:    current.AgentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"takeover_id": current.ID,
		},
	}); err != nil {
		return Takeover{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return updated, nil
}

func (s *Service) expireDueTakeovers(ctx context.Context) error {
	now := s.now().UTC()
	rows, err := s.pool.Query(ctx, `
		SELECT workspace_id::text, agent_id::text, id::text
		FROM agent_bot_takeovers
		WHERE status IN ('pending', 'in_control') AND expires_at <= $1
		ORDER BY expires_at ASC, id ASC
		LIMIT 100`, now)
	if err != nil {
		return err
	}
	type target struct {
		wsID, agentID, id string
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.wsID, &t.agentID, &t.id); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
	}
	for _, t := range targets {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			continue
		}
		current, err := loadTakeoverByID(ctx, tx, t.wsID, t.agentID, t.id, true)
		if err != nil || !isTakeoverActive(current.Status) || current.ExpiresAt.After(now) {
			_ = tx.Rollback(ctx)
			continue
		}
		expired, err := s.markTakeoverExpiredTx(ctx, tx, current, now, RequestMeta{})
		if err != nil {
			_ = tx.Rollback(ctx)
			continue
		}
		if err := tx.Commit(ctx); err != nil {
			continue
		}
		s.emitTakeoverUpdated(ctx, t.wsID, systemSource(), expired, "expired", RequestMeta{})
	}
	return nil
}

func (s *Service) notifyTakeoverRequested(ctx context.Context, workspaceID string, item agent.Agent, cfg botRow, actor Actor, tk Takeover) {
	if s.notifier == nil {
		return
	}
	seen := map[string]bool{}
	recipients := make([]string, 0, 2)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		if _, err := uuid.Parse(id); err != nil {
			return
		}
		seen[id] = true
		recipients = append(recipients, id)
	}
	add(cfg.DelegatedBy)
	if actor.Kind == "agent" && actor.UserID != "" && item.Visibility == "public" {
		add(actor.UserID)
	}
	if len(recipients) == 0 {
		return
	}
	link := "agents/" + item.ID + "/bot"
	if tk.TopicID != "" && tk.TopicID != cfg.HomeTopicID {
		link = "topics/" + tk.TopicID
	}
	nCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.notifier.Publish(nCtx, notification.Input{
		WorkspaceID: workspaceID,
		Category:    "agent",
		Type:        notification.TypeBotTakeoverRequested,
		Severity:    "warning",
		Link:        link,
		Recipients:  recipients,
		Metadata: map[string]any{
			"agent_id":     item.ID,
			"agent_name":   item.Name,
			"topic_id":     tk.TopicID,
			"takeover_id":  tk.ID,
			"reason":       tk.Reason,
			"target_url":   tk.TargetURL,
			"session_name": tk.SessionName,
		},
	})
}

// AuthorizeStage verifies workspace, Bot visibility, CanUse permission, session isolation,
// and target machine readiness for remote browser/desktop relay streaming or control.
func (s *Service) AuthorizeStage(ctx context.Context, workspaceID, agentID string, actor Actor, requestedSession, takeoverID string) (StageTarget, error) {
	if actor.Kind != "user" {
		return StageTarget{}, forbidden("stage_human_only")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return StageTarget{}, forbidden("origin_user_required")
	}
	var isMember bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		)`, workspaceID, actor.UserID).Scan(&isMember); err != nil {
		return StageTarget{}, unavailable()
	}
	if !isMember {
		return StageTarget{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return StageTarget{}, err
	}
	cfg, found, err := loadBotRow(ctx, s.pool, workspaceID, agentID, false)
	if err != nil {
		return StageTarget{}, err
	}
	if !found || !cfg.Enabled {
		return StageTarget{}, conflict("bot_disabled")
	}

	isManager := isAgentManager(item, actor)
	defaultSession := BrowserSessionName(agentID)
	sessionName := strings.TrimSpace(requestedSession)
	trimmedTakeover := strings.TrimSpace(takeoverID)
	if trimmedTakeover != "" {
		if _, err := uuid.Parse(trimmedTakeover); err != nil {
			return StageTarget{}, notFound("takeover")
		}
		tk, err := loadTakeoverByID(ctx, s.pool, workspaceID, agentID, trimmedTakeover, false)
		if err != nil {
			return StageTarget{}, err
		}
		if sessionName == "" && tk.SessionName != "" {
			sessionName = tk.SessionName
		}
	}
	if sessionName == "" {
		sessionName = defaultSession
	}
	if !ValidateBrowserSessionName(sessionName) {
		return StageTarget{}, invalid("session_name", "invalid_session_name")
	}
	if sessionName != defaultSession && !v1.IsVirtualDesktopStageSession(sessionName) && !v1.IsHostDesktopStageSession(sessionName) && !isManager {
		var allowed bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM agent_bot_takeovers
				WHERE workspace_id = $1 AND agent_id = $2
				  AND session_name = $3
				  AND status IN ('pending', 'in_control')
				  AND expires_at > $4
			)`, workspaceID, agentID, sessionName, s.now().UTC()).Scan(&allowed); err != nil {
			return StageTarget{}, unavailable()
		}
		if !allowed {
			return StageTarget{}, forbidden("stage_session_forbidden")
		}
	}

	machineID, resolvedSession, routedToPool, err := s.resolveVirtualDesktopStageTarget(ctx, workspaceID, agentID, sessionName, item, cfg)
	if err != nil {
		return StageTarget{}, err
	}
	sessionName = resolvedSession
	if !routedToPool {
		machineID, err = s.resolveBotMachineID(ctx, workspaceID, item, cfg)
		if err != nil {
			return StageTarget{}, err
		}
		if machineID == "" {
			return StageTarget{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "machine_missing",
			})
		}
	}

	machineName, err := s.verifyStageMachine(ctx, workspaceID, machineID, actor, routedToPool)
	if err != nil {
		return StageTarget{}, err
	}

	var userName string
	_ = s.pool.QueryRow(ctx, `
		SELECT coalesce(nullif(display_name, ''), email, '')
		FROM users WHERE id = $1`, actor.UserID).Scan(&userName)

	return StageTarget{
		WorkspaceID: workspaceID,
		AgentID:     item.ID,
		AgentName:   item.Name,
		MachineID:   machineID,
		MachineName: machineName,
		SessionName: sessionName,
		TakeoverID:  trimmedTakeover,
		UserID:      actor.UserID,
		UserName:    userName,
		IsManager:   isManager,
	}, nil
}

// AuthorizeStageRead checks workspace, Bot visibility, and CanUse permission without failing on offline machines.
func (s *Service) AuthorizeStageRead(ctx context.Context, workspaceID, agentID string, actor Actor) (agent.Agent, error) {
	if actor.Kind != "user" {
		return agent.Agent{}, forbidden("stage_human_only")
	}
	return s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
}

// AuthorizeVirtualDesktop validates whether actor may view or manage a Bot's pooled virtual desktop.
// Agent run tokens are strictly restricted to their own agentID.
func (s *Service) AuthorizeVirtualDesktop(ctx context.Context, workspaceID, agentID string, actor Actor, manageRequired bool) (agent.Agent, error) {
	if actor.Kind == "agent" {
		if actor.ID != agentID {
			return agent.Agent{}, forbidden("bot_self_only")
		}
		item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
		if err != nil {
			return agent.Agent{}, err
		}
		cfg, found, err := loadBotRow(ctx, s.pool, workspaceID, agentID, false)
		if err != nil {
			return agent.Agent{}, err
		}
		if !found || !cfg.Enabled {
			return agent.Agent{}, conflict("bot_disabled")
		}
		return item, nil
	}
	if actor.Kind != "user" {
		return agent.Agent{}, forbidden("origin_user_required")
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return agent.Agent{}, err
	}
	if manageRequired && !isAgentManager(item, actor) {
		return agent.Agent{}, forbidden("bot_manage_required")
	}
	return item, nil
}

// resolveVirtualDesktopStageTarget routes a Bot's virtual desktop stage session to its active
// pooled Docker desktop instance when remote pooling applies.
func (s *Service) resolveVirtualDesktopStageTarget(
	ctx context.Context,
	workspaceID, agentID, sessionName string,
	item agent.Agent,
	cfg botRow,
) (string, string, bool, error) {
	if !v1.IsVirtualDesktopStageSession(sessionName) || normalizeDesktopSource(cfg.DesktopSource) == v1.DesktopSourceLocal {
		return "", sessionName, false, nil
	}
	var leaseID, leaseMachineID string
	qErr := s.pool.QueryRow(ctx, `
		SELECT id::text, machine_id::text
		FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND agent_id = $2 AND state <> 'removing'
		LIMIT 1`, workspaceID, agentID).Scan(&leaseID, &leaseMachineID)
	if qErr == nil && leaseID != "" && leaseMachineID != "" {
		leaseSession := v1.VirtualDesktopInstanceStageSession(leaseID)
		if sessionName == v1.VirtualDesktopStageSession || strings.EqualFold(sessionName, leaseSession) {
			return leaseMachineID, leaseSession, true, nil
		}
	} else if qErr != nil && !errors.Is(qErr, pgx.ErrNoRows) {
		return "", "", false, unavailable()
	}
	if sessionName != v1.VirtualDesktopStageSession || item.RuntimeKind == "official" || normalizeDesktopSource(cfg.DesktopSource) == v1.DesktopSourcePool || cfg.DesktopMachineID != "" {
		return "", "", false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason":       "vdesktop_not_leased",
			"session_name": sessionName,
		})
	}
	return "", sessionName, false, nil
}

// AuthorizeTopicStage verifies workspace membership, topic visibility, participant membership,
// agent access, session isolation, and target machine readiness for a topic's live stage relay.
func (s *Service) AuthorizeTopicStage(ctx context.Context, workspaceID, topicID, agentID string, actor Actor, requestedSession, takeoverID string) (StageTarget, error) {
	if actor.Kind != "user" {
		return StageTarget{}, forbidden("stage_human_only")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return StageTarget{}, forbidden("origin_user_required")
	}
	if _, err := uuid.Parse(topicID); err != nil {
		return StageTarget{}, notFound("topic")
	}
	if _, err := uuid.Parse(agentID); err != nil {
		return StageTarget{}, notFound("agent")
	}
	var isMember bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		)`, workspaceID, actor.UserID).Scan(&isMember); err != nil {
		return StageTarget{}, unavailable()
	}
	if !isMember {
		return StageTarget{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}

	var topicTitle, topicKind, visibility string
	var userIsParticipant, agentIsParticipant bool
	err := s.pool.QueryRow(ctx, `
		SELECT t.title, t.kind, t.visibility,
		       EXISTS (
		         SELECT 1 FROM topic_participants tp
		         WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
		           AND tp.participant_kind = 'user' AND tp.participant_id = $3
		       ),
		       (
		         EXISTS (
		           SELECT 1 FROM topic_participants tp
		           WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
		             AND tp.participant_kind = 'agent' AND tp.participant_id = $4
		         )
		         OR EXISTS (
		           SELECT 1 FROM runs r
		           WHERE r.workspace_id = t.workspace_id AND r.topic_id = t.id AND r.agent_id = $4
		         )
		       )
		FROM topics t
		WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
		workspaceID, topicID, actor.UserID, agentID).Scan(&topicTitle, &topicKind, &visibility, &userIsParticipant, &agentIsParticipant)
	if errors.Is(err, pgx.ErrNoRows) {
		return StageTarget{}, notFound("topic")
	}
	if err != nil {
		return StageTarget{}, unavailable()
	}
	if visibility == "private" && !userIsParticipant {
		return StageTarget{}, notFound("topic")
	}
	if !agentIsParticipant {
		return StageTarget{}, notFound("agent")
	}

	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return StageTarget{}, err
	}
	cfg, botFound, err := loadBotRow(ctx, s.pool, workspaceID, agentID, false)
	if err != nil {
		return StageTarget{}, err
	}
	botEnabled := botFound && cfg.Enabled

	isManager := isAgentManager(item, actor)
	defaultSession := v1.TopicBrowserSessionName(topicID, agentID)
	if topicKind == "bot_home" || botEnabled {
		defaultSession = v1.BotBrowserSessionName(agentID)
	}
	sessionName := strings.TrimSpace(requestedSession)
	trimmedTakeover := strings.TrimSpace(takeoverID)
	if trimmedTakeover != "" {
		if _, err := uuid.Parse(trimmedTakeover); err != nil {
			return StageTarget{}, notFound("takeover")
		}
		tk, err := loadTakeoverByID(ctx, s.pool, workspaceID, agentID, trimmedTakeover, false)
		if err != nil {
			return StageTarget{}, err
		}
		if tk.TopicID != topicID {
			return StageTarget{}, notFound("takeover")
		}
		if sessionName == "" && tk.SessionName != "" {
			sessionName = tk.SessionName
		}
	}
	if sessionName == "" {
		sessionName = defaultSession
	}
	if !ValidateBrowserSessionName(sessionName) {
		return StageTarget{}, invalid("session_name", "invalid_session_name")
	}
	isAllowedVDesktop := sessionName == v1.VirtualDesktopStageSession || (botEnabled && v1.IsVirtualDesktopStageSession(sessionName))
	isAllowedHostDesktop := v1.IsHostDesktopStageSession(sessionName)
	if sessionName != defaultSession && !isAllowedVDesktop && !isAllowedHostDesktop && !isManager {
		allowed := false
		if botEnabled {
			if err := s.pool.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM agent_bot_takeovers
					WHERE workspace_id = $1 AND agent_id = $2
					  AND session_name = $3
					  AND status IN ('pending', 'in_control')
					  AND expires_at > $4
				)`, workspaceID, agentID, sessionName, s.now().UTC()).Scan(&allowed); err != nil {
				return StageTarget{}, unavailable()
			}
		}
		if !allowed {
			return StageTarget{}, forbidden("stage_session_forbidden")
		}
	}

	var machineID string
	routedToPool := false
	if botEnabled {
		poolMachineID, poolSession, routed, poolErr := s.resolveVirtualDesktopStageTarget(ctx, workspaceID, agentID, sessionName, item, cfg)
		if poolErr != nil {
			return StageTarget{}, poolErr
		}
		if routed {
			machineID = poolMachineID
			sessionName = poolSession
			routedToPool = true
		}
	}
	if !routedToPool {
		machineID, err = s.resolveTopicAgentMachineID(ctx, workspaceID, topicID, item)
		if err != nil {
			return StageTarget{}, err
		}
		if machineID == "" {
			return StageTarget{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":       "machine_missing",
				"session_name": sessionName,
			})
		}
	}
	machineName, err := s.verifyStageMachine(ctx, workspaceID, machineID, actor, routedToPool)
	if err != nil {
		var stageErr v1.APIError
		if errors.As(err, &stageErr) && stageErr.Code == v1.ErrPrecondition {
			details := map[string]any{"session_name": sessionName}
			for k, v := range stageErr.Details {
				details[k] = v
			}
			return StageTarget{}, v1.NewAPIError(v1.ErrPrecondition, details)
		}
		return StageTarget{}, err
	}

	var userName string
	_ = s.pool.QueryRow(ctx, `
		SELECT coalesce(nullif(display_name, ''), email, '')
		FROM users WHERE id = $1`, actor.UserID).Scan(&userName)

	return StageTarget{
		WorkspaceID: workspaceID,
		TopicID:     topicID,
		TopicTitle:  topicTitle,
		AgentID:     item.ID,
		AgentName:   item.Name,
		MachineID:   machineID,
		MachineName: machineName,
		SessionName: sessionName,
		TakeoverID:  trimmedTakeover,
		UserID:      actor.UserID,
		UserName:    userName,
		IsManager:   isManager,
	}, nil
}

func (s *Service) verifyStageMachine(ctx context.Context, workspaceID, machineID string, actor Actor, allowSharedDesktopPool bool) (string, error) {
	var machineName, machineKind, daemonState, ownerUserID string
	var lastSeen, revokedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT name, kind, daemon_state, coalesce(owner_user_id::text, ''), last_seen_at, revoked_at
		FROM machines
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, machineID).Scan(&machineName, &machineKind, &daemonState, &ownerUserID, &lastSeen, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_not_found", "machine_id": machineID,
		})
	}
	if err != nil {
		return "", unavailable()
	}
	if machineKind == "official" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "official_runtime_host", "machine_id": machineID,
		})
	}
	if !allowSharedDesktopPool && machineKind == "desktop" && (ownerUserID == "" || ownerUserID != actor.UserID) {
		return "", forbidden("desktop_machine_owner_only")
	}
	if machineKind != "user" && machineKind != "desktop" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_unsupported", "machine_id": machineID,
		})
	}
	if revokedAt != nil {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_revoked", "machine_id": machineID,
		})
	}
	offlineAfter := s.offlineAfter
	if offlineAfter <= 0 {
		offlineAfter = DefaultMachineOfflineAfter
	}
	if lastSeen == nil || lastSeen.Before(s.now().UTC().Add(-offlineAfter)) {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_offline", "machine_id": machineID, "daemon_state": daemonState,
		})
	}
	return machineName, nil
}

func (s *Service) resolveTopicAgentMachineID(ctx context.Context, workspaceID, topicID string, item agent.Agent) (string, error) {
	var runMachineID string
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(machine_id::text, '')
		FROM runs
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND machine_id IS NOT NULL
		ORDER BY CASE WHEN state IN ('leased', 'running') THEN 0 ELSE 1 END, created_at DESC
		LIMIT 1`, workspaceID, topicID, item.ID).Scan(&runMachineID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", unavailable()
	}
	if runMachineID != "" {
		return runMachineID, nil
	}
	return s.resolveBotMachineID(ctx, workspaceID, item, botRow{})
}

func (s *Service) resolveBotMachineID(ctx context.Context, workspaceID string, item agent.Agent, cfg botRow) (string, error) {
	var activeMachineID string
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(machine_id::text, '')
		FROM runs
		WHERE workspace_id = $1 AND agent_id = $2
		  AND state IN ('leased', 'running') AND machine_id IS NOT NULL
		ORDER BY created_at DESC
		LIMIT 1`, workspaceID, item.ID).Scan(&activeMachineID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", unavailable()
	}
	if activeMachineID != "" {
		return activeMachineID, nil
	}
	if cfg.WakeSlotID != "" {
		for _, slot := range item.RuntimePool.Slots {
			if slot.ID == cfg.WakeSlotID && slot.Enabled && slot.MachineID != "" {
				return slot.MachineID, nil
			}
		}
	}
	var fallbackSlotMachine string
	for _, slot := range item.RuntimePool.Slots {
		if !slot.Enabled || slot.MachineID == "" {
			continue
		}
		if slot.Runtime != nil && slot.Runtime.MachineState == "online" && slot.RuntimeKind != "official" {
			return slot.MachineID, nil
		}
		if fallbackSlotMachine == "" && slot.RuntimeKind != "official" {
			fallbackSlotMachine = slot.MachineID
		}
	}
	if fallbackSlotMachine != "" {
		return fallbackSlotMachine, nil
	}
	if item.MachineID != "" {
		return item.MachineID, nil
	}
	for _, slot := range item.RuntimePool.Slots {
		if slot.Enabled && slot.MachineID != "" {
			return slot.MachineID, nil
		}
	}
	return "", nil
}

// WriteStageAudit appends a tamper-evident audit entry for remote stage control or screenshot actions.
// Callers must never place raw typed keyboard text or credentials in details.
func (s *Service) WriteStageAudit(ctx context.Context, workspaceID, actorKind, actorID, agentID, action string, details map[string]any, meta RequestMeta) {
	if s == nil || s.pool == nil {
		return
	}
	aCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := audit.Write(aCtx, s.pool, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actorKind,
		ActorID:     actorID,
		Action:      action,
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     details,
	}); err != nil {
		s.logger.Warn("bot_stage_audit_failed", "action", action, "agent_id", agentID, "error", err.Error())
	}
}
