package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/tools"
)

type logRecord struct {
	Level string
	Msg   string
	Attrs map[string]any
	Raw   string
}

func newCaptureLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func parseLogRecords(t *testing.T, buf *bytes.Buffer) []logRecord {
	t.Helper()
	var records []logRecord
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			t.Fatalf("invalid json log line %q: %v", line, err)
		}
		rec := logRecord{
			Attrs: raw,
			Raw:   line,
		}
		if lvl, ok := raw["level"].(string); ok {
			rec.Level = lvl
		}
		if msg, ok := raw["msg"].(string); ok {
			rec.Msg = msg
		}
		records = append(records, rec)
	}
	return records
}

func detectionByTool(detections []tools.Detection, target tools.Tool) (tools.Detection, bool) {
	for _, det := range detections {
		if det.Tool == target {
			return det, true
		}
	}
	return tools.Detection{}, false
}

// TestToolCacheTransientFailureDebouncesAndRecoversFast verifies that a single transient probe
// failure preserves the last ready snapshot, retries only the degraded tool after the short retry
// interval, logs structured WARN events, and recovers without waiting for the 5-minute full refresh.
func TestToolCacheTransientFailureDebouncesAndRecoversFast(t *testing.T) {
	cases := []struct {
		name      string
		failMode  string
		wantField string
		wantValue string
	}{
		{
			name:      "transient_unauthenticated",
			failMode:  "unauthenticated",
			wantField: "new_authenticated",
			wantValue: "no",
		},
		{
			name:      "transient_version_probe_failed",
			failMode:  "version_timeout",
			wantField: "reason",
			wantValue: "version_probe_failed",
		},
		{
			name:      "transient_auth_unreadable",
			failMode:  "auth_unreadable",
			wantField: "auth_note",
			wantValue: "auth_status_unreadable",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
			agyFailMode := ""
			probeCounts := map[string]int{}

			detector := tools.New(nil, map[string]string{
				"antigravity": "1.0.0",
				"claude-code": "1.0.0",
			}, time.Second)
			detector.Only = []tools.Tool{tools.Antigravity, tools.ClaudeCode, tools.Codex}
			detector.LookPath = func(binary string) (string, error) {
				if binary == "codex" {
					return "", exec.ErrNotFound
				}
				return "/opt/fake/" + binary, nil
			}
			detector.Run = func(_ context.Context, binary string, args ...string) (string, error) {
				mu.Lock()
				mode := agyFailMode
				if len(args) > 0 && args[0] == "--version" {
					probeCounts[binary]++
				}
				mu.Unlock()

				switch binary {
				case "/opt/fake/agy":
					if len(args) > 0 && args[0] == "--version" {
						if mode == "version_timeout" {
							return "", context.DeadlineExceeded
						}
						return "agy 1.2.3\n", nil
					}
					if len(args) > 0 && args[0] == "models" {
						switch mode {
						case "unauthenticated":
							return "error: unauthenticated, please sign in\n", errors.New("exit 1")
						case "auth_unreadable":
							return "", context.DeadlineExceeded
						default:
							return "gemini-2.5-pro\tGemini 2.5 Pro\n", nil
						}
					}
					return "Usage: agy acp --help                                              \n", nil
				case "/opt/fake/claude":
					if len(args) > 0 && args[0] == "--version" {
						return "claude 2.1.0\n", nil
					}
					if len(args) >= 2 && args[0] == "auth" && args[1] == "status" {
						return `{"loggedIn":true}`, nil
					}
					return "Usage: claude --help --input-format stream-json --output-format --resume --model mcp\n", nil
				default:
					return "", exec.ErrNotFound
				}
			}

			var logs bytes.Buffer
			mgr := &Manager{
				Detector:             detector,
				Config:               testConfig(),
				Logger:               newCaptureLogger(&logs),
				ToolRefresh:          5 * time.Minute,
				ToolRetryRefresh:     20 * time.Second,
				ToolDegradeThreshold: 2,
				nowFunc: func() time.Time {
					mu.Lock()
					defer mu.Unlock()
					return now
				},
			}

			// Initial healthy probe: no WARN logs for healthy or steady not_installed tools.
			snap := mgr.detectionsSnapshot(context.Background())
			agy, ok := detectionByTool(snap, tools.Antigravity)
			if !ok || !agy.Installed || agy.Authenticated == nil || !*agy.Authenticated {
				t.Fatalf("initial antigravity should be ready: %+v", agy)
			}
			if recs := parseLogRecords(t, &logs); len(recs) != 0 {
				t.Fatalf("expected no WARN logs on healthy startup, got %+v", recs)
			}

			// Advance past 5m full refresh and inject a single transient failure for antigravity.
			mu.Lock()
			now = now.Add(5*time.Minute + time.Second)
			agyFailMode = tc.failMode
			mu.Unlock()

			snap = mgr.detectionsSnapshot(context.Background())
			agy, _ = detectionByTool(snap, tools.Antigravity)
			if !agy.Installed || agy.Reason != "" || agy.Authenticated == nil || !*agy.Authenticated {
				t.Fatalf("first transient failure must preserve ready snapshot during grace: %+v", agy)
			}

			recs := parseLogRecords(t, &logs)
			if len(recs) != 1 {
				t.Fatalf("expected 1 WARN log for pending degradation, got %d: %s", len(recs), logs.String())
			}
			if recs[0].Level != "WARN" || recs[0].Msg != "tool_probe_degraded_pending" {
				t.Fatalf("unexpected log record: %+v", recs[0])
			}
			if recs[0].Attrs["tool"] != "antigravity" || recs[0].Attrs["grace_preserved"] != true {
				t.Fatalf("unexpected pending log attrs: %+v", recs[0].Attrs)
			}
			if recs[0].Attrs["retry_in"] != "20s" {
				t.Fatalf("retry_in = %v, want 20s", recs[0].Attrs["retry_in"])
			}
			if recs[0].Attrs[tc.wantField] != tc.wantValue {
				t.Fatalf("attr %s = %v, want %q", tc.wantField, recs[0].Attrs[tc.wantField], tc.wantValue)
			}
			if _, ok := recs[0].Attrs["duration_ms"]; !ok {
				t.Fatalf("expected duration_ms in log attrs: %+v", recs[0].Attrs)
			}

			// Before the 20s retry interval elapses, no probe runs.
			mu.Lock()
			claudeCountBefore := probeCounts["/opt/fake/claude"]
			agyCountBefore := probeCounts["/opt/fake/agy"]
			now = now.Add(10 * time.Second)
			agyFailMode = ""
			mu.Unlock()

			mgr.detectionsSnapshot(context.Background())
			mu.Lock()
			if probeCounts["/opt/fake/agy"] != agyCountBefore {
				mu.Unlock()
				t.Fatalf("antigravity should not retry before ToolRetryRefresh")
			}
			// Advance to 20s: targeted retry runs ONLY for antigravity and recovers immediately.
			now = now.Add(10 * time.Second)
			mu.Unlock()

			snap = mgr.detectionsSnapshot(context.Background())
			agy, _ = detectionByTool(snap, tools.Antigravity)
			if !agy.Installed || agy.Reason != "" || agy.Authenticated == nil || !*agy.Authenticated {
				t.Fatalf("antigravity should remain ready after recovery: %+v", agy)
			}

			mu.Lock()
			claudeCountAfter := probeCounts["/opt/fake/claude"]
			agyCountAfter := probeCounts["/opt/fake/agy"]
			mu.Unlock()
			if agyCountAfter != agyCountBefore+1 {
				t.Fatalf("antigravity probe count = %d, want %d", agyCountAfter, agyCountBefore+1)
			}
			if claudeCountAfter != claudeCountBefore {
				t.Fatalf("healthy claude-code should not be re-probed during targeted retry (%d vs %d)", claudeCountAfter, claudeCountBefore)
			}

			recs = parseLogRecords(t, &logs)
			if len(recs) != 2 || recs[1].Level != "WARN" || recs[1].Msg != "tool_probe_state_changed" {
				t.Fatalf("expected recovery WARN log, got %+v", recs)
			}
			if recs[1].Attrs["new_authenticated"] != "yes" || recs[1].Attrs["grace_preserved"] != false {
				t.Fatalf("unexpected recovery attrs: %+v", recs[1].Attrs)
			}

			// After recovery, no further probes run until the normal 5-minute refresh window expires.
			mu.Lock()
			now = now.Add(2 * time.Minute)
			mu.Unlock()
			mgr.detectionsSnapshot(context.Background())
			mu.Lock()
			finalAgyCount := probeCounts["/opt/fake/agy"]
			mu.Unlock()
			if finalAgyCount != agyCountAfter {
				t.Fatalf("recovered tool should return to full refresh cadence, got %d probes", finalAgyCount)
			}
		})
	}
}

