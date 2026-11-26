package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestMachineCollectorSetSendsSettings(t *testing.T) {
	rec := &recorder{handler: func(recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"revision":1}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	settingsPath := filepath.Join(t.TempDir(), "collector.json")
	if err := os.WriteFile(settingsPath, []byte(`{"enabled":false,"engine":"categraf","interval_seconds":30,"revision":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCapture(t, []string{"machine", "collector", "set", "m-1", "--config-file", settingsPath,
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPut || request.Path != "/api/v1/workspaces/ws-1/machines/m-1/collector" || request.Body["enabled"] != false || request.Body["engine"] != "categraf" || request.Body["revision"] != float64(0) {
		t.Fatalf("request = %s %s %v", request.Method, request.Path, request.Body)
	}
}
