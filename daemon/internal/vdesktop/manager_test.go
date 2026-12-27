package vdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type fakeBackend struct {
	name            string
	probe           ProbeResult
	prepareHook     func(ctx context.Context, onProgress func(Progress)) error
	prepareSpecHook func(ctx context.Context, spec Spec, onProgress func(Progress)) error
	startErr        error
	mu              sync.Mutex
	running         bool
	starts          int
	stops           int
	resets          int
	lastSpec        Spec
	lastPrepareSpec Spec
	execs           [][]string
	lastMount       string
	lastCopyIn      [2]string
	lastCopyOut     [2]string
}

func (f *fakeBackend) Name() string { return f.name }

func (f *fakeBackend) Probe(_ context.Context) ProbeResult {
	p := f.probe
	p.Backend = f.name
	return p
}

func (f *fakeBackend) EnsurePrepared(ctx context.Context, spec Spec, onProgress func(Progress)) error {
	f.mu.Lock()
	f.lastPrepareSpec = spec
	f.mu.Unlock()
	if f.prepareSpecHook != nil {
		return f.prepareSpecHook(ctx, spec, onProgress)
	}
	if f.prepareHook != nil {
		return f.prepareHook(ctx, onProgress)
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "image", Percent: 50})
		onProgress(Progress{Phase: "ready", Percent: 100})
	}
	return nil
}

func (f *fakeBackend) Start(_ context.Context, spec Spec, workspaceMount string) (Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return Instance{}, f.startErr
	}
	f.starts++
	f.running = true
	f.lastSpec = spec
	f.lastMount = workspaceMount
	return Instance{
		Backend:        f.name,
		StreamPort:     18901,
		StreamToken:    "top-secret-stream-token",
		Display:        ":99",
		InstanceID:     "fake-1",
		ImageDigest:    "sha256:fake-" + spec.Image,
		WorkspaceMount: workspaceMount,
	}, nil
}

func (f *fakeBackend) Stop(_ context.Context, _ State) error {
	f.mu.Lock()
	f.stops++
	f.running = false
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) Reset(_ context.Context, _ State) error {
	f.mu.Lock()
	f.resets++
	f.running = false
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) IsRunning(_ context.Context, _ State) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

func (f *fakeBackend) Exec(_ context.Context, _ State, argv []string, _ ExecOptions) (ExecResult, error) {
	f.mu.Lock()
	f.execs = append(f.execs, append([]string(nil), argv...))
	f.mu.Unlock()
	return ExecResult{ExitCode: 0}, nil
}

func (f *fakeBackend) CopyIn(_ context.Context, _ State, hostPath, guestPath string) error {
	f.mu.Lock()
	f.lastCopyIn = [2]string{hostPath, guestPath}
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) CopyOut(_ context.Context, _ State, guestPath, hostPath string) error {
	f.mu.Lock()
	f.lastCopyOut = [2]string{guestPath, hostPath}
	f.mu.Unlock()
	return nil
}

func TestConfigNormalizeAndValidation(t *testing.T) {
	spec, err := Config{}.Normalize()
	if err != nil {
		t.Fatalf("empty normalize: %v", err)
	}
	if spec.Enabled || spec.PreferredBackend != "auto" || spec.Resolution != DefaultResolution || spec.IdleSleepMinutes != DefaultIdleSleepMinutes || !spec.MountWorkspace {
		t.Fatalf("unexpected defaults: %+v", spec)
	}

	falseVal := false
	zero := 0
	spec2, err := Config{Enabled: true, Backend: "docker", Resolution: "1920x1080", Profile: "plus", IdleSleepMinutes: &zero, MountWorkspace: &falseVal, Image: "custom/img:1"}.Normalize()
	if err != nil {
		t.Fatalf("explicit normalize: %v", err)
	}
	if spec2.MountWorkspace || spec2.IdleSleepMinutes != 0 || spec2.CPUs != 4 || spec2.MemoryMiB != 4096 {
		t.Fatalf("unexpected explicit spec: %+v", spec2)
	}

	for _, bad := range []Config{
		{Backend: "vmware"},
		{Resolution: "100x100"},
		{Profile: "mega"},
		{Image: "-badflag"},
	} {
		if _, err := bad.Normalize(); err == nil {
			t.Fatalf("expected error for invalid config %+v", bad)
		}
	}
}

