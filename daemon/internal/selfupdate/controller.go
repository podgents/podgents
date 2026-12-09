package selfupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

// Delivery reasons. Matches the enum in server/internal/machine:
// target_newer from control-plane auto-convergence, admin_push from explicit admin push.
const (
	ReasonTargetNewer = "target_newer"
	ReasonAdminPush   = "admin_push"
)

// Desired is the version requested by the control plane (converted from heartbeat ack).
type Desired struct {
	OperationID string
	// ArtifactVersion is the version the artifact declares (from the control-plane artifact reference).
	// A mismatch with Version means the reference is bad: do not download or quarantine, just fail and wait for a fix.
	ArtifactVersion string
	// Token is the machine credential for downloading the artifact (from the space registration that triggered the desire).
	Token   string
	Version string
	SHA256  string
	URL     string
	Size    int64
	Reason  string
	Force   bool
}

// Snapshot is the update phase this host reports. It only describes what is happening; success is determined by the control plane's observed version.
type Snapshot struct {
	Phase           string
	TargetVersion   string
	ErrorCode       string
	Attempts        int
	DeferredSeconds int
}

// Options configures the self-update controller.
type Options struct {
	DataDir string
	// StatePath is the version selector path; defaults to <data_dir>/bin/state.json.
	StatePath string
	// Policy is the local update policy (auto / notify / off).
	Policy config.Update
	// RunningVersion is the version compiled into this process.
	RunningVersion string
	// MachineToken is only used to authenticate artifact downloads; never written to logs or state files.
	MachineToken string
	// Gate is the drain gate; when nil, a standalone gate is created (for tests only).
	Gate *draingate.Gate
	// Logger defaults to slog.Default() when nil.
	Logger *slog.Logger
	// HTTP is used for downloads; when nil, a default client with timeout is used.
	HTTP *http.Client
	// Now lets tests fix the clock.
	Now func() time.Time
	// ProbeVersion lets tests replace binary version probing.
	ProbeVersion func(ctx context.Context, path string) (string, error)
	// OnActivate is called after the activation target is persisted: the caller should stop its loop and exit,
	// letting the service manager (systemd/launchd) start the launcher into the new version.
	OnActivate func()
	// DrainTimeout caps the wait for in-flight work; on timeout the update is deferred to the next cycle without interrupting work.
	DrainTimeout time.Duration
}

// Controller converges the local daemon version. The zero value is unusable; construct with New.
type Controller struct {
	opts Options

	mu       sync.Mutex
	ready    atomic.Bool
	snapshot Snapshot
	busy     bool
	// failedToken records a failed (operation, version, sha): when the control plane re-sends the same target
	// it is not downloaded/restarted again until the operator changes version or re-triggers the operation.
	failedToken string
	// activeToken is the target currently being processed; a change resets the defer timer.
	activeToken string
	deferSince  time.Time
	// downloadRetryDelay overrides the base retry backoff for artifact downloads (tests only).
	downloadRetryDelay time.Duration
}

// New constructs a controller.
func New(opts Options) *Controller {
	if opts.StatePath == "" {
		opts.StatePath = filepath.Join(opts.DataDir, "bin", "state.json")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = 2 * time.Minute
	}
	if opts.Gate == nil {
		opts.Gate = draingate.New()
	}
	controller := &Controller{opts: opts}
	controller.snapshot = Snapshot{Phase: PhaseIdle}
	return controller
}

// StatePath returns the version selector path.
func (c *Controller) StatePath() string { return c.opts.StatePath }

// Snapshot returns the phase to report.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshot
}

// Capabilities returns the update capabilities this host supports; empty when unmanaged (no selector),
// so the control plane shows "one-time migration required" instead of repeatedly pushing an update this host cannot run.
func (c *Controller) Capabilities() []string {
	if _, err := os.Stat(c.opts.StatePath); err != nil {
		return nil
	}
	return []string{CapabilityUpdateV1}
}

// Startup is called at process start, after the selector has chosen this binary. It:
//   - reports the rolled-back state after a previous failure (so the control plane stops re-sending the same target);
//   - if this run is a pending version, reports activating; Ready commits once ready.
func (c *Controller) Startup() {
	// First record that this version ran: rollback uses it to distinguish a bad artifact from an unprepared environment.
	_ = MarkStarted(c.opts.StatePath, c.opts.RunningVersion)
	state, err := LoadState(c.opts.StatePath)
	if err != nil {
		c.opts.Logger.Warn("update_state_load_failed", "error", err.Error())
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case state.RolledBack:
		c.snapshot = Snapshot{
			Phase:         PhaseRolledBack,
			TargetVersion: state.RolledBackVersion,
			ErrorCode:     state.RolledBackError,
		}
	case state.Pending != nil:
		c.snapshot = Snapshot{Phase: PhaseActivating, TargetVersion: state.Pending.Version}
	default:
		c.snapshot = Snapshot{Phase: PhaseIdle}
	}
}

