package modelquota

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// memberInfo is one active workspace member shown in the usage table.
type memberInfo struct {
	ID   string
	Name string
}

// userUsage is the raw aggregate for one origin user.
type userUsage struct {
	name     string
	input    int64
	output   int64
	attempts int64
	samples  int64
}

// readPolicy returns the stored policy; a workspace without one is disabled with defaults.
func readPolicy(ctx context.Context, q Querier, workspaceID string) (Policy, error) {
	policy := Policy{Mode: ModePerMember, Period: PeriodMonth}
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		SELECT enabled, mode, period, token_limit, updated_at
		FROM workspace_model_quotas WHERE workspace_id = $1`, workspaceID,
	).Scan(&policy.Enabled, &policy.Mode, &policy.Period, &policy.TokenLimit, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return policy, nil
	}
	if err != nil {
		return Policy{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	formatted := updatedAt.UTC().Format(time.RFC3339)
	policy.UpdatedAt = &formatted
	return policy, nil
}

// readOverrides returns the stored per-member limits ordered by member.
func readOverrides(ctx context.Context, q Querier, workspaceID string) ([]Override, error) {
	rows, err := q.Query(ctx, `
		SELECT user_id::text, token_limit FROM workspace_model_quota_members
		WHERE workspace_id = $1 ORDER BY user_id`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	overrides := make([]Override, 0, 4)
	for rows.Next() {
		var item Override
		if err := rows.Scan(&item.UserID, &item.TokenLimit); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		overrides = append(overrides, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return overrides, nil
}

// readOverride returns one member's exception, if any.
func readOverride(ctx context.Context, q Querier, workspaceID, userID string) (int64, bool, error) {
	var limit int64
	err := q.QueryRow(ctx, `
		SELECT token_limit FROM workspace_model_quota_members
		WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID).Scan(&limit)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return limit, true, nil
}

// memberNames lists active members so the table can show zero usage rows and validate overrides.
func memberNames(ctx context.Context, q Querier, workspaceID string) ([]memberInfo, error) {
	rows, err := q.Query(ctx, `
		SELECT m.user_id::text, u.display_name
		FROM workspace_members m
		JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = $1 AND m.removed_at IS NULL
		ORDER BY u.display_name, m.user_id`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	members := make([]memberInfo, 0, 8)
	for rows.Next() {
		var item memberInfo
		if err := rows.Scan(&item.ID, &item.Name); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		members = append(members, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return members, nil
}

// usageByUser aggregates workspace-billed attempts by the user who started the work.
func usageByUser(ctx context.Context, q Querier, workspaceID string, window Window) (map[string]userUsage, error) {
	rows, err := q.Query(ctx, `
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
		GROUP BY r.origin_user_id, u.display_name`, workspaceID, window.From, window.To)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := map[string]userUsage{}
	for rows.Next() {
		var (
			userID string
			usage  userUsage
		)
		if err := rows.Scan(&userID, &usage.name, &usage.attempts, &usage.samples, &usage.input, &usage.output); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		out[userID] = usage
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// usageByModel aggregates workspace-billed attempts by the model the attempt actually ran.
func usageByModel(ctx context.Context, q Querier, workspaceID string, window Window) ([]ModelUsage, error) {
	rows, err := q.Query(ctx, `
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
		GROUP BY a.model`, workspaceID, window.From, window.To)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]ModelUsage, 0, 8)
	for rows.Next() {
		var item ModelUsage
		if err := rows.Scan(&item.Model, &item.Attempts, &item.UsageSamples, &item.InputTokens, &item.OutputTokens); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		item.TotalTokens = item.InputTokens + item.OutputTokens
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	// Largest consumer first; ties keep the model id stable for a stable table.
	sortModels(out)
	return out, nil
}

// sumTokens adds input and output tokens of workspace-billed attempts in the window; an empty userID
// measures the whole workspace.
func sumTokens(ctx context.Context, q Querier, workspaceID, userID string, window Window) (int64, error) {
	query := `
		SELECT coalesce(sum(
		         CASE WHEN jsonb_typeof(a.usage -> 'input_tokens') = 'number'
		              THEN (a.usage ->> 'input_tokens')::bigint ELSE 0 END +
		         CASE WHEN jsonb_typeof(a.usage -> 'output_tokens') = 'number'
		              THEN (a.usage ->> 'output_tokens')::bigint ELSE 0 END), 0)
		FROM run_attempts a
		JOIN runs r ON r.workspace_id = a.workspace_id AND r.id = a.run_id
		WHERE a.workspace_id = $1 AND a.created_at >= $2 AND a.created_at < $3 AND a.model_service`
	args := []any{workspaceID, window.From, window.To}
	if userID != "" {
		query += ` AND r.origin_user_id = $4`
		args = append(args, userID)
	}
	var total int64
	if err := q.QueryRow(ctx, query, args...).Scan(&total); err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total, nil
}

// sortModels orders models by total tokens, then by id for a stable table.
func sortModels(items []ModelUsage) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].TotalTokens != items[j].TotalTokens {
			return items[i].TotalTokens > items[j].TotalTokens
		}
		return items[i].Model < items[j].Model
	})
}
