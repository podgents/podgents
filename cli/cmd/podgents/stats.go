package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// This file implements `podgents stats`.
//
// Rules:
//   - Relative ranges (today/7d/30d) are resolved once on the CLI side into an absolute UTC interval and echoed back;
//     switching language or timezone afterwards never changes the filter scope.
//   - Human messages are localized per --lang; JSON keys, error codes, resource ids and structured times/values are not translated.
//   - The CLI never recomputes metrics: overview values come straight from the control plane, with no local fill-in or re-aggregation.
//   - Exported rows and truncation follow the server `X-PodGents-Export-Rows`/`X-PodGents-Export-Truncated`
//     headers, never a local line count; truncation is flagged and `--fail-on-truncated` exits 7.

func statsWindowFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "from", Kind: cli.FlagString, Summary: "window start (RFC3339 with offset)"},
		{Name: "to", Kind: cli.FlagString, Summary: "window end (RFC3339 with offset)"},
		{Name: "range", Kind: cli.FlagString, Summary: "relative window: today, 7d or 30d"},
		{Name: "tz", Kind: cli.FlagString, Summary: "display timezone (IANA name; default: local)"},
	}
}

func statsFilterFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "project", Kind: cli.FlagString, Summary: "filter by project id"},
		{Name: "topic", Kind: cli.FlagString, Summary: "filter by topic id"},
		{Name: "agent", Kind: cli.FlagString, Summary: "filter by agent id"},
		{Name: "tool", Kind: cli.FlagString, Summary: "filter by tool: claude-code, codex, pi"},
		{Name: "app", Kind: cli.FlagString, Summary: "filter by application id"},
		{Name: "env", Kind: cli.FlagString, Summary: "filter by environment id"},
		{Name: "dimension", Kind: cli.FlagString, Default: "agent", Summary: "breakdown dimension"},
		{Name: "bucket", Kind: cli.FlagString, Default: "day", Summary: "timeseries bucket: day or hour"},
	}
}

// statsQuery builds the stats query params (parsed once, absolute UTC interval).
func (inv *invocation) statsQuery(workspaceID string) (cli.StatsQuery, time.Time, time.Time, *time.Location, error) {
	loc, err := resolveStatsTimezone(inv.flags.String("tz"))
	if err != nil {
		return cli.StatsQuery{}, time.Time{}, time.Time{}, nil, &cli.UsageError{
			Code: "cli.usage", Reason: "bad_timezone",
			Message: inv.messages.Msg("cli.stats.bad_timezone", inv.flags.String("tz")),
		}
	}
	from, to, err := resolveStatsWindow(inv.flags.String("from"), inv.flags.String("to"),
		inv.flags.String("range"), loc, time.Now())
	if err != nil {
		return cli.StatsQuery{}, time.Time{}, time.Time{}, nil, &cli.UsageError{
			Code: "cli.usage", Reason: "bad_range",
			Message: inv.messages.Msg("cli.stats.bad_range", err.Error()),
		}
	}
	query := cli.StatsQuery{
		WorkspaceID: workspaceID, From: from, To: to,
		ProjectID: inv.flags.String("project"), TopicID: inv.flags.String("topic"),
		AgentID: inv.flags.String("agent"), Tool: inv.flags.String("tool"),
		AppID: inv.flags.String("app"), EnvironmentID: inv.flags.String("env"),
		Timezone: loc.String(), Language: string(inv.messages.Language()),
		Dimension: inv.flags.String("dimension"), Bucket: inv.flags.String("bucket"),
		Limit: inv.flags.Int("limit"), Cursor: inv.flags.String("cursor"),
	}
	return query, from, to, loc, nil
}

func runStatsOverview(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	query, from, to, loc, err := inv.statsQuery(workspaceID)
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout()*2)
	defer cancel()
	overview, err := inv.client().StatsOverview(ctx, workspaceID, query)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(overview)
		return cli.ExitOK
	}
	printStatsOverview(inv.stdout, inv.messages, overview, from, to, loc)
	return cli.ExitOK
}

