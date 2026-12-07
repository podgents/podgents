package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Automation recipe commands: list, get, create, update, delete, run and run history.
//
// The server owns validation, schedule computation and execution. The CLI maps the existing endpoints
// and sends the recipe JSON verbatim; it does not keep a second definition of the step tree.

func automationPath(workspaceID string) string {
	return "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/automations"
}

func runAutomationList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if group := strings.TrimSpace(inv.flags.String("group")); group != "" {
		query.Set("work_group_id", group)
	}
	if botID := strings.TrimSpace(inv.flags.String("bot")); botID != "" {
		query.Set("bot_agent_id", botID)
	}
	if inv.flags.Bool("archived") {
		query.Set("archived", "true")
	}
	return inv.runList(listSpec{
		path: automationPath(workspaceID),
		columns: []string{"id", "name", "enabled", "archived_at", "trigger", "next_run_at",
			"last_run_at", "last_run_status", "version"},
	}, query)
}

func runAutomationGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		automationPath(workspaceID)+"/"+url.PathEscape(automationID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// automationBody reads a recipe JSON file; `-` means stdin. The server validates the tree.
func (inv *invocation) automationBody() (map[string]any, error) {
	payload, err := inv.readInput("file", "recipe")
	if err != nil {
		return nil, err
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(payload), &body); err != nil {
		return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--file", "reason": "invalid_json"}}
	}
	return body, nil
}

// automationFieldFlags are the flags that change one recipe field; they cannot be combined with
// `--file`, which already carries the whole recipe.
var automationFieldFlags = []string{
	"name", "description", "icon", "color", "group", "bot", "target-topic", "slot", "steps-file",
	"trigger", "cron", "at", "interval-minutes", "timezone", "event",
	"enable", "disable", "hide-topic", "show-topic", "silent-on-no-reply", "no-silent-on-no-reply",
}

// automationWrite builds the create/update payload. A recipe file is sent verbatim; otherwise the
// payload starts from the current recipe (an empty draft on create) and applies the flags that were
// set, so a partial change never drops steps, trigger or appearance the caller did not mention.
func (inv *invocation) automationWrite(current map[string]any) (map[string]any, error) {
	if inv.flags.Changed("file") {
		return inv.automationBody()
	}
	if current == nil && strings.TrimSpace(inv.flags.String("name")) == "" {
		return nil, &cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--file/--name"}}
	}
	body := automationRecipe(current)
	if err := inv.applyAutomationFlags(body); err != nil {
		return nil, err
	}
	if current != nil && !inv.automationTriggerChanged() {
		if err := expiredTrigger(body["trigger"]); err != nil {
			return nil, err
		}
	}
	return body, nil
}

// automationTriggerChanged reports whether the caller touched the trigger. A field-level update that
// leaves the trigger alone carries the stored one over unchanged.
func (inv *invocation) automationTriggerChanged() bool {
	return inv.flags.Changed("trigger") || inv.flags.Changed("cron") || inv.flags.Changed("at") ||
		inv.flags.Changed("interval-minutes") || inv.flags.Changed("timezone") || inv.flags.Changed("event")
}

// expiredTrigger rejects merging a one-off schedule whose time already passed: the server would
// reject the whole replacement on the trigger field, which reads like an unrelated failure.
func expiredTrigger(value any) error {
	trigger, _ := value.(map[string]any)
	if automationString(trigger, "kind") != "schedule" || automationString(trigger, "mode") != "at" {
		return nil
	}
	at, err := time.Parse(time.RFC3339, automationString(trigger, "at"))
	if err != nil || at.After(time.Now()) {
		return nil
	}
	return &cli.UsageError{Code: "cli.usage", Reason: "trigger_expired",
		Message: "the one-off schedule time has passed: pass --at with a future time or --trigger manual",
		Details: map[string]any{"flag": "--at", "reason": "time_must_be_future"}}
}

// validateAutomationFlags rejects combinations that would make the payload ambiguous before any
// request is sent.
func (inv *invocation) validateAutomationFlags() error {
	if inv.flags.Changed("file") {
		for _, name := range automationFieldFlags {
			if inv.flags.Changed(name) {
				return &cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
					Details: map[string]any{"flag": "--" + name, "conflicts_with": "--file"}}
			}
		}
	}
	for _, pair := range [][2]string{
		{"enable", "disable"},
		{"hide-topic", "show-topic"},
		{"silent-on-no-reply", "no-silent-on-no-reply"},
	} {
		if inv.flags.Bool(pair[0]) && inv.flags.Bool(pair[1]) {
			return &cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
				Details: map[string]any{"flag": "--" + pair[0], "conflicts_with": "--" + pair[1]}}
		}
	}
	return nil
}

