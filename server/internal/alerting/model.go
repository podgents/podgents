// Package alerting implements workspace-scoped monitoring alert rules, PromQL and visual evaluation,
// built-in rule provisioning, alert event lifecycle management, silences, subscriptions, and pluggable notification channels.
package alerting

import (
	"strings"
	"time"
)

const (
	ScopeMachine     = "machine"
	ScopeCluster     = "cluster"
	ScopeEnvironment = "environment"
	ScopeApp         = "app"
	ScopeSystem      = "system"

	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"

	QueryModeVisual = "visual"
	QueryModePromQL = "promql"

	StateFiring       = "firing"
	StateAcknowledged = "acknowledged"
	StateResolved     = "resolved"
	StateClosed       = "closed"

	NoDataIgnore = "ignore"
	NoDataAlert  = "alert"

	SubTargetRule   = "rule"
	SubTargetObject = "object"
	SubTargetScope  = "scope"
)

// RequestMeta carries request correlation identifiers for audit logging.
type RequestMeta struct {
	RequestID string
	TraceID   string
}

// LabelMatcher filters metric series or alert events by label key/value expressions.
type LabelMatcher struct {
	Key   string `json:"key"`
	Op    string `json:"op"` // =, !=, =~, !~
	Value string `json:"value"`
}

// Rule defines an alerting rule configured in either visual or PromQL mode.
type Rule struct {
	ID                    string            `json:"id"`
	WorkspaceID           string            `json:"workspace_id"`
	Name                  string            `json:"name"`
	Description           string            `json:"description"`
	ScopeKind             string            `json:"scope_kind"`
	ScopeID               string            `json:"scope_id,omitempty"`
	TargetName            string            `json:"target_name,omitempty"`
	IsBuiltin             bool              `json:"is_builtin"`
	BuiltinKey            string            `json:"builtin_key,omitempty"`
	PresetID              string            `json:"preset_id,omitempty"`
	Enabled               bool              `json:"enabled"`
	Severity              string            `json:"severity"`
	QueryMode             string            `json:"query_mode"`
	MetricName            string            `json:"metric_name"`
	Aggregation           string            `json:"aggregation"`
	WindowSeconds         int               `json:"window_seconds"`
	LabelMatchers         []LabelMatcher    `json:"label_matchers"`
	Operator              string            `json:"operator"`
	Threshold             float64           `json:"threshold"`
	NoDataBehavior        string            `json:"no_data_behavior"`
	PromQLExpr            string            `json:"promql_expr"`
	CompiledPromQL        string            `json:"compiled_promql"`
	EvalIntervalSeconds   int               `json:"eval_interval_seconds"`
	ForSeconds            int               `json:"for_seconds"`
	RepeatIntervalSeconds int               `json:"repeat_interval_seconds"`
	NotifyOnResolve       bool              `json:"notify_on_resolve"`
	Labels                map[string]string `json:"labels"`
	Annotations           map[string]string `json:"annotations"`
	LastEvalAt            *time.Time        `json:"last_eval_at,omitempty"`
	LastEvalError         string            `json:"last_eval_error,omitempty"`
	ActiveAlertCount      int               `json:"active_alert_count"`
	Subscribed            bool              `json:"subscribed"`
	CreatedBy             string            `json:"created_by,omitempty"`
	CreatedAt             time.Time         `json:"created_at"`
	UpdatedAt             time.Time         `json:"updated_at"`
}

// RuleInput carries fields for creating, updating, or previewing an alert rule.
type RuleInput struct {
	Name                  string            `json:"name"`
	Description           string            `json:"description,omitempty"`
	ScopeKind             string            `json:"scope_kind"`
	ScopeID               string            `json:"scope_id,omitempty"`
	PresetID              string            `json:"preset_id,omitempty"`
	Enabled               *bool             `json:"enabled,omitempty"`
	Severity              string            `json:"severity"`
	QueryMode             string            `json:"query_mode"`
	MetricName            string            `json:"metric_name,omitempty"`
	Aggregation           string            `json:"aggregation,omitempty"`
	WindowSeconds         int               `json:"window_seconds,omitempty"`
	LabelMatchers         []LabelMatcher    `json:"label_matchers,omitempty"`
	Operator              string            `json:"operator,omitempty"`
	Threshold             float64           `json:"threshold"`
	NoDataBehavior        string            `json:"no_data_behavior,omitempty"`
	PromQLExpr            string            `json:"promql_expr,omitempty"`
	EvalIntervalSeconds   int               `json:"eval_interval_seconds,omitempty"`
	ForSeconds            int               `json:"for_seconds"`
	RepeatIntervalSeconds int               `json:"repeat_interval_seconds"`
	NotifyOnResolve       *bool             `json:"notify_on_resolve,omitempty"`
	Labels                map[string]string `json:"labels,omitempty"`
	Annotations           map[string]string `json:"annotations,omitempty"`
}

