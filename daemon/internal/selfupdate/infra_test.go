package selfupdate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

func writeTargetFile(t *testing.T, dataDir string, target TargetState) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dataDir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "bin", "target.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A failed prepare must resume the gate so the root executor can claim infra steps again.
func TestInfraActivationResumesGateWhenPrepareFails(t *testing.T) {
	dir := t.TempDir()
	binary := writeFakeBinary(t, dir, "staged")
	statePath := filepath.Join(dir, "bin", "state.infra.json")
	// An existing pending activation (from another version) makes PrepareActivation fail with "previous activation has not passed readiness".
	if err := InitializeState(statePath, binary); err != nil {
		t.Fatal(err)
	}
	if err := PrepareActivation(statePath, "0.4.1", binary, "sha-old"); err != nil {
		t.Fatal(err)
	}
	writeTargetFile(t, dir, TargetState{Version: "0.4.3", Path: binary, SHA256: "sha-new"})

	gate := draingate.New()
	exiting := infraActivation(Options{
		DataDir: dir, StatePath: statePath, RunningVersion: "0.4.2",
		Gate: gate, Policy: config.Update{}, Logger: testLogger(),
	})
	if exiting {
		t.Fatal("prepare failure must not report activation")
	}
	if gate.Paused() {
		t.Fatal("gate must be resumed after a failed prepare")
	}
	if !gate.Enter() {
		t.Fatal("executor must be able to claim infra steps again")
	}
	gate.Exit()
}

// Do not prepare again or pause claiming when an activation is already pending and waiting for restart.
func TestInfraActivationSkipsWhenPendingMatches(t *testing.T) {
	dir := t.TempDir()
	binary := writeFakeBinary(t, dir, "staged")
	statePath := filepath.Join(dir, "bin", "state.infra.json")
	if err := InitializeState(statePath, binary); err != nil {
		t.Fatal(err)
	}
	if err := PrepareActivation(statePath, "0.4.3", binary, "sha-new"); err != nil {
		t.Fatal(err)
	}
	writeTargetFile(t, dir, TargetState{Version: "0.4.3", Path: binary, SHA256: "sha-new"})

	gate := draingate.New()
	if infraActivation(Options{
		DataDir: dir, StatePath: statePath, RunningVersion: "0.4.2",
		Gate: gate, Logger: testLogger(),
	}) {
		t.Fatal("already-pending activation must not be prepared twice")
	}
	if gate.Paused() {
		t.Fatal("gate must stay open while waiting for restart")
	}
}

func TestInfraActivationActivatesNewVersion(t *testing.T) {
	dir := t.TempDir()
	binary := writeFakeBinary(t, dir, "staged")
	statePath := filepath.Join(dir, "bin", "state.infra.json")
	if err := InitializeState(statePath, binary); err != nil {
		t.Fatal(err)
	}
	writeTargetFile(t, dir, TargetState{Version: "0.4.3", Path: binary, SHA256: "sha-new"})

	if !infraActivation(Options{
		DataDir: dir, StatePath: statePath, RunningVersion: "0.4.2",
		Gate: draingate.New(), Logger: testLogger(),
	}) {
		t.Fatal("expected activation signal")
	}
	state, err := LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if state.Pending == nil || state.Pending.Version != "0.4.3" {
		t.Fatalf("state not prepared: %+v", state)
	}
}

// Main unit and root executor share the quarantine list so neither can activate the same bad artifact after the other rolls back.
func TestBlockedArtifactsSharedBetweenSelectors(t *testing.T) {
	dir := t.TempDir()
	binary := writeFakeBinary(t, dir, "staged")
	mainState := filepath.Join(dir, "bin", "state.json")
	infraState := filepath.Join(dir, "bin", "state.infra.json")
	if err := InitializeState(mainState, binary); err != nil {
		t.Fatal(err)
	}
	if err := InitializeState(infraState, binary); err != nil {
		t.Fatal(err)
	}
	if err := Block(mainState, "sha-bad"); err != nil {
		t.Fatal(err)
	}
	if !IsBlocked(infraState, "sha-bad") {
		t.Fatal("privileged executor must see the shared quarantine list")
	}
}

