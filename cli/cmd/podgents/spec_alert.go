package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func alertCommands() []command {
	const base = "/api/v1/workspaces/{ws}/alerting"
	ruleParams := alertRuleParams()
	eventAct := func(action, sum, noteSum string, req bool) command {
		p := bStr("note", "", noteSum)
		if req {
			p = bStrReq("note", "", noteSum)
		}
		return cmdAct("alert event "+action, sum, v1.PermAlertRespond, http.MethodPost, base+"/events/{0}/"+action, "event-id", p).emptyBody()
	}
	return []command{
		cmdGet("alert summary", "show live alert counts and rule summary", v1.PermInfraRead, base+"/summary", ""),
		cmdList("alert preset list", "list built-in alert rule presets", v1.PermInfraRead, base+"/presets", false,
			"id scope_kind category severity query_mode metric_name operator threshold", ""),
		cmdList("alert rule list", "list alert rules", v1.PermInfraRead, base+"/rules", false,
			"id name scope_kind severity enabled query_mode active_alert_count", "",
			qStr("scope-kind", "", "filter by scope: machine, cluster, environment, app or system"), qStr("scope-id", "", "filter by target object id"),
			qStr("builtin", "", "filter by source: builtin or custom"), qStr("severity", "", "filter by severity: critical, warning or info"),
			qStr("enabled", "", "filter by enabled state: true or false"), qStr("q", "", "search substring in rule name or metric")),
		cmdGet("alert rule get", "show one alert rule", v1.PermInfraRead, base+"/rules/{0}", "rule-id"),
		cmdAct("alert rule create", "create a custom alert rule", v1.PermAlertManage, http.MethodPost, base+"/rules", "", ruleParams...).
			fileBody("file", "alert rule JSON", false, "").postBody(postAlertRuleBody),
		cmdAct("alert rule update", "update an existing alert rule", v1.PermAlertManage, http.MethodPut, base+"/rules/{0}", "rule-id", ruleParams...).
			fileBody("file", "alert rule JSON", false, "").initBody(initAlertRuleUpdateBody).postBody(postAlertRuleBody),
		cmdAct("alert rule toggle", "enable or disable an alert rule", v1.PermAlertManage, http.MethodPost, base+"/rules/{0}/toggle", "rule-id",
			bToggleReq("enable", "disable", "enabled", "enable the alert rule", "disable the alert rule")),
		cmdAct("alert rule reset", "reset a built-in alert rule to catalog defaults", v1.PermAlertManage, http.MethodPost, base+"/rules/{0}/reset", "rule-id"),
		cmdDel("alert rule delete", "delete a custom alert rule", v1.PermAlertManage, base+"/rules/{0}", "rule-id"),
		cmdAct("alert rule preview", "preview live alert rule evaluation against recent metrics", v1.PermInfraRead, http.MethodPost, base+"/rules/preview", "", ruleParams...).
			scope("read").fileBody("file", "alert rule JSON", false, "").postBody(postAlertRuleBody),
		cmdList("alert event list", "list alert events", v1.PermInfraRead, base+"/events", false,
			"id rule_name scope_kind target_name severity state trigger_value started_at", "",
			qStr("status", "", "active, history, all, firing, acknowledged, resolved or closed"), qStr("severity", "", "critical, warning or info"),
			qStr("scope-kind", "", "machine, cluster, environment, app or system"), qStr("scope-id", "", "filter by target object id"),
			qStr("rule", "rule_id", "filter by alert rule id"), qStr("q", "", "search substring in rule or target name"), qIntPos("limit", "", "max events to return")),
		cmdGet("alert event get", "show one alert event with timeline and deliveries", v1.PermInfraRead, base+"/events/{0}", "event-id"),
		cmdGet("alert event metrics", "show metric drilldown series around an alert event", v1.PermInfraRead, base+"/events/{0}/metrics", "event-id",
			qIntPos("pad-minutes", "", "minutes before and after the event window (default 30)")),
		eventAct("ack", "acknowledge a firing alert event", "optional acknowledgement note", false),
		eventAct("unack", "return an acknowledged alert event to firing", "optional note", false),
		eventAct("resolve", "manually resolve an alert event", "optional resolution note", false),
		eventAct("close", "close an alert event", "optional close note", false),
		eventAct("comment", "post a timeline comment on an alert event", "comment text", true),
		cmdList("alert silence list", "list alert silences", v1.PermInfraRead, base+"/silences", false,
			"id name status scope_kind target_name starts_at ends_at", "", qBool("active", "", "only show currently active silences")),
		cmdAct("alert silence create", "create a temporary alert silence", v1.PermAlertManage, http.MethodPost, base+"/silences", "",
			pFlag(fStr("file", "JSON payload file (- for stdin); overrides individual flags")),
			bStrCh("name", "", "silence display name"), bStrCh("comment", "", "reason for silencing"),
			bStrCh("scope-kind", "", "machine, cluster, environment, app or system"), bStrCh("scope-id", "", "target object id"),
			bStrCh("rule", "rule_id", "alert rule id"), bStrCh("event", "event_id", "alert event id to silence"), bStrCh("severity", "", "critical, warning or info"),
			pRep(fStr("matcher", "repeatable label matcher")), bIntCh("duration-minutes", "", "duration in minutes (default 60)"),
			bStrCh("starts-at", "", "start timestamp (RFC3339)"), bStrCh("ends-at", "", "end timestamp (RFC3339)")).
			fileBody("file", "alert silence JSON", false, "").postBody(func(inv *invocation, _ string, body map[string]any) error {
				if raw := inv.flags.Strings("matcher"); len(raw) > 0 {
					m, err := parseLabelMatchers(raw)
					if err != nil {
						return err
					}
					body["matchers"] = m
				}
				return nil
			}),
		cmdDel("alert silence delete", "expire an alert silence immediately", v1.PermAlertManage, base+"/silences/{0}", "silence-id"),
		cmdList("alert subscription list", "list your alert subscriptions", v1.PermInfraRead, base+"/subscriptions", false,
			"id target_type scope_kind target_name rule_name enabled severities", ""),
		cmdAct("alert subscription save", "create or update an alert subscription", v1.PermInfraRead, http.MethodPost, base+"/subscriptions", "",
			pFlag(fStr("file", "JSON payload file (- for stdin)")), pFlag(fStr("target-type", "rule, object or scope")),
			bStrCh("scope-kind", "", "machine, cluster, environment, app or system"), bStrCh("scope-id", "", "target object id (for target-type=object)"),
			bStrCh("rule", "rule_id", "alert rule id (for target-type=rule)"), bCSV("severities", "", "comma list: critical,warning,info", true),
			bCSV("channels", "channel_ids", "comma list of alert channel ids", true),
			pFlag(fBool("enable", "enable the subscription")), pFlag(fBool("disable", "disable the subscription"))).
			fileBody("file", "alert subscription JSON", false, "").initBody(initAlertSubscriptionBody).
			postBody(func(inv *invocation, _ string, body map[string]any) error {
				if inv.flags.Bool("disable") {
					body["enabled"] = false
				} else if inv.flags.Bool("enable") {
					body["enabled"] = true
				}
				return nil
			}),
		cmdAct("alert subscription batch", "batch subscribe or unsubscribe alerts from a JSON file", v1.PermInfraRead, http.MethodPost, base+"/subscriptions/batch", "",
			pFlag(fReq("file", "batch payload JSON file (- for stdin)"))).fileBody("file", "batch subscriptions JSON", false, ""),
		cmdDel("alert subscription delete", "delete an alert subscription", v1.PermInfraRead, base+"/subscriptions/{0}", "subscription-id"),
		cmdGet("alert channel list", "list alert notification channels and provider catalog", v1.PermInfraRead, base+"/channels", ""),
		cmdAct("alert channel create", "create an external alert notification channel (e.g. feishu)", v1.PermAlertManage, http.MethodPost, base+"/channels", "",
			pFlag(fStr("file", "JSON payload file (- for stdin)")), bStr("type", "channel_type", "channel provider type (e.g. feishu)"),
			bStrCh("name", "", "channel display name"), bFileJSON("config-file", "config", "channel config JSON file (- for stdin)", "channel config JSON", false, true),
			bFileStrMap("secrets-file", "secrets", "write-only channel secrets JSON file (- for stdin)", "channel secrets JSON", true),
			bToggle("enable", "disable", "enabled", "enable the channel (default)", "create the channel disabled")).
			scope("secrets").secret().fileBody("file", "alert channel JSON", false, "").reqFlags("type").
			extraBody(fieldSpec{flag: "disable", key: "enabled", kind: fkBoolInvert}),
		cmdAct("alert channel update", "update an alert notification channel", v1.PermAlertManage, http.MethodPut, base+"/channels/{0}", "channel-id",
			pFlag(fStr("file", "JSON payload file (- for stdin)")), bStrCh("name", "", "channel display name"),
			bFileJSON("config-file", "config", "channel config JSON file (- for stdin)", "channel config JSON", false, true),
			bFileStrMap("secrets-file", "secrets", "write-only channel secrets JSON file (- for stdin)", "channel secrets JSON", true),
			pFlag(fStr("clear-secrets", "comma list of secret keys to clear")),
			bToggle("enable", "disable", "enabled", "enable the channel", "disable the channel")).
			scope("secrets").secret().fileBody("file", "alert channel JSON", false, "").
			initBody(initAlertChannelUpdateBody).postBody(func(inv *invocation, _ string, body map[string]any) error {
				applySecretClearFlags(inv, body)
				return nil
			}),
		cmdDel("alert channel delete", "delete a custom alert notification channel", v1.PermAlertManage, base+"/channels/{0}", "channel-id"),
		cmdAct("alert channel test", "send a test alert notification through a channel", v1.PermAlertManage, http.MethodPost, base+"/channels/{0}/test", "channel-id"),
	}
}

