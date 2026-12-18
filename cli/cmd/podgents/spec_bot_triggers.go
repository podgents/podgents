package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func botTriggerCommands() []command {
	const base = "/api/v1/workspaces/{ws}/agents/{0}/bot"
	return []command{
		cmdList("bot watcher list", "list zero-token change watchers for a bot", v1.PermTopicMessage, base+"/watchers", false,
			"id name kind interval_minutes enabled skip_unchanged_count skip_filtered_count trigger_count last_checked_at last_error", "agent"),
		cmdAct("bot watcher create", "create a zero-token change watcher for a bot", v1.PermAgentManageAny, http.MethodPost, base+"/watchers", "agent",
			bParam(fReq("name", "short watcher name"), fieldSpec{flag: "name"}), pFlag(fReq("kind", "http, command or file")),
			bParam(fReq("target", "URL, shell command, or local file path"), fieldSpec{flag: "target"}),
			bIntCh("interval", "interval_minutes", "check interval in minutes (5-1440, default 15)"),
			bInlineFile("prompt", "prompt-file", "prompt", "inline instruction when a change triggers a wakeup", "file containing instruction (- for stdin)", "prompt", false, false, true),
			bStr("slot", "slot_id", "optional runtime pool slot id"), pFlag(fStr("method", "HTTP method (GET or HEAD)")),
			pRep(fStr("header", "repeatable HTTP header (Key: Value)")), pFlag(fStr("cwd", "working directory for command watcher")),
			pFlag(fInt("probe-timeout", "probe timeout in seconds")), pRep(fStr("keyword", "repeatable case-insensitive keyword filter")),
			pRep(fStr("field", "repeatable JSON field filter (path=value or path~=value)")),
			bBoolFalse("disabled", "enabled", "create watcher in disabled state")).reqFlags("name", "kind", "target").
			postBody(func(inv *invocation, _ string, body map[string]any) error {
				body["kind"] = strings.ToLower(strings.TrimSpace(inv.flags.String("kind")))
				return postBotWatcherBody(inv, body, false)
			}),
		cmdAct("bot watcher update", "update a bot change watcher", v1.PermAgentManageAny, http.MethodPatch, base+"/watchers/{1}", "agent watcher-id",
			bStrCh("name", "", "new watcher name"), bStrCh("target", "", "new URL, command, or file path"),
			bIntCh("interval", "interval_minutes", "new check interval in minutes (5-1440)"),
			bInlineFile("prompt", "prompt-file", "prompt", "inline instruction", "file containing instruction (- for stdin)", "prompt", false, true, true),
			bStrCh("slot", "slot_id", "runtime pool slot id (empty clears)"), pFlag(fStr("method", "HTTP method (GET or HEAD)")),
			pRep(fStr("header", "repeatable HTTP header (Key: Value)")), pFlag(fStr("cwd", "working directory for command watcher")),
			pFlag(fInt("probe-timeout", "probe timeout in seconds")), pRep(fStr("keyword", "repeatable keyword filter (replaces list)")),
			pFlag(fBool("clear-keywords", "clear all keyword filters")), pRep(fStr("field", "repeatable JSON field filter (path=value or path~=value)")),
			pFlag(fBool("clear-fields", "clear all JSON field filters")),
			bToggleReason("enable", "disable", "enabled", "enable the watcher", "disable the watcher", "conflicting_flags")).
			initBody(func(inv *invocation, _ string) (map[string]any, error) {
				return map[string]any{}, checkFlagConflicts(inv, [][2]string{{"enable", "disable"}, {"keyword", "clear-keywords"}, {"field", "clear-fields"}})
			}).
			postBody(func(inv *invocation, _ string, body map[string]any) error { return postBotWatcherBody(inv, body, true) }),
		cmdDel("bot watcher delete", "delete a bot change watcher", v1.PermAgentManageAny, base+"/watchers/{1}", "agent watcher-id"),
		cmdAct("bot watcher run", "run a bot change watcher check immediately", v1.PermAgentManageAny, http.MethodPost, base+"/watchers/{1}/run", "agent watcher-id"),

		cmdList("bot webhook list", "list signed inbound webhooks for a bot", v1.PermTopicMessage, base+"/webhooks", false,
			"id name enabled secret_version skip_filtered_count trigger_count last_received_at webhook_url", "agent"),
		cmdAct("bot webhook create", "create a signed inbound webhook (returns whsec_ secret once)", v1.PermAgentManageAny, http.MethodPost, base+"/webhooks", "agent",
			bParam(fReq("name", "short webhook name"), fieldSpec{flag: "name"}),
			bRepeat("event", "event_types", "repeatable allowed event type", false, true),
			pRep(fStr("keyword", "repeatable case-insensitive keyword filter")), pRep(fStr("field", "repeatable JSON field filter (path=value or path~=value)")),
			bInlineFile("prompt", "prompt-file", "prompt", "inline instruction when a delivery triggers a wakeup", "file containing instruction (- for stdin)", "prompt", false, false, true),
			bStr("slot", "slot_id", "optional runtime pool slot id"), bBoolFalse("disabled", "enabled", "create webhook in disabled state")).
			scope("secrets").reqFlags("name").postBody(func(inv *invocation, _ string, body map[string]any) error { return applyBotFilters(inv, body, false) }),
		cmdAct("bot webhook update", "update a bot inbound webhook", v1.PermAgentManageAny, http.MethodPatch, base+"/webhooks/{1}", "agent webhook-id",
			bStrCh("name", "", "new webhook name"), bRepeatClear("event", "clear-events", "event_types", "repeatable allowed event type (replaces list)", "clear event type whitelist"),
			pRep(fStr("keyword", "repeatable keyword filter (replaces list)")), pFlag(fBool("clear-keywords", "clear all keyword filters")),
			pRep(fStr("field", "repeatable JSON field filter (path=value or path~=value)")), pFlag(fBool("clear-fields", "clear all JSON field filters")),
			bInlineFile("prompt", "prompt-file", "prompt", "inline instruction", "file containing instruction (- for stdin)", "prompt", false, true, true),
			bStrCh("slot", "slot_id", "runtime pool slot id (empty clears)"),
			bToggleReason("enable", "disable", "enabled", "enable the webhook", "disable the webhook", "conflicting_flags")).
			initBody(func(inv *invocation, _ string) (map[string]any, error) {
				return map[string]any{}, checkFlagConflicts(inv, [][2]string{{"enable", "disable"}, {"event", "clear-events"}, {"keyword", "clear-keywords"}, {"field", "clear-fields"}})
			}).
			postBody(func(inv *invocation, _ string, body map[string]any) error { return applyBotFilters(inv, body, true) }),
		cmdAct("bot webhook rotate-secret", "rotate a bot webhook signing secret (returns new whsec_ once)", v1.PermAgentManageAny, http.MethodPost, base+"/webhooks/{1}/rotate-secret", "agent webhook-id").
			scope("secrets").confirmYes(),
		cmdAct("bot webhook test", "send a signed synthetic test event to a bot webhook", v1.PermAgentManageAny, http.MethodPost, base+"/webhooks/{1}/test", "agent webhook-id",
			pFlag(fStr("event", "optional event type override")), pFlag(fStr("payload", "optional inline JSON payload")),
			pFlag(fStr("payload-file", "optional file containing JSON payload (- for stdin)"))).buildBody(buildBotWebhookTestBody),
		cmdDel("bot webhook delete", "delete a bot inbound webhook and clear its secret", v1.PermAgentManageAny, base+"/webhooks/{1}", "agent webhook-id"),

		cmdCustom("bot takeover list", "list human takeover requests for a bot", v1.PermTopicMessage, "read", "list", 1, runBotTakeoverList,
			fStr("agent", "target bot agent id (defaults to self in agent runs)"), fStr("topic", "optional topic id filter"),
			fStr("status", "active, pending, in_control, completed, skipped, expired, cancelled or all")),
		cmdCustom("bot takeover request", "request non-blocking human takeover in the active or specified topic", v1.PermTopicMessage, "write", "single", 1, runBotTakeoverRequest,
			fStr("agent", "target bot agent id (defaults to self in agent runs)"), fStr("topic", "optional target topic id (defaults to the current run topic or bot home)"),
			fReq("reason", "clear summary of what the human needs to complete"), fStr("url", "optional target http/https URL requiring human action"),
			fStr("session", "optional agent-browser session name (defaults to the bot session)"), fDur("expires-in", "optional expiry duration (1m-168h, default 24h)")),
		cmdCustom("bot takeover start", "acquire exclusive human control for a pending bot takeover", "", "write", "single", 2,
			func(inv *invocation) int { return runBotTakeoverAction(inv, "/start", false, false) }),
		cmdCustom("bot takeover release", "release exclusive human control back to pending", "", "write", "single", 2,
			func(inv *invocation) int { return runBotTakeoverAction(inv, "/release", false, false) }),
		cmdCustom("bot takeover complete", "mark a bot takeover completed and queue resume wakeup", "", "write", "single", 2,
			func(inv *invocation) int { return runBotTakeoverAction(inv, "/complete", true, false) }, fStr("note", "optional note passed back to the bot")),
		cmdCustom("bot takeover skip", "skip a bot takeover and queue resume wakeup", "", "write", "single", 2,
			func(inv *invocation) int { return runBotTakeoverAction(inv, "/skip", true, false) }, fStr("note", "optional explanation passed back to the bot")),
		cmdCustom("bot takeover cancel", "cancel a pending bot takeover without resuming", v1.PermTopicMessage, "write", "single", 2,
			func(inv *invocation) int { return runBotTakeoverAction(inv, "/cancel", true, true) },
			fStr("agent", "target bot agent id when omitting positional agent"), fStr("note", "optional cancellation note")),
	}
}

