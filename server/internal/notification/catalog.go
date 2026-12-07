// Package notification stores per-user in-app notifications and their personal preferences.
//
// The catalog is the single list of categories, types and defaults. Adding a type here makes it
// appear in settings and lets a publisher emit it without changing the API or the store schema.
package notification

import "strings"

// Category groups related notification types for personal preferences.
type Category struct {
	Key           string
	LabelZH       string
	LabelEN       string
	DescriptionZH string
	DescriptionEN string
}

// TypeDefinition describes one notification type and its default behavior.
type TypeDefinition struct {
	Key            string
	Category       string
	Severity       string
	DefaultEnabled bool
	LabelZH        string
	LabelEN        string
	DescriptionZH  string
	DescriptionEN  string
}

// Notification type identifiers. Publishers use these constants so templates and preferences
// cannot drift from the catalog.
const (
	TypeOperationRequested   = "agent.operation_requested"
	TypeOperationDecided     = "agent.operation_decided"
	TypeOperationExpired     = "agent.operation_expired"
	TypeRunSucceeded         = "agent.run_succeeded"
	TypeRunFailed            = "agent.run_failed"
	TypeRunResultUnknown     = "agent.run_result_unknown"
	TypeMachineConnected     = "machine.connected"
	TypeMachineConnectFail   = "machine.connect_failed"
	TypeMachineDisconnected  = "machine.disconnected"
	TypeBuildFinished        = "delivery.build_finished"
	TypeReleaseFinished      = "delivery.release_finished"
	TypeAlertFiring          = "alert.firing"
	TypeAlertResolved        = "alert.resolved"
	TypeOpsActionCompleted   = "ops.action_completed"
	TypeOpsIncidentCompleted = "ops.incident_completed"
	TypeOpsIncidentFailed    = "ops.incident_failed"
	TypeBotBudgetReached     = "bot.budget_reached"
	TypeBotTakeoverRequested = "bot.takeover_requested"
)

// Categories are listed in the order settings should show them.
var Categories = []Category{
	{
		Key: "ops", LabelZH: "自动运维", LabelEN: "Autonomous Ops",
		DescriptionZH: "负责智能体的自动处置、巡检与运维操作回执", DescriptionEN: "Responsible agent triage, patrols, and autonomous action receipts",
	},
	{
		Key: "alert", LabelZH: "告警", LabelEN: "Alerts",
		DescriptionZH: "监控告警触发与恢复通知", DescriptionEN: "Monitoring alert triggers and recoveries",
	},
	{
		Key: "agent", LabelZH: "智能体", LabelEN: "Agents",
		DescriptionZH: "提权请求与审批结果", DescriptionEN: "Approval requests and decisions",
	},
	{
		Key: "run", LabelZH: "运行", LabelEN: "Runs",
		DescriptionZH: "运行完成、失败与结果异常", DescriptionEN: "Run completion, failures, and unknown results",
	},
	{
		Key: "machine", LabelZH: "机器", LabelEN: "Machines",
		DescriptionZH: "机器连接、断开与接入失败", DescriptionEN: "Machine connections, disconnections, and failures",
	},
	{
		Key: "delivery", LabelZH: "交付", LabelEN: "Delivery",
		DescriptionZH: "构建与发布结果", DescriptionEN: "Build and release outcomes",
	},
}

