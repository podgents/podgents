package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func monitorCommands() []command {
	const base = "/api/v1/workspaces/{ws}/monitoring"
	cfgParams := []param{
		pFlag(fStr("config-file", "full JSON payload file (- for stdin); overrides individual flags")),
		pFlag(fStr("name", "rule display name")), pFlag(fStr("plugin", "collection source type (e.g. prometheus, http_response, redis)")),
		pFlag(fDef("scope-kind", "workspace", "target scope: workspace, machine, cluster or app")), pFlag(fStr("scope-id", "target ID for machine, cluster or app scope")),
		pFlag(fDef("mode", "form", "config mode: form or raw")), pFlag(fIntDef("interval", "15", "collection interval in seconds (5..3600)")),
		pFlag(fStr("form-file", "JSON file with structured field values (- for stdin)")), pFlag(fStr("toml-file", "configuration file in TOML format (- for stdin)")),
		pFlag(fStr("labels", "comma-separated key=value extra labels")), pFlag(fBool("disabled", "create or save in disabled state")),
	}
	return []command{
		cmdGet("monitor overview", "show workspace monitoring overview", v1.PermInfraRead, base+"/overview", ""),
		cmdGet("monitor plugins", "list supported monitoring collection sources", v1.PermInfraRead, base+"/plugins", ""),
		cmdGet("monitor settings get", "show workspace monitoring retention and interval settings", v1.PermInfraRead, base+"/settings", ""),
		cmdAct("monitor settings set", "update workspace monitoring retention and interval settings", v1.PermMachineCollector, http.MethodPut, base+"/settings", "",
			pFlag(fReq("config-file", "settings JSON file (- for stdin)"))).fileBody("config-file", "monitoring settings", true, "invalid_monitoring_settings"),
		cmdList("monitor config list", "list monitoring collection rules", v1.PermInfraRead, base+"/configs", false,
			"id name plugin scope_kind mode enabled interval_seconds", "",
			qStrRaw("scope-kind", "", "filter by scope: workspace, machine, cluster or app"),
			qStrRaw("scope-id", "", "filter by target ID"), qStrRaw("plugin", "", "filter by source type")).singleShot(true),
		cmdGet("monitor config get", "show one monitoring collection rule", v1.PermInfraRead, base+"/configs/{0}", "config-id"),
		cmdAct("monitor config create", "create a monitoring collection rule", v1.PermMachineCollector, http.MethodPost, base+"/configs", "", cfgParams...).
			buildBody(func(inv *invocation, _ string) (any, error) { return buildMonitorConfigBody(inv, "", false) }),
		cmdAct("monitor config update", "update an existing monitoring collection rule", v1.PermMachineCollector, http.MethodPut, base+"/configs/{0}", "config-id", cfgParams...).
			buildBody(func(inv *invocation, ws string) (any, error) { return buildMonitorConfigBody(inv, ws, true) }),
		cmdAct("monitor config delete", "delete a monitoring collection rule", v1.PermMachineCollector, http.MethodDelete, base+"/configs/{0}", "config-id").scope("destructive").confirmYes().
			after(func(inv *invocation, _ string, _ json.RawMessage) (json.RawMessage, error) {
				return []byte(`{"deleted":true,"id":` + strconv.Quote(strings.TrimSpace(inv.args[0])) + `}`), nil
			}),
		cmdAct("monitor config validate", "validate a monitoring collection rule", v1.PermInfraRead, http.MethodPost, base+"/configs/validate", "", cfgParams...).
			scope("read").buildBody(func(inv *invocation, _ string) (any, error) { return buildMonitorConfigBody(inv, "", false) }),
		cmdList("monitor metrics", "list collected metric names and latest values", v1.PermInfraRead, base+"/metrics", false,
			"metric_name target_kind plugin series_count last_value last_seen_at", "",
			pFlag(fStr("target-kind", "filter by target kind: machine, cluster, environment, app, container or system")),
			pFlag(fStr("target-id", "filter by target ID")), pFlag(fStr("query", "search substring in metric name or plugin"))).
			singleShot(true).buildQuery(func(inv *invocation) (url.Values, error) { return buildMonitorFilterQuery(inv, false) }),
		cmdGet("monitor query", "query bucketed time-series metric points", v1.PermInfraRead, base+"/query", "",
			pFlag(fReq("metric", "metric name to query")), pFlag(fStr("target-kind", "filter by target kind")),
			pFlag(fStr("target-id", "filter by target ID")), pFlag(fStr("target-ids", "comma-separated target IDs")),
			pRep(fStr("label", "label filter key=value (repeatable)")), pFlag(fStr("from", "range start (RFC3339 or unix timestamp)")),
			pFlag(fStr("to", "range end (RFC3339 or unix timestamp)")), pFlag(fInt("step", "bucket step in seconds")),
			pFlag(fDef("agg", "avg", "aggregation: avg, max, min, sum or last"))).
			buildQuery(func(inv *invocation) (url.Values, error) { return buildMonitorFilterQuery(inv, true) }),
		cmdGet("monitor labels", "list observed monitoring label keys and values", v1.PermInfraRead, base+"/labels", "",
			qStr("metric", "", "filter by metric name"), qStr("target-kind", "", "filter by target kind"), qStr("target-id", "", "filter by target ID")),
		cmdList("monitor dashboard list", "list monitoring dashboards", v1.PermInfraRead, base+"/dashboards", false, "id name time_range refresh_seconds is_default updated_at", ""),
		cmdGet("monitor dashboard get", "show one monitoring dashboard", v1.PermInfraRead, base+"/dashboards/{0}", "dashboard-id"),
		cmdAct("monitor dashboard create", "create a monitoring dashboard from a JSON file", v1.PermMachineCollector, http.MethodPost, base+"/dashboards", "",
			pFlag(fReq("file", "dashboard JSON file (- for stdin)"))).fileBody("file", "monitoring dashboard JSON", false, ""),
		cmdAct("monitor dashboard update", "update a monitoring dashboard from a JSON file", v1.PermMachineCollector, http.MethodPut, base+"/dashboards/{0}", "dashboard-id",
			pFlag(fReq("file", "dashboard JSON file (- for stdin)"))).fileBody("file", "monitoring dashboard JSON", false, ""),
		cmdDel("monitor dashboard delete", "delete a monitoring dashboard", v1.PermMachineCollector, base+"/dashboards/{0}", "dashboard-id"),
	}
}