func checkFlagConflicts(inv *invocation, pairs [][2]string) error {
	for _, pair := range pairs {
		left := inv.flags.Changed(pair[0])
		if pair[0] == "enable" {
			left = inv.flags.Bool("enable")
		}
		if left && inv.flags.Bool(pair[1]) {
			return conflictFlagsErr(pair[0], pair[1])
		}
	}
	return nil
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
		op, sep := "equals", "="
		if strings.Contains(trimmed, "~=") {
			op, sep = "contains", "~="
		}
		path, val, ok := strings.Cut(trimmed, sep)
		if !ok {
			return nil, usageErr("invalid_value", map[string]any{"flag": "--field", "reason": "expected_path=value_or_path~=value"})
		}
		if path = strings.TrimSpace(path); path == "" {
			return nil, usageErr("invalid_value", map[string]any{"flag": "--field", "reason": "expected_path_op_value"})
		}
		out = append(out, map[string]string{"path": path, "op": op, "value": strings.TrimSpace(val)})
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
		if key, val = strings.TrimSpace(key), strings.TrimSpace(val); !ok || key == "" {
			return nil, usageErr("invalid_value", map[string]any{"flag": "--header", "reason": "expected_key_colon_value"})
		}
		out[key] = val
	}
	return out, nil
}

