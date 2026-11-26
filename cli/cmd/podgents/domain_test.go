package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

// This file covers the contract behavior of the domain commands: the help
// catalog has no implemented-but-planned entries, request mapping (idempotency key/If-Match/secret write-only/confirmation),
// --all cursor following, --max-items truncation, download verification, replace-update merge semantics, and NDJSON/reset event stream.

// recordedRequest is a request recorded by the test server.
type recordedRequest struct {
	Method  string
	Path    string
	Query   string
	Header  http.Header
	Body    map[string]any
	RawBody string
}

// recorder records requests and returns preset responses.
type recorder struct {
	mu       sync.Mutex
	requests []recordedRequest
	handler  func(recordedRequest) (int, http.Header, string)
}

func (r *recorder) serve(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body map[string]any
		var rawBody string
		if req.Body != nil {
			buffer := new(bytes.Buffer)
			_, _ = buffer.ReadFrom(req.Body)
			rawBody = buffer.String()
			_ = json.Unmarshal(buffer.Bytes(), &body)
		}
		recorded := recordedRequest{
			Method: req.Method, Path: req.URL.Path, Query: req.URL.RawQuery,
			Header: req.Header.Clone(), Body: body, RawBody: rawBody,
		}
		r.mu.Lock()
		r.requests = append(r.requests, recorded)
		r.mu.Unlock()
		status, header, payload := r.handler(recorded)
		for key, values := range header {
			for _, value := range values {
				w.Header().Set(key, value)
			}
		}
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		if payload != "" {
			_, _ = w.Write([]byte(payload))
		}
	}))
}

func (r *recorder) snapshot() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedRequest, len(r.requests))
	copy(out, r.requests)
	return out
}

func lastRequest(t *testing.T, rec *recorder) recordedRequest {
	t.Helper()
	requests := rec.snapshot()
	if len(requests) == 0 {
		t.Fatal("no request recorded")
	}
	return requests[len(requests)-1]
}

// TestCatalogHasNoPlannedDomainCommands checks implemented commands are not marked planned
// so the catalog does not overstate or understate coverage.
func TestCatalogHasNoPlannedDomainCommands(t *testing.T) {
	implemented := []string{
		"workspace get", "workspace create", "workspace update", "workspace deletion-impact",
		"workspace delete", "workspace deletion", "workspace leave",
		"member list", "member update", "member remove", "member transfer-superadmin",
		"invitation list", "invitation create", "invitation revoke",
		"connection list", "connection get", "connection create", "connection update", "connection delete",
		"field list", "field create", "field update", "field delete",
		"skill list", "skill get", "skill import", "skill create", "skill update", "skill delete",
		"agent list", "agent get", "agent create", "agent update",
		"work-group list", "work-group get", "work-group create", "work-group update", "work-group delete",
		"project list", "project get", "project create", "project update", "project delete",
		"project link-app", "project unlink-app",
		"topic list", "topic get", "topic create", "topic update",
		"topic message list", "topic message post", "topic handoff", "topic round end", "topic subtopic create",
		"topic start", "topic conclusion post", "topic work-item list", "topic run list",
		"run get", "run operations", "operation decide",
		"file upload", "file get", "file download", "event list", "event watch",
	}
	byPath := map[string]command{}
	for _, spec := range commandTable() {
		byPath[strings.Join(spec.Path, " ")] = spec
	}
	for _, path := range implemented {
		spec, ok := byPath[path]
		if !ok {
			t.Fatalf("missing implemented command %q", path)
		}
		if spec.Planned {
			t.Fatalf("%s must not be planned", path)
		}
		if spec.Run == nil {
			t.Fatalf("%s has no implementation", path)
		}
		if spec.Scope == "" {
			t.Fatalf("%s must declare a scope", path)
		}
	}
	// Destructive commands are declared explicitly so catalog and confirmation share one source.
	for _, path := range []string{"workspace delete", "member remove", "cluster destroy",
		"cluster detach", "cluster node drain", "cluster node remove",
		"environment delete", "ingress delete", "certificate delete",
		"app release create", "app release rollback", "app restart", "app scale"} {
		spec := byPath[path]
		if !spec.Destructive {
			t.Fatalf("%s must be marked destructive", path)
		}
	}
}

