package stats

import (
	"strings"
)

// Human-readable label catalog for stats export (CSV).
//
// Rules:
//   - Translate only human-readable display labels; error codes, resource identifiers, machine values, and CSV column names are never translated.
//   - Explicit lang wins, then a supported instance language, then English.
//   - Missing keys fall back to English and are recorded; raw keys are never shown to users.

// FallbackLanguage is the language used for missing keys.
const FallbackLanguage = "en"

// SupportedLanguages lists the initial UI languages (matching contract locales).
var SupportedLanguages = []string{"zh-CN", "en"}

// NormalizeLanguage maps any locale to a supported language; returns empty when unsupported.
func NormalizeLanguage(value string) string {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	trimmed = strings.SplitN(trimmed, ";", 2)[0]
	trimmed = strings.SplitN(trimmed, ".", 2)[0]
	trimmed = strings.SplitN(trimmed, "_", 2)[0]
	switch trimmed {
	case "zh", "zh-cn", "zh-hans":
		return "zh-CN"
	case "en", "en-us", "en-gb":
		return "en"
	}
	return ""
}

// ResolveLanguage picks the display language: explicit choice > supported Accept-Language > English.
func ResolveLanguage(explicit, acceptLanguage string) string {
	if strings.TrimSpace(explicit) != "" {
		// An invalid explicit choice falls back to English rather than silently using the request header.
		if resolved := NormalizeLanguage(explicit); resolved != "" {
			return resolved
		}
		return FallbackLanguage
	}
	for _, candidate := range strings.Split(acceptLanguage, ",") {
		if resolved := NormalizeLanguage(candidate); resolved != "" {
			return resolved
		}
	}
	return FallbackLanguage
}

// catalog holds display labels. Keys are stable; values are full labels.
var catalog = map[string]map[string]string{
	"run.state.queued":    {"zh-CN": "排队中", "en": "Queued"},
	"run.state.leased":    {"zh-CN": "已领取", "en": "Leased"},
	"run.state.running":   {"zh-CN": "执行中", "en": "Running"},
	"run.state.waiting":   {"zh-CN": "等待中", "en": "Waiting"},
	"run.state.succeeded": {"zh-CN": "成功", "en": "Succeeded"},
	"run.state.failed":    {"zh-CN": "失败", "en": "Failed"},
	"run.state.cancelled": {"zh-CN": "已取消", "en": "Cancelled"},
	"run.state.unknown":   {"zh-CN": "结果未知", "en": "Unknown"},

	"run.outcome.replied":  {"zh-CN": "已回复", "en": "Replied"},
	"run.outcome.no_reply": {"zh-CN": "判断后不发言", "en": "No reply"},

	"release.intent.deploy":       {"zh-CN": "发布", "en": "Deploy"},
	"release.intent.rollback":     {"zh-CN": "回滚", "en": "Rollback"},
	"release.intent.retry_failed": {"zh-CN": "重试失败目标", "en": "Retry failed targets"},

	"release.state.created":   {"zh-CN": "已创建", "en": "Created"},
	"release.state.deploying": {"zh-CN": "部署中", "en": "Deploying"},
	"release.state.succeeded": {"zh-CN": "成功", "en": "Succeeded"},
	"release.state.partial":   {"zh-CN": "部分成功", "en": "Partially succeeded"},
	"release.state.failed":    {"zh-CN": "失败", "en": "Failed"},

	"usage.completeness.complete": {"zh-CN": "完整", "en": "Complete"},
	"usage.completeness.partial":  {"zh-CN": "不完整", "en": "Partial"},
	"usage.completeness.missing":  {"zh-CN": "未回报", "en": "Not reported"},
}

// Labels resolves labels and records missing keys.
type Labels struct {
	language string
	// Missing records keys that fell back during this export, for response headers and logs.
	Missing []string
}

// NewLabels builds a label resolver. Unsupported languages fall back to English and are recorded so translations can be added.
func NewLabels(language string) *Labels {
	requested := strings.TrimSpace(language)
	normalized := NormalizeLanguage(requested)
	if normalized != "" {
		return &Labels{language: normalized}
	}
	labels := &Labels{language: FallbackLanguage}
	if requested != "" {
		labels.Missing = append(labels.Missing, "language@"+requested)
	}
	return labels
}

// Language returns the display language actually in use.
func (l *Labels) Language() string { return l.language }

// Label returns the localized label; missing keys fall back to English and are recorded, and the final fallback is an empty string rather than the raw key.
func (l *Labels) Label(key string) string {
	entry, ok := catalog[key]
	if !ok {
		l.Missing = append(l.Missing, key)
		return ""
	}
	if value, ok := entry[l.language]; ok {
		return value
	}
	l.Missing = append(l.Missing, key+"@"+l.language)
	if value, ok := entry[FallbackLanguage]; ok {
		return value
	}
	return ""
}

// MissingKeys returns deduplicated missing keys.
func (l *Labels) MissingKeys() []string {
	seen := make(map[string]bool, len(l.Missing))
	out := make([]string, 0, len(l.Missing))
	for _, key := range l.Missing {
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	return out
}

// RunStateLabel returns the display label for a run state.
func RunStateLabel(labels *Labels, state string) string { return labels.Label("run.state." + state) }

// RunOutcomeLabel returns the display label for a run outcome.
func RunOutcomeLabel(labels *Labels, outcome string) string {
	if outcome == "" {
		return ""
	}
	return labels.Label("run.outcome." + outcome)
}

// ReleaseIntentLabel returns the display label for a release intent.
func ReleaseIntentLabel(labels *Labels, intent string) string {
	return labels.Label("release.intent." + intent)
}

// ReleaseStateLabel returns the display label for a release state.
func ReleaseStateLabel(labels *Labels, state string) string {
	return labels.Label("release.state." + state)
}

// CompletenessLabel returns the display label for completeness.
func CompletenessLabel(labels *Labels, value string) string {
	if value == "" {
		return ""
	}
	return labels.Label("usage.completeness." + value)
}
