package notification

import (
	"fmt"
	"strings"
)

// Templates render notification titles and bodies in the recipient's language.
// Semantic values live in metadata; IDs stay out of the visible copy.

func metaString(meta map[string]any, key string) string {
	value, _ := meta[key].(string)
	return strings.TrimSpace(value)
}

func metaInt(meta map[string]any, key string) int {
	switch value := meta[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}

func fallbackName(value, zh, en, locale string) string {
	if value != "" {
		return value
	}
	if normalizeLocale(locale) == "zh-CN" {
		return zh
	}
	return en
}

// renderTitle returns the localized notification title.
func renderTitle(locale, typeKey string, meta map[string]any) string {
	zh := normalizeLocale(locale) == "zh-CN"
	agent := fallbackName(metaString(meta, "agent_name"), "智能体", "Agent", locale)
	machine := fallbackName(metaString(meta, "machine_name"), "机器", "Machine", locale)
	app := fallbackName(metaString(meta, "app_name"), "应用", "App", locale)
	decision := metaString(meta, "decision")
	state := metaString(meta, "state")

	switch typeKey {
	case TypeOperationRequested:
		if zh {
			return fmt.Sprintf("%s 请求提权", agent)
		}
		return fmt.Sprintf("%s requested approval", agent)
	case TypeOperationDecided:
		if decision == "approved" {
			if zh {
				return "提权请求已通过"
			}
			return "Approval granted"
		}
		if zh {
			return "提权请求被拒绝"
		}
		return "Approval rejected"
	case TypeOperationExpired:
		if zh {
			return "提权请求已过期"
		}
		return "Approval request expired"
	case TypeRunSucceeded:
		if zh {
			return fmt.Sprintf("%s 运行完成", agent)
		}
		return fmt.Sprintf("%s finished", agent)
	case TypeRunFailed:
		if zh {
			return fmt.Sprintf("%s 运行失败", agent)
		}
		return fmt.Sprintf("%s failed", agent)
	case TypeRunResultUnknown:
		if zh {
			return fmt.Sprintf("%s 运行结果未知", agent)
		}
		return fmt.Sprintf("%s result unknown", agent)
	case TypeMachineConnected:
		if zh {
			return fmt.Sprintf("%s 已连接", machine)
		}
		return fmt.Sprintf("%s connected", machine)
	case TypeMachineConnectFail:
		if zh {
			return fmt.Sprintf("%s 连接失败", machine)
		}
		return fmt.Sprintf("%s connection failed", machine)
	case TypeMachineDisconnected:
		if zh {
			return fmt.Sprintf("%s 已断开", machine)
		}
		return fmt.Sprintf("%s disconnected", machine)
	case TypeBuildFinished:
		switch state {
		case "succeeded":
			if zh {
				return fmt.Sprintf("%s 构建完成", app)
			}
			return fmt.Sprintf("%s build finished", app)
		case "cancelled":
			if zh {
				return fmt.Sprintf("%s 构建已取消", app)
			}
			return fmt.Sprintf("%s build cancelled", app)
		default:
			if zh {
				return fmt.Sprintf("%s 构建失败", app)
			}
			return fmt.Sprintf("%s build failed", app)
		}
	case TypeReleaseFinished:
		switch state {
		case "succeeded":
			if zh {
				return fmt.Sprintf("%s 发布完成", app)
			}
			return fmt.Sprintf("%s release finished", app)
		case "partial":
			if zh {
				return fmt.Sprintf("%s 发布部分完成", app)
			}
			return fmt.Sprintf("%s release partially succeeded", app)
		default:
			if zh {
				return fmt.Sprintf("%s 发布失败", app)
			}
			return fmt.Sprintf("%s release failed", app)
		}
	case TypeAlertFiring:
		ruleName := fallbackName(metaString(meta, "rule_name"), "监控告警", "Alert", locale)
		targetName := metaString(meta, "target_name")
		if targetName != "" {
			if zh {
				return fmt.Sprintf("告警触发：%s · %s", ruleName, targetName)
			}
			return fmt.Sprintf("Alert firing: %s · %s", ruleName, targetName)
		}
		if zh {
			return fmt.Sprintf("告警触发：%s", ruleName)
		}
		return fmt.Sprintf("Alert firing: %s", ruleName)
	case TypeAlertResolved:
		ruleName := fallbackName(metaString(meta, "rule_name"), "监控告警", "Alert", locale)
		targetName := metaString(meta, "target_name")
		if targetName != "" {
			if zh {
				return fmt.Sprintf("告警恢复：%s · %s", ruleName, targetName)
			}
			return fmt.Sprintf("Alert resolved: %s · %s", ruleName, targetName)
		}
		if zh {
			return fmt.Sprintf("告警恢复：%s", ruleName)
		}
		return fmt.Sprintf("Alert resolved: %s", ruleName)
	case TypeOpsActionCompleted:
		action := LocalizedPermissionLabel(locale, metaString(meta, "permission_point"), metaString(meta, "action_label"))
		target := metaString(meta, "object_name")
		if target != "" {
			if zh {
				return fmt.Sprintf("%s 已自动执行：%s · %s", agent, action, target)
			}
			return fmt.Sprintf("%s executed %s · %s", agent, action, target)
		}
		if zh {
			return fmt.Sprintf("%s 已自动执行：%s", agent, action)
		}
		return fmt.Sprintf("%s executed %s", agent, action)
	case TypeOpsIncidentCompleted:
		target := fallbackName(metaString(meta, "object_name"), "对象", "resource", locale)
		if metaString(meta, "state") == "cancelled" {
			if zh {
				return fmt.Sprintf("%s 已取消对 %s 的处置", agent, target)
			}
			return fmt.Sprintf("%s cancelled ops handling for %s", agent, target)
		}
		if zh {
			return fmt.Sprintf("%s 已完成 %s 运维处置", agent, target)
		}
		return fmt.Sprintf("%s finished ops handling for %s", agent, target)
	case TypeOpsIncidentFailed:
		target := fallbackName(metaString(meta, "object_name"), "对象", "resource", locale)
		if zh {
			return fmt.Sprintf("%s 处置 %s 失败", agent, target)
		}
		return fmt.Sprintf("%s failed to handle %s", agent, target)
	case TypeBotBudgetReached:
		if metaString(meta, "reason") == "daily_token_budget_reached" {
			if zh {
				return fmt.Sprintf("%s 已达今日 Token 预算", agent)
			}
			return fmt.Sprintf("%s reached daily token budget", agent)
		}
		if zh {
			return fmt.Sprintf("%s 已达今日自主唤醒上限", agent)
		}
		return fmt.Sprintf("%s reached daily wake limit", agent)
	case TypeBotTakeoverRequested:
		if zh {
			return fmt.Sprintf("%s 需要你接管处理", agent)
		}
		return fmt.Sprintf("%s needs your takeover", agent)
	default:
		if zh {
			return "有新的通知"
		}
		return "New notification"
	}
}

// renderBody returns the localized supporting line; an empty body is intentional when the title
// already carries the whole message.
func renderBody(locale, typeKey string, meta map[string]any) string {
	zh := normalizeLocale(locale) == "zh-CN"
	topic := metaString(meta, "topic_title")
	agent := metaString(meta, "agent_name")
	machineHost := metaString(meta, "hostname")
	environment := metaString(meta, "environment_name")
	reason := metaString(meta, "reason")

	switch typeKey {
	case TypeOperationRequested:
		return topic
	case TypeOperationDecided, TypeOperationExpired:
		return joinNonEmpty(" · ", agent, topic)
	case TypeRunSucceeded, TypeRunFailed, TypeRunResultUnknown:
		return topic
	case TypeMachineConnected:
		return joinNonEmpty(" · ", machineHost, metaString(meta, "platform"))
	case TypeMachineConnectFail:
		if reason == "expired" {
			if zh {
				return "接入指令已过期"
			}
			return "The connect instruction expired"
		}
		if reason == "used" {
			if zh {
				return "接入指令已被使用"
			}
			return "The connect instruction was already used"
		}
		if reason == "workspace_deleted" {
			if zh {
				return "空间已删除"
			}
			return "The workspace was deleted"
		}
		if zh {
			return "接入未完成，请重新生成指令"
		}
		return "The connection did not complete. Generate a new instruction."
	case TypeMachineDisconnected:
		return machineHost
	case TypeBuildFinished:
		return ""
	case TypeReleaseFinished:
		return environment
	case TypeAlertFiring, TypeAlertResolved:
		return joinNonEmpty(" · ", metaString(meta, "summary"), metaString(meta, "value_text"))
	case TypeOpsActionCompleted:
		return metaString(meta, "object_name")
	case TypeOpsIncidentCompleted, TypeOpsIncidentFailed:
		count := ""
		if typeKey == TypeOpsIncidentCompleted && metaString(meta, "state") == "cancelled" {
			if actions := metaInt(meta, "actions_count"); actions > 0 {
				if zh {
					count = fmt.Sprintf("已执行 %d 项操作", actions)
				} else {
					count = fmt.Sprintf("%d actions executed", actions)
				}
			}
		}
		return joinNonEmpty(" · ", metaString(meta, "incident_title"), metaString(meta, "summary"), count)
	case TypeBotBudgetReached:
		if zh {
			return "今日自主唤醒已暂停，人工消息仍可立即唤醒"
		}
		return "Autonomous wakeups are paused for today; direct messages still wake the bot"
	case TypeBotTakeoverRequested:
		return joinNonEmpty(" · ", reason, metaString(meta, "target_url"))
	default:
		return ""
	}
}

func joinNonEmpty(separator string, values ...string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, separator)
}
