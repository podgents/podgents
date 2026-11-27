package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Autonomous ops CLI commands: overview, responsible-agent assignments,
// object ops details, on-demand patrols, alert dispatch, incidents, and action audit logs.

func opsPath(workspaceID, suffix string) string {
	return "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/ops" + suffix
}

func runOpsOverview(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, opsPath(ws, "/overview"), nil, nil)
}

func runOpsAssignmentList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	for flag, param := range map[string]string{
		"object-kind": "object_kind",
		"object-id":   "object_id",
		"agent":       "agent_id",
	} {
		if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
			q.Set(param, v)
		}
	}
	return inv.runList(listSpec{
		path:    opsPath(ws, "/assignments"),
		columns: []string{"id", "object_kind", "object_name", "agent_name", "autonomy_mode", "cooldown_seconds", "updated_at"},
	}, q)
}

func runOpsAssignmentSet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if inv.flags.Changed("file") {
		var err error
		body, err = readJSONObjectFlag(inv, "file", "ops assignment JSON")
		if err != nil {
			return inv.out.Error(err)
		}
	} else {
		objectKind, err := inv.requireFlag("object-kind", "--object-kind")
		if err != nil {
			return inv.out.Error(err)
		}
		objectID, err := inv.requireFlag("object-id", "--object-id")
		if err != nil {
			return inv.out.Error(err)
		}
		agentID, err := inv.requireFlag("agent", "--agent")
		if err != nil {
			return inv.out.Error(err)
		}
		// The upsert resets omitted fields to server defaults, so seed the current assignment
		// to keep values the caller did not change.
		base, err := loadOpsAssignmentBase(inv, ws, objectKind, objectID)
		if err != nil {
			return inv.out.Error(err)
		}
		body = map[string]any{
			"object_kind": objectKind,
			"object_id":   objectID,
			"agent_id":    agentID,
		}
		for key, value := range base {
			body[key] = value
		}
		if inv.flags.Changed("autonomy") {
			body["autonomy_mode"] = strings.TrimSpace(inv.flags.String("autonomy"))
		}
		if inv.flags.Changed("severities") {
			body["alert_severities"] = splitList(inv.flags.String("severities"))
		}
		if inv.flags.Changed("cooldown") {
			body["cooldown_seconds"] = inv.flags.Int("cooldown")
		}
		if inv.flags.Bool("notify") && inv.flags.Bool("no-notify") {
			return inv.out.Error(&cli.UsageError{
				Code:    "cli.usage",
				Reason:  "flag_conflict",
				Details: map[string]any{"flags": []string{"--notify", "--no-notify"}},
			})
		}
		if inv.flags.Bool("notify") {
			body["notify_on_action"] = true
		} else if inv.flags.Bool("no-notify") {
			body["notify_on_action"] = false
		}
		if inv.flags.Changed("note") {
			body["note"] = inv.flags.String("note")
		}
	}
	return inv.record(http.MethodPut, opsPath(ws, "/assignments"), nil, body)
}

// loadOpsAssignmentBase returns the current assignment values for the object, if one exists.
func loadOpsAssignmentBase(inv *invocation, ws, objectKind, objectID string) (map[string]any, error) {
	q := url.Values{
		"object_kind": {objectKind},
		"object_id":   {objectID},
	}
	raw, _, err := inv.call(http.MethodGet, opsPath(ws, "/assignments"), q, nil)
	if err != nil {
		return nil, err
	}
	var items []struct {
		AutonomyMode    string   `json:"autonomy_mode"`
		AlertSeverities []string `json:"alert_severities"`
		CooldownSeconds int      `json:"cooldown_seconds"`
		NotifyOnAction  bool     `json:"notify_on_action"`
		Note            string   `json:"note"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	if len(items) == 0 {
		return nil, nil
	}
	item := items[0]
	return map[string]any{
		"autonomy_mode":    item.AutonomyMode,
		"alert_severities": item.AlertSeverities,
		"cooldown_seconds": item.CooldownSeconds,
		"notify_on_action": item.NotifyOnAction,
		"note":             item.Note,
	}, nil
}

func runOpsAssignmentDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	objectKind, err := inv.arg(0, "object-kind")
	if err != nil {
		return inv.out.Error(err)
	}
	objectID, err := inv.arg(1, "object-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("ops assignment delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, opsPath(ws, "/assignments/"+url.PathEscape(objectKind)+"/"+url.PathEscape(objectID)), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runOpsObjectGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	objectKind, err := inv.arg(0, "object-kind")
	if err != nil {
		return inv.out.Error(err)
	}
	objectID, err := inv.arg(1, "object-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, opsPath(ws, "/objects/"+url.PathEscape(objectKind)+"/"+url.PathEscape(objectID)), nil, nil)
}

func runOpsPatrol(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	objectKind, err := inv.arg(0, "object-kind")
	if err != nil {
		return inv.out.Error(err)
	}
	objectID, err := inv.arg(1, "object-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if note := strings.TrimSpace(inv.flags.String("note")); note != "" {
		body["note"] = note
	}
	return inv.record(http.MethodPost, opsPath(ws, "/objects/"+url.PathEscape(objectKind)+"/"+url.PathEscape(objectID)+"/patrol"), nil, body)
}

func runOpsDispatch(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	eventID, err := inv.arg(0, "event-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, opsPath(ws, "/alerts/"+url.PathEscape(eventID)+"/dispatch"), nil, nil)
}

func runOpsIncidentList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	for flag, param := range map[string]string{
		"object-kind": "object_kind",
		"object-id":   "object_id",
		"agent":       "agent_id",
		"event":       "alert_event_id",
		"state":       "state",
	} {
		if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
			q.Set(param, v)
		}
	}
	if limit := inv.flags.Int("limit"); limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return inv.runList(listSpec{
		path:    opsPath(ws, "/incidents"),
		columns: []string{"id", "trigger_kind", "object_kind", "object_name", "agent_name", "state", "actions_count", "started_at"},
	}, q)
}

func runOpsIncidentGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	incidentID, err := inv.arg(0, "incident-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, opsPath(ws, "/incidents/"+url.PathEscape(incidentID)), nil, nil)
}

func runOpsActionList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	for flag, param := range map[string]string{
		"agent":       "agent_id",
		"object-kind": "object_kind",
		"object-id":   "object_id",
		"incident":    "incident_id",
		"auth-mode":   "auth_mode",
		"outcome":     "outcome",
	} {
		if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
			q.Set(param, v)
		}
	}
	if limit := inv.flags.Int("limit"); limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return inv.runList(listSpec{
		path:    opsPath(ws, "/actions"),
		columns: []string{"id", "agent_name", "permission_point", "http_method", "auth_mode", "outcome", "status_code", "created_at"},
	}, q)
}