// Types is the complete notification type catalog. To add a notification, register its category,
// type and defaults here, add title/body templates, then publish through Service.Publish or add an
// event case in HandleEvent. Preferences and the settings UI pick it up without a schema change.
var Types = []TypeDefinition{
	{
		Key: TypeOperationRequested, Category: "agent", Severity: "warning", DefaultEnabled: true,
		LabelZH: "提权请求", LabelEN: "Approval request",
		DescriptionZH: "智能体需要一次性授权才能继续执行", DescriptionEN: "An agent needs one-time approval to continue",
	},
	{
		Key: TypeOperationDecided, Category: "agent", Severity: "info", DefaultEnabled: true,
		LabelZH: "提权结果", LabelEN: "Approval decision",
	},
	{
		Key: TypeOperationExpired, Category: "agent", Severity: "warning", DefaultEnabled: true,
		LabelZH: "提权已过期", LabelEN: "Approval expired",
		DescriptionZH: "提权申请到期仍未处理", DescriptionEN: "An approval request expired before a decision",
	},
	{
		Key: TypeRunSucceeded, Category: "run", Severity: "success", DefaultEnabled: false,
		LabelZH: "运行完成", LabelEN: "Run completed",
	},
	{
		Key: TypeRunFailed, Category: "run", Severity: "error", DefaultEnabled: true,
		LabelZH: "运行失败", LabelEN: "Run failed",
		DescriptionZH: "智能体运行失败，需要处理或重试", DescriptionEN: "An agent run failed and needs attention",
	},
	{
		Key: TypeRunResultUnknown, Category: "run", Severity: "warning", DefaultEnabled: true,
		LabelZH: "运行结果未知", LabelEN: "Run result unknown",
	},
	{
		Key: TypeMachineConnected, Category: "machine", Severity: "success", DefaultEnabled: true,
		LabelZH: "机器已连接", LabelEN: "Machine connected",
	},
	{
		Key: TypeMachineConnectFail, Category: "machine", Severity: "error", DefaultEnabled: true,
		LabelZH: "机器连接失败", LabelEN: "Machine connection failed",
		DescriptionZH: "接入指令已失效或机器未能完成接入", DescriptionEN: "A connect instruction expired or the machine could not connect",
	},
	{
		Key: TypeMachineDisconnected, Category: "machine", Severity: "warning", DefaultEnabled: true,
		LabelZH: "机器已断开", LabelEN: "Machine disconnected",
		DescriptionZH: "机器已停止上报心跳", DescriptionEN: "A machine stopped reporting heartbeats",
	},
	{
		Key: TypeBuildFinished, Category: "delivery", Severity: "info", DefaultEnabled: true,
		LabelZH: "构建结束", LabelEN: "Build finished",
	},
	{
		Key: TypeReleaseFinished, Category: "delivery", Severity: "info", DefaultEnabled: true,
		LabelZH: "发布结束", LabelEN: "Release finished",
	},
	{
		Key: TypeAlertFiring, Category: "alert", Severity: "error", DefaultEnabled: true,
		LabelZH: "告警触发", LabelEN: "Alert firing",
		DescriptionZH: "监控指标达到告警规则阈值", DescriptionEN: "A monitoring alert rule triggered",
	},
	{
		Key: TypeAlertResolved, Category: "alert", Severity: "success", DefaultEnabled: true,
		LabelZH: "告警恢复", LabelEN: "Alert resolved",
		DescriptionZH: "已触发的监控告警恢复正常", DescriptionEN: "A firing monitoring alert recovered",
	},
	{
		Key: TypeOpsActionCompleted, Category: "ops", Severity: "info", DefaultEnabled: false,
		LabelZH: "智能体自动操作完成", LabelEN: "Autonomous action completed",
		DescriptionZH: "智能体按已授权限直接完成对象运维操作后的通知", DescriptionEN: "Receipt sent after an agent completes an authorized operation autonomously",
	},
	{
		Key: TypeOpsIncidentCompleted, Category: "ops", Severity: "success", DefaultEnabled: true,
		LabelZH: "处置结果", LabelEN: "Incident outcome",
		DescriptionZH: "负责智能体完成或取消处置后的结果通知", DescriptionEN: "Summary when a responsible agent finishes or cancels handling",
	},
	{
		Key: TypeOpsIncidentFailed, Category: "ops", Severity: "error", DefaultEnabled: true,
		LabelZH: "智能体处置失败", LabelEN: "Agent incident handling failed",
		DescriptionZH: "负责智能体在自动运维过程中执行失败", DescriptionEN: "A responsible agent run failed while handling an alert or patrol",
	},
	{
		Key: TypeBotBudgetReached, Category: "agent", Severity: "warning", DefaultEnabled: true,
		LabelZH: "Bot 达到日预算上限", LabelEN: "Bot reached daily budget",
		DescriptionZH: "Bot 达到单日自主唤醒次数或 Token 预算上限，自主唤醒已暂停", DescriptionEN: "A bot reached its daily autonomous wake limit or token budget",
	},
	{
		Key: TypeBotTakeoverRequested, Category: "agent", Severity: "warning", DefaultEnabled: true,
		LabelZH: "Bot 请求人工接管", LabelEN: "Bot requested takeover",
		DescriptionZH: "Bot 遇到登录、验证或确认环节，需要你协助处理后继续", DescriptionEN: "A bot hit a step that requires human takeover before continuing",
	},
}

var typeIndex = func() map[string]TypeDefinition {
	out := make(map[string]TypeDefinition, len(Types))
	for _, item := range Types {
		out[item.Key] = item
	}
	return out
}()

// TypeByKey returns the definition for a stable type identifier.
func TypeByKey(key string) (TypeDefinition, bool) {
	item, ok := typeIndex[key]
	return item, ok
}

// DefaultEnabled reports whether a type is enabled before the user makes a personal choice.
func DefaultEnabled(key string) bool {
	item, ok := typeIndex[key]
	return !ok || item.DefaultEnabled
}

// categoryByKey returns a category definition.
func categoryByKey(key string) (Category, bool) {
	for _, item := range Categories {
		if item.Key == key {
			return item, true
		}
	}
	return Category{}, false
}

// normalizeLocale maps any language tag to one of the two supported catalogs.
func normalizeLocale(locale string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "zh") {
		return "zh-CN"
	}
	return "en"
}

// localizedCategory returns the display label and description for a locale.
func localizedCategory(item Category, locale string) (string, string) {
	if normalizeLocale(locale) == "zh-CN" {
		return item.LabelZH, item.DescriptionZH
	}
	return item.LabelEN, item.DescriptionEN
}

// localizedType returns the display label and description for a locale.
func localizedType(item TypeDefinition, locale string) (string, string) {
	if normalizeLocale(locale) == "zh-CN" {
		return item.LabelZH, item.DescriptionZH
	}
	return item.LabelEN, item.DescriptionEN
}