// Ready is called after registration and control-plane heartbeat confirmation, committing this activation.
// Ready is called after registration and control-plane heartbeat confirmation, committing this activation.
//
// It is also the only ready signal for the macOS readiness watchdog: launchd has no systemd's
// TimeoutStartSec, so a new version stuck in startup (e.g. registration failure) must exit on its own.
func (c *Controller) Ready() {
	c.ready.Store(true)
	if err := MarkReady(c.opts.StatePath, c.opts.RunningVersion); err != nil {
		c.opts.Logger.Warn("update_state_ready_failed", "error", err.Error())
	}
	ClearStartedMarker(c.opts.StatePath, c.opts.RunningVersion)
	c.mu.Lock()
	if c.snapshot.Phase == PhaseActivating || c.snapshot.Phase == PhaseRolledBack {
		c.snapshot = Snapshot{Phase: PhaseIdle}
	}
	c.mu.Unlock()
}

// Offer receives a desired version from the control plane. It does not block the heartbeat; local policy decides whether and when to run.
//
// Policy order:
//   - auto: run both auto-convergence and admin pushes;
//   - notify: run only explicit admin pushes; auto-convergence reports "awaiting approval";
//   - off: run only forced admin pushes; everything else reports "disabled".
func (c *Controller) Offer(desired Desired) {
	if strings.TrimSpace(desired.Version) == "" {
		return
	}
	if desired.Version == c.opts.RunningVersion {
		c.mu.Lock()
		c.snapshot = Snapshot{Phase: PhaseIdle, TargetVersion: desired.Version}
		c.mu.Unlock()
		return
	}
	allowed, phase := c.allowed(desired)
	if !allowed {
		c.mu.Lock()
		// Do not overwrite an in-progress phase: a policy change must not claim an activation was blocked.
		if !c.busy {
			c.snapshot = Snapshot{Phase: phase, TargetVersion: desired.Version}
		}
		c.mu.Unlock()
		return
	}
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return
	}
	token := desiredToken(desired)
	if token != c.activeToken {
		// New target/operation: restart the defer timer; an old target's failure does not block a new one.
		c.activeToken = token
		c.deferSince = time.Time{}
	}
	if token == c.failedToken {
		// Same target already failed: keep the failed snapshot until the operator changes version or re-triggers.
		c.mu.Unlock()
		return
	}
	c.busy = true
	c.mu.Unlock()

	go c.apply(desired)
}

func desiredToken(desired Desired) string {
	if desired.OperationID != "" {
		return desired.OperationID + "\x00" + desired.Version + "\x00" + desired.SHA256
	}
	return "auto\x00" + desired.Version + "\x00" + desired.SHA256
}

// allowed reports whether local policy permits the update and the phase to report when blocked.
func (c *Controller) allowed(desired Desired) (bool, string) {
	switch strings.ToLower(strings.TrimSpace(c.opts.Policy.Mode)) {
	case config.UpdateModeAuto:
		return true, ""
	case "", config.UpdateModeNotify:
		if desired.Reason == ReasonAdminPush {
			return true, ""
		}
		return false, PhaseAwaiting
	case config.UpdateModeOff:
		if desired.Reason == ReasonAdminPush && desired.Force {
			return true, ""
		}
		return false, PhaseBlocked
	default:
		// Unknown policy is handled conservatively: never change the binary automatically.
		return false, PhaseBlocked
	}
}

