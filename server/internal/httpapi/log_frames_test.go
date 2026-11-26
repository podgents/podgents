package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// logFrame is one SSE event frame (the event/data lines).
type logFrame struct {
	Event string
	Data  map[string]any
}

func parseLogFrames(t *testing.T, raw string) []logFrame {
	t.Helper()
	frames := make([]logFrame, 0, 8)
	for _, block := range strings.Split(strings.TrimRight(raw, "\n"), "\n\n") {
		var frame logFrame
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				frame.Event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				payload := strings.TrimPrefix(line, "data: ")
				if err := json.Unmarshal([]byte(payload), &frame.Data); err != nil {
					t.Fatalf("decode frame data %q: %v", payload, err)
				}
			}
		}
		if frame.Event != "" {
			frames = append(frames, frame)
		}
	}
	return frames
}

func findFrame(frames []logFrame, event string) (logFrame, bool) {
	for _, frame := range frames {
		if frame.Event == event {
			return frame, true
		}
	}
	return logFrame{}, false
}

// logTestEnv is a minimal release environment with real routes and a fake cluster, used only for log error classification.
type logTestEnv struct {
	env           *t14Env
	token         string
	workspaceID   string
	appID         string
	environmentID string
	clusterID     string
	namespace     string
	podName       string
	fake          *fakeKube
}

func newLogTestEnv(t *testing.T) *logTestEnv {
	t.Helper()
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("log-reason")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	appID := env.createImageApp(token, workspaceID, "profile")
	version := env.seedVersion(workspaceID, appID, t14Digest1)
	expectStatus(t, env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": version, "replicas": 1,
	}), http.StatusOK, "save config")
	released := env.publish(token, workspaceID, appID, map[string]any{
		"environment_id": environmentID, "app_version_id": version,
	})
	expectStatus(t, released, http.StatusCreated, "publish")
	if str(released.body, "state") != "succeeded" {
		t.Fatalf("release failed: %s", released.raw)
	}
	namespace := str(findTarget(t, released.body, clusterID), "namespace")
	return &logTestEnv{
		env: env, token: token, workspaceID: workspaceID, appID: appID,
		environmentID: environmentID, clusterID: clusterID, namespace: namespace,
		podName: "podgents-app-" + shortAppID(appID) + "-0", fake: fake,
	}
}

func (e *logTestEnv) logsPath(pod string) string {
	return "/api/v1/workspaces/" + e.workspaceID + "/apps/" + e.appID +
		"/environments/" + e.environmentID + "/instances/" + pod + "/logs?cluster_id=" + e.clusterID
}

func (e *logTestEnv) setLogContent(pod string, content string) {
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	e.fake.podLogs[e.namespace+"/"+pod] = content
}

func (e *logTestEnv) setLogStatus(status int) {
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	e.fake.podLogStatus = status
}

// TestLogFollowFramesEmptyIsEOF: truly empty logs still produce an eof frame, not an error frame or a "no matching logs" failure.
func TestLogFollowFramesEmptyIsEOF(t *testing.T) {
	e := newLogTestEnv(t)
	e.setLogContent(e.podName, "")
	stream := e.env.request(http.MethodGet, e.logsPath(e.podName)+"&follow=true", e.token, nil)
	expectStatus(t, stream, http.StatusOK, "follow empty logs")
	frames := parseLogFrames(t, string(stream.raw))
	if _, ok := findFrame(frames, "error"); ok {
		t.Fatalf("empty logs must not produce an error frame: %s", stream.raw)
	}
	if _, ok := findFrame(frames, "line"); ok {
		t.Fatalf("empty logs must not invent lines: %s", stream.raw)
	}
	eof, ok := findFrame(frames, "eof")
	if !ok || str(eof.Data, "retention_note") == "" {
		t.Fatalf("empty logs must close with eof + retention note: %s", stream.raw)
	}
}

