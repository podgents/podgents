package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

func botBasePath(workspaceID, agentID string) string {
	return "/api/v1/workspaces/" + url.PathEscape(workspaceID) +
		"/agents/" + url.PathEscape(agentID) + "/bot"
}

func botConfigFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "delegated-by", Kind: cli.FlagString, Summary: "delegated user id for autonomous wakeups"},
		{Name: "slot", Kind: cli.FlagString, Summary: "preferred runtime pool slot id for autonomous wakeups"},
		{Name: "daily-wake-limit", Kind: cli.FlagInt, Summary: "maximum autonomous wakeups per day (0 disables)"},
		{Name: "daily-token-budget", Kind: cli.FlagString, Summary: "maximum tokens per day (0 uses workspace model quota only)"},
		{Name: "min-wake-interval", Kind: cli.FlagInt, Summary: "minimum seconds between autonomous wakeups"},
		{Name: "quiet-enable", Kind: cli.FlagBool, Summary: "enable quiet hours for autonomous wakeups"},
		{Name: "quiet-disable", Kind: cli.FlagBool, Summary: "disable quiet hours"},
		{Name: "quiet-start", Kind: cli.FlagString, Summary: "quiet hours start time (HH:MM)"},
		{Name: "quiet-end", Kind: cli.FlagString, Summary: "quiet hours end time (HH:MM)"},
		{Name: "quiet-tz", Kind: cli.FlagString, Summary: "IANA timezone for quiet hours and daily reset"},
		{Name: "heartbeat-enable", Kind: cli.FlagBool, Summary: "enable periodic heartbeat checks"},
		{Name: "heartbeat-disable", Kind: cli.FlagBool, Summary: "disable periodic heartbeat checks"},
		{Name: "heartbeat-interval", Kind: cli.FlagInt, Summary: "heartbeat interval in minutes (minimum 5)"},
		{Name: "heartbeat-prompt", Kind: cli.FlagString, Summary: "prompt sent on periodic heartbeat wakeups"},
		{Name: "desktop-preference", Kind: cli.FlagString, Summary: "desktop routing preference: host_first, virtual_first or virtual_only"},
		{Name: "desktop-source", Kind: cli.FlagString, Summary: "virtual desktop source: auto, local or pool"},
		{Name: "desktop-machine", Kind: cli.FlagString, Summary: "pinned remote virtual desktop host machine id (empty clears to auto-schedule)"},
	}
}

func (inv *invocation) buildBotConfigBody() (map[string]any, error) {
	for _, pair := range [][2]string{{"quiet-enable", "quiet-disable"}, {"heartbeat-enable", "heartbeat-disable"}} {
		if inv.flags.Bool(pair[0]) && inv.flags.Bool(pair[1]) {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
				Details: map[string]any{"flag": "--" + pair[0], "conflicts_with": "--" + pair[1]}}
		}
	}
	body := map[string]any{}
	if inv.flags.Changed("delegated-by") {
		body["delegated_by"] = strings.TrimSpace(inv.flags.String("delegated-by"))
	}
	if inv.flags.Changed("slot") {
		body["wake_slot_id"] = strings.TrimSpace(inv.flags.String("slot"))
	}
	if inv.flags.Changed("daily-wake-limit") {
		body["daily_wake_limit"] = inv.flags.Int("daily-wake-limit")
	}
	if inv.flags.Changed("daily-token-budget") {
		raw := strings.TrimSpace(inv.flags.String("daily-token-budget"))
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--daily-token-budget", "reason": "non_negative_integer_required"}}
		}
		body["daily_token_budget"] = parsed
	}
	if inv.flags.Changed("min-wake-interval") {
		body["min_wake_interval_seconds"] = inv.flags.Int("min-wake-interval")
	}
	if inv.flags.Changed("quiet-enable") || inv.flags.Changed("quiet-disable") ||
		inv.flags.Changed("quiet-start") || inv.flags.Changed("quiet-end") || inv.flags.Changed("quiet-tz") {
		qh := map[string]any{
			"enabled":  inv.flags.Bool("quiet-enable"),
			"start":    strings.TrimSpace(inv.flags.String("quiet-start")),
			"end":      strings.TrimSpace(inv.flags.String("quiet-end")),
			"timezone": strings.TrimSpace(inv.flags.String("quiet-tz")),
		}
		if inv.flags.Bool("quiet-disable") {
			qh["enabled"] = false
		}
		body["quiet_hours"] = qh
	}
	if inv.flags.Bool("heartbeat-enable") {
		body["heartbeat_enabled"] = true
	}
	if inv.flags.Bool("heartbeat-disable") {
		body["heartbeat_enabled"] = false
	}
	if inv.flags.Changed("heartbeat-interval") {
		body["heartbeat_interval_minutes"] = inv.flags.Int("heartbeat-interval")
	}
	if inv.flags.Changed("heartbeat-prompt") {
		body["heartbeat_prompt"] = strings.TrimSpace(inv.flags.String("heartbeat-prompt"))
	}
	if inv.flags.Changed("desktop-preference") {
		body["desktop_preference"] = strings.TrimSpace(inv.flags.String("desktop-preference"))
	}
	if inv.flags.Changed("desktop-source") {
		body["desktop_source"] = strings.TrimSpace(inv.flags.String("desktop-source"))
	}
	if inv.flags.Changed("desktop-machine") {
		body["desktop_machine_id"] = strings.TrimSpace(inv.flags.String("desktop-machine"))
	}
	return body, nil
}