func runStatsExport(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	dataset := strings.TrimSpace(inv.flags.String("dataset"))
	if dataset == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "dataset_required",
			Message: inv.messages.Msg("cli.stats.usage")})
	}
	if format := inv.flags.String("format"); format != "" && format != "csv" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "unsupported_format",
			Message: inv.messages.Msg("cli.stats.export.failed", "format must be csv")})
	}
	outPath := inv.flags.String("out")
	if outPath == "-" && inv.out.Format == "json" {
		// Raw CSV and single-document JSON are mutually exclusive: stdout cannot carry both formats.
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "output_format_conflict",
			Message: "`--out -` writes raw CSV to stdout and cannot be combined with `--output json`"})
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	query, from, to, _, err := inv.statsQuery(workspaceID)
	if err != nil {
		return inv.out.Error(err)
	}
	query.Dataset = dataset
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout()*4)
	defer cancel()
	payload, headers, err := inv.client().StatsExport(ctx, workspaceID, query)
	if err != nil {
		return inv.out.Error(err)
	}
	if outPath == "" || outPath == "-" {
		if _, err := inv.stdout.Write(payload); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		return cli.ExitOK
	}
	if err := os.WriteFile(outPath, payload, 0o600); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	// Row count and truncation come from the server headers; when absent, fall back to a local count and label its source.
	rows, rowsFromHeader := headerInt(headers.Get("X-PodGents-Export-Rows"))
	truncated := headers.Get("X-PodGents-Export-Truncated") == "true"
	if !rowsFromHeader {
		rows = countCSVRows(payload)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{
			"workspace_id": workspaceID, "dataset": dataset, "path": outPath,
			"rows": rows, "truncated": truncated, "rows_source": rowsSource(rowsFromHeader),
			"display_language": headers.Get("X-PodGents-Display-Language"),
			"display_timezone": headers.Get("X-PodGents-Display-Timezone"),
			"from":             from.Format(time.RFC3339), "to": to.Format(time.RFC3339),
			"missing_translations": headers.Get("X-PodGents-I18n-Missing"),
		})
		if truncated && inv.flags.Bool("fail-on-truncated") {
			return cli.ExitTruncated
		}
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.stats.exported", fmt.Sprint(rows), outPath,
		headers.Get("X-PodGents-Display-Language"), headers.Get("X-PodGents-Display-Timezone")))
	if truncated {
		inv.out.TextLine("结果被截断（rows=%d truncated=true）：请缩小时间窗或改用 stats runs --all 取完整 JSON 行。", rows)
		if inv.flags.Bool("fail-on-truncated") {
			return cli.ExitTruncated
		}
	}
	return cli.ExitOK
}

func headerInt(value string) (int, bool) {
	if strings.TrimSpace(value) == "" {
		return 0, false
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed < 0 {
		return 0, false
	}
	return parsed, true
}

func rowsSource(fromHeader bool) string {
	if fromHeader {
		return "header"
	}
	return "local_estimate"
}

// countCSVRows is a fallback for a missing row-count header: count data lines by newline (excluding the header).
func countCSVRows(payload []byte) int {
	rows := strings.Count(strings.TrimRight(string(payload), "\n"), "\n")
	if rows > 0 {
		rows--
	}
	return rows
}

// resolveStatsTimezone resolves the display timezone; defaults to local, while the window is still sent in UTC.
func resolveStatsTimezone(value string) (*time.Location, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return time.Local, nil
	}
	return time.LoadLocation(trimmed)
}

