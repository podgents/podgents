// Package cli provides human-facing messages and configuration defaults for the podgents CLI.
//
// Localization rules:
//   - Human messages are localized: explicit --lang wins, then a supported environment preference, then English.
//   - Command names, flag names, error codes, resource IDs, and JSON keys are never translated; structured times and numbers are not localized.
//   - Missing translations fall back to English and are recorded; raw keys are never shown to the user.
package cli

import (
	"fmt"
	"sort"
	"strings"
)

// Language is a human-facing message language supported by the CLI.
type Language string

const (
	LangZH Language = "zh-CN"
	LangEN Language = "en"
)

// SupportedLanguages is the initial set of languages.
var SupportedLanguages = []Language{LangZH, LangEN}

// FallbackLanguage is the language used when a key is missing.
const FallbackLanguage = LangEN

// ResolveLanguage resolves the language as explicit choice > supported environment preference > English.
func ResolveLanguage(explicit string, env func(string) string) Language {
	if strings.TrimSpace(explicit) != "" {
		// An invalid explicit choice falls back to English, not to the environment preference: user intent wins.
		if candidate, ok := normalize(explicit); ok {
			return candidate
		}
		return FallbackLanguage
	}
	if env != nil {
		for _, key := range []string{"PODGENTS_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
			if candidate, ok := normalize(env(key)); ok {
				return candidate
			}
		}
	}
	return FallbackLanguage
}

func normalize(value string) (Language, bool) {
	trimmed := strings.TrimSpace(strings.ToLower(value))
	trimmed = strings.SplitN(trimmed, ".", 2)[0]
	trimmed = strings.SplitN(trimmed, "_", 2)[0]
	switch trimmed {
	case "zh", "zh-cn":
		return LangZH, true
	case "en", "en-us", "en-gb":
		return LangEN, true
	}
	return "", false
}

