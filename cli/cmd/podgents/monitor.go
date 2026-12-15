package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

func runMonitorOverview(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/overview", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorPlugins(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/plugins", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorSettingsGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/settings", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorSettingsSet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	rawIn, err := inv.readInput("config-file", "monitoring settings")
	if err != nil {
		return inv.out.Error(err)
	}
	var body json.RawMessage
	if err := json.Unmarshal([]byte(rawIn), &body); err != nil {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_monitoring_settings"})
	}
	raw, _, err := inv.call(http.MethodPut, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/settings", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorConfigList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	if v := inv.flags.String("scope-kind"); v != "" {
		q.Set("scope_kind", v)
	}
	if v := inv.flags.String("scope-id"); v != "" {
		q.Set("scope_id", v)
	}
	if v := inv.flags.String("plugin"); v != "" {
		q.Set("plugin", v)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/configs", q, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return inv.outputRecord(raw)
	}
	return inv.outputList(items, "", false, []string{"id", "name", "plugin", "scope_kind", "mode", "enabled", "interval_seconds"})
}

func runMonitorConfigGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	id, err := inv.arg(0, "config-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/configs/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func buildMonitorConfigBody(inv *invocation) (map[string]any, error) {
	if inv.flags.String("config-file") != "" {
		rawIn, err := inv.readInput("config-file", "monitoring config JSON")
		if err != nil {
			return nil, err
		}
		var body map[string]any
		if err := json.Unmarshal([]byte(rawIn), &body); err != nil {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_monitoring_config"}
		}
		return body, nil
	}

	body := map[string]any{
		"name":             inv.flags.String("name"),
		"plugin":           inv.flags.String("plugin"),
		"scope_kind":       inv.flags.String("scope-kind"),
		"mode":             inv.flags.String("mode"),
		"interval_seconds": inv.flags.Int("interval"),
	}
	if sid := inv.flags.String("scope-id"); sid != "" {
		body["scope_id"] = sid
	}
	if inv.flags.Bool("disabled") {
		body["enabled"] = false
	} else {
		body["enabled"] = true
	}
	if inv.flags.String("form-file") != "" {
		rawForm, err := inv.readInput("form-file", "plugin form values JSON")
		if err != nil {
			return nil, err
		}
		var form map[string]any
		if err := json.Unmarshal([]byte(rawForm), &form); err != nil {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_form_values"}
		}
		body["form_values"] = form
	}
	if inv.flags.String("toml-file") != "" {
		rawTOML, err := inv.readInput("toml-file", "Categraf TOML config")
		if err != nil {
			return nil, err
		}
		body["raw_toml"] = rawTOML
		if body["mode"] == "" || body["mode"] == "form" {
			body["mode"] = "raw"
		}
	}
	if labelsRaw := inv.flags.String("labels"); labelsRaw != "" {
		labels := map[string]string{}
		for _, pair := range strings.Split(labelsRaw, ",") {
			k, v, ok := strings.Cut(pair, "=")
			if ok && strings.TrimSpace(k) != "" {
				labels[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		body["labels"] = labels
	}
	return body, nil
}

func runMonitorConfigCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := buildMonitorConfigBody(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/configs", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorConfigUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	id, err := inv.arg(0, "config-id")
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(ws) + "/monitoring/configs/" + url.PathEscape(id)
	var body map[string]any
	if inv.flags.String("config-file") != "" {
		body, err = buildMonitorConfigBody(inv)
		if err != nil {
			return inv.out.Error(err)
		}
	} else {
		existingRaw, _, getErr := inv.call(http.MethodGet, path, nil, nil)
		if getErr != nil {
			return inv.out.Error(getErr)
		}
		var existing map[string]any
		if err := json.Unmarshal(existingRaw, &existing); err != nil {
			return inv.out.Error(err)
		}
		body = map[string]any{}
		for _, key := range []string{
			"name", "plugin", "scope_kind", "scope_id", "mode",
			"enabled", "interval_seconds", "labels", "form_values", "raw_toml",
		} {
			if val, ok := existing[key]; ok {
				body[key] = val
			}
		}
		if inv.flags.Changed("name") {
			body["name"] = inv.flags.String("name")
		}
		if inv.flags.Changed("plugin") {
			body["plugin"] = inv.flags.String("plugin")
		}
		if inv.flags.Changed("scope-kind") {
			body["scope_kind"] = inv.flags.String("scope-kind")
		}
		if inv.flags.Changed("scope-id") {
			if sid := inv.flags.String("scope-id"); sid != "" {
				body["scope_id"] = sid
			} else {
				delete(body, "scope_id")
			}
		}
		if inv.flags.Changed("mode") {
			body["mode"] = inv.flags.String("mode")
		}
		if inv.flags.Changed("interval") {
			body["interval_seconds"] = inv.flags.Int("interval")
		}
		if inv.flags.Changed("disabled") {
			body["enabled"] = !inv.flags.Bool("disabled")
		}
		if inv.flags.Changed("form-file") {
			rawForm, readErr := inv.readInput("form-file", "plugin form values JSON")
			if readErr != nil {
				return inv.out.Error(readErr)
			}
			var form map[string]any
			if err := json.Unmarshal([]byte(rawForm), &form); err != nil {
				return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_form_values"})
			}
			body["form_values"] = form
		}
		if inv.flags.Changed("toml-file") {
			rawTOML, readErr := inv.readInput("toml-file", "Categraf TOML config")
			if readErr != nil {
				return inv.out.Error(readErr)
			}
			body["raw_toml"] = rawTOML
			if !inv.flags.Changed("mode") && (body["mode"] == "" || body["mode"] == "form") {
				body["mode"] = "raw"
			}
		}
		if inv.flags.Changed("labels") {
			labels := map[string]string{}
			if labelsRaw := inv.flags.String("labels"); labelsRaw != "" {
				for _, pair := range strings.Split(labelsRaw, ",") {
					k, v, ok := strings.Cut(pair, "=")
					if ok && strings.TrimSpace(k) != "" {
						labels[strings.TrimSpace(k)] = strings.TrimSpace(v)
					}
				}
			}
			body["labels"] = labels
		}
	}
	raw, _, err := inv.call(http.MethodPut, path, nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorConfigDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	id, err := inv.arg(0, "config-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("monitor config delete"); err != nil {
		return inv.out.Error(err)
	}
	_, _, err = inv.call(http.MethodDelete, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/configs/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord([]byte(`{"deleted":true,"id":` + strconv.Quote(id) + `}`))
}

func runMonitorConfigValidate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := buildMonitorConfigBody(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/configs/validate", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorMetrics(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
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
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_label_filter"})
		}
		q.Add("label", k+"="+v)
	}
	if v := inv.flags.String("query"); v != "" {
		q.Set("q", v)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/metrics", q, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return inv.outputRecord(raw)
	}
	return inv.outputList(items, "", false, []string{"metric_name", "target_kind", "plugin", "series_count", "last_value", "last_seen_at"})
}

func runMonitorQuery(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	q.Set("metric", inv.flags.String("metric"))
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
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_label_filter"})
		}
		q.Add("label", k+"="+v)
	}
	if v := inv.flags.String("from"); v != "" {
		q.Set("from", v)
	}
	if v := inv.flags.String("to"); v != "" {
		q.Set("to", v)
	}
	if step := inv.flags.Int("step"); step > 0 {
		q.Set("step", strconv.Itoa(step))
	}
	if v := inv.flags.String("agg"); v != "" {
		q.Set("agg", v)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/query", q, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMonitorLabels(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	for flag, param := range map[string]string{
		"metric":      "metric",
		"target-kind": "target_kind",
		"target-id":   "target_id",
	} {
		if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
			q.Set(param, v)
		}
	}
	return inv.record(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/labels", q, nil)
}

func runMonitorDashboardList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(ws) + "/monitoring/dashboards",
		columns: []string{"id", "name", "time_range", "refresh_seconds", "is_default", "updated_at"},
	}, nil)
}

func runMonitorDashboardGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	dashboardID, err := inv.arg(0, "dashboard-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/dashboards/"+url.PathEscape(dashboardID), nil, nil)
}

func runMonitorDashboardCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := readJSONObjectFlag(inv, "file", "monitoring dashboard JSON")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/dashboards", nil, body)
}

func runMonitorDashboardUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	dashboardID, err := inv.arg(0, "dashboard-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := readJSONObjectFlag(inv, "file", "monitoring dashboard JSON")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPut, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/dashboards/"+url.PathEscape(dashboardID), nil, body)
}

func runMonitorDashboardDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	dashboardID, err := inv.arg(0, "dashboard-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("monitor dashboard delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, "/api/v1/workspaces/"+url.PathEscape(ws)+"/monitoring/dashboards/"+url.PathEscape(dashboardID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func monitorConfigFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "config-file", Kind: cli.FlagString, Summary: "full JSON payload file (- for stdin); overrides individual flags"},
		{Name: "name", Kind: cli.FlagString, Summary: "rule display name"},
		{Name: "plugin", Kind: cli.FlagString, Summary: "collection source type (e.g. prometheus, http_response, redis)"},
		{Name: "scope-kind", Kind: cli.FlagString, Default: "workspace", Summary: "target scope: workspace, machine, cluster or app"},
		{Name: "scope-id", Kind: cli.FlagString, Summary: "target ID for machine, cluster or app scope"},
		{Name: "mode", Kind: cli.FlagString, Default: "form", Summary: "config mode: form or raw"},
		{Name: "interval", Kind: cli.FlagInt, Default: "15", Summary: "collection interval in seconds (5..3600)"},
		{Name: "form-file", Kind: cli.FlagString, Summary: "JSON file with structured field values (- for stdin)"},
		{Name: "toml-file", Kind: cli.FlagString, Summary: "configuration file in TOML format (- for stdin)"},
		{Name: "labels", Kind: cli.FlagString, Summary: "comma-separated key=value extra labels"},
		{Name: "disabled", Kind: cli.FlagBool, Summary: "create or save in disabled state"},
	}
}
