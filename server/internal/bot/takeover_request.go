package bot

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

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
	requestedSession := strings.TrimSpace(in.SessionName)
	if requestedSession != "" && !ValidateBrowserSessionName(requestedSession) {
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
	if r := strings.TrimSpace(actor.RunID); r != "" {
		if _, err := uuid.Parse(r); err == nil {
			runIDArg = &r
		}
	}
	var originUserArg *string
	if u := strings.TrimSpace(actor.UserID); u != "" {
		if _, err := uuid.Parse(u); err == nil {
			originUserArg = &u
		}
	}
	provenance := ""
	if actor.IsExternalProvenance() {
		provenance = actor.Provenance
	}

	var noticePost topic.BotNoticePost
	var cfg botRow
	created, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (Takeover, error) {
		var found bool
		cfg, found, err = loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return Takeover{}, err
		}
		if !found || !cfg.Enabled || cfg.HomeTopicID == "" {
			return Takeover{}, conflict("bot_disabled")
		}

		activeCount, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*)::int
			FROM agent_bot_takeovers
			WHERE workspace_id = $1 AND agent_id = $2
			  AND status IN ('pending', 'in_control') AND expires_at > $3`,
			workspaceID, agentID, now)
		if err != nil {
			return Takeover{}, unavailable()
		}
		if activeCount >= MaxActiveTakeoversPerBot {
			return Takeover{}, conflict("takeover_limit_reached", map[string]any{"limit": MaxActiveTakeoversPerBot})
		}

		targetTopicID := requestedTopicID
		if targetTopicID == "" && runIDArg != nil {
			runTopicID, qErr := sqlkit.QueryScalar[string](ctx, tx, `
				SELECT topic_id::text FROM runs
				WHERE workspace_id = $1 AND id = $2 AND agent_id = $3`,
				workspaceID, *runIDArg, agentID)
			if qErr == nil && runTopicID != "" {
				targetTopicID = runTopicID
			} else if qErr != nil && !sqlkit.IsNotFound(qErr) {
				return Takeover{}, unavailable()
			}
		}
		if targetTopicID == "" {
			targetTopicID = cfg.HomeTopicID
		}
		targetTopicKind := "bot_home"
		if targetTopicID != cfg.HomeTopicID {
			var topicVisibility string
			var agentInTopic, userInTopic bool
			qErr := tx.QueryRow(ctx, `
				SELECT t.kind, t.visibility,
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
				workspaceID, targetTopicID, agentID, originUserArg).Scan(&targetTopicKind, &topicVisibility, &agentInTopic, &userInTopic)
			if sqlkit.IsNotFound(qErr) {
				return Takeover{}, notFound("topic")
			}
			if qErr != nil {
				return Takeover{}, unavailable()
			}
			if !agentInTopic || (actor.Kind == "user" && topicVisibility == "private" && !userInTopic) {
				return Takeover{}, notFound("topic")
			}
		}

		sessionName := requestedSession
		if sessionName == "" {
			sessionName = v1.DefaultTopicBrowserSessionName(targetTopicID, targetTopicKind, agentID, true)
		}
		if !ValidateBrowserSessionName(sessionName) {
			return Takeover{}, invalid("session_name", "invalid_session_name")
		}

		takeoverID := uuid.NewString()
		var messageIDArg *string
		if s.topics != nil {
			causedBy := nonEmpty(actor.UserID, cfg.DelegatedBy)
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
		tk, err := sqlkit.QueryOne(ctx, tx, `
			WITH tk AS (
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
				)
				RETURNING *
			)
			SELECT `+takeoverSelectColumns+`
			FROM tk`+takeoverUsersJoin,
			scanTakeover,
			takeoverID, workspaceID, agentID, targetTopicID, runIDArg, messageIDArg,
			reason, targetURL, sessionName, provenance,
			createdByKind, actor.ID, originUserArg,
			expiresAt, now)
		if err != nil {
			return Takeover{}, internalErr()
		}
		auditActor := Actor{Kind: createdByKind, ID: actor.ID}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, auditActor, "bot.takeover.requested", map[string]any{
			"takeover_id":  tk.ID,
			"topic_id":     tk.TopicID,
			"message_id":   tk.MessageID,
			"session_name": tk.SessionName,
			"target_url":   tk.TargetURL,
			"expires_at":   tk.ExpiresAt.Format(time.RFC3339),
		}, meta); err != nil {
			return Takeover{}, err
		}
		return tk, nil
	})
	if err != nil {
		return Takeover{}, err
	}

	if s.topics != nil {
		s.topics.EmitBotNotice(ctx, noticePost, meta)
	}
	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), created, "requested", meta)
	s.notifyTakeoverRequested(ctx, workspaceID, item, cfg, actor, created)
	return created, nil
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