// TestLogFollowFramesLineLimitIsTruncated: the line limit is a typed reason and is retryable after narrowing the window.
func TestLogFollowFramesLineLimitIsTruncated(t *testing.T) {
	e := newLogTestEnv(t)
	// The test environment has MaxLogLines=50; with 120 lines, follow stops at line 51.
	var builder strings.Builder
	for index := 0; index < 120; index++ {
		builder.WriteString("2026-11-04T10:00:" + pad2(index%60) + ".000000001Z line " + pad2(index) + "\n")
	}
	e.setLogContent(e.podName, builder.String())
	stream := e.env.request(http.MethodGet, e.logsPath(e.podName)+"&follow=true", e.token, nil)
	expectStatus(t, stream, http.StatusOK, "follow truncated logs")
	frames := parseLogFrames(t, string(stream.raw))
	errFrame, ok := findFrame(frames, "error")
	if !ok {
		t.Fatalf("line limit must close with an error frame: %s", truncateForLog(string(stream.raw)))
	}
	if str(errFrame.Data, "reason") != "log_stream_truncated" {
		t.Fatalf("reason = %q, want log_stream_truncated", str(errFrame.Data, "reason"))
	}
	if errFrame.Data["retryable"] != true {
		t.Fatalf("truncation is retryable after narrowing the window: %v", errFrame.Data)
	}
	if str(errFrame.Data, "code") != "unavailable" {
		t.Fatalf("code = %q, want unavailable", str(errFrame.Data, "code"))
	}
}

// TestLogPermissionIsNotBrokenStream: a cluster RBAC rejection (403) must have its own code and be non-retryable,
// and must not be mixed into a "broken stream" or make the UI think retrying will help.
func TestLogPermissionIsNotBrokenStream(t *testing.T) {
	e := newLogTestEnv(t)
	e.setLogContent(e.podName, "2026-11-04T10:00:00.000000001Z starting application\n")
	e.setLogStatus(http.StatusForbidden)

	snapshot := e.env.request(http.MethodGet, e.logsPath(e.podName), e.token, nil)
	expectStatus(t, snapshot, http.StatusForbidden, "snapshot logs without RBAC")
	expectCode(t, snapshot, "forbidden", "snapshot logs without RBAC")
	envelope := snapshot.body["error"].(map[string]any)
	details, _ := envelope["details"].(map[string]any)
	if str(details, "reason") != "log_forbidden" {
		t.Fatalf("snapshot reason = %q, want log_forbidden (%s)", str(details, "reason"), snapshot.raw)
	}
	if envelope["retryable"] != false {
		t.Fatalf("permission failure must not be retryable: %s", snapshot.raw)
	}
	if details["http_status"] == nil {
		t.Fatalf("permission failure must state the upstream status: %s", snapshot.raw)
	}

	follow := e.env.request(http.MethodGet, e.logsPath(e.podName)+"&follow=true", e.token, nil)
	expectStatus(t, follow, http.StatusOK, "follow logs without RBAC")
	frames := parseLogFrames(t, string(follow.raw))
	errFrame, ok := findFrame(frames, "error")
	if !ok {
		t.Fatalf("permission failure must close the follow stream with an error frame: %s", follow.raw)
	}
	if str(errFrame.Data, "reason") != "log_forbidden" || str(errFrame.Data, "code") != "forbidden" {
		t.Fatalf("follow error frame = %v, want log_forbidden/forbidden", errFrame.Data)
	}
	if errFrame.Data["retryable"] != false {
		t.Fatalf("follow permission failure must not be retryable: %v", errFrame.Data)
	}
}

// TestLogMissingPodStaysNotFound: a 404 is not swallowed by error classification (the target is still missing, not a broken stream).
func TestLogMissingPodStaysNotFound(t *testing.T) {
	e := newLogTestEnv(t)
	missing := e.env.request(http.MethodGet, e.logsPath("podgents-app-does-not-exist"), e.token, nil)
	expectStatus(t, missing, http.StatusNotFound, "logs for a pod that does not exist")
	expectCode(t, missing, "not_found", "logs for a pod that does not exist")
	envelope := missing.body["error"].(map[string]any)
	details, _ := envelope["details"].(map[string]any)
	if str(details, "reason") != "pod_or_container_not_found" {
		t.Fatalf("reason = %q, want pod_or_container_not_found (%s)", str(details, "reason"), missing.raw)
	}
	if envelope["retryable"] != false {
		t.Fatalf("missing pod must not be retryable: %s", missing.raw)
	}
}

func pad2(value int) string {
	if value < 10 {
		return "0" + string(rune('0'+value))
	}
	return string(rune('0'+value/10)) + string(rune('0'+value%10))
}

