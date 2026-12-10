package integration

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
)

// HandleEvent implements events.Observer so agent replies, elevation requests, and terminal run failures
// on Feishu-bound topics are automatically delivered back to the linked Feishu chat/thread.
func (s *Service) HandleEvent(ctx context.Context, envelope v1.EventEnvelope) {
	if s == nil || s.pool == nil {
		return
	}
	switch envelope.Type {
	case v1.EventMessageCreated, v1.EventOperationRequested, v1.EventRunFailed:
	default:
		return
	}
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		switch envelope.Type {
		case v1.EventMessageCreated:
			s.onAgentMessageCreated(bgCtx, envelope)
		case v1.EventOperationRequested:
			s.onOperationRequested(bgCtx, envelope)
		case v1.EventRunFailed:
			s.onRunFailed(bgCtx, envelope)
		}
	}()
}

type boundThreadTarget struct {
	IntegrationID         string
	ExternalChatID        string
	ChatType              string
	LastExternalMessageID string
}

func (s *Service) activeFeishuBindingsForTopic(ctx context.Context, workspaceID, topicID, agentID string) []boundThreadTarget {
	rows, err := s.pool.Query(ctx, `
		SELECT th.integration_id::text, th.external_chat_id, th.chat_type, th.last_external_message_id
		FROM agent_integration_threads th
		JOIN agent_integrations i ON i.id = th.integration_id AND i.workspace_id = th.workspace_id
		WHERE th.workspace_id = $1 AND th.topic_id = $2 AND th.agent_id = $3
		  AND th.active = true AND i.enabled = true AND i.provider = 'feishu'`,
		workspaceID, topicID, agentID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []boundThreadTarget
	for rows.Next() {
		var t boundThreadTarget
		if rows.Scan(&t.IntegrationID, &t.ExternalChatID, &t.ChatType, &t.LastExternalMessageID) == nil {
			out = append(out, t)
		}
	}
	return out
}

func (s *Service) onAgentMessageCreated(ctx context.Context, envelope v1.EventEnvelope) {
	if envelope.Subject.TopicID == "" || envelope.Subject.MessageID == "" {
		return
	}
	var payload v1.MessageCreatedPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil || payload.Kind != "agent" {
		return
	}
	agentID := payload.AuthorID
	if agentID == "" {
		agentID = envelope.Subject.AgentID
	}
	if agentID == "" {
		return
	}
	targets := s.activeFeishuBindingsForTopic(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, agentID)
	if len(targets) == 0 {
		return
	}

	var body string
	err := s.pool.QueryRow(ctx, `
		SELECT body FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND id = $3 AND withdrawn_at IS NULL`,
		envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.MessageID).Scan(&body)
	if err != nil {
		return
	}

	type msgFile struct {
		ID          string
		Name        string
		ContentType string
	}
	var attachments []msgFile
	if rows, err := s.pool.Query(ctx, `
		SELECT f.id::text, f.name, f.content_type
		FROM topic_message_attachments a
		JOIN files f ON f.id = a.file_id AND f.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.message_id = $2 AND a.status = 'attached' AND f.deleted_at IS NULL
		ORDER BY a.created_at ASC`,
		envelope.WorkspaceID, envelope.Subject.MessageID); err == nil {
		for rows.Next() {
			var af msgFile
			if rows.Scan(&af.ID, &af.Name, &af.ContentType) == nil {
				attachments = append(attachments, af)
			}
		}
		rows.Close()
	}

	if strings.TrimSpace(body) == "" && len(attachments) == 0 {
		return
	}

	for _, target := range targets {
		if !s.claimDelivery(ctx, target.IntegrationID, "outbound", "msg:"+envelope.Subject.MessageID, "", envelope.Subject.MessageID) {
			continue
		}
		row, secrets, err := s.loadIntegrationByID(ctx, target.IntegrationID)
		if err != nil || !row.Enabled {
			continue
		}
		client := s.clientForRow(row, secrets)
		replyInThread := target.ChatType == "group" && boolVal(row.Config, "reply_in_thread", true)
		replyFormat := stringVal(row.Config, "reply_format")
		topicLink := s.topicURL(envelope.Subject.TopicID)

		sendOne := func(msgType, content string) error {
			var err error
			if target.LastExternalMessageID != "" {
				_, err = client.ReplyMessage(ctx, target.LastExternalMessageID, msgType, content, replyInThread)
				if err == nil {
					return nil
				}
			}
			_, err = client.SendMessage(ctx, "chat_id", target.ExternalChatID, msgType, content)
			return err
		}

		if strings.TrimSpace(body) != "" {
			chunks := feishu.SplitMarkdownChunks(body, 26000)
			for idx, chunk := range chunks {
				var err error
				if replyFormat == ReplyFormatText {
					err = sendOne("text", feishu.TextContentJSON(chunk))
				} else {
					link := ""
					if idx == len(chunks)-1 {
						link = topicLink
					}
					card := feishu.BuildAgentReplyCard(row.AgentName, chunk, link, "")
					err = sendOne("interactive", feishu.CardJSON(card))
				}
				if err != nil {
					s.logger.Warn("feishu_outbound_reply_failed", "integration_id", row.ID, "error", err)
					break
				}
				_, _ = s.pool.Exec(ctx, `UPDATE agent_integrations SET outbound_count = outbound_count + 1, updated_at = now() WHERE id = $1`, row.ID)
			}
		}

		// Upload and deliver image/file attachments back to Feishu.
		if s.files != nil {
			for _, af := range attachments {
				_, fh, err := s.files.Open(ctx, envelope.WorkspaceID, af.ID)
				if err != nil {
					continue
				}
				data, readErr := io.ReadAll(io.LimitReader(fh, 20<<20))
				_ = fh.Close()
				if readErr != nil || len(data) == 0 {
					continue
				}
				if strings.HasPrefix(strings.ToLower(af.ContentType), "image/") {
					if imgKey, err := client.UploadImage(ctx, af.Name, data); err == nil && imgKey != "" {
						_ = sendOne("image", feishu.ImageContentJSON(imgKey))
					}
				} else {
					if fileKey, err := client.UploadFile(ctx, af.Name, data); err == nil && fileKey != "" {
						_ = sendOne("file", feishu.FileContentJSON(fileKey))
					}
				}
			}
		}
	}
}

func (s *Service) onOperationRequested(ctx context.Context, envelope v1.EventEnvelope) {
	if envelope.Subject.TopicID == "" || envelope.Subject.OperationID == "" || envelope.Subject.AgentID == "" {
		return
	}
	var payload v1.OperationRequestedPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return
	}
	targets := s.activeFeishuBindingsForTopic(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.AgentID)
	if len(targets) == 0 {
		return
	}
	var topicTitle string
	_ = s.pool.QueryRow(ctx, `SELECT title FROM topics WHERE workspace_id = $1 AND id = $2`, envelope.WorkspaceID, envelope.Subject.TopicID).Scan(&topicTitle)

	for _, target := range targets {
		row, secrets, err := s.loadIntegrationByID(ctx, target.IntegrationID)
		if err != nil || !row.Enabled {
			continue
		}
		if !boolVal(row.Config, "interactive_approvals", true) {
			continue
		}
		if !s.claimDelivery(ctx, row.ID, "outbound", "op:"+envelope.Subject.OperationID, "", "") {
			continue
		}
		client := s.clientForRow(row, secrets)
		card := feishu.BuildApprovalCard(feishu.ApprovalCardInput{
			AgentName:       row.AgentName,
			TopicTitle:      topicTitle,
			PermissionPoint: payload.PermissionPoint,
			Target:          payload.TargetResource,
			OperationID:     envelope.Subject.OperationID,
			IntegrationID:   row.ID,
			LinkURL:         s.topicURL(envelope.Subject.TopicID),
			Interactive:     true,
		})
		replyInThread := target.ChatType == "group" && boolVal(row.Config, "reply_in_thread", true)
		if target.LastExternalMessageID != "" {
			if _, err := client.ReplyMessage(ctx, target.LastExternalMessageID, "interactive", feishu.CardJSON(card), replyInThread); err == nil {
				continue
			}
		}
		_, _ = client.SendMessage(ctx, "chat_id", target.ExternalChatID, "interactive", feishu.CardJSON(card))
	}
}

