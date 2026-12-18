package feishu

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CardJSON marshals a card map into the JSON string expected by Feishu IM APIs.
func CardJSON(card map[string]any) string {
	raw, _ := json.Marshal(card)
	return string(raw)
}

// TextContentJSON marshals a plain text message content payload.
func TextContentJSON(text string) string {
	raw, _ := json.Marshal(map[string]string{"text": text})
	return string(raw)
}

// ImageContentJSON marshals an image message content payload.
func ImageContentJSON(imageKey string) string {
	raw, _ := json.Marshal(map[string]string{"image_key": imageKey})
	return string(raw)
}

// FileContentJSON marshals a file message content payload.
func FileContentJSON(fileKey string) string {
	raw, _ := json.Marshal(map[string]string{"file_key": fileKey})
	return string(raw)
}

// SeverityTemplate maps PodGents severities to Feishu card header color templates.
func SeverityTemplate(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "error":
		return "red"
	case "warning", "warn":
		return "orange"
	case "success", "resolved", "ok":
		return "green"
	default:
		return "blue"
	}
}

// BuildNotificationCard builds a Feishu interactive card for a platform notification.
func BuildNotificationCard(severity, title, body, linkURL, linkLabel string) map[string]any {
	elements := make([]map[string]any, 0, 3)
	if trimmed := strings.TrimSpace(body); trimmed != "" {
		elements = append(elements, map[string]any{
			"tag":     "markdown",
			"content": truncateRunes(trimmed, 8000),
		})
	}
	if strings.TrimSpace(linkURL) != "" {
		if strings.TrimSpace(linkLabel) == "" {
			linkLabel = "在 PodGents 中查看"
		}
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []map[string]any{
				{
					"tag":  "button",
					"type": "primary",
					"text": map[string]any{"tag": "plain_text", "content": linkLabel},
					"url":  strings.TrimSpace(linkURL),
				},
			},
		})
	}
	return map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": SeverityTemplate(severity),
			"title": map[string]any{
				"tag":     "plain_text",
				"content": truncateRunes(strings.TrimSpace(title), 120),
			},
		},
		"elements": elements,
	}
}

// AlertCardInput supplies structured fields for an alerting Feishu interactive card.
type AlertCardInput struct {
	Severity   string
	Resolved   bool
	RuleName   string
	TargetName string
	ScopeKind  string
	MetricName string
	Summary    string
	ValueText  string
	LinkURL    string
}

// BuildAlertCard builds a rich severity-colored Feishu card for alert firing or recovery.
func BuildAlertCard(in AlertCardInput) map[string]any {
	template := SeverityTemplate(in.Severity)
	prefix := "告警触发"
	if in.Resolved {
		template = "green"
		prefix = "告警恢复"
	} else if strings.EqualFold(in.Severity, "critical") {
		prefix = "严重告警"
	}
	title := fmt.Sprintf("[%s] %s", prefix, strings.TrimSpace(in.RuleName))

	var lines []string
	if strings.TrimSpace(in.TargetName) != "" {
		lines = append(lines, fmt.Sprintf("**对象**：%s (`%s`)", in.TargetName, in.ScopeKind))
	}
	if strings.TrimSpace(in.ValueText) != "" {
		lines = append(lines, fmt.Sprintf("**指标**：%s", in.ValueText))
	} else if strings.TrimSpace(in.MetricName) != "" {
		lines = append(lines, fmt.Sprintf("**指标**：`%s`", in.MetricName))
	}
	if strings.TrimSpace(in.Summary) != "" {
		lines = append(lines, fmt.Sprintf("**详情**：%s", strings.TrimSpace(in.Summary)))
	}

	elements := []map[string]any{
		{
			"tag":     "markdown",
			"content": strings.Join(lines, "\n"),
		},
	}
	if strings.TrimSpace(in.LinkURL) != "" {
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []map[string]any{
				{
					"tag":  "button",
					"type": "primary",
					"text": map[string]any{"tag": "plain_text", "content": "查看告警详情"},
					"url":  strings.TrimSpace(in.LinkURL),
				},
			},
		})
	}
	return map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": template,
			"title": map[string]any{
				"tag":     "plain_text",
				"content": truncateRunes(title, 120),
			},
		},
		"elements": elements,
	}
}

// BuildAgentReplyCard renders an Agent reply as a Feishu Card JSON 2.0 Markdown card
// so headings, fenced code blocks, tables, and lists render natively.
func BuildAgentReplyCard(agentName, markdownBody, footer string) map[string]any {
	elements := []map[string]any{
		{
			"tag":     "markdown",
			"content": truncateRunes(strings.TrimSpace(markdownBody), maxCardContentRunes),
		},
	}
	if strings.TrimSpace(footer) != "" {
		elements = append(elements, map[string]any{
			"tag":       "markdown",
			"content":   truncateRunes(strings.TrimSpace(footer), 180),
			"text_size": "notation",
		})
	}
	card := map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"width_mode":   "fill",
			"update_multi": true,
		},
		"body": map[string]any{
			"elements": elements,
		},
	}
	if strings.TrimSpace(agentName) != "" {
		card["header"] = map[string]any{
			"template": "wathet",
			"title": map[string]any{
				"tag":     "plain_text",
				"content": truncateRunes(strings.TrimSpace(agentName), 80),
			},
		}
	}
	return card
}

// ApprovalCardInput holds metadata for an interactive one-time elevation card in Feishu.
type ApprovalCardInput struct {
	AgentName       string
	TopicTitle      string
	PermissionPoint string
	Target          string
	OperationID     string
	IntegrationID   string
	LinkURL         string
	Interactive     bool
	Decision        string // "", "approved", "rejected"
}

