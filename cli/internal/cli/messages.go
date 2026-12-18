// Package cli provides human-facing localized messages and configuration defaults for the podgents CLI.
package cli

import (
	"fmt"
	"sort"
	"strings"
)

// Language is a human-facing message language supported by the CLI.
type Language string

const (
	LangZH           Language = "zh-CN"
	LangEN           Language = "en"
	FallbackLanguage          = LangEN
)

// SupportedLanguages is the set of supported human-facing languages.
var SupportedLanguages = []Language{LangZH, LangEN}

// ResolveLanguage resolves language as explicit choice > supported environment preference > English.
func ResolveLanguage(explicit string, env func(string) string) Language {
	if strings.TrimSpace(explicit) != "" {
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
	trimmed = strings.SplitN(strings.SplitN(trimmed, ".", 2)[0], "_", 2)[0]
	switch trimmed {
	case "zh", "zh-cn":
		return LangZH, true
	case "en", "en-us", "en-gb":
		return LangEN, true
	}
	return "", false
}

// catalog maps each stable message key to [zh-CN, en].
var catalog = map[string][2]string{
	"cli.version":                 {"PodGents 命令行", "PodGents CLI"},
	"cli.login.saved":             {"已保存控制端地址与令牌（仅本机，权限 0600）。", "Saved control-plane address and token locally (mode 0600)."},
	"cli.login.usage":             {"用法：podgents login --server <地址> --token <令牌>", "Usage: podgents login --server <url> --token <token>"},
	"cli.config.show":             {"当前配置（令牌已隐藏）", "Current configuration (token hidden)"},
	"cli.config.missing":          {"尚未登录：请先运行 podgents login。", "Not logged in yet: run podgents login first."},
	"cli.workspace.list":          {"可访问的工作空间", "Accessible workspaces"},
	"cli.workspace.empty":         {"没有可访问的工作空间。", "No accessible workspaces."},
	"cli.daemon.running":          {"本机已有 Daemon 实例在运行。", "A PodGents daemon is already running on this machine."},
	"cli.daemon.not_running":      {"本机没有运行中的 Daemon。", "No PodGents daemon is running on this machine."},
	"cli.daemon.missing_metadata": {"未找到 Daemon 运行信息。", "Daemon runtime metadata not found."},
	"cli.login.invalid":           {"登录失败：服务端未接受该令牌（%s）。请确认地址与令牌后重试。", "Login failed: the server rejected the token (%s). Check the address and token, then retry."},
	"cli.logout.done":             {"已清除本机保存的令牌；控制端地址与语言偏好保留。", "Local token cleared; control-plane address and language preference are kept."},
	"cli.whoami.title":            {"当前身份", "Current identity"},
	"cli.workspace.none":          {"当前账号还没有可访问的工作空间。", "This account has no accessible workspaces yet."},
	"cli.workspace.select":        {"该账号有多个工作空间，请用 --workspace <id> 指定：", "This account has multiple workspaces; specify one with --workspace <id>:"},
	"cli.machine.empty":           {"该空间还没有接入机器。", "No machines are connected to this workspace yet."},
	"cli.machine.list":            {"机器登记（状态由最近联系推导，不显示任何凭据）", "Machine registrations (state derived from last contact; no credentials shown)"},
	"cli.machine.connect.created": {"已生成一次性接入指令，有效期至 %s。", "One-time connect token created; valid until %s."},
	"cli.machine.connect.warning": {"令牌只显示这一次；接入命令需在目标机器执行。", "The token is shown only once; run the command on the target machine."},
	"cli.machine.revoke.usage":    {"用法：podgents machine revoke --workspace <id> --machine <id> --yes", "Usage: podgents machine revoke --workspace <id> --machine <id> --yes"},
	"cli.machine.revoke.confirm":  {"解绑会立即撤销该机器在此空间的凭据，但不会销毁真实机器；确认请加 --yes。", "Revoking immediately invalidates this machine's credential in the workspace, but does not destroy the machine; add --yes to confirm."},
	"cli.machine.revoke.done":     {"已解绑机器 %s（状态 %s）。", "Machine %s unbound (state %s)."},
	"cli.error.server":            {"控制端返回错误：%s（错误码 %s）", "Control plane returned an error: %s (code %s)"},
	"cli.error.network":           {"无法连接控制端，请检查地址与网络：%s", "Cannot reach the control plane; check the address and network: %s"},
	"cli.stats.usage": {
		"用法：podgents stats overview --workspace <id> (--from <RFC3339> --to <RFC3339> | --range today|7d|30d) [--tz <IANA>] [--output json]\n     podgents stats export --workspace <id> --dataset runs|releases|timeseries|breakdown --out <文件> [--range 7d] [--lang zh-CN|en] [--tz <IANA>]",
		"Usage: podgents stats overview --workspace <id> (--from <RFC3339> --to <RFC3339> | --range today|7d|30d) [--tz <IANA>] [--output json]\n       podgents stats export --workspace <id> --dataset runs|releases|timeseries|breakdown --out <file> [--range 7d] [--lang zh-CN|en] [--tz <IANA>]",
	},
	"cli.stats.bad_range":             {"无法解析时间范围：%s（支持 today、7d、30d 或成对的 --from/--to RFC3339）", "Cannot resolve the time range: %s (use today, 7d, 30d, or a pair of RFC3339 --from/--to)"},
	"cli.stats.bad_timezone":          {"无法识别时区：%s（请使用 IANA 名称，例如 Asia/Shanghai）", "Unknown timezone: %s (use an IANA name such as Asia/Shanghai)"},
	"cli.stats.window":                {"统计范围 %s – %s（显示时区 %s；时间窗按绝对时刻，切语言不改变范围）", "Range %s – %s (display timezone %s; the window is absolute and does not change with language)"},
	"cli.stats.runs":                  {"智能体运行 %s　成功 %s / 失败 %s / 结果未知 %s / 在途 %s", "Agent runs %s  succeeded %s / failed %s / unknown %s / in flight %s"},
	"cli.stats.success_rate":          {"运行成功率 %s（终态分母 %s 次）", "Run success rate %s (terminal denominator %s)"},
	"cli.stats.latency":               {"等待中位数 %s / 执行中位数 %s（样本 %s / %s）", "Median wait %s / median run %s (samples %s / %s)"},
	"cli.stats.tokens":                {"输入 Token %s（含缓存读取 %s）　输出 Token %s　合计 %s", "Input tokens %s (including cache read %s)  output %s  total %s"},
	"cli.stats.releases":              {"发布 %s 次　成功 %s / 部分 %s / 失败 %s / 在途 %s　回滚 %s　成功率 %s", "Releases %s  succeeded %s / partial %s / failed %s / in flight %s  rollbacks %s  success rate %s"},
	"cli.stats.resources":             {"在线机器 %s / %s　实例健康 %s / %s　CPU（核）%s　内存（字节）%s", "Machines online %s / %s  instances healthy %s / %s  CPU (cores) %s  memory (bytes) %s"},
	"cli.stats.resources_sample":      {"资源采样截至 %s（有样本目标 %s / %s；来自集群 metrics API）", "Resource sample as of %s (targets with samples %s / %s; from the cluster metrics API)"},
	"cli.stats.resources_stale":       {"资源采样已过期：最近采样 %s（有样本目标 %s / %s），不是当前值", "Resource sample is stale: last sampled %s (targets with samples %s / %s); not current values"},
	"cli.stats.resources_reason":      {"资源采样缺失原因 %s（缺失不当零）", "Resource sample missing reason %s (missing is never zero)"},
	"cli.stats.attention":             {"需要关注 %s 条", "Needs attention: %s"},
	"cli.stats.completeness":          {"数据完整性 %s（缺失不当零；原因码保留机器值）", "Data completeness %s (missing is never zero; reason codes stay machine values)"},
	"cli.stats.not_sampled":           {"未采集", "not sampled"},
	"cli.stats.missing":               {"缺失（%s）", "missing (%s)"},
	"cli.stats.exported":              {"已导出 %s 行到 %s（展示语言 %s，时区 %s）", "Exported %s rows to %s (display language %s, timezone %s)"},
	"cli.stats.export.failed":         {"导出失败：%s", "Export failed: %s"},
	"cli.stats.scope":                 {"可见范围：运行按本人可见话题；交付 %s", "Scope: runs limited to visible topics; delivery %s"},
	"cli.stats.scope.all_apps":        {"全部应用（角色可见）", "all apps (by role)"},
	"cli.stats.scope.authorized_apps": {"仅直接授权的应用", "directly granted apps only"},
	"cli.stats.scope.no_app_access":   {"没有应用授权（交付与资源数值为无权限，不是 0）", "no app access (delivery and resource values are not permitted, not zero)"},
	"cli.message.unavailable":         {"该提示暂无对应文案。", "No text is available for this message."},
}

// Messages resolves and formats human-facing messages.
type Messages struct {
	language Language
	Missing  []string
}

func NewMessages(language Language) *Messages { return &Messages{language: language} }
func (m *Messages) Language() Language        { return m.language }

func lookupMessage(key string, lang Language) (string, bool) {
	pair, ok := catalog[key]
	if !ok {
		return "", false
	}
	switch lang {
	case LangZH:
		return pair[0], pair[0] != ""
	case LangEN:
		return pair[1], pair[1] != ""
	}
	return "", false
}

// Msg returns localized text and replaces %s placeholders with arguments in order.
func (m *Messages) Msg(key string, args ...any) string {
	text, ok := lookupMessage(key, m.language)
	if !ok {
		m.Missing = append(m.Missing, key+"@"+string(m.language))
		if m.language != FallbackLanguage {
			text, ok = lookupMessage(key, FallbackLanguage)
			if !ok {
				m.Missing = append(m.Missing, key+"@"+string(FallbackLanguage))
			}
		}
		if !ok {
			return catalog["cli.message.unavailable"][1]
		}
	}
	if len(args) == 0 {
		return text
	}
	parts := strings.Split(text, "%s")
	if len(parts)-1 != len(args) {
		return text
	}
	var b strings.Builder
	for i, part := range parts {
		b.WriteString(part)
		if i < len(args) {
			b.WriteString(fmt.Sprint(args[i]))
		}
	}
	return b.String()
}

// CatalogKeys returns all registered message keys for translation-completeness and contract tests.
func CatalogKeys() map[string]bool {
	keys := make(map[string]bool, len(catalog))
	for key := range catalog {
		keys[key] = true
	}
	return keys
}

// MissingKeys returns deduplicated, sorted missing keys.
func (m *Messages) MissingKeys() []string {
	seen := make(map[string]bool, len(m.Missing))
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