func (inv *invocation) automationFieldsChanged() bool {
	for _, name := range automationFieldFlags {
		if inv.flags.Changed(name) {
			return true
		}
	}
	return false
}

// automationRecipe returns the replaceable part of a recipe: the current record when updating,
// or a draft with server-side defaults when creating.
func automationRecipe(current map[string]any) map[string]any {
	body := map[string]any{
		"work_group_id": "", "name": "", "description": "",
		"icon": "sparkles", "color": "terra",
		"enabled": true, "hide_topic": false,
		"trigger": map[string]any{"kind": "manual"},
		"steps":   []any{},
	}
	if current == nil {
		return body
	}
	for _, key := range []string{"work_group_id", "bot_agent_id", "target_topic_id", "slot_id", "name", "description", "icon", "color", "trigger", "steps"} {
		if value, ok := current[key]; ok && value != nil {
			body[key] = value
		}
	}
	if value, ok := current["silent_on_no_reply"].(bool); ok {
		body["silent_on_no_reply"] = value
	}
	if value, ok := current["enabled"].(bool); ok {
		body["enabled"] = value
	}
	if value, ok := current["hide_topic"].(bool); ok {
		body["hide_topic"] = value
	}
	return body
}

// applyAutomationFlags writes every explicitly set field into the payload. Values are not validated
// here: the server owns recipe validation and reports the field that is wrong.
func (inv *invocation) applyAutomationFlags(body map[string]any) error {
	for _, name := range []string{"name", "description", "icon", "color", "group", "bot", "target-topic", "slot"} {
		if !inv.flags.Changed(name) {
			continue
		}
		key := name
		switch name {
		case "group":
			key = "work_group_id"
		case "bot":
			key = "bot_agent_id"
		case "target-topic":
			key = "target_topic_id"
		case "slot":
			key = "slot_id"
		}
		body[key] = strings.TrimSpace(inv.flags.String(name))
	}
	if inv.flags.Changed("steps-file") {
		raw, err := inv.readInput("steps-file", "steps")
		if err != nil {
			return err
		}
		var steps []any
		if err := json.Unmarshal([]byte(raw), &steps); err != nil {
			return &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--steps-file", "reason": "invalid_json"}}
		}
		body["steps"] = steps
	}
	if inv.automationTriggerChanged() {
		body["trigger"] = inv.automationTrigger(body["trigger"])
	}
	if inv.flags.Bool("enable") {
		body["enabled"] = true
	}
	if inv.flags.Bool("disable") {
		body["enabled"] = false
	}
	if inv.flags.Bool("hide-topic") {
		body["hide_topic"] = true
	}
	if inv.flags.Bool("show-topic") {
		body["hide_topic"] = false
	}
	if inv.flags.Bool("silent-on-no-reply") {
		body["silent_on_no_reply"] = true
	}
	if inv.flags.Bool("no-silent-on-no-reply") {
		body["silent_on_no_reply"] = false
	}
	return nil
}

