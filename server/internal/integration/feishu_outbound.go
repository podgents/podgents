package integration

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

var (
	feishuInlineImageAttachmentRe = regexp.MustCompile(`!\[[^\]]*\]\(attachment:[0-9a-fA-F-]+\)`)
	feishuFileAttachmentRe        = regexp.MustCompile(`\[([^\]]+)\]\(attachment:[0-9a-fA-F-]+\)`)
	feishuInternalMentionRe       = regexp.MustCompile(`\[([^\]]+)\]\(mention:[^)]+\)`)
	feishuBlockDirectiveRe        = regexp.MustCompile(`(?m)^[ \t]*:::block[ \t]+\S+[ \t]*$`)
	feishuExcessBlankLinesRe      = regexp.MustCompile(`\n{3,}`)
)

// sanitizeFeishuOutboundMarkdown strips PodGents-internal attachment/mention/block directives
// before rendering an agent message in Feishu (referenced images/files are sent natively).
func sanitizeFeishuOutboundMarkdown(raw string) string {
	cleaned := feishuInlineImageAttachmentRe.ReplaceAllString(raw, "")
	cleaned = feishuFileAttachmentRe.ReplaceAllString(cleaned, "`$1`")
	cleaned = feishuInternalMentionRe.ReplaceAllString(cleaned, "$1")
	cleaned = feishuBlockDirectiveRe.ReplaceAllString(cleaned, "")
	cleaned = feishuExcessBlankLinesRe.ReplaceAllString(cleaned, "\n\n")
	return strings.TrimSpace(cleaned)
}

// HandleEvent implements events.Observer so agent replies, elevation requests, and terminal run outcomes
// on Feishu-bound topics are automatically delivered back to the linked Feishu chat/thread.
func (s *Service) HandleEvent(ctx context.Context, envelope v1.EventEnvelope) {
	if s == nil || s.pool == nil {
		return
	}
	switch envelope.Type {
	case v1.EventMessageCreated,
		v1.EventOperationRequested,
		v1.EventRunFailed,
		v1.EventRunSucceeded,
		v1.EventRunCancelled,
		v1.EventRunNoReply,
		v1.EventRunResultUnknown:
	default:
		return
	}
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		switch envelope.Type {
		case v1.EventMessageCreated:
			s.onAgentMessageCreated(bgCtx, envelope)
		case v1.EventOperationRequested:
			s.onOperationRequested(bgCtx, envelope)
		case v1.EventRunFailed:
			s.onRunFailed(bgCtx, envelope)
		case v1.EventRunSucceeded, v1.EventRunCancelled, v1.EventRunNoReply, v1.EventRunResultUnknown:
			s.onRunTerminalClearReactions(bgCtx, envelope)
		}
	}()
}

func targetIntegrationIDs(targets []boundThreadTarget) []string {
	ids := make([]string, 0, len(targets))
	for _, t := range targets {
		ids = append(ids, t.IntegrationID)
	}
	return ids
}

func deliverToFeishuTarget(ctx context.Context, client *feishu.Client, target boundThreadTarget, replyInThread bool, msgType, content string) error {
	if target.LastExternalMessageID != "" {
		if _, err := client.ReplyMessage(ctx, target.LastExternalMessageID, msgType, content, replyInThread); err == nil {
			return nil
		}
	}
	_, err := client.SendMessage(ctx, "chat_id", target.ExternalChatID, msgType, content)
	return err
}

func (s *Service) incrementOutboundCount(ctx context.Context, integrationID string, delta int) {
	if delta <= 0 {
		return
	}
	_, _ = s.pool.Exec(ctx, `UPDATE agent_integrations SET outbound_count = outbound_count + $2, updated_at = now() WHERE id = $1`, integrationID, delta)
}