// resolveStatsWindow resolves absolute times or a relative range into a single absolute UTC interval [from, to).
func resolveStatsWindow(fromRaw, toRaw, rangeSpec string, loc *time.Location, now time.Time) (time.Time, time.Time, error) {
	if strings.TrimSpace(fromRaw) != "" || strings.TrimSpace(toRaw) != "" {
		if strings.TrimSpace(fromRaw) == "" || strings.TrimSpace(toRaw) == "" {
			return time.Time{}, time.Time{}, fmt.Errorf("from and to must be provided together")
		}
		from, err := time.Parse(time.RFC3339, fromRaw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		to, err := time.Parse(time.RFC3339, toRaw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if !to.After(from) {
			return time.Time{}, time.Time{}, fmt.Errorf("to must be after from")
		}
		return from.UTC(), to.UTC(), nil
	}
	local := now.In(loc)
	end := local
	switch strings.TrimSpace(rangeSpec) {
	case "", "7d":
		return end.AddDate(0, 0, -7).UTC(), end.UTC(), nil
	case "today":
		start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		return start.UTC(), end.UTC(), nil
	case "30d":
		return end.AddDate(0, 0, -30).UTC(), end.UTC(), nil
	default:
		return time.Time{}, time.Time{}, fmt.Errorf("unsupported range %q", rangeSpec)
	}
}

// printStatsOverview prints a human-readable overview; missing values show a reason code instead of 0.
func printStatsOverview(out io.Writer, messages *cli.Messages, overview map[string]any, from, to time.Time, loc *time.Location) {
	fmt.Fprintln(out, messages.Msg("cli.stats.window", from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339),
		loc.String()))
	if scope := object(overview, "scope"); scope != nil {
		delivery, _ := scope["delivery"].(string)
		key := "cli.stats.scope." + delivery
		if delivery == "" || messages.Msg(key) == messages.Msg("cli.message.unavailable") {
			key = "cli.stats.scope." + "all_apps"
		}
		fmt.Fprintln(out, messages.Msg("cli.stats.scope", messages.Msg(key)))
	}

	if runs := object(overview, "runs"); runs != nil {
		fmt.Fprintln(out, messages.Msg("cli.stats.runs",
			formatCount(runs["total"]), formatCount(runs["succeeded"]), formatCount(runs["failed"]),
			formatCount(runs["unknown"]), formatCount(runs["in_flight"])))
		fmt.Fprintln(out, messages.Msg("cli.stats.success_rate",
			formatPercent(messages, runs["success_rate"]), formatCount(runs["terminal"])))
		wait, run := object(runs, "wait_ms"), object(runs, "run_ms")
		fmt.Fprintln(out, messages.Msg("cli.stats.latency",
			formatDuration(messages, valueOf(wait, "ms")), formatDuration(messages, valueOf(run, "ms")),
			formatCount(valueOf(wait, "sample")), formatCount(valueOf(run, "sample"))))
		if tokens := object(runs, "tokens"); tokens != nil {
			fmt.Fprintln(out, messages.Msg("cli.stats.tokens",
				formatCount(tokens["input_including_cache"]), formatCount(tokens["cache_read"]),
				formatCount(tokens["output"]), formatCount(tokens["total"])))
			if completeness, _ := tokens["completeness"].(string); completeness != "" && completeness != "complete" {
				fmt.Fprintln(out, messages.Msg("cli.stats.completeness", completeness))
			}
		}
	}
	if releases := object(overview, "releases"); releases != nil {
		fmt.Fprintln(out, messages.Msg("cli.stats.releases",
			formatCount(releases["total"]), formatCount(releases["succeeded"]),
			formatCount(releases["partial"]), formatCount(releases["failed"]),
			formatCount(releases["in_flight"]), formatCount(releases["rollbacks"]),
			formatPercent(messages, releases["success_rate"])))
	}
	if resources := object(overview, "resources"); resources != nil {
		printResources(out, messages, resources)
	}
	if attention, ok := overview["attention"].([]any); ok && len(attention) > 0 {
		fmt.Fprintln(out, messages.Msg("cli.stats.attention", fmt.Sprint(len(attention))))
		for _, raw := range attention {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			code, _ := item["code"].(string)
			resourceType, _ := item["resource_type"].(string)
			resourceID, _ := item["resource_id"].(string)
			occurred, _ := item["occurred_at"].(string)
			fmt.Fprintf(out, "  - %s %s %s %s\n", occurred, resourceType, resourceID, code)
		}
	}
	if completeness, _ := overview["completeness"].(string); completeness != "" {
		fmt.Fprintln(out, messages.Msg("cli.stats.completeness", completeness))
	}
}

// printResources prints the resource line: values + units + sample source; missing/stale/partial all yield reason codes.
func printResources(out io.Writer, messages *cli.Messages, resources map[string]any) {
	instances := object(resources, "instances")
	fmt.Fprintln(out, messages.Msg("cli.stats.resources",
		formatCount(resources["machines_online"]), formatCount(resources["machines_total"]),
		formatCount(valueOf(instances, "healthy")), formatCount(valueOf(instances, "total")),
		formatNumber(messages, resources["cpu_cores_used"]),
		formatNumber(messages, resources["memory_bytes_used"])))
	// Sample time and target counts come only from real collection; missing and stale each get a reason code, never 0.
	if reason, _ := resources["sample_reason"].(string); reason != "" {
		fmt.Fprintln(out, messages.Msg("cli.stats.resources_reason", reason))
	}
	sampled, _ := resources["sample_sampled_at"].(string)
	if sampled == "" {
		return
	}
	key := "cli.stats.resources_sample"
	if stale, _ := resources["sample_stale"].(bool); stale {
		key = "cli.stats.resources_stale"
	}
	fmt.Fprintln(out, messages.Msg(key, sampled, formatCount(resources["sample_targets_sampled"]),
		formatCount(resources["sample_targets_total"])))
}

func object(source map[string]any, key string) map[string]any {
	if source == nil {
		return nil
	}
	value, _ := source[key].(map[string]any)
	return value
}

func valueOf(source map[string]any, key string) any {
	if source == nil {
		return nil
	}
	return source[key]
}

// formatCount formats a human-readable count with thousands separators; missing shows as 0 since counts always have a value.
func formatCount(value any) string {
	number, ok := toFloat(value)
	if !ok {
		return "0"
	}
	return withThousands(int64(number))
}

// formatNumber handles possibly missing values: null shows as "not sampled", not 0.
func formatNumber(messages *cli.Messages, value any) string {
	number, ok := toFloat(value)
	if !ok {
		return messages.Msg("cli.stats.not_sampled")
	}
	if number == float64(int64(number)) {
		return withThousands(int64(number))
	}
	return strconv.FormatFloat(number, 'f', -1, 64)
}

// formatPercent handles a zero denominator: show a reason code, never 0%.
func formatPercent(messages *cli.Messages, value any) string {
	number, ok := toFloat(value)
	if !ok {
		return messages.Msg("cli.stats.missing", "zero_denominator")
	}
	return strconv.FormatFloat(number, 'f', 1, 64) + "%"
}

// formatDuration converts milliseconds to a human-readable duration; missing shows a reason code.
func formatDuration(messages *cli.Messages, value any) string {
	number, ok := toFloat(value)
	if !ok {
		return messages.Msg("cli.stats.missing", "no_samples")
	}
	milliseconds := time.Duration(number) * time.Millisecond
	if milliseconds < time.Second {
		return fmt.Sprintf("%dms", milliseconds.Milliseconds())
	}
	if milliseconds < time.Minute {
		return strconv.FormatFloat(milliseconds.Seconds(), 'f', 1, 64) + "s"
	}
	return fmt.Sprintf("%dm%02ds", int(milliseconds.Minutes()), int(milliseconds.Seconds())%60)
}

func toFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case jsonNumber:
		parsed, err := typed.Float64()
		return parsed, err == nil
	}
	return 0, false
}

