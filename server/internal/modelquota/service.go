package modelquota

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Service reads and writes quota policies and measures workspace-billed model usage.
type Service struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// New builds the quota service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, now: func() time.Time { return time.Now().UTC() }}
}

// Querier is satisfied by the pool and by a transaction so claim-time checks can share a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SetNow overrides the clock used for measurement windows in tests.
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

// Save validates and replaces the policy and its per-member limits, dropping overrides for former members.
func (s *Service) Save(ctx context.Context, workspaceID, actorID string, in Write, meta identity.RequestMeta) (Policy, error) {
	policy, err := normalize(in)
	if err != nil {
		return Policy{}, err
	}
	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if len(policy.Overrides) > 0 {
			members, err := memberNames(ctx, tx, workspaceID)
			if err != nil {
				return err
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

		batch := &pgx.Batch{}
		batch.Queue(`
			INSERT INTO workspace_model_quotas (workspace_id, enabled, mode, period, token_limit, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (workspace_id) DO UPDATE SET
				enabled = EXCLUDED.enabled, mode = EXCLUDED.mode, period = EXCLUDED.period,
				token_limit = EXCLUDED.token_limit, updated_by = EXCLUDED.updated_by,
				updated_at = now()`,
			workspaceID, policy.Enabled, policy.Mode, policy.Period, policy.TokenLimit, actorID)
		batch.Queue(`DELETE FROM workspace_model_quota_members WHERE workspace_id = $1`, workspaceID)
		for _, item := range policy.Overrides {
			batch.Queue(`
				INSERT INTO workspace_model_quota_members (workspace_id, user_id, token_limit)
				VALUES ($1, $2, $3)`, workspaceID, item.UserID, item.TokenLimit)
		}
		if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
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
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		if _, ok := err.(v1.APIError); ok {
			return Policy{}, err
		}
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

// buildView merges active members with usage while retaining former members' consumption in totals.
func buildView(policy Policy, window Window, members []MemberUsage, byUser map[string]userUsage, models []ModelUsage) UsageView {
	limits := make(map[string]int64, len(policy.Overrides))
	for _, item := range policy.Overrides {
		limits[item.UserID] = item.TokenLimit
	}
	rows := make([]MemberUsage, 0, len(members)+len(byUser))
	seen := make(map[string]bool, len(members)+len(byUser))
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
				row.Override = true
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