// RuleFilter filters listed alert rules.
type RuleFilter struct {
	ScopeKind     string
	ScopeID       string
	Builtin       string // "", "builtin", "custom"
	Severity      string
	Enabled       string // "", "true", "false"
	Query         string
	UserID        string
	AllowedAppIDs []string
}

// PreviewSeries represents one evaluated series returned by live rule preview.
type PreviewSeries struct {
	TargetKind string            `json:"target_kind"`
	TargetID   string            `json:"target_id"`
	Labels     map[string]string `json:"labels"`
	Value      float64           `json:"value"`
	Firing     bool              `json:"firing"`
}

// RulePreviewResult returns live evaluation output for testing a visual or PromQL rule.
type RulePreviewResult struct {
	Valid          bool            `json:"valid"`
	CompiledPromQL string          `json:"compiled_promql"`
	Error          string          `json:"error,omitempty"`
	SeriesCount    int             `json:"series_count"`
	FiringCount    int             `json:"firing_count"`
	Series         []PreviewSeries `json:"series"`
}

// RulePreset describes a reusable alert template surfaced in the visual rule builder.
type RulePreset struct {
	ID                    string            `json:"id"`
	BuiltinKey            string            `json:"builtin_key,omitempty"`
	IsBuiltin             bool              `json:"is_builtin"`
	DefaultDisabled       bool              `json:"default_disabled,omitempty"`
	ScopeKind             string            `json:"scope_kind"`
	Category              string            `json:"category"`
	Name                  map[string]string `json:"name"`
	Summary               map[string]string `json:"summary"`
	Severity              string            `json:"severity"`
	QueryMode             string            `json:"query_mode"`
	MetricName            string            `json:"metric_name"`
	Aggregation           string            `json:"aggregation"`
	WindowSeconds         int               `json:"window_seconds"`
	LabelMatchers         []LabelMatcher    `json:"label_matchers,omitempty"`
	Operator              string            `json:"operator"`
	Threshold             float64           `json:"threshold"`
	Unit                  string            `json:"unit"`
	ForSeconds            int               `json:"for_seconds"`
	RepeatIntervalSeconds int               `json:"repeat_interval_seconds,omitempty"`
	PromQLExpr            string            `json:"promql_expr,omitempty"`
	NoData                string            `json:"no_data_behavior,omitempty"`
}

func isValidScopeKind(s string) bool {
	switch s {
	case ScopeMachine, ScopeCluster, ScopeEnvironment, ScopeApp, ScopeSystem:
		return true
	default:
		return false
	}
}

func isValidSeverity(s string) bool {
	switch s {
	case SeverityCritical, SeverityWarning, SeverityInfo:
		return true
	default:
		return false
	}
}

func isValidAggregation(s string) bool {
	switch s {
	case "avg", "max", "min", "sum", "last", "rate", "increase":
		return true
	default:
		return false
	}
}

func isValidOperator(s string) bool {
	switch s {
	case ">", ">=", "<", "<=", "==", "!=":
		return true
	default:
		return false
	}
}

func isValidMatcherOp(s string) bool {
	switch s {
	case "=", "!=", "=~", "!~":
		return true
	default:
		return false
	}
}

func normalizeSeverities(in []string) []string {
	if len(in) == 0 {
		return []string{SeverityCritical, SeverityWarning, SeverityInfo}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if isValidSeverity(s) && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{SeverityCritical, SeverityWarning, SeverityInfo}
	}
	return out
}
