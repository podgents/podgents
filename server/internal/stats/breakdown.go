package stats

import (
	"context"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// BreakdownDimension is the grouping dimension.
type BreakdownDimension string

const (
	DimensionAgent       BreakdownDimension = "agent"
	DimensionTool        BreakdownDimension = "tool"
	DimensionProject     BreakdownDimension = "project"
	DimensionApp         BreakdownDimension = "app"
	DimensionEnvironment BreakdownDimension = "environment"
)

// ParseBreakdownDimension parses the grouping dimension.
func ParseBreakdownDimension(value string) (BreakdownDimension, error) {
	switch BreakdownDimension(strings.TrimSpace(value)) {
	case DimensionAgent:
		return DimensionAgent, nil
	case DimensionTool:
		return DimensionTool, nil
	case DimensionProject:
		return DimensionProject, nil
	case DimensionApp:
		return DimensionApp, nil
	case DimensionEnvironment:
		return DimensionEnvironment, nil
	}
	return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dimension", "reason": "unsupported"})
}

// Breakdown returns grouped stats by dimension.
// Total comes from raw records and need not equal the sum of rows.
func (s *Service) Breakdown(ctx context.Context, workspaceID string, viewer Viewer, filter Filter,
	dimension BreakdownDimension) (Breakdown, error) {
	if err := validateWindow(filter); err != nil {
		return Breakdown{}, err
	}
	dScope, restricted, appIDs := deliveryScope(viewer)
	breakdown := Breakdown{
		Range:     Range{From: filter.From.UTC(), To: filter.To.UTC()},
		Filters:   filterView(filter),
		Dimension: string(dimension),
		Scope:     Scope{Runs: ScopeRunsMemberVisible, Delivery: dScope},
		Rows:      []BreakdownRow{},
	}
	total, err := s.runsSection(ctx, workspaceID, viewer, filter)
	if err != nil {
		return Breakdown{}, err
	}
	breakdown.Total = total

	switch dimension {
	case DimensionAgent, DimensionProject, DimensionTool:
		rows, err := s.runBreakdown(ctx, workspaceID, viewer, filter, dimension)
		if err != nil {
			return Breakdown{}, err
		}
		breakdown.Rows = rows
	case DimensionApp, DimensionEnvironment:
		if dScope == ScopeNoAppAccess {
			breakdown.Completeness = CompletenessMissing
			return breakdown, nil
		}
		rows, err := s.releaseBreakdown(ctx, workspaceID, filter, dimension, restricted, appIDs)
		if err != nil {
			return Breakdown{}, err
		}
		breakdown.Rows = rows
	}
	breakdown.Completeness = mergeCompleteness(CompletenessComplete, total.Tokens.Completeness)
	return breakdown, nil
}

func (s *Service) runBreakdown(ctx context.Context, workspaceID string, viewer Viewer, filter Filter,
	dimension BreakdownDimension) ([]BreakdownRow, error) {
	scope, args, workspace := runsScope(workspaceID, viewer, filter)

	if dimension == DimensionTool {
		query := `WITH scoped AS (` + scope + `),
		joined AS (
		    SELECT a.tool AS key, s.id, s.state, a.usage
		    FROM scoped s
		    JOIN run_attempts a ON a.workspace_id = ` + workspace + ` AND a.run_id = s.id
		)
		SELECT key, '',
		       count(DISTINCT id),
		       count(DISTINCT id) FILTER (WHERE state = 'succeeded'),
		       count(DISTINCT id) FILTER (WHERE state = 'failed'),
		       count(DISTINCT id) FILTER (WHERE state = 'unknown'),
		       count(DISTINCT id) FILTER (WHERE state IN ('queued', 'leased', 'running', 'waiting')),
		       ` + tokenRollupSelectSQL + `
		FROM joined
		GROUP BY key
		ORDER BY count(DISTINCT id) DESC, key ASC`
		return s.scanRunBreakdown(ctx, query, args)
	}

	var keyExpr, nameCol, nameJoin string
	switch dimension {
	case DimensionAgent:
		keyExpr = "s.agent_id::text"
		nameCol = "ag.name"
		nameJoin = "LEFT JOIN agents ag ON ag.workspace_id = " + workspace + " AND ag.id = s.agent_id"
	case DimensionProject:
		keyExpr = "coalesce(s.project_id::text, 'unassigned')"
		nameCol = "pj.name"
		nameJoin = "LEFT JOIN projects pj ON pj.workspace_id = " + workspace + " AND pj.id = s.project_id"
	}

	query := `WITH scoped AS (` + scope + `),
	joined AS (
	    SELECT ` + keyExpr + ` AS key, s.id, s.state, ` + nameCol + ` AS name
	    FROM scoped s
	    ` + nameJoin + `
	),
	attempts AS (
	    SELECT ` + keyExpr + ` AS key, a.usage
	    FROM scoped s
	    ` + nameJoin + `
	    JOIN run_attempts a ON a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	),
	token_rollup AS (
	    SELECT key, ` + tokenRollupSelectSQL + `
	    FROM attempts
	    GROUP BY key
	)
	SELECT j.key, coalesce(max(j.name), ''),
	       count(DISTINCT j.id),
	       count(DISTINCT j.id) FILTER (WHERE j.state = 'succeeded'),
	       count(DISTINCT j.id) FILTER (WHERE j.state = 'failed'),
	       count(DISTINCT j.id) FILTER (WHERE j.state = 'unknown'),
	       count(DISTINCT j.id) FILTER (WHERE j.state IN ('queued', 'leased', 'running', 'waiting')),
	       coalesce(sum(r.attempts), 0),
	       coalesce(sum(r.usage_samples), 0),
	       sum(r.input_tokens), sum(r.output_tokens),
	       sum(r.cache_read), sum(r.cache_creation),
	       coalesce(sum(r.input_missing), 0), coalesce(sum(r.output_missing), 0)
	FROM joined j
	LEFT JOIN token_rollup r ON r.key = j.key
	GROUP BY j.key
	ORDER BY count(DISTINCT j.id) DESC, j.key ASC`
	return s.scanRunBreakdown(ctx, query, args)
}

func (s *Service) scanRunBreakdown(ctx context.Context, query string, args []any) ([]BreakdownRow, error) {
	out, err := sqlkit.QueryAllCap(ctx, s.pool, 8, query, func(sc sqlkit.Scanner) (BreakdownRow, error) {
		var (
			row                                                 BreakdownRow
			attempts, usageSamples, inputMissing, outputMissing int
			input, output, cacheRead, cacheCreation             *float64
		)
		if err := sc.Scan(&row.Key, &row.Name, &row.Runs, &row.Succeeded, &row.Failed, &row.Unknown,
			&row.InFlight, &attempts, &usageSamples, &input, &output, &cacheRead, &cacheCreation,
			&inputMissing, &outputMissing); err != nil {
			return BreakdownRow{}, err
		}
		row.Terminal = row.Succeeded + row.Failed + row.Unknown
		row.SuccessRate = successRate(row.Succeeded, row.Terminal)
		row.Tokens = tokensFromAggregates(attempts, usageSamples, input, output, cacheRead, cacheCreation,
			inputMissing, outputMissing)
		return row, nil
	}, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

func (s *Service) releaseBreakdown(ctx context.Context, workspaceID string, filter Filter,
	dimension BreakdownDimension, restricted bool, appIDs []string) ([]BreakdownRow, error) {
	scope, args := releasesScope(workspaceID, filter, restricted, appIDs)
	var keyExpr, nameJoin, nameExpr string
	if dimension == DimensionApp {
		keyExpr = "rel.app_id::text"
		nameJoin = "LEFT JOIN apps ap ON ap.workspace_id = $1 AND ap.id = rel.app_id"
		nameExpr = "coalesce(max(ap.name), '')"
	} else {
		keyExpr = "rel.environment_id::text"
		nameJoin = "LEFT JOIN environments en ON en.workspace_id = $1 AND en.id = rel.environment_id"
		nameExpr = "coalesce(max(en.name), '')"
	}
	query := `WITH scoped AS (` + scope + `)
	SELECT ` + keyExpr + ` AS key, ` + nameExpr + ` AS name,
	       count(*),
	       count(*) FILTER (WHERE rel.state = 'succeeded'),
	       count(*) FILTER (WHERE rel.state IN ('partial', 'failed')),
	       count(*) FILTER (WHERE rel.state IN ('created', 'deploying')),
	       count(*) FILTER (WHERE rel.intent = 'rollback')
	FROM scoped rel
	` + nameJoin + `
	GROUP BY key
	ORDER BY count(*) DESC, key ASC`
	out, err := sqlkit.QueryAllCap(ctx, s.pool, 8, query, func(sc sqlkit.Scanner) (BreakdownRow, error) {
		var row BreakdownRow
		if err := sc.Scan(&row.Key, &row.Name, &row.Releases, &row.Succeeded, &row.Failed,
			&row.InFlight, &row.Rollbacks); err != nil {
			return BreakdownRow{}, err
		}
		row.Terminal = row.Succeeded + row.Failed
		row.SuccessRate = successRate(row.Succeeded, row.Terminal)
		row.Tokens = Tokens{Completeness: CompletenessComplete}
		return row, nil
	}, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}
