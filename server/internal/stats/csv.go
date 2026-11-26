package stats

import (
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ExportDataset is a CSV export dataset.
type ExportDataset string

const (
	ExportRuns       ExportDataset = "runs"
	ExportReleases   ExportDataset = "releases"
	ExportTimeSeries ExportDataset = "timeseries"
	ExportBreakdown  ExportDataset = "breakdown"
)

// ParseExportDataset parses an export dataset.
func ParseExportDataset(value string) (ExportDataset, error) {
	switch ExportDataset(value) {
	case ExportRuns, ExportReleases, ExportTimeSeries, ExportBreakdown:
		return ExportDataset(value), nil
	}
	return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dataset", "reason": "unsupported"})
}

// ExportLimit is the maximum rows per export; exceeding it truncates explicitly instead of silently dropping data.
const ExportLimit = 5000

// ExportRequest describes one export.
type ExportRequest struct {
	Filter    Filter
	Dataset   ExportDataset
	Dimension BreakdownDimension
	Unit      BucketUnit
	Timezone  *time.Location
	Language  string
}

// ExportResult is the result of one export: the label resolver (including missing records) and whether the row limit was reached.
type ExportResult struct {
	Labels    *Labels
	Rows      int
	Truncated bool
}

// Export writes statistics as RFC4180 CSV (UTF-8, LF, quoting as needed).
//
// Column names are stable machine keys; language and timezone are declared per row via
// the display_language/display_timezone columns. Numbers keep dot decimals and times keep
// ISO-8601; display language never changes column structure or numeric precision.
// When the row limit is reached it returns Truncated=true for the caller to declare in a
// response header; truncation is never silent.
func (s *Service) Export(ctx context.Context, writer io.Writer, workspaceID string, viewer Viewer,
	req ExportRequest) (ExportResult, error) {
	loc := req.Timezone
	if loc == nil {
		loc = time.UTC
	}
	labels := NewLabels(req.Language)
	out := csv.NewWriter(writer)
	out.UseCRLF = false
	result := ExportResult{Labels: labels}

	var (
		rows      int
		truncated bool
		err       error
	)
	switch req.Dataset {
	case ExportRuns:
		rows, truncated, err = s.exportRuns(ctx, out, workspaceID, viewer, req, loc, labels)
	case ExportReleases:
		rows, truncated, err = s.exportReleases(ctx, out, workspaceID, viewer, req, loc, labels)
	case ExportTimeSeries:
		rows, truncated, err = s.exportTimeSeries(ctx, out, workspaceID, viewer, req, loc, labels)
	case ExportBreakdown:
		rows, truncated, err = s.exportBreakdown(ctx, out, workspaceID, viewer, req, loc, labels)
	default:
		return result, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dataset"})
	}
	if err != nil {
		return result, err
	}
	out.Flush()
	if flushErr := out.Error(); flushErr != nil {
		return result, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	result.Rows = rows
	result.Truncated = truncated
	return result, nil
}

func (s *Service) exportRuns(ctx context.Context, out *csv.Writer, workspaceID string, viewer Viewer,
	req ExportRequest, loc *time.Location, labels *Labels) (int, bool, error) {
	header := []string{
		"run_id", "topic_id", "topic_title", "project_id", "agent_id", "agent_name", "tool",
		"state", "state_label", "result_outcome", "result_outcome_label", "attempt_count",
		"created_at_utc", "created_at_local", "wait_ms", "duration_ms",
		"input_tokens_including_cache", "output_tokens", "cache_read_tokens", "cache_creation_tokens",
		"usage_completeness", "display_language", "display_timezone",
	}
	if err := out.Write(header); err != nil {
		return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	cursor := ""
	written := 0
	for {
		page, err := s.Runs(ctx, workspaceID, viewer, req.Filter, 200, cursor)
		if err != nil {
			return 0, false, err
		}
		for _, row := range page.Items {
			if written >= ExportLimit {
				return written, true, nil
			}
			usage := UsageView{Completeness: CompletenessMissing}
			if row.Usage != nil {
				usage = *row.Usage
			}
			record := []string{
				row.ID, row.TopicID, row.TopicTitle, row.ProjectID, row.AgentID, row.AgentName, row.Tool,
				row.State, RunStateLabel(labels, row.State), row.ResultOutcome,
				RunOutcomeLabel(labels, row.ResultOutcome), strconv.Itoa(row.AttemptCount),
				formatUTC(row.CreatedAt), formatLocal(row.CreatedAt, loc),
				formatNullableInt(row.WaitMS), formatNullableInt(row.DurationMS),
				formatOptionalInt(usage.InputIncludingCache), formatOptionalInt(usage.Output),
				formatOptionalInt(usage.CacheRead), formatOptionalInt(usage.CacheCreation),
				usage.Completeness, labels.Language(), loc.String(),
			}
			if err := out.Write(record); err != nil {
				return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			written++
		}
		if page.NextCursor == "" {
			return written, false, nil
		}
		cursor = page.NextCursor
	}
}

func (s *Service) exportReleases(ctx context.Context, out *csv.Writer, workspaceID string,
	viewer Viewer, req ExportRequest, loc *time.Location, labels *Labels) (int, bool, error) {
	header := []string{
		"release_id", "app_id", "app_name", "environment_id", "environment_name",
		"intent", "intent_label", "state", "state_label", "rollback_of_release_id",
		"retry_of_release_id", "actor_kind", "created_at_utc", "created_at_local",
		"finished_at_utc", "finished_at_local", "display_language", "display_timezone",
	}
	if err := out.Write(header); err != nil {
		return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	cursor := ""
	written := 0
	for {
		page, err := s.Releases(ctx, workspaceID, viewer, req.Filter, 200, cursor)
		if err != nil {
			return 0, false, err
		}
		for _, row := range page.Items {
			if written >= ExportLimit {
				return written, true, nil
			}
			finishedUTC, finishedLocal := "", ""
			if row.FinishedAt != nil {
				finishedUTC = formatUTC(*row.FinishedAt)
				finishedLocal = formatLocal(*row.FinishedAt, loc)
			}
			record := []string{
				row.ID, row.AppID, row.AppName, row.EnvironmentID, row.EnvironmentName,
				row.Intent, ReleaseIntentLabel(labels, row.Intent), row.State,
				ReleaseStateLabel(labels, row.State), row.RollbackOf, row.RetryOf, row.ActorKind,
				formatUTC(row.CreatedAt), formatLocal(row.CreatedAt, loc),
				finishedUTC, finishedLocal, labels.Language(), loc.String(),
			}
			if err := out.Write(record); err != nil {
				return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			written++
		}
		if page.NextCursor == "" {
			return written, false, nil
		}
		cursor = page.NextCursor
	}
}

func (s *Service) exportTimeSeries(ctx context.Context, out *csv.Writer, workspaceID string,
	viewer Viewer, req ExportRequest, loc *time.Location, labels *Labels) (int, bool, error) {
	header := []string{
		"bucket_label", "bucket_start_utc", "bucket_start_local", "bucket_end_utc",
		"runs", "runs_succeeded", "runs_failed", "runs_in_flight",
		"input_tokens_including_cache", "output_tokens", "total_tokens",
		"cache_read_tokens", "cache_creation_tokens", "usage_completeness",
		"display_language", "display_timezone",
	}
	if err := out.Write(header); err != nil {
		return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	series, err := s.TimeSeries(ctx, workspaceID, viewer, req.Filter, req.Unit, loc)
	if err != nil {
		return 0, false, err
	}
	for _, bucket := range series.Buckets {
		record := []string{
			bucket.Label, formatUTC(bucket.Start), formatLocal(bucket.Start, loc),
			formatUTC(bucket.End), strconv.Itoa(bucket.Runs), strconv.Itoa(bucket.Succeeded),
			strconv.Itoa(bucket.Failed), strconv.Itoa(bucket.InFlight),
			formatNullableInt(bucket.Tokens.InputIncludingCache),
			formatNullableInt(bucket.Tokens.Output),
			formatNullableInt(bucket.Tokens.Total),
			formatNullableInt(bucket.Tokens.CacheRead),
			formatNullableInt(bucket.Tokens.CacheCreation),
			bucket.Tokens.Completeness, labels.Language(), loc.String(),
		}
		if err := out.Write(record); err != nil {
			return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	}
	return len(series.Buckets), false, nil
}

func (s *Service) exportBreakdown(ctx context.Context, out *csv.Writer, workspaceID string,
	viewer Viewer, req ExportRequest, loc *time.Location, labels *Labels) (int, bool, error) {
	header := []string{
		"dimension", "key", "name", "runs", "runs_succeeded", "runs_failed", "runs_unknown",
		"runs_in_flight", "terminal", "success_rate_percent", "releases", "rollbacks",
		"input_tokens_including_cache", "output_tokens",
		"cache_read_tokens", "cache_creation_tokens", "usage_completeness",
		"display_language", "display_timezone",
	}
	if err := out.Write(header); err != nil {
		return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	dimension := req.Dimension
	if dimension == "" {
		dimension = DimensionAgent
	}
	breakdown, err := s.Breakdown(ctx, workspaceID, viewer, req.Filter, dimension)
	if err != nil {
		return 0, false, err
	}
	for _, row := range breakdown.Rows {
		record := []string{
			string(dimension), row.Key, row.Name, strconv.Itoa(row.Runs),
			strconv.Itoa(row.Succeeded), strconv.Itoa(row.Failed), strconv.Itoa(row.Unknown),
			strconv.Itoa(row.InFlight), strconv.Itoa(row.Terminal),
			formatNullableNumber(row.SuccessRate), strconv.Itoa(row.Releases), strconv.Itoa(row.Rollbacks),
			formatNullableInt(row.Tokens.InputIncludingCache),
			formatNullableInt(row.Tokens.Output),
			formatNullableInt(row.Tokens.CacheRead),
			formatNullableInt(row.Tokens.CacheCreation),
			row.Tokens.Completeness, labels.Language(), loc.String(),
		}
		if err := out.Write(record); err != nil {
			return 0, false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	}
	return len(breakdown.Rows), false, nil
}

// formatUTC outputs canonical machine time (millisecond precision, Z suffix).
func formatUTC(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

// formatLocal outputs local time with an offset for human checks; the column name marks it as _local.
func formatLocal(at time.Time, loc *time.Location) string {
	return at.In(loc).Format("2006-01-02T15:04:05.000-07:00")
}

func formatNullableInt(value NullableNumber) string {
	if value.Missing {
		return ""
	}
	return strconv.FormatInt(int64(value.Value), 10)
}

func formatNullableNumber(value NullableNumber) string {
	if value.Missing {
		return ""
	}
	return strconv.FormatFloat(value.Value, 'f', -1, 64)
}

func formatOptionalInt(value *int64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatInt(*value, 10)
}
