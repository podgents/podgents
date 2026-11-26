package v1

import "time"

// Quota kinds classify how an execution tool or model provider accounts for usage.
const (
	QuotaKindSubscription  = "subscription"
	QuotaKindAPICredit     = "api_credit"
	QuotaKindWorkspaceCap  = "workspace_quota"
	QuotaKindLocalEstimate = "local_estimate"
	QuotaKindUnknown       = "unknown"
)

// Quota statuses describe current headroom for scheduling and UI display.
const (
	QuotaStatusOK           = "ok"
	QuotaStatusWarning      = "warning"
	QuotaStatusExhausted    = "exhausted"
	QuotaStatusUnavailable  = "unavailable"
	QuotaStatusUnconfigured = "unconfigured"
)

// QuotaWindow represents one rate-limit, subscription, or budget window (e.g. 5h, 7d, monthly).
type QuotaWindow struct {
	Key              string     `json:"key"`
	Label            string     `json:"label,omitempty"`
	UsedPercent      *float64   `json:"used_percent,omitempty"`
	RemainingPercent *float64   `json:"remaining_percent,omitempty"`
	Used             *float64   `json:"used,omitempty"`
	Limit            *float64   `json:"limit,omitempty"`
	Remaining        *float64   `json:"remaining,omitempty"`
	Unit             string     `json:"unit,omitempty"`
	ResetsAt         *time.Time `json:"resets_at,omitempty"`
	WindowSeconds    int64      `json:"window_seconds,omitempty"`
}

// QuotaBalance represents a fixed credit, account balance, or spending cap.
type QuotaBalance struct {
	Amount    float64  `json:"amount"`
	Limit     *float64 `json:"limit,omitempty"`
	Used      *float64 `json:"used,omitempty"`
	Currency  string   `json:"currency,omitempty"`
	Unlimited bool     `json:"unlimited,omitempty"`
}

// ToolQuota is a sanitized quota snapshot for a single tool on a machine or workspace service.
type ToolQuota struct {
	Tool       string        `json:"tool"`
	Provider   string        `json:"provider,omitempty"`
	Kind       string        `json:"kind"`
	Plan       string        `json:"plan,omitempty"`
	Status     string        `json:"status"`
	Windows    []QuotaWindow `json:"windows"`
	Balance    *QuotaBalance `json:"balance,omitempty"`
	Source     string        `json:"source,omitempty"`
	Detail     string        `json:"detail,omitempty"`
	DetectedAt time.Time     `json:"detected_at"`
}

// Runtime pool scheduling modes.
const (
	SchedulePriority    = "priority"
	ScheduleRoundRobin  = "round_robin"
	ScheduleWeighted    = "weighted"
	ScheduleLeastLoaded = "least_loaded"
	ScheduleQuotaAware  = "quota_aware"
)
