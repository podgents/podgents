package integration

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

type boundThreadTarget struct {
	ThreadID              string
	IntegrationID         string
	ExternalChatID        string
	ChatType              string
	LastExternalMessageID string
	HasPendingReactions   bool
}

type pendingReaction struct {
	MessageID  string `json:"message_id"`
	ReactionID string `json:"reaction_id"`
}

func encodePendingReactionArray(msgID, reactionID string) []byte {
	msgID = strings.TrimSpace(msgID)
	reactionID = strings.TrimSpace(reactionID)
	if msgID == "" || reactionID == "" {
		return []byte("[]")
	}
	return sqlkit.MarshalJSONOr([]pendingReaction{{MessageID: msgID, ReactionID: reactionID}}, []byte("[]"))
}

func (s *Service) activeFeishuBindingsForTopic(ctx context.Context, workspaceID, topicID, agentID string) []boundThreadTarget {
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT th.id::text, th.integration_id::text, th.external_chat_id, th.chat_type, th.last_external_message_id,
		       jsonb_array_length(th.pending_reactions) > 0
		FROM agent_integration_threads th
		JOIN agent_integrations i ON i.id = th.integration_id AND i.workspace_id = th.workspace_id
		WHERE th.workspace_id = $1 AND th.topic_id = $2 AND th.agent_id = $3
		  AND th.active = true AND i.enabled = true AND i.provider = 'feishu'`,
		func(sc sqlkit.Scanner) (boundThreadTarget, error) {
			var t boundThreadTarget
			err := sc.Scan(&t.ThreadID, &t.IntegrationID, &t.ExternalChatID, &t.ChatType, &t.LastExternalMessageID, &t.HasPendingReactions)
			return t, err
		}, workspaceID, topicID, agentID)
	if err != nil {
		return nil
	}
	return out
}

func (s *Service) clearThreadPendingReactions(ctx context.Context, threadID string, client *feishu.Client) {
	if s == nil || s.pool == nil || threadID == "" || client == nil {
		return
	}
	raw, err := sqlkit.QueryScalar[[]byte](ctx, s.pool, `
		WITH prev AS (
			SELECT id, pending_reactions
			FROM agent_integration_threads
			WHERE id = $1 AND jsonb_array_length(pending_reactions) > 0
			FOR UPDATE
		)
		UPDATE agent_integration_threads t
		SET pending_reactions = '[]'::jsonb, updated_at = now()
		FROM prev
		WHERE t.id = prev.id
		RETURNING prev.pending_reactions`, threadID)
	if err != nil || len(raw) == 0 {
		return
	}
	var items []pendingReaction
	if err := json.Unmarshal(raw, &items); err != nil {
		return
	}
	for _, item := range items {
		if item.MessageID == "" || item.ReactionID == "" {
			continue
		}
		if err := client.DeleteReaction(ctx, item.MessageID, item.ReactionID); err != nil {
			s.logger.Warn("feishu_delete_reaction_failed", "thread_id", threadID, "message_id", item.MessageID, "error", err)
		}
	}
}

func (s *Service) claimDelivery(ctx context.Context, integrationID, direction, dedupeKey, extMsgID, topicMsgID string) bool {
	if integrationID == "" || dedupeKey == "" {
		return false
	}
	var topicMsgUUID any
	if _, err := uuid.Parse(topicMsgID); err == nil {
		topicMsgUUID = topicMsgID
	}
	expiresAt := s.now().UTC().Add(DeliveryRetention)
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO agent_integration_deliveries (integration_id, direction, dedupe_key, external_message_id, topic_message_id, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (integration_id, direction, dedupe_key) DO NOTHING`,
		integrationID, direction, dedupeKey, extMsgID, topicMsgUUID, expiresAt)
	return err == nil && tag.RowsAffected() > 0
}

