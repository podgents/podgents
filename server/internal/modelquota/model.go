// Package modelquota caps workspace-billed model usage per workspace and per member.
//
// Usage is read from attempts that ran through the workspace model service (the official runtime
// and the local runtime's Pi shipped with the desktop app), which is where workspace-billed tokens
// are consumed; a tool the user installed keeps its own account and is not counted. Nothing is
// pre-aggregated, so a limit always reflects the same facts the statistics show.
//
// Rules:
//   - Windows are rolling (24 hours / 7 days / 30 days) and end at the measured instant: a limit
//     never resets at a local midnight, and two viewers in different offsets see the same period.
//   - A zero limit means unlimited. In per_member mode a member override replaces the policy
//     limit; it is never added to it. In shared mode one pool covers every member and overrides
//     do not apply.
//   - Missing usage is not zero: attempts without a usage report still count as requests but add
//     no tokens, and the view exposes how many attempts reported usage.
package modelquota

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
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

// MaxTokenLimit keeps a limit inside bigint and inside what a token counter can plausibly reach.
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

// Write is the save input; overrides replace the stored set. Limits for users who are no longer
// workspace members are dropped: they cannot start runs any more, so a stale row must not block
// saving the rest of the policy.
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
	// UsageSamples counts attempts that reported usage; a smaller value than Attempts means the
	// token sums cover only part of the work.
	UsageSamples int64 `json:"usage_samples"`
}