// apply runs one update: drain → download and verify → prepare activation → let the service manager restart.
func (c *Controller) apply(desired Desired) {
	released := false
	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
		if !released {
			// Not restarting: ensure the gate resumes so a failed update never leaves the host idle forever.
			c.opts.Gate.Resume()
		}
	}()

	// Maintenance window: defer outside it so "upgrading" never means "may restart at any time".
	if !c.opts.Policy.WithinUpdateWindow(c.now()) {
		c.deferUpdate(desired, "outside_maintenance_window")
		return
	}
	c.opts.Gate.Pause()
	if !c.opts.Gate.WaitIdle(c.opts.DrainTimeout, 200*time.Millisecond) {
		c.opts.Logger.Info("update_deferred_busy", "target", desired.Version,
			"active", c.opts.Gate.Active())
		c.deferUpdate(desired, "busy")
		return
	}

	if desired.ArtifactVersion != "" && desired.ArtifactVersion != desired.Version {
		// Control-plane artifact reference mismatches the target version: not a bad artifact, so do not quarantine it.
		c.fail(desired, CodeTargetMismatch, fmt.Errorf(
			"desired version %s does not match artifact version %s", desired.Version, desired.ArtifactVersion))
		return
	}
	artifact := Artifact{
		Version: desired.Version, SHA256: desired.SHA256, URL: desired.URL,
		Size: desired.Size, Token: desired.Token,
	}
	binary, code, err := c.stage(context.Background(), artifact)
	if err != nil {
		c.fail(desired, code, err)
		return
	}

	c.setPhase(PhaseActivating, desired.Version, "")
	if err := PrepareActivation(c.opts.StatePath, desired.Version, binary, desired.SHA256); err != nil {
		c.fail(desired, classifyError(err, CodeActivateFailed), err)
		return
	}
	if err := c.writeTarget(desired.Version, binary, desired.SHA256); err != nil {
		// A privileged-executor version sync failure does not block the main daemon upgrade: the daemon reports
		// infra_version in the heartbeat, and the UI flags "privileged executor version behind".
		c.opts.Logger.Warn("update_target_write_failed", "error", err.Error())
	}
	c.collectGarbage(c.opts.Policy.KeepVersions)
	c.mu.Lock()
	c.deferSince = time.Time{}
	c.mu.Unlock()
	c.opts.Logger.Info("update_activated", "target", desired.Version,
		"reason", desired.Reason, "forced", desired.Force)

	released = true
	if c.opts.OnActivate != nil {
		c.opts.OnActivate()
	}
}

// deferUpdate records the defer reason and elapsed defer time; it is not reported as a failure.
//
// Deferral is bounded (update.max_defer): after the limit, stop retrying and report a terminal state until a new push,
// otherwise a constantly busy host would rerun "drain→give up" every 15s, churning logs and state.
func (c *Controller) deferUpdate(desired Desired, reason string) {
	c.mu.Lock()
	if c.deferSince.IsZero() {
		c.deferSince = c.now()
	}
	deferred := int(c.now().Sub(c.deferSince).Seconds())
	limit := int(c.opts.Policy.MaxDefer.Seconds())
	c.snapshot = Snapshot{
		Phase: PhaseDeferred, TargetVersion: desired.Version, DeferredSeconds: deferred,
	}
	expired := limit > 0 && deferred >= limit
	if expired {
		c.snapshot.ErrorCode = CodeDeferredTimeout
		c.failedToken = desiredToken(desired)
	}
	c.mu.Unlock()
	c.opts.Logger.Info("update_deferred", "target", desired.Version, "reason", reason,
		"deferred_seconds", deferred, "limit_seconds", limit, "expired", expired)
}

// fail records a failure and its reason; the same target is not retried automatically.
func (c *Controller) fail(desired Desired, code string, err error) {
	if code == "" {
		code = CodeActivateFailed
	}
	state, _ := LoadState(c.opts.StatePath)
	c.mu.Lock()
	c.failedToken = desiredToken(desired)
	c.deferSince = time.Time{}
	c.snapshot = Snapshot{Phase: PhaseFailed, TargetVersion: desired.Version, ErrorCode: code, Attempts: state.Attempts}
	c.mu.Unlock()
	c.opts.Logger.Error("update_failed", "target", desired.Version, "code", code,
		"error", err.Error(), "attempts", state.Attempts)
}

func (c *Controller) setPhase(phase, target, code string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snapshot = Snapshot{Phase: phase, TargetVersion: target, ErrorCode: code}
}

func (c *Controller) now() time.Time { return c.opts.Now() }

func (c *Controller) versionsDir() string {
	return filepath.Join(c.opts.DataDir, "bin", "versions")
}

func (c *Controller) tempDir() string {
	return filepath.Join(c.opts.DataDir, "bin", "tmp")
}

// targetFile is the "target version" file for the privileged executor: it is not on the heartbeat path,
// so passing it via file avoids inventing another control-plane protocol for the root executor.
func (c *Controller) targetFile() string {
	return filepath.Join(c.opts.DataDir, "bin", "target.json")
}

