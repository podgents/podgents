package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/install"
)

const (
	workspaceJia = "ws-jia"
	workspaceYi  = "ws-yi"
	tokenJia     = "dev-token-jia"
	tokenEmpty   = "dev-token-empty"
)

// fakeJournal is an in-memory event log for verifying HTTP contracts without PostgreSQL.
type fakeJournal struct {
	mu     sync.Mutex
	events map[string][]v1.EventEnvelope
}

func newFakeJournal() *fakeJournal {
	return &fakeJournal{events: map[string][]v1.EventEnvelope{}}
}

func (f *fakeJournal) AppendEvent(_ context.Context, envelope v1.EventEnvelope) (v1.EventEnvelope, error) {
	if err := envelope.Validate(); err != nil {
		return v1.EventEnvelope{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	envelope.Sequence = int64(len(f.events[envelope.WorkspaceID]) + 1)
	f.events[envelope.WorkspaceID] = append(f.events[envelope.WorkspaceID], envelope)
	return envelope, nil
}

func (f *fakeJournal) EventsAfter(_ context.Context, workspaceID string, after int64, limit int) ([]v1.EventEnvelope, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []v1.EventEnvelope
	for _, envelope := range f.events[workspaceID] {
		if envelope.Sequence > after && len(out) < limit {
			out = append(out, envelope)
		}
	}
	return out, nil
}

func (f *fakeJournal) LatestSequence(_ context.Context, workspaceID string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return int64(len(f.events[workspaceID])), nil
}

func testConfig() config.Config {
	cfg := config.Default()
	cfg.InstanceMode = config.ModeHosted
	cfg.HTTP.PublicURL = "https://podgents.test"
	cfg.Auth.Providers = []string{"password", "github"}
	cfg.Limits.EventReplayMax = 100
	cfg.Limits.EventStreamHeartbeat = 20 * time.Second
	return cfg
}

// testInstaller builds a configured install dispatch service for integration tests covering
// onboarding and session semantics; downloads fail closed with artifact_unavailable (empty local dir).
func testInstaller(t *testing.T, cfg config.Config) *install.Service {
	t.Helper()
	return install.New(nil, install.Options{
		PublicURL:   cfg.HTTP.PublicURL,
		Environment: string(cfg.Environment),
		Version:     "0.1.3",
		LocalDir:    t.TempDir(),
		Targets:     install.DefaultTargets,
	})
}

func testResolver() *auth.StaticResolver {
	return auth.NewStaticResolver([]auth.TokenEntry{
		{Token: tokenJia, UserID: "user-lin", WorkspaceID: workspaceJia, Role: "superadmin"},
		{Token: tokenEmpty, UserID: "user-none", WorkspaceID: workspaceYi, Role: "member"},
	})
}

func newTestServer(t *testing.T, journal events.Journal) (*httptest.Server, *httpapi.Server) {
	t.Helper()
	return newTestServerWithConfig(t, testConfig(), journal)
}

// newTestServerWithConfig lets tests override instance config, e.g. to verify heartbeat fallback.
func newTestServerWithConfig(t *testing.T, cfg config.Config, journal events.Journal) (*httptest.Server, *httpapi.Server) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httpapi.New(cfg, journal, events.NewHub(), testResolver(), logger)
	// Start install distribution as a configured instance (fixed version + local artifact dir) for public scripts and token auth.
	server.Installs = testInstaller(t, cfg)
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)
	return httpServer, server
}

func doRequest(t *testing.T, method, url, token string) (*http.Response, map[string]any) {
	t.Helper()
	request, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	var body map[string]any
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &body); err != nil {
			t.Fatalf("decode body %q: %v", string(data), err)
		}
	}
	return response, body
}

func errorCode(t *testing.T, body map[string]any) string {
	t.Helper()
	envelope, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %v", body)
	}
	code, _ := envelope["code"].(string)
	if version, _ := envelope["schema_version"].(string); version != v1.SchemaVersion {
		t.Fatalf("error envelope schema_version = %q", version)
	}
	if key, _ := envelope["message_key"].(string); !strings.HasPrefix(key, "error.") {
		t.Fatalf("message_key = %q, want namespaced key", key)
	}
	return code
}