func alertRuleParams() []param {
	return []param{
		pFlag(fStr("file", "JSON payload file (- for stdin); overrides individual flags")),
		bStrCh("name", "", "rule display name"), bStrCh("description", "", "rule description"),
		bStrCh("scope-kind", "", "target scope: machine, cluster, environment, app or system"),
		bStrCh("scope-id", "", "target object id (omit for workspace-wide or system scope)"),
		bStrCh("preset", "preset_id", "optional built-in preset id"), bStrCh("severity", "", "critical, warning or info"),
		bStrCh("query-mode", "", "visual or promql"), bStrCh("metric", "metric_name", "metric name (visual mode)"),
		bStrCh("agg", "aggregation", "aggregation: avg, max, min, sum, last, rate or increase"),
		bIntCh("window", "window_seconds", "evaluation window in seconds (15..86400)"),
		pRep(fStr("matcher", "repeatable label matcher (key=val, key!=val, key=~re, key!~re)")),
		bStrCh("operator", "", "comparison operator: >, >=, <, <=, == or !="),
		pFlag(fStr("threshold", "numeric comparison threshold")), bStrCh("no-data", "no_data_behavior", "no-data behavior: ignore or alert"),
		bStrCh("promql", "promql_expr", "PromQL expression (promql mode)"), bIntCh("eval-interval", "eval_interval_seconds", "evaluation interval in seconds (15..3600)"),
		bIntCh("for", "for_seconds", "pending duration in seconds before firing"), bIntCh("repeat-interval", "repeat_interval_seconds", "repeat notification interval in seconds"),
		bToggle("enable", "disable", "enabled", "enable the rule", "disable the rule"),
		bToggle("notify-on-resolve", "no-notify-on-resolve", "notify_on_resolve", "notify when the alert resolves", "suppress resolve notifications"),
		bKV("label", "labels", "repeatable key=value extra alert label"), bKV("annotation", "annotations", "repeatable key=value extra annotation"),
	}
}