func truncateForLog(raw string) string {
	if len(raw) > 600 {
		return raw[:600] + "…"
	}
	return raw
}

// openFollowStream opens a follow stream directly (not via env.request): SSE does not return until the stream ends,
// so frames must be read incrementally and released on cancel.
func (e *logTestEnv) openFollowStream(t *testing.T, query string) (*http.Response, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		e.env.server.URL+e.logsPath(e.podName)+query, nil)
	if err != nil {
		cancel()
		t.Fatalf("build follow request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+e.token)
	request.Header.Set("Accept", "text/event-stream")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		cancel()
		t.Fatalf("open follow stream: %v", err)
	}
	return response, func() {
		_ = response.Body.Close()
		cancel()
	}
}

// TestLogFollowSurvivesWholeRequestTimeout is an HTTP-layer regression test:
// the instance client uses the default VerifyTimeout=5s as the whole-request timeout (the production default).
// A follow that outputs for 6s must receive every line and end with eof, not be cut into log_stream_broken by the whole-request timeout.
func TestLogFollowSurvivesWholeRequestTimeout(t *testing.T) {
	e := newLogTestEnv(t)
	const lines = 7
	e.fake.mu.Lock()
	e.fake.podLogs[e.namespace+"/"+e.podName] = ""
	e.fake.podLogLineDelay = 850 * time.Millisecond
	e.fake.mu.Unlock()
	var builder strings.Builder
	for index := 0; index < lines; index++ {
		builder.WriteString("2026-11-04T10:00:" + pad2(index) + ".000000001Z slow " + pad2(index) + "\n")
	}
	e.setLogContent(e.podName, builder.String())
	t.Cleanup(func() {
		e.fake.mu.Lock()
		e.fake.podLogLineDelay = 0
		e.fake.mu.Unlock()
	})

	started := time.Now()
	stream := e.env.request(http.MethodGet, e.logsPath(e.podName)+"&follow=true&tail=50", e.token, nil)
	elapsed := time.Since(started)
	expectStatus(t, stream, http.StatusOK, "slow follow")
	frames := parseLogFrames(t, string(stream.raw))
	if errFrame, ok := findFrame(frames, "error"); ok {
		t.Fatalf("slow follow must not be cut into an error frame: %v (raw %s)", errFrame.Data, truncateForLog(string(stream.raw)))
	}
	if got := len(frames) - 1; got != lines { // the last one is eof
		t.Fatalf("slow follow returned %d line frames, want %d", got, lines)
	}
	if _, ok := findFrame(frames, "eof"); !ok {
		t.Fatalf("slow follow must end with eof: %s", truncateForLog(string(stream.raw)))
	}
	if elapsed < 5500*time.Millisecond {
		t.Fatalf("stream finished in %v; it must outlive the 5s whole-request timeout", elapsed)
	}
}

// TestLogFollowIdleStaysOpenWithoutError: when the container temporarily has no new lines, the connection stays open,
// produces no error frame and no fake eof; eof only after the upstream truly ends.
func TestLogFollowIdleStaysOpenWithoutError(t *testing.T) {
	e := newLogTestEnv(t)
	e.fake.mu.Lock()
	e.fake.podLogs[e.namespace+"/"+e.podName] = ""
	e.fake.podLogIdleHold = 900 * time.Millisecond
	e.fake.mu.Unlock()
	t.Cleanup(func() {
		e.fake.mu.Lock()
		e.fake.podLogIdleHold = 0
		e.fake.mu.Unlock()
	})

	started := time.Now()
	response, closeStream := e.openFollowStream(t, "&follow=true&tail=5")
	defer closeStream()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("follow status = %d, want 200", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatalf("read idle follow: %v", err)
	}
	elapsed := time.Since(started)
	received := string(raw)
	if strings.Contains(received, "event: error") {
		t.Fatalf("idle follow must not produce an error frame: %s", received)
	}
	if strings.Contains(received, "event: line") {
		t.Fatalf("idle pod has no lines to emit: %s", received)
	}
	if !strings.Contains(received, "event: eof") {
		t.Fatalf("idle follow must close with eof after the upstream ends: %s", received)
	}
	if elapsed < 700*time.Millisecond {
		t.Fatalf("stream ended after %v; idle follow must stay open until the upstream ends", elapsed)
	}
}
