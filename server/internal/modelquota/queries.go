package modelquota

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type memberInfo struct {
	ID   string
	Name string
}

type userUsage struct {
	name     string
	input    int64
	output   int64
	attempts int64
	samples  int64
}

// readQuerier adapts the exported read-only Querier interface to sqlkit.Querier.
type readQuerier struct{ Querier }

func (readQuerier) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("read-only querier")
}

// readPolicy returns the stored policy; a workspace without one is disabled with defaults.
func readPolicy(ctx context.Context, q Querier, workspaceID string) (Policy, error) {
	policy := Policy{Mode: ModePerMember, Period: PeriodMonth}
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		SELECT enabled, mode, period, token_limit, updated_at
		FROM workspace_model_quotas WHERE workspace_id = $1`, workspaceID,
	).Scan(&policy.Enabled, &policy.Mode, &policy.Period, &policy.TokenLimit, &updatedAt)
	if sqlkit.IsNotFound(err) {
		return policy, nil
	}
	if err != nil {
		return Policy{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	formatted := updatedAt.UTC().Format(time.RFC3339)
	policy.UpdatedAt = &formatted
	return policy, nil
}

// readOverrides returns stored per-member limits ordered by user_id.
func readOverrides(ctx context.Context, q Querier, workspaceID string) ([]Override, error) {
	overrides, err := sqlkit.QueryAllCap(ctx, readQuerier{q}, 4, `
		SELECT user_id::text, token_limit FROM workspace_model_quota_members
		WHERE workspace_id = $1 ORDER BY user_id`,
		func(s sqlkit.Scanner) (Override, error) {
			var item Override
			err := s.Scan(&item.UserID, &item.TokenLimit)
			return item, err
		}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return overrides, nil
}

// readOverride returns one member's exception limit if present.
func readOverride(ctx context.Context, q Querier, workspaceID, userID string) (int64, bool, error) {
	limit, err := sqlkit.QueryScalar[int64](ctx, readQuerier{q}, `
		SELECT token_limit FROM workspace_model_quota_members
		WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID)
	if sqlkit.IsNotFound(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return limit, true, nil
}

// memberNames lists active workspace members for zero-usage rows and override validation.
func memberNames(ctx context.Context, q Querier, workspaceID string) ([]memberInfo, error) {
	members, err := sqlkit.QueryAllCap(ctx, readQuerier{q}, 8, `
		SELECT m.user_id::text, u.display_name
		FROM workspace_members m
		JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = $1 AND m.removed_at IS NULL
		ORDER BY u.display_name, m.user_id`,
		func(s sqlkit.Scanner) (memberInfo, error) {
			var item memberInfo
			err := s.Scan(&item.ID, &item.Name)
			return item, err
		}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return members, nil
}

// usageByUser aggregates workspace-billed attempts by origin user within window.
func usageByUser(ctx context.Context, q Querier, workspaceID string, window Window) (map[string]userUsage, error) {
	out, err := sqlkit.QueryMap(ctx, readQuerier{q}, `
		SELECT r.origin_user_id::text, u.display_name,
		       count(*),
		       count(*) FILTER (WHERE a.usage IS NOT NULL
		                        AND coalesce(a.usage ->> 'completeness', 'missing') <> 'missing'),
		       coalesce(sum(CASE WHEN jsonb_typeof(a.usage -> 'input_tokens') = 'number'
		                         THEN (a.usage ->> 'input_tokens')::bigint END), 0),
		       coalesce(sum(CASE WHEN jsonb_typeof(a.usage -> 'output_tokens') = 'number'
		                         THEN (a.usage ->> 'output_tokens')::bigint END), 0)
		FROM run_attempts a
		JOIN runs r ON r.workspace_id = a.workspace_id AND r.id = a.run_id
		JOIN users u ON u.id = r.origin_user_id
		WHERE a.workspace_id = $1 AND a.created_at >= $2 AND a.created_at < $3 AND a.model_service
		GROUP BY r.origin_user_id, u.display_name`,
		func(s sqlkit.Scanner) (string, userUsage, error) {
			var userID string
			var usage userUsage
			err := s.Scan(&userID, &usage.name, &usage.attempts, &usage.samples, &usage.input, &usage.output)
			return userID, usage, err
		}, workspaceID, window.From, window.To)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// usageByModel aggregates workspace-billed attempts by model within window.
func usageByModel(ctx context.Context, q Querier, workspaceID string, window Window) ([]ModelUsage, error) {
	out, err := sqlkit.QueryAllCap(ctx, readQuerier{q}, 8, `
		SELECT a.model,
		       count(*),
		       count(*) FILTER (WHERE a.usage IS NOT NULL
		                        AND coalesce(a.usage ->> 'completeness', 'missing') <> 'missing'),
		       coalesce(sum(CASE WHEN jsonb_typeof(a.usage -> 'input_tokens') = 'number'
		                         THEN (a.usage ->> 'input_tokens')::bigint END), 0),
		       coalesce(sum(CASE WHEN jsonb_typeof(a.usage -> 'output_tokens') = 'number'
		                         THEN (a.usage ->> 'output_tokens')::bigint END), 0)
		FROM run_attempts a
		WHERE a.workspace_id = $1 AND a.created_at >= $2 AND a.created_at < $3 AND a.model_service
		GROUP BY a.model`,
		func(s sqlkit.Scanner) (ModelUsage, error) {
			var item ModelUsage
			if err := s.Scan(&item.Model, &item.Attempts, &item.UsageSamples, &item.InputTokens, &item.OutputTokens); err != nil {
				return ModelUsage{}, err
			}
			item.TotalTokens = item.InputTokens + item.OutputTokens
			return item, nil
		}, workspaceID, window.From, window.To)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	sortModels(out)
	return out, nil
}

// sumTokens sums input and output tokens of workspace-billed attempts in window; empty userID measures the workspace.
func sumTokens(ctx context.Context, q Querier, workspaceID, userID string, window Window) (int64, error) {
	w := sqlkit.NewWhere().
		And("a.workspace_id = ?", workspaceID).
		And("a.created_at >= ?", window.From).
		And("a.created_at < ?", window.To).
		And("a.model_service")
	if userID != "" {
		w.And("r.origin_user_id = ?", userID)
	}
	query := `
		SELECT coalesce(sum(
		         CASE WHEN jsonb_typeof(a.usage -> 'input_tokens') = 'number'
		              THEN (a.usage ->> 'input_tokens')::bigint ELSE 0 END +
		         CASE WHEN jsonb_typeof(a.usage -> 'output_tokens') = 'number'
		              THEN (a.usage ->> 'output_tokens')::bigint ELSE 0 END), 0)
		FROM run_attempts a
		JOIN runs r ON r.workspace_id = a.workspace_id AND r.id = a.run_id
		` + w.Clause()
	total, err := sqlkit.QueryScalar[int64](ctx, readQuerier{q}, query, w.Args()...)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total, nil
}

func sortModels(items []ModelUsage) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].TotalTokens != items[j].TotalTokens {
			return items[i].TotalTokens > items[j].TotalTokens
		}
		return items[i].Model < items[j].Model
	})
}
