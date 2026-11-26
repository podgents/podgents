package stats

import (
	"context"
	"fmt"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// BucketUnit is the time bucket granularity.
type BucketUnit string

const (
	// BucketDay buckets by calendar day in the display timezone (a DST day may be 23/25 hours).
	BucketDay BucketUnit = "day"
	// BucketHour buckets by hour in the display timezone.
	BucketHour BucketUnit = "hour"
)

// ParseBucketUnit parses the bucket granularity; defaults to day.
func ParseBucketUnit(value string) (BucketUnit, error) {
	switch BucketUnit(strings.TrimSpace(value)) {
	case "", BucketDay:
		return BucketDay, nil
	case BucketHour:
		return BucketHour, nil
	}
	return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "bucket", "reason": "unsupported"})
}

func (u BucketUnit) truncate(at time.Time, loc *time.Location) time.Time {
	local := at.In(loc)
	if u == BucketHour {
		return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, loc)
	}
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
}

func (u BucketUnit) next(at time.Time) time.Time {
	if u == BucketHour {
		return at.AddDate(0, 0, 0).Add(time.Hour)
	}
	return at.AddDate(0, 0, 1)
}

func (u BucketUnit) labelLayout() string {
	if u == BucketHour {
		return `YYYY-MM-DD"T"HH24:00`
	}
	return "YYYY-MM-DD"
}

func (u BucketUnit) parseLayout() string {
	if u == BucketHour {
		return "2006-01-02T15:04"
	}
	return "2006-01-02"
}

// bucketKeys generates all keys in [from, to) bucketed by loc, so empty buckets still return real zeros.
func (u BucketUnit) bucketKeys(from, to time.Time, loc *time.Location) []time.Time {
	start := u.truncate(from, loc)
	keys := make([]time.Time, 0, 32)
	for at := start; at.Before(to); at = u.next(at) {
		keys = append(keys, at)
		if len(keys) > 1000 {
			// Safety cap: at most 1000 hour buckets (~41 days); callers should switch to day beyond that.
			break
		}
	}
	return keys
}

