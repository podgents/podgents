package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

func TestCompareVersionOnlyComparesSemver(t *testing.T) {
	cases := []struct {
		left, right string
		want        int
		ok          bool
	}{
		{"0.4.2", "0.4.3", -1, true},
		{"v0.4.3", "0.4.2", 1, true},
		{"1.0.0", "1.0.0", 0, true},
		{"dev", "1.0.0", 0, false},
		{"abc1234", "1.0.0", 0, false},
		{"0.1.2", "0.1.2.6", -1, true},
		{"0.1.2.6", "0.1.2", 1, true},
		{"0.1.2", "0.1.2.0", 0, true},
		{"0.1.2.5", "0.1.2.6", -1, true},
	}
	for _, item := range cases {
		got, ok := CompareVersion(item.left, item.right)
		if ok != item.ok || got != item.want {
			t.Fatalf("CompareVersion(%q,%q) = %d,%v want %d,%v", item.left, item.right, got, ok, item.want, item.ok)
		}
	}
}

func TestNextRollsBackAfterThreeFailedBoots(t *testing.T) {
	dir := t.TempDir()
	oldBinary := writeFakeBinary(t, dir, "old")
	newBinary := writeFakeBinary(t, dir, "new")
	statePath := filepath.Join(dir, "state.json")
	if err := InitializeState(statePath, oldBinary); err != nil {
		t.Fatalf("init state: %v", err)
	}
	if err := PrepareActivation(statePath, "0.4.3", newBinary, "sha-new"); err != nil {
		t.Fatalf("prepare: %v", err)
	}

	// Three failed readiness checks: attempts reaches 2, then the third call rolls back.
	for attempt := 1; attempt <= 2; attempt++ {
		state, selected, err := Next(statePath)
		if err != nil {
			t.Fatalf("next %d: %v", attempt, err)
		}
		if selected != newBinary || state.Attempts != attempt {
			t.Fatalf("attempt %d: selected=%s attempts=%d", attempt, selected, state.Attempts)
		}
	}
	state, selected, err := Next(statePath)
	if err != nil {
		t.Fatalf("next rollback: %v", err)
	}
	if selected != oldBinary {
		t.Fatalf("rollback selected %s, want %s", selected, oldBinary)
	}
	if !state.RolledBack || state.RolledBackVersion != "0.4.3" {
		t.Fatalf("state after rollback: %+v", state)
	}
	if len(state.Blocked) != 1 || state.Blocked[0] != "sha-new" {
		t.Fatalf("blocked artifacts = %v", state.Blocked)
	}
	if !IsBlocked(statePath, "sha-new") {
		t.Fatal("failed hash must stay quarantined")
	}
	if err := PrepareActivation(statePath, "0.4.3", newBinary, "sha-new"); err == nil {
		t.Fatal("quarantined artifact must not be activated again")
	}
}

func TestMarkReadyCommitsPending(t *testing.T) {
	dir := t.TempDir()
	oldBinary := writeFakeBinary(t, dir, "old")
	newBinary := writeFakeBinary(t, dir, "new")
	statePath := filepath.Join(dir, "state.json")
	if err := InitializeState(statePath, oldBinary); err != nil {
		t.Fatal(err)
	}
	if err := PrepareActivation(statePath, "0.4.3", newBinary, "sha"); err != nil {
		t.Fatal(err)
	}
	if err := MarkReady(statePath, "0.4.2"); err != nil {
		t.Fatal(err)
	}
	state, _ := LoadState(statePath)
	if state.Pending == nil {
		t.Fatal("late ready from the old process must not commit the activation")
	}
	if err := MarkReady(statePath, "0.4.3"); err != nil {
		t.Fatal(err)
	}
	state, _ = LoadState(statePath)
	if state.Pending != nil || state.Attempts != 0 {
		t.Fatalf("state after ready: %+v", state)
	}
}

