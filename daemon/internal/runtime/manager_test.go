package runtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/ledger"
	"github.com/podgents/podgents/daemon/internal/registration"
	"github.com/podgents/podgents/daemon/internal/tools"
)

func testConfig() config.Config {
	cfg := config.Default()
	cfg.Heartbeat = 40 * time.Millisecond
	cfg.ToolTimeout = 2 * time.Second
	cfg.Capacity = 1
	return cfg
}

func TestHeartbeatsAreIsolatedPerRegistration(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"machine_id": "machine-a", "workspace_id": "ws-a", "state": "active",
			"heartbeat_interval_seconds": 0,
			"server_time":                time.Now().UTC(),
		})
	}))
	defer healthy.Close()

	revoked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code": "unauthorized", "retryable": false,
			"details": map[string]any{"reason": "machine_revoked"},
		}})
	}))
	defer revoked.Close()

	unreachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "unavailable", "retryable": true}})
	}))
	defer unreachable.Close()

	expired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code": "unauthorized", "retryable": false,
			"details": map[string]any{"reason": "machine_credential_expired"},
		}})
	}))
	defer expired.Close()

	dir := t.TempDir()
	store := registration.New(dir)
	for _, item := range []registration.Registration{
		{WorkspaceID: "ws-a", MachineID: "machine-a", ControlPlaneURL: healthy.URL, MachineToken: "token-a"},
		{WorkspaceID: "ws-b", MachineID: "machine-b", ControlPlaneURL: revoked.URL, MachineToken: "token-b"},
		{WorkspaceID: "ws-c", MachineID: "machine-c", ControlPlaneURL: unreachable.URL, MachineToken: "token-c"},
		{WorkspaceID: "ws-d", MachineID: "machine-d", ControlPlaneURL: expired.URL, MachineToken: "token-d"},
	} {
		if err := store.Upsert(item); err != nil {
			t.Fatal(err)
		}
	}

	manager := &Manager{
		Store:          store,
		Ledger:         ledger.New(dir),
		Config:         testConfig(),
		Version:        "0.1.0",
		Logger:         slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})),
		ReloadInterval: 20 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = manager.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		items, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done

	items, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("revoked/expired registrations should be removed locally, got %+v", items)
	}
	byWorkspace := map[string]registration.Registration{}
	for _, item := range items {
		byWorkspace[item.WorkspaceID] = item
	}
	if byWorkspace["ws-a"].State != "active" || byWorkspace["ws-a"].LastHeartbeatAt == nil {
		t.Fatalf("healthy registration should stay active: %+v", byWorkspace["ws-a"])
	}
	if byWorkspace["ws-c"].State != "unreachable" || byWorkspace["ws-c"].LastError == "" {
		t.Fatalf("unreachable registration should record error: %+v", byWorkspace["ws-c"])
	}

	entries, err := ledger.New(dir).Read(0)
	if err != nil {
		t.Fatal(err)
	}
	foundRevoked := false
	foundExpired := false
	for _, entry := range entries {
		if entry.Kind == ledger.KindRegistrationRevoked && entry.WorkspaceID == "ws-b" {
			foundRevoked = true
		}
		if entry.Kind == ledger.KindRegistrationRevoked && entry.WorkspaceID == "ws-d" {
			foundExpired = true
			if entry.Detail["reason"] != "machine_credential_expired" {
				t.Fatalf("expiry reason missing: %+v", entry)
			}
		}
	}
	if !foundRevoked || !foundExpired {
		t.Fatalf("revocation and expiry should be recorded in ledger: %+v", entries)
	}
}