// TestMetaEndpoint verifies instance meta exposes login methods, locales, and release parameters.
func TestMetaEndpoint(t *testing.T) {
	server, _ := newTestServer(t, newFakeJournal())
	response, body := doRequest(t, http.MethodGet, server.URL+"/api/v1/meta", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if body["api_version"] != "v1" || body["schema_version"] != "v1" {
		t.Errorf("versions = %v", body)
	}
	if body["instance_mode"] != "hosted" {
		t.Errorf("instance_mode = %v", body["instance_mode"])
	}
	features, _ := body["features"].(map[string]any)
	if features["password_login"] != true || features["github_login"] != true {
		t.Errorf("features = %v", features)
	}
	if _, ok := features["gitlab_login"]; ok {
		t.Error("gitlab_login should be absent when not configured")
	}
	limits, _ := body["limits"].(map[string]any)
	if limits["event_replay_max"] != float64(100) {
		t.Errorf("limits = %v", limits)
	}
	// The SSE watchdog consumes this value directly: it must be the effective period (default 20s), not 0 or missing.
	if limits["event_stream_heartbeat_seconds"] != float64(20) {
		t.Errorf("event_stream_heartbeat_seconds = %v, want 20", limits["event_stream_heartbeat_seconds"])
	}
	locales, _ := body["locales"].([]any)
	if len(locales) != 2 {
		t.Errorf("locales = %v", locales)
	}
	if response.Header.Get("X-Request-Id") == "" {
		t.Error("response must carry X-Request-Id")
	}
}

// TestMetaMatchesGeneratedSchema ensures server Meta matches the generated contract,
// so clients can consume contracts/ts/v1/meta.ts without field mismatches.
func TestMetaMatchesGeneratedSchema(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller")
	}
	schemaPath := filepath.Join(filepath.Dir(file), "..", "..", "..", "contracts", "schema", "v1", "meta.schema.json")
	schema, err := jsonschema.Compile(schemaPath)
	if err != nil {
		t.Fatalf("compile meta schema: %v", err)
	}

	server, _ := newTestServer(t, newFakeJournal())
	response, body := doRequest(t, http.MethodGet, server.URL+"/api/v1/meta", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if err := schema.Validate(body); err != nil {
		t.Fatalf("meta response does not match contracts/schema/v1/meta.schema.json: %v", err)
	}
	limits, _ := body["limits"].(map[string]any)
	for _, key := range []string{
		"run_retry_max_attempts", "run_heartbeat_timeout_seconds", "result_submit_window_hours",
		"log_retention_days", "metrics_sample_interval_seconds", "event_replay_max", "max_upload_bytes",
		"run_context_budget_tokens", "event_stream_heartbeat_seconds",
	} {
		if _, ok := limits[key]; !ok {
			t.Errorf("limits.%s missing from meta", key)
		}
	}
}

// TestMetaEventStreamHeartbeatUsesEffectivePeriod covers the SSE heartbeat contract: meta must
// advertise the effective period shared with the stream (20s stays 20; unset 0 falls back to 20).
func TestMetaEventStreamHeartbeatUsesEffectivePeriod(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller")
	}
	schema, err := jsonschema.Compile(filepath.Join(filepath.Dir(file), "..", "..", "..",
		"contracts", "schema", "v1", "meta.schema.json"))
	if err != nil {
		t.Fatalf("compile meta schema: %v", err)
	}

	cases := []struct {
		name       string
		configured time.Duration
		want       float64
	}{
		{"configured 20s", 20 * time.Second, 20},
		{"unset falls back to default", 0, 20},
		{"sub-second rounds up instead of advertising zero", 50 * time.Millisecond, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Limits.EventStreamHeartbeat = tc.configured
			server, _ := newTestServerWithConfig(t, cfg, newFakeJournal())
			response, body := doRequest(t, http.MethodGet, server.URL+"/api/v1/meta", "")
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", response.StatusCode)
			}
			if err := schema.Validate(body); err != nil {
				t.Fatalf("meta response does not match generated schema: %v", err)
			}
			limits, _ := body["limits"].(map[string]any)
			if got := limits["event_stream_heartbeat_seconds"]; got != tc.want {
				t.Fatalf("event_stream_heartbeat_seconds = %v, want %v", got, tc.want)
			}
			// Keep the same source as the period used by the event stream.
			if effective := cfg.EffectiveEventStreamHeartbeat(); int(effective.Seconds()) == 0 && tc.want != 1 {
				t.Fatalf("effective heartbeat %s contradicts advertised %v", effective, tc.want)
			}
		})
	}
}

func TestHealthAndReady(t *testing.T) {
	server, _ := newTestServer(t, newFakeJournal())
	response, body := doRequest(t, http.MethodGet, server.URL+"/healthz", "")
	if response.StatusCode != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("healthz = %d %v", response.StatusCode, body)
	}
	response, body = doRequest(t, http.MethodGet, server.URL+"/readyz", "")
	if response.StatusCode != http.StatusOK || body["status"] != "ready" {
		t.Fatalf("readyz = %d %v", response.StatusCode, body)
	}
}

