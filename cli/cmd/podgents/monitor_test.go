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
