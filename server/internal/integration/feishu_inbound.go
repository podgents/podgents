package integration

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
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
	if encryptKey != "" {
		// When encrypt_key is configured, require encrypted envelopes so plaintext payloads cannot downgrade verification.
		if strings.TrimSpace(rawEnv.Encrypt) == "" {
			return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "encrypted_payload_required"})
		}
		if sig != "" && !feishu.VerifyCallbackSignature(encryptKey, ts, nonce, sig, rawBody) {
			return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_feishu_signature"})
		}
	}

	env, err := feishu.ParseEventEnvelope(rawBody, encryptKey)
	if err != nil {
		return nil, http.StatusBadRequest, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": err.Error()})
	}

	// Enforce X-Lark-Signature on all non-handshake callbacks whenever encrypt_key is configured.
	if encryptKey != "" && env.Type != "url_verification" {
		if sig == "" {
			return nil, http.StatusUnauthorized, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "missing_feishu_signature"})
		}
		if !feishu.VerifyCallbackSignature(encryptKey, ts, nonce, sig, rawBody) {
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
	dedupeKey := "msg:" + msgID
	if !s.claimDelivery(ctx, row.ID, "inbound", dedupeKey, msgID, "") {
		return nil
	}
	if header != nil && header.EventID != "" {
		_ = s.claimDelivery(ctx, row.ID, "inbound", "ev:"+header.EventID, msgID, "")
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integrations SET last_event_at = now(), inbound_count = inbound_count + 1, updated_at = now()
		WHERE id = $1`, row.ID)

	// Optional chat allowlist check.
	allowedChats := stringSliceVal(row.Config, "allowed_chat_ids")
	if len(allowedChats) > 0 && !containsString(allowedChats, chatID) {
		return nil
	}

	chatType := strings.ToLower(strings.TrimSpace(ev.Message.ChatType))
	if chatType == "" {
		chatType = "p2p"
	}
	parsed := feishu.ParseMessageContent(ev.Message.MessageType, ev.Message.Content, ev.Message.Mentions, row.ExternalID)

	// In group chats, respect group_policy ("mention_only" by default).
	if chatType == "group" && stringVal(row.Config, "group_policy") != GroupPolicyAll {
		// If bot open_id isn't known yet, any mention qualifies; otherwise require explicit bot mention.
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
		if strings.TrimSpace(ev.Message.RootID) != "" {
			threadKey = strings.TrimSpace(ev.Message.RootID)
		} else if strings.TrimSpace(ev.Message.ThreadID) != "" {
			threadKey = strings.TrimSpace(ev.Message.ThreadID)
		} else if replyInThread {
			// Anchor a new group thread on the triggering message ID so replies in that thread reuse the same topic.
			threadKey = msgID
		}
	}

	// Resolve bound PodGents user (if any).
	boundUserID, isBound := s.findBoundUserID(ctx, row.WorkspaceID, ProviderFeishu, senderOpenID, senderUnionID)

	// Handle slash commands directly without consuming LLM tokens.
	if strings.HasPrefix(parsed.Text, "/") {
		if handled, err := s.handleSlashCommand(ctx, row, client, ev, parsed.Text, chatID, chatType, threadKey, msgID, senderOpenID, senderUnionID, boundUserID, isBound, replyInThread); handled {
			return err
		}
	}

	// Enforce sender identity policy & private agent ownership.
	originUserID, allowed, err := s.resolveAndAuthorizeFeishuSender(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, ev.Sender.TenantKey, boundUserID, isBound, replyInThread)
	if !allowed {
		return err
	}

	// Acknowledge receipt immediately with a Feishu emoji reaction when enabled.
	reactionID := ""
	if boolVal(row.Config, "reaction_ack", true) {
		if id, rxErr := client.AddReaction(ctx, msgID, "THINKING"); rxErr == nil {
			reactionID = strings.TrimSpace(id)
		}
	}

	// Import any Feishu image/file attachments into PodGents workspace file storage.
	attachmentIDs := s.importFeishuResources(ctx, row.WorkspaceID, originUserID, client, msgID, parsed.Resources)

	body := parsed.Text
	bodyFormat := "markdown"
	if body == "" && len(attachmentIDs) > 0 {
		bodyFormat = "attachment_only"
	}

	// Resolve or open the target PodGents topic.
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

func (s *Service) handleSlashCommand(
	ctx context.Context,
	row integrationRow,
	client *feishu.Client,
	ev feishu.MessageReceiveEvent,
	text, chatID, chatType, threadKey, msgID, senderOpenID, senderUnionID, boundUserID string,
	isBound, replyInThread bool,
) (bool, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false, nil
	}
	cmd := strings.ToLower(fields[0])
	arg := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))

	switch cmd {
	case "/help":
		help := strings.Join([]string{
			"**可用指令**",
			"- `/new` — 开启新话题（重置当前会话上下文）",
			"- `/topic <标题>` — 创建指定标题的 PodGents 话题并绑定当前会话",
			"- `/status` — 查看智能体状态、当前话题与绑定账号",
			"- `/stop` — 停止当前话题中运行中的任务",
			"- `/bind` — 绑定你的 PodGents 账号",
			"- `/help` — 查看指令说明",
		}, "\n")
		card := feishu.BuildAgentReplyCard(row.AgentName, help, "")
		_, err := client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
		return true, err

	case "/bind":
		return true, s.sendBindPrompt(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, ev.Sender.TenantKey, replyInThread)

	case "/new":
		if _, allowed, err := s.resolveAndAuthorizeFeishuSender(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, ev.Sender.TenantKey, boundUserID, isBound, replyInThread); !allowed {
			return true, err
		}
		s.clearActiveThreadPendingReactions(ctx, row.ID, chatID, threadKey, client)
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_integration_threads SET active = false, updated_at = now()
			WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3 AND active = true`,
			row.ID, chatID, threadKey)
		card := feishu.BuildNotificationCard("info", "已开启新会话", "下一条消息将会自动创建新的 PodGents 话题。", "", "")
		_, err := client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
		return true, err

	case "/topic":
		originUserID, allowed, err := s.resolveAndAuthorizeFeishuSender(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, ev.Sender.TenantKey, boundUserID, isBound, replyInThread)
		if !allowed {
			return true, err
		}
		title := strings.TrimSpace(arg)
		if title == "" {
			title = "飞书话题 · " + row.AgentName
		}
		s.clearActiveThreadPendingReactions(ctx, row.ID, chatID, threadKey, client)
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_integration_threads SET active = false, updated_at = now()
			WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3 AND active = true`,
			row.ID, chatID, threadKey)
		created, err := s.createBoundTopic(ctx, row, client, originUserID, chatID, chatType, threadKey, msgID, senderOpenID, "", title, title, "markdown", nil)
		if err != nil {
			card := feishu.BuildNotificationCard("error", "创建话题失败", err.Error(), "", "")
			_, _ = client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
			return true, err
		}
		card := feishu.BuildNotificationCard("success", "已创建并绑定话题", fmt.Sprintf("话题 **%s** 已创建并绑定到当前会话。", created.Title), s.topicURL(created.ID), "打开话题")
		_, err = client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
		return true, err

	case "/status":
		var topicID, topicTitle string
		_ = s.pool.QueryRow(ctx, `
			SELECT th.topic_id::text, coalesce(t.title, '')
			FROM agent_integration_threads th
			LEFT JOIN topics t ON t.id = th.topic_id
			WHERE th.integration_id = $1 AND th.external_chat_id = $2 AND th.external_thread_key = $3 AND th.active = true`,
			row.ID, chatID, threadKey).Scan(&topicID, &topicTitle)

		var activeRuns int
		if topicID != "" {
			_ = s.pool.QueryRow(ctx, `
				SELECT count(*)::int FROM runs
				WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state IN ('queued','leased','running','waiting')`,
				row.WorkspaceID, topicID, row.AgentID).Scan(&activeRuns)
		}
		bindText := "未绑定（发送 `/bind` 绑定）"
		if isBound {
			var name string
			_ = s.pool.QueryRow(ctx, `SELECT display_name FROM users WHERE id = $1`, boundUserID).Scan(&name)
			if name == "" {
				name = boundUserID
			}
			bindText = "已绑定：" + name
		}
		topicText := "尚未绑定（发消息自动创建）"
		if topicID != "" {
			topicText = topicTitle
			if topicText == "" {
				topicText = topicID[:8]
			}
		}
		lines := []string{
			fmt.Sprintf("**智能体**：%s", row.AgentName),
			fmt.Sprintf("**连接状态**：%s (%s)", row.Status, row.ConnectionMode),
			fmt.Sprintf("**当前话题**：%s", topicText),
			fmt.Sprintf("**运行中任务**：%d", activeRuns),
			fmt.Sprintf("**账号身份**：%s", bindText),
		}
		card := feishu.BuildAgentReplyCard(row.AgentName+" · 状态", strings.Join(lines, "\n"), "")
		_, err := client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
		return true, err

	case "/stop":
		originUserID, allowed, err := s.resolveAndAuthorizeFeishuSender(ctx, row, client, chatID, msgID, senderOpenID, senderUnionID, ev.Sender.TenantKey, boundUserID, isBound, replyInThread)
		if !allowed {
			return true, err
		}
		var topicID string
		_ = s.pool.QueryRow(ctx, `
			SELECT topic_id::text FROM agent_integration_threads
			WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3 AND active = true`,
			row.ID, chatID, threadKey).Scan(&topicID)
		stopped := 0
		if topicID != "" && s.runs != nil && originUserID != "" {
			rows, err := s.pool.Query(ctx, `
				SELECT id::text FROM runs
				WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state IN ('queued','leased','running','waiting')`,
				row.WorkspaceID, topicID, row.AgentID)
			if err == nil {
				var runIDs []string
				for rows.Next() {
					var rid string
					if rows.Scan(&rid) == nil {
						runIDs = append(runIDs, rid)
					}
				}
				rows.Close()
				for _, rid := range runIDs {
					if _, _, cErr := s.runs.Cancel(ctx, row.WorkspaceID, rid, originUserID); cErr == nil {
						stopped++
					}
				}
			}
		}
		msg := "当前没有正在运行的任务。"
		if stopped > 0 {
			msg = fmt.Sprintf("已请求停止 %d 个运行中的任务。", stopped)
		} else {
			s.clearActiveThreadPendingReactions(ctx, row.ID, chatID, threadKey, client)
		}
		card := feishu.BuildNotificationCard("info", "任务停止", msg, s.topicURL(topicID), "查看话题")
		_, err = client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
		return true, err

	default:
		return false, nil
	}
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

func (s *Service) sendBindPrompt(ctx context.Context, row integrationRow, client *feishu.Client, chatID, msgID, senderOpenID, senderUnionID, tenantKey string, replyInThread bool) error {
	displayName := ""
	if profile, err := client.GetUserProfile(ctx, senderOpenID); err == nil {
		displayName = profile.Name
		if senderUnionID == "" {
			senderUnionID = profile.UnionID
		}
	}
	rawToken, err := s.createBindToken(ctx, row.WorkspaceID, row.ID, ProviderFeishu, senderOpenID, senderUnionID, tenantKey, chatID, displayName)
	if err != nil {
		return err
	}
	var workspaceName string
	_ = s.pool.QueryRow(ctx, `SELECT name FROM workspaces WHERE id = $1`, row.WorkspaceID).Scan(&workspaceName)
	if workspaceName == "" {
		workspaceName = "PodGents"
	}
	bindURL := ""
	if s.publicURL != "" {
		bindURL = s.publicURL + "/#/integrations/feishu/bind?token=" + rawToken
	}
	card := feishu.BuildBindPromptCard(row.AgentName, workspaceName, bindURL)
	if bindURL == "" {
		card = feishu.BuildNotificationCard("info", "绑定 PodGents 账号", "当前服务未配置公网地址 (`http.public_url`)，请先在管理员配置中设置公网访问地址，或在浏览器打开 `/#/integrations/feishu/bind?token="+rawToken+"` 完成绑定。", "", "")
	}
	_, err = client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
	return err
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
		var homeTopicID string
		_ = s.pool.QueryRow(ctx, `
			SELECT coalesce(home_topic_id::text, '') FROM agent_bots
			WHERE workspace_id = $1 AND agent_id = $2 AND enabled = true`,
			row.WorkspaceID, row.AgentID).Scan(&homeTopicID)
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
	var agentVis string
	if err := s.pool.QueryRow(ctx, `SELECT visibility FROM agents WHERE workspace_id = $1 AND id = $2`, row.WorkspaceID, row.AgentID).Scan(&agentVis); err == nil && agentVis == "private" {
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
	var threadID string
	err := s.pool.QueryRow(ctx, `
		SELECT id::text FROM agent_integration_threads
		WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3
		  AND active = true AND jsonb_array_length(pending_reactions) > 0`,
		integrationID, chatID, threadKey).Scan(&threadID)
	if err != nil || threadID == "" {
		return
	}
	s.clearThreadPendingReactions(ctx, threadID, client)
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

// handleFeishuCardAction processes interactive card button clicks (e.g. one-time elevation approval).
func (s *Service) handleFeishuCardAction(ctx context.Context, row integrationRow, _ map[string]string, ev feishu.CardActionEvent) []byte {
	action := stringVal(ev.Action.Value, "podgents_action")
	if action != "operation_decide" {
		return cardToastResponse("info", "操作已收到")
	}
	decision := stringVal(ev.Action.Value, "decision")
	operationID := stringVal(ev.Action.Value, "operation_id")
	if (decision != "approved" && decision != "rejected") || operationID == "" {
		return cardToastResponse("error", "无效的审批请求")
	}
	if s.agents == nil {
		return cardToastResponse("error", "审批服务不可用")
	}

	// Strictly require a bound PodGents user so elevation approvals never bypass RBAC/personal authority.
	boundUserID, ok := s.findBoundUserID(ctx, row.WorkspaceID, ProviderFeishu, ev.Operator.OpenID, ev.Operator.UnionID)
	if !ok {
		return cardToastResponse("warning", "请先发送 /bind 绑定你的 PodGents 账号后再审批")
	}

	role, perms, appIDs, err := s.loadMemberAccess(ctx, row.WorkspaceID, boundUserID)
	if err != nil || role == "" {
		return cardToastResponse("error", "当前账号已不在工作空间内")
	}

	op, err := s.agents.DecideOperation(ctx, agent.DecisionInput{
		WorkspaceID: row.WorkspaceID,
		OperationID: operationID,
		ActorID:     boundUserID,
		Role:        v1.UserRole(role),
		Permissions: perms,
		AppIDs:      appIDs,
		Decision:    decision,
		Note:        "Decided via Feishu interactive card",
	}, agent.RequestMeta{RequestID: "feishu-card-" + operationID, TraceID: "feishu-card-" + operationID})
	if err != nil {
		return cardToastResponse("error", "审批失败："+err.Error())
	}

	var topicTitle string
	if op.TopicID != "" {
		_ = s.pool.QueryRow(ctx, `SELECT title FROM topics WHERE workspace_id = $1 AND id = $2`, row.WorkspaceID, op.TopicID).Scan(&topicTitle)
	}
	updatedCard := feishu.BuildApprovalCard(feishu.ApprovalCardInput{
		AgentName:       row.AgentName,
		TopicTitle:      topicTitle,
		PermissionPoint: op.PermissionPoint,
		Target:          op.TargetResource,
		OperationID:     op.ID,
		IntegrationID:   row.ID,
		LinkURL:         s.topicURL(op.TopicID),
		Interactive:     false,
		Decision:        decision,
	})
	toastText := "已批准执行"
	if decision == "rejected" {
		toastText = "已拒绝该请求"
	}
	resp, _ := json.Marshal(map[string]any{
		"toast": map[string]any{
			"type":    "success",
			"content": toastText,
		},
		"card": map[string]any{
			"type": "raw",
			"data": updatedCard,
		},
	})
	return resp
}

func cardToastResponse(toastType, content string) []byte {
	resp, _ := json.Marshal(map[string]any{
		"toast": map[string]any{
			"type":    toastType,
			"content": content,
		},
	})
	return resp
}

func (s *Service) loadMemberAccess(ctx context.Context, workspaceID, userID string) (string, []v1.PermissionPoint, []string, error) {
	var role, roleID string
	var appIDs, customPoints []string
	err := s.pool.QueryRow(ctx, `
		SELECT m.role, coalesce(m.role_id::text, ''), m.app_ids, coalesce(r.permission_points, '{}')
		FROM workspace_members m
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL`,
		workspaceID, userID).Scan(&role, &roleID, &appIDs, &customPoints)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil, nil
	}
	if err != nil {
		return "", nil, nil, err
	}
	var perms []v1.PermissionPoint
	if roleID == "" {
		perms = v1.PresetPermissionPoints(v1.UserRole(role))
	} else {
		perms = make([]v1.PermissionPoint, 0, len(customPoints))
		for _, p := range customPoints {
			perms = append(perms, v1.PermissionPoint(p))
		}
	}
	return role, perms, appIDs, nil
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
	if err != nil {
		return false
	}
	return tag.RowsAffected() > 0
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