func TestSelectBackendPlatformMatrix(t *testing.T) {
	// Linux prefers native Xvfb when installed.
	sel, _, reason := SelectBackend("linux", "amd64", "auto", map[string]ProbeResult{
		"xvfb":    {Supported: true, Available: true},
		"boxlite": {Supported: true, NeedsDownload: true},
		"docker":  {Supported: true, Available: true},
	})
	if sel != "xvfb" || reason != "" {
		t.Fatalf("linux auto = %q (%q), want xvfb", sel, reason)
	}

	// Apple Silicon macOS prefers downloadable BoxLite without requiring Docker.
	sel, _, reason = SelectBackend("darwin", "arm64", "auto", map[string]ProbeResult{
		"boxlite": {Supported: true, NeedsDownload: true},
		"docker":  {Supported: true, Available: false, MissingReason: "docker_required"},
	})
	if sel != "boxlite" || reason != "" {
		t.Fatalf("darwin/arm64 auto = %q (%q), want boxlite", sel, reason)
	}

	// Intel Mac without Docker reports docker_required.
	sel, _, reason = SelectBackend("darwin", "amd64", "auto", map[string]ProbeResult{
		"boxlite": {Supported: false},
		"docker":  {Supported: true, Available: false, MissingReason: "docker_required"},
	})
	if sel != "" || reason != "docker_required" {
		t.Fatalf("darwin/amd64 missing docker = %q (%q), want docker_required", sel, reason)
	}
}