// TestAuthAndWorkspaceBoundary verifies unauthenticated and cross-workspace access are rejected without leaking existence.
func TestAuthAndWorkspaceBoundary(t *testing.T) {
	server, _ := newTestServer(t, newFakeJournal())

	response, body := doRequest(t, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+"/events", "")
	if response.StatusCode != http.StatusUnauthorized || errorCode(t, body) != "unauthorized" {
		t.Fatalf("unauthenticated: %d %v", response.StatusCode, body)
	}

	response, body = doRequest(t, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+"/events", "bogus-token")
	if response.StatusCode != http.StatusUnauthorized || errorCode(t, body) != "unauthorized" {
		t.Fatalf("invalid token: %d %v", response.StatusCode, body)
	}

	response, body = doRequest(t, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+"/events", tokenEmpty)
	if response.StatusCode != http.StatusForbidden || errorCode(t, body) != "workspace_scope_mismatch" {
		t.Fatalf("cross workspace: %d %v", response.StatusCode, body)
	}
}

// TestStatsEndpointFailsHonestlyWithoutService verifies a missing stats service returns an explicit error,
// not 200 with empty/zero data (missing data must not masquerade as real zeros).
func TestStatsEndpointFailsHonestlyWithoutService(t *testing.T) {
	server, _ := newTestServer(t, newFakeJournal())
	from := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	to := time.Now().UTC().Format(time.RFC3339)
	response, body := doRequest(t, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+
		"/stats/overview?from="+from+"&to="+to, tokenJia)
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.StatusCode)
	}
	if code := errorCode(t, body); code != "unavailable" {
		t.Fatalf("code = %s, want unavailable", code)
	}
}

// nonFlushingWriter simulates a transport/proxy without streaming support (no http.Flusher).
type nonFlushingWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (w *nonFlushingWriter) Header() http.Header { return w.header }
func (w *nonFlushingWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(data)
}
func (w *nonFlushingWriter) WriteHeader(status int) { w.status = status }

// TestStreamUnsupportedFollowsDetailsContract verifies environment-type unsupported only requires operation_id
// and does not fabricate the phase used by not_implemented; contract and implementation must agree.
func TestStreamUnsupportedFollowsDetailsContract(t *testing.T) {
	journal := newFakeJournal()
	_, apiServer := newTestServer(t, journal)
	writer := &nonFlushingWriter{header: http.Header{}}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceJia+"/events/stream?after_sequence=0", nil)
	request.Header.Set("Authorization", "Bearer "+tokenJia)

	apiServer.Routes().ServeHTTP(writer, request)

	if writer.status != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", writer.status)
	}
	var body map[string]any
	if err := json.Unmarshal(writer.body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	envelope, _ := body["error"].(map[string]any)
	if envelope["code"] != "unsupported" {
		t.Fatalf("code = %v", envelope["code"])
	}
	details, _ := envelope["details"].(map[string]any)
	if details["reason"] != "streaming_unsupported" {
		t.Errorf("details.reason = %v", details["reason"])
	}
	if details["operation_id"] != "GET /api/v1/workspaces/{workspace_id}/events/stream" {
		t.Errorf("details.operation_id = %v", details["operation_id"])
	}
	if _, hasPhase := details["phase"]; hasPhase {
		t.Error("environment-type unsupported must not fabricate a not_implemented phase")
	}
}

func TestUnknownRouteAndMethod(t *testing.T) {
	server, _ := newTestServer(t, newFakeJournal())
	response, body := doRequest(t, http.MethodGet, server.URL+"/api/v1/nope", tokenJia)
	if response.StatusCode != http.StatusNotFound || errorCode(t, body) != "not_found" {
		t.Fatalf("unknown route: %d %v", response.StatusCode, body)
	}
	response, body = doRequest(t, http.MethodDelete, server.URL+"/api/v1/meta", "")
	if response.StatusCode != http.StatusBadRequest || errorCode(t, body) != "invalid_argument" {
		t.Fatalf("method not allowed: %d %v", response.StatusCode, body)
	}
}

// TestListEventsCursor verifies replay cursors and parameter validation.
func TestListEventsCursor(t *testing.T) {
	journal := newFakeJournal()
	server, _ := newTestServer(t, journal)
	for i := 0; i < 3; i++ {
		if _, err := journal.AppendEvent(context.Background(), sampleEnvelope(workspaceJia, v1.EventRoundSilent)); err != nil {
			t.Fatal(err)
		}
	}
	response, body := doRequest(t, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+"/events?after_sequence=1", tokenJia)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %v", response.StatusCode, body)
	}
	items, _ := body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	cursor, _ := body["cursor"].(map[string]any)
	if cursor["after_sequence"] != float64(3) || cursor["has_more"] != false {
		t.Errorf("cursor = %v", cursor)
	}

	response, body = doRequest(t, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+"/events?after_sequence=abc", tokenJia)
	if response.StatusCode != http.StatusBadRequest || errorCode(t, body) != "invalid_argument" {
		t.Fatalf("bad cursor: %d %v", response.StatusCode, body)
	}
	response, body = doRequest(t, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+"/events?limit=10000", tokenJia)
	if response.StatusCode != http.StatusBadRequest || errorCode(t, body) != "invalid_argument" {
		t.Fatalf("bad limit: %d %v", response.StatusCode, body)
	}
}