// catalog holds the language resources. Keys are stable identifiers; values are complete sentences (no fragment concatenation).
var catalog = map[string]map[Language]string{
	"cli.version": {
		LangZH: "PodGents 命令行",
		LangEN: "PodGents CLI",
	},
	"cli.login.saved": {
		LangZH: "已保存控制端地址与令牌（仅本机，权限 0600）。",
		LangEN: "Saved control-plane address and token locally (mode 0600).",
	},
	"cli.login.usage": {
		LangZH: "用法：podgents login --server <地址> --token <令牌>",
		LangEN: "Usage: podgents login --server <url> --token <token>",
	},
	"cli.config.show": {
		LangZH: "当前配置（令牌已隐藏）",
		LangEN: "Current configuration (token hidden)",
	},
	"cli.config.missing": {
		LangZH: "尚未登录：请先运行 podgents login。",
		LangEN: "Not logged in yet: run podgents login first.",
	},
	"cli.workspace.list": {
		LangZH: "可访问的工作空间",
		LangEN: "Accessible workspaces",
	},
	"cli.workspace.empty": {
		LangZH: "没有可访问的工作空间。",
		LangEN: "No accessible workspaces.",
	},
	"cli.daemon.running": {
		LangZH: "本机已有 Daemon 实例在运行。",
		LangEN: "A PodGents daemon is already running on this machine.",
	},
	"cli.daemon.not_running": {
		LangZH: "本机没有运行中的 Daemon。",
		LangEN: "No PodGents daemon is running on this machine.",
	},
	"cli.daemon.missing_metadata": {
		LangZH: "未找到 Daemon 运行信息。",
		LangEN: "Daemon runtime metadata not found.",
	},
	"cli.login.invalid": {
		LangZH: "登录失败：服务端未接受该令牌（%s）。请确认地址与令牌后重试。",
		LangEN: "Login failed: the server rejected the token (%s). Check the address and token, then retry.",
	},
	"cli.logout.done": {
		LangZH: "已清除本机保存的令牌；控制端地址与语言偏好保留。",
		LangEN: "Local token cleared; control-plane address and language preference are kept.",
	},
	"cli.whoami.title": {
		LangZH: "当前身份",
		LangEN: "Current identity",
	},
	"cli.workspace.none": {
		LangZH: "当前账号还没有可访问的工作空间。",
		LangEN: "This account has no accessible workspaces yet.",
	},
	"cli.workspace.select": {
		LangZH: "该账号有多个工作空间，请用 --workspace <id> 指定：",
		LangEN: "This account has multiple workspaces; specify one with --workspace <id>:",
	},
	"cli.machine.empty": {
		LangZH: "该空间还没有接入机器。",
		LangEN: "No machines are connected to this workspace yet.",
	},
	"cli.machine.list": {
		LangZH: "机器登记（状态由最近联系推导，不显示任何凭据）",
		LangEN: "Machine registrations (state derived from last contact; no credentials shown)",
	},
	"cli.machine.connect.created": {
		LangZH: "已生成一次性接入指令，有效期至 %s。",
		LangEN: "One-time connect token created; valid until %s.",
	},
	"cli.machine.connect.warning": {
		LangZH: "令牌只显示这一次；接入命令需在目标机器执行。",
		LangEN: "The token is shown only once; run the command on the target machine.",
	},
	"cli.machine.revoke.usage": {
		LangZH: "用法：podgents machine revoke --workspace <id> --machine <id> --yes",
		LangEN: "Usage: podgents machine revoke --workspace <id> --machine <id> --yes",
	},
	"cli.machine.revoke.confirm": {
		LangZH: "解绑会立即撤销该机器在此空间的凭据，但不会销毁真实机器；确认请加 --yes。",
		LangEN: "Revoking immediately invalidates this machine's credential in the workspace, but does not destroy the machine; add --yes to confirm.",
	},
	"cli.machine.revoke.done": {
		LangZH: "已解绑机器 %s（状态 %s）。",
		LangEN: "Machine %s unbound (state %s).",
	},
	"cli.error.server": {
		LangZH: "控制端返回错误：%s（错误码 %s）",
		LangEN: "Control plane returned an error: %s (code %s)",
	},
	"cli.error.network": {
		LangZH: "无法连接控制端，请检查地址与网络：%s",
		LangEN: "Cannot reach the control plane; check the address and network: %s",
	},
	"cli.stats.usage": {
		LangZH: "用法：podgents stats overview --workspace <id> (--from <RFC3339> --to <RFC3339> | --range today|7d|30d) [--tz <IANA>] [--output json]\n" +
			"     podgents stats export --workspace <id> --dataset runs|releases|timeseries|breakdown --out <文件> [--range 7d] [--lang zh-CN|en] [--tz <IANA>]",
		LangEN: "Usage: podgents stats overview --workspace <id> (--from <RFC3339> --to <RFC3339> | --range today|7d|30d) [--tz <IANA>] [--output json]\n" +
			"       podgents stats export --workspace <id> --dataset runs|releases|timeseries|breakdown --out <file> [--range 7d] [--lang zh-CN|en] [--tz <IANA>]",
	},
	"cli.stats.bad_range": {
		LangZH: "无法解析时间范围：%s（支持 today、7d、30d 或成对的 --from/--to RFC3339）",
		LangEN: "Cannot resolve the time range: %s (use today, 7d, 30d, or a pair of RFC3339 --from/--to)",
	},
	"cli.stats.bad_timezone": {
		LangZH: "无法识别时区：%s（请使用 IANA 名称，例如 Asia/Shanghai）",
		LangEN: "Unknown timezone: %s (use an IANA name such as Asia/Shanghai)",
	},
	"cli.stats.window": {
		LangZH: "统计范围 %s – %s（显示时区 %s；时间窗按绝对时刻，切语言不改变范围）",
		LangEN: "Range %s – %s (display timezone %s; the window is absolute and does not change with language)",
	},
	"cli.stats.runs": {
		LangZH: "智能体运行 %s　成功 %s / 失败 %s / 结果未知 %s / 在途 %s",
		LangEN: "Agent runs %s  succeeded %s / failed %s / unknown %s / in flight %s",
	},
	"cli.stats.success_rate": {
		LangZH: "运行成功率 %s（终态分母 %s 次）",
		LangEN: "Run success rate %s (terminal denominator %s)",
	},
	"cli.stats.latency": {
		LangZH: "等待中位数 %s / 执行中位数 %s（样本 %s / %s）",
		LangEN: "Median wait %s / median run %s (samples %s / %s)",
	},
	"cli.stats.tokens": {
		LangZH: "输入 Token %s（含缓存读取 %s）　输出 Token %s　合计 %s",
		LangEN: "Input tokens %s (including cache read %s)  output %s  total %s",
	},
	"cli.stats.releases": {
		LangZH: "发布 %s 次　成功 %s / 部分 %s / 失败 %s / 在途 %s　回滚 %s　成功率 %s",
		LangEN: "Releases %s  succeeded %s / partial %s / failed %s / in flight %s  rollbacks %s  success rate %s",
	},
	"cli.stats.resources": {
		LangZH: "在线机器 %s / %s　实例健康 %s / %s　CPU（核）%s　内存（字节）%s",
		LangEN: "Machines online %s / %s  instances healthy %s / %s  CPU (cores) %s  memory (bytes) %s",
	},
	"cli.stats.resources_sample": {
		LangZH: "资源采样截至 %s（有样本目标 %s / %s；来自集群 metrics API）",
		LangEN: "Resource sample as of %s (targets with samples %s / %s; from the cluster metrics API)",
	},
	"cli.stats.resources_stale": {
		LangZH: "资源采样已过期：最近采样 %s（有样本目标 %s / %s），不是当前值",
		LangEN: "Resource sample is stale: last sampled %s (targets with samples %s / %s); not current values",
	},
	"cli.stats.resources_reason": {
		LangZH: "资源采样缺失原因 %s（缺失不当零）",
		LangEN: "Resource sample missing reason %s (missing is never zero)",
	},
	"cli.stats.attention": {
		LangZH: "需要关注 %s 条",
		LangEN: "Needs attention: %s",
	},
	"cli.stats.completeness": {
		LangZH: "数据完整性 %s（缺失不当零；原因码保留机器值）",
		LangEN: "Data completeness %s (missing is never zero; reason codes stay machine values)",
	},
	"cli.stats.not_sampled": {
		LangZH: "未采集",
		LangEN: "not sampled",
	},
	"cli.stats.missing": {
		LangZH: "缺失（%s）",
		LangEN: "missing (%s)",
	},
	"cli.stats.exported": {
		LangZH: "已导出 %s 行到 %s（展示语言 %s，时区 %s）",
		LangEN: "Exported %s rows to %s (display language %s, timezone %s)",
	},
	"cli.stats.export.failed": {
		LangZH: "导出失败：%s",
		LangEN: "Export failed: %s",
	},
	"cli.stats.scope": {
		LangZH: "可见范围：运行按本人可见话题；交付 %s",
		LangEN: "Scope: runs limited to visible topics; delivery %s",
	},
	"cli.stats.scope.all_apps": {
		LangZH: "全部应用（角色可见）",
		LangEN: "all apps (by role)",
	},
	"cli.stats.scope.authorized_apps": {
		LangZH: "仅直接授权的应用",
		LangEN: "directly granted apps only",
	},
	"cli.stats.scope.no_app_access": {
		LangZH: "没有应用授权（交付与资源数值为无权限，不是 0）",
		LangEN: "no app access (delivery and resource values are not permitted, not zero)",
	},
	"cli.message.unavailable": {
		LangZH: "该提示暂无对应文案。",
		LangEN: "No text is available for this message.",
	},
}