// TestToolCacheConfirmedLogoutAndRecoveryWithBackoff verifies that a real logout converges after
// consecutive failures, backs off retries up to ToolRefresh without log spam, and recovers quickly
// once logged back in.
func TestToolCacheConfirmedLogoutAndRecoveryWithBackoff(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	loggedIn := true
	probes := 0

	detector := tools.New(nil, map[string]string{"antigravity": "1.0.0"}, time.Second)
	detector.Only = []tools.Tool{tools.Antigravity}
	detector.LookPath = func(binary string) (string, error) { return "/opt/fake/" + binary, nil }
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		mu.Lock()
		ok := loggedIn
		if len(args) > 0 && args[0] == "--version" {
			probes++
		}
		mu.Unlock()
		if len(args) > 0 && args[0] == "--version" {
			return "agy 1.2.3\n", nil
		}
		if len(args) > 0 && args[0] == "models" {
			if ok {
				return "gemini-2.5-pro\tGemini 2.5 Pro\n", nil
			}
			return "not logged in\n", errors.New("exit 1")
		}
		return "Usage: agy acp --help                                              \n", nil
	}

	var logs bytes.Buffer
	mgr := &Manager{
		Detector:             detector,
		Config:               testConfig(),
		Logger:               newCaptureLogger(&logs),
		ToolRefresh:          5 * time.Minute,
		ToolRetryRefresh:     20 * time.Second,
		ToolDegradeThreshold: 2,
		nowFunc: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	}

	// Startup: ready.
	mgr.detectionsSnapshot(context.Background())

	// Logout occurs; full refresh triggers first failure (grace preserves ready).
	mu.Lock()
	loggedIn = false
	now = now.Add(5*time.Minute + time.Second)
	mu.Unlock()
	snap := mgr.detectionsSnapshot(context.Background())
	agy, _ := detectionByTool(snap, tools.Antigravity)
	if agy.Authenticated == nil || !*agy.Authenticated {
		t.Fatalf("first logout failure should stay in grace: %+v", agy)
	}

	// +20s: second consecutive failure confirms logout and publishes Authenticated=false.
	mu.Lock()
	now = now.Add(20 * time.Second)
	mu.Unlock()
	snap = mgr.detectionsSnapshot(context.Background())
	agy, _ = detectionByTool(snap, tools.Antigravity)
	if agy.Authenticated == nil || *agy.Authenticated {
		t.Fatalf("second consecutive failure must publish authenticated=false: %+v", agy)
	}

	recs := parseLogRecords(t, &logs)
	if len(recs) != 2 {
		t.Fatalf("expected 2 WARN logs (pending + confirmed), got %d", len(recs))
	}
	if recs[1].Msg != "tool_probe_state_changed" || recs[1].Attrs["old_authenticated"] != "yes" ||
		recs[1].Attrs["new_authenticated"] != "no" || recs[1].Attrs["grace_preserved"] != false {
		t.Fatalf("unexpected confirmed logout log: %+v", recs[1])
	}

	// Verify exponential backoff: +20s (attempt 1 -> next 40s), +39s no probe, +1s triggers attempt 2 (-> next 80s).
	mu.Lock()
	probesAtConfirm := probes
	now = now.Add(20 * time.Second)
	mu.Unlock()
	mgr.detectionsSnapshot(context.Background())
	mu.Lock()
	if probes != probesAtConfirm+1 {
		mu.Unlock()
		t.Fatalf("expected retry after 20s, probes = %d, want %d", probes, probesAtConfirm+1)
	}
	// Steady unauthenticated state must not spam WARN logs.
	logCountBeforeSteady := len(parseLogRecords(t, &logs))
	now = now.Add(39 * time.Second)
	mu.Unlock()
	mgr.detectionsSnapshot(context.Background())
	mu.Lock()
	if probes != probesAtConfirm+1 {
		mu.Unlock()
		t.Fatalf("should back off to 40s before next retry, probes = %d", probes)
	}
	// User logs back in; at +40s total, targeted retry immediately recovers.
	loggedIn = true
	now = now.Add(1 * time.Second)
	mu.Unlock()

	snap = mgr.detectionsSnapshot(context.Background())
	agy, _ = detectionByTool(snap, tools.Antigravity)
	if agy.Authenticated == nil || !*agy.Authenticated {
		t.Fatalf("expected fast recovery after re-login: %+v", agy)
	}
	if gotLogs := len(parseLogRecords(t, &logs)); gotLogs != logCountBeforeSteady+1 {
		t.Fatalf("expected 1 recovery WARN log without steady-state spam, got %d vs %d", gotLogs, logCountBeforeSteady)
	}
}

