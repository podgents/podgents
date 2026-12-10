package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Alerting CLI commands: workspace alert summary, presets, rules, live preview,
// alert event lifecycle & metric drilldown, silences, subscriptions, and notification channels.

func alertingPath(workspaceID, suffix string) string {
	return "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/alerting" + suffix
}

func readJSONObjectFlag(inv *invocation, flagName, label string) (map[string]any, error) {
	rawIn, err := inv.readInput(flagName, label)
	if err != nil {
		return nil, err
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(rawIn), &body); err != nil {
		return nil, &cli.UsageError{
			Code:    "cli.usage",
			Reason:  "invalid_json",
			Details: map[string]any{"flag": "--" + flagName},
		}
	}
	if body == nil {
		body = map[string]any{}
	}
	return body, nil
}

func runAlertSummary(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, alertingPath(ws, "/summary"), nil, nil)
}

func runAlertPresetList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    alertingPath(ws, "/presets"),
		columns: []string{"id", "scope_kind", "category", "severity", "query_mode", "metric_name", "operator", "threshold"},
	}, nil)
}

func runAlertRuleList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	for flag, param := range map[string]string{
		"scope-kind": "scope_kind",
		"scope-id":   "scope_id",
		"builtin":    "builtin",
		"severity":   "severity",
		"enabled":    "enabled",
		"q":          "q",
	} {
		if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
			q.Set(param, v)
		}
	}
	return inv.runList(listSpec{
		path:    alertingPath(ws, "/rules"),
		columns: []string{"id", "name", "scope_kind", "severity", "enabled", "query_mode", "active_alert_count"},
	}, q)
}

func runAlertRuleGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ruleID, err := inv.arg(0, "rule-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, alertingPath(ws, "/rules/"+url.PathEscape(ruleID)), nil, nil)
}

func runAlertRuleCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := buildAlertRuleBody(inv, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/rules"), nil, body)
}

func runAlertRuleUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ruleID, err := inv.arg(0, "rule-id")
	if err != nil {
		return inv.out.Error(err)
	}
	var base map[string]any
	if !inv.flags.Changed("file") {
		raw, _, err := inv.call(http.MethodGet, alertingPath(ws, "/rules/"+url.PathEscape(ruleID)), nil, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		if err := json.Unmarshal(raw, &base); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
	}
	body, err := buildAlertRuleBody(inv, base)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPut, alertingPath(ws, "/rules/"+url.PathEscape(ruleID)), nil, body)
}

func runAlertRuleToggle(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ruleID, err := inv.arg(0, "rule-id")
	if err != nil {
		return inv.out.Error(err)
	}
	enable := inv.flags.Bool("enable")
	disable := inv.flags.Bool("disable")
	if enable == disable {
		return inv.out.Error(&cli.UsageError{
			Code:    "cli.usage",
			Reason:  "flag_conflict",
			Details: map[string]any{"flags": []string{"--enable", "--disable"}},
		})
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/rules/"+url.PathEscape(ruleID)+"/toggle"), nil, map[string]any{
		"enabled": enable,
	})
}

func runAlertRuleReset(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ruleID, err := inv.arg(0, "rule-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/rules/"+url.PathEscape(ruleID)+"/reset"), nil, nil)
}

func runAlertRuleDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ruleID, err := inv.arg(0, "rule-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("alert rule delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, alertingPath(ws, "/rules/"+url.PathEscape(ruleID)), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runAlertRulePreview(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := buildAlertRuleBody(inv, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/rules/preview"), nil, body)
}

func runAlertEventList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	for flag, param := range map[string]string{
		"status":     "status",
		"severity":   "severity",
		"scope-kind": "scope_kind",
		"scope-id":   "scope_id",
		"rule":       "rule_id",
		"q":          "q",
	} {
		if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
			q.Set(param, v)
		}
	}
	if limit := inv.flags.Int("limit"); limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return inv.runList(listSpec{
		path:    alertingPath(ws, "/events"),
		columns: []string{"id", "rule_name", "scope_kind", "target_name", "severity", "state", "trigger_value", "started_at"},
	}, q)
}

func runAlertEventGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	eventID, err := inv.arg(0, "event-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, alertingPath(ws, "/events/"+url.PathEscape(eventID)), nil, nil)
}

func runAlertEventMetrics(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	eventID, err := inv.arg(0, "event-id")
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	if pad := inv.flags.Int("pad-minutes"); pad > 0 {
		q.Set("pad_minutes", strconv.Itoa(pad))
	}
	return inv.record(http.MethodGet, alertingPath(ws, "/events/"+url.PathEscape(eventID)+"/metrics"), q, nil)
}