func applyBotFilters(inv *invocation, target map[string]any, update bool) error {
	if update && inv.flags.Bool("clear-keywords") {
		target["keywords"] = []string{}
	} else if kws := inv.flags.Strings("keyword"); len(kws) > 0 || (update && inv.flags.Changed("keyword")) {
		target["keywords"] = kws
	}
	if update && inv.flags.Bool("clear-fields") {
		target["field_filters"] = []map[string]string{}
	} else if raw := inv.flags.Strings("field"); len(raw) > 0 || (update && inv.flags.Changed("field")) {
		f, err := parseFieldFilterFlags(raw)
		if err != nil {
			return err
		}
		target["field_filters"] = f
	}
	return nil
}

func postBotWatcherBody(inv *invocation, body map[string]any, update bool) error {
	if inv.anyChanged([]string{"method", "header", "cwd", "probe-timeout"}) {
		cfg := map[string]any{}
		if m := strings.TrimSpace(inv.flags.String("method")); m != "" || (update && inv.flags.Changed("method")) {
			cfg["method"] = strings.ToUpper(m)
		}
		if inv.flags.Changed("header") {
			h, err := parseHeaderFlags(inv.flags.Strings("header"))
			if err != nil {
				return err
			}
			cfg["headers"] = h
		}
		if cwd := strings.TrimSpace(inv.flags.String("cwd")); cwd != "" || (update && inv.flags.Changed("cwd")) {
			cfg["cwd"] = cwd
		}
		if inv.flags.Changed("probe-timeout") {
			cfg["timeout_seconds"] = inv.flags.Int("probe-timeout")
		}
		if len(cfg) > 0 {
			body["config"] = cfg
		}
	}
	filter := map[string]any{}
	if err := applyBotFilters(inv, filter, update); err != nil {
		return err
	}
	if len(filter) > 0 {
		body["filter"] = filter
	}
	return nil
}

