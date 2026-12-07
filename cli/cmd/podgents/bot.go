package main

import (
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