// TestToolCacheConfirmedUninstallStopsFastRetry verifies that uninstalling a previously ready tool
// converges to not_installed after consecutive failures and stops fast retries.
func TestToolCacheConfirmedUninstallStopsFastRetry(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	installed := true
	lookups := 0

	detector := tools.New(nil, map[string]string{"antigravity": "1.0.0"}, time.Second)
	detector.Only = []tools.Tool{tools.Antigravity}
	detector.LookPath = func(binary string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		lookups++
		if !installed {
			return "", exec.ErrNotFound
		}
		return "/opt/fake/" + binary, nil
	}
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "--version" {
			return "agy 1.2.3\n", nil
		}
		if len(args) > 0 && args[0] == "models" {
			return "gemini-2.5-pro\tGemini 2.5 Pro\n", nil
		}
		return "Usage: agy acp --help                                              \n", nil
	}

	var logs bytes.Buffer
	mgr := &Manager{
		Detector:             detector,
		Config:               testConfig(),
		Logger:               newCaptureLogger(&logs),
		ToolRefresh:          5 * time.Minute,
		ToolRetryRefresh:     20 * time.Second,
		ToolDegradeThreshold: 2,
		nowFunc: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	}

	mgr.detectionsSnapshot(context.Background())

	// Uninstall binary.
	mu.Lock()
	installed = false
	now = now.Add(5*time.Minute + time.Second)
	mu.Unlock()

	snap := mgr.detectionsSnapshot(context.Background())
	agy, _ := detectionByTool(snap, tools.Antigravity)
	if !agy.Installed {
		t.Fatalf("first not_installed probe should stay in grace: %+v", agy)
	}

	// Second failure confirms uninstall.
	mu.Lock()
	now = now.Add(20 * time.Second)
	mu.Unlock()
	snap = mgr.detectionsSnapshot(context.Background())
	agy, _ = detectionByTool(snap, tools.Antigravity)
	if agy.Installed || agy.Reason != "not_installed" {
		t.Fatalf("confirmed uninstall should publish not_installed: %+v", agy)
	}

	// No further fast retries should run before the 5-minute full refresh.
	mu.Lock()
	lookupsAfterConfirm := lookups
	now = now.Add(2 * time.Minute)
	mu.Unlock()
	mgr.detectionsSnapshot(context.Background())
	mu.Lock()
	if lookups != lookupsAfterConfirm {
		mu.Unlock()
		t.Fatalf("confirmed uninstall must stop fast retries, lookups grew %d -> %d", lookupsAfterConfirm, lookups)
	}
	mu.Unlock()
}