func TestStaleRevocationCannotRemoveNewEnrollment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","details":{"reason":"machine_revoked"}}}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	m := &Manager{Store: registration.New(dir), Ledger: ledger.New(dir), Config: testConfig()}
	old := registration.Registration{WorkspaceID: "ws", ControlPlaneURL: srv.URL, MachineToken: "old"}
	current := old
	current.MachineToken = "new"
	if err := m.Store.Upsert(current); err != nil {
		t.Fatal(err)
	}
	// A late response must not stop a probe that will reload the new binding next tick.
	if err := m.claimAndReportSkills(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	if err := m.claimAndReportBotWatcher(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	got, ok, err := m.registration("ws")
	if err != nil || !ok || got.MachineToken != current.MachineToken {
		t.Fatalf("new enrollment lost: present=%v err=%v", ok, err)
	}
}

func TestProbesResumeAfterRevocationAndRapidReenrollment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		m := &Manager{Store: registration.New(dir)}
		cli := registration.New(dir)
		old := registration.Registration{WorkspaceID: "ws", MachineToken: "old"}
		if err := cli.Upsert(old); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var skills, watchers int
		poll := func(_ context.Context, item registration.Registration) error {
			skills++
			if skills == 1 {
				if removed, err := m.Store.RemoveIfCurrent(item); err != nil || !removed {
					t.Errorf("revoke: removed=%v err=%v", removed, err)
				}
				return ErrRevoked
			}
			if item.MachineToken != "new" {
				t.Error("probe used old binding")
			}
			return nil
		}
		go m.pollRegistration(ctx, "ws", SkillProbeInterval, "skill_probe_failed", poll)
		synctest.Wait()
		// The sibling also observes the missing registration. Neither probe
		// should require the parent heartbeat to restart it.
		go m.pollRegistration(ctx, "ws", BotWatcherInterval, "bot_watcher_probe_failed", func(_ context.Context, item registration.Registration) error {
			watchers++
			if item.MachineToken != "new" {
				t.Error("watcher used old binding")
			}
			return nil
		})
		synctest.Wait()
		if watchers != 0 || skills != 1 {
			t.Fatalf("polls while unregistered: skills=%d watchers=%d", skills, watchers)
		}
		if err := cli.Upsert(registration.Registration{WorkspaceID: "ws", MachineToken: "new"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(BotWatcherInterval)
		synctest.Wait()
		if skills < 2 || watchers != 1 {
			t.Fatalf("not all probes resumed: skills=%d watchers=%d", skills, watchers)
		}
	})
}

func TestConvertDetectionsPreservesUnknownAuthentication(t *testing.T) {
	loggedIn := true
	detections := []tools.Detection{{
		Tool: tools.ClaudeCode, Installed: true, Version: "2.1.270", Authenticated: &loggedIn,
		VersionSupported: &loggedIn,
		Capabilities:     []tools.Capability{{Name: tools.CapabilityAppendInput, Status: tools.StatusSupported, Note: "n"}},
	}}
	converted := convertDetections(detections)
	if len(converted) != 1 || converted[0].Authenticated == nil || !*converted[0].Authenticated {
		t.Fatalf("conversion lost authentication: %+v", converted)
	}
	if len(converted[0].Capabilities) != 1 || converted[0].Capabilities[0].Name != "append_input" {
		t.Fatalf("conversion lost capabilities: %+v", converted)
	}
}

func TestProbeReportOnlyCarriesContentForRequestedPaths(t *testing.T) {
	skills := []tools.RuntimeSkill{
		{Tool: tools.Pi, Name: "review", Path: "/skills/review", Hash: "h1", Content: "正文一"},
		{Tool: tools.Pi, Name: "deploy", Path: "/skills/deploy", Hash: "h2", Content: "正文二"},
	}
	// Plain probes carry metadata only; content would exceed request size limits.
	report := probeReport(skills, nil)
	if len(report) != 2 || report[0].Content != "" || report[1].Content != "" {
		t.Fatalf("plain probe must not carry content: %#v", report)
	}
	// Imports request content explicitly; only named paths include Content.
	withContent := probeReport(skills, []string{"/skills/deploy"})
	if withContent[0].Content != "" || withContent[1].Content != "正文二" {
		t.Fatalf("only requested paths carry content: %#v", withContent)
	}
}

func TestClaimAndReportSkillsOnlyScansWhenRequested(t *testing.T) {
	var reports []map[string]any
	requested := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/machines/skill-probe/claim":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"requested": requested})
			requested = false
		case "/api/v1/machines/skill-probe/report":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			reports = append(reports, body)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	scans := 0
	manager := &Manager{
		Config:  testConfig(),
		Version: "test",
		DiscoverSkills: func() []tools.RuntimeSkill {
			scans++
			return []tools.RuntimeSkill{{Tool: tools.Pi, Name: "review", Path: "/skills/review", Hash: "h1", Content: "正文"}}
		},
	}
	item := registration.Registration{WorkspaceID: "ws-a", MachineID: "m-a", ControlPlaneURL: server.URL, MachineToken: "token-a"}

	if err := manager.claimAndReportSkills(context.Background(), item); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if scans != 1 || len(reports) != 1 {
		t.Fatalf("requested probe must scan and report once: scans=%d reports=%d", scans, len(reports))
	}
	if err := manager.claimAndReportSkills(context.Background(), item); err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if scans != 1 || len(reports) != 1 {
		t.Fatalf("idle claim must not scan: scans=%d reports=%d", scans, len(reports))
	}
}