func runAlertEventAction(action string, requireNote bool) func(*invocation) int {
	return func(inv *invocation) int {
		ws, err := inv.ws()
		if err != nil {
			return inv.out.Error(err)
		}
		eventID, err := inv.arg(0, "event-id")
		if err != nil {
			return inv.out.Error(err)
		}
		note := strings.TrimSpace(inv.flags.String("note"))
		if requireNote && note == "" {
			return inv.out.Error(&cli.UsageError{
				Code:    "cli.usage",
				Reason:  "missing_flag",
				Details: map[string]any{"flag": "--note"},
			})
		}
		body := map[string]any{}
		if note != "" {
			body["note"] = note
		}
		return inv.record(http.MethodPost, alertingPath(ws, "/events/"+url.PathEscape(eventID)+"/"+action), nil, body)
	}
}

func runAlertSilenceList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	if inv.flags.Bool("active") {
		q.Set("active", "true")
	}
	return inv.runList(listSpec{
		path:    alertingPath(ws, "/silences"),
		columns: []string{"id", "name", "status", "scope_kind", "target_name", "starts_at", "ends_at"},
	}, q)
}

func runAlertSilenceCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if inv.flags.Changed("file") {
		var err error
		body, err = readJSONObjectFlag(inv, "file", "alert silence JSON")
		if err != nil {
			return inv.out.Error(err)
		}
	} else {
		body = map[string]any{}
		for flag, key := range map[string]string{
			"name":       "name",
			"comment":    "comment",
			"scope-kind": "scope_kind",
			"scope-id":   "scope_id",
			"rule":       "rule_id",
			"event":      "event_id",
			"severity":   "severity",
			"starts-at":  "starts_at",
			"ends-at":    "ends_at",
		} {
			if inv.flags.Changed(flag) {
				body[key] = strings.TrimSpace(inv.flags.String(flag))
			}
		}
		if inv.flags.Changed("duration-minutes") {
			body["duration_minutes"] = inv.flags.Int("duration-minutes")
		}
		if rawMatchers := inv.flags.Strings("matcher"); len(rawMatchers) > 0 {
			matchers, err := parseLabelMatchers(rawMatchers)
			if err != nil {
				return inv.out.Error(err)
			}
			body["matchers"] = matchers
		}
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/silences"), nil, body)
}

func runAlertSilenceDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	silenceID, err := inv.arg(0, "silence-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("alert silence delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, alertingPath(ws, "/silences/"+url.PathEscape(silenceID)), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runAlertSubscriptionList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    alertingPath(ws, "/subscriptions"),
		columns: []string{"id", "target_type", "scope_kind", "target_name", "rule_name", "enabled", "severities"},
	}, nil)
}