// TestToolCacheStartupFailureRetriesFast verifies that a transient failure on the very first probe
// still schedules a fast retry instead of locking the degraded state for 5 minutes.
func TestToolCacheStartupFailureRetriesFast(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	fail := true

	detector := tools.New(nil, map[string]string{"antigravity": "1.0.0"}, time.Second)
	detector.Only = []tools.Tool{tools.Antigravity}
	detector.LookPath = func(binary string) (string, error) { return "/opt/fake/" + binary, nil }
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		mu.Lock()
		failing := fail
		mu.Unlock()
		if len(args) > 0 && args[0] == "--version" {
			if failing {
				return "", context.DeadlineExceeded
			}
			return "agy 1.2.3\n", nil
		}
		if len(args) > 0 && args[0] == "models" {
			return "gemini-2.5-pro\tGemini 2.5 Pro\n", nil
		}
		return "Usage: agy acp --help                                              \n", nil
	}

	var logs bytes.Buffer
	mgr := &Manager{
		Detector:         detector,
		Config:           testConfig(),
		Logger:           newCaptureLogger(&logs),
		ToolRefresh:      5 * time.Minute,
		ToolRetryRefresh: 20 * time.Second,
		nowFunc: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	}

	snap := mgr.detectionsSnapshot(context.Background())
	agy, _ := detectionByTool(snap, tools.Antigravity)
	if agy.Reason != "version_probe_failed" {
		t.Fatalf("initial failure should be reported immediately: %+v", agy)
	}

	mu.Lock()
	fail = false
	now = now.Add(20 * time.Second)
	mu.Unlock()

	snap = mgr.detectionsSnapshot(context.Background())
	agy, _ = detectionByTool(snap, tools.Antigravity)
	if agy.Reason != "" || agy.Authenticated == nil || !*agy.Authenticated {
		t.Fatalf("startup failure should recover after 20s retry: %+v", agy)
	}
}