func TestStageVerifiesChecksumAndProbe(t *testing.T) {
	binary := []byte("#!/bin/sh\necho podgents\n")
	archive := buildArchive(t, binary)
	sum := sha256.Sum256(archive)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer machine-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()

	dir := t.TempDir()
	controller := New(Options{
		DataDir: dir,
		Policy:  config.Update{Mode: config.UpdateModeAuto},
		ProbeVersion: func(ctx context.Context, path string) (string, error) {
			return "0.4.3", nil
		},
		MachineToken: "machine-token",
	})
	staged, code, err := controller.stage(context.Background(), Artifact{
		Version: "0.4.3", SHA256: hex.EncodeToString(sum[:]), URL: server.URL, Size: int64(len(archive)),
	})
	if err != nil || code != "" {
		t.Fatalf("stage failed: code=%s err=%v", code, err)
	}
	if info, err := os.Stat(staged); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("staged binary is not executable: %v", err)
	}

	// Re-staging the same artifact reuses it without downloading again.
	second, _, err := controller.stage(context.Background(), Artifact{
		Version: "0.4.3", SHA256: hex.EncodeToString(sum[:]), URL: server.URL, Size: int64(len(archive)),
	})
	if err != nil || second != staged {
		t.Fatalf("stage should reuse verified artifact: %s vs %s (%v)", second, staged, err)
	}

	// A wrong hash must fail with a stable error code.
	_, code, err = controller.stage(context.Background(), Artifact{
		Version: "0.4.4", SHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		URL: server.URL, Size: int64(len(archive)),
	})
	if err == nil || code != CodeChecksumMismatch {
		t.Fatalf("checksum mismatch: code=%s err=%v", code, err)
	}
}

func TestStageQuarantinesProbeMismatch(t *testing.T) {
	archive := buildArchive(t, []byte("not the target version"))
	sum := sha256.Sum256(archive)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer server.Close()

	dir := t.TempDir()
	controller := New(Options{
		DataDir: dir,
		Policy:  config.Update{Mode: config.UpdateModeAuto},
		ProbeVersion: func(ctx context.Context, path string) (string, error) {
			return "0.4.0", nil
		},
	})
	_, code, err := controller.stage(context.Background(), Artifact{
		Version: "0.4.3", SHA256: hex.EncodeToString(sum[:]), URL: server.URL, Size: int64(len(archive)),
	})
	if err == nil || code != CodeProbeMismatch {
		t.Fatalf("probe mismatch: code=%s err=%v", code, err)
	}
	if !IsBlocked(controller.StatePath(), hex.EncodeToString(sum[:])) {
		t.Fatal("probe mismatch must quarantine the artifact hash")
	}
}

func TestControllerHonorsLocalPolicy(t *testing.T) {
	cases := []struct {
		name        string
		mode        string
		reason      string
		force       bool
		wantPhase   string
		wantApplied bool
	}{
		{"auto applies admin push", config.UpdateModeAuto, ReasonAdminPush, false, "", true},
		{"auto applies convergence", config.UpdateModeAuto, ReasonTargetNewer, false, "", true},
		{"notify waits for explicit push", config.UpdateModeNotify, ReasonTargetNewer, false, PhaseAwaiting, false},
		{"notify applies admin push", config.UpdateModeNotify, ReasonAdminPush, false, "", true},
		{"off refuses convergence", config.UpdateModeOff, ReasonTargetNewer, false, PhaseBlocked, false},
		{"off refuses push without force", config.UpdateModeOff, ReasonAdminPush, false, PhaseBlocked, false},
		{"off applies forced push", config.UpdateModeOff, ReasonAdminPush, true, "", true},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			applied, snapshot := runController(t, item.mode, item.reason, item.force)
			if applied != item.wantApplied {
				t.Fatalf("applied=%v want %v (phase=%s)", applied, item.wantApplied, snapshot.Phase)
			}
			if !item.wantApplied && snapshot.Phase != item.wantPhase {
				t.Fatalf("phase=%s want %s", snapshot.Phase, item.wantPhase)
			}
		})
	}
}

