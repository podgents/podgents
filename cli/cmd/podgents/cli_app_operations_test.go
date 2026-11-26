package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Regression tests for app scope save sending selected, app logs --follow
// eof/error handling, and --timeout exceeding the fixed client timeout
// (see cli/internal/cli/client_timeout_test.go).

func TestAppScopeSaveSendsSelectedMode(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Method == http.MethodPut {
			return http.StatusOK, nil, `{"id":"scope-1","mode":"selected","cluster_ids":["c1","c2"]}`
		}
		return http.StatusOK, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{"app", "scope", "save",
		"--app", "app-1", "--env", "env-1", "--cluster", "c1", "--cluster", "c2",
		"--config", configPath, "--workspace", "ws-1", "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s stdout=%s", code, stderr, stdout)
	}
	put := lastRequest(t, rec)
	if put.Method != http.MethodPut || !strings.HasSuffix(put.Path, "/scope") {
		t.Fatalf("request = %s %s", put.Method, put.Path)
	}
	if put.Body["mode"] != "selected" {
		t.Fatalf("mode = %v, want selected (server accepts all|selected)", put.Body["mode"])
	}
	clusters, _ := put.Body["cluster_ids"].([]any)
	if len(clusters) != 2 || clusters[0] != "c1" || clusters[1] != "c2" {
		t.Fatalf("cluster_ids = %v", put.Body["cluster_ids"])
	}
}

// logsFollowServer returns a fake control plane for log following: it writes frames as SSE in order, then closes the connection.
func logsFollowServer(t *testing.T, frames []string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/logs") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for _, frame := range frames {
			_, _ = fmt.Fprint(w, frame)
			if flusher != nil {
				flusher.Flush()
			}
		}
		// Returning closes the connection; the client reads EOF here.
	}))
}

func runFollow(t *testing.T, serverURL string) (string, string, int) {
	t.Helper()
	configPath := writeConfig(t, serverURL, "ts_sess_test")
	return runCapture(t, []string{"app", "logs", "--app", "app-1", "--env", "env-1",
		"--pod", "pod-1", "--follow", "--config", configPath, "--workspace", "ws-1"})
}

func TestAppLogsFollowEndsOnEOF(t *testing.T) {
	server := logsFollowServer(t, []string{
		"event: line\ndata: {\"timestamp\":\"2026-01-01T00:00:00Z\",\"text\":\"hello\"}\n\n",
		"event: eof\ndata: {\"retention_note\":\"保留说明\",\"next_since\":\"\"}\n\n",
	})
	defer server.Close()

	stdout, stderr, code := runFollow(t, server.URL)
	if code != cli.ExitOK {
		t.Fatalf("eof must end the follow with success, exit = %d stderr=%s", code, stderr)
	}
	if strings.Contains(stderr, "closed before eof") {
		t.Fatalf("explicit eof must not be reported as a broken stream: %s", stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("ndjson lines = %d (%s)", len(lines), stdout)
	}
	var first, last map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("decode first line: %v", err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &last); err != nil {
		t.Fatalf("decode last line: %v", err)
	}
	if first["type"] != "line" || first["text"] != "hello" {
		t.Fatalf("first frame = %v", first)
	}
	if last["type"] != "ended" {
		t.Fatalf("last frame = %v, want ended", last)
	}
}

func TestAppLogsFollowMissingEOFIsFailure(t *testing.T) {
	server := logsFollowServer(t, []string{
		"event: line\ndata: {\"timestamp\":\"2026-01-01T00:00:00Z\",\"text\":\"hello\"}\n\n",
	})
	defer server.Close()

	stdout, stderr, code := runFollow(t, server.URL)
	if code != cli.ExitLocal {
		t.Fatalf("stream closed without eof must fail locally, exit = %d", code)
	}
	if !strings.Contains(stderr, "closed before eof") {
		t.Fatalf("stderr must report the missing eof: %s", stderr)
	}
	if !strings.Contains(stdout, `"type":"line"`) {
		t.Fatalf("already written lines must stay valid NDJSON: %s", stdout)
	}
}

func TestAppLogsFollowErrorFrameIsFailure(t *testing.T) {
	server := logsFollowServer(t, []string{
		"event: error\ndata: {\"reason\":\"timeout\",\"code\":\"timeout\",\"retryable\":true,\"detail\":\"deadline\"}\n\n",
	})
	defer server.Close()

	stdout, stderr, code := runFollow(t, server.URL)
	if code == cli.ExitOK {
		t.Fatalf("error frame must not be reported as success (stderr=%s stdout=%s)", stderr, stdout)
	}
	if !strings.Contains(stdout, `"type":"error"`) {
		t.Fatalf("error frame must be emitted as NDJSON: %s", stdout)
	}
	if !strings.Contains(stderr, "reason=timeout") {
		t.Fatalf("stderr must carry the server reason: %s", stderr)
	}
}

func TestAppLogsFollowPermissionFrameMapsToRejected(t *testing.T) {
	server := logsFollowServer(t, []string{
		"event: error\ndata: {\"reason\":\"app_not_authorized\",\"code\":\"forbidden\",\"retryable\":false}\n\n",
	})
	defer server.Close()

	_, stderr, code := runFollow(t, server.URL)
	if code != cli.ExitRejected {
		t.Fatalf("forbidden stream error exit = %d, want %d (stderr=%s)", code, cli.ExitRejected, stderr)
	}
}

// TestReleaseCreateHonorsExplicitTimeoutBeyondDefault verifies that --timeout overrides
// the fixed 20s client timeout: the fake control plane delays 21s before returning 201.
func TestReleaseCreateHonorsExplicitTimeoutBeyondDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("21s 的真实阻塞回归：-short 下跳过")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/releases") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		time.Sleep(21 * time.Second)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"rel-1","state":"succeeded","targets":[]}`))
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	start := time.Now()
	stdout, stderr, code := runCapture(t, []string{"app", "release", "create",
		"--app", "app-1", "--env", "env-1", "--yes", "--timeout", "1m",
		"--config", configPath, "--workspace", "ws-1", "--output", "json"})
	elapsed := time.Since(start)
	if code != cli.ExitOK {
		t.Fatalf("explicit --timeout must not be cut at the default 20s, exit = %d stderr=%s", code, stderr)
	}
	if elapsed < 20*time.Second {
		t.Fatalf("request returned after %v; the fixed 20s default should have been the only thing that could stop it", elapsed)
	}
	if !strings.Contains(stdout, `"state": "succeeded"`) {
		t.Fatalf("stdout = %s", stdout)
	}
}