func (inv *invocation) readInlineOrFile(textFlag, fileFlag, label string, required bool) (string, error) {
	hasText := inv.flags.Changed(textFlag)
	hasFile := inv.flags.Changed(fileFlag)
	if hasText && hasFile {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--" + textFlag, "conflicts_with": "--" + fileFlag}}
	}
	if hasFile {
		return inv.readInput(fileFlag, label)
	}
	if hasText {
		return inv.flags.String(textFlag), nil
	}
	if required {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--" + textFlag + "/--" + fileFlag, "field": label}}
	}
	return "", nil
}

func runBotGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, botBasePath(ws, agentID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotEnable(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := inv.buildBotConfigBody()
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/enable", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := inv.buildBotConfigBody()
	if err != nil {
		return inv.out.Error(err)
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{
			Code:    "cli.usage",
			Reason:  "missing_flag",
			Details: map[string]any{"detail": "at least one configuration flag is required"},
		})
	}
	raw, _, err := inv.call(http.MethodPatch, botBasePath(ws, agentID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotAction(inv *invocation, suffix string) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+suffix, nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotDisable(inv *invocation) int { return runBotAction(inv, "/disable") }
func runBotPause(inv *invocation) int   { return runBotAction(inv, "/pause") }
func runBotResume(inv *invocation) int  { return runBotAction(inv, "/resume") }

func runBotWake(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	prompt, err := inv.readInlineOrFile("prompt", "prompt-file", "prompt", false)
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if strings.TrimSpace(prompt) != "" {
		body["prompt"] = strings.TrimSpace(prompt)
	}
	if slot := strings.TrimSpace(inv.flags.String("slot")); slot != "" {
		body["slot_id"] = slot
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/wake", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWakeups(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if src := strings.TrimSpace(inv.flags.String("source")); src != "" {
		query.Set("source", src)
	}
	if st := strings.TrimSpace(inv.flags.String("status")); st != "" {
		query.Set("status", st)
	}
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/wakeups",
		columns: []string{"id", "source", "status", "scheduled_at", "finished_at", "run_id", "reason"},
	}, query)
}

func runBotMemoryGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, botBasePath(ws, agentID)+"/memory", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotMemorySet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	content, err := inv.readInlineOrFile("content", "file", "content", true)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPut, botBasePath(ws, agentID)+"/memory", nil, map[string]any{"content": content})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotMemoryAppend(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	content, err := inv.readInlineOrFile("content", "file", "content", true)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/memory/append", nil, map[string]any{"content": content})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotMemoryClear(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("bot memory clear"); err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodDelete, botBasePath(ws, agentID)+"/memory", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotMemoryList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if k := strings.TrimSpace(inv.flags.String("kind")); k != "" {
		query.Set("kind", k)
	}
	if st := strings.TrimSpace(inv.flags.String("status")); st != "" {
		query.Set("status", st)
	}
	if tag := strings.TrimSpace(inv.flags.String("tag")); tag != "" {
		query.Set("tag", tag)
	}
	if inv.flags.Bool("pinned") {
		query.Set("pinned", "true")
	}
	if q := strings.TrimSpace(inv.flags.String("query")); q != "" {
		query.Set("q", q)
	}
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/memory/entries",
		columns: []string{"id", "kind", "status", "importance", "pinned", "retention", "recall_count", "summary", "updated_at"},
	}, query)
}

