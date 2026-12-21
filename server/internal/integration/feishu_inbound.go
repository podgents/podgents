package integration

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/topic"
)

// HandleFeishuHTTPWebhook handles an incoming Feishu HTTP event/card callback for a path token.
// It validates optional signatures/tokens, decrypts encrypted payloads, answers url_verification
// challenges, and dispatches events or card actions.
func (s *Service) HandleFeishuHTTPWebhook(ctx context.Context, pathToken string, headers http.Header, rawBody []byte) ([]byte, int, error) {
	row, secrets, err := s.loadIntegrationByPathToken(ctx, ProviderFeishu, pathToken)
	if err != nil {
		return nil, http.StatusNotFound, err
	}
	encryptKey := strings.TrimSpace(secrets["encrypt_key"])
	verifyToken := strings.TrimSpace(secrets["verification_token"])

	var rawEnv feishu.EventEnvelope
	if err := json.Unmarshal(rawBody, &rawEnv); err != nil {
		return nil, http.StatusBadRequest, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_feishu_payload"})
	}

	sig := strings.TrimSpace(headers.Get("X-Lark-Signature"))
	ts := headers.Get("X-Lark-Request-Timestamp")
	nonce := headers.Get("X-Lark-Request-Nonce")
	sigVerified := false
	if encryptKey != "" {
		// Require encrypted envelopes when encrypt_key is configured so plaintext cannot downgrade verification.
		if strings.TrimSpace(rawEnv.Encrypt) == "" {
			return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "encrypted_payload_required"})
		}
		if sig != "" {
			if !feishu.VerifyCallbackSignature(encryptKey, ts, nonce, sig, rawBody) {
				return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_feishu_signature"})
			}
			sigVerified = true
		}
	}

	env := rawEnv
	if rawEnv.Encrypt != "" {
		plain, decErr := feishu.DecryptEvent(encryptKey, rawEnv.Encrypt)
		if decErr != nil {
			return nil, http.StatusBadRequest, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": decErr.Error()})
		}
		var decrypted feishu.EventEnvelope
		if uErr := json.Unmarshal(plain, &decrypted); uErr != nil {
			return nil, http.StatusBadRequest, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": fmt.Errorf("decode decrypted feishu envelope: %w", uErr).Error()})
		}
		env = decrypted
	}

	// Enforce X-Lark-Signature on all non-handshake callbacks whenever encrypt_key is configured.
	if encryptKey != "" && env.Type != "url_verification" {
		if sig == "" {
			return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "missing_feishu_signature"})
		}
		if !sigVerified && !feishu.VerifyCallbackSignature(encryptKey, ts, nonce, sig, rawBody) {
			return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_feishu_signature"})
		}
	}

	// Verify token on both challenge and Schema 2.0 events when configured.
	if verifyToken != "" {
		incomingToken := env.Token
		if incomingToken == "" && env.Header != nil {
			incomingToken = env.Header.Token
		}
		if subtle.ConstantTimeCompare([]byte(incomingToken), []byte(verifyToken)) != 1 {
			return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_verification_token"})
		}
	}

	if env.Type == "url_verification" {
		resp, _ := json.Marshal(map[string]string{"challenge": env.Challenge})
		return resp, http.StatusOK, nil
	}

	if !row.Enabled {
		resp, _ := json.Marshal(map[string]any{"ok": true, "ignored": "disabled"})
		return resp, http.StatusOK, nil
	}

	respBytes, statusCode := s.dispatchFeishuEnvelope(ctx, row, secrets, env)
	if len(respBytes) == 0 {
		respBytes = []byte(`{"ok":true}`)
	}
	return respBytes, statusCode, nil
}

// handleFeishuWSPayload processes one WebSocket long-connection data frame payload ("event" or "card").
func (s *Service) handleFeishuWSPayload(ctx context.Context, integrationID, msgType string, payload []byte) ([]byte, int) {
	row, secrets, err := s.loadIntegrationByID(ctx, integrationID)
	if err != nil || !row.Enabled {
		return nil, http.StatusOK
	}
	env, err := feishu.ParseEventEnvelope(payload, secrets["encrypt_key"])
	if err != nil {
		s.logger.Warn("feishu_ws_envelope_parse_failed", "integration_id", integrationID, "msg_type", msgType, "error", err)
		return nil, http.StatusOK
	}
	return s.dispatchFeishuEnvelope(ctx, row, secrets, env)
}