func (c *Controller) writeTarget(version, path, sha string) error {
	payload := map[string]any{"version": version, "path": path, "sha256": sha}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	temp := c.targetFile() + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, c.targetFile())
}

// TargetState is the target version read by the privileged executor.
type TargetState struct {
	Version string `json:"version"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
}

// ReadTarget reads the target version file; returns ok=false when absent.
func ReadTarget(dataDir string) (TargetState, bool) {
	path := filepath.Join(dataDir, "bin", "target.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return TargetState{}, false
	}
	var target TargetState
	if err := json.Unmarshal(data, &target); err != nil {
		return TargetState{}, false
	}
	if target.Version == "" || target.Path == "" {
		return TargetState{}, false
	}
	return target, true
}

// RunInfraWatcher makes the privileged executor follow the main daemon's target version.
//
// The root executor does not join the heartbeat and should not gain a control-plane protocol just to upgrade:
// the main daemon writes the target to target.json, and this polls and drains/restarts itself the same way.
func RunInfraWatcher(ctx context.Context, opts Options) error {
	if opts.StatePath == "" {
		opts.StatePath = filepath.Join(opts.DataDir, "bin", "state.infra.json")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Gate == nil {
		opts.Gate = draingate.New()
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if infraActivation(opts) {
			// The managed unit has Restart=always: after exit the launcher reads the same selector into the new version;
			// readiness is committed by the infra process (MarkReady + READY=1).
			os.Exit(0)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// ReadySignal reports whether readiness has been reached (used by the watchdog).
func (c *Controller) ReadySignal() bool { return c.ready.Load() }

// PendingVersion returns the target version to verify at startup; empty when there is no pending activation.
func (c *Controller) PendingVersion() string {
	state, err := LoadState(c.opts.StatePath)
	if err != nil || state.Pending == nil {
		return ""
	}
	return state.Pending.Version
}

// Describe returns a human-readable status line for `daemon status` (no tokens).
func (c *Controller) Describe() map[string]any {
	snapshot := c.Snapshot()
	_, err := os.Stat(c.opts.StatePath)
	state, _ := LoadState(c.opts.StatePath)
	result := map[string]any{
		"mode":           c.opts.Policy.Mode,
		"window":         c.opts.Policy.Window,
		"max_defer":      c.opts.Policy.MaxDefer.String(),
		"managed":        err == nil,
		"phase":          snapshot.Phase,
		"target_version": snapshot.TargetVersion,
		"error_code":     snapshot.ErrorCode,
		"deferred_secs":  snapshot.DeferredSeconds,
	}
	if err == nil {
		result["current"] = state.Current
		result["previous"] = state.Previous
		result["blocked"] = state.Blocked
		result["rolled_back"] = state.RolledBack
	}
	return result
}

// FormatPhase renders a phase as a short string for logs.
func FormatPhase(phase string) string {
	if phase == "" {
		return PhaseIdle
	}
	return phase
}

// infraActivation attempts one "align with main daemon version" for the privileged executor.
//
// Returns true when the selector is ready; the caller should exit so the service manager restarts into the new version.
// Every non-activated path must resume the drain gate: if it stays paused, the process lives but never
// picks up infrastructure steps again, which is harder to diagnose than the upgrade failure itself.
func infraActivation(opts Options) bool {
	if opts.Gate == nil {
		opts.Gate = draingate.New()
	}
	target, ok := ReadTarget(opts.DataDir)
	if !ok || target.Version == opts.RunningVersion || IsBlocked(opts.StatePath, target.SHA256) {
		return false
	}
	state, err := LoadState(opts.StatePath)
	if err != nil {
		opts.Logger.Warn("infra_update_state_unreadable", "error", err.Error())
		return false
	}
	if state.Pending != nil && state.Pending.Version == target.Version {
		// Already prepared, awaiting restart/readiness: do not prepare again, avoiding
		// "previous activation has not passed readiness" permanently blocking later upgrades.
		return false
	}

	opts.Gate.Pause()
	exiting := false
	defer func() {
		if !exiting {
			opts.Gate.Resume()
		}
	}()
	if !opts.Gate.WaitIdle(2*time.Minute, 500*time.Millisecond) {
		// In-flight steps not finished: check again next round without interrupting.
		return false
	}
	if err := PrepareActivation(opts.StatePath, target.Version, target.Path, target.SHA256); err != nil {
		opts.Logger.Warn("infra_update_prepare_failed", "error", err.Error())
		return false
	}
	opts.Logger.Info("infra_update_activated", "target", target.Version)
	exiting = true
	return true
}