// automationTrigger derives the trigger from the current one and the schedule/event flags.
// A schedule flag implies a schedule trigger, so `--cron` alone switches a manual recipe to cron.
func (inv *invocation) automationTrigger(current any) map[string]any {
	present, _ := current.(map[string]any)
	kind := automationString(present, "kind")
	if inv.flags.Changed("trigger") {
		kind = strings.TrimSpace(inv.flags.String("trigger"))
	}
	if inv.flags.Changed("cron") || inv.flags.Changed("at") || inv.flags.Changed("interval-minutes") {
		kind = "schedule"
	}
	if inv.flags.Changed("event") {
		kind = "event"
	}
	if kind == "" {
		kind = "manual"
	}
	trigger := map[string]any{"kind": kind}
	switch kind {
	case "event":
		event := automationString(present, "event")
		if inv.flags.Changed("event") {
			event = strings.TrimSpace(inv.flags.String("event"))
		}
		trigger["event"] = event
		return trigger
	case "schedule":
		// Below: a schedule trigger needs a mode.
	default:
		return trigger
	}
	// Only the fields of the selected mode are meaningful; the server clears the others.
	mode := automationString(present, "mode")
	if automationString(present, "kind") != "schedule" {
		mode = ""
	}
	// A schedule flag picks its own mode, so `--cron` on an interval recipe moves it to cron.
	switch {
	case inv.flags.Changed("at"):
		mode = "at"
	case inv.flags.Changed("interval-minutes"):
		mode = "interval"
	case inv.flags.Changed("cron"):
		mode = "cron"
	case mode == "":
		mode = "cron"
	}
	trigger["mode"] = mode
	timezone := automationString(present, "timezone")
	if inv.flags.Changed("timezone") {
		timezone = strings.TrimSpace(inv.flags.String("timezone"))
	}
	if timezone != "" {
		trigger["timezone"] = timezone
	}
	switch mode {
	case "at":
		at := automationString(present, "at")
		if inv.flags.Changed("at") {
			at = strings.TrimSpace(inv.flags.String("at"))
		}
		trigger["at"] = at
	case "interval":
		minutes := automationInt(present, "interval_minutes")
		if inv.flags.Changed("interval-minutes") {
			minutes = inv.flags.Int("interval-minutes")
		}
		trigger["interval_minutes"] = minutes
	default:
		cron := automationString(present, "cron")
		if inv.flags.Changed("cron") {
			cron = strings.TrimSpace(inv.flags.String("cron"))
		}
		trigger["cron"] = cron
	}
	return trigger
}

func automationString(record map[string]any, key string) string {
	value, _ := record[key].(string)
	return value
}

func automationInt(record map[string]any, key string) int {
	value, _ := record[key].(float64)
	return int(value)
}

func runAutomationCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.validateAutomationFlags(); err != nil {
		return inv.out.Error(err)
	}
	body, err := inv.automationWrite(nil)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost, automationPath(workspaceID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runAutomationUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.validateAutomationFlags(); err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Changed("file") && !inv.automationFieldsChanged() {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--file or a recipe field"}})
	}
	path := automationPath(workspaceID) + "/" + url.PathEscape(automationID)
	// A field-level update merges into the stored recipe, so read it first; a file replaces it whole.
	var current map[string]any
	if !inv.flags.Changed("file") {
		if current, err = inv.currentRecord(path); err != nil {
			return inv.out.Error(err)
		}
		// The merge is based on the recipe just read: sending its version makes a concurrent edit fail
		// with precondition_failed instead of being silently overwritten.
		if inv.flags.Int("if-version") == 0 {
			inv.ifMatch = automationInt(current, "version")
		}
	}
	body, err := inv.automationWrite(current)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPut, path, nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runAutomationDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("automation delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		automationPath(workspaceID)+"/"+url.PathEscape(automationID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

// Archiving stops the schedule and hides the recipe from the default list; --restore clears the
// marker but leaves the recipe disabled until it is turned back on.
func runAutomationArchive(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPatch,
		automationPath(workspaceID)+"/"+url.PathEscape(automationID)+"/archive", nil,
		map[string]any{"archived": !inv.flags.Bool("restore")})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runAutomationRun(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		automationPath(workspaceID)+"/"+url.PathEscape(automationID)+"/runs", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runAutomationRuns(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    automationPath(workspaceID) + "/" + url.PathEscape(automationID) + "/runs",
		columns: []string{"id", "status", "trigger", "created_at", "started_at", "finished_at", "error"},
	}, nil)
}

func runAutomationDuplicate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		automationPath(workspaceID)+"/"+url.PathEscape(automationID)+"/duplicate", nil, nil)
}

func runAutomationRunGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	automationID, err := inv.arg(0, "automation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	runID, err := inv.arg(1, "run-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		automationPath(workspaceID)+"/"+url.PathEscape(automationID)+"/runs/"+url.PathEscape(runID), nil, nil)
}