func (s *Service) dispatchFeishuEnvelope(ctx context.Context, row integrationRow, secrets map[string]string, env feishu.EventEnvelope) ([]byte, int) {
	if env.Header == nil {
		return nil, http.StatusOK
	}
	switch env.Header.EventType {
	case "im.message.receive_v1":
		var ev feishu.MessageReceiveEvent
		if err := json.Unmarshal(env.Event, &ev); err != nil {
			s.logger.Warn("feishu_message_decode_failed", "integration_id", row.ID, "error", err)
			return nil, http.StatusOK
		}
		// Run asynchronously so WebSocket / HTTP ACK always completes well within Feishu's 3-second limit.
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.processFeishuMessage(bgCtx, row, secrets, env.Header, ev); err != nil {
				s.logger.Warn("feishu_message_process_failed", "integration_id", row.ID, "message_id", ev.Message.MessageID, "error", err)
			}
		}()
		return nil, http.StatusOK

	case "card.action.trigger":
		var cardEv feishu.CardActionEvent
		if err := json.Unmarshal(env.Event, &cardEv); err != nil {
			return nil, http.StatusOK
		}
		return s.handleFeishuCardAction(ctx, row, secrets, cardEv), http.StatusOK
	default:
		return nil, http.StatusOK
	}
}