// Messages resolves and formats human-facing messages.
type Messages struct {
	language Language
	// Missing records keys missing during this run so translations can be added without blocking the main flow.
	Missing []string
}

// NewMessages builds a message set.
func NewMessages(language Language) *Messages {
	return &Messages{language: language}
}

// Language returns the current language.
func (m *Messages) Language() Language { return m.language }

// Msg returns the localized text and replaces %s placeholders with the arguments in order.
func (m *Messages) Msg(key string, args ...any) string {
	text, ok := catalog[key][m.language]
	if !ok {
		m.Missing = append(m.Missing, key+"@"+string(m.language))
		if m.language != FallbackLanguage {
			text, ok = catalog[key][FallbackLanguage]
			if !ok {
				m.Missing = append(m.Missing, key+"@"+string(FallbackLanguage))
			}
		}
		if !ok {
			return catalog["cli.message.unavailable"][FallbackLanguage]
		}
	}
	if len(args) == 0 {
		return text
	}
	// Placeholders are replaced in order of appearance, relying on no formatting rules beyond the argument count.
	parts := strings.Split(text, "%s")
	if len(parts)-1 != len(args) {
		return text
	}
	var builder strings.Builder
	for index, part := range parts {
		builder.WriteString(part)
		if index < len(args) {
			builder.WriteString(fmt.Sprint(args[index]))
		}
	}
	return builder.String()
}

// CatalogKeys returns all registered message keys for translation-completeness and contract tests.
func CatalogKeys() map[string]bool {
	keys := make(map[string]bool, len(catalog))
	for key := range catalog {
		keys[key] = true
	}
	return keys
}

// MissingKeys returns the deduplicated, sorted missing keys for --diagnostics and tests.
func (m *Messages) MissingKeys() []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(m.Missing))
	for _, key := range m.Missing {
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}