func TestControllerDefersWhileBusy(t *testing.T) {
	dir := t.TempDir()
	gate := draingate.New()
	gate.Pause()
	if gate.Enter() {
		t.Fatal("paused gate must refuse new work")
	}
	applied := make(chan struct{}, 1)
	controller := New(Options{
		DataDir:      dir,
		Policy:       config.Update{Mode: config.UpdateModeAuto},
		Gate:         gate,
		DrainTimeout: 50 * time.Millisecond,
		OnActivate:   func() { applied <- struct{}{} },
	})
	controller.Offer(Desired{
		Version: "0.4.3", SHA256: "sha", URL: "http://example.invalid/podgents.tar.gz",
		Reason: ReasonAdminPush,
	})
	// Activation waits for in-flight work and defers after the drain timeout.
	gate.Resume()
	gate.Enter()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if controller.Snapshot().Phase == PhaseDeferred {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected deferred phase, got %+v", controller.Snapshot())
}

func runController(t *testing.T, mode, reason string, force bool) (bool, Snapshot) {
	t.Helper()
	archive := buildArchive(t, []byte("binary"))
	sum := sha256.Sum256(archive)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer server.Close()

	dir := t.TempDir()
	oldBinary := writeFakeBinary(t, dir, "old")
	statePath := filepath.Join(dir, "bin", "state.json")
	if err := InitializeState(statePath, oldBinary); err != nil {
		t.Fatalf("init state: %v", err)
	}
	applied := make(chan struct{}, 1)
	controller := New(Options{
		DataDir: dir,
		Policy:  config.Update{Mode: mode},
		Gate:    draingate.New(),
		ProbeVersion: func(ctx context.Context, path string) (string, error) {
			return "0.4.3", nil
		},
		OnActivate: func() { applied <- struct{}{} },
	})
	controller.Offer(Desired{
		OperationID: "op-1",
		Version:     "0.4.3",
		SHA256:      hex.EncodeToString(sum[:]),
		URL:         server.URL,
		Size:        int64(len(archive)),
		Reason:      reason,
		Force:       force,
	})
	select {
	case <-applied:
		state, err := LoadState(statePath)
		if err != nil {
			t.Fatalf("load state: %v", err)
		}
		if state.Pending == nil || state.Pending.Version != "0.4.3" {
			t.Fatalf("activation not prepared: %+v", state)
		}
		return true, Snapshot{}
	case <-time.After(1500 * time.Millisecond):
		return false, controller.Snapshot()
	}
}

func TestWritePolicyDocumentedExample(t *testing.T) {
	// The example config must parse and default to notify: self-hosted binaries are not swapped automatically.
	data, err := os.ReadFile(filepath.Join("..", "..", "configs", "daemon.example.yaml"))
	if err != nil {
		t.Skipf("example config missing: %v", err)
	}
	if !bytes.Contains(data, []byte("update:")) {
		t.Fatal("daemon.example.yaml must document the update section")
	}
	cfg, err := config.Load(writeTempConfig(t, data))
	if err != nil {
		t.Fatalf("load example config: %v", err)
	}
	if cfg.Update.Mode != config.UpdateModeNotify {
		t.Fatalf("example config mode = %q", cfg.Update.Mode)
	}
}

func writeTempConfig(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daemon.yaml")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeFakeBinary(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func buildArchive(t *testing.T, binary []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	if err := tarWriter.WriteHeader(&tar.Header{
		Name: "podgents", Mode: 0o755, Size: int64(len(binary)), Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestDescribeReportsManagedState(t *testing.T) {
	dir := t.TempDir()
	oldBinary := writeFakeBinary(t, dir, "old")
	statePath := filepath.Join(dir, "bin", "state.json")
	if err := InitializeState(statePath, oldBinary); err != nil {
		t.Fatal(err)
	}
	controller := New(Options{DataDir: dir, Policy: config.Update{Mode: config.UpdateModeNotify}})
	described := controller.Describe()
	if described["managed"] != true || described["mode"] != config.UpdateModeNotify {
		payload, _ := json.Marshal(described)
		t.Fatalf("describe = %s", payload)
	}
	if caps := controller.Capabilities(); len(caps) != 1 || caps[0] != CapabilityUpdateV1 {
		t.Fatalf("capabilities = %v", caps)
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestDownloadRetriesTransientErrorsAndResumesWithRange(t *testing.T) {
	binary := bytes.Repeat([]byte("podgents-binary-content-"), 256)
	archive := buildArchive(t, binary)
	sum := sha256.Sum256(archive)
	shaHex := hex.EncodeToString(sum[:])
	split := len(archive) / 2

	var attempts atomic.Int32
	var sawRange string
	var sawIfRange string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		switch n {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(archive[:split])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		default:
			sawRange = r.Header.Get("Range")
			sawIfRange = r.Header.Get("If-Range")
			w.Header().Set("ETag", `"`+shaHex+`"`)
			http.ServeContent(w, r, "podgents.tar.gz", time.Time{}, bytes.NewReader(archive))
		}
	}))
	defer server.Close()

	controller := New(Options{
		DataDir: dirTemp(t),
		Policy:  config.Update{Mode: config.UpdateModeAuto},
		Logger:  testLogger(),
		ProbeVersion: func(ctx context.Context, path string) (string, error) {
			return "0.4.3", nil
		},
	})
	controller.downloadRetryDelay = time.Millisecond

	staged, code, err := controller.stage(context.Background(), Artifact{
		Version: "0.4.3", SHA256: shaHex, URL: server.URL, Size: int64(len(archive)),
	})
	if err != nil || code != "" {
		t.Fatalf("stage with transient errors failed: code=%s err=%v", code, err)
	}
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("staged binary missing: %v", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("download attempts = %d, want 3", got)
	}
	wantRange := "bytes=" + strconv.Itoa(split) + "-"
	if sawRange != wantRange {
		t.Fatalf("Range header = %q, want %q", sawRange, wantRange)
	}
	if sawIfRange != `"`+shaHex+`"` {
		t.Fatalf("If-Range header = %q, want %q", sawIfRange, `"`+shaHex+`"`)
	}
}

func TestDownloadRetriesRestartCleanlyWithoutRangeSupport(t *testing.T) {
	archive := buildArchive(t, bytes.Repeat([]byte("abc"), 200))
	sum := sha256.Sum256(archive)
	shaHex := hex.EncodeToString(sum[:])

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(archive[:len(archive)/3])
			return
		}
		// Ignore Range and return a fresh 200 OK full body.
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(archive)
	}))
	defer server.Close()

	controller := New(Options{
		DataDir: dirTemp(t),
		Policy:  config.Update{Mode: config.UpdateModeAuto},
		Logger:  testLogger(),
		ProbeVersion: func(ctx context.Context, path string) (string, error) {
			return "0.4.3", nil
		},
	})
	controller.downloadRetryDelay = time.Millisecond

	if _, code, err := controller.stage(context.Background(), Artifact{
		Version: "0.4.3", SHA256: shaHex, URL: server.URL, Size: int64(len(archive)),
	}); err != nil || code != "" {
		t.Fatalf("stage without range support failed: code=%s err=%v", code, err)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("download attempts = %d, want 2", got)
	}
}

func TestDownloadDoesNotRetryClientErrors(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	controller := New(Options{
		DataDir: dirTemp(t),
		Policy:  config.Update{Mode: config.UpdateModeAuto},
		Logger:  testLogger(),
	})
	controller.downloadRetryDelay = time.Millisecond

	_, code, err := controller.stage(context.Background(), Artifact{
		Version: "0.4.3",
		SHA256:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		URL:     server.URL,
		Size:    100,
	})
	if err == nil || code != CodeDownloadFailed {
		t.Fatalf("401 must fail with download_failed: code=%s err=%v", code, err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("401 must not retry, got %d attempts", got)
	}
}

func dirTemp(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}