func runBotMemoryRemember(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	summary := strings.TrimSpace(inv.flags.String("summary"))
	if summary == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--summary"}})
	}
	content, err := inv.readInlineOrFile("content", "content-file", "content", true)
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"summary": summary,
		"content": content,
	}
	if kind := strings.TrimSpace(inv.flags.String("kind")); kind != "" {
		body["kind"] = kind
	}
	if inv.flags.Changed("importance") {
		body["importance"] = inv.flags.Int("importance")
	}
	if tags := inv.flags.Strings("tag"); len(tags) > 0 {
		body["tags"] = tags
	}
	if inv.flags.Bool("pin") {
		body["pinned"] = true
	}
	if sup := strings.TrimSpace(inv.flags.String("supersedes")); sup != "" {
		body["supersedes_id"] = sup
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/memory/entries", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotMemoryRecall(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if q := strings.TrimSpace(inv.flags.String("query")); q != "" {
		body["query"] = q
	}
	if k := strings.TrimSpace(inv.flags.String("kind")); k != "" {
		body["kind"] = k
	}
	if tags := inv.flags.Strings("tag"); len(tags) > 0 {
		body["tags"] = tags
	}
	if inv.flags.Changed("limit") {
		body["limit"] = inv.flags.Int("limit")
	}
	if inv.flags.Bool("include-archived") {
		body["include_archived"] = true
	}
	if inv.flags.Bool("no-reinforce") {
		body["reinforce"] = false
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/memory/recall", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotMemoryUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	entryID, err := inv.arg(1, "entry-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.flags.Bool("pin") && inv.flags.Bool("unpin") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--pin", "conflicts_with": "--unpin"}})
	}
	if inv.flags.Bool("archive") && inv.flags.Bool("restore") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--archive", "conflicts_with": "--restore"}})
	}
	if inv.flags.Changed("tag") && inv.flags.Bool("clear-tags") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--tag", "conflicts_with": "--clear-tags"}})
	}

	body := map[string]any{}
	if inv.flags.Changed("kind") {
		body["kind"] = strings.TrimSpace(inv.flags.String("kind"))
	}
	if inv.flags.Changed("summary") {
		body["summary"] = strings.TrimSpace(inv.flags.String("summary"))
	}
	if inv.flags.Changed("content") || inv.flags.Changed("content-file") {
		content, err := inv.readInlineOrFile("content", "content-file", "content", false)
		if err != nil {
			return inv.out.Error(err)
		}
		body["content"] = content
	}
	if inv.flags.Changed("importance") {
		body["importance"] = inv.flags.Int("importance")
	}
	if inv.flags.Bool("clear-tags") {
		body["tags"] = []string{}
	} else if inv.flags.Changed("tag") {
		body["tags"] = inv.flags.Strings("tag")
	}
	if inv.flags.Bool("pin") {
		body["pinned"] = true
	}
	if inv.flags.Bool("unpin") {
		body["pinned"] = false
	}
	if inv.flags.Bool("archive") {
		body["status"] = "archived"
	}
	if inv.flags.Bool("restore") {
		body["status"] = "active"
	}
	raw, _, err := inv.call(http.MethodPatch,
		botBasePath(ws, agentID)+"/memory/entries/"+url.PathEscape(entryID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotMemoryForget(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	entryID, err := inv.arg(1, "entry-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("bot memory forget"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		botBasePath(ws, agentID)+"/memory/entries/"+url.PathEscape(entryID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runBotMemoryConsolidate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Bool("distill") {
		body["distill"] = true
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/memory/consolidate", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotTodoList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if st := strings.TrimSpace(inv.flags.String("status")); st != "" {
		query.Set("status", st)
	}
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/todos",
		columns: []string{"id", "status", "title", "due_at", "follow_up_at", "version", "updated_at"},
	}, query)
}