// MemberUsage is one member's usage and the limit that currently applies to them.
type MemberUsage struct {
	UserID       string `json:"user_id"`
	Name         string `json:"name"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	Attempts     int64  `json:"attempts"`
	UsageSamples int64  `json:"usage_samples"`
	// TokenLimit is the effective per-member cap; 0 means unlimited or not applicable (shared).
	TokenLimit int64 `json:"token_limit"`
	// Override reports that TokenLimit comes from a per-member exception.
	Override bool `json:"override"`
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

// Detail is the machine-readable explanation stored as a run's failure detail.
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

// normalize validates a write and returns a comparable policy.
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
	seen := map[string]bool{}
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

// Service reads and writes quota policies and measures workspace-billed model usage.
type Service struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// New builds the service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, now: func() time.Time { return time.Now().UTC() }}
}

// Querier is satisfied by the pool and by a transaction, so a claim can check the limit in its
// own transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SetNow lets tests pin the measurement instant.
func (s *Service) SetNow(now func() time.Time) { s.now = now }

// Get returns the stored policy, or disabled defaults when none was saved.
func (s *Service) Get(ctx context.Context, workspaceID string) (Policy, error) {
	policy, err := readPolicy(ctx, s.pool, workspaceID)
	if err != nil {
		return Policy{}, err
	}
	overrides, err := readOverrides(ctx, s.pool, workspaceID)
	if err != nil {
		return Policy{}, err
	}
	policy.Overrides = overrides
	return policy, nil
}

// Save validates and replaces the policy and its per-member limits. A limit for a user who left
// the workspace is dropped; the response carries the cleaned set.
func (s *Service) Save(ctx context.Context, workspaceID, actorID string, in Write, meta identity.RequestMeta) (Policy, error) {
	policy, err := normalize(in)
	if err != nil {
		return Policy{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if len(policy.Overrides) > 0 {
		members, err := memberNames(ctx, tx, workspaceID)
		if err != nil {
			return Policy{}, err
		}
		active := make(map[string]bool, len(members))
		for _, member := range members {
			active[member.ID] = true
		}
		kept := make([]Override, 0, len(policy.Overrides))
		for _, item := range policy.Overrides {
			if active[item.UserID] {
				kept = append(kept, item)
			}
		}
		policy.Overrides = kept
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_model_quotas (workspace_id, enabled, mode, period, token_limit, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (workspace_id) DO UPDATE SET
			enabled = EXCLUDED.enabled, mode = EXCLUDED.mode, period = EXCLUDED.period,
			token_limit = EXCLUDED.token_limit, updated_by = EXCLUDED.updated_by,
			updated_at = now()`,
		workspaceID, policy.Enabled, policy.Mode, policy.Period, policy.TokenLimit, actorID); err != nil {
		return Policy{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspace_model_quota_members WHERE workspace_id = $1`, workspaceID); err != nil {
		return Policy{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	for _, item := range policy.Overrides {
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_model_quota_members (workspace_id, user_id, token_limit)
			VALUES ($1, $2, $3)`, workspaceID, item.UserID, item.TokenLimit); err != nil {
			return Policy{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.model_quota.save", TargetKind: "workspace", TargetID: workspaceID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"enabled": policy.Enabled, "mode": policy.Mode, "period": policy.Period,
			"token_limit": policy.TokenLimit, "overrides": len(policy.Overrides),
		},
	}); err != nil {
		return Policy{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Policy{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID)
}

// Usage returns the current policy and the usage it measures.
func (s *Service) Usage(ctx context.Context, workspaceID string) (UsageView, error) {
	policy, err := s.Get(ctx, workspaceID)
	if err != nil {
		return UsageView{}, err
	}
	window, err := WindowFor(policy.Period, s.now())
	if err != nil {
		return UsageView{}, err
	}
	members, err := memberNames(ctx, s.pool, workspaceID)
	if err != nil {
		return UsageView{}, err
	}
	byUser, err := usageByUser(ctx, s.pool, workspaceID, window)
	if err != nil {
		return UsageView{}, err
	}
	models, err := usageByModel(ctx, s.pool, workspaceID, window)
	if err != nil {
		return UsageView{}, err
	}

	memberRows := make([]MemberUsage, 0, len(members))
	for _, member := range members {
		memberRows = append(memberRows, MemberUsage{UserID: member.ID, Name: member.Name})
	}
	return buildView(policy, window, memberRows, byUser, models), nil
}

// buildView merges active members with usage, keeping former members' consumption in the totals
// so the table adds up to what the workspace actually spent.
func buildView(policy Policy, window Window, members []MemberUsage, byUser map[string]userUsage, models []ModelUsage) UsageView {
	limits := map[string]int64{}
	overridden := map[string]bool{}
	for _, item := range policy.Overrides {
		limits[item.UserID] = item.TokenLimit
		overridden[item.UserID] = true
	}
	rows := make([]MemberUsage, 0, len(members)+len(byUser))
	seen := map[string]bool{}
	appendMember := func(userID, name string, usage userUsage) {
		if seen[userID] {
			return
		}
		seen[userID] = true
		row := MemberUsage{
			UserID: userID, Name: name,
			InputTokens: usage.input, OutputTokens: usage.output, TotalTokens: usage.input + usage.output,
			Attempts: usage.attempts, UsageSamples: usage.samples,
		}
		if policy.Mode == ModePerMember {
			row.TokenLimit = policy.TokenLimit
			if limit, ok := limits[userID]; ok {
				row.TokenLimit = limit
				row.Override = overridden[userID]
			}
		}
		rows = append(rows, row)
	}
	for _, member := range members {
		appendMember(member.UserID, member.Name, byUser[member.UserID])
	}
	for userID, usage := range byUser {
		appendMember(userID, usage.name, usage)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].TotalTokens != rows[j].TotalTokens {
			return rows[i].TotalTokens > rows[j].TotalTokens
		}
		return rows[i].Name < rows[j].Name
	})

	view := UsageView{Policy: policy, Window: window, Members: rows, Models: models}
	for _, row := range rows {
		view.Totals.InputTokens += row.InputTokens
		view.Totals.OutputTokens += row.OutputTokens
		view.Totals.Attempts += row.Attempts
		view.Totals.UsageSamples += row.UsageSamples
	}
	view.Totals.TotalTokens = view.Totals.InputTokens + view.Totals.OutputTokens
	return view
}

// Check decides whether a new bundled-Pi run for userID may start at the given instant.
func (s *Service) Check(ctx context.Context, q Querier, workspaceID, userID string, at time.Time) (Decision, error) {
	policy, err := readPolicy(ctx, q, workspaceID)
	if err != nil {
		return Decision{}, err
	}
	if !policy.Enabled {
		return Decision{}, nil
	}
	window, err := WindowFor(policy.Period, at)
	if err != nil {
		return Decision{}, err
	}
	decision := Decision{Mode: policy.Mode, Period: policy.Period, WindowFrom: window.From}
	if policy.Mode == ModeShared {
		used, err := sumTokens(ctx, q, workspaceID, "", window)
		if err != nil {
			return Decision{}, err
		}
		decision.Used, decision.Limit = used, policy.TokenLimit
	} else {
		limit := policy.TokenLimit
		override, found, err := readOverride(ctx, q, workspaceID, userID)
		if err != nil {
			return Decision{}, err
		}
		if found {
			limit = override
		}
		used, err := sumTokens(ctx, q, workspaceID, userID, window)
		if err != nil {
			return Decision{}, err
		}
		decision.Used, decision.Limit = used, limit
	}
	decision.Blocked = decision.Limit > 0 && decision.Used >= decision.Limit
	return decision, nil
}