func (s *Service) processFeishuMessage(ctx context.Context, row integrationRow, secrets map[string]string, header *feishu.EventHeader, ev feishu.MessageReceiveEvent) error {
	// Ignore non-human / bot messages to avoid feedback loops.
	if ev.Sender.SenderType != "" && !strings.EqualFold(ev.Sender.SenderType, "user") {
		return nil
	}
	senderOpenID := strings.TrimSpace(ev.Sender.SenderID.OpenID)
	senderUnionID := strings.TrimSpace(ev.Sender.SenderID.UnionID)
	if senderOpenID != "" && senderOpenID == row.ExternalID {
		return nil
	}
	msgID := strings.TrimSpace(ev.Message.MessageID)
	chatID := strings.TrimSpace(ev.Message.ChatID)
	if msgID == "" || chatID == "" {
		return nil
	}

	// Deduplicate by both event_id and message_id to prevent duplicate runs across retries or reconnects.
	if !s.claimDelivery(ctx, row.ID, "inbound", "msg:"+msgID, msgID, "") {
		return nil
	}
	if header != nil && header.EventID != "" {
		_ = s.claimDelivery(ctx, row.ID, "inbound", "ev:"+header.EventID, msgID, "")
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integrations SET last_event_at = now(), inbound_count = inbound_count + 1, updated_at = now()
		WHERE id = $1`, row.ID)

	allowedChats := stringSliceVal(row.Config, "allowed_chat_ids")
	if len(allowedChats) > 0 && !slices.Contains(allowedChats, chatID) {
		return nil
	}

	chatType := strings.ToLower(strings.TrimSpace(ev.Message.ChatType))
	if chatType == "" {
		chatType = "p2p"
	}
	parsed := feishu.ParseMessageContent(ev.Message.MessageType, ev.Message.Content, ev.Message.Mentions, row.ExternalID)

	// In group chats, respect group_policy ("mention_only" by default).
	if chatType == "group" && stringVal(row.Config, "group_policy") != GroupPolicyAll {
		if row.ExternalID != "" {
			if !parsed.BotMentioned {
				return nil
			}
		} else if len(ev.Message.Mentions) == 0 {
			return nil
		}
	}

	if parsed.Text == "" && len(parsed.Resources) == 0 {
		return nil
	}

	client := s.clientForRow(row, secrets)
	replyInThread := chatType == "group" && boolVal(row.Config, "reply_in_thread", true)
	threadKey := ""
	if chatType == "group" {
		if rootID := strings.TrimSpace(ev.Message.RootID); rootID != "" {
			threadKey = rootID
		} else if tid := strings.TrimSpace(ev.Message.ThreadID); tid != "" {
			threadKey = tid
		} else if replyInThread {
			// Anchor a new group thread on the triggering message ID so replies reuse the same topic.
			threadKey = msgID
		}
	}

	boundUserID, isBound := s.findBoundUserID(ctx, row.WorkspaceID, ProviderFeishu, senderOpenID, senderUnionID)

	// Handle slash commands directly without consuming LLM tokens.
	if strings.HasPrefix(parsed.Text, "/") {
		if handled, err := s.handleSlashCommand(ctx, row, client, ev, parsed.Text, chatID, chatType, threadKey, msgID, senderOpenID, senderUnionID, boundUserID, isBound, replyInThread); handled {
			return err
		}
	}

	originUserID, allowed, err := s.resolveAndAuthorizeFeishuSender(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, ev.Sender.TenantKey, boundUserID, isBound, replyInThread)
	if !allowed {
		return err
	}

	reactionID := ""
	if boolVal(row.Config, "reaction_ack", true) {
		if id, rxErr := client.AddReaction(ctx, msgID, "THINKING"); rxErr == nil {
			reactionID = strings.TrimSpace(id)
		}
	}

	attachmentIDs := s.importFeishuResources(ctx, row.WorkspaceID, originUserID, client, msgID, parsed.Resources)
	body := parsed.Text
	bodyFormat := "markdown"
	if body == "" && len(attachmentIDs) > 0 {
		bodyFormat = "attachment_only"
	}

	topicID, isNewTopic, err := s.resolveOrCreateTopic(ctx, row, client, originUserID, chatID, chatType, threadKey, msgID, senderOpenID, reactionID, body, bodyFormat, attachmentIDs)
	if err != nil {
		if reactionID != "" {
			_ = client.DeleteReaction(ctx, msgID, reactionID)
		}
		card := feishu.BuildNotificationCard("error", "消息投递失败", "未能将消息路由到 PodGents："+err.Error(), "", "")
		_, _ = client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
		return err
	}

	// If topic was newly created, Create already persisted the first message and triggered the agent.
	if !isNewTopic && s.topics != nil {
		msgMeta := map[string]any{
			"source":              "feishu",
			"integration_id":      row.ID,
			"feishu_chat_id":      chatID,
			"feishu_chat_type":    chatType,
			"feishu_message_id":   msgID,
			"feishu_sender_open":  senderOpenID,
			"feishu_sender_bound": isBound,
		}
		_, err := s.topics.PostMessage(ctx, row.WorkspaceID, topicID, topic.Actor{
			Kind:   "user",
			ID:     originUserID,
			UserID: originUserID,
		}, topic.MessageInput{
			BodyFormat:      bodyFormat,
			Body:            body,
			Mentions:        []string{row.AgentID},
			AttachmentIDs:   attachmentIDs,
			Meta:            msgMeta,
			ClientMessageID: "feishu:" + msgID,
		}, topic.RequestMeta{RequestID: "feishu-" + msgID, TraceID: "feishu-" + msgID})
		if err != nil {
			if reactionID != "" {
				s.removePendingReaction(ctx, row.ID, chatID, threadKey, client, msgID, reactionID)
			}
			card := feishu.BuildNotificationCard("error", "消息投递失败", "未能将消息发送到对应话题："+err.Error(), s.topicURL(topicID), "打开话题")
			_, _ = client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
			return err
		}
	}

	return nil
}

// resolveAndAuthorizeFeishuSender resolves the acting PodGents user for an inbound message or
// state-changing slash command and verifies agent usage eligibility.
func (s *Service) resolveAndAuthorizeFeishuSender(
	ctx context.Context,
	row integrationRow,
	client *feishu.Client,
	chatID, msgID, senderOpenID, senderUnionID, tenantKey, boundUserID string,
	isBound, replyInThread bool,
) (string, bool, error) {
	originUserID := boundUserID
	if !isBound {
		if stringVal(row.Config, "identity_mode") == IdentityModeBoundOnly {
			err := s.sendBindPrompt(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, tenantKey, replyInThread)
			return "", false, err
		}
		originUserID = row.DelegatedBy
		if originUserID == "" {
			originUserID = row.CreatedBy
		}
	}
	if originUserID == "" {
		err := s.sendBindPrompt(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, tenantKey, replyInThread)
		return "", false, err
	}
	if s.agents != nil {
		decision, err := s.agents.CheckUsage(ctx, row.WorkspaceID, row.AgentID, originUserID, false)
		if err != nil || !decision.Allowed {
			card := feishu.BuildNotificationCard("warning", "无权调用该智能体", "当前账号没有使用该智能体的权限。若尚未绑定账号，请发送 `/bind` 完成绑定。", "", "")
			_, rErr := client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
			return "", false, rErr
		}
	}
	return originUserID, true, nil
}

func (s *Service) importFeishuResources(ctx context.Context, workspaceID, userID string, client *feishu.Client, messageID string, resources []feishu.ParsedMessageResource) []string {
	if s.files == nil || len(resources) == 0 {
		return nil
	}
	var ids []string
	for _, res := range resources {
		if len(ids) >= 10 {
			break
		}
		data, contentType, err := client.DownloadMessageResource(ctx, messageID, res.Key, res.Type, 10<<20)
		if err != nil || len(data) == 0 {
			if err != nil {
				s.logger.Warn("feishu_inbound_resource_download_failed", "message_id", messageID, "resource_type", res.Type, "error", err)
			}
			continue
		}
		if contentType == "" {
			if res.Type == "image" {
				contentType = "image/png"
			} else {
				contentType = "application/octet-stream"
			}
		}
		uploaded, err := s.files.Upload(ctx, workspaceID, userID, res.FileName, contentType, bytes.NewReader(data))
		if err != nil {
			s.logger.Warn("feishu_inbound_resource_upload_failed", "message_id", messageID, "filename", res.FileName, "error", err)
			continue
		}
		ids = append(ids, uploaded.ID)
	}
	return ids
}
