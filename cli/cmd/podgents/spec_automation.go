package main

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func automationCommands() []command {
	const base = "/api/v1/workspaces/{ws}/automations"
	aParams := []param{
		pFlag(fStr("file", "recipe JSON file (- for stdin), replaces the whole recipe")),
		pFlag(fStr("name", "recipe name")), pFlag(fStr("description", "description")),
		pFlag(fStr("icon", "tile icon")), pFlag(fStr("color", "tile color")),
		pFlag(fStr("group", "bound work group id (empty clears)")),
		pFlag(fStr("bot", "bound bot agent id (empty clears; defaults target topic to bot home)")),
		pFlag(fStr("target-topic", "existing topic id to reuse instead of creating a new run topic")),
		pFlag(fStr("slot", "runtime pool slot id override for agent steps")),
		pFlag(fBool("silent-on-no-reply", "keep NO_REPLY bot routine runs silent without posting a prompt message")),
		pFlag(fBool("no-silent-on-no-reply", "disable silent_on_no_reply for this recipe")),
		pFlag(fStr("steps-file", "JSON step tree (- for stdin); human_gate takes a gate object (confirm or form); branch on gate.approved")),
		pFlag(fStr("trigger", "manual, schedule or event")), pFlag(fStr("cron", "cron expression of a schedule trigger")),
		pFlag(fStr("at", "one-off RFC3339 time of a schedule trigger")), pFlag(fInt("interval-minutes", "repeat interval in minutes of a schedule trigger")),
		pFlag(fStr("timezone", "schedule timezone")), pFlag(fStr("event", "topic.created, message.posted or handoff.created")),
		pFlag(fBool("enable", "enable the recipe")), pFlag(fBool("disable", "pause the recipe")),
		pFlag(fBool("hide-topic", "keep run topics out of the topic list")), pFlag(fBool("show-topic", "list run topics")),
	}
	return []command{
		cmdList("automation list", "list automation recipes", v1.PermAutomationManage, base, false,
			"id name enabled archived_at trigger next_run_at last_run_at last_run_status version", "",
			qStr("group", "work_group_id", "only recipes bound to this work group"),
			qStr("bot", "bot_agent_id", "only recipes bound to this bot agent id"),
			qBool("archived", "", "list archived recipes instead of recipes in use")),
		cmdGet("automation get", "show one automation recipe", v1.PermAutomationManage, base+"/{0}", "automation-id"),
		cmdAct("automation create", "create an automation recipe", v1.PermAutomationManage, http.MethodPost, base, "", aParams...).
			buildBody(func(inv *invocation, _ string) (any, error) {
				if err := inv.validateAutomationFlags(); err != nil {
					return nil, err
				}
				return inv.automationWrite(nil)
			}),
		cmdAct("automation update", "update an automation recipe (unset fields keep current values)", v1.PermAutomationManage, http.MethodPut, base+"/{0}", "automation-id", aParams...).
			buildBody(buildAutomationUpdateBody),
		cmdDel("automation delete", "delete an automation recipe", v1.PermAutomationManage, base+"/{0}", "automation-id"),
		cmdAct("automation archive", "archive an automation recipe, or restore it with --restore", v1.PermAutomationManage, http.MethodPatch, base+"/{0}/archive", "automation-id",
			bBoolInv("restore", "archived", "restore an archived recipe instead of archiving")),
		cmdAct("automation run", "run an automation recipe once", v1.PermAutomationManage, http.MethodPost, base+"/{0}/runs", "automation-id"),
		cmdList("automation runs", "list recent runs of an automation recipe", v1.PermAutomationManage, base+"/{0}/runs", false,
			"id status trigger created_at started_at finished_at error", "automation-id"),
		cmdAct("automation duplicate", "duplicate an automation recipe", v1.PermAutomationManage, http.MethodPost, base+"/{0}/duplicate", "automation-id"),
		cmdGet("automation run-get", "show one automation run, including human approval message_id/block_id and submitted result", v1.PermAutomationManage, base+"/{0}/runs/{1}", "automation-id run-id"),
	}
}

var automationFieldFlags = []string{
	"name", "description", "icon", "color", "group", "bot", "target-topic", "slot", "steps-file",
	"trigger", "cron", "at", "interval-minutes", "timezone", "event",
	"enable", "disable", "hide-topic", "show-topic", "silent-on-no-reply", "no-silent-on-no-reply",
}

func buildAutomationUpdateBody(inv *invocation, ws string) (any, error) {
	if err := inv.validateAutomationFlags(); err != nil {
		return nil, err
	}
	if !inv.flags.Changed("file") && !inv.anyChanged(automationFieldFlags) {
		return nil, missingFlagErr("--file or a recipe field")
	}
	var current map[string]any
	if !inv.flags.Changed("file") {
		var err error
		if current, err = inv.currentRecord("/api/v1/workspaces/" + url.PathEscape(ws) + "/automations/" + url.PathEscape(strings.TrimSpace(inv.args[0]))); err != nil {
			return nil, err
		}
		if inv.flags.Int("if-version") == 0 {
			inv.ifMatch = automationInt(current, "version")
		}
	}
	return inv.automationWrite(current)
}

