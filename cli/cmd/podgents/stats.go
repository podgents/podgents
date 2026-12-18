package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

func statsWindowFlags() []cli.FlagDef {
	return []cli.FlagDef{
		fStr("from", "window start (RFC3339 with offset)"), fStr("to", "window end (RFC3339 with offset)"),
		fStr("range", "relative window: today, 7d or 30d"), fStr("tz", "display timezone (IANA name; default: local)"),
	}
}

func statsFilterFlags() []cli.FlagDef {
	return []cli.FlagDef{
		fStr("project", "filter by project id"), fStr("topic", "filter by topic id"), fStr("agent", "filter by agent id"),
		fStr("tool", "filter by tool: claude-code, codex, pi"), fStr("app", "filter by application id"), fStr("env", "filter by environment id"),
		fDef("dimension", "agent", "breakdown dimension"), fDef("bucket", "day", "timeseries bucket: day or hour"),
	}
}

func (inv *invocation) statsQuery(workspaceID string) (cli.StatsQuery, time.Time, time.Time, *time.Location, error) {
	loc, err := resolveStatsTimezone(inv.flags.String("tz"))
	if err != nil {
		return cli.StatsQuery{}, time.Time{}, time.Time{}, nil, &cli.UsageError{Code: "cli.usage", Reason: "bad_timezone", Message: inv.messages.Msg("cli.stats.bad_timezone", inv.flags.String("tz"))}
	}
	from, to, err := resolveStatsWindow(inv.flags.String("from"), inv.flags.String("to"), inv.flags.String("range"), loc, time.Now())
	if err != nil {
		return cli.StatsQuery{}, time.Time{}, time.Time{}, nil, &cli.UsageError{Code: "cli.usage", Reason: "bad_range", Message: inv.messages.Msg("cli.stats.bad_range", err.Error())}
	}
	return cli.StatsQuery{
		WorkspaceID: workspaceID, From: from, To: to, ProjectID: inv.flags.String("project"), TopicID: inv.flags.String("topic"),
		AgentID: inv.flags.String("agent"), Tool: inv.flags.String("tool"), AppID: inv.flags.String("app"), EnvironmentID: inv.flags.String("env"),
		Timezone: loc.String(), Language: string(inv.messages.Language()), Dimension: inv.flags.String("dimension"), Bucket: inv.flags.String("bucket"),
		Limit: inv.flags.Int("limit"), Cursor: inv.flags.String("cursor"),
	}, from, to, loc, nil
}

func runStatsOverview(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	query, from, to, loc, err := inv.statsQuery(ws)
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout()*2)
	defer cancel()
	overview, err := inv.client().StatsOverview(ctx, ws, query)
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
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "dataset_required", Message: inv.messages.Msg("cli.stats.usage")})
	}
	if format := inv.flags.String("format"); format != "" && format != "csv" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "unsupported_format", Message: inv.messages.Msg("cli.stats.export.failed", "format must be csv")})
	}
	outPath := inv.flags.String("out")
	if outPath == "-" && inv.out.Format == "json" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "output_format_conflict", Message: "`--out -` writes raw CSV to stdout and cannot be combined with `--output json`"})
	}
	ws, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	query, from, to, _, err := inv.statsQuery(ws)
	if err != nil {
		return inv.out.Error(err)
	}
	query.Dataset = dataset
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout()*4)
	defer cancel()
	payload, headers, err := inv.client().StatsExport(ctx, ws, query)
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
	rows, rowsFromHeader := headerInt(headers.Get("X-PodGents-Export-Rows"))
	truncated := headers.Get("X-PodGents-Export-Truncated") == "true"
	if !rowsFromHeader {
		rows = max(0, strings.Count(strings.TrimRight(string(payload), "\n"), "\n")-1)
	}
	if inv.out.Format == "json" {
		src := "local_estimate"
		if rowsFromHeader {
			src = "header"
		}
		inv.out.JSON(map[string]any{
			"workspace_id": ws, "dataset": dataset, "path": outPath, "rows": rows, "truncated": truncated, "rows_source": src,
			"display_language": headers.Get("X-PodGents-Display-Language"), "display_timezone": headers.Get("X-PodGents-Display-Timezone"),
			"from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339), "missing_translations": headers.Get("X-PodGents-I18n-Missing"),
		})
		return inv.out.Truncated(truncated && inv.flags.Bool("fail-on-truncated"))
	}
	inv.out.TextLine(inv.messages.Msg("cli.stats.exported", fmt.Sprint(rows), outPath, headers.Get("X-PodGents-Display-Language"), headers.Get("X-PodGents-Display-Timezone")))
	if truncated {
		inv.out.TextLine("结果被截断（rows=%d truncated=true）：请缩小时间窗或改用 stats runs --all 取完整 JSON 行。", rows)
		return inv.out.Truncated(inv.flags.Bool("fail-on-truncated"))
	}
	return cli.ExitOK
}

func headerInt(value string) (int, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, false
	}
	parsed, err := strconv.Atoi(trimmed)
	return parsed, err == nil && parsed >= 0
}

func resolveStatsTimezone(value string) (*time.Location, error) {
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		return time.LoadLocation(trimmed)
	}
	return time.Local, nil
}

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
	switch strings.TrimSpace(rangeSpec) {
	case "", "7d":
		return local.AddDate(0, 0, -7).UTC(), local.UTC(), nil
	case "today":
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc).UTC(), local.UTC(), nil
	case "30d":
		return local.AddDate(0, 0, -30).UTC(), local.UTC(), nil
	default:
		return time.Time{}, time.Time{}, fmt.Errorf("unsupported range %q", rangeSpec)
	}
}

func runStatsTimeSeries(inv *invocation) int { return inv.statsObject("/stats/timeseries") }
func runStatsBreakdown(inv *invocation) int  { return inv.statsObject("/stats/breakdown") }
func runStatsRuns(inv *invocation) int       { return inv.statsPage("/stats/runs", "id topic_id agent_id machine_id state created_at") }
func runStatsReleases(inv *invocation) int   { return inv.statsPage("/stats/releases", "id app_id environment_id state intent created_at") }

func (inv *invocation) statsObject(suffix string) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	query, from, to, loc, err := inv.statsQuery(ws)
	if err != nil {
		return inv.out.Error(err)
	}
	q, _ := url.ParseQuery(query.Values())
	raw, err := inv.callTimeout(inv.timeout()*2, http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+suffix, q, nil)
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

func (inv *invocation) statsPage(suffix, cols string) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	base, _, _, _, err := inv.statsQuery(ws)
	if err != nil {
		return inv.out.Error(err)
	}
	q, _ := url.ParseQuery(base.Values())
	return inv.runList(listSpec{path: "/api/v1/workspaces/" + url.PathEscape(ws) + suffix, envelope: true, columns: strings.Fields(cols)}, q)
}