func TestManagerLifecycleRedactionAndIdleSleep(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	fb := &fakeBackend{name: "docker", probe: ProbeResult{Supported: true, Available: true}}
	viewers := 0
	idleMins := 15

	mgr, err := NewManager(ManagerOptions{
		DataDir:        dataDir,
		WorkspaceMount: "/tmp/ws",
		GOOS:           "darwin",
		GOARCH:         "amd64",
		Config:         Config{Enabled: true, Backend: "docker", IdleSleepMinutes: &idleMins},
		Backends:       map[string]Backend{"docker": fb},
		ProbeHealth: func(_ context.Context, _ int) (StreamHealth, bool) {
			return StreamHealth{OK: true, Viewers: viewers}, true
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	// Exec auto-starts the sleeping virtual desktop.
	res, err := mgr.Exec(context.Background(), []string{"agent-desktop", "status"}, "/tmp/run-ws", ExecOptions{})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("Exec failed: %+v, err=%v", res, err)
	}
	if fb.starts != 1 || fb.lastMount != "/tmp/run-ws" {
		t.Fatalf("expected 1 start with /tmp/run-ws, got starts=%d mount=%q", fb.starts, fb.lastMount)
	}

	// Local state file must be 0600 and contain stream token; PublicStatus must NOT leak it.
	info, err := os.Stat(StatePath(dataDir))
	if err != nil {
		t.Fatalf("stat state.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode = %o, want 0600", info.Mode().Perm())
	}
	pub := mgr.PublicStatus(context.Background())
	pubJSON, _ := json.Marshal(pub)
	if strings.Contains(string(pubJSON), "top-secret-stream-token") || strings.Contains(string(pubJSON), "/tmp/run-ws") {
		t.Fatalf("PublicStatus leaked sensitive data: %s", string(pubJSON))
	}

	// Active viewer prevents idle sleep even past idle limit.
	viewers = 1
	now = now.Add(20 * time.Minute)
	if mgr.CheckIdleOnce(context.Background()) {
		t.Fatalf("should not sleep while a viewer is connected")
	}

	// After viewer leaves and idle timeout elapses, instance sleeps automatically.
	viewers = 0
	now = now.Add(16 * time.Minute)
	if !mgr.CheckIdleOnce(context.Background()) {
		t.Fatalf("expected idle sleep after timeout with zero viewers")
	}
	if st := mgr.Status(context.Background()); st.State != v1.VirtualDesktopStateSleeping || st.StreamToken != "" {
		t.Fatalf("unexpected state after sleep: %+v", st)
	}

	// Reset delegates to backend.
	if _, err := mgr.Reset(context.Background()); err != nil || fb.resets != 1 {
		t.Fatalf("Reset failed: err=%v resets=%d", err, fb.resets)
	}
}

func TestManagerCancelPrepare(t *testing.T) {
	started := make(chan struct{})
	fb := &fakeBackend{
		name:  "boxlite",
		probe: ProbeResult{Supported: true, NeedsDownload: true},
		prepareHook: func(ctx context.Context, onProgress func(Progress)) error {
			onProgress(Progress{Phase: "runtime", Percent: 25})
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	mgr, err := NewManager(ManagerOptions{
		DataDir:  t.TempDir(),
		GOOS:     "darwin",
		GOARCH:   "arm64",
		Config:   Config{Enabled: true, Backend: "boxlite"},
		Backends: map[string]Backend{"boxlite": fb},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := mgr.Prepare(context.Background(), nil)
		errCh <- err
	}()
	<-started
	if !mgr.CancelPrepare() {
		t.Fatalf("expected CancelPrepare to cancel active prepare")
	}
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if st := mgr.Status(context.Background()); st.State != v1.VirtualDesktopStateSleeping || st.Progress != 0 {
		t.Fatalf("expected clean sleeping state after cancel, got %+v", st)
	}
}

func TestManagerSyncsRuntimeConfigAndSubprocessState(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	fb := &fakeBackend{name: "docker", probe: ProbeResult{Supported: true, Available: true}}

	var cfgMu sync.Mutex
	liveCfg := Config{Enabled: false}

	mgr, err := NewManager(ManagerOptions{
		DataDir:        dataDir,
		WorkspaceMount: "/tmp/ws",
		GOOS:           "darwin",
		GOARCH:         "amd64",
		Config:         liveCfg,
		ConfigLoader: func() (Config, bool) {
			cfgMu.Lock()
			defer cfgMu.Unlock()
			return liveCfg, true
		},
		Backends: map[string]Backend{"docker": fb},
		ProbeHealth: func(_ context.Context, _ int) (StreamHealth, bool) {
			return StreamHealth{OK: true, Viewers: 0}, true
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	// Simulate another `vdesktop` subprocess enabling and starting the desktop after daemon boot.
	idleMins := 10
	cfgMu.Lock()
	liveCfg = Config{Enabled: true, Backend: "docker", IdleSleepMinutes: &idleMins}
	cfgMu.Unlock()

	startedAt := now.Add(1 * time.Minute)
	fb.mu.Lock()
	fb.running = true
	fb.mu.Unlock()
	if err := WriteState(dataDir, State{
		Enabled:        true,
		State:          v1.VirtualDesktopStateRunning,
		Backend:        "docker",
		StreamPort:     18901,
		StreamToken:    "sub-token",
		InstanceID:     "sub-1",
		StartedAt:      &startedAt,
		LastActivityAt: &startedAt,
		UpdatedAt:      startedAt,
	}); err != nil {
		t.Fatalf("WriteState: %v", err)
	}

	// Idle loop sleeps the subprocess-started instance without requiring a prior Status call.
	now = startedAt.Add(11 * time.Minute)
	if !mgr.CheckIdleOnce(context.Background()) {
		t.Fatalf("expected CheckIdleOnce to sleep subprocess-started instance")
	}
	fb.mu.Lock()
	stopsAfterIdle := fb.stops
	fb.mu.Unlock()
	if stopsAfterIdle != 1 {
		t.Fatalf("expected 1 backend stop after idle sleep, got %d", stopsAfterIdle)
	}

	// Simulate another subprocess restart and verify shutdown Stop delegates to the persisted backend.
	restartedAt := now.Add(2 * time.Minute)
	fb.mu.Lock()
	fb.running = true
	fb.mu.Unlock()
	if err := WriteState(dataDir, State{
		Enabled:        true,
		State:          v1.VirtualDesktopStateRunning,
		Backend:        "docker",
		StreamPort:     18902,
		StreamToken:    "sub-token-2",
		InstanceID:     "sub-2",
		StartedAt:      &restartedAt,
		LastActivityAt: &restartedAt,
		UpdatedAt:      restartedAt,
	}); err != nil {
		t.Fatalf("WriteState restart: %v", err)
	}
	now = restartedAt.Add(time.Minute)
	st, err := mgr.Stop(context.Background())
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	fb.mu.Lock()
	stopsAfterShutdown := fb.stops
	fb.mu.Unlock()
	if stopsAfterShutdown != 2 || st.State != v1.VirtualDesktopStateSleeping {
		t.Fatalf("expected second backend stop into sleeping state, got stops=%d state=%q", stopsAfterShutdown, st.State)
	}
}

func TestWriteStateConcurrent(t *testing.T) {
	dataDir := t.TempDir()
	const workers = 16
	const writesPerWorker = 15

	var wg sync.WaitGroup
	errCh := make(chan error, workers*writesPerWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < writesPerWorker; i++ {
				if err := WriteState(dataDir, State{
					Enabled:    true,
					State:      v1.VirtualDesktopStateRunning,
					Backend:    "docker",
					StreamPort: 18000 + id,
				}); err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent WriteState failed: %v", err)
	}
	st, ok := ReadState(dataDir)
	if !ok || st.Backend != "docker" {
		t.Fatalf("expected valid persisted state after concurrent writes, got ok=%v st=%+v", ok, st)
	}
	entries, err := os.ReadDir(RootDir(dataDir))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("leftover temp file after WriteState: %s", entry.Name())
		}
	}
}

func TestDockerBackendEnsurePreparedCapturesStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake docker binary requires POSIX sh")
	}
	binDir := t.TempDir()
	fakeDocker := filepath.Join(binDir, "docker")
	script := `#!/bin/sh
if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
  exit 1
fi
if [ "$1" = "pull" ]; then
  echo "abcdef123456: Pulling fs layer"
  echo "abcdef123456: Pull complete"
  echo "Error response from daemon:" >&2
  echo "manifest unknown" >&2
  exit 1
fi
exit 0
`
	if err := os.WriteFile(fakeDocker, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	backend := &DockerBackend{
		DataDir:  t.TempDir(),
		LookPath: func(string) (string, error) { return fakeDocker, nil },
	}
	spec, err := (Config{Enabled: true, Backend: "docker", Image: "example.com/vdesktop:missing"}).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	var sawProgress bool
	pullErr := backend.EnsurePrepared(context.Background(), spec, func(p Progress) {
		if p.Phase == "image" && p.Percent >= 15 {
			sawProgress = true
		}
	})
	if pullErr == nil {
		t.Fatal("expected docker pull error")
	}
	if !strings.Contains(pullErr.Error(), "manifest unknown") {
		t.Fatalf("expected stderr detail in error, got %v", pullErr)
	}
	if !sawProgress {
		t.Fatal("expected layer progress callback before failure")
	}
}

func TestDockerBackendEnsurePreparedForcePullBypassesInspectCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake docker binary requires POSIX sh")
	}
	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "docker.log")
	fakeDocker := filepath.Join(binDir, "docker")
	script := `#!/bin/sh
echo "$@" >> "` + logFile + `"
if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
  exit 0
fi
if [ "$1" = "pull" ]; then
  echo "abcdef123456: Pull complete"
  exit 0
fi
exit 0
`
	if err := os.WriteFile(fakeDocker, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	backend := &DockerBackend{
		DataDir:  t.TempDir(),
		LookPath: func(string) (string, error) { return fakeDocker, nil },
	}
	spec, err := (Config{Enabled: true, Backend: "docker", Image: "ghcr.io/podgents/podgents-vdesktop:0.1.0"}).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	// Normal prepare hits local image inspect cache and skips pull.
	if err := backend.EnsurePrepared(context.Background(), spec, nil); err != nil {
		t.Fatalf("cached prepare failed: %v", err)
	}
	raw, _ := os.ReadFile(logFile)
	if strings.Contains(string(raw), "pull ") {
		t.Fatalf("expected cached prepare to skip pull, log=%q", string(raw))
	}

	// ForcePull bypasses local image inspect cache and invokes docker pull.
	spec.ForcePull = true
	if err := backend.EnsurePrepared(context.Background(), spec, nil); err != nil {
		t.Fatalf("force pull failed: %v", err)
	}
	raw, _ = os.ReadFile(logFile)
	if !strings.Contains(string(raw), "pull ghcr.io/podgents/podgents-vdesktop:0.1.0") {
		t.Fatalf("expected ForcePull to run docker pull, log=%q", string(raw))
	}
}

func TestManagerImageUpgradeAndSafePullFailure(t *testing.T) {
	dataDir := t.TempDir()
	fb := &fakeBackend{name: "docker", probe: ProbeResult{Supported: true, Available: true}}
	mgr, err := NewManager(ManagerOptions{
		DataDir:  dataDir,
		GOOS:     "darwin",
		GOARCH:   "amd64",
		Config:   Config{Enabled: true, Backend: "docker", Image: "ghcr.io/podgents/podgents-vdesktop:0.1.0"},
		Backends: map[string]Backend{"docker": fb},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	st, err := mgr.Start(context.Background(), "", nil)
	if err != nil || st.RunningImage != "ghcr.io/podgents/podgents-vdesktop:0.1.0" || fb.starts != 1 {
		t.Fatalf("initial start failed: st=%+v err=%v starts=%d", st, err, fb.starts)
	}

	// Changing configured image triggers a fresh pull before stop; a failed pull preserves the live desktop.
	if err := mgr.ReloadConfig(Config{Enabled: true, Backend: "docker", Image: "ghcr.io/podgents/podgents-vdesktop:9.9.9"}); err != nil {
		t.Fatal(err)
	}
	fb.prepareSpecHook = func(_ context.Context, spec Spec, _ func(Progress)) error {
		if spec.Image == "ghcr.io/podgents/podgents-vdesktop:9.9.9" {
			return errors.New("manifest unknown")
		}
		return nil
	}
	stFail, err := mgr.RestartWithOptions(context.Background(), "", PrepareOptions{ForcePull: true}, nil)
	if err == nil {
		t.Fatal("expected restart failure on bad image")
	}
	if stFail.State != v1.VirtualDesktopStateRunning || stFail.RunningImage != "ghcr.io/podgents/podgents-vdesktop:0.1.0" || fb.stops != 0 {
		t.Fatalf("failed upgrade pull must not stop live desktop: st=%+v stops=%d", stFail, fb.stops)
	}

	// Switching to a valid image pulls with ForcePull, recreates without wiping volume, and updates RunningImage.
	if err := mgr.ReloadConfig(Config{Enabled: true, Backend: "docker", Image: "ghcr.io/podgents/podgents-vdesktop:0.2.0"}); err != nil {
		t.Fatal(err)
	}
	stUp, err := mgr.RestartWithOptions(context.Background(), "", PrepareOptions{ForcePull: true}, nil)
	if err != nil {
		t.Fatalf("upgrade restart failed: %v", err)
	}
	if stUp.State != v1.VirtualDesktopStateRunning || stUp.RunningImage != "ghcr.io/podgents/podgents-vdesktop:0.2.0" || fb.starts != 2 || fb.resets != 0 {
		t.Fatalf("unexpected upgraded state: st=%+v starts=%d resets=%d", stUp, fb.starts, fb.resets)
	}
}

func TestManagerConcurrentPrepareSharesSingleFlightWithoutCancelingFirst(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var prepareCalls int
	var mu sync.Mutex

	fb := &fakeBackend{
		name:  "boxlite",
		probe: ProbeResult{Supported: true, NeedsDownload: true},
		prepareHook: func(ctx context.Context, onProgress func(Progress)) error {
			mu.Lock()
			prepareCalls++
			call := prepareCalls
			mu.Unlock()
			if call == 1 {
				onProgress(Progress{Phase: "runtime", Percent: 20})
				close(entered)
				select {
				case <-release:
					onProgress(Progress{Phase: "ready", Percent: 100})
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		},
	}

	mgr, err := NewManager(ManagerOptions{
		DataDir:  t.TempDir(),
		GOOS:     "darwin",
		GOARCH:   "arm64",
		Config:   Config{Enabled: true, Backend: "boxlite"},
		Backends: map[string]Backend{"boxlite": fb},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	type result struct {
		st  State
		err error
	}
	res1 := make(chan result, 1)
	res2 := make(chan result, 1)
	var prog2 []int
	var progMu sync.Mutex

	go func() {
		st, err := mgr.Prepare(context.Background(), nil)
		res1 <- result{st, err}
	}()
	<-entered

	go func() {
		st, err := mgr.Prepare(context.Background(), func(p Progress) {
			progMu.Lock()
			prog2 = append(prog2, p.Percent)
			progMu.Unlock()
		})
		res2 <- result{st, err}
	}()

	// Give the second caller time to join the in-flight prepare; it must not cancel the first.
	time.Sleep(40 * time.Millisecond)
	close(release)

	r1 := <-res1
	r2 := <-res2
	if r1.err != nil || r2.err != nil {
		t.Fatalf("concurrent Prepare failed: err1=%v err2=%v", r1.err, r2.err)
	}
	mu.Lock()
	calls := prepareCalls
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("EnsurePrepared called %d times, want 1", calls)
	}
	progMu.Lock()
	sawReady := len(prog2) > 0 && prog2[len(prog2)-1] == 100
	progMu.Unlock()
	if !sawReady {
		t.Fatalf("second waiter missed shared progress updates: %v", prog2)
	}
}

func TestManagerConcurrentStartSerializesWithoutCancelingPrepare(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var prepareCalls int
	var mu sync.Mutex

	fb := &fakeBackend{
		name:  "docker",
		probe: ProbeResult{Supported: true, Available: true},
		prepareHook: func(ctx context.Context, onProgress func(Progress)) error {
			mu.Lock()
			prepareCalls++
			mu.Unlock()
			close(entered)
			select {
			case <-release:
				if onProgress != nil {
					onProgress(Progress{Phase: "ready", Percent: 100})
				}
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}

	mgr, err := NewManager(ManagerOptions{
		DataDir:  t.TempDir(),
		GOOS:     "darwin",
		GOARCH:   "amd64",
		Config:   Config{Enabled: true, Backend: "docker"},
		Backends: map[string]Backend{"docker": fb},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	type result struct {
		st  State
		err error
	}
	res1 := make(chan result, 1)
	res2 := make(chan result, 1)

	go func() {
		st, err := mgr.Start(context.Background(), "", nil)
		res1 <- result{st, err}
	}()
	<-entered

	go func() {
		st, err := mgr.Start(context.Background(), "", nil)
		res2 <- result{st, err}
	}()

	// Second Start waits for the first rather than canceling its prepare.
	time.Sleep(40 * time.Millisecond)
	close(release)

	r1 := <-res1
	r2 := <-res2
	if r1.err != nil || r2.err != nil {
		t.Fatalf("concurrent Start failed: err1=%v err2=%v", r1.err, r2.err)
	}
	if r1.st.State != v1.VirtualDesktopStateRunning || r2.st.State != v1.VirtualDesktopStateRunning {
		t.Fatalf("expected running state for both callers: st1=%+v st2=%+v", r1.st, r2.st)
	}
	mu.Lock()
	calls := prepareCalls
	mu.Unlock()
	fb.mu.Lock()
	starts := fb.starts
	fb.mu.Unlock()
	if calls != 1 || starts != 1 {
		t.Fatalf("expected single prepare and single start, got prepareCalls=%d starts=%d", calls, starts)
	}
}

func TestManagerPrepareUnregistersCanceledWaiterAndBlocksJoiningCancelingFlight(t *testing.T) {
	// 1. A departing waiter's progress callback must not fire after its context is canceled.
	entered := make(chan struct{})
	emitNext := make(chan struct{})
	fb := &fakeBackend{
		name:  "boxlite",
		probe: ProbeResult{Supported: true, NeedsDownload: true},
		prepareHook: func(ctx context.Context, onProgress func(Progress)) error {
			onProgress(Progress{Phase: "runtime", Percent: 10})
			close(entered)
			select {
			case <-emitNext:
				onProgress(Progress{Phase: "image", Percent: 80})
				onProgress(Progress{Phase: "ready", Percent: 100})
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	mgr, err := NewManager(ManagerOptions{
		DataDir:  t.TempDir(),
		GOOS:     "darwin",
		GOARCH:   "arm64",
		Config:   Config{Enabled: true, Backend: "boxlite"},
		Backends: map[string]Backend{"boxlite": fb},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	err1 := make(chan error, 1)
	go func() {
		_, e := mgr.Prepare(context.Background(), nil)
		err1 <- e
	}()
	<-entered

	ctx2, cancel2 := context.WithCancel(context.Background())
	var afterCancelCalls int
	var canceled atomic.Bool
	var cbMu sync.Mutex
	err2 := make(chan error, 1)
	go func() {
		_, e := mgr.Prepare(ctx2, func(Progress) {
			if canceled.Load() {
				cbMu.Lock()
				afterCancelCalls++
				cbMu.Unlock()
			}
		})
		err2 <- e
	}()
	time.Sleep(30 * time.Millisecond)
	canceled.Store(true)
	cancel2()
	if got := <-err2; !errors.Is(got, context.Canceled) {
		t.Fatalf("waiter2 err = %v, want context.Canceled", got)
	}
	close(emitNext)
	if got := <-err1; got != nil {
		t.Fatalf("waiter1 err = %v, want nil", got)
	}
	cbMu.Lock()
	leaked := afterCancelCalls
	cbMu.Unlock()
	if leaked != 0 {
		t.Fatalf("canceled waiter callback invoked %d times after return", leaked)
	}

	// 2. When the sole waiter cancels, an immediate retry must not join the canceling flight.
	firstEntered := make(chan struct{})
	firstUnwind := make(chan struct{})
	var calls int
	var callMu sync.Mutex
	fb2 := &fakeBackend{
		name:  "boxlite",
		probe: ProbeResult{Supported: true, NeedsDownload: true},
		prepareHook: func(ctx context.Context, onProgress func(Progress)) error {
			callMu.Lock()
			calls++
			call := calls
			callMu.Unlock()
			if call == 1 {
				close(firstEntered)
				<-ctx.Done()
				<-firstUnwind
				return ctx.Err()
			}
			onProgress(Progress{Phase: "ready", Percent: 100})
			return nil
		},
	}
	mgr2, err := NewManager(ManagerOptions{
		DataDir:  t.TempDir(),
		GOOS:     "darwin",
		GOARCH:   "arm64",
		Config:   Config{Enabled: true, Backend: "boxlite"},
		Backends: map[string]Backend{"boxlite": fb2},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	ctxFirst, cancelFirst := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, e := mgr2.Prepare(ctxFirst, nil)
		firstErr <- e
	}()
	<-firstEntered
	cancelFirst()
	if got := <-firstErr; !errors.Is(got, context.Canceled) {
		t.Fatalf("first prepare err = %v, want context.Canceled", got)
	}

	// Immediate retry arrives while the first flight is still unwinding; it must wait and run a fresh prepare.
	retryErr := make(chan error, 1)
	go func() {
		_, e := mgr2.Prepare(context.Background(), nil)
		retryErr <- e
	}()
	time.Sleep(30 * time.Millisecond)
	close(firstUnwind)
	if got := <-retryErr; got != nil {
		t.Fatalf("immediate retry joined canceling flight instead of running fresh prepare: err=%v", got)
	}
	callMu.Lock()
	totalCalls := calls
	callMu.Unlock()
	if totalCalls != 2 {
		t.Fatalf("EnsurePrepared calls = %d, want 2", totalCalls)
	}

	// 3. Explicit CancelPrepare() must also close the flight atomically before the backend exits
	// so an immediate Prepare() retry starts a fresh prepare instead of joining the canceled one.
	explicitEntered := make(chan struct{})
	explicitUnwind := make(chan struct{})
	var explicitCalls int
	var explicitMu sync.Mutex
	fb3 := &fakeBackend{
		name:  "boxlite",
		probe: ProbeResult{Supported: true, NeedsDownload: true},
		prepareHook: func(ctx context.Context, onProgress func(Progress)) error {
			explicitMu.Lock()
			explicitCalls++
			call := explicitCalls
			explicitMu.Unlock()
			if call == 1 {
				close(explicitEntered)
				<-ctx.Done()
				<-explicitUnwind
				return ctx.Err()
			}
			onProgress(Progress{Phase: "ready", Percent: 100})
			return nil
		},
	}
	mgr3, err := NewManager(ManagerOptions{
		DataDir:  t.TempDir(),
		GOOS:     "darwin",
		GOARCH:   "arm64",
		Config:   Config{Enabled: true, Backend: "boxlite"},
		Backends: map[string]Backend{"boxlite": fb3},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	firstExplicitErr := make(chan error, 1)
	go func() {
		_, e := mgr3.Prepare(context.Background(), nil)
		firstExplicitErr <- e
	}()
	<-explicitEntered
	if !mgr3.CancelPrepare() {
		t.Fatal("expected CancelPrepare to report active flight")
	}

	retryExplicitErr := make(chan error, 1)
	go func() {
		_, e := mgr3.Prepare(context.Background(), nil)
		retryExplicitErr <- e
	}()
	time.Sleep(30 * time.Millisecond)
	close(explicitUnwind)

	if got := <-firstExplicitErr; !errors.Is(got, context.Canceled) {
		t.Fatalf("canceled prepare err = %v, want context.Canceled", got)
	}
	if got := <-retryExplicitErr; got != nil {
		t.Fatalf("retry after CancelPrepare joined canceled flight: err=%v", got)
	}
	explicitMu.Lock()
	gotExplicitCalls := explicitCalls
	explicitMu.Unlock()
	if gotExplicitCalls != 2 {
		t.Fatalf("EnsurePrepared calls after CancelPrepare = %d, want 2", gotExplicitCalls)
	}
}