func (inv *invocation) validateAutomationFlags() error {
	if inv.flags.Changed("file") {
		for _, name := range automationFieldFlags {
			if inv.flags.Changed(name) {
				return conflictFlagsErr(name, "file")
			}
		}
	}
	for _, pair := range [][2]string{{"enable", "disable"}, {"hide-topic", "show-topic"}, {"silent-on-no-reply", "no-silent-on-no-reply"}} {
		if inv.flags.Bool(pair[0]) && inv.flags.Bool(pair[1]) {
			return conflictFlagsErr(pair[0], pair[1])
		}
	}
	return nil
}

func (inv *invocation) anyChanged(names []string) bool {
	for _, name := range names {
		if inv.flags.Changed(name) {
			return true
		}
	}
	return false
}

func (inv *invocation) automationWrite(current map[string]any) (map[string]any, error) {
	if inv.flags.Changed("file") {
		return readJSONFlag[map[string]any](inv, "file", "recipe", "invalid_json")
	}
	if current == nil && strings.TrimSpace(inv.flags.String("name")) == "" {
		return nil, missingFlagErr("--file/--name")
	}
	body := map[string]any{
		"work_group_id": "", "name": "", "description": "", "icon": "sparkles", "color": "terra",
		"enabled": true, "hide_topic": false, "trigger": map[string]any{"kind": "manual"}, "steps": []any{},
	}
	copyMapKeys(body, current, "work_group_id", "bot_agent_id", "target_topic_id", "slot_id", "name", "description", "icon", "color", "trigger", "steps")
	for _, k := range []string{"silent_on_no_reply", "enabled", "hide_topic"} {
		if v, ok := current[k].(bool); ok {
			body[k] = v
		}
	}
	_ = inv.applyBodySpecs(body,
		fieldSpec{flag: "name", changed: true}, fieldSpec{flag: "description", changed: true}, fieldSpec{flag: "icon", changed: true},
		fieldSpec{flag: "color", changed: true}, fieldSpec{flag: "group", key: "work_group_id", changed: true}, fieldSpec{flag: "bot", key: "bot_agent_id", changed: true},
		fieldSpec{flag: "target-topic", key: "target_topic_id", changed: true}, fieldSpec{flag: "slot", key: "slot_id", changed: true},
		fieldSpec{flag: "enable", negFlag: "disable", key: "enabled", kind: fkToggle},
		fieldSpec{flag: "hide-topic", negFlag: "show-topic", key: "hide_topic", kind: fkToggle},
		fieldSpec{flag: "silent-on-no-reply", negFlag: "no-silent-on-no-reply", key: "silent_on_no_reply", kind: fkToggle},
	)
	if inv.flags.Changed("steps-file") {
		steps, err := readJSONFlag[[]any](inv, "steps-file", "steps", "invalid_json")
		if err != nil {
			return nil, err
		}
		body["steps"] = steps
	}
	triggerChanged := inv.anyChanged([]string{"trigger", "cron", "at", "interval-minutes", "timezone", "event"})
	if triggerChanged {
		body["trigger"] = inv.automationTrigger(body["trigger"])
	}
	if current != nil && !triggerChanged {
		if trigger, _ := body["trigger"].(map[string]any); automationString(trigger, "kind") == "schedule" && automationString(trigger, "mode") == "at" {
			if at, err := time.Parse(time.RFC3339, automationString(trigger, "at")); err == nil && !at.After(time.Now()) {
				return nil, &cli.UsageError{Code: "cli.usage", Reason: "trigger_expired",
					Message: "the one-off schedule time has passed: pass --at with a future time or --trigger manual",
					Details: map[string]any{"flag": "--at", "reason": "time_must_be_future"}}
			}
		}
	}
	return body, nil
}

func (inv *invocation) automationTrigger(current any) map[string]any {
	present, _ := current.(map[string]any)
	kind := inv.flagOrFallback("trigger", automationString(present, "kind"))
	if inv.anyChanged([]string{"cron", "at", "interval-minutes"}) {
		kind = "schedule"
	}
	if inv.flags.Changed("event") {
		kind = "event"
	}
	kind = nonEmpty(kind, "manual")
	trigger := map[string]any{"kind": kind}
	if kind == "event" {
		trigger["event"] = inv.flagOrFallback("event", automationString(present, "event"))
		return trigger
	}
	if kind != "schedule" {
		return trigger
	}
	mode := automationString(present, "mode")
	if automationString(present, "kind") != "schedule" {
		mode = ""
	}
	switch {
	case inv.flags.Changed("at"):
		mode = "at"
	case inv.flags.Changed("interval-minutes"):
		mode = "interval"
	case inv.flags.Changed("cron"), mode == "":
		mode = "cron"
	}
	trigger["mode"] = mode
	if tz := inv.flagOrFallback("timezone", automationString(present, "timezone")); tz != "" {
		trigger["timezone"] = tz
	}
	switch mode {
	case "at":
		trigger["at"] = inv.flagOrFallback("at", automationString(present, "at"))
	case "interval":
		v := automationInt(present, "interval_minutes")
		if inv.flags.Changed("interval-minutes") {
			v = inv.flags.Int("interval-minutes")
		}
		trigger["interval_minutes"] = v
	default:
		trigger["cron"] = inv.flagOrFallback("cron", automationString(present, "cron"))
	}
	return trigger
}

func (inv *invocation) flagOrFallback(flag, fallback string) string {
	if inv.flags.Changed(flag) {
		return strings.TrimSpace(inv.flags.String(flag))
	}
	return fallback
}
func automationString(record map[string]any, key string) string { v, _ := record[key].(string); return v }
func automationInt(record map[string]any, key string) int       { v, _ := record[key].(float64); return int(v) }
