package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestAlertRuleCreateAndUpdate(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/alerting/rules/rule-1" {
			return http.StatusOK, nil, `{"id":"rule-1","name":"High CPU","scope_kind":"machine","severity":"warning","query_mode":"structured","metric_name":"cpu_usage_active","aggregation":"avg","window_seconds":300,"eval_interval_seconds":60,"operator":">","threshold":80,"for_seconds":180,"no_data_behavior":"keep","repeat_interval_seconds":1800,"enabled":true,"notify_on_resolve":true}`
		}
		return http.StatusOK, nil, `{"id":"rule-1","name":"Updated CPU","threshold":90,"enabled":true}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{
		"alert", "rule", "create",
		"--name", "High CPU",
		"--scope-kind", "machine",
		"--severity", "warning",
		"--metric", "cpu_usage_active",
		"--agg", "avg",
		"--operator", ">",
		"--threshold", "80.5",
		"--window", "300",
		"--for", "180",
		"--matcher", "env=prod",
		"--label", "team=infra",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("create exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/alerting/rules" || req.Body["metric_name"] != "cpu_usage_active" || req.Body["threshold"] != 80.5 {
		t.Fatalf("unexpected create request: %s %s %#v", req.Method, req.Path, req.Body)
	}
	matchers, ok := req.Body["label_matchers"].([]any)
	if !ok || len(matchers) != 1 {
		t.Fatalf("expected 1 matcher, got %#v", req.Body["label_matchers"])
	}

	stdout, stderr, code = runCapture(t, []string{
		"alert", "rule", "update", "rule-1",
		"--threshold", "90",
		"--no-notify-on-resolve",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("update exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req = lastRequest(t, rec)
	if req.Method != http.MethodPut || req.Path != "/api/v1/workspaces/ws-1/alerting/rules/rule-1" || req.Body["threshold"] != float64(90) || req.Body["notify_on_resolve"] != false || req.Body["name"] != "High CPU" {
		t.Fatalf("unexpected update request: %s %s %#v", req.Method, req.Path, req.Body)
	}
}

func TestAlertRuleLifecycleAndEvents(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"id":"ok"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	cases := []struct {
		args       []string
		wantMethod string
		wantPath   string
	}{
		{
			args:       []string{"alert", "rule", "toggle", "rule-1", "--disable"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/rules/rule-1/toggle",
		},
		{
			args:       []string{"alert", "rule", "reset", "rule-1"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/rules/rule-1/reset",
		},
		{
			args:       []string{"alert", "rule", "delete", "rule-1", "--yes"},
			wantMethod: http.MethodDelete,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/rules/rule-1",
		},
		{
			args:       []string{"alert", "rule", "preview", "--scope-kind", "machine", "--metric", "cpu_usage_active", "--operator", ">", "--threshold", "75"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/rules/preview",
		},
		{
			args:       []string{"alert", "event", "ack", "ev-1", "--note", "investigating"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/events/ev-1/ack",
		},
		{
			args:       []string{"alert", "event", "resolve", "ev-1", "--note", "mitigated"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/events/ev-1/resolve",
		},
		{
			args:       []string{"alert", "event", "comment", "ev-1", "--note", "checked logs"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/alerting/events/ev-1/comment",
		},
	}

	for _, tc := range cases {
		args := append(tc.args, "--workspace", "ws-1", "--config", configPath, "--output", "json")
		stdout, stderr, code := runCapture(t, args)
		if code != cli.ExitOK {
			t.Fatalf("%v exit = %d stdout=%s stderr=%s", tc.args, code, stdout, stderr)
		}
		req := lastRequest(t, rec)
		if req.Method != tc.wantMethod || req.Path != tc.wantPath {
			t.Fatalf("%v request = %s %s, want %s %s", tc.args, req.Method, req.Path, tc.wantMethod, tc.wantPath)
		}
	}
}

func TestAlertSilenceSubscriptionAndChannel(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/alerting/channels" {
			return http.StatusOK, nil, `{"channels":[{"id":"ch-1","name":"In-app","channel_type":"in_app","enabled":true,"is_default":true,"config":{}}]}`
		}
		return http.StatusOK, nil, `{"id":"item-1"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{
		"alert", "silence", "create",
		"--name", "Maint window",
		"--scope-kind", "machine",
		"--duration-minutes", "60",
		"--matcher", "host!=db-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("silence create exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/alerting/silences" || req.Body["duration_minutes"] != float64(60) {
		t.Fatalf("unexpected silence create: %s %s %#v", req.Method, req.Path, req.Body)
	}

	batchFile := filepath.Join(t.TempDir(), "batch.json")
	if err := os.WriteFile(batchFile, []byte(`{"items":[{"target_type":"channel","channel_ids":["ch-1"],"enabled":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runCapture(t, []string{
		"alert", "subscription", "batch", "--file", batchFile,
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("subscription batch exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req = lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/alerting/subscriptions/batch" {
		t.Fatalf("unexpected subscription batch: %s %s", req.Method, req.Path)
	}

	stdout, stderr, code = runCapture(t, []string{
		"alert", "channel", "update", "ch-1", "--disable", "--name", "Primary Inbox",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("channel update exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req = lastRequest(t, rec)
	if req.Method != http.MethodPut || req.Path != "/api/v1/workspaces/ws-1/alerting/channels/ch-1" || req.Body["enabled"] != false || req.Body["name"] != "Primary Inbox" {
		t.Fatalf("unexpected channel update: %s %s %#v", req.Method, req.Path, req.Body)
	}
}

func TestOpsKubeMonitorAndSkillCommands(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/workspaces/ws-1/ops/incidents", "/api/v1/workspaces/ws-1/monitoring/labels":
			return http.StatusOK, nil, `[]`
		case "/api/v1/workspaces/ws-1/clusters/c-1/k8s/resources/deployments":
			return http.StatusOK, nil, `{"kind":"deployments","items":[{"kind":"Deployment","namespace":"default","name":"web"}]}`
		case "/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/config/keys":
			return http.StatusOK, nil, `{"environment_id":"env-1","variables":["PORT"],"secrets":["DB_PASS"]}`
		default:
			return http.StatusOK, nil, `{"ok":true}`
		}
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	cases := []struct {
		args       []string
		wantMethod string
		wantPath   string
		wantParam  string
		wantValue  string
	}{
		{
			args:       []string{"ops", "incident", "list", "--state", "open"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/workspaces/ws-1/ops/incidents",
			wantParam:  "state",
			wantValue:  "open",
		},
		{
			args:       []string{"ops", "patrol", "machine", "m-1", "--note", "manual check"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/ops/objects/machine/m-1/patrol",
		},
		{
			args:       []string{"cluster", "k8s", "list", "c-1", "--kind", "deployments", "--namespace", "default"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/workspaces/ws-1/clusters/c-1/k8s/resources/deployments",
			wantParam:  "namespace",
			wantValue:  "default",
		},
		{
			args:       []string{"cluster", "k8s", "scale", "c-1", "--kind", "Deployment", "--name", "web", "--namespace", "default", "--replicas", "3", "--yes"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/clusters/c-1/k8s/workloads/scale",
		},
		{
			args:       []string{"app", "config", "keys", "--app", "app-1", "--env", "env-1"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/config/keys",
		},
		{
			args:       []string{"monitor", "labels", "--metric", "cpu_usage_active"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/workspaces/ws-1/monitoring/labels",
			wantParam:  "metric",
			wantValue:  "cpu_usage_active",
		},
		{
			args:       []string{"skill", "check-updates"},
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/workspaces/ws-1/skills/check-updates",
		},
	}

	for _, tc := range cases {
		args := append(tc.args, "--workspace", "ws-1", "--config", configPath, "--output", "json")
		stdout, stderr, code := runCapture(t, args)
		if code != cli.ExitOK {
			t.Fatalf("%v exit = %d stdout=%s stderr=%s", tc.args, code, stdout, stderr)
		}
		req := lastRequest(t, rec)
		if req.Method != tc.wantMethod || req.Path != tc.wantPath {
			t.Fatalf("%v request = %s %s, want %s %s", tc.args, req.Method, req.Path, tc.wantMethod, tc.wantPath)
		}
		if tc.wantParam != "" {
			q, _ := url.ParseQuery(req.Query)
			if q.Get(tc.wantParam) != tc.wantValue {
				t.Fatalf("%v query %s = %q, want %q", tc.args, tc.wantParam, q.Get(tc.wantParam), tc.wantValue)
			}
		}
	}
}

func TestAlertSubscriptionSaveKeepsUnchangedFields(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/alerting/subscriptions" {
			return http.StatusOK, nil, `[{"id":"sub-1","target_type":"scope","scope_kind":"machine","severities":["warning"],"channel_ids":["ch-1"],"enabled":false}]`
		}
		return http.StatusOK, nil, `{"id":"sub-1"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{
		"alert", "subscription", "save",
		"--target-type", "scope",
		"--scope-kind", "machine",
		"--channels", "ch-2",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("subscription save exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/alerting/subscriptions" {
		t.Fatalf("unexpected subscription save: %s %s", req.Method, req.Path)
	}
	if req.Body["enabled"] != false {
		t.Fatalf("disabled subscription must stay disabled, got %#v", req.Body["enabled"])
	}
	severities, ok := req.Body["severities"].([]any)
	if !ok || len(severities) != 1 || severities[0] != "warning" {
		t.Fatalf("severities must be preserved, got %#v", req.Body["severities"])
	}
	channels, ok := req.Body["channel_ids"].([]any)
	if !ok || len(channels) != 1 || channels[0] != "ch-2" {
		t.Fatalf("channel_ids must reflect the flag, got %#v", req.Body["channel_ids"])
	}
}