// withThousands groups digits by thousands; the same separator is used for all languages to avoid localization ambiguity.
func withThousands(value int64) string {
	digits := strconv.FormatInt(value, 10)
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign = "-"
		digits = digits[1:]
	}
	if len(digits) <= 3 {
		return sign + digits
	}
	var builder strings.Builder
	head := len(digits) % 3
	if head > 0 {
		builder.WriteString(digits[:head])
	}
	for index := head; index < len(digits); index += 3 {
		if builder.Len() > 0 {
			builder.WriteString(",")
		}
		builder.WriteString(digits[index : index+3])
	}
	return sign + builder.String()
}

// jsonNumber lets toFloat accept json.Number (a stable parse path outside --output json).
type jsonNumber interface{ Float64() (float64, error) }

// ---------- time series / breakdown / raw drill-down ----------

// runStatsTimeSeries reads the time series aggregated per bucket. JSON returns the server payload as-is;
// human mode lists only time buckets and key values; use --output json for all fields.
func runStatsTimeSeries(inv *invocation) int {
	return inv.statsObject("/stats/timeseries")
}

// runStatsBreakdown reads stats grouped by dimension.
func runStatsBreakdown(inv *invocation) int {
	return inv.statsObject("/stats/breakdown")
}

// statsObject reads a stats object endpoint and prints it.
func (inv *invocation) statsObject(suffix string) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	query, from, to, loc, err := inv.statsQuery(workspaceID)
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout()*2)
	defer cancel()
	raw, _, err := inv.callWith(ctx, http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+suffix, statsValues(query), nil)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(raw)
		return cli.ExitOK
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	inv.out.TextLine("窗口 %s → %s（%s）", from.In(loc).Format(time.RFC3339), to.In(loc).Format(time.RFC3339), loc)
	for _, key := range []string{"buckets", "series", "items", "groups"} {
		if rows, ok := record[key].([]any); ok {
			for _, row := range rows {
				inv.out.TextLine("%s", renderValue(row))
			}
			return cli.ExitOK
		}
	}
	inv.out.JSON(raw)
	return cli.ExitOK
}

// statsValues converts a StatsQuery into query params (server field names are not redeclared).
func statsValues(query cli.StatsQuery) url.Values {
	values, _ := url.ParseQuery(query.Values())
	return values
}

// runStatsRuns pages through the run drill-down; `--all` follows next_cursor to the end or --max-items.
func runStatsRuns(inv *invocation) int {
	return inv.statsPage("/stats/runs",
		[]string{"id", "topic_id", "agent_id", "machine_id", "state", "created_at"})
}

// runStatsReleases pages through the release drill-down.
func runStatsReleases(inv *invocation) int {
	return inv.statsPage("/stats/releases",
		[]string{"id", "app_id", "environment_id", "state", "intent", "created_at"})
}

func runStatsQuotas(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/stats/quotas", nil, nil)
}

// statsPage reads a stats drill-down page: the server defines cursor semantics and the CLI only follows it.
func (inv *invocation) statsPage(suffix string, columns []string) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	base, _, _, _, err := inv.statsQuery(workspaceID)
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path:     "/api/v1/workspaces/" + url.PathEscape(workspaceID) + suffix,
		envelope: true,
		columns:  columns,
	}
	return inv.runList(spec, statsValues(base))
}