func sampleEnvelope(workspaceID string, eventType v1.EventType) v1.EventEnvelope {
	return v1.EventEnvelope{
		EventID:       "evt-" + fmt.Sprintf("%d", time.Now().UnixNano()),
		Type:          eventType,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   workspaceID,
		OccurredAt:    time.Now().UTC(),
		Source:        v1.EventSource{Kind: v1.SourceKindSystem, ID: "system"},
		Subject:       v1.Subject{TopicID: "topic-1", RoundID: "round-1"},
		Causality:     v1.Causality{TraceID: "trace-1", CorrelationID: "corr-1"},
		Payload:       json.RawMessage(`{"watermark":42}`),
	}
}

// readFrames reads SSE frames until stop is satisfied or the timeout expires.
func readFrames(t *testing.T, reader io.Reader, stop func(frames []frame) bool, timeout time.Duration) []frame {
	t.Helper()
	type result struct{ frames []frame }
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var frames []frame
	var current frame
	done := make(chan result, 1)
	go func() {
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case line == "":
				if current.event != "" {
					frames = append(frames, current)
					if stop(frames) {
						done <- result{frames: frames}
						return
					}
					current = frame{}
				}
			case strings.HasPrefix(line, "event: "):
				current.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "id: "):
				current.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data: "):
				current.data = strings.TrimPrefix(line, "data: ")
			}
		}
		done <- result{frames: frames}
	}()
	select {
	case got := <-done:
		return got.frames
	case <-time.After(timeout):
		t.Fatalf("timeout waiting for SSE frames, got %d", len(frames))
		return nil
	}
}

type frame struct {
	event string
	id    string
	data  string
}

// TestEventStreamReplayAndReset verifies the live stream replays first and sends stream.reset for invalid cursors.
func TestEventStreamReplayAndReset(t *testing.T) {
	journal := newFakeJournal()
	server, _ := newTestServer(t, journal)
	for i := 0; i < 2; i++ {
		if _, err := journal.AppendEvent(context.Background(), sampleEnvelope(workspaceJia, v1.EventRoundSilent)); err != nil {
			t.Fatal(err)
		}
	}

	// Normal resume: starting from 0 should receive event frames with sequences 1 and 2.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		server.URL+"/api/v1/workspaces/"+workspaceJia+"/events/stream?after_sequence=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+tokenJia)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d", response.StatusCode)
	}
	frames := readFrames(t, response.Body, func(frames []frame) bool { return len(frames) == 2 }, 3*time.Second)
	if len(frames) < 2 {
		t.Fatalf("frames = %d, want at least 2", len(frames))
	}
	if frames[0].event != "event" || frames[0].id != "1" || frames[1].id != "2" {
		t.Fatalf("unexpected replay frames: %+v", frames[:2])
	}
	var envelope v1.EventEnvelope
	if err := json.Unmarshal([]byte(frames[0].data), &envelope); err != nil {
		t.Fatalf("frame data must be an EventEnvelope: %v", err)
	}
	if err := envelope.Validate(); err != nil {
		t.Fatalf("streamed envelope must satisfy the contract: %v", err)
	}
	cancel()

	// Cursor ahead: must send stream.reset to force a rebuild rather than pretend there is no history.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	request2, err := http.NewRequestWithContext(ctx2, http.MethodGet,
		server.URL+"/api/v1/workspaces/"+workspaceJia+"/events/stream?after_sequence=99", nil)
	if err != nil {
		t.Fatal(err)
	}
	request2.Header.Set("Authorization", "Bearer "+tokenJia)
	response2, err := http.DefaultClient.Do(request2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response2.Body.Close() }()
	resetFrames := readFrames(t, response2.Body, func(frames []frame) bool { return len(frames) == 1 }, 3*time.Second)
	if len(resetFrames) == 0 || resetFrames[0].event != "stream.reset" {
		t.Fatalf("first frame must be stream.reset, got %+v", resetFrames)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(resetFrames[0].data), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["reason"] != "cursor_ahead" {
		t.Errorf("reset reason = %v", payload["reason"])
	}
	cancel2()
}

func TestMain(m *testing.M) {
	os.Exit(m.Run())
}