func (s *Service) hasActiveAgentRun(ctx context.Context, workspaceID, topicID, agentID string) bool {
	if s == nil || s.pool == nil || workspaceID == "" || topicID == "" || agentID == "" {
		return false
	}
	exists, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS(
			SELECT 1 FROM runs
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3
			  AND state IN ('queued','leased','running','waiting')
		)`, workspaceID, topicID, agentID)
	return err == nil && exists
}

type outboundAttachment struct {
	ID          string
	Name        string
	ContentType string
	Data        []byte
}

func (s *Service) loadOutboundAttachments(ctx context.Context, workspaceID, messageID string) []outboundAttachment {
	files, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT f.id::text, f.name, f.content_type
		FROM topic_message_attachments a
		JOIN files f ON f.id = a.file_id AND f.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.message_id = $2 AND a.status = 'attached' AND f.deleted_at IS NULL
		ORDER BY a.created_at ASC`,
		func(sc sqlkit.Scanner) (outboundAttachment, error) {
			var af outboundAttachment
			err := sc.Scan(&af.ID, &af.Name, &af.ContentType)
			return af, err
		}, workspaceID, messageID)
	if err != nil || len(files) == 0 || s.files == nil {
		return nil
	}
	loaded := make([]outboundAttachment, 0, len(files))
	for _, af := range files {
		_, fh, openErr := s.files.Open(ctx, workspaceID, af.ID)
		if openErr != nil {
			s.logger.Warn("feishu_outbound_attachment_open_failed", "file_id", af.ID, "error", openErr)
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(fh, 20<<20))
		_ = fh.Close()
		if readErr != nil || len(data) == 0 {
			continue
		}
		af.Data = data
		loaded = append(loaded, af)
	}
	return loaded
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

	body, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT body FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND id = $3 AND withdrawn_at IS NULL`,
		envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.MessageID)
	if err != nil {
		return
	}

	attachments := s.loadOutboundAttachments(ctx, envelope.WorkspaceID, envelope.Subject.MessageID)
	cleanBody := sanitizeFeishuOutboundMarkdown(body)
	if cleanBody == "" && len(attachments) == 0 {
		return
	}

	loaded := s.loadIntegrationsWithSecretsByIDs(ctx, targetIntegrationIDs(targets))
	chunks := feishu.SplitMarkdownChunks(cleanBody, 26000)

	for _, target := range targets {
		if !s.claimDelivery(ctx, target.IntegrationID, "outbound", "msg:"+envelope.Subject.MessageID, "", envelope.Subject.MessageID) {
			continue
		}
		entry, ok := loaded[target.IntegrationID]
		if !ok || !entry.row.Enabled {
			continue
		}
		row := entry.row
		client := s.clientForRow(row, entry.secrets)
		replyInThread := target.ChatType == "group" && boolVal(row.Config, "reply_in_thread", true)
		replyFormat := stringVal(row.Config, "reply_format")
		sentCount := 0

		for _, chunk := range chunks {
			var sendErr error
			if replyFormat == ReplyFormatText {
				sendErr = deliverToFeishuTarget(ctx, client, target, replyInThread, "text", feishu.TextContentJSON(chunk))
			} else {
				card := feishu.BuildAgentReplyCard(row.AgentName, chunk, "")
				sendErr = deliverToFeishuTarget(ctx, client, target, replyInThread, "interactive", feishu.CardJSON(card))
			}
			if sendErr != nil {
				s.logger.Warn("feishu_outbound_reply_failed", "integration_id", row.ID, "error", sendErr)
				break
			}
			sentCount++
		}

		for _, af := range attachments {
			if strings.HasPrefix(strings.ToLower(af.ContentType), "image/") {
				imgKey, upErr := client.UploadImage(ctx, af.Name, af.Data)
				if upErr != nil || imgKey == "" {
					s.logger.Warn("feishu_outbound_image_upload_failed", "integration_id", row.ID, "file_id", af.ID, "error", upErr)
					continue
				}
				if sendErr := deliverToFeishuTarget(ctx, client, target, replyInThread, "image", feishu.ImageContentJSON(imgKey)); sendErr != nil {
					s.logger.Warn("feishu_outbound_image_send_failed", "integration_id", row.ID, "file_id", af.ID, "error", sendErr)
				} else {
					sentCount++
				}
			} else {
				fileKey, upErr := client.UploadFile(ctx, af.Name, af.Data)
				if upErr != nil || fileKey == "" {
					s.logger.Warn("feishu_outbound_file_upload_failed", "integration_id", row.ID, "file_id", af.ID, "error", upErr)
					continue
				}
				if sendErr := deliverToFeishuTarget(ctx, client, target, replyInThread, "file", feishu.FileContentJSON(fileKey)); sendErr != nil {
					s.logger.Warn("feishu_outbound_file_send_failed", "integration_id", row.ID, "file_id", af.ID, "error", sendErr)
				} else {
					sentCount++
				}
			}
		}

		s.incrementOutboundCount(ctx, row.ID, sentCount)
		s.clearThreadPendingReactions(ctx, target.ThreadID, client)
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
	topicTitle, _ := sqlkit.QueryScalar[string](ctx, s.pool, `SELECT title FROM topics WHERE workspace_id = $1 AND id = $2`, envelope.WorkspaceID, envelope.Subject.TopicID)
	loaded := s.loadIntegrationsWithSecretsByIDs(ctx, targetIntegrationIDs(targets))

	for _, target := range targets {
		entry, ok := loaded[target.IntegrationID]
		if !ok || !entry.row.Enabled || !boolVal(entry.row.Config, "interactive_approvals", true) {
			continue
		}
		row := entry.row
		if !s.claimDelivery(ctx, row.ID, "outbound", "op:"+envelope.Subject.OperationID, "", "") {
			continue
		}
		client := s.clientForRow(row, entry.secrets)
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
		_ = deliverToFeishuTarget(ctx, client, target, replyInThread, "interactive", feishu.CardJSON(card))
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
	loaded := s.loadIntegrationsWithSecretsByIDs(ctx, targetIntegrationIDs(targets))
	hasActiveRun := s.hasActiveAgentRun(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.AgentID)

	for _, target := range targets {
		if !s.claimDelivery(ctx, target.IntegrationID, "outbound", "runfail:"+envelope.Subject.RunID, "", "") {
			continue
		}
		entry, ok := loaded[target.IntegrationID]
		if !ok || !entry.row.Enabled {
			continue
		}
		row := entry.row
		client := s.clientForRow(row, entry.secrets)
		detail := "智能体执行失败，请在 PodGents 中查看日志或重试。"
		if trimmed := strings.TrimSpace(reason); trimmed != "" {
			detail = "智能体执行失败：" + trimmed
		}
		card := feishu.BuildNotificationCard("error", row.AgentName+" · 运行失败", detail, s.topicURL(envelope.Subject.TopicID), "查看运行详情")
		replyInThread := target.ChatType == "group" && boolVal(row.Config, "reply_in_thread", true)
		_ = deliverToFeishuTarget(ctx, client, target, replyInThread, "interactive", feishu.CardJSON(card))
		if !hasActiveRun {
			s.clearThreadPendingReactions(ctx, target.ThreadID, client)
		}
	}
}

func (s *Service) onRunTerminalClearReactions(ctx context.Context, envelope v1.EventEnvelope) {
	if envelope.Subject.TopicID == "" || envelope.Subject.AgentID == "" {
		return
	}
	if s.hasActiveAgentRun(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.AgentID) {
		return
	}
	targets := s.activeFeishuBindingsForTopic(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.AgentID)
	pendingIDs := make([]string, 0, len(targets))
	for _, t := range targets {
		if t.HasPendingReactions {
			pendingIDs = append(pendingIDs, t.IntegrationID)
		}
	}
	if len(pendingIDs) == 0 {
		return
	}
	loaded := s.loadIntegrationsWithSecretsByIDs(ctx, pendingIDs)
	for _, target := range targets {
		if !target.HasPendingReactions {
			continue
		}
		if entry, ok := loaded[target.IntegrationID]; ok && entry.row.Enabled {
			s.clearThreadPendingReactions(ctx, target.ThreadID, s.clientForRow(entry.row, entry.secrets))
		}
	}
}
