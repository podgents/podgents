package stats

import (
	"context"
	"fmt"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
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
		return at.Add(time.Hour)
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
	timezone := fmt.Sprintf("$%d", len(args)+1)
	args = append(args, loc.String())
	labelExpr := "to_char(date_trunc('" + string(unit) + "', s.created_at AT TIME ZONE " + timezone +
		"), '" + unit.labelLayout() + "')"

	type bucketCounts struct {
		runs, succeeded, failed, inFlight int
	}
	runQuery := `WITH scoped AS (` + scope + `)
	SELECT ` + labelExpr + ` AS bucket,
	       count(*),
	       count(*) FILTER (WHERE state = 'succeeded'),
	       count(*) FILTER (WHERE state = 'failed'),
	       count(*) FILTER (WHERE state IN ('queued', 'leased', 'running', 'waiting'))
	FROM scoped s
	GROUP BY bucket`
	counts, err := sqlkit.QueryMap(ctx, s.pool, runQuery, func(sc sqlkit.Scanner) (string, bucketCounts, error) {
		var label string
		var item bucketCounts
		err := sc.Scan(&label, &item.runs, &item.succeeded, &item.failed, &item.inFlight)
		return label, item, err
	}, args...)
	if err != nil {
		return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	type tokenAggregate struct {
		attempts, usageSamples, inputMissing, outputMissing int
		input, output, cacheRead, cacheCreation             *float64
	}
	tokenQuery := `WITH scoped AS (` + scope + `),
	attempts AS (
	    SELECT a.usage, ` + labelExpr + ` AS bucket
	    FROM scoped s
	    JOIN run_attempts a ON a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	)
	SELECT bucket, ` + tokenRollupSelectSQL + `
	FROM attempts
	GROUP BY bucket`
	tokens, err := sqlkit.QueryMap(ctx, s.pool, tokenQuery, func(sc sqlkit.Scanner) (string, tokenAggregate, error) {
		var label string
		var item tokenAggregate
		err := sc.Scan(&label, &item.attempts, &item.usageSamples,
			&item.input, &item.output, &item.cacheRead, &item.cacheCreation,
			&item.inputMissing, &item.outputMissing)
		return label, item, err
	}, args...)
	if err != nil {
		return Series{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	completeness := CompletenessComplete
	for _, key := range unit.bucketKeys(filter.From, filter.To, loc) {
		label := key.Format(unit.parseLayout())
		item := counts[label]
		tokenItem := tokens[label]
		tok := tokensFromAggregates(tokenItem.attempts, tokenItem.usageSamples,
			tokenItem.input, tokenItem.output, tokenItem.cacheRead, tokenItem.cacheCreation,
			tokenItem.inputMissing, tokenItem.outputMissing)
		bucket := Bucket{
			Start:        key.UTC(),
			End:          unit.next(key).UTC(),
			Label:        label,
			Runs:         item.runs,
			Succeeded:    item.succeeded,
			Failed:       item.failed,
			InFlight:     item.inFlight,
			Tokens:       tok,
			Completeness: tok.Completeness,
		}
		completeness = mergeCompleteness(completeness, bucket.Completeness)
		series.Buckets = append(series.Buckets, bucket)
	}
	series.Completeness = completeness
	return series, nil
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
		atPlaceholder := fmt.Sprintf("$%d", len(args)+1)
		idPlaceholder := fmt.Sprintf("$%d", len(args)+2)
		args = append(args, cursorAt, cursorID)
		conditions = " WHERE (s.created_at, s.id) < (" + atPlaceholder + ", " + idPlaceholder + "::uuid)"
	}
	limitPlaceholder := fmt.Sprintf("$%d", len(args)+1)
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

	items, err := sqlkit.QueryAllCap(ctx, s.pool, limit+1, query, func(sc sqlkit.Scanner) (RunRow, error) {
		var (
			row                RunRow
			waitMS, durationMS *float64
			usageRaw           map[string]any
		)
		if err := sc.Scan(&row.ID, &row.TopicID, &row.TopicTitle, &row.ProjectID, &row.AgentID,
			&row.AgentName, &row.Tool, &row.State, &row.ResultOutcome, &row.AttemptCount,
			&row.CreatedAt, &row.UpdatedAt, &waitMS, &durationMS, &usageRaw); err != nil {
			return RunRow{}, err
		}
		row.CreatedAt = row.CreatedAt.UTC()
		row.UpdatedAt = row.UpdatedAt.UTC()
		row.WaitMS = nullableMillis(waitMS)
		row.DurationMS = nullableMillis(durationMS)
		if view, ok := normalizeUsage(usageRaw); ok {
			row.Usage = &view
		}
		return row, nil
	}, args...)
	if err != nil {
		return RunPage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	items, hasMore := sqlkit.TrimPage(items, limit)
	page := RunPage{Items: items}
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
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
		atPlaceholder := fmt.Sprintf("$%d", len(args)+1)
		idPlaceholder := fmt.Sprintf("$%d", len(args)+2)
		args = append(args, cursorAt, cursorID)
		conditions = " WHERE (rel.created_at, rel.id) < (" + atPlaceholder + ", " + idPlaceholder + "::uuid)"
	}
	limitPlaceholder := fmt.Sprintf("$%d", len(args)+1)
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

	items, err := sqlkit.QueryAllCap(ctx, s.pool, limit+1, query, func(sc sqlkit.Scanner) (ReleaseRow, error) {
		var (
			row      ReleaseRow
			finished *time.Time
		)
		if err := sc.Scan(&row.ID, &row.AppID, &row.AppName, &row.EnvironmentID, &row.EnvironmentName,
			&row.Intent, &row.State, &row.RollbackOf, &row.RetryOf, &row.ActorKind,
			&row.CreatedAt, &finished); err != nil {
			return ReleaseRow{}, err
		}
		row.CreatedAt = row.CreatedAt.UTC()
		if finished != nil {
			utc := finished.UTC()
			row.FinishedAt = &utc
		}
		return row, nil
	}, args...)
	if err != nil {
		return ReleasePage{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	items, hasMore := sqlkit.TrimPage(items, limit)
	page := ReleasePage{Items: items}
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		page.NextCursor = formatCursor(last.CreatedAt, last.ID)
	}
	return page, nil
}
