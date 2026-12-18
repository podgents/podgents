package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
		s.deactivateChatThread(ctx, row.ID, chatID, threadKey)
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
		s.deactivateChatThread(ctx, row.ID, chatID, threadKey)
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
			activeRuns, _ = sqlkit.QueryScalar[int](ctx, s.pool, `
				SELECT count(*)::int FROM runs
				WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state IN ('queued','leased','running','waiting')`,
				row.WorkspaceID, topicID, row.AgentID)
		}
		bindText := "未绑定（发送 `/bind` 绑定）"
		if isBound {
			name, _ := sqlkit.QueryScalar[string](ctx, s.pool, `SELECT display_name FROM users WHERE id = $1`, boundUserID)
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
		topicID, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT topic_id::text FROM agent_integration_threads
			WHERE integration_id = $1 AND external_chat_id = $2 AND external_thread_key = $3 AND active = true`,
			row.ID, chatID, threadKey)
		stopped := 0
		if topicID != "" && s.runs != nil && originUserID != "" {
			runIDs, qErr := sqlkit.QueryScalars[string](ctx, s.pool, `
				SELECT id::text FROM runs
				WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state IN ('queued','leased','running','waiting')`,
				row.WorkspaceID, topicID, row.AgentID)
			if qErr == nil {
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

// handleFeishuCardAction processes interactive card button clicks (e.g. one-time elevation approval).
func (s *Service) handleFeishuCardAction(ctx context.Context, row integrationRow, _ map[string]string, ev feishu.CardActionEvent) []byte {
	if stringVal(ev.Action.Value, "podgents_action") != "operation_decide" {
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
		topicTitle, _ = sqlkit.QueryScalar[string](ctx, s.pool, `SELECT title FROM topics WHERE workspace_id = $1 AND id = $2`, row.WorkspaceID, op.TopicID)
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
	if sqlkit.IsNotFound(err) {
		return "", nil, nil, nil
	}
	if err != nil {
		return "", nil, nil, err
	}
	if roleID == "" {
		return role, v1.PresetPermissionPoints(v1.UserRole(role)), appIDs, nil
	}
	perms := make([]v1.PermissionPoint, 0, len(customPoints))
	for _, p := range customPoints {
		perms = append(perms, v1.PermissionPoint(p))
	}
	return role, perms, appIDs, nil
}