// After deferral exceeds update.max_defer, stop retrying, report a terminal state, and wait for a new push.
func TestControllerStopsAfterMaxDefer(t *testing.T) {
	dir := t.TempDir()
	gate := draingate.New()
	if !gate.Enter() {
		t.Fatal("open gate must accept work")
	}
	gate.Pause() // Always busy: activation stays deferred

	now := time.Date(2026, 11, 6, 3, 0, 0, 0, time.UTC)
	controller := New(Options{
		DataDir:      dir,
		Policy:       config.Update{Mode: config.UpdateModeAuto, MaxDefer: time.Second},
		Gate:         gate,
		DrainTimeout: 10 * time.Millisecond,
		Now:          func() time.Time { return now },
	})
	desired := Desired{OperationID: "op-1", Version: "0.4.3", ArtifactVersion: "0.4.3", SHA256: "sha",
		URL: "http://example.invalid/a.tar.gz", Reason: ReasonAdminPush}

	controller.Offer(desired)
	waitPhase(t, controller, PhaseDeferred)
	if got := controller.Snapshot().ErrorCode; got != "" {
		t.Fatalf("first deferral must not be terminal, got %q", got)
	}

	now = now.Add(3 * time.Second)
	controller.Offer(desired)
	deadline := time.Now().Add(2 * time.Second)
	for controller.Snapshot().ErrorCode != CodeDeferredTimeout && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := controller.Snapshot().ErrorCode; got != CodeDeferredTimeout {
		t.Fatalf("max defer expiry error code = %q", got)
	}
	// The same target is not retried: re-offering keeps the terminal state instead of returning to idle/pending.
	controller.Offer(desired)
	if got := controller.Snapshot().Phase; got != PhaseDeferred {
		t.Fatalf("expired target must not retry, phase = %q", got)
	}
}

func waitPhase(t *testing.T, controller *Controller, phase string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if controller.Snapshot().Phase == phase {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected phase %s, got %+v", phase, controller.Snapshot())
}

// Environmental rollback does not quarantine the artifact: a binary that ran
// but failed readiness (registration, platform unreachable) must not be permanently quarantined.
func TestRollbackWithoutQuarantineWhenBinaryRan(t *testing.T) {
	dir := t.TempDir()
	oldBinary := writeFakeBinary(t, dir, "old")
	newBinary := writeFakeBinary(t, dir, "new")
	statePath := filepath.Join(dir, "state.json")
	if err := InitializeState(statePath, oldBinary); err != nil {
		t.Fatal(err)
	}
	if err := PrepareActivation(statePath, "0.4.3", newBinary, "sha-new"); err != nil {
		t.Fatal(err)
	}
	// The new version did run (it just never became ready).
	if err := MarkStarted(statePath, "0.4.3"); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 3; attempt++ {
		if _, _, err := Next(statePath); err != nil {
			t.Fatal(err)
		}
	}
	state, _ := LoadState(statePath)
	if !state.RolledBack {
		t.Fatalf("expected rollback: %+v", state)
	}
	if IsBlocked(statePath, "sha-new") {
		t.Fatal("a binary that ran must not be quarantined just because readiness failed")
	}
}

// A binary that crashes on startup (no MarkStarted) must still be quarantined by hash.
func TestRollbackQuarantinesBinaryThatNeverRan(t *testing.T) {
	dir := t.TempDir()
	oldBinary := writeFakeBinary(t, dir, "old")
	newBinary := writeFakeBinary(t, dir, "new")
	statePath := filepath.Join(dir, "state.json")
	if err := InitializeState(statePath, oldBinary); err != nil {
		t.Fatal(err)
	}
	if err := PrepareActivation(statePath, "0.4.3", newBinary, "sha-broken"); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 3; attempt++ {
		if _, _, err := Next(statePath); err != nil {
			t.Fatal(err)
		}
	}
	if !IsBlocked(statePath, "sha-broken") {
		t.Fatal("a binary that never ran must be quarantined")
	}
}