func (s *Service) resolveOrCreateTopic(
	ctx context.Context,
	row integrationRow,
	client *feishu.Client,
	originUserID, chatID, chatType, threadKey, msgID, senderOpenID, reactionID, body, bodyFormat string,
	attachmentIDs []string,
) (string, bool, error) {
	// 1. Reuse an existing active thread binding and record latest message + pending reaction before posting.
	var existingThreadID, existingTopicID string
	err := s.pool.QueryRow(ctx, `
		SELECT th.id::text, th.topic_id::text
		FROM agent_integration_threads th
		JOIN topics t ON t.id = th.topic_id AND t.deleted_at IS NULL
		WHERE th.integration_id = $1 AND th.external_chat_id = $2 AND th.external_thread_key = $3 AND th.active = true`,
		row.ID, chatID, threadKey).Scan(&existingThreadID, &existingTopicID)
	if err == nil && existingTopicID != "" {
		s.recordInboundThreadActivity(ctx, existingThreadID, msgID, senderOpenID, reactionID)
		return existingTopicID, false, nil
	}

	// 2. If configured for Bot Home routing in DM chats and Bot mode is enabled, bind to the Bot's home topic.
	if chatType == "p2p" && stringVal(row.Config, "session_mode") == SessionModeBotHome {
		homeTopicID, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT coalesce(home_topic_id::text, '') FROM agent_bots
			WHERE workspace_id = $1 AND agent_id = $2 AND enabled = true`,
			row.WorkspaceID, row.AgentID)
		if homeTopicID != "" {
			if err := s.saveThreadBinding(ctx, row, chatID, threadKey, chatType, "私聊", homeTopicID, msgID, senderOpenID, reactionID); err == nil {
				return homeTopicID, false, nil
			}
		}
	}

	// 3. Create a fresh PodGents Topic and bind this chat/thread to it.
	created, err := s.createBoundTopic(ctx, row, client, originUserID, chatID, chatType, threadKey, msgID, senderOpenID, reactionID, "", body, bodyFormat, attachmentIDs)
	if err != nil {
		return "", false, err
	}
	return created.ID, true, nil
}

func (s *Service) createBoundTopic(
	ctx context.Context,
	row integrationRow,
	client *feishu.Client,
	originUserID, chatID, chatType, threadKey, msgID, senderOpenID, reactionID, explicitTitle, body, bodyFormat string,
	attachmentIDs []string,
) (topic.Topic, error) {
	if s.topics == nil {
		return topic.Topic{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	chatName := ""
	if chatType == "group" {
		if info, err := client.GetChatInfo(ctx, chatID); err == nil {
			chatName = strings.TrimSpace(info.Name)
		}
	}
	title := strings.TrimSpace(explicitTitle)
	if title == "" {
		if chatName != "" {
			title = "飞书 · " + chatName
		} else if body != "" {
			title = truncateRunes(strings.ReplaceAll(body, "\n", " "), 40)
		} else {
			title = "飞书对话 · " + row.AgentName
		}
	}

	visibility := "public"
	if agentVis, err := sqlkit.QueryScalar[string](ctx, s.pool,
		`SELECT visibility FROM agents WHERE workspace_id = $1 AND id = $2`,
		row.WorkspaceID, row.AgentID); err == nil && agentVis == "private" {
		visibility = "private"
	}

	created, err := s.topics.CreateWithActor(ctx, row.WorkspaceID, topic.Actor{
		Kind:   "user",
		ID:     originUserID,
		UserID: originUserID,
	}, topic.CreateInput{
		Title:      title,
		Visibility: visibility,
		Mode:       "directed",
		Owner:      &topic.ParticipantInput{Kind: "user", ID: originUserID},
		Participants: []topic.ParticipantInput{
			{Kind: "user", ID: originUserID},
			{Kind: "agent", ID: row.AgentID},
		},
		FirstMessage: topic.MessageInput{
			BodyFormat:    bodyFormat,
			Body:          body,
			Mentions:      []string{row.AgentID},
			AttachmentIDs: attachmentIDs,
			Meta: map[string]any{
				"source":             "feishu",
				"integration_id":     row.ID,
				"feishu_chat_id":     chatID,
				"feishu_chat_type":   chatType,
				"feishu_message_id":  msgID,
				"feishu_sender_open": senderOpenID,
			},
			ClientMessageID: "feishu:" + msgID,
		},
	}, topic.RequestMeta{RequestID: "feishu-" + msgID, TraceID: "feishu-" + msgID})
	if err != nil {
		return topic.Topic{}, err
	}
	if err := s.saveThreadBinding(ctx, row, chatID, threadKey, chatType, chatName, created.ID, msgID, senderOpenID, reactionID); err != nil {
		return topic.Topic{}, err
	}
	return created, nil
}

func (s *Service) saveThreadBinding(ctx context.Context, row integrationRow, chatID, threadKey, chatType, chatName, topicID, msgID, senderOpenID, reactionID string) error {
	pendingJSON := encodePendingReactionArray(msgID, reactionID)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO agent_integration_threads (
			workspace_id, integration_id, agent_id, external_chat_id, external_thread_key,
			chat_type, chat_name, topic_id, last_external_message_id, last_sender_external_id,
			pending_reactions, last_activity_at, active
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::uuid,$9,$10,$11::jsonb,now(),true)
		ON CONFLICT (integration_id, external_chat_id, external_thread_key) WHERE active = true
		DO UPDATE SET topic_id = EXCLUDED.topic_id,
		              last_external_message_id = EXCLUDED.last_external_message_id,
		              last_sender_external_id = EXCLUDED.last_sender_external_id,
		              pending_reactions = agent_integration_threads.pending_reactions || EXCLUDED.pending_reactions,
		              last_activity_at = now(),
		              updated_at = now()`,
		row.WorkspaceID, row.ID, row.AgentID, chatID, threadKey, chatType, chatName, topicID, msgID, senderOpenID, pendingJSON)
	return err
}