func runAlertSubscriptionSave(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if inv.flags.Changed("file") {
		var err error
		body, err = readJSONObjectFlag(inv, "file", "alert subscription JSON")
		if err != nil {
			return inv.out.Error(err)
		}
	} else {
		targetType := strings.TrimSpace(inv.flags.String("target-type"))
		if targetType == "" {
			return inv.out.Error(&cli.UsageError{
				Code:    "cli.usage",
				Reason:  "missing_flag",
				Details: map[string]any{"flag": "--target-type"},
			})
		}
		// The upsert replaces severities, channels, and enabled state, so seed the existing
		// subscription to keep flags the caller did not change.
		base, err := loadAlertSubscriptionBase(inv, ws, targetType,
			strings.TrimSpace(inv.flags.String("scope-kind")),
			strings.TrimSpace(inv.flags.String("scope-id")),
			strings.TrimSpace(inv.flags.String("rule")))
		if err != nil {
			return inv.out.Error(err)
		}
		body = map[string]any{"target_type": targetType}
		for key, value := range base {
			body[key] = value
		}
		if inv.flags.Changed("scope-kind") {
			body["scope_kind"] = strings.TrimSpace(inv.flags.String("scope-kind"))
		}
		if inv.flags.Changed("scope-id") {
			body["scope_id"] = strings.TrimSpace(inv.flags.String("scope-id"))
		}
		if inv.flags.Changed("rule") {
			body["rule_id"] = strings.TrimSpace(inv.flags.String("rule"))
		}
		if inv.flags.Changed("severities") {
			body["severities"] = splitList(inv.flags.String("severities"))
		}
		if inv.flags.Changed("channels") {
			body["channel_ids"] = splitList(inv.flags.String("channels"))
		}
		if inv.flags.Bool("disable") {
			body["enabled"] = false
		} else if inv.flags.Bool("enable") {
			body["enabled"] = true
		}
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/subscriptions"), nil, body)
}

// loadAlertSubscriptionBase returns the caller's current values for the matching subscription target.
func loadAlertSubscriptionBase(inv *invocation, ws, targetType, scopeKind, scopeID, ruleID string) (map[string]any, error) {
	raw, _, err := inv.call(http.MethodGet, alertingPath(ws, "/subscriptions"), nil, nil)
	if err != nil {
		return nil, err
	}
	var items []struct {
		TargetType string   `json:"target_type"`
		ScopeKind  string   `json:"scope_kind"`
		ScopeID    string   `json:"scope_id"`
		RuleID     string   `json:"rule_id"`
		Severities []string `json:"severities"`
		ChannelIDs []string `json:"channel_ids"`
		Enabled    bool     `json:"enabled"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	for _, item := range items {
		if !strings.EqualFold(item.TargetType, targetType) {
			continue
		}
		// Scope kind is derived for rule targets, so identity depends on the target type.
		matches := false
		switch strings.ToLower(targetType) {
		case "rule":
			matches = strings.TrimSpace(item.RuleID) == ruleID
		case "object":
			matches = strings.TrimSpace(item.ScopeKind) == scopeKind && strings.TrimSpace(item.ScopeID) == scopeID
		case "scope":
			matches = strings.TrimSpace(item.ScopeKind) == scopeKind
		}
		if !matches {
			continue
		}
		return map[string]any{
			"severities":  item.Severities,
			"channel_ids": item.ChannelIDs,
			"enabled":     item.Enabled,
		}, nil
	}
	return nil, nil
}

func runAlertSubscriptionBatch(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := readJSONObjectFlag(inv, "file", "batch subscriptions JSON")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/subscriptions/batch"), nil, body)
}

func runAlertSubscriptionDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	subID, err := inv.arg(0, "subscription-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("alert subscription delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, alertingPath(ws, "/subscriptions/"+url.PathEscape(subID)), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runAlertChannelList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, alertingPath(ws, "/channels"), nil, nil)
}

func runAlertChannelCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if inv.flags.Changed("file") {
		body, err = readJSONObjectFlag(inv, "file", "alert channel JSON")
		if err != nil {
			return inv.out.Error(err)
		}
	} else {
		channelType := strings.TrimSpace(inv.flags.String("type"))
		if channelType == "" {
			return inv.out.Error(&cli.UsageError{
				Code:    "cli.usage",
				Reason:  "missing_flag",
				Details: map[string]any{"flag": "--type"},
			})
		}
		if inv.flags.Bool("enable") && inv.flags.Bool("disable") {
			return inv.out.Error(&cli.UsageError{
				Code:    "cli.usage",
				Reason:  "flag_conflict",
				Details: map[string]any{"flags": []string{"--enable", "--disable"}},
			})
		}
		body = map[string]any{
			"channel_type": channelType,
			"enabled":      !inv.flags.Bool("disable"),
		}
		if inv.flags.Changed("name") {
			body["name"] = strings.TrimSpace(inv.flags.String("name"))
		}
		if inv.flags.Changed("config-file") {
			cfg, err := readJSONObjectFlag(inv, "config-file", "channel config JSON")
			if err != nil {
				return inv.out.Error(err)
			}
			body["config"] = cfg
		}
		if inv.flags.Changed("secrets-file") {
			sec, err := readStringMapFlag(inv, "secrets-file", "channel secrets JSON")
			if err != nil {
				return inv.out.Error(err)
			}
			body["secrets"] = sec
		}
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/channels"), nil, body)
}

func runAlertChannelDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	channelID, err := inv.arg(0, "channel-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("alert channel delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, alertingPath(ws, "/channels/"+url.PathEscape(channelID)), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runAlertChannelTest(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	channelID, err := inv.arg(0, "channel-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, alertingPath(ws, "/channels/"+url.PathEscape(channelID)+"/test"), nil, nil)
}

func runAlertChannelUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	channelID, err := inv.arg(0, "channel-id")
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if inv.flags.Changed("file") {
		body, err = readJSONObjectFlag(inv, "file", "alert channel JSON")
		if err != nil {
			return inv.out.Error(err)
		}
	} else {
		raw, _, err := inv.call(http.MethodGet, alertingPath(ws, "/channels"), nil, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var listPayload struct {
			Channels []map[string]any `json:"channels"`
		}
		if err := json.Unmarshal(raw, &listPayload); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		for _, ch := range listPayload.Channels {
			if id, _ := ch["id"].(string); id == channelID {
				body = map[string]any{
					"name":         ch["name"],
					"channel_type": ch["channel_type"],
					"enabled":      ch["enabled"],
					"is_default":   ch["is_default"],
					"config":       ch["config"],
				}
				break
			}
		}
		if body == nil {
			body = map[string]any{}
		}
		if inv.flags.Changed("name") {
			body["name"] = strings.TrimSpace(inv.flags.String("name"))
		}
		if inv.flags.Bool("enable") && inv.flags.Bool("disable") {
			return inv.out.Error(&cli.UsageError{
				Code:    "cli.usage",
				Reason:  "flag_conflict",
				Details: map[string]any{"flags": []string{"--enable", "--disable"}},
			})
		}
		if inv.flags.Bool("enable") {
			body["enabled"] = true
		} else if inv.flags.Bool("disable") {
			body["enabled"] = false
		}
		if inv.flags.Changed("config-file") {
			cfg, err := readJSONObjectFlag(inv, "config-file", "channel config JSON")
			if err != nil {
				return inv.out.Error(err)
			}
			body["config"] = cfg
		}
		if inv.flags.Changed("secrets-file") {
			sec, err := readStringMapFlag(inv, "secrets-file", "channel secrets JSON")
			if err != nil {
				return inv.out.Error(err)
			}
			body["secrets"] = sec
			body["secret_operation"] = "set"
		}
		if inv.flags.Changed("clear-secrets") {
			if keys := splitList(inv.flags.String("clear-secrets")); len(keys) > 0 {
				body["clear_secrets"] = keys
			}
		}
	}
	return inv.record(http.MethodPut, alertingPath(ws, "/channels/"+url.PathEscape(channelID)), nil, body)
}

func buildAlertRuleBody(inv *invocation, base map[string]any) (map[string]any, error) {
	if inv.flags.Changed("file") {
		return readJSONObjectFlag(inv, "file", "alert rule JSON")
	}
	body := map[string]any{}
	if base != nil {
		for _, key := range []string{
			"name", "description", "scope_kind", "scope_id", "preset_id",
			"enabled", "severity", "query_mode", "metric_name", "aggregation",
			"window_seconds", "label_matchers", "operator", "threshold",
			"no_data_behavior", "promql_expr", "eval_interval_seconds",
			"for_seconds", "repeat_interval_seconds", "notify_on_resolve",
			"labels", "annotations",
		} {
			if v, ok := base[key]; ok {
				body[key] = v
			}
		}
	}
	for flag, key := range map[string]string{
		"name":        "name",
		"description": "description",
		"scope-kind":  "scope_kind",
		"scope-id":    "scope_id",
		"preset":      "preset_id",
		"severity":    "severity",
		"query-mode":  "query_mode",
		"metric":      "metric_name",
		"agg":         "aggregation",
		"operator":    "operator",
		"no-data":     "no_data_behavior",
		"promql":      "promql_expr",
	} {
		if inv.flags.Changed(flag) {
			body[key] = strings.TrimSpace(inv.flags.String(flag))
		}
	}
	for flag, key := range map[string]string{
		"window":          "window_seconds",
		"eval-interval":   "eval_interval_seconds",
		"for":             "for_seconds",
		"repeat-interval": "repeat_interval_seconds",
	} {
		if inv.flags.Changed(flag) {
			body[key] = inv.flags.Int(flag)
		}
	}
	if inv.flags.Changed("threshold") {
		rawThresh := strings.TrimSpace(inv.flags.String("threshold"))
		val, err := strconv.ParseFloat(rawThresh, 64)
		if err != nil {
			return nil, &cli.UsageError{
				Code:    "cli.usage",
				Reason:  "invalid_value",
				Details: map[string]any{"flag": "--threshold"},
			}
		}
		body["threshold"] = val
	}
	if inv.flags.Bool("enable") && inv.flags.Bool("disable") {
		return nil, &cli.UsageError{
			Code:    "cli.usage",
			Reason:  "flag_conflict",
			Details: map[string]any{"flags": []string{"--enable", "--disable"}},
		}
	}
	if inv.flags.Bool("enable") {
		body["enabled"] = true
	} else if inv.flags.Bool("disable") {
		body["enabled"] = false
	}
	if inv.flags.Bool("notify-on-resolve") && inv.flags.Bool("no-notify-on-resolve") {
		return nil, &cli.UsageError{
			Code:    "cli.usage",
			Reason:  "flag_conflict",
			Details: map[string]any{"flags": []string{"--notify-on-resolve", "--no-notify-on-resolve"}},
		}
	}
	if inv.flags.Bool("notify-on-resolve") {
		body["notify_on_resolve"] = true
	} else if inv.flags.Bool("no-notify-on-resolve") {
		body["notify_on_resolve"] = false
	}
	if rawMatchers := inv.flags.Strings("matcher"); len(rawMatchers) > 0 {
		matchers, err := parseLabelMatchers(rawMatchers)
		if err != nil {
			return nil, err
		}
		body["label_matchers"] = matchers
	}
	if labels, err := inv.keyValuePairs("label"); err != nil {
		return nil, err
	} else if labels != nil {
		body["labels"] = labels
	}
	if annotations, err := inv.keyValuePairs("annotation"); err != nil {
		return nil, err
	} else if annotations != nil {
		body["annotations"] = annotations
	}
	return body, nil
}

func parseLabelMatchers(raw []string) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(raw))
	for _, expr := range raw {
		trimmed := strings.TrimSpace(expr)
		var key, op, val string
		for _, candidate := range []string{"!=", "!~", "=~", "="} {
			if k, v, ok := strings.Cut(trimmed, candidate); ok {
				key = strings.TrimSpace(k)
				op = candidate
				val = strings.TrimSpace(v)
				break
			}
		}
		if key == "" || op == "" {
			return nil, &cli.UsageError{
				Code:    "cli.usage",
				Reason:  "invalid_value",
				Details: map[string]any{"flag": "--matcher", "value": expr},
			}
		}
		out = append(out, map[string]any{"key": key, "op": op, "value": val})
	}
	return out, nil
}

func alertRuleFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "file", Kind: cli.FlagString, Summary: "JSON payload file (- for stdin); overrides individual flags"},
		{Name: "name", Kind: cli.FlagString, Summary: "rule display name"},
		{Name: "description", Kind: cli.FlagString, Summary: "rule description"},
		{Name: "scope-kind", Kind: cli.FlagString, Summary: "target scope: machine, cluster, environment, app or system"},
		{Name: "scope-id", Kind: cli.FlagString, Summary: "target object id (omit for workspace-wide or system scope)"},
		{Name: "preset", Kind: cli.FlagString, Summary: "optional built-in preset id"},
		{Name: "severity", Kind: cli.FlagString, Summary: "critical, warning or info"},
		{Name: "query-mode", Kind: cli.FlagString, Summary: "visual or promql"},
		{Name: "metric", Kind: cli.FlagString, Summary: "metric name (visual mode)"},
		{Name: "agg", Kind: cli.FlagString, Summary: "aggregation: avg, max, min, sum, last, rate or increase"},
		{Name: "window", Kind: cli.FlagInt, Summary: "evaluation window in seconds (15..86400)"},
		{Name: "matcher", Kind: cli.FlagString, Summary: "repeatable label matcher (key=val, key!=val, key=~re, key!~re)"},
		{Name: "operator", Kind: cli.FlagString, Summary: "comparison operator: >, >=, <, <=, == or !="},
		{Name: "threshold", Kind: cli.FlagString, Summary: "numeric comparison threshold"},
		{Name: "no-data", Kind: cli.FlagString, Summary: "no-data behavior: ignore or alert"},
		{Name: "promql", Kind: cli.FlagString, Summary: "PromQL expression (promql mode)"},
		{Name: "eval-interval", Kind: cli.FlagInt, Summary: "evaluation interval in seconds (15..3600)"},
		{Name: "for", Kind: cli.FlagInt, Summary: "pending duration in seconds before firing"},
		{Name: "repeat-interval", Kind: cli.FlagInt, Summary: "repeat notification interval in seconds"},
		{Name: "enable", Kind: cli.FlagBool, Summary: "enable the rule"},
		{Name: "disable", Kind: cli.FlagBool, Summary: "disable the rule"},
		{Name: "notify-on-resolve", Kind: cli.FlagBool, Summary: "notify when the alert resolves"},
		{Name: "no-notify-on-resolve", Kind: cli.FlagBool, Summary: "suppress resolve notifications"},
		{Name: "label", Kind: cli.FlagString, Summary: "repeatable key=value extra alert label"},
		{Name: "annotation", Kind: cli.FlagString, Summary: "repeatable key=value extra annotation"},
	}
}