// TestListAllFollowsServerCursor checks --all follows X-PodGents-Next-Cursor to the end.
func TestListAllFollowsServerCursor(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		}
		cursor := req.Query
		header := http.Header{}
		if strings.Contains(cursor, "cursor=") {
			header.Set("X-PodGents-Has-More", "false")
			return http.StatusOK, header, `[{"id":"m-2","role":"admin"}]`
		}
		header.Set("X-PodGents-Has-More", "true")
		header.Set("X-PodGents-Next-Cursor", "djE6MQ")
		return http.StatusOK, header, `[{"id":"m-1","role":"member"}]`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{"member", "list", "--all", "--config", configPath,
		"--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	var payload struct {
		Items      []map[string]any `json:"items"`
		Truncated  bool             `json:"truncated"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("decode: %v (%s)", err, stdout)
	}
	if len(payload.Items) != 2 || payload.Truncated || payload.NextCursor != "" {
		t.Fatalf("unexpected aggregated page: %+v", payload)
	}
	var memberCalls int
	for _, request := range rec.snapshot() {
		if strings.HasSuffix(request.Path, "/members") {
			memberCalls++
			if request.Query == "" {
				t.Fatalf("--all must request explicit pagination, got %q", request.Query)
			}
		}
	}
	if memberCalls != 2 {
		t.Fatalf("member list calls = %d, want 2", memberCalls)
	}
}

// TestListAllStopsAtMaxItems checks --max-items sets truncated and returns a continuation cursor.
func TestListAllStopsAtMaxItems(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		}
		header := http.Header{}
		header.Set("X-PodGents-Has-More", "true")
		header.Set("X-PodGents-Next-Cursor", "djE6MQ")
		return http.StatusOK, header, `[{"id":"m-1"},{"id":"m-2"}]`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{"member", "list", "--all", "--max-items", "2",
		"--config", configPath, "--output", "json", "--fail-on-truncated"})
	if code != cli.ExitTruncated {
		t.Fatalf("exit = %d stderr=%s, want %d", code, stderr, cli.ExitTruncated)
	}
	var payload struct {
		Truncated  bool   `json:"truncated"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("decode: %v (%s)", err, stdout)
	}
	if !payload.Truncated || payload.NextCursor == "" {
		t.Fatalf("truncation must be explicit: %+v", payload)
	}
}

// TestMemberUpdateAppsNoneClears checks --apps none sends an explicit empty array, not "unchanged".
func TestMemberUpdateAppsNoneClears(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		}
		return http.StatusOK, nil, `{"user_id":"u2","app_ids":[]}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	_, stderr, code := runCapture(t, []string{"member", "update", "u2", "--apps", "none",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPatch || request.Path != "/api/v1/workspaces/ws-1/members/u2" {
		t.Fatalf("unexpected request %s %s", request.Method, request.Path)
	}
	values, ok := request.Body["app_ids"].([]any)
	if !ok || len(values) != 0 {
		t.Fatalf("app_ids = %#v, want empty array", request.Body["app_ids"])
	}
	if request.Header.Get("Idempotency-Key") == "" {
		t.Fatal("write request must carry an Idempotency-Key")
	}
}

// TestDestructiveCommandRequiresYes checks a missing --yes sends no request.
func TestDestructiveCommandRequiresYes(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"superadmin"}]}`
		}
		return http.StatusNoContent, nil, ""
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, _, code := runCapture(t, []string{"workspace", "delete", "--confirm-name", "w",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("exit = %d, want %d", code, cli.ExitUsage)
	}
	if !strings.Contains(stdout, "confirmation_required") {
		t.Fatalf("error JSON = %s", stdout)
	}
	for _, request := range rec.snapshot() {
		if strings.HasPrefix(request.Path, "/api/v1/workspaces") && request.Method == http.MethodDelete {
			t.Fatalf("destructive request must not be sent: %s", request.Path)
		}
	}
}