func buildMonitorFilterQuery(inv *invocation, isQuery bool) (url.Values, error) {
	q := url.Values{}
	if isQuery {
		q.Set("metric", inv.flags.String("metric"))
	}
	if v := inv.flags.String("target-kind"); v != "" {
		q.Set("target_kind", v)
	}
	if v := inv.flags.String("target-ids"); v != "" {
		q.Set("target_ids", v)
	} else if v := inv.flags.String("target-id"); v != "" {
		q.Set("target_id", v)
	}
	for _, rawLabel := range inv.flags.Strings("label") {
		k, v, ok := strings.Cut(rawLabel, "=")
		if k, v = strings.TrimSpace(k), strings.TrimSpace(v); !ok || k == "" || v == "" {
			return nil, usageErr("invalid_label_filter", nil)
		}
		q.Add("label", k+"="+v)
	}
	if isQuery {
		for _, flag := range []string{"from", "to", "agg"} {
			if v := inv.flags.String(flag); v != "" {
				q.Set(flag, v)
			}
		}
		if step := inv.flags.Int("step"); step > 0 {
			q.Set("step", strconv.Itoa(step))
		}
	} else if v := inv.flags.String("query"); v != "" {
		q.Set("q", v)
	}
	return q, nil
}

func buildMonitorConfigBody(inv *invocation, ws string, update bool) (any, error) {
	if inv.flags.String("config-file") != "" {
		rawIn, err := inv.readInput("config-file", "monitoring config JSON")
		if err != nil {
			return nil, err
		}
		var body map[string]any
		if err := json.Unmarshal([]byte(rawIn), &body); err != nil {
			return nil, usageErr("invalid_monitoring_config", nil)
		}
		return body, nil
	}
	body := map[string]any{}
	if update {
		existing, err := inv.currentRecord("/api/v1/workspaces/" + url.PathEscape(ws) + "/monitoring/configs/" + url.PathEscape(strings.TrimSpace(inv.args[0])))
		if err != nil {
			return nil, err
		}
		copyMapKeys(body, existing, "name", "plugin", "scope_kind", "scope_id", "mode", "enabled", "interval_seconds", "labels", "form_values", "raw_toml")
	}
	_ = inv.applyBodySpecs(body,
		fieldSpec{flag: "name", kind: fkStrRaw, changed: update}, fieldSpec{flag: "plugin", kind: fkStrRaw, changed: update},
		fieldSpec{flag: "scope-kind", kind: fkStrRaw, changed: update}, fieldSpec{flag: "mode", kind: fkStrRaw, changed: update},
		fieldSpec{flag: "interval", key: "interval_seconds", kind: fkInt, changed: update},
		fieldSpec{flag: "disabled", key: "enabled", kind: fkBoolInvert, changed: update},
	)
	if (!update && inv.flags.String("scope-id") != "") || (update && inv.flags.Changed("scope-id")) {
		if sid := inv.flags.String("scope-id"); sid != "" {
			body["scope_id"] = sid
		} else {
			delete(body, "scope_id")
		}
	}
	check := func(flag string) bool {
		if update {
			return inv.flags.Changed(flag)
		}
		return inv.flags.String(flag) != ""
	}
	if check("form-file") {
		rawForm, err := inv.readInput("form-file", "plugin form values JSON")
		if err != nil {
			return nil, err
		}
		var form map[string]any
		if err := json.Unmarshal([]byte(rawForm), &form); err != nil {
			return nil, usageErr("invalid_form_values", nil)
		}
		body["form_values"] = form
	}
	if check("toml-file") {
		rawTOML, err := inv.readInput("toml-file", "Categraf TOML config")
		if err != nil {
			return nil, err
		}
		body["raw_toml"] = rawTOML
		if (!update || !inv.flags.Changed("mode")) && (body["mode"] == "" || body["mode"] == "form") {
			body["mode"] = "raw"
		}
	}
	if check("labels") {
		labels := map[string]string{}
		for _, pair := range strings.Split(inv.flags.String("labels"), ",") {
			if k, v, ok := strings.Cut(pair, "="); ok && strings.TrimSpace(k) != "" {
				labels[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		body["labels"] = labels
	}
	return body, nil
}