func buildBotWebhookTestBody(inv *invocation, _ string) (any, error) {
	body := map[string]any{}
	if ev := strings.TrimSpace(inv.flags.String("event")); ev != "" {
		body["event_type"] = ev
	}
	if inv.flags.Changed("payload") || inv.flags.Changed("payload-file") {
		raw, err := inv.readInlineOrFile("payload", "payload-file", "payload", false)
		if err != nil {
			return nil, err
		}
		var parsed any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			return nil, usageErr("invalid_value", map[string]any{"flag": "--payload", "reason": "invalid_json"})
		}
		body["payload"] = parsed
	}
	return body, nil
}

func (inv *invocation) resolveBotAgentOrSelf(index int) (string, error) {
	flagAgent, posAgent := strings.TrimSpace(inv.flags.String("agent")), ""
	if index < len(inv.args) {
		posAgent = strings.TrimSpace(inv.args[index])
	}
	if flagAgent != "" && posAgent != "" && flagAgent != posAgent {
		return "", usageErr("conflicting_flags", map[string]any{"flag": "--agent", "argument": posAgent})
	}
	return nonEmpty(nonEmpty(posAgent, flagAgent), "self"), nil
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
	q, _ := buildQueryFromSpecs(inv, []fieldSpec{{flag: "status"}, {flag: "topic", key: "topic_id"}})
	return inv.runList(listSpec{
		path:    botBasePath(ws, agentID) + "/takeovers",
		columns: []string{"id", "topic_id", "status", "reason", "session_name", "controller_name", "expires_at", "created_at"},
	}, q)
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
	reason, err := inv.requireFlag("reason", "--reason")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"reason": reason}
	_ = inv.applyBodySpecs(body, fieldSpec{flag: "topic", key: "topic_id"}, fieldSpec{flag: "url", key: "target_url"}, fieldSpec{flag: "session", key: "session_name"})
	if inv.flags.Changed("expires-in") {
		secs := int(inv.flags.Duration("expires-in") / time.Second)
		if secs < 60 {
			return inv.out.Error(usageErr("invalid_value", map[string]any{"flag": "--expires-in", "reason": "minimum_60s"}))
		}
		body["expires_in_seconds"] = secs
	}
	return inv.record(http.MethodPost, botBasePath(ws, agentID)+"/takeovers", nil, body)
}

func runBotTakeoverAction(inv *invocation, suffix string, allowNote, allowSelfSingleArg bool) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	var agentID, takeoverID string
	if allowSelfSingleArg && len(inv.args) == 1 {
		agentID, takeoverID = nonEmpty(strings.TrimSpace(inv.flags.String("agent")), "self"), strings.TrimSpace(inv.args[0])
	} else {
		if agentID, err = inv.arg(0, "agent"); err != nil {
			return inv.out.Error(err)
		}
		if takeoverID, err = inv.arg(1, "takeover-id"); err != nil {
			return inv.out.Error(err)
		}
	}
	var body map[string]any
	if allowNote {
		if note := strings.TrimSpace(inv.flags.String("note")); note != "" {
			body = map[string]any{"note": note}
		}
	}
	return inv.record(http.MethodPost, botBasePath(ws, agentID)+"/takeovers/"+url.PathEscape(takeoverID)+suffix, nil, body)
}
