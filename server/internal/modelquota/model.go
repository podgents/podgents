// Package modelquota caps workspace-billed model usage per workspace and per member.
//
// Usage is read from attempts that ran through the workspace model service (the official runtime
// and the local runtime's Pi shipped with the desktop app). Nothing is pre-aggregated, so a limit
// always reflects the same facts the statistics show.
package modelquota

import (
	"fmt"
	"sort"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Quota modes.
const (
	// ModePerMember gives every member the policy limit, with optional per-member exceptions.
	ModePerMember = "per_member"
	// ModeShared applies one pool to the whole workspace.
	ModeShared = "shared"
)

// Rolling window periods.
const (
	PeriodDay   = "day"
	PeriodWeek  = "week"
	PeriodMonth = "month"
)

// MaxTokenLimit keeps a limit inside bigint and plausible token counts.
const MaxTokenLimit int64 = 1_000_000_000_000

// Override is a per-member limit that replaces the policy limit.
type Override struct {
	UserID     string `json:"user_id"`
	TokenLimit int64  `json:"token_limit"`
}

// Policy is the workspace quota policy.
type Policy struct {
	Enabled    bool       `json:"enabled"`
	Mode       string     `json:"mode"`
	Period     string     `json:"period"`
	TokenLimit int64      `json:"token_limit"`
	Overrides  []Override `json:"overrides"`
	UpdatedAt  *string    `json:"updated_at,omitempty"`
}

// Write is the save input; overrides replace the stored set and non-member overrides are dropped.
type Write struct {
	Enabled    bool       `json:"enabled"`
	Mode       string     `json:"mode"`
	Period     string     `json:"period"`
	TokenLimit int64      `json:"token_limit"`
	Overrides  []Override `json:"overrides"`
}

// Window is the absolute rolling interval [From, To) a policy or query measures.
type Window struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Totals aggregates workspace-billed model usage in a window.
type Totals struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
	Attempts     int64 `json:"attempts"`
	UsageSamples int64 `json:"usage_samples"`
}

// MemberUsage is one member's usage and effective per-member limit.
type MemberUsage struct {
	UserID       string `json:"user_id"`
	Name         string `json:"name"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	Attempts     int64  `json:"attempts"`
	UsageSamples int64  `json:"usage_samples"`
	TokenLimit   int64  `json:"token_limit"`
	Override     bool   `json:"override"`
}

// ModelUsage is one model's share of the window.
type ModelUsage struct {
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	Attempts     int64  `json:"attempts"`
	UsageSamples int64  `json:"usage_samples"`
}

// UsageView is the quota policy plus the usage it measures.
type UsageView struct {
	Policy  Policy        `json:"policy"`
	Window  Window        `json:"window"`
	Totals  Totals        `json:"totals"`
	Members []MemberUsage `json:"members"`
	Models  []ModelUsage  `json:"models"`
}

// Decision is the outcome of a claim-time quota check.
type Decision struct {
	Blocked    bool
	Mode       string
	Period     string
	Used       int64
	Limit      int64
	WindowFrom time.Time
}

// Detail returns the machine-readable explanation stored as a run's failure detail.
func (d Decision) Detail() string {
	return fmt.Sprintf("model quota reached: used=%d limit=%d mode=%s period=%s since=%s",
		d.Used, d.Limit, d.Mode, d.Period, d.WindowFrom.UTC().Format(time.RFC3339))
}

// WindowFor returns the rolling window for a period ending at now.
func WindowFor(period string, now time.Time) (Window, error) {
	var span time.Duration
	switch period {
	case PeriodDay:
		span = 24 * time.Hour
	case PeriodWeek:
		span = 7 * 24 * time.Hour
	case PeriodMonth:
		span = 30 * 24 * time.Hour
	default:
		return Window{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "period", "reason": "unsupported"})
	}
	end := now.UTC()
	return Window{From: end.Add(-span), To: end}, nil
}

// normalize validates a write input and returns a canonical policy.
func normalize(in Write) (Policy, error) {
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = ModePerMember
	}
	if mode != ModePerMember && mode != ModeShared {
		return Policy{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "mode", "reason": "unsupported"})
	}
	period := strings.TrimSpace(in.Period)
	if period == "" {
		period = PeriodMonth
	}
	if _, err := WindowFor(period, time.Now()); err != nil {
		return Policy{}, err
	}
	if in.TokenLimit < 0 || in.TokenLimit > MaxTokenLimit {
		return Policy{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "token_limit", "reason": "out_of_range"})
	}
	seen := make(map[string]bool, len(in.Overrides))
	overrides := make([]Override, 0, len(in.Overrides))
	for _, item := range in.Overrides {
		userID := strings.TrimSpace(item.UserID)
		if userID == "" {
			return Policy{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "overrides", "reason": "user_required"})
		}
		if seen[userID] {
			return Policy{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "overrides", "reason": "duplicate_user"})
		}
		seen[userID] = true
		if item.TokenLimit < 0 || item.TokenLimit > MaxTokenLimit {
			return Policy{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "overrides", "reason": "out_of_range"})
		}
		overrides = append(overrides, Override{UserID: userID, TokenLimit: item.TokenLimit})
	}
	sort.Slice(overrides, func(i, j int) bool { return overrides[i].UserID < overrides[j].UserID })
	return Policy{Enabled: in.Enabled, Mode: mode, Period: period, TokenLimit: in.TokenLimit, Overrides: overrides}, nil
}