// BuildApprovalCard renders a Feishu card for an Agent elevation approval request.
func BuildApprovalCard(in ApprovalCardInput) map[string]any {
	template := "orange"
	headerTitle := fmt.Sprintf("提权审批 · %s", strings.TrimSpace(in.AgentName))
	if in.Decision == "approved" {
		template = "green"
		headerTitle = fmt.Sprintf("已批准 · %s", strings.TrimSpace(in.AgentName))
	} else if in.Decision == "rejected" {
		template = "grey"
		headerTitle = fmt.Sprintf("已拒绝 · %s", strings.TrimSpace(in.AgentName))
	}

	var lines []string
	if in.TopicTitle != "" {
		lines = append(lines, fmt.Sprintf("**话题**：%s", in.TopicTitle))
	}
	if in.PermissionPoint != "" {
		lines = append(lines, fmt.Sprintf("**权限点**：`%s`", in.PermissionPoint))
	}
	if in.Target != "" {
		lines = append(lines, fmt.Sprintf("**目标**：`%s`", in.Target))
	}

	elements := []map[string]any{
		{
			"tag":     "markdown",
			"content": strings.Join(lines, "\n"),
		},
	}

	actions := make([]map[string]any, 0, 3)
	if in.Interactive && in.Decision == "" && in.OperationID != "" {
		actions = append(actions,
			map[string]any{
				"tag":  "button",
				"type": "primary",
				"text": map[string]any{"tag": "plain_text", "content": "批准执行"},
				"value": map[string]any{
					"podgents_action": "operation_decide",
					"decision":        "approved",
					"operation_id":    in.OperationID,
					"integration_id":  in.IntegrationID,
				},
			},
			map[string]any{
				"tag":  "button",
				"type": "danger",
				"text": map[string]any{"tag": "plain_text", "content": "拒绝"},
				"value": map[string]any{
					"podgents_action": "operation_decide",
					"decision":        "rejected",
					"operation_id":    in.OperationID,
					"integration_id":  in.IntegrationID,
				},
			},
		)
	}
	if strings.TrimSpace(in.LinkURL) != "" {
		actions = append(actions, map[string]any{
			"tag":  "button",
			"type": "default",
			"text": map[string]any{"tag": "plain_text", "content": "在 PodGents 中处理"},
			"url":  strings.TrimSpace(in.LinkURL),
		})
	}
	if len(actions) > 0 {
		elements = append(elements, map[string]any{
			"tag":     "action",
			"actions": actions,
		})
	}
	return map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": template,
			"title": map[string]any{
				"tag":     "plain_text",
				"content": truncateRunes(headerTitle, 100),
			},
		},
		"elements": elements,
	}
}

// BuildBindPromptCard builds a Feishu card inviting a user to bind their PodGents account.
func BuildBindPromptCard(agentName, workspaceName, bindURL string) map[string]any {
	body := fmt.Sprintf("将你的飞书账号绑定到工作空间 **%s** 后，即可用你自己的账号身份与权限与 **%s** 协作，并接收个人飞书推送。", workspaceName, agentName)
	elements := []map[string]any{
		{"tag": "markdown", "content": body},
	}
	if strings.TrimSpace(bindURL) != "" {
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []map[string]any{
				{
					"tag":  "button",
					"type": "primary",
					"text": map[string]any{"tag": "plain_text", "content": "绑定 PodGents 账号"},
					"url":  strings.TrimSpace(bindURL),
				},
			},
		})
	}
	return map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": "blue",
			"title":    map[string]any{"tag": "plain_text", "content": "绑定 PodGents 账号"},
		},
		"elements": elements,
	}
}

// SplitMarkdownChunks splits long markdown bodies into bounded segments safe for Feishu cards.
func SplitMarkdownChunks(body string, maxRunes int) []string {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil
	}
	if maxRunes <= 0 {
		maxRunes = maxCardContentRunes
	}
	var chunks []string
	rest := body
	for rest != "" {
		byteCut, exceeds := byteOffsetAtRune(rest, maxRunes)
		if !exceeds {
			chunks = append(chunks, rest)
			break
		}
		// Prefer splitting on a paragraph or line boundary when available.
		candidate := rest[:byteCut]
		if idx := strings.LastIndex(candidate, "\n\n"); idx > len(candidate)/2 {
			chunks = append(chunks, strings.TrimSpace(candidate[:idx]))
			rest = strings.TrimSpace(rest[idx+2:])
			continue
		}
		if idx := strings.LastIndex(candidate, "\n"); idx > len(candidate)/2 {
			chunks = append(chunks, strings.TrimSpace(candidate[:idx]))
			rest = strings.TrimSpace(rest[idx+1:])
			continue
		}
		chunks = append(chunks, strings.TrimSpace(candidate))
		rest = strings.TrimSpace(rest[byteCut:])
	}
	return chunks
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	if _, exceeds := byteOffsetAtRune(s, max); !exceeds {
		return s
	}
	if max <= 1 {
		cut, _ := byteOffsetAtRune(s, max)
		return s[:cut]
	}
	cut, _ := byteOffsetAtRune(s, max-1)
	return s[:cut] + "…"
}

func byteOffsetAtRune(s string, maxRunes int) (int, bool) {
	if len(s) <= maxRunes {
		return len(s), false
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return i, true
		}
		count++
	}
	return len(s), false
}
