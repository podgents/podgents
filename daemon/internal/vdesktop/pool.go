package vdesktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// DefaultMaxExecStdoutBytes caps stdout captured by one remote exec command.
	DefaultMaxExecStdoutBytes = 4 << 20
	// DefaultMaxExecStderrBytes caps stderr captured by one remote exec command.
	DefaultMaxExecStderrBytes = 2 << 20
	// DefaultMaxCopyBytes caps a single remote copy-in or copy-out file transfer.
	DefaultMaxCopyBytes = 16 << 20
)

// PoolManagerOptions configures a multi-instance Docker virtual desktop pool manager.
type PoolManagerOptions struct {
	DataDir        string
	GOOS           string
	GOARCH         string
	BackendFactory func(workspaceID, desktopID, instanceKey, stateRoot string, labels map[string]string) Backend
	ProbeDocker    func(ctx context.Context) ProbeResult
	ProbeHealth    func(ctx context.Context, port int) (StreamHealth, bool)
	Now            func() time.Time
	Logger         *slog.Logger
}

// PoolExecOutput holds captured streams and exit code from one remote pooled desktop command.
type PoolExecOutput struct {
	ExitCode  int
	Stdout    []byte
	Stderr    []byte
	Truncated bool
}

// PoolManager manages isolated multi-instance Docker virtual desktops scoped per workspace and
// desktop ID. Running containers survive daemon restarts and re-attach cleanly from state.json.
type PoolManager struct {
	dataDir        string
	goos           string
	goarch         string
	backendFactory func(workspaceID, desktopID, instanceKey, stateRoot string, labels map[string]string) Backend
	probeDocker    func(ctx context.Context) ProbeResult
	probeHealth    func(ctx context.Context, port int) (StreamHealth, bool)
	now            func() time.Time
	logger         *slog.Logger

	mu            sync.Mutex
	configs       map[string]v1.VirtualDesktopPoolConfig
	instanceLocks map[string]*sync.Mutex
	imageLocks    map[string]*sync.Mutex
	reconciling   map[string]bool

	probeGate      chan struct{}
	probeExpires   time.Time
	lastProbeValue ProbeResult
}

// NewPoolManager creates a multi-instance Docker pool manager rooted at opts.DataDir.
func NewPoolManager(opts PoolManagerOptions) *PoolManager {
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	probeHealth := opts.ProbeHealth
	if probeHealth == nil {
		probeHealth = ProbeStreamHealth
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	pm := &PoolManager{
		dataDir:       strings.TrimSpace(opts.DataDir),
		goos:          goos,
		goarch:        goarch,
		probeHealth:   probeHealth,
		probeGate:     make(chan struct{}, 1),
		now:           nowFn,
		logger:        logger,
		configs:       map[string]v1.VirtualDesktopPoolConfig{},
		instanceLocks: map[string]*sync.Mutex{},
		imageLocks:    map[string]*sync.Mutex{},
		reconciling:   map[string]bool{},
	}
	if opts.BackendFactory != nil {
		pm.backendFactory = opts.BackendFactory
	} else {
		pm.backendFactory = func(_, _, instanceKey, stateRoot string, labels map[string]string) Backend {
			return &DockerBackend{
				DataDir:      pm.dataDir,
				InstanceKey:  instanceKey,
				StateRootDir: stateRoot,
				Labels:       labels,
				GOOS:         pm.goos,
				GOARCH:       pm.goarch,
				Logger:       pm.logger,
			}
		}
	}
	if opts.ProbeDocker != nil {
		pm.probeDocker = opts.ProbeDocker
	} else {
		pm.probeDocker = func(ctx context.Context) ProbeResult {
			return (&DockerBackend{
				DataDir: pm.dataDir,
				GOOS:    pm.goos,
				GOARCH:  pm.goarch,
			}).Probe(ctx)
		}
	}
	return pm
}

func (m *PoolManager) lockInstance(workspaceID, desktopID string) *sync.Mutex {
	key := workspaceID + "/" + desktopID
	m.mu.Lock()
	mu, ok := m.instanceLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		m.instanceLocks[key] = mu
	}
	m.mu.Unlock()
	return mu
}