func runBotTodoAdd(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	title := strings.TrimSpace(inv.flags.String("title"))
	if title == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--title"}})
	}
	body := map[string]any{"title": title}
	if note := strings.TrimSpace(inv.flags.String("note")); note != "" {
		body["note"] = note
	}
	if rawDue := strings.TrimSpace(inv.flags.String("due-at")); rawDue != "" {
		parsed, pErr := time.Parse(time.RFC3339, rawDue)
		if pErr != nil {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--due-at", "reason": "invalid_rfc3339"}})
		}
		body["due_at"] = parsed.UTC().Format(time.RFC3339)
	}
	if rawFollow := strings.TrimSpace(inv.flags.String("follow-up-at")); rawFollow != "" {
		parsed, pErr := time.Parse(time.RFC3339, rawFollow)
		if pErr != nil {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--follow-up-at", "reason": "invalid_rfc3339"}})
		}
		body["follow_up_at"] = parsed.UTC().Format(time.RFC3339)
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/todos", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotTodoDone(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	todoID, err := inv.arg(1, "todo-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPatch,
		botBasePath(ws, agentID)+"/todos/"+url.PathEscape(todoID),
		nil, map[string]any{"status": "done"})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotTodoRemove(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	todoID, err := inv.arg(1, "todo-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("bot todo remove"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		botBasePath(ws, agentID)+"/todos/"+url.PathEscape(todoID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runBotFollowupList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if st := strings.TrimSpace(inv.flags.String("status")); st != "" {
		query.Set("status", st)
	}
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/followups",
		columns: []string{"id", "status", "scheduled_at", "todo_id", "prompt", "reason"},
	}, query)
}

func runBotFollowupAdd(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	prompt, err := inv.readInlineOrFile("prompt", "prompt-file", "prompt", true)
	if err != nil {
		return inv.out.Error(err)
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--prompt/--prompt-file"}})
	}
	hasIn := inv.flags.Changed("in")
	hasAt := inv.flags.Changed("at")
	if hasIn && hasAt {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--in", "conflicts_with": "--at"}})
	}
	if !hasIn && !hasAt {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--in/--at"}})
	}
	body := map[string]any{"prompt": prompt}
	if hasIn {
		dur := inv.flags.Duration("in")
		secs := int(dur / time.Second)
		if secs <= 0 {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--in", "reason": "positive_duration_required"}})
		}
		body["in_seconds"] = secs
	} else {
		rawAt := strings.TrimSpace(inv.flags.String("at"))
		parsed, pErr := time.Parse(time.RFC3339, rawAt)
		if pErr != nil {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--at", "reason": "invalid_rfc3339"}})
		}
		body["scheduled_at"] = parsed.UTC().Format(time.RFC3339)
	}
	if todoID := strings.TrimSpace(inv.flags.String("todo")); todoID != "" {
		body["todo_id"] = todoID
	}
	if slot := strings.TrimSpace(inv.flags.String("slot")); slot != "" {
		body["slot_id"] = slot
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/followups", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotFollowupCancel(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	followupID, err := inv.arg(1, "followup-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodDelete,
		botBasePath(ws, agentID)+"/followups/"+url.PathEscape(followupID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func parseFieldFilterFlags(raw []string) ([]map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]map[string]string, 0, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if path, val, ok := strings.Cut(trimmed, "~="); ok {
			path = strings.TrimSpace(path)
			if path == "" {
				return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
					Details: map[string]any{"flag": "--field", "reason": "expected_path_op_value"}}
			}
			out = append(out, map[string]string{"path": path, "op": "contains", "value": strings.TrimSpace(val)})
			continue
		}
		if path, val, ok := strings.Cut(trimmed, "="); ok {
			path = strings.TrimSpace(path)
			if path == "" {
				return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
					Details: map[string]any{"flag": "--field", "reason": "expected_path_op_value"}}
			}
			out = append(out, map[string]string{"path": path, "op": "equals", "value": strings.TrimSpace(val)})
			continue
		}
		return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--field", "reason": "expected_path=value_or_path~=value"}}
	}
	return out, nil
}

func parseHeaderFlags(raw []string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for _, entry := range raw {
		key, val, ok := strings.Cut(entry, ":")
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if !ok || key == "" {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--header", "reason": "expected_key_colon_value"}}
		}
		out[key] = val
	}
	return out, nil
}

