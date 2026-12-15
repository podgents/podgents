package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestMonitorConfigCreateWithTOMLFile(t *testing.T) {
	rec := &recorder{handler: func(recordedRequest) (int, http.Header, string) {
		return http.StatusCreated, nil, `{"id":"cfg-1","name":"API probe","plugin":"http_response","mode":"raw","enabled":true,"interval_seconds":20}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	tomlPath := filepath.Join(t.TempDir(), "http.toml")
	if err := os.WriteFile(tomlPath, []byte("interval = 20\n[[instances]]\ntargets = [\"https://example.com\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCapture(t, []string{
		"monitor", "config", "create",
		"--name", "API probe",
		"--plugin", "http_response",
		"--interval", "20",
		"--toml-file", tomlPath,
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/monitoring/configs" || req.Body["mode"] != "raw" || req.Body["plugin"] != "http_response" {
		t.Fatalf("unexpected request: %s %s %v", req.Method, req.Path, req.Body)
	}
}

func TestMonitorQuerySendsParams(t *testing.T) {
	rec := &recorder{handler: func(recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"metric_name":"cpu_usage_active","series":[]}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	stdout, stderr, code := runCapture(t, []string{
		"monitor", "query",
		"--metric", "cpu_usage_active",
		"--target-kind", "machine",
		"--agg", "avg",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	q, _ := url.ParseQuery(req.Query)
	if req.Method != http.MethodGet || req.Path != "/api/v1/workspaces/ws-1/monitoring/query" || q.Get("metric") != "cpu_usage_active" {
		t.Fatalf("unexpected request: %s %s %v", req.Method, req.Path, req.Query)
	}
}

func TestMonitorConfigUpdateMergesExistingFields(t *testing.T) {
	rec := &recorder{handler: func(r recordedRequest) (int, http.Header, string) {
		if r.Method == http.MethodGet {
			return http.StatusOK, nil, `{"id":"cfg-1","name":"Keep Name","plugin":"redis","scope_kind":"machine","scope_id":"m-1","mode":"form","enabled":true,"interval_seconds":30,"labels":{"env":"prod"},"form_values":{"address":"127.0.0.1:6379","password":"********"}}`
		}
		return http.StatusOK, nil, `{"id":"cfg-1","name":"Keep Name","plugin":"redis","scope_kind":"machine","scope_id":"m-1","mode":"form","enabled":true,"interval_seconds":60}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	stdout, stderr, code := runCapture(t, []string{
		"monitor", "config", "update", "cfg-1",
		"--interval", "60",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPut || req.Body["name"] != "Keep Name" || req.Body["plugin"] != "redis" || req.Body["scope_id"] != "m-1" || req.Body["interval_seconds"] != float64(60) || req.Body["enabled"] != true {
		t.Fatalf("update did not merge existing fields: %+v", req.Body)
	}
}

func TestMonitorConfigDeleteRequiresYes(t *testing.T) {
	rec := &recorder{handler: func(recordedRequest) (int, http.Header, string) {
		return http.StatusNoContent, nil, ""
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	_, _, code := runCapture(t, []string{
		"monitor", "config", "delete", "cfg-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code == cli.ExitOK {
		t.Fatal("delete without --yes must fail")
	}
	_, stderr, code := runCapture(t, []string{
		"monitor", "config", "delete", "cfg-1", "--yes",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("delete with --yes failed: %d %s", code, stderr)
	}
}

func TestMonitorQuerySupportsTargetIDsAndRepeatableLabels(t *testing.T) {
	rec := &recorder{handler: func(recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"metric_name":"cpu_usage_active","series":[]}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	stdout, stderr, code := runCapture(t, []string{
		"monitor", "query",
		"--metric", "cpu_usage_active",
		"--target-ids", "m-1,m-2",
		"--label", "cpu=cpu-total",
		"--label", "env=prod",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	req := lastRequest(t, rec)
	q, _ := url.ParseQuery(req.Query)
	if q.Get("target_ids") != "m-1,m-2" || len(q["label"]) != 2 || q["label"][0] != "cpu=cpu-total" || q["label"][1] != "env=prod" {
		t.Fatalf("unexpected query params: %v", q)
	}
	// Malformed label must fail with usage error.
	_, _, badCode := runCapture(t, []string{
		"monitor", "query", "--metric", "cpu_usage_active", "--label", "broken",
		"--workspace", "ws-1", "--config", configPath, "--output", "json",
	})
	if badCode == cli.ExitOK {
		t.Fatal("malformed --label must fail")
	}
}