func (m *PoolManager) lockImage(image string) *sync.Mutex {
	m.mu.Lock()
	mu, ok := m.imageLocks[image]
	if !ok {
		mu = &sync.Mutex{}
		m.imageLocks[image] = mu
	}
	m.mu.Unlock()
	return mu
}

// PoolInstanceKey generates a deterministic, collision-resistant Docker container/volume suffix.
func PoolInstanceKey(dataDir, workspaceID, desktopID string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dataDir) + ":" + workspaceID + ":" + desktopID))
	compact := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(desktopID)), "-", "")
	if len(compact) > 12 {
		compact = compact[:12]
	}
	return "pool-" + compact + "-" + hex.EncodeToString(sum[:4])
}

func (m *PoolManager) backendFor(workspaceID, desktopID string) (Backend, string, error) {
	dir, err := PoolInstanceDir(m.dataDir, workspaceID, desktopID)
	if err != nil {
		return nil, "", err
	}
	key := PoolInstanceKey(m.dataDir, workspaceID, desktopID)
	labels := map[string]string{
		"podgents.vdesktop":           "1",
		"podgents.vdesktop.mode":      "pool",
		"podgents.vdesktop.workspace": workspaceID,
		"podgents.vdesktop.id":        desktopID,
	}
	return m.backendFactory(workspaceID, desktopID, key, dir, labels), dir, nil
}

// HeartbeatDockerProbe coalesces the local and pooled reports across workspace heartbeats.
// User-initiated setup, status and starts always use a fresh probe.
func (m *PoolManager) HeartbeatDockerProbe(ctx context.Context) ProbeResult {
	select {
	case <-ctx.Done():
		return ProbeResult{}
	case m.probeGate <- struct{}{}:
	}
	defer func() { <-m.probeGate }()
	if ctx.Err() != nil {
		return ProbeResult{}
	}
	if m.now().Before(m.probeExpires) {
		return m.lastProbeValue
	}
	val := m.probeDocker(ctx)
	if ctx.Err() == nil {
		m.lastProbeValue = val
		m.probeExpires = m.now().Add(m.probeTTL(val))
	}
	return val
}

func (m *PoolManager) probeTTL(val ProbeResult) time.Duration {
	// Missing prerequisites require a PowerShell/CIM inventory on Windows. Recheck
	// these less often than a running engine, which can stop at any moment.
	if m.goos == "windows" {
		switch val.MissingReason {
		case v1.VirtualDesktopReasonDockerRequired, v1.VirtualDesktopReasonDockerOSUnsupported,
			v1.VirtualDesktopReasonDockerVirtDisabled, v1.VirtualDesktopReasonDockerLowDisk:
			return 2 * time.Minute
		}
	}
	return 5 * time.Second
}

// ConfigFor returns the latest desired pool config offered for workspaceID.
func (m *PoolManager) ConfigFor(workspaceID string) (v1.VirtualDesktopPoolConfig, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.configs[workspaceID]
	return cfg, ok
}

