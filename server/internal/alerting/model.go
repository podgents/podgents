// Package alerting implements workspace-scoped monitoring alert rules, PromQL and visual evaluation,
// built-in rule provisioning, alert event lifecycle management, silences, subscriptions, and pluggable notification channels.
package alerting

import (
	"encoding/json"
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

// Event represents an alert instance moving through firing, acknowledged, resolved, and closed states.
type Event struct {
	ID             string            `json:"id"`
	WorkspaceID    string            `json:"workspace_id"`
	RuleID         string            `json:"rule_id,omitempty"`
	Fingerprint    string            `json:"fingerprint"`
	RuleName       string            `json:"rule_name"`
	ScopeKind      string            `json:"scope_kind"`
	ScopeID        string            `json:"scope_id,omitempty"`
	TargetName     string            `json:"target_name"`
	Severity       string            `json:"severity"`
	State          string            `json:"state"`
	MetricName     string            `json:"metric_name"`
	TriggerExpr    string            `json:"trigger_expr"`
	TriggerValue   float64           `json:"trigger_value"`
	Threshold      float64           `json:"threshold"`
	Operator       string            `json:"operator"`
	Labels         map[string]string `json:"labels"`
	Annotations    map[string]string `json:"annotations"`
	StartedAt      time.Time         `json:"started_at"`
	LastEvalAt     time.Time         `json:"last_eval_at"`
	AckedAt        *time.Time        `json:"acked_at,omitempty"`
	AckedBy        string            `json:"acked_by,omitempty"`
	AckedByName    string            `json:"acked_by_name,omitempty"`
	AckNote        string            `json:"ack_note,omitempty"`
	ResolvedAt     *time.Time        `json:"resolved_at,omitempty"`
	ResolvedBy     string            `json:"resolved_by,omitempty"`
	ResolvedByName string            `json:"resolved_by_name,omitempty"`
	ResolveReason  string            `json:"resolve_reason,omitempty"`
	ClosedAt       *time.Time        `json:"closed_at,omitempty"`
	ClosedBy       string            `json:"closed_by,omitempty"`
	ClosedByName   string            `json:"closed_by_name,omitempty"`
	CloseNote      string            `json:"close_note,omitempty"`
	LastNotifiedAt *time.Time        `json:"last_notified_at,omitempty"`
	NotifyCount    int               `json:"notify_count"`
	SilencedByID   string            `json:"silenced_by_id,omitempty"`
	Silenced       bool              `json:"silenced"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// EventActivity captures one step in an alert event's lifecycle timeline.
type EventActivity struct {
	ID        string         `json:"id"`
	EventID   string         `json:"event_id"`
	Action    string         `json:"action"`
	ActorKind string         `json:"actor_kind"`
	ActorID   string         `json:"actor_id,omitempty"`
	ActorName string         `json:"actor_name,omitempty"`
	Message   string         `json:"message,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// EventDetail bundles an alert event with its activity timeline and delivery records.
type EventDetail struct {
	Event      Event           `json:"event"`
	Activities []EventActivity `json:"activities"`
	Deliveries []Delivery      `json:"deliveries"`
}

// EventFilter filters alert events.
type EventFilter struct {
	Status          string // active, history, all, firing, acknowledged, resolved, closed
	Severity        string
	ScopeKind       string
	ScopeID         string
	RuleID          string
	Query           string
	Limit           int
	AllowedAppIDs   []string
	ExcludeSilenced bool
}

// Summary provides live KPI counts for the monitoring overview and alerts workbench.
type Summary struct {
	FiringTotal      int            `json:"firing_total"`
	FiringCritical   int            `json:"firing_critical"`
	FiringWarning    int            `json:"firing_warning"`
	FiringInfo       int            `json:"firing_info"`
	Acknowledged     int            `json:"acknowledged"`
	Resolved24h      int            `json:"resolved_24h"`
	ActiveSilences   int            `json:"active_silences"`
	TotalRules       int            `json:"total_rules"`
	EnabledRules     int            `json:"enabled_rules"`
	ByScope          map[string]int `json:"by_scope"`
	SubscribedCounts map[string]int `json:"subscribed_counts,omitempty"`
}

// Silence defines a temporary mute window matching alert events by scope, rule, severity, or labels.
type Silence struct {
	ID             string         `json:"id"`
	WorkspaceID    string         `json:"workspace_id"`
	Name           string         `json:"name"`
	Comment        string         `json:"comment"`
	ScopeKind      string         `json:"scope_kind,omitempty"`
	ScopeID        string         `json:"scope_id,omitempty"`
	TargetName     string         `json:"target_name,omitempty"`
	RuleID         string         `json:"rule_id,omitempty"`
	RuleName       string         `json:"rule_name,omitempty"`
	Severity       string         `json:"severity,omitempty"`
	Matchers       []LabelMatcher `json:"matchers"`
	StartsAt       time.Time      `json:"starts_at"`
	EndsAt         time.Time      `json:"ends_at"`
	ExpiredEarlyAt *time.Time     `json:"expired_early_at,omitempty"`
	Status         string         `json:"status"` // active, pending, expired
	CreatedBy      string         `json:"created_by,omitempty"`
	CreatedByName  string         `json:"created_by_name,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

// SilenceInput creates a temporary alert silence.
type SilenceInput struct {
	Name            string         `json:"name"`
	Comment         string         `json:"comment,omitempty"`
	ScopeKind       string         `json:"scope_kind,omitempty"`
	ScopeID         string         `json:"scope_id,omitempty"`
	RuleID          string         `json:"rule_id,omitempty"`
	EventID         string         `json:"event_id,omitempty"`
	Severity        string         `json:"severity,omitempty"`
	Matchers        []LabelMatcher `json:"matchers,omitempty"`
	DurationMinutes int            `json:"duration_minutes,omitempty"`
	StartsAt        *time.Time     `json:"starts_at,omitempty"`
	EndsAt          *time.Time     `json:"ends_at,omitempty"`
}

// Subscription binds a user to receive notifications for a rule, an object, or an entire scope layer.
type Subscription struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	TargetType  string    `json:"target_type"` // rule, object, scope
	ScopeKind   string    `json:"scope_kind,omitempty"`
	ScopeID     string    `json:"scope_id,omitempty"`
	TargetName  string    `json:"target_name,omitempty"`
	RuleID      string    `json:"rule_id,omitempty"`
	RuleName    string    `json:"rule_name,omitempty"`
	Severities  []string  `json:"severities"`
	ChannelIDs  []string  `json:"channel_ids"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// SubscriptionInput creates or updates a single alert subscription for the current user.
type SubscriptionInput struct {
	TargetType string   `json:"target_type"`
	ScopeKind  string   `json:"scope_kind,omitempty"`
	ScopeID    string   `json:"scope_id,omitempty"`
	RuleID     string   `json:"rule_id,omitempty"`
	Severities []string `json:"severities,omitempty"`
	ChannelIDs []string `json:"channel_ids,omitempty"`
	Enabled    *bool    `json:"enabled,omitempty"`
}

// BatchSubscriptionInput subscribes or unsubscribes multiple rules or objects in one request.
type BatchSubscriptionInput struct {
	Action string              `json:"action"` // subscribe, unsubscribe
	Items  []SubscriptionInput `json:"items"`
}

// Channel represents a configured alert notification channel in a workspace.
type Channel struct {
	ID              string            `json:"id"`
	WorkspaceID     string            `json:"workspace_id"`
	Name            string            `json:"name"`
	ChannelType     string            `json:"channel_type"`
	Enabled         bool              `json:"enabled"`
	IsDefault       bool              `json:"is_default"`
	Config          map[string]any    `json:"config"`
	HasSecrets      bool              `json:"has_secrets"`
	SecretFields    []string          `json:"secret_fields,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
	secretPlaintext map[string]string `json:"-"`
}

// ChannelInput creates or updates an alert notification channel.
type ChannelInput struct {
	Name            string            `json:"name"`
	ChannelType     string            `json:"channel_type"`
	Enabled         *bool             `json:"enabled,omitempty"`
	IsDefault       bool              `json:"is_default,omitempty"`
	Config          map[string]any    `json:"config,omitempty"`
	Secrets         map[string]string `json:"secrets,omitempty"`
	ClearSecrets    []string          `json:"clear_secrets,omitempty"`
	SecretOperation string            `json:"secret_operation,omitempty"` // keep, set, clear
}

// Delivery records one notification dispatch attempt for an alert event.
type Delivery struct {
	ID              string    `json:"id"`
	EventID         string    `json:"event_id"`
	ChannelID       string    `json:"channel_id,omitempty"`
	ChannelType     string    `json:"channel_type"`
	RecipientUserID string    `json:"recipient_user_id,omitempty"`
	RecipientName   string    `json:"recipient_name,omitempty"`
	Status          string    `json:"status"`
	ErrorMessage    string    `json:"error_message,omitempty"`
	SentAt          time.Time `json:"sent_at"`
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

func unmarshalStringMap(raw []byte) map[string]string {
	out := map[string]string{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func unmarshalAnyMap(raw []byte) map[string]any {
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func unmarshalMatchers(raw []byte) []LabelMatcher {
	out := make([]LabelMatcher, 0)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}