// TestToolCacheForcedProbeBypassesGrace verifies that an explicit control-plane tool probe publishes
// the fresh degraded state immediately without waiting for consecutive failures.
func TestToolCacheForcedProbeBypassesGrace(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	loggedIn := true

	detector := tools.New(nil, map[string]string{"antigravity": "1.0.0"}, time.Second)
	detector.Only = []tools.Tool{tools.Antigravity}
	detector.LookPath = func(binary string) (string, error) { return "/opt/fake/" + binary, nil }
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		mu.Lock()
		ok := loggedIn
		mu.Unlock()
		if len(args) > 0 && args[0] == "--version" {
			return "agy 1.2.3\n", nil
		}
		if len(args) > 0 && args[0] == "models" {
			if ok {
				return "gemini-2.5-pro\tGemini 2.5 Pro\n", nil
			}
			return "not logged in\n", errors.New("exit 1")
		}
		return "Usage: agy acp --help                                              \n", nil
	}

	mgr := &Manager{
		Detector:             detector,
		Config:               testConfig(),
		ToolRefresh:          5 * time.Minute,
		ToolRetryRefresh:     20 * time.Second,
		ToolDegradeThreshold: 2,
		nowFunc: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	}

	mgr.detectionsSnapshot(context.Background())

	mu.Lock()
	loggedIn = false
	mu.Unlock()
	mgr.markToolProbe("ws-a")
	if !mgr.consumeToolProbe(context.Background(), "ws-a") {
		t.Fatal("expected consumeToolProbe to serve pending probe")
	}
	snap := mgr.cachedDetections()
	agy, _ := detectionByTool(snap, tools.Antigravity)
	if agy.Authenticated == nil || *agy.Authenticated {
		t.Fatalf("explicit tool probe must bypass grace and publish authenticated=false: %+v", agy)
	}
}