func (s *Service) onRunFailed(ctx context.Context, envelope v1.EventEnvelope) {
	if envelope.Subject.TopicID == "" || envelope.Subject.RunID == "" || envelope.Subject.AgentID == "" {
		return
	}
	var state, reason string
	err := s.pool.QueryRow(ctx, `
		SELECT state, coalesce(failure_reason, '')
		FROM runs WHERE workspace_id = $1 AND id = $2`,
		envelope.WorkspaceID, envelope.Subject.RunID).Scan(&state, &reason)
	if err != nil || state != "failed" {
		return
	}
	targets := s.activeFeishuBindingsForTopic(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.AgentID)
	if len(targets) == 0 {
		return
	}
	for _, target := range targets {
		if !s.claimDelivery(ctx, target.IntegrationID, "outbound", "runfail:"+envelope.Subject.RunID, "", "") {
			continue
		}
		row, secrets, err := s.loadIntegrationByID(ctx, target.IntegrationID)
		if err != nil || !row.Enabled {
			continue
		}
		client := s.clientForRow(row, secrets)
		detail := "智能体执行失败，请在 PodGents 中查看日志或重试。"
		if strings.TrimSpace(reason) != "" {
			detail = "智能体执行失败：" + strings.TrimSpace(reason)
		}
		card := feishu.BuildNotificationCard("error", row.AgentName+" · 运行失败", detail, s.topicURL(envelope.Subject.TopicID), "查看运行详情")
		replyInThread := target.ChatType == "group" && boolVal(row.Config, "reply_in_thread", true)
		if target.LastExternalMessageID != "" {
			if _, err := client.ReplyMessage(ctx, target.LastExternalMessageID, "interactive", feishu.CardJSON(card), replyInThread); err == nil {
				continue
			}
		}
		_, _ = client.SendMessage(ctx, "chat_id", target.ExternalChatID, "interactive", feishu.CardJSON(card))
	}
}
