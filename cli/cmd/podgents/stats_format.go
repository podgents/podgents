package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Human-readable formatting helpers for `podgents stats overview`.

type jsonNumber interface{ Float64() (float64, error) }

func printStatsOverview(out io.Writer, messages *cli.Messages, overview map[string]any, from, to time.Time, loc *time.Location) {
	fmt.Fprintln(out, messages.Msg("cli.stats.window", from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), loc.String()))
	if scope := object(overview, "scope"); scope != nil {
		delivery, _ := scope["delivery"].(string)
		key := "cli.stats.scope." + delivery
		if delivery == "" || messages.Msg(key) == messages.Msg("cli.message.unavailable") {
			key = "cli.stats.scope.all_apps"
		}
		fmt.Fprintln(out, messages.Msg("cli.stats.scope", messages.Msg(key)))
	}
	if runs := object(overview, "runs"); runs != nil {
		fmt.Fprintln(out, messages.Msg("cli.stats.runs",
			formatCount(runs["total"]), formatCount(runs["succeeded"]), formatCount(runs["failed"]),
			formatCount(runs["unknown"]), formatCount(runs["in_flight"])))
		fmt.Fprintln(out, messages.Msg("cli.stats.success_rate", formatPercent(messages, runs["success_rate"]), formatCount(runs["terminal"])))
		wait, run := object(runs, "wait_ms"), object(runs, "run_ms")
		fmt.Fprintln(out, messages.Msg("cli.stats.latency",
			formatDuration(messages, valueOf(wait, "ms")), formatDuration(messages, valueOf(run, "ms")),
			formatCount(valueOf(wait, "sample")), formatCount(valueOf(run, "sample"))))
		if tokens := object(runs, "tokens"); tokens != nil {
			fmt.Fprintln(out, messages.Msg("cli.stats.tokens",
				formatCount(tokens["input_including_cache"]), formatCount(tokens["cache_read"]),
				formatCount(tokens["output"]), formatCount(tokens["total"])))
			if c, _ := tokens["completeness"].(string); c != "" && c != "complete" {
				fmt.Fprintln(out, messages.Msg("cli.stats.completeness", c))
			}
		}
	}
	if releases := object(overview, "releases"); releases != nil {
		fmt.Fprintln(out, messages.Msg("cli.stats.releases",
			formatCount(releases["total"]), formatCount(releases["succeeded"]), formatCount(releases["partial"]),
			formatCount(releases["failed"]), formatCount(releases["in_flight"]), formatCount(releases["rollbacks"]),
			formatPercent(messages, releases["success_rate"])))
	}
	if resources := object(overview, "resources"); resources != nil {
		printResources(out, messages, resources)
	}
	if attention, ok := overview["attention"].([]any); ok && len(attention) > 0 {
		fmt.Fprintln(out, messages.Msg("cli.stats.attention", fmt.Sprint(len(attention))))
		for _, raw := range attention {
			if item, ok := raw.(map[string]any); ok {
				fmt.Fprintf(out, "  - %s %s %s %s\n", item["occurred_at"], item["resource_type"], item["resource_id"], item["code"])
			}
		}
	}
	if c, _ := overview["completeness"].(string); c != "" {
		fmt.Fprintln(out, messages.Msg("cli.stats.completeness", c))
	}
}

func printResources(out io.Writer, messages *cli.Messages, resources map[string]any) {
	instances := object(resources, "instances")
	fmt.Fprintln(out, messages.Msg("cli.stats.resources",
		formatCount(resources["machines_online"]), formatCount(resources["machines_total"]),
		formatCount(valueOf(instances, "healthy")), formatCount(valueOf(instances, "total")),
		formatNumber(messages, resources["cpu_cores_used"]), formatNumber(messages, resources["memory_bytes_used"])))
	if reason, _ := resources["sample_reason"].(string); reason != "" {
		fmt.Fprintln(out, messages.Msg("cli.stats.resources_reason", reason))
	}
	if sampled, _ := resources["sample_sampled_at"].(string); sampled != "" {
		key := "cli.stats.resources_sample"
		if stale, _ := resources["sample_stale"].(bool); stale {
			key = "cli.stats.resources_stale"
		}
		fmt.Fprintln(out, messages.Msg(key, sampled, formatCount(resources["sample_targets_sampled"]), formatCount(resources["sample_targets_total"])))
	}
}

func object(source map[string]any, key string) map[string]any {
	v, _ := source[key].(map[string]any)
	return v
}
func valueOf(source map[string]any, key string) any { return source[key] }

func formatCount(value any) string {
	if n, ok := toFloat(value); ok {
		return withThousands(int64(n))
	}
	return "0"
}

func formatNumber(messages *cli.Messages, value any) string {
	n, ok := toFloat(value)
	if !ok {
		return messages.Msg("cli.stats.not_sampled")
	}
	if n == float64(int64(n)) {
		return withThousands(int64(n))
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

func formatPercent(messages *cli.Messages, value any) string {
	n, ok := toFloat(value)
	if !ok {
		return messages.Msg("cli.stats.missing", "zero_denominator")
	}
	return strconv.FormatFloat(n, 'f', 1, 64) + "%"
}

func formatDuration(messages *cli.Messages, value any) string {
	n, ok := toFloat(value)
	if !ok {
		return messages.Msg("cli.stats.missing", "no_samples")
	}
	ms := time.Duration(n) * time.Millisecond
	if ms < time.Second {
		return fmt.Sprintf("%dms", ms.Milliseconds())
	}
	if ms < time.Minute {
		return strconv.FormatFloat(ms.Seconds(), 'f', 1, 64) + "s"
	}
	return fmt.Sprintf("%dm%02ds", int(ms.Minutes()), int(ms.Seconds())%60)
}

func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case jsonNumber:
		parsed, err := v.Float64()
		return parsed, err == nil
	}
	return 0, false
}

func withThousands(value int64) string {
	digits, sign := strconv.FormatInt(value, 10), ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	if len(digits) <= 3 {
		return sign + digits
	}
	var b strings.Builder
	head := len(digits) % 3
	if head > 0 {
		b.WriteString(digits[:head])
	}
	for i := head; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+3])
	}
	return sign + b.String()
}
