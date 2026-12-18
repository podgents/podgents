package integration

import (
	"context"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// SendMessage proactively pushes a message or interactive card through an agent's Feishu integration.
// Usable by managers or by the agent itself during an active run.
func (s *Service) SendMessage(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, in SendInput) (SendResult, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor); err != nil {
		return SendResult{}, err
	}
	if actor.Kind == "agent" && actor.ID != agentID {
		return SendResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "integration_agent_mismatch"})
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return SendResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "text", "reason": "required"})
	}
	row, secrets, err := s.loadIntegrationWithSecrets(ctx, workspaceID, agentID, integrationID)
	if err != nil {
		return SendResult{}, err
	}
	if !row.Enabled {
		return SendResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "integration_disabled"})
	}
	if row.Provider != ProviderFeishu {
		return SendResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "provider_unavailable"})
	}

	receiveType := strings.TrimSpace(in.ReceiveIDType)
	receiveID := strings.TrimSpace(in.ReceiveID)
	if receiveID == "" {
		// Fall back to the most recently active chat bound to this integration.
		latestChatID, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT external_chat_id FROM agent_integration_threads
			WHERE integration_id = $1 AND active = true
			ORDER BY last_activity_at DESC LIMIT 1`, integrationID)
		if latestChatID != "" {
			receiveType = "chat_id"
			receiveID = latestChatID
		} else if actor.UserID != "" {
			if bound, ok := s.findExternalIdentityByUser(ctx, workspaceID, actor.UserID, ProviderFeishu); ok {
				receiveType = "open_id"
				receiveID = bound.ExternalUserID
			}
		}
	}
	if receiveID == "" {
		return SendResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "receive_id", "reason": "required"})
	}
	if receiveType == "" {
		receiveType = "chat_id"
	}

	client := s.clientForRow(row, secrets)
	format := strings.ToLower(strings.TrimSpace(in.Format))
	if format == "" {
		format = ReplyFormatCard
	}
	var msgID string
	if format == ReplyFormatText {
		msgID, err = client.SendMessage(ctx, receiveType, receiveID, "text", feishu.TextContentJSON(text))
	} else {
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = row.AgentName
		}
		linkURL := s.resolveDeepLink(in.Link)
		var card map[string]any
		if linkURL != "" {
			card = feishu.BuildNotificationCard("info", title, text, linkURL, "")
		} else {
			card = feishu.BuildAgentReplyCard(title, text, "")
		}
		msgID, err = client.SendMessage(ctx, receiveType, receiveID, "interactive", feishu.CardJSON(card))
	}
	if err != nil {
		return SendResult{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "feishu_delivery_failed", "detail": err.Error()})
	}
	s.incrementOutboundCount(ctx, integrationID, 1)
	return SendResult{MessageID: msgID, ReceiveIDType: receiveType, ReceiveID: receiveID}, nil
}

// ListThreads returns active external chat/thread to PodGents topic mappings for an integration.
func (s *Service) ListThreads(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor) ([]ThreadBinding, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT th.id::text, th.integration_id::text, th.agent_id::text,
		       th.external_chat_id, th.external_thread_key, th.chat_type, th.chat_name,
		       th.topic_id::text, coalesce(t.title, ''), th.last_external_message_id,
		       th.last_activity_at, th.active, th.created_at
		FROM agent_integration_threads th
		LEFT JOIN topics t ON t.id = th.topic_id AND t.workspace_id = th.workspace_id
		WHERE th.workspace_id = $1 AND th.agent_id = $2 AND th.integration_id = $3 AND th.active = true
		ORDER BY th.last_activity_at DESC
		LIMIT 50`,
		func(sc sqlkit.Scanner) (ThreadBinding, error) {
			var item ThreadBinding
			err := sc.Scan(
				&item.ID, &item.IntegrationID, &item.AgentID,
				&item.ExternalChatID, &item.ExternalThreadKey, &item.ChatType, &item.ChatName,
				&item.TopicID, &item.TopicTitle, &item.LastExternalMessageID,
				&item.LastActivityAt, &item.Active, &item.CreatedAt,
			)
			item.LastActivityAt = item.LastActivityAt.UTC()
			item.CreatedAt = item.CreatedAt.UTC()
			return item, err
		}, workspaceID, agentID, integrationID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// UnbindThread deactivates one chat-to-topic thread mapping so the next message opens a fresh topic.
func (s *Service) UnbindThread(ctx context.Context, workspaceID, agentID, integrationID, threadID string, actor Actor) error {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(threadID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_integration_threads
		SET active = false, updated_at = now()
		WHERE workspace_id = $1 AND agent_id = $2 AND integration_id = $3 AND id = $4 AND active = true`,
		workspaceID, agentID, integrationID, threadID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if row, secrets, loadErr := s.loadIntegrationByID(ctx, integrationID); loadErr == nil && row.Provider == ProviderFeishu {
		s.clearThreadPendingReactions(ctx, threadID, s.clientForRow(row, secrets))
	}
	return nil
}