// TestOperationDecideRequiresDigest checks a missing --digest is rejected before sending.
func TestOperationDecideRequiresDigest(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		}
		return http.StatusOK, nil, `{"id":"op-1"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	_, _, code := runCapture(t, []string{"operation", "decide", "op-1", "--approve",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("exit = %d, want %d", code, cli.ExitUsage)
	}
	// Passing both --approve and --reject must also be rejected.
	_, _, code = runCapture(t, []string{"operation", "decide", "op-1", "--approve", "--reject",
		"--digest", "sha256:abc", "--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("conflicting decision exit = %d, want %d", code, cli.ExitUsage)
	}
	// Happy path: decision and params_digest are sent in the body.
	_, stderr, code := runCapture(t, []string{"operation", "decide", "op-1", "--reject",
		"--digest", "sha256:abc", "--note", "no", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Path != "/api/v1/workspaces/ws-1/operations/op-1/decision" {
		t.Fatalf("unexpected path %s", request.Path)
	}
	if request.Body["decision"] != "rejected" || request.Body["params_digest"] != "sha256:abc" {
		t.Fatalf("unexpected decision body %#v", request.Body)
	}
}

// TestConnectionUpdateSecretOperation checks the keep/set/clear secret states and conflicting --clear-secret.
func TestConnectionUpdateSecretOperation(t *testing.T) {
	secretFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secretFile, []byte("s3cr3t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		}
		return http.StatusOK, nil, `{"id":"c-1","secret_configured":true}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	if stdout, stderr, code := runCapture(t, []string{"connection", "update", "c-1", "--name", "renamed",
		"--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("keep exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	request := lastRequest(t, rec)
	if request.Body["secret_operation"] != "keep" || request.Body["secret"] != nil {
		t.Fatalf("keep body = %#v", request.Body)
	}

	if _, _, code := runCapture(t, []string{"connection", "update", "c-1",
		"--secret-file", secretFile, "--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("set exit = %d", code)
	}
	request = lastRequest(t, rec)
	if request.Body["secret_operation"] != "set" || request.Body["secret"] != "s3cr3t" {
		t.Fatalf("set body = %#v", request.Body)
	}
	if strings.Contains(request.Query, "s3cr3t") {
		t.Fatal("secret must not appear in the query string")
	}

	if _, _, code := runCapture(t, []string{"connection", "update", "c-1", "--clear-secret",
		"--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("clear exit = %d", code)
	}
	if request = lastRequest(t, rec); request.Body["secret_operation"] != "clear" {
		t.Fatalf("clear body = %#v", request.Body)
	}

	_, _, code := runCapture(t, []string{"connection", "update", "c-1", "--clear-secret",
		"--secret-file", secretFile, "--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("conflicting secret flags exit = %d, want %d", code, cli.ExitUsage)
	}
}

// TestAgentUpdateMergesCurrentConfig checks a PUT replace keeps current values for omitted fields.
func TestAgentUpdateMergesCurrentConfig(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		case "/api/v1/workspaces/ws-1/agents/a-1":
			if req.Method == http.MethodGet {
				return http.StatusOK, nil, `{"id":"a-1","name":"old","visibility":"private","machine_id":"m-1",
					"tool":"claude-code","model":"opus","role_prompt":"be brief","work_dir":"repo",
					"permission_points":["repo.read"],"skills":[{"id":"s-1","name":"sk"}],
					"mcp_servers":[{"connection_id":"c-1","name":"mcp"}],"variables":[{"key":"A","secret":false,"configured":true}],
					"enabled":true,"config_version":7,"avatar":""}`
			}
			return http.StatusOK, nil, `{"id":"a-1","config_version":8}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	_, stderr, code := runCapture(t, []string{"agent", "update", "a-1", "--model", "sonnet",
		"--if-version", "7", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPut {
		t.Fatalf("method = %s", request.Method)
	}
	if request.Header.Get("If-Match") != "7" {
		t.Fatalf("If-Match = %q", request.Header.Get("If-Match"))
	}
	if request.Body["model"] != "sonnet" {
		t.Fatalf("model = %v", request.Body["model"])
	}
	// Omitted fields must keep their current values instead of being cleared.
	for key, want := range map[string]any{
		"name": "old", "role_prompt": "be brief", "work_dir": "repo", "machine_id": "m-1", "tool": "claude-code",
	} {
		if request.Body[key] != want {
			t.Fatalf("%s = %v, want %v", key, request.Body[key], want)
		}
	}
	if skills, _ := request.Body["skills"].([]any); len(skills) != 1 || skills[0] != "s-1" {
		t.Fatalf("skills = %#v", request.Body["skills"])
	}
	if mcp, _ := request.Body["mcp_servers"].([]any); len(mcp) != 1 || mcp[0] != "c-1" {
		t.Fatalf("mcp_servers = %#v", request.Body["mcp_servers"])
	}
	variables, _ := request.Body["variables"].([]any)
	if len(variables) != 1 {
		t.Fatalf("variables = %#v", request.Body["variables"])
	}
	if entry, _ := variables[0].(map[string]any); entry["operation"] != "keep" {
		t.Fatalf("existing variable must be kept: %#v", variables[0])
	}
}

// TestFileDownloadVerifiesChecksum checks data is written only after the checksum passes.
func TestFileDownloadVerifiesChecksum(t *testing.T) {
	content := []byte("attachment-bytes")
	sum := sha256.Sum256(content)
	checksum := hex.EncodeToString(sum[:])
	var serveCorrupt bool
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case strings.HasSuffix(req.Path, "/files/f-1"):
			return http.StatusOK, nil, fmt.Sprintf(`{"id":"f-1","name":"a.txt","checksum":"%s","size_bytes":%d}`,
				checksum, len(content))
		case strings.HasSuffix(req.Path, "/files/f-1/content"):
			if serveCorrupt {
				return http.StatusOK, http.Header{"Content-Type": {"application/octet-stream"}}, "corrupted"
			}
			return http.StatusOK, http.Header{"Content-Type": {"application/octet-stream"}}, string(content)
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	out := filepath.Join(t.TempDir(), "out.bin")
	_, stderr, code := runCapture(t, []string{"file", "download", "f-1", "--out", out,
		"--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	saved, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(saved, content) {
		t.Fatalf("download content = %q err=%v", saved, err)
	}

	serveCorrupt = true
	corruptOut := filepath.Join(t.TempDir(), "corrupt.bin")
	_, _, code = runCapture(t, []string{"file", "download", "f-1", "--out", corruptOut,
		"--config", configPath, "--output", "json"})
	if code != cli.ExitLocal {
		t.Fatalf("checksum mismatch exit = %d, want %d", code, cli.ExitLocal)
	}
	if _, statErr := os.Stat(corruptOut); statErr == nil {
		t.Fatal("checksum mismatch must not leave a file behind")
	}

	// --out - conflicts with --output json.
	_, _, code = runCapture(t, []string{"file", "download", "f-1", "--out", "-",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("conflicting output exit = %d, want %d", code, cli.ExitUsage)
	}
}

// TestMessageListLatestUsesWatermark checks the latest window is derived from the watermark.
func TestMessageListLatestUsesWatermark(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case "/api/v1/workspaces/ws-1/topics/t-1":
			return http.StatusOK, nil, `{"id":"t-1","watermark":120}`
		case "/api/v1/workspaces/ws-1/topics/t-1/messages":
			return http.StatusOK, nil, `{"items":[{"sequence":101},{"sequence":120}],"has_more":true}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{"topic", "message", "list", "t-1", "--latest", "20",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	var messageCall recordedRequest
	for _, request := range rec.snapshot() {
		if strings.HasSuffix(request.Path, "/messages") {
			messageCall = request
		}
	}
	if !strings.Contains(messageCall.Query, "after_sequence=100") || !strings.Contains(messageCall.Query, "limit=20") {
		t.Fatalf("query = %q, want after_sequence=100&limit=20", messageCall.Query)
	}
	var payload struct {
		Items     []map[string]any `json:"items"`
		Truncated bool             `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("decode: %v (%s)", err, stdout)
	}
	if len(payload.Items) != 2 || !payload.Truncated {
		t.Fatalf("payload = %+v", payload)
	}
}

// TestEventWatchEmitsNDJSONAndRecoversFromReset checks the stream resumes from the latest sequence after reset.
func TestEventWatchEmitsNDJSONAndRecoversFromReset(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/session" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`))
			return
		}
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if calls == 1 {
			_, _ = w.Write([]byte("event: event\nid: 5\ndata: {\"type\":\"message.created\",\"sequence\":5}\n\n"))
			_, _ = w.Write([]byte("event: stream.reset\ndata: {\"reason\":\"cursor_expired\",\"latest_sequence\":9}\n\n"))
			return
		}
		_, _ = w.Write([]byte("event: event\nid: 10\ndata: {\"type\":\"run.started\",\"sequence\":10}\n\n"))
	}))
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	var stdout, stderr bytes.Buffer
	code := runWithIO([]string{"event", "watch", "--after", "3", "--reconnect", "0", "--config", configPath,
		"--output", "json"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" })
	// The server closes after the second frame with reconnect disabled: the failure goes to stderr, stdout stays NDJSON.
	if code != cli.ExitLocal {
		t.Fatalf("exit = %d stderr=%s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "error") {
		t.Fatalf("stdout must stay pure NDJSON: %s", stdout.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	var types []string
	for _, line := range lines {
		if line == "" {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("line is not NDJSON: %q", line)
		}
		types = append(types, frame["type"].(string))
	}
	want := []string{"event", "reset", "event"}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("frames = %v, want %v", types, want)
	}
	if calls != 2 {
		t.Fatalf("stream calls = %d, want 2 (reset must reconnect with the new cursor)", calls)
	}
}

// TestRepeatableFlagsKeepAllValues checks repeatable flags such as participants.
func TestRepeatableFlagsKeepAllValues(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		case "/api/v1/workspaces/ws-1/fields":
			// --field takes a key that the CLI resolves to a field definition ID via resource_kind+key.
			return http.StatusOK, nil, `[{"id":"f-1","resource_kind":"topic","key":"severity"}]`
		}
		return http.StatusCreated, nil, `{"id":"t-1"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")
	bodyFile := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(bodyFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runCapture(t, []string{"topic", "create", "--title", "T", "--body-file", bodyFile,
		"--visibility", "public", "--mode", "free", "--participant", "agent:a-1",
		"--participant", "user:u-2", "--field", "severity=high", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	participants, _ := request.Body["participants"].([]any)
	if len(participants) != 2 {
		t.Fatalf("participants = %#v", request.Body["participants"])
	}
	first, _ := request.Body["first_message"].(map[string]any)
	if first["body"] != "hello" || first["body_format"] != "markdown" {
		t.Fatalf("first_message = %#v", request.Body["first_message"])
	}
	fields, _ := request.Body["fields"].(map[string]any)
	if fields["f-1"] != "high" {
		t.Fatalf("fields must key by field definition id: %#v", request.Body["fields"])
	}
}

// TestBuildTargetSetSendsMachineList checks the CLI sends an explicit machine list, so clearing works
// and repeated --machine values keep their order.
func TestBuildTargetSetSendsMachineList(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch req.Path {
		case "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		case "/api/v1/workspaces/ws-1/build-target":
			return http.StatusOK, nil, `{"strategy":"round_robin","machines":[]}`
		}
		return http.StatusCreated, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	if _, stderr, code := runCapture(t, []string{"build-target", "set", "--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	cleared := lastRequest(t, rec)
	if ids, ok := cleared.Body["machine_ids"].([]any); !ok || len(ids) != 0 {
		t.Fatalf("clearing must send an empty machine list: %#v", cleared.Body["machine_ids"])
	}

	if _, stderr, code := runCapture(t, []string{"build-target", "set", "--machine", "m-1", "--machine", "m-2",
		"--strategy", "round-robin", "--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	ids, _ := request.Body["machine_ids"].([]any)
	if len(ids) != 2 || ids[0] != "m-1" || ids[1] != "m-2" || request.Body["strategy"] != "round_robin" {
		t.Fatalf("build target body = %#v", request.Body)
	}
}

// TestServerErrorMapsToExitCode checks 400 errors such as invalid_cursor map to exit code 3.
func TestServerErrorMapsToExitCode(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		}
		return http.StatusBadRequest, nil,
			`{"error":{"code":"invalid_argument","message_key":"error.invalid_argument","details":{"reason":"invalid_cursor"}}}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, _, code := runCapture(t, []string{"member", "list", "--cursor", "bogus",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitRejected {
		t.Fatalf("exit = %d, want %d", code, cli.ExitRejected)
	}
	if !strings.Contains(stdout, "invalid_cursor") {
		t.Fatalf("error JSON = %s", stdout)
	}
	_ = strconv.Itoa(0)
}

func TestAgentUpdatePreservesFollowLatestSkills(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		if req.Path == "/api/v1/auth/session" {
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		}
		if req.Method == http.MethodGet {
			return http.StatusOK, nil, `{
				"id":"ag-1","name":"Worker","visibility":"public","machine_id":"m-1",
				"tool":"codex","model":"gpt-5","thinking_level":"","fast_mode":false,
				"launch_args":[],"role_prompt":"","work_dir":"",
				"skills":[
					{"id":"sk-1","name":"browser","follow_latest":true},
					{"id":"sk-2","name":"lint","follow_latest":false},
					{"id":"sk-3","name":"deploy","follow_latest":true}
				],
				"runtime_skills":[],"mcp_servers":[],"enabled":true,"avatar":"","variables":[]
			}`
		}
		return http.StatusOK, nil, `{"id":"ag-1","name":"Worker Updated"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	if _, stderr, code := runCapture(t, []string{"agent", "update", "ag-1", "--name", "Worker Updated",
		"--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	follow, _ := req.Body["follow_latest_skills"].([]any)
	if len(follow) != 2 || follow[0] != "sk-1" || follow[1] != "sk-3" {
		t.Fatalf("follow_latest_skills = %#v, want [sk-1 sk-3]", req.Body["follow_latest_skills"])
	}

	if _, stderr, code := runCapture(t, []string{"agent", "update", "ag-1", "--skills", "sk-2,sk-3",
		"--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	req2 := lastRequest(t, rec)
	follow2, _ := req2.Body["follow_latest_skills"].([]any)
	if len(follow2) != 1 || follow2[0] != "sk-3" {
		t.Fatalf("filtered follow_latest_skills = %#v, want [sk-3]", req2.Body["follow_latest_skills"])
	}
}