func runBotWatcherList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path: botBasePath(ws, agentID) + "/watchers",
		columns: []string{
			"id", "name", "kind", "interval_minutes", "enabled",
			"skip_unchanged_count", "skip_filtered_count", "trigger_count", "last_checked_at", "last_error",
		},
	}, nil)
}

func runBotWatcherCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	kind := strings.ToLower(strings.TrimSpace(inv.flags.String("kind")))
	target := strings.TrimSpace(inv.flags.String("target"))
	if name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag", Details: map[string]any{"flag": "--name"}})
	}
	if kind == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag", Details: map[string]any{"flag": "--kind"}})
	}
	if target == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag", Details: map[string]any{"flag": "--target"}})
	}
	prompt, err := inv.readInlineOrFile("prompt", "prompt-file", "prompt", false)
	if err != nil {
		return inv.out.Error(err)
	}
	headers, err := parseHeaderFlags(inv.flags.Strings("header"))
	if err != nil {
		return inv.out.Error(err)
	}
	fields, err := parseFieldFilterFlags(inv.flags.Strings("field"))
	if err != nil {
		return inv.out.Error(err)
	}

	body := map[string]any{
		"name":   name,
		"kind":   kind,
		"target": target,
	}
	if strings.TrimSpace(prompt) != "" {
		body["prompt"] = strings.TrimSpace(prompt)
	}
	if inv.flags.Changed("interval") {
		body["interval_minutes"] = inv.flags.Int("interval")
	}
	if slot := strings.TrimSpace(inv.flags.String("slot")); slot != "" {
		body["slot_id"] = slot
	}
	if inv.flags.Bool("disabled") {
		body["enabled"] = false
	}
	cfg := map[string]any{}
	if m := strings.TrimSpace(inv.flags.String("method")); m != "" {
		cfg["method"] = strings.ToUpper(m)
	}
	if len(headers) > 0 {
		cfg["headers"] = headers
	}
	if cwd := strings.TrimSpace(inv.flags.String("cwd")); cwd != "" {
		cfg["cwd"] = cwd
	}
	if inv.flags.Changed("probe-timeout") {
		cfg["timeout_seconds"] = inv.flags.Int("probe-timeout")
	}
	if len(cfg) > 0 {
		body["config"] = cfg
	}
	filter := map[string]any{}
	if kws := inv.flags.Strings("keyword"); len(kws) > 0 {
		filter["keywords"] = kws
	}
	if len(fields) > 0 {
		filter["field_filters"] = fields
	}
	if len(filter) > 0 {
		body["filter"] = filter
	}

	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/watchers", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWatcherUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	watcherID, err := inv.arg(1, "watcher-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.flags.Bool("enable") && inv.flags.Bool("disable") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--enable", "conflicts_with": "--disable"}})
	}
	if inv.flags.Changed("keyword") && inv.flags.Bool("clear-keywords") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--keyword", "conflicts_with": "--clear-keywords"}})
	}
	if inv.flags.Changed("field") && inv.flags.Bool("clear-fields") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--field", "conflicts_with": "--clear-fields"}})
	}

	body := map[string]any{}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("target") {
		body["target"] = strings.TrimSpace(inv.flags.String("target"))
	}
	if inv.flags.Changed("interval") {
		body["interval_minutes"] = inv.flags.Int("interval")
	}
	if inv.flags.Changed("prompt") || inv.flags.Changed("prompt-file") {
		prompt, err := inv.readInlineOrFile("prompt", "prompt-file", "prompt", false)
		if err != nil {
			return inv.out.Error(err)
		}
		body["prompt"] = strings.TrimSpace(prompt)
	}
	if inv.flags.Changed("slot") {
		body["slot_id"] = strings.TrimSpace(inv.flags.String("slot"))
	}
	if inv.flags.Bool("enable") {
		body["enabled"] = true
	}
	if inv.flags.Bool("disable") {
		body["enabled"] = false
	}
	if inv.flags.Changed("method") || inv.flags.Changed("header") || inv.flags.Changed("cwd") || inv.flags.Changed("probe-timeout") {
		cfg := map[string]any{}
		if inv.flags.Changed("method") {
			cfg["method"] = strings.ToUpper(strings.TrimSpace(inv.flags.String("method")))
		}
		if inv.flags.Changed("header") {
			headers, err := parseHeaderFlags(inv.flags.Strings("header"))
			if err != nil {
				return inv.out.Error(err)
			}
			cfg["headers"] = headers
		}
		if inv.flags.Changed("cwd") {
			cfg["cwd"] = strings.TrimSpace(inv.flags.String("cwd"))
		}
		if inv.flags.Changed("probe-timeout") {
			cfg["timeout_seconds"] = inv.flags.Int("probe-timeout")
		}
		body["config"] = cfg
	}
	if inv.flags.Changed("keyword") || inv.flags.Bool("clear-keywords") ||
		inv.flags.Changed("field") || inv.flags.Bool("clear-fields") {
		filter := map[string]any{}
		if inv.flags.Bool("clear-keywords") {
			filter["keywords"] = []string{}
		} else if inv.flags.Changed("keyword") {
			filter["keywords"] = inv.flags.Strings("keyword")
		}
		if inv.flags.Bool("clear-fields") {
			filter["field_filters"] = []map[string]string{}
		} else if inv.flags.Changed("field") {
			fields, err := parseFieldFilterFlags(inv.flags.Strings("field"))
			if err != nil {
				return inv.out.Error(err)
			}
			filter["field_filters"] = fields
		}
		body["filter"] = filter
	}

	raw, _, err := inv.call(http.MethodPatch,
		botBasePath(ws, agentID)+"/watchers/"+url.PathEscape(watcherID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWatcherDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	watcherID, err := inv.arg(1, "watcher-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("bot watcher delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		botBasePath(ws, agentID)+"/watchers/"+url.PathEscape(watcherID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runBotWatcherRun(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	watcherID, err := inv.arg(1, "watcher-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		botBasePath(ws, agentID)+"/watchers/"+url.PathEscape(watcherID)+"/run", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWebhookList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path: botBasePath(ws, agentID) + "/webhooks",
		columns: []string{
			"id", "name", "enabled", "secret_version",
			"skip_filtered_count", "trigger_count", "last_received_at", "webhook_url",
		},
	}, nil)
}

func runBotWebhookCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	if name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag", Details: map[string]any{"flag": "--name"}})
	}
	prompt, err := inv.readInlineOrFile("prompt", "prompt-file", "prompt", false)
	if err != nil {
		return inv.out.Error(err)
	}
	fields, err := parseFieldFilterFlags(inv.flags.Strings("field"))
	if err != nil {
		return inv.out.Error(err)
	}

	body := map[string]any{"name": name}
	if events := inv.flags.Strings("event"); len(events) > 0 {
		body["event_types"] = events
	}
	if kws := inv.flags.Strings("keyword"); len(kws) > 0 {
		body["keywords"] = kws
	}
	if len(fields) > 0 {
		body["field_filters"] = fields
	}
	if strings.TrimSpace(prompt) != "" {
		body["prompt"] = strings.TrimSpace(prompt)
	}
	if slot := strings.TrimSpace(inv.flags.String("slot")); slot != "" {
		body["slot_id"] = slot
	}
	if inv.flags.Bool("disabled") {
		body["enabled"] = false
	}

	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/webhooks", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWebhookUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	webhookID, err := inv.arg(1, "webhook-id")
	if err != nil {
		return inv.out.Error(err)
	}
	for _, pair := range [][2]string{
		{"enable", "disable"},
		{"event", "clear-events"},
		{"keyword", "clear-keywords"},
		{"field", "clear-fields"},
	} {
		left := inv.flags.Changed(pair[0])
		if pair[0] == "enable" {
			left = inv.flags.Bool("enable")
		}
		if left && inv.flags.Bool(pair[1]) {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
				Details: map[string]any{"flag": "--" + pair[0], "conflicts_with": "--" + pair[1]}})
		}
	}

	body := map[string]any{}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Bool("clear-events") {
		body["event_types"] = []string{}
	} else if inv.flags.Changed("event") {
		body["event_types"] = inv.flags.Strings("event")
	}
	if inv.flags.Bool("clear-keywords") {
		body["keywords"] = []string{}
	} else if inv.flags.Changed("keyword") {
		body["keywords"] = inv.flags.Strings("keyword")
	}
	if inv.flags.Bool("clear-fields") {
		body["field_filters"] = []map[string]string{}
	} else if inv.flags.Changed("field") {
		fields, err := parseFieldFilterFlags(inv.flags.Strings("field"))
		if err != nil {
			return inv.out.Error(err)
		}
		body["field_filters"] = fields
	}
	if inv.flags.Changed("prompt") || inv.flags.Changed("prompt-file") {
		prompt, err := inv.readInlineOrFile("prompt", "prompt-file", "prompt", false)
		if err != nil {
			return inv.out.Error(err)
		}
		body["prompt"] = strings.TrimSpace(prompt)
	}
	if inv.flags.Changed("slot") {
		body["slot_id"] = strings.TrimSpace(inv.flags.String("slot"))
	}
	if inv.flags.Bool("enable") {
		body["enabled"] = true
	}
	if inv.flags.Bool("disable") {
		body["enabled"] = false
	}

	raw, _, err := inv.call(http.MethodPatch,
		botBasePath(ws, agentID)+"/webhooks/"+url.PathEscape(webhookID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWebhookRotateSecret(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	webhookID, err := inv.arg(1, "webhook-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("bot webhook rotate-secret"); err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		botBasePath(ws, agentID)+"/webhooks/"+url.PathEscape(webhookID)+"/rotate-secret", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWebhookTest(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	webhookID, err := inv.arg(1, "webhook-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if ev := strings.TrimSpace(inv.flags.String("event")); ev != "" {
		body["event_type"] = ev
	}
	if inv.flags.Changed("payload") || inv.flags.Changed("payload-file") {
		rawPayload, err := inv.readInlineOrFile("payload", "payload-file", "payload", false)
		if err != nil {
			return inv.out.Error(err)
		}
		var parsed any
		if err := json.Unmarshal([]byte(rawPayload), &parsed); err != nil {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--payload", "reason": "invalid_json"}})
		}
		body["payload"] = parsed
	}
	raw, _, err := inv.call(http.MethodPost,
		botBasePath(ws, agentID)+"/webhooks/"+url.PathEscape(webhookID)+"/test", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotWebhookDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	webhookID, err := inv.arg(1, "webhook-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("bot webhook delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		botBasePath(ws, agentID)+"/webhooks/"+url.PathEscape(webhookID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func (inv *invocation) resolveBotAgentOrSelf(index int) (string, error) {
	flagAgent := strings.TrimSpace(inv.flags.String("agent"))
	var posAgent string
	if index < len(inv.args) {
		posAgent = strings.TrimSpace(inv.args[index])
	}
	if flagAgent != "" && posAgent != "" && flagAgent != posAgent {
		return "", &cli.UsageError{
			Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flag": "--agent", "argument": posAgent},
		}
	}
	if posAgent != "" {
		return posAgent, nil
	}
	if flagAgent != "" {
		return flagAgent, nil
	}
	return "self", nil
}

func runBotTakeoverList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.resolveBotAgentOrSelf(0)
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if st := strings.TrimSpace(inv.flags.String("status")); st != "" {
		query.Set("status", st)
	}
	if topicID := strings.TrimSpace(inv.flags.String("topic")); topicID != "" {
		query.Set("topic_id", topicID)
	}
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/takeovers",
		columns: []string{"id", "topic_id", "status", "reason", "session_name", "controller_name", "expires_at", "created_at"},
	}, query)
}

func runBotTakeoverRequest(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.resolveBotAgentOrSelf(0)
	if err != nil {
		return inv.out.Error(err)
	}
	reason := strings.TrimSpace(inv.flags.String("reason"))
	if reason == "" {
		return inv.out.Error(&cli.UsageError{
			Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--reason"},
		})
	}
	body := map[string]any{"reason": reason}
	if topicID := strings.TrimSpace(inv.flags.String("topic")); topicID != "" {
		body["topic_id"] = topicID
	}
	if rawURL := strings.TrimSpace(inv.flags.String("url")); rawURL != "" {
		body["target_url"] = rawURL
	}
	if session := strings.TrimSpace(inv.flags.String("session")); session != "" {
		body["session_name"] = session
	}
	if inv.flags.Changed("expires-in") {
		dur := inv.flags.Duration("expires-in")
		secs := int(dur / time.Second)
		if secs < 60 {
			return inv.out.Error(&cli.UsageError{
				Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--expires-in", "reason": "minimum_60s"},
			})
		}
		body["expires_in_seconds"] = secs
	}
	raw, _, err := inv.call(http.MethodPost, botBasePath(ws, agentID)+"/takeovers", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotTakeoverAction(inv *invocation, suffix string, allowNote bool, allowSelfSingleArg bool) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	var agentID, takeoverID string
	if allowSelfSingleArg && len(inv.args) == 1 {
		agentID = strings.TrimSpace(inv.flags.String("agent"))
		if agentID == "" {
			agentID = "self"
		}
		takeoverID = strings.TrimSpace(inv.args[0])
	} else {
		agentID, err = inv.arg(0, "agent")
		if err != nil {
			return inv.out.Error(err)
		}
		takeoverID, err = inv.arg(1, "takeover-id")
		if err != nil {
			return inv.out.Error(err)
		}
	}
	var body map[string]any
	if allowNote {
		if note := strings.TrimSpace(inv.flags.String("note")); note != "" {
			body = map[string]any{"note": note}
		}
	}
	raw, _, err := inv.call(http.MethodPost,
		botBasePath(ws, agentID)+"/takeovers/"+url.PathEscape(takeoverID)+suffix, nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runBotTakeoverStart(inv *invocation) int {
	return runBotTakeoverAction(inv, "/start", false, false)
}

func runBotTakeoverRelease(inv *invocation) int {
	return runBotTakeoverAction(inv, "/release", false, false)
}

func runBotTakeoverComplete(inv *invocation) int {
	return runBotTakeoverAction(inv, "/complete", true, false)
}

func runBotTakeoverSkip(inv *invocation) int {
	return runBotTakeoverAction(inv, "/skip", true, false)
}

func runBotTakeoverCancel(inv *invocation) int {
	return runBotTakeoverAction(inv, "/cancel", true, true)
}

func runBotArchiveList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/archives",
		columns: []string{"session_epoch", "tool", "start_sequence", "end_sequence", "message_count", "summary_kind", "title", "ended_at"},
	}, url.Values{})
}

func runBotArchiveSearch(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	queryText := strings.TrimSpace(inv.flags.String("query"))
	if queryText == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--query"}})
	}
	query := url.Values{}
	query.Set("query", queryText)
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/archives",
		columns: []string{"session_epoch", "tool", "start_sequence", "end_sequence", "message_count", "summary_kind", "title", "ended_at"},
	}, query)
}

func runBotArchiveMessages(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	epoch := inv.flags.Int("epoch")
	if epoch < 1 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--epoch", "reason": "positive_integer_required"}})
	}
	path := botBasePath(ws, agentID) + "/archives/" + strconv.Itoa(epoch) + "/messages"
	tool := strings.TrimSpace(inv.flags.String("tool"))
	queryText := strings.TrimSpace(inv.flags.String("query"))
	after := int64(0)
	if inv.flags.Changed("after-sequence") {
		after = int64(inv.flags.Int("after-sequence"))
	}
	limit := inv.flags.Int("limit")
	items := make([]json.RawMessage, 0, 16)
	truncated := false
	for {
		query := url.Values{}
		if tool != "" {
			query.Set("tool", tool)
		}
		if after > 0 {
			query.Set("after_sequence", strconv.FormatInt(after, 10))
		}
		if queryText != "" {
			query.Set("query", queryText)
		}
		if limit > 0 {
			query.Set("limit", strconv.Itoa(limit))
		}
		page, hasMore, last, err := inv.fetchMessages(path, query)
		if err != nil {
			return inv.out.Error(err)
		}
		items = append(items, page...)
		if last > after {
			after = last
		}
		if !inv.flags.Bool("all") || !hasMore {
			truncated = hasMore
			break
		}
	}
	next := ""
	if truncated {
		next = strconv.FormatInt(after, 10)
	}
	return inv.outputList(items, next, truncated,
		[]string{"sequence", "author_kind", "author_id", "state", "body_format", "created_at"})
}