// TimeSeries returns run and usage series bucketed by display timezone.
func (s *Service) TimeSeries(ctx context.Context, workspaceID string, viewer Viewer, filter Filter,
	unit BucketUnit, loc *time.Location) (Series, error) {
	if err := validateWindow(filter); err != nil {
		return Series{}, err
	}
	if loc == nil {
		loc = time.UTC
	}
	series := Series{
		Range:    Range{From: filter.From.UTC(), To: filter.To.UTC()},
		Filters:  filterView(filter),
		Timezone: loc.String(),
		Bucket:   string(unit),
		Buckets:  []Bucket{},
	}
	scope, args, workspace := runsScope(workspaceID, viewer, filter)
	timezone := "$" + fmt.Sprint(len(args)+1)
	args = append(args, loc.String())
	labelExpr := "to_char(date_trunc('" + string(unit) + "', s.created_at AT TIME ZONE " + timezone +
		"), '" + unit.labelLayout() + "')"

	runQuery := `WITH scoped AS (` + scope + `)
	SELECT ` + labelExpr + ` AS bucket,
	       count(*),
	       count(*) FILTER (WHERE state = 'succeeded'),
	       count(*) FILTER (WHERE state = 'failed'),
	       count(*) FILTER (WHERE state IN ('queued', 'leased', 'running', 'waiting'))
	FROM scoped s
	GROUP BY bucket`
	type bucketCounts struct {
		runs, succeeded, failed, inFlight int
	}
	counts := map[string]bucketCounts{}
	rows, err := s.pool.Query(ctx, runQuery, args...)
	if err != nil {
		return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for rows.Next() {
		var label string
		var item bucketCounts
		if err := rows.Scan(&label, &item.runs, &item.succeeded, &item.failed, &item.inFlight); err != nil {
			rows.Close()
			return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		counts[label] = item
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	tokenQuery := `WITH scoped AS (` + scope + `),
	attempts AS (
	    SELECT a.usage, ` + labelExpr + ` AS bucket
	    FROM scoped s
	    JOIN run_attempts a ON a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	)
	SELECT bucket,
	       count(*),
	       count(*) FILTER (WHERE usage IS NOT NULL
	                        AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'),
	       sum(CASE WHEN jsonb_typeof(usage -> 'input_tokens') = 'number'
	                THEN (usage ->> 'input_tokens')::numeric END),
	       sum(CASE WHEN jsonb_typeof(usage -> 'output_tokens') = 'number'
	                THEN (usage ->> 'output_tokens')::numeric END),
	       sum(CASE WHEN jsonb_typeof(usage -> 'cache_read_tokens') = 'number'
	                THEN (usage ->> 'cache_read_tokens')::numeric END),
	       sum(CASE WHEN jsonb_typeof(usage -> 'cache_creation_tokens') = 'number'
	                THEN (usage ->> 'cache_creation_tokens')::numeric END),
	       count(*) FILTER (WHERE usage IS NOT NULL
	                        AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	                        AND jsonb_typeof(usage -> 'input_tokens') <> 'number'),
	       count(*) FILTER (WHERE usage IS NOT NULL
	                        AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	                        AND jsonb_typeof(usage -> 'output_tokens') <> 'number')
	FROM attempts
	GROUP BY bucket`
	type tokenAggregate struct {
		attempts, usageSamples, inputMissing, outputMissing int
		input, output, cacheRead, cacheCreation             *float64
	}
	tokens := map[string]tokenAggregate{}
	tokenRows, err := s.pool.Query(ctx, tokenQuery, args...)
	if err != nil {
		return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for tokenRows.Next() {
		var label string
		var item tokenAggregate
		if err := tokenRows.Scan(&label, &item.attempts, &item.usageSamples,
			&item.input, &item.output, &item.cacheRead, &item.cacheCreation,
			&item.inputMissing, &item.outputMissing); err != nil {
			tokenRows.Close()
			return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		tokens[label] = item
	}
	tokenRows.Close()
	if err := tokenRows.Err(); err != nil {
		return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	completeness := CompletenessComplete
	for _, key := range unit.bucketKeys(filter.From, filter.To, loc) {
		label := key.Format(unit.parseLayout())
		item := counts[label]
		tokenItem := tokens[label]
		bucket := Bucket{
			Start:     key.UTC(),
			End:       unit.next(key).UTC(),
			Label:     key.Format(unit.parseLayout()),
			Runs:      item.runs,
			Succeeded: item.succeeded,
			Failed:    item.failed,
			InFlight:  item.inFlight,
			Tokens: tokensFromAggregates(tokenItem.attempts, tokenItem.usageSamples,
				tokenItem.input, tokenItem.output, tokenItem.cacheRead, tokenItem.cacheCreation,
				tokenItem.inputMissing, tokenItem.outputMissing),
			Completeness: CompletenessComplete,
		}
		bucket.Completeness = bucket.Tokens.Completeness
		completeness = mergeCompleteness(completeness, bucket.Completeness)
		series.Buckets = append(series.Buckets, bucket)
	}
	series.Completeness = completeness
	return series, nil
}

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
//
// Note: total comes from raw records (an app in multiple projects counts once) and need not equal the sum of rows;
// the UI must not present the row sum as the workspace total.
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

	// keyExpr is the grouping key (uuid as text, empty project as unassigned); nameCol is the optional name column.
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
	if dimension == DimensionTool {
		// Tool dimension groups by attempt: a run retried across tools counts once per tool row,
		// while the workspace total still counts distinct runs (see Breakdown docs).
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
		       count(*),
		       count(*) FILTER (WHERE usage IS NOT NULL
		                        AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'),
		       sum(CASE WHEN jsonb_typeof(usage -> 'input_tokens') = 'number'
		                THEN (usage ->> 'input_tokens')::numeric END),
		       sum(CASE WHEN jsonb_typeof(usage -> 'output_tokens') = 'number'
		                THEN (usage ->> 'output_tokens')::numeric END),
		       sum(CASE WHEN jsonb_typeof(usage -> 'cache_read_tokens') = 'number'
		                THEN (usage ->> 'cache_read_tokens')::numeric END),
		       sum(CASE WHEN jsonb_typeof(usage -> 'cache_creation_tokens') = 'number'
		                THEN (usage ->> 'cache_creation_tokens')::numeric END),
		       count(*) FILTER (WHERE usage IS NOT NULL
		                        AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
		                        AND jsonb_typeof(usage -> 'input_tokens') <> 'number'),
		       count(*) FILTER (WHERE usage IS NOT NULL
		                        AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
		                        AND jsonb_typeof(usage -> 'output_tokens') <> 'number')
		FROM joined
		GROUP BY key
		ORDER BY count(DISTINCT id) DESC, key ASC`
		return s.scanRunBreakdown(ctx, query, args)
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
	    SELECT key,
	           count(*) AS attempts,
	           count(*) FILTER (WHERE usage IS NOT NULL
	                            AND coalesce(usage ->> 'completeness', 'missing') <> 'missing') AS usage_samples,
	           sum(CASE WHEN jsonb_typeof(usage -> 'input_tokens') = 'number'
	                    THEN (usage ->> 'input_tokens')::numeric END) AS input_tokens,
	           sum(CASE WHEN jsonb_typeof(usage -> 'output_tokens') = 'number'
	                    THEN (usage ->> 'output_tokens')::numeric END) AS output_tokens,
	           sum(CASE WHEN jsonb_typeof(usage -> 'cache_read_tokens') = 'number'
	                    THEN (usage ->> 'cache_read_tokens')::numeric END) AS cache_read,
	           sum(CASE WHEN jsonb_typeof(usage -> 'cache_creation_tokens') = 'number'
	                    THEN (usage ->> 'cache_creation_tokens')::numeric END) AS cache_creation,
	           count(*) FILTER (WHERE usage IS NOT NULL
	                            AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	                            AND jsonb_typeof(usage -> 'input_tokens') <> 'number') AS input_missing,
	           count(*) FILTER (WHERE usage IS NOT NULL
	                            AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	                            AND jsonb_typeof(usage -> 'output_tokens') <> 'number') AS output_missing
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
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]BreakdownRow, 0, 8)
	for rows.Next() {
		var (
			row                                                 BreakdownRow
			attempts, usageSamples, inputMissing, outputMissing int
			input, output, cacheRead, cacheCreation             *float64
		)
		if err := rows.Scan(&row.Key, &row.Name, &row.Runs, &row.Succeeded, &row.Failed, &row.Unknown,
			&row.InFlight, &attempts, &usageSamples, &input, &output, &cacheRead, &cacheCreation,
			&inputMissing, &outputMissing); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		// Denominator matches the overview: unknown is also terminal, keeping success rate honest.
		row.Terminal = row.Succeeded + row.Failed + row.Unknown
		row.SuccessRate = successRate(row.Succeeded, row.Terminal)
		row.Tokens = tokensFromAggregates(attempts, usageSamples, input, output, cacheRead, cacheCreation,
			inputMissing, outputMissing)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

func (s *Service) releaseBreakdown(ctx context.Context, workspaceID string, filter Filter,
	dimension BreakdownDimension, restricted bool, appIDs []string) ([]BreakdownRow, error) {
	scope, args := releasesScope(workspaceID, filter, restricted, appIDs)
	workspace := "$1"
	var keyExpr, nameJoin, nameExpr string
	if dimension == DimensionApp {
		keyExpr = "rel.app_id::text"
		nameJoin = "LEFT JOIN apps ap ON ap.workspace_id = " + workspace + " AND ap.id = rel.app_id"
		nameExpr = "coalesce(max(ap.name), '')"
	} else {
		keyExpr = "rel.environment_id::text"
		nameJoin = "LEFT JOIN environments en ON en.workspace_id = " + workspace +
			" AND en.id = rel.environment_id"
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
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]BreakdownRow, 0, 8)
	for rows.Next() {
		var row BreakdownRow
		if err := rows.Scan(&row.Key, &row.Name, &row.Releases, &row.Succeeded, &row.Failed,
			&row.InFlight, &row.Rollbacks); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		row.Runs = 0
		// Release dimension has no unknown; terminal = succeeded + (partial + failed).
		row.Terminal = row.Succeeded + row.Failed
		row.SuccessRate = successRate(row.Succeeded, row.Terminal)
		row.Tokens = Tokens{Completeness: CompletenessComplete}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// Runs returns the drill-down run list (newest first, keyset pagination).
func (s *Service) Runs(ctx context.Context, workspaceID string, viewer Viewer, filter Filter,
	limit int, cursor string) (RunPage, error) {
	if err := validateWindow(filter); err != nil {
		return RunPage{}, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	cursorAt, cursorID, err := parseCursor(cursor)
	if err != nil {
		return RunPage{}, err
	}
	scope, args, workspace := runsScope(workspaceID, viewer, filter)
	conditions := ""
	if !cursorAt.IsZero() {
		// keyset: strictly forward by (created_at, id), avoiding offset duplicates/skips under concurrent writes.
		atPlaceholder := "$" + fmt.Sprint(len(args)+1)
		idPlaceholder := "$" + fmt.Sprint(len(args)+2)
		args = append(args, cursorAt, cursorID)
		conditions = " WHERE (s.created_at, s.id) < (" + atPlaceholder + ", " + idPlaceholder + "::uuid)"
	}
	limitPlaceholder := "$" + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	query := `WITH scoped AS (` + scope + `)
	SELECT s.id, s.topic_id, s.title, coalesce(s.project_id::text, ''), s.agent_id,
	       coalesce(ag.name, ''), coalesce(tl.tool, ''), s.state, s.result_outcome, s.attempt_count,
	       s.created_at, s.updated_at, wt.ms, du.ms, s.usage
	FROM scoped s
	LEFT JOIN agents ag ON ag.workspace_id = ` + workspace + ` AND ag.id = s.agent_id
	LEFT JOIN LATERAL (
	    SELECT a.tool FROM run_attempts a
	    WHERE a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	    ORDER BY a.attempt_no DESC LIMIT 1
	) tl ON true
	LEFT JOIN LATERAL (
	    SELECT EXTRACT(EPOCH FROM (min(a.started_at) - s.created_at)) * 1000 AS ms
	    FROM run_attempts a
	    WHERE a.workspace_id = ` + workspace + ` AND a.run_id = s.id AND a.started_at IS NOT NULL
	) wt ON true
	LEFT JOIN LATERAL (
	    SELECT EXTRACT(EPOCH FROM (sum(a.finished_at - a.started_at))) * 1000 AS ms
	    FROM run_attempts a
	    WHERE a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	      AND a.started_at IS NOT NULL AND a.finished_at IS NOT NULL
	) du ON true` + conditions + `
	ORDER BY s.created_at DESC, s.id DESC
	LIMIT ` + limitPlaceholder

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return RunPage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	page := RunPage{Items: make([]RunRow, 0, limit)}
	for rows.Next() {
		var (
			row        RunRow
			waitMS     *float64
			durationMS *float64
			usageRaw   map[string]any
		)
		if err := rows.Scan(&row.ID, &row.TopicID, &row.TopicTitle, &row.ProjectID, &row.AgentID,
			&row.AgentName, &row.Tool, &row.State, &row.ResultOutcome, &row.AttemptCount,
			&row.CreatedAt, &row.UpdatedAt, &waitMS, &durationMS, &usageRaw); err != nil {
			return RunPage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		row.CreatedAt = row.CreatedAt.UTC()
		row.UpdatedAt = row.UpdatedAt.UTC()
		row.WaitMS = nullableMillis(waitMS)
		row.DurationMS = nullableMillis(durationMS)
		if view, ok := normalizeUsage(usageRaw); ok {
			row.Usage = &view
		}
		page.Items = append(page.Items, row)
	}
	if err := rows.Err(); err != nil {
		return RunPage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.Items = page.Items[:limit]
		page.NextCursor = formatCursor(last.CreatedAt, last.ID)
	}
	return page, nil
}

// Releases returns the drill-down release list.
func (s *Service) Releases(ctx context.Context, workspaceID string, viewer Viewer, filter Filter,
	limit int, cursor string) (ReleasePage, error) {
	if err := validateWindow(filter); err != nil {
		return ReleasePage{}, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	cursorAt, cursorID, err := parseCursor(cursor)
	if err != nil {
		return ReleasePage{}, err
	}
	dScope, restricted, appIDs := deliveryScope(viewer)
	if dScope == ScopeNoAppAccess {
		return ReleasePage{Items: []ReleaseRow{}}, nil
	}
	scope, args := releasesScope(workspaceID, filter, restricted, appIDs)
	conditions := ""
	if !cursorAt.IsZero() {
		atPlaceholder := "$" + fmt.Sprint(len(args)+1)
		idPlaceholder := "$" + fmt.Sprint(len(args)+2)
		args = append(args, cursorAt, cursorID)
		conditions = " WHERE (rel.created_at, rel.id) < (" + atPlaceholder + ", " + idPlaceholder + "::uuid)"
	}
	limitPlaceholder := "$" + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	query := `WITH scoped AS (` + scope + `)
	SELECT rel.id, rel.app_id, coalesce(ap.name, ''), rel.environment_id,
	       coalesce(en.name, ''), rel.intent, rel.state, rel.rollback_of_release_id::text,
	       rel.retry_of_release_id::text, rel.actor_kind, rel.created_at, rel.finished_at
	FROM scoped rel
	LEFT JOIN apps ap ON ap.workspace_id = $1 AND ap.id = rel.app_id
	LEFT JOIN environments en ON en.workspace_id = $1 AND en.id = rel.environment_id` +
		conditions + `
	ORDER BY rel.created_at DESC, rel.id DESC
	LIMIT ` + limitPlaceholder
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return ReleasePage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	page := ReleasePage{Items: make([]ReleaseRow, 0, limit)}
	for rows.Next() {
		var (
			row        ReleaseRow
			rollbackOf string
			retryOf    string
			finished   *time.Time
		)
		if err := rows.Scan(&row.ID, &row.AppID, &row.AppName, &row.EnvironmentID, &row.EnvironmentName,
			&row.Intent, &row.State, &rollbackOf, &retryOf, &row.ActorKind,
			&row.CreatedAt, &finished); err != nil {
			return ReleasePage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		row.RollbackOf = rollbackOf
		row.RetryOf = retryOf
		row.CreatedAt = row.CreatedAt.UTC()
		if finished != nil {
			utc := finished.UTC()
			row.FinishedAt = &utc
		}
		page.Items = append(page.Items, row)
	}
	if err := rows.Err(); err != nil {
		return ReleasePage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.Items = page.Items[:limit]
		page.NextCursor = formatCursor(last.CreatedAt, last.ID)
	}
	return page, nil
}