// TestBackoffNeverReturnsNonPositive checks backoff stays positive and bounded for any failure count.
func TestBackoffNeverReturnsNonPositive(t *testing.T) {
	for _, failures := range []int{-3, 0, 1, 2, 5, 63, 64, 1000, 1 << 20} {
		delay := backoff(30*time.Second, failures)
		if delay <= 0 {
			t.Fatalf("failures=%d: delay=%s must be positive", failures, delay)
		}
		if delay > maxBackoff {
			t.Fatalf("failures=%d: delay=%s exceeds maxBackoff=%s", failures, delay, maxBackoff)
		}
	}
	// Small failure counts still double the delay.
	first := backoff(30*time.Second, 1)
	second := backoff(30*time.Second, 2)
	if second <= first {
		t.Fatalf("backoff did not grow: %s then %s", first, second)
	}
}

// TestBackoffCapsAtMax checks that long outages stabilize at maxBackoff.
func TestBackoffCapsAtMax(t *testing.T) {
	delay := backoff(30*time.Second, 6)
	if delay != maxBackoff {
		t.Fatalf("delay = %s, want %s", delay, maxBackoff)
	}
	if got := backoff(30*time.Second, 200); got != maxBackoff {
		t.Fatalf("200 failures = %s, want %s", got, maxBackoff)
	}
}

// TestToolProbeReprobesImmediately covers the model picker refresh: when the control plane asks
// for a re-detection, the Daemon bypasses its local probe cache and reports the fresh result on the next beat.
func TestToolProbeReprobesImmediately(t *testing.T) {
	var mu sync.Mutex
	heartbeats := 0
	rpc := 0
	served := make(chan bool, 8)

	plane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skill probes share the control plane: only heartbeats answer a tool probe request.
		if !strings.HasSuffix(r.URL.Path, "/machines/heartbeat") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"requested":false}`))
			return
		}
		var body struct {
			ToolProbeServed bool `json:"tool_probe_served"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		heartbeats++
		first := heartbeats == 1
		mu.Unlock()
		select {
		case served <- body.ToolProbeServed:
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"machine_id": "machine-a", "workspace_id": "ws-a", "state": "active",
			"heartbeat_interval_seconds": 0,
			"server_time":                time.Now().UTC(),
			"tool_probe":                 first,
		})
	}))
	defer plane.Close()

	detector := &tools.Detector{
		Paths:       map[tools.Tool]string{tools.Pi: "/fake/pi"},
		Timeout:     time.Second,
		MinVersions: map[string]string{},
		LookPath: func(string) (string, error) {
			return "/fake/tool", nil
		},
		Run: func(_ context.Context, _ string, _ ...string) (string, error) {
			return "1.0.0", nil
		},
		// The Pi RPC catalog is read once per detection round, so it counts the rounds.
		RunRPC: func(_ context.Context, _ string, args, _, _ []string) (string, error) {
			if len(args) >= 2 && args[0] == "--mode" && args[1] == "rpc" {
				mu.Lock()
				rpc++
				mu.Unlock()
			}
			return `{"type":"response","command":"get_available_models","success":true,"data":{"models":[{"id":"gpt-5","provider":"pi","reasoning":true}]}}`, nil
		},
	}

	dir := t.TempDir()
	store := registration.New(dir)
	if err := store.Upsert(registration.Registration{
		WorkspaceID: "ws-a", MachineID: "machine-a", ControlPlaneURL: plane.URL, MachineToken: "token-a",
	}); err != nil {
		t.Fatal(err)
	}

	manager := &Manager{
		Store:          store,
		Ledger:         ledger.New(dir),
		Detector:       detector,
		Config:         testConfig(),
		Version:        "0.1.0",
		Logger:         slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})),
		ReloadInterval: 20 * time.Millisecond,
		// The probe cache never expires here: only a control-plane request may trigger a new detection.
		ToolRefresh: time.Hour,
	}
	if summary := manager.ProbeTools(context.Background()); len(summary) == 0 {
		t.Fatal("missing startup summary")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = manager.Run(ctx)
		close(done)
	}()

	deadline := time.After(3 * time.Second)
	sawServed := false
	for !sawServed {
		select {
		case value := <-served:
			if value {
				sawServed = true
			}
		case <-deadline:
			cancel()
			<-done
			t.Fatal("daemon never reported that it re-detected the tool catalog")
		}
	}
	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if rpc != 2 {
		t.Fatalf("expected one startup detection and one requested detection, got %d", rpc)
	}
}