func initAlertRuleUpdateBody(inv *invocation, ws string) (map[string]any, error) {
	existing, err := inv.currentRecord("/api/v1/workspaces/" + url.PathEscape(ws) + "/alerting/rules/" + url.PathEscape(strings.TrimSpace(inv.args[0])))
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	copyMapKeys(body, existing, "name", "description", "scope_kind", "scope_id", "preset_id", "enabled", "severity",
		"query_mode", "metric_name", "aggregation", "window_seconds", "label_matchers", "operator", "threshold",
		"no_data_behavior", "promql_expr", "eval_interval_seconds", "for_seconds", "repeat_interval_seconds", "notify_on_resolve", "labels", "annotations")
	return body, nil
}

func postAlertRuleBody(inv *invocation, _ string, body map[string]any) error {
	if inv.flags.Changed("threshold") {
		val, err := strconv.ParseFloat(strings.TrimSpace(inv.flags.String("threshold")), 64)
		if err != nil {
			return usageErr("invalid_value", map[string]any{"flag": "--threshold"})
		}
		body["threshold"] = val
	}
	if raw := inv.flags.Strings("matcher"); len(raw) > 0 {
		m, err := parseLabelMatchers(raw)
		if err != nil {
			return err
		}
		body["label_matchers"] = m
	}
	return nil
}

func initAlertSubscriptionBody(inv *invocation, ws string) (map[string]any, error) {
	targetType, err := inv.requireFlag("target-type", "--target-type")
	if err != nil {
		return nil, err
	}
	scopeKind, scopeID, ruleID := strings.TrimSpace(inv.flags.String("scope-kind")), strings.TrimSpace(inv.flags.String("scope-id")), strings.TrimSpace(inv.flags.String("rule"))
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/alerting/subscriptions", nil, nil)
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
	body := map[string]any{"target_type": targetType}
	for _, item := range items {
		if strings.EqualFold(item.TargetType, targetType) &&
			((strings.EqualFold(targetType, "rule") && strings.TrimSpace(item.RuleID) == ruleID) ||
				(strings.EqualFold(targetType, "object") && strings.TrimSpace(item.ScopeKind) == scopeKind && strings.TrimSpace(item.ScopeID) == scopeID) ||
				(strings.EqualFold(targetType, "scope") && strings.TrimSpace(item.ScopeKind) == scopeKind)) {
			body["severities"], body["channel_ids"], body["enabled"] = item.Severities, item.ChannelIDs, item.Enabled
			break
		}
	}
	return body, nil
}

func initAlertChannelUpdateBody(inv *invocation, ws string) (map[string]any, error) {
	channelID := strings.TrimSpace(inv.args[0])
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/alerting/channels", nil, nil)
	if err != nil {
		return nil, err
	}
	var listPayload struct{ Channels []map[string]any `json:"channels"` }
	if err := json.Unmarshal(raw, &listPayload); err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	body := map[string]any{}
	for _, ch := range listPayload.Channels {
		if id, _ := ch["id"].(string); id == channelID {
			copyMapKeys(body, ch, "name", "channel_type", "enabled", "is_default", "config")
			break
		}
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
				key, op, val = strings.TrimSpace(k), candidate, strings.TrimSpace(v)
				break
			}
		}
		if key == "" || op == "" {
			return nil, usageErr("invalid_value", map[string]any{"flag": "--matcher", "value": expr})
		}
		out = append(out, map[string]any{"key": key, "op": op, "value": val})
	}
	return out, nil
}