// OfferConfig stores the control plane's desired pool configuration and asynchronously removes
// local containers that are no longer listed in cfg.ActiveInstanceIDs.
func (m *PoolManager) OfferConfig(workspaceID string, cfg *v1.VirtualDesktopPoolConfig) {
	if !IsSafePoolID(workspaceID) || cfg == nil {
		return
	}
	copied := *cfg
	if cfg.ActiveInstanceIDs != nil {
		copied.ActiveInstanceIDs = append([]string(nil), cfg.ActiveInstanceIDs...)
	}
	m.mu.Lock()
	m.configs[workspaceID] = copied
	shouldReconcile := !m.reconciling[workspaceID] && copied.ActiveInstanceIDs != nil
	if shouldReconcile {
		m.reconciling[workspaceID] = true
	}
	m.mu.Unlock()

	if shouldReconcile {
		go func() {
			defer func() {
				m.mu.Lock()
				delete(m.reconciling, workspaceID)
				m.mu.Unlock()
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			m.ReconcileWorkspace(ctx, workspaceID)
		}()
	}
}

// ReconcileWorkspace removes persisted pool instances not present in the latest desired active ID set.
func (m *PoolManager) ReconcileWorkspace(ctx context.Context, workspaceID string) {
	cfg, ok := m.ConfigFor(workspaceID)
	if !ok || cfg.ActiveInstanceIDs == nil {
		return
	}
	keep := make(map[string]bool, len(cfg.ActiveInstanceIDs))
	for _, id := range cfg.ActiveInstanceIDs {
		keep[strings.TrimSpace(id)] = true
	}
	wsDir, err := PoolWorkspaceDir(m.dataDir, workspaceID)
	if err != nil {
		return
	}
	entries, err := os.ReadDir(wsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if !entry.IsDir() || !IsSafePoolID(entry.Name()) {
			continue
		}
		id := entry.Name()
		if keep[id] {
			continue
		}
		// Skip instances currently busy in an active command to avoid racing a brand-new start.
		mu := m.lockInstance(workspaceID, id)
		if !mu.TryLock() {
			continue
		}
		// Re-check latest desired config after locking.
		latest, hasLatest := m.ConfigFor(workspaceID)
		stillOrphan := true
		if hasLatest {
			for _, activeID := range latest.ActiveInstanceIDs {
				if strings.TrimSpace(activeID) == id {
					stillOrphan = false
					break
				}
			}
		}
		if stillOrphan {
			if st, hasState := ReadStateFile(filepath.Join(wsDir, id, "state.json")); hasState {
				// Avoid removing a just-created instance whose heartbeat ActiveInstanceIDs snapshot lagged.
				if m.now().UTC().Sub(st.UpdatedAt) < 45*time.Second {
					mu.Unlock()
					continue
				}
			}
			if err := m.removeLocked(ctx, workspaceID, id); err != nil {
				m.logger.Warn("vdesktop_pool_orphan_cleanup_failed", "workspace_id", workspaceID, "desktop_id", id, "error", err.Error())
			} else {
				m.logger.Info("vdesktop_pool_orphan_removed", "workspace_id", workspaceID, "desktop_id", id)
			}
		}
		mu.Unlock()
	}
}

// Report inspects Docker readiness and every persisted instance for workspaceID without exposing tokens or host paths.
func (m *PoolManager) Report(ctx context.Context, workspaceID string) *v1.VirtualDesktopPoolStatus {
	if !IsSafePoolID(workspaceID) {
		return nil
	}
	probe := m.HeartbeatDockerProbe(ctx)
	if ctx.Err() != nil {
		return nil
	}
	var rev int64
	if cfg, ok := m.ConfigFor(workspaceID); ok {
		rev = cfg.Revision
	}
	out := &v1.VirtualDesktopPoolStatus{
		Revision:        rev,
		DockerAvailable: probe.Supported && probe.Available,
		ErrorReason:     probe.MissingReason,
		ErrorDetail:     probe.Detail,
	}
	wsDir, err := PoolWorkspaceDir(m.dataDir, workspaceID)
	if err != nil {
		return out
	}
	entries, err := os.ReadDir(wsDir)
	if err != nil {
		return out
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if !entry.IsDir() || !IsSafePoolID(entry.Name()) {
			continue
		}
		id := entry.Name()
		stateFile := filepath.Join(wsDir, id, "state.json")
		st, ok := ReadStateFile(stateFile)
		if !ok {
			continue
		}
		liveState := st.State
		viewers := 0
		if out.DockerAvailable && st.StreamPort > 0 {
			if backend, _, bErr := m.backendFor(workspaceID, id); bErr == nil && backend.IsRunning(ctx, st) {
				liveState = v1.VirtualDesktopStateRunning
				if h, hOK := m.probeHealth(ctx, st.StreamPort); hOK {
					viewers = h.Viewers
				}
				if st.State != v1.VirtualDesktopStateRunning {
					st.State = v1.VirtualDesktopStateRunning
					st.ErrorReason = ""
					st.ErrorDetail = ""
					st.UpdatedAt = m.now().UTC()
					_ = WriteStateFile(stateFile, st)
				}
			} else if st.State == v1.VirtualDesktopStateRunning {
				liveState = v1.VirtualDesktopStateSleeping
			}
		} else if st.State == v1.VirtualDesktopStateRunning {
			liveState = v1.VirtualDesktopStateSleeping
		}
		if liveState == v1.VirtualDesktopStateRunning {
			out.RunningCount++
		}
		lastAct := ""
		if st.LastActivityAt != nil {
			lastAct = st.LastActivityAt.UTC().Format(time.RFC3339)
		}
		img := st.RunningImage
		if img == "" {
			img = st.Image
		}
		out.Instances = append(out.Instances, v1.VirtualDesktopPoolInstanceReport{
			ID:             id,
			State:          liveState,
			Resolution:     st.Resolution,
			Image:          img,
			ImageDigest:    st.ImageDigest,
			Viewers:        viewers,
			ErrorReason:    st.ErrorReason,
			LastActivityAt: lastAct,
		})
	}
	return out
}

func normalizeCommandSpec(in v1.VirtualDesktopCommandSpec) (Spec, error) {
	settings := v1.VirtualDesktopPoolSettings{
		Enabled:             true,
		MaxInstances:        1,
		CPUsPerDesktop:      in.CPUs,
		MemoryMiBPerDesktop: in.MemoryMiB,
		ShmSizeMiB:          in.ShmSizeMiB,
		PidsLimit:           in.PidsLimit,
		Resolution:          in.Resolution,
		Image:               in.Image,
	}
	norm, err := settings.Normalize()
	if err != nil {
		return Spec{}, err
	}
	w, h, err := ParseResolution(norm.Resolution)
	if err != nil {
		return Spec{}, err
	}
	return Spec{
		Enabled:          true,
		PreferredBackend: v1.VirtualDesktopBackendDocker,
		Resolution:       norm.Resolution,
		Width:            w,
		Height:           h,
		Profile:          "custom",
		CPUs:             norm.CPUsPerDesktop,
		MemoryMiB:        norm.MemoryMiBPerDesktop,
		ShmSizeMiB:       norm.ShmSizeMiB,
		PidsLimit:        norm.PidsLimit,
		MountWorkspace:   false,
		Image:            norm.Image,
		ForcePull:        in.ForcePull,
	}, nil
}

func stateMatchesSpec(st State, spec Spec) bool {
	return st.Resolution == spec.Resolution &&
		st.Image == spec.Image &&
		(st.CPUs == 0 || st.CPUs == spec.CPUs) &&
		(st.MemoryMiB == 0 || st.MemoryMiB == spec.MemoryMiB) &&
		(st.ShmSizeMiB == 0 || st.ShmSizeMiB == spec.ShmSizeMiB) &&
		(st.PidsLimit == 0 || st.PidsLimit == spec.PidsLimit)
}

// EnsureStarted prepares the Docker image and ensures the requested pooled desktop is running.
func (m *PoolManager) EnsureStarted(ctx context.Context, workspaceID, desktopID string, rawSpec v1.VirtualDesktopCommandSpec) (State, error) {
	mu := m.lockInstance(workspaceID, desktopID)
	mu.Lock()
	defer mu.Unlock()
	return m.ensureStartedLocked(ctx, workspaceID, desktopID, rawSpec)
}

func (m *PoolManager) ensureStartedLocked(ctx context.Context, workspaceID, desktopID string, rawSpec v1.VirtualDesktopCommandSpec) (State, error) {
	spec, err := normalizeCommandSpec(rawSpec)
	if err != nil {
		return State{}, err
	}
	probe := m.probeDocker(ctx)
	if !probe.Supported || !probe.Available {
		reason := probe.MissingReason
		if reason == "" {
			reason = v1.VirtualDesktopReasonDockerRequired
		}
		return State{State: v1.VirtualDesktopStateUnavailable, ErrorReason: reason, ErrorDetail: probe.Detail}, fmt.Errorf("%s: %s", reason, probe.Detail)
	}
	backend, dir, err := m.backendFor(workspaceID, desktopID)
	if err != nil {
		return State{}, err
	}
	stateFile := filepath.Join(dir, "state.json")
	existing, hasExisting := ReadStateFile(stateFile)
	wasRunning := hasExisting && existing.StreamPort > 0 && backend.IsRunning(ctx, existing)
	if wasRunning && !spec.ForcePull && stateMatchesSpec(existing, spec) {
		now := m.now().UTC()
		existing.Enabled = true
		existing.State = v1.VirtualDesktopStateRunning
		existing.LastActivityAt = &now
		existing.UpdatedAt = now
		_ = WriteStateFile(stateFile, existing)
		return existing, nil
	}

	now := m.now().UTC()
	starting := State{
		Enabled:          true,
		State:            v1.VirtualDesktopStateStarting,
		Backend:          v1.VirtualDesktopBackendDocker,
		PreferredBackend: v1.VirtualDesktopBackendDocker,
		Resolution:       spec.Resolution,
		CPUs:             spec.CPUs,
		MemoryMiB:        spec.MemoryMiB,
		ShmSizeMiB:       spec.ShmSizeMiB,
		PidsLimit:        spec.PidsLimit,
		Image:            spec.Image,
		UpdatedAt:        now,
	}
	if !wasRunning {
		if err := WriteStateFile(stateFile, starting); err != nil {
			return starting, err
		}
	}

	// Deduplicate concurrent image pulls across pool instances using the same image reference.
	imgMu := m.lockImage(spec.Image)
	imgMu.Lock()
	prepErr := backend.EnsurePrepared(ctx, spec, nil)
	imgMu.Unlock()
	if prepErr != nil {
		if wasRunning {
			return existing, prepErr
		}
		starting.State = v1.VirtualDesktopStateError
		starting.ErrorReason = "prepare_failed"
		starting.ErrorDetail = prepErr.Error()
		starting.UpdatedAt = m.now().UTC()
		_ = WriteStateFile(stateFile, starting)
		return starting, prepErr
	}
	if wasRunning {
		_ = WriteStateFile(stateFile, starting)
	}

	inst, startErr := backend.Start(ctx, spec, "")
	if startErr != nil {
		starting.State = v1.VirtualDesktopStateError
		starting.ErrorReason = "start_failed"
		starting.ErrorDetail = startErr.Error()
		starting.UpdatedAt = m.now().UTC()
		_ = WriteStateFile(stateFile, starting)
		return starting, startErr
	}

	startedAt := m.now().UTC()
	live := State{
		Enabled:          true,
		State:            v1.VirtualDesktopStateRunning,
		Backend:          inst.Backend,
		PreferredBackend: v1.VirtualDesktopBackendDocker,
		Resolution:       spec.Resolution,
		CPUs:             spec.CPUs,
		MemoryMiB:        spec.MemoryMiB,
		ShmSizeMiB:       spec.ShmSizeMiB,
		PidsLimit:        spec.PidsLimit,
		Image:            spec.Image,
		RunningImage:     spec.Image,
		ImageDigest:      inst.ImageDigest,
		Progress:         100,
		StreamPort:       inst.StreamPort,
		StreamToken:      inst.StreamToken,
		Display:          inst.Display,
		InstanceID:       inst.InstanceID,
		StartedAt:        &startedAt,
		LastActivityAt:   &startedAt,
		UpdatedAt:        startedAt,
	}
	if err := WriteStateFile(stateFile, live); err != nil {
		return live, err
	}
	return live, nil
}

// Exec runs argv inside a pooled Docker desktop, waking it first when spec is supplied.
func (m *PoolManager) Exec(
	ctx context.Context,
	workspaceID, desktopID string,
	spec *v1.VirtualDesktopCommandSpec,
	argv []string,
	workDir string,
	env []string,
	stdin []byte,
	maxStdout, maxStderr int,
) (PoolExecOutput, error) {
	if len(argv) == 0 {
		return PoolExecOutput{ExitCode: 2}, errors.New("command required")
	}
	if maxStdout <= 0 {
		maxStdout = DefaultMaxExecStdoutBytes
	}
	if maxStderr <= 0 {
		maxStderr = DefaultMaxExecStderrBytes
	}
	st, backend, stateFile, err := m.prepareLiveInstance(ctx, workspaceID, desktopID, spec)
	if err != nil {
		return PoolExecOutput{ExitCode: 1}, err
	}

	stdoutBuf := &limitedBuffer{limit: maxStdout}
	stderrBuf := &limitedBuffer{limit: maxStderr}
	opts := ExecOptions{
		WorkDir: workDir,
		Env:     sanitizeExecEnv(env),
		Stdout:  stdoutBuf,
		Stderr:  stderrBuf,
	}
	if len(stdin) > 0 {
		opts.Stdin = bytes.NewReader(stdin)
	}
	res, execErr := backend.Exec(ctx, st, argv, opts)
	m.touchInstanceActivity(workspaceID, desktopID, stateFile)
	return PoolExecOutput{
		ExitCode:  res.ExitCode,
		Stdout:    stdoutBuf.buf.Bytes(),
		Stderr:    stderrBuf.buf.Bytes(),
		Truncated: stdoutBuf.truncated || stderrBuf.truncated,
	}, execErr
}

// CopyIn copies a bounded stream into guestPath inside the pooled Docker desktop.
func (m *PoolManager) CopyIn(
	ctx context.Context,
	workspaceID, desktopID string,
	spec *v1.VirtualDesktopCommandSpec,
	guestPath string,
	src io.Reader,
	maxBytes int64,
) (int64, error) {
	cleanGuest, err := validateGuestPath(guestPath)
	if err != nil {
		return 0, err
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCopyBytes
	}
	st, backend, stateFile, err := m.prepareLiveInstance(ctx, workspaceID, desktopID, spec)
	if err != nil {
		return 0, err
	}
	tmpDir, err := os.MkdirTemp(filepath.Dir(stateFile), "copyin-*")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		return 0, err
	}

	tmpPath := filepath.Join(tmpDir, "payload")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	written, copyErr := io.Copy(f, io.LimitReader(src, maxBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if written > maxBytes {
		return 0, fmt.Errorf("file exceeds maximum size of %d bytes", maxBytes)
	}
	if err := backend.CopyIn(ctx, st, tmpPath, cleanGuest); err != nil {
		return 0, err
	}
	m.touchInstanceActivity(workspaceID, desktopID, stateFile)
	return written, nil
}

// CopyOut extracts a bounded regular file at guestPath from the pooled Docker desktop.
func (m *PoolManager) CopyOut(
	ctx context.Context,
	workspaceID, desktopID string,
	spec *v1.VirtualDesktopCommandSpec,
	guestPath string,
	dst io.Writer,
	maxBytes int64,
) (int64, error) {
	cleanGuest, err := validateGuestPath(guestPath)
	if err != nil {
		return 0, err
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCopyBytes
	}
	st, backend, stateFile, err := m.prepareLiveInstance(ctx, workspaceID, desktopID, spec)
	if err != nil {
		return 0, err
	}
	tmpDir, err := os.MkdirTemp(filepath.Dir(stateFile), "copyout-*")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		return 0, err
	}

	tmpPath := filepath.Join(tmpDir, "payload")
	if err := backend.CopyOut(ctx, st, cleanGuest, tmpPath); err != nil {
		return 0, err
	}
	info, err := os.Lstat(tmpPath)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("copy-out supports regular files only")
	}
	if info.Size() > maxBytes {
		return 0, fmt.Errorf("file exceeds maximum size of %d bytes", maxBytes)
	}
	f, err := os.Open(tmpPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	written, err := io.Copy(dst, io.LimitReader(f, maxBytes))
	if err != nil {
		return 0, err
	}
	m.touchInstanceActivity(workspaceID, desktopID, stateFile)
	return written, nil
}

func (m *PoolManager) prepareLiveInstance(ctx context.Context, workspaceID, desktopID string, spec *v1.VirtualDesktopCommandSpec) (State, Backend, string, error) {
	mu := m.lockInstance(workspaceID, desktopID)
	mu.Lock()
	defer mu.Unlock()
	backend, dir, err := m.backendFor(workspaceID, desktopID)
	if err != nil {
		return State{}, nil, "", err
	}
	stateFile := filepath.Join(dir, "state.json")
	if st, ok := ReadStateFile(stateFile); ok && st.StreamPort > 0 && backend.IsRunning(ctx, st) {
		return st, backend, stateFile, nil
	}
	if spec == nil {
		return State{}, nil, "", errors.New("virtual desktop is not running")
	}
	st, err := m.ensureStartedLocked(ctx, workspaceID, desktopID, *spec)
	if err != nil {
		return State{}, nil, "", err
	}
	return st, backend, stateFile, nil
}

func (m *PoolManager) touchInstanceActivity(workspaceID, desktopID, stateFile string) {
	mu := m.lockInstance(workspaceID, desktopID)
	mu.Lock()
	defer mu.Unlock()
	st, ok := ReadStateFile(stateFile)
	if !ok {
		return
	}
	now := m.now().UTC()
	st.LastActivityAt = &now
	st.UpdatedAt = now
	_ = WriteStateFile(stateFile, st)
}

// Stop puts a pooled desktop to sleep while keeping its persistent home volume.
func (m *PoolManager) Stop(ctx context.Context, workspaceID, desktopID string) (State, error) {
	mu := m.lockInstance(workspaceID, desktopID)
	mu.Lock()
	defer mu.Unlock()
	backend, dir, err := m.backendFor(workspaceID, desktopID)
	if err != nil {
		return State{}, err
	}
	stateFile := filepath.Join(dir, "state.json")
	st, _ := ReadStateFile(stateFile)
	stopErr := backend.Stop(ctx, st)
	st.Enabled = true
	st.State = v1.VirtualDesktopStateSleeping
	st.StreamPort = 0
	st.StreamToken = ""
	st.InstanceID = ""
	st.RunningImage = ""
	st.ImageDigest = ""
	st.StartedAt = nil
	st.ErrorReason = ""
	st.ErrorDetail = ""
	st.UpdatedAt = m.now().UTC()
	_ = WriteStateFile(stateFile, st)
	return st, stopErr
}

// Reset stops a pooled desktop and removes its persistent home volume while retaining the slot record.
func (m *PoolManager) Reset(ctx context.Context, workspaceID, desktopID string) (State, error) {
	mu := m.lockInstance(workspaceID, desktopID)
	mu.Lock()
	defer mu.Unlock()
	backend, dir, err := m.backendFor(workspaceID, desktopID)
	if err != nil {
		return State{}, err
	}
	stateFile := filepath.Join(dir, "state.json")
	st, _ := ReadStateFile(stateFile)
	resetErr := backend.Reset(ctx, st)
	st.Enabled = true
	st.State = v1.VirtualDesktopStateSleeping
	st.StreamPort = 0
	st.StreamToken = ""
	st.InstanceID = ""
	st.RunningImage = ""
	st.ImageDigest = ""
	st.StartedAt = nil
	st.ErrorReason = ""
	st.ErrorDetail = ""
	st.UpdatedAt = m.now().UTC()
	_ = WriteStateFile(stateFile, st)
	return st, resetErr
}

// Remove stops a pooled desktop, wipes its volume, and deletes its local state directory.
func (m *PoolManager) Remove(ctx context.Context, workspaceID, desktopID string) error {
	mu := m.lockInstance(workspaceID, desktopID)
	mu.Lock()
	defer mu.Unlock()
	return m.removeLocked(ctx, workspaceID, desktopID)
}

func (m *PoolManager) removeLocked(ctx context.Context, workspaceID, desktopID string) error {
	backend, dir, err := m.backendFor(workspaceID, desktopID)
	if err != nil {
		return err
	}
	st, _ := ReadStateFile(filepath.Join(dir, "state.json"))
	resetErr := backend.Reset(ctx, st)
	rmErr := os.RemoveAll(dir)
	if resetErr != nil {
		return resetErr
	}
	return rmErr
}

func validateGuestPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) || strings.HasPrefix(trimmed, "-") {
		return "", fmt.Errorf("invalid guest path %q", raw)
	}
	if strings.HasPrefix(trimmed, "/") {
		return filepath.ToSlash(filepath.Clean(trimmed)), nil
	}
	joined := filepath.ToSlash(filepath.Clean("/home/podgents/" + trimmed))
	return joined, nil
}

func sanitizeExecEnv(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, entry := range in {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || key == "" || strings.ContainsAny(key, " \t\r\n\x00") {
			continue
		}
		switch key {
		case "DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "AT_SPI_BUS_ADDRESS", "XDG_RUNTIME_DIR", "VDESKTOP_STREAM_TOKEN", "VDESKTOP_STREAM_TOKEN_FILE":
			continue
		}
		out = append(out, entry)
	}
	return out
}

type limitedBuffer struct {
	limit     int
	buf       bytes.Buffer
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		b.truncated = true
		return len(p), nil
	}
	remain := b.limit - b.buf.Len()
	if remain <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remain {
		_, _ = b.buf.Write(p[:remain])
		b.truncated = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}