// TestManagerToolRefreshTimeoutIsolation verifies that detectionsSnapshot does not starve
// downstream tools or BundledDetector under a single shared per-tool timeout.
func TestManagerToolRefreshTimeoutIsolation(t *testing.T) {
	slowTools := []tools.Tool{
		tools.ClaudeCode, tools.Codex, tools.Pi, tools.Gemini, tools.Qoder, tools.Cursor,
	}
	perToolTimeout := 100 * time.Millisecond

	detector := tools.New(nil, map[string]string{"antigravity": "1.0.0"}, perToolTimeout)
	detector.Only = append(append([]tools.Tool(nil), slowTools...), tools.Antigravity)
	detector.LookPath = func(binary string) (string, error) { return "/opt/fake/" + binary, nil }
	detector.Run = func(ctx context.Context, binary string, args ...string) (string, error) {
		if binary == "/opt/fake/agy" {
			select {
			case <-time.After(20 * time.Millisecond):
			case <-ctx.Done():
				return "", ctx.Err()
			}
			if len(args) > 0 && args[0] == "--version" {
				return "agy 1.2.3\n", nil
			}
			if len(args) > 0 && args[0] == "models" {
				return "gemini-2.5-pro\tGemini 2.5 Pro\n", nil
			}
			return "Usage: agy acp --help                                              \n", nil
		}
		<-ctx.Done()
		return "", ctx.Err()
	}

	bundled := tools.New(nil, nil, perToolTimeout)
	bundled.Only = []tools.Tool{tools.Pi}
	bundled.LookPath = func(binary string) (string, error) { return "/opt/bundled/" + binary, nil }
	bundled.Run = func(ctx context.Context, _ string, args ...string) (string, error) {
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if len(args) > 0 && args[0] == "--version" {
			return "pi 1.0.0\n", nil
		}
		if len(args) > 0 && args[0] == "--list-models" {
			return "provider model\nopenai gpt-5\n", nil
		}
		if len(args) > 0 && args[0] == "auth" {
			return `{"status":"ready"}`, nil
		}
		return "Usage: pi --mode rpc --resume --model mcp --skill                    \n", nil
	}

	cfg := config.Default()
	cfg.ToolTimeout = perToolTimeout
	mgr := &Manager{
		Detector:        detector,
		BundledDetector: bundled,
		Config:          cfg,
		ToolRefresh:     5 * time.Minute,
	}

	snap := mgr.detectionsSnapshot(context.Background())
	agy, ok := detectionByTool(snap, tools.Antigravity)
	if !ok || !agy.Installed || agy.Reason != "" || agy.Authenticated == nil || !*agy.Authenticated {
		t.Fatalf("antigravity must succeed despite slow peers exhausting per-tool timeout: %+v", agy)
	}
	bundledSnap := mgr.bundledSnapshot()
	if len(bundledSnap) != 1 || !bundledSnap[0].Installed || bundledSnap[0].Reason != "" {
		t.Fatalf("bundled detector must not be starved by machine detector: %+v", bundledSnap)
	}
}

// TestToolProbeLogsNeverLeakSensitiveOutput verifies that probe WARN logs emit only structured
// status metadata and never raw command output or credentials.
func TestToolProbeLogsNeverLeakSensitiveOutput(t *testing.T) {
	const secret = "sk-antigravity-super-secret-token-987654"
	detector := tools.New(nil, nil, time.Second)
	detector.Only = []tools.Tool{tools.Antigravity}
	detector.LookPath = func(binary string) (string, error) { return "/opt/fake/" + binary, nil }
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "--version" {
			return "agy 1.2.3\n", nil
		}
		return "Authorization: Bearer " + secret + " -> unauthenticated\n", errors.New("failed with " + secret)
	}

	var logs bytes.Buffer
	mgr := &Manager{
		Detector: detector,
		Config:   testConfig(),
		Logger:   newCaptureLogger(&logs),
	}
	mgr.detectionsSnapshot(context.Background())

	if logs.Len() == 0 {
		t.Fatal("expected WARN log for failed auth probe")
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatalf("probe log leaked sensitive output: %s", logs.String())
	}
}