func (s *Service) recordInboundThreadActivity(ctx context.Context, threadID, msgID, senderOpenID, reactionID string) {
	pendingJSON := encodePendingReactionArray(msgID, reactionID)
	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integration_threads
		SET last_external_message_id = $2,
		    last_sender_external_id = $3,
		    pending_reactions = pending_reactions || $4::jsonb,
		    last_activity_at = now(),
		    updated_at = now()
		WHERE id = $1`,
		threadID, msgID, senderOpenID, pendingJSON)
}

func (s *Service) deactivateChatThread(ctx context.Context, integrationID, chatID, threadKey string) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integration_threads SET active = false, updated_at = now()
		WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3 AND active = true`,
		integrationID, chatID, threadKey)
}

func (s *Service) removePendingReaction(ctx context.Context, integrationID, chatID, threadKey string, client *feishu.Client, msgID, reactionID string) {
	if reactionID == "" {
		return
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integration_threads
		SET pending_reactions = COALESCE((
			SELECT jsonb_agg(elem)
			FROM jsonb_array_elements(pending_reactions) AS elem
			WHERE elem->>'reaction_id' <> $4
		), '[]'::jsonb),
		    updated_at = now()
		WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3 AND active = true`,
		integrationID, chatID, threadKey, reactionID)
	if client != nil && msgID != "" {
		_ = client.DeleteReaction(ctx, msgID, reactionID)
	}
}

func (s *Service) clearActiveThreadPendingReactions(ctx context.Context, integrationID, chatID, threadKey string, client *feishu.Client) {
	threadID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT id::text FROM agent_integration_threads
		WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3
		  AND active = true AND jsonb_array_length(pending_reactions) > 0`,
		integrationID, chatID, threadKey)
	if err != nil || threadID == "" {
		return
	}
	s.clearThreadPendingReactions(ctx, threadID, client)
}
