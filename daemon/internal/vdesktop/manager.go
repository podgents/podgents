package vdesktop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ErrDisabled indicates the user has not enabled the optional virtual desktop.
var ErrDisabled = errors.New("virtual desktop is disabled")

// ManagerOptions configures a Manager instance.
type ManagerOptions struct {
	DataDir        string
	WorkspaceMount string
	Config         Config
	ConfigLoader   func() (Config, bool)
	SelfBinary     string
	GOOS           string
	GOARCH         string
	Backends       map[string]Backend
	ProbeHealth    func(ctx context.Context, port int) (StreamHealth, bool)
	IsPIDAlive     func(pid int) bool
	Now            func() time.Time
	Logger         *slog.Logger
	IdleCheckEvery time.Duration
}

// Manager coordinates lifecycle transitions, lazy auto-start, preparation cancellation,
// state persistence, and idle sleep for one machine's optional Linux virtual desktop.
type Manager struct {
	dataDir        string
	workspaceMount string
	goos           string
	goarch         string
	backends       map[string]Backend
	probeHealth    func(ctx context.Context, port int) (StreamHealth, bool)
	isPIDAliveFn   func(pid int) bool
	now            func() time.Time
	logger         *slog.Logger
	idleCheckEvery time.Duration
	configLoader   func() (Config, bool)

	mu            sync.Mutex
	opCh          chan struct{}
	spec          Spec
	state         State
	prepareCancel context.CancelFunc
	activePrepare *prepareFlight
}

// NewManager initializes a virtual desktop manager from daemon configuration and any saved state.
func NewManager(opts ManagerOptions) (*Manager, error) {
	spec, err := opts.Config.Normalize()
	if err != nil {
		return nil, err
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	backends := opts.Backends
	if len(backends) == 0 {
		backends = map[string]Backend{
			v1.VirtualDesktopBackendXvfb:    &XvfbBackend{DataDir: opts.DataDir, SelfBinary: opts.SelfBinary, GOOS: goos},
			v1.VirtualDesktopBackendBoxLite: &BoxLiteBackend{DataDir: opts.DataDir, GOOS: goos, GOARCH: goarch},
			v1.VirtualDesktopBackendDocker:  &DockerBackend{DataDir: opts.DataDir, GOOS: goos, GOARCH: goarch, Logger: logger},
		}
	}
	probeHealth := opts.ProbeHealth
	if probeHealth == nil {
		probeHealth = ProbeStreamHealth
	}
	aliveFn := opts.IsPIDAlive
	if aliveFn == nil {
		aliveFn = isPIDAlive
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	checkEvery := opts.IdleCheckEvery
	if checkEvery <= 0 {
		checkEvery = 30 * time.Second
	}

	m := &Manager{
		dataDir:        opts.DataDir,
		workspaceMount: strings.TrimSpace(opts.WorkspaceMount),
		goos:           goos,
		goarch:         goarch,
		backends:       backends,
		probeHealth:    probeHealth,
		isPIDAliveFn:   aliveFn,
		now:            nowFn,
		logger:         logger,
		idleCheckEvery: checkEvery,
		configLoader:   opts.ConfigLoader,
		opCh:           make(chan struct{}, 1),
		spec:           spec,
	}
	if persisted, ok := ReadState(opts.DataDir); ok {
		m.state = persisted
	}
	m.syncSpecIntoStateLocked()
	return m, nil
}

// ReloadConfig validates and applies updated virtual desktop settings in memory.
func (m *Manager) ReloadConfig(cfg Config) error {
	spec, err := cfg.Normalize()
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.spec = spec
	m.syncSpecIntoStateLocked()
	m.mu.Unlock()
	return nil
}

func (m *Manager) refreshConfig() {
	if m.configLoader == nil {
		return
	}
	if latest, ok := m.configLoader(); ok {
		_ = m.ReloadConfig(latest)
	}
}

// ProbeAll returns availability for every registered backend on the current host.
func (m *Manager) ProbeAll(ctx context.Context) map[string]ProbeResult {
	return m.probeAll(ctx, nil)
}

func (m *Manager) probeAll(ctx context.Context, probeDocker func(context.Context) ProbeResult) map[string]ProbeResult {
	out := make(map[string]ProbeResult, len(m.backends))
	for name, b := range m.backends {
		if name == v1.VirtualDesktopBackendDocker && probeDocker != nil {
			out[name] = probeDocker(ctx)
		} else {
			out[name] = b.Probe(ctx)
		}
	}
	return out
}

// Status refreshes live state against backend probes and returns the redacted snapshot.
func (m *Manager) Status(ctx context.Context) State {
	return m.status(ctx, nil)
}

// HeartbeatStatus shares Docker discovery with the pool, but reconciles local state on every beat.
func (m *Manager) HeartbeatStatus(ctx context.Context, probeDocker func(context.Context) ProbeResult) v1.VirtualDesktopStatus {
	return m.status(ctx, probeDocker).PublicStatus()
}

func (m *Manager) status(ctx context.Context, probeDocker func(context.Context) ProbeResult) State {
	m.refreshConfig()
	probes := m.probeAll(ctx, probeDocker)
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() == nil {
		m.reconcileLocked(ctx, probes)
	}
	return m.state
}

// PublicStatus returns a token-free status snapshot safe for heartbeats and control-plane APIs.
func (m *Manager) PublicStatus(ctx context.Context) v1.VirtualDesktopStatus {
	return m.Status(ctx).PublicStatus()
}

// PrepareOptions controls optional runtime or image preparation behavior.
type PrepareOptions struct {
	ForcePull bool
}

// Prepare downloads any missing runtime/image for the active backend with cancelable progress.
func (m *Manager) Prepare(ctx context.Context, onProgress func(Progress)) (State, error) {
	return m.PrepareWithOptions(ctx, PrepareOptions{}, onProgress)
}

// PrepareWithOptions downloads the runtime/image for the active backend, optionally bypassing local image cache.
func (m *Manager) PrepareWithOptions(ctx context.Context, opts PrepareOptions, onProgress func(Progress)) (State, error) {
	if flight, waiterID, waiter := m.tryJoinPrepare(opts.ForcePull, onProgress); flight != nil {
		return m.waitPrepareFlight(ctx, flight, waiterID, waiter)
	}
	if err := m.acquireOp(ctx); err != nil {
		return m.Status(context.Background()), err
	}
	flight, waiterID, waiter, errState, err := m.startPrepareFlightLockedOp(ctx, opts, onProgress, true)
	if err != nil {
		m.releaseOp()
		return errState, err
	}
	return m.waitPrepareFlight(ctx, flight, waiterID, waiter)
}

func (m *Manager) prepareLockedOp(ctx context.Context, opts PrepareOptions, onProgress func(Progress)) (State, error) {
	flight, waiterID, waiter, errState, err := m.startPrepareFlightLockedOp(ctx, opts, onProgress, false)
	if err != nil {
		return errState, err
	}
	select {
	case <-flight.done:
		if waiter != nil {
			waiter.unregister()
		}
		return flight.state, flight.err
	case <-ctx.Done():
		m.leavePrepareFlight(flight, waiterID, waiter)
		<-flight.done
		return m.Status(context.Background()), ctx.Err()
	}
}

func (m *Manager) startPrepareFlightLockedOp(
	ctx context.Context,
	opts PrepareOptions,
	onProgress func(Progress),
	releaseOnDone bool,
) (*prepareFlight, uint64, *progressWaiter, State, error) {
	m.refreshConfig()
	probes := m.ProbeAll(ctx)
	m.mu.Lock()
	spec := m.spec
	spec.ForcePull = opts.ForcePull
	selected, supported, errReason := SelectBackend(m.goos, m.goarch, spec.PreferredBackend, probes)
	m.state.SupportedBackends = supported
	if selected == "" {
		m.state.State = v1.VirtualDesktopStateUnavailable
		m.state.ErrorReason = errReason
		m.persistLocked()
		st := m.state
		m.mu.Unlock()
		return nil, 0, nil, st, fmt.Errorf("virtual desktop unavailable: %s", errReason)
	}
	backend := m.backends[selected]
	prevState := m.state.State
	prevSnapshot := m.state
	prepCtx, cancel := context.WithCancel(context.Background())
	flight := newPrepareFlight(opts.ForcePull, cancel)
	flight.mu.Lock()
	waiterID, waiter := flight.addWaiterLocked(onProgress)
	flight.mu.Unlock()
	m.prepareCancel = cancel
	m.activePrepare = flight
	m.state.Backend = selected
	m.state.State = v1.VirtualDesktopStatePreparing
	m.state.PreparingPID = os.Getpid()
	m.state.Progress = 0
	m.state.ProgressPhase = "runtime"
	m.state.ErrorReason = ""
	m.state.ErrorDetail = ""
	m.persistLocked()
	m.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			close(flight.done)
			if releaseOnDone {
				m.releaseOp()
			}
		}()

		err := backend.EnsurePrepared(prepCtx, spec, func(p Progress) {
			m.mu.Lock()
			m.state.State = v1.VirtualDesktopStatePreparing
			m.state.Progress = clampPercent(p.Percent)
			m.state.ProgressPhase = p.Phase
			m.persistLocked()
			m.mu.Unlock()
			flight.broadcast(p)
		})

		stillRunning := false
		if prevState == v1.VirtualDesktopStateRunning && prevSnapshot.StreamPort > 0 {
			probeCtx, probeCancel := context.WithTimeout(context.Background(), 2*time.Second)
			stillRunning = backend.IsRunning(probeCtx, prevSnapshot)
			probeCancel()
		}

		m.mu.Lock()
		if m.activePrepare == flight {
			m.activePrepare = nil
		}
		flight.mu.Lock()
		flight.closed = true
		flight.mu.Unlock()
		m.prepareCancel = nil
		m.state.PreparingPID = 0
		var finalErr error
		if err != nil {
			if errors.Is(err, context.Canceled) || prepCtx.Err() != nil {
				if stillRunning {
					m.state.State = v1.VirtualDesktopStateRunning
				} else {
					m.state.State = idleStateFor(m.spec.Enabled)
				}
				m.state.Progress = 0
				m.state.ProgressPhase = ""
				m.state.ErrorReason = ""
				m.state.ErrorDetail = ""
				m.persistLocked()
				finalErr = context.Canceled
			} else if stillRunning {
				m.state.State = v1.VirtualDesktopStateRunning
				m.state.Progress = 0
				m.state.ProgressPhase = ""
				m.state.ErrorReason = ""
				m.state.ErrorDetail = ""
				m.persistLocked()
				finalErr = err
			} else {
				m.state.State = v1.VirtualDesktopStateError
				m.state.ErrorReason = "prepare_failed"
				m.state.ErrorDetail = err.Error()
				m.persistLocked()
				finalErr = err
			}
		} else {
			m.state.Progress = 100
			m.state.ProgressPhase = "ready"
			if m.state.State == v1.VirtualDesktopStatePreparing {
				if stillRunning {
					m.state.State = v1.VirtualDesktopStateRunning
				} else {
					m.state.State = idleStateFor(m.spec.Enabled)
				}
			}
			m.persistLocked()
		}
		flight.state = m.state
		flight.err = finalErr
		m.mu.Unlock()
	}()

	return flight, waiterID, waiter, State{}, nil
}

// CancelPrepare aborts any in-flight runtime or image download and atomically stops new joiners.
func (m *Manager) CancelPrepare() bool {
	m.mu.Lock()
	cancel := m.prepareCancel
	if flight := m.activePrepare; flight != nil {
		flight.mu.Lock()
		flight.closed = true
		flight.mu.Unlock()
		m.activePrepare = nil
	}
	m.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

// Setup runs automated host prerequisite setup or repair (such as installing, upgrading, starting,
// or fixing Docker on Windows) and emits cancelable progress updates.
func (m *Manager) Setup(ctx context.Context, onProgress func(Progress)) (State, error) {
	if err := m.acquireOp(ctx); err != nil {
		return m.Status(context.Background()), err
	}
	defer m.releaseOp()
	m.refreshConfig()
	probes := m.ProbeAll(ctx)
	m.mu.Lock()
	m.syncPersistedStateLocked()
	spec := m.spec
	targetName, setupBackend := m.resolveSetupBackendLocked(spec.PreferredBackend, probes)
	if setupBackend == nil {
		m.reconcileLocked(ctx, probes)
		st := m.state
		m.mu.Unlock()
		return st, fmt.Errorf("automatic setup is unavailable for this platform")
	}
	setupCtx, cancel := context.WithCancel(ctx)
	m.prepareCancel = cancel
	m.state.Backend = targetName
	m.state.State = v1.VirtualDesktopStatePreparing
	m.state.PreparingPID = os.Getpid()
	m.state.Progress = 5
	m.state.ProgressPhase = "setup"
	m.state.CanSetup = false
	m.state.ErrorReason = ""
	m.state.ErrorDetail = ""
	m.persistLocked()
	m.mu.Unlock()

	defer func() {
		cancel()
		m.mu.Lock()
		m.prepareCancel = nil
		m.mu.Unlock()
	}()

	setupErr := setupBackend.Setup(setupCtx, func(p Progress) {
		m.mu.Lock()
		m.state.State = v1.VirtualDesktopStatePreparing
		m.state.Progress = clampPercent(p.Percent)
		m.state.ProgressPhase = p.Phase
		m.persistLocked()
		m.mu.Unlock()
		if onProgress != nil {
			onProgress(p)
		}
	})

	probeCtx, probeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	afterProbes := m.ProbeAll(probeCtx)
	probeCancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.PreparingPID = 0
	m.state.Progress = 0
	m.state.ProgressPhase = ""
	if setupErr != nil {
		if errors.Is(setupErr, context.Canceled) || setupCtx.Err() != nil {
			m.state.State = idleStateFor(m.spec.Enabled)
			m.reconcileLocked(context.Background(), afterProbes)
			m.persistLocked()
			return m.state, context.Canceled
		}
		var sErr *SetupError
		if errors.As(setupErr, &sErr) {
			m.state.State = idleStateFor(m.spec.Enabled)
			m.reconcileLocked(context.Background(), afterProbes)
			if sErr.Reason == v1.VirtualDesktopReasonDockerElevationCanceled {
				m.state.ErrorReason = v1.VirtualDesktopReasonDockerElevationCanceled
				m.state.ErrorDetail = sErr.Detail
				m.state.CanSetup = primaryCanSetup(m.goos, m.goarch, m.spec.PreferredBackend, afterProbes)
				m.persistLocked()
				return m.state, sErr
			}
			m.state.State = v1.VirtualDesktopStateUnavailable
			m.state.ErrorReason = sErr.Reason
			m.state.ErrorDetail = sErr.Detail
			switch sErr.Reason {
			case v1.VirtualDesktopReasonDockerRestartRequired,
				v1.VirtualDesktopReasonDockerReloginRequired,
				v1.VirtualDesktopReasonDockerOSUnsupported,
				v1.VirtualDesktopReasonDockerVirtDisabled,
				v1.VirtualDesktopReasonDockerLowDisk:
				m.state.CanSetup = false
			default:
				m.state.CanSetup = primaryCanSetup(m.goos, m.goarch, m.spec.PreferredBackend, afterProbes)
			}
			m.persistLocked()
			return m.state, sErr
		}
		m.state.State = v1.VirtualDesktopStateError
		m.state.ErrorReason = "setup_failed"
		m.state.ErrorDetail = setupErr.Error()
		m.state.CanSetup = primaryCanSetup(m.goos, m.goarch, m.spec.PreferredBackend, afterProbes)
		m.persistLocked()
		return m.state, setupErr
	}
	m.state.State = idleStateFor(m.spec.Enabled)
	m.state.ErrorReason = ""
	m.state.ErrorDetail = ""
	m.reconcileLocked(ctx, afterProbes)
	m.persistLocked()
	return m.state, nil
}

func (m *Manager) resolveSetupBackendLocked(preferred string, probes map[string]ProbeResult) (string, SetupBackend) {
	if preferred != "" && preferred != v1.VirtualDesktopBackendAuto {
		if sb, ok := m.backends[preferred].(SetupBackend); ok {
			if p, has := probes[preferred]; has && p.Supported && (p.Available || p.CanSetup) {
				return preferred, sb
			}
		}
		return "", nil
	}
	for _, name := range PlatformBackendOrder(m.goos, m.goarch) {
		p, has := probes[name]
		if !has || !p.Supported {
			continue
		}
		if sb, ok := m.backends[name].(SetupBackend); ok && (p.Available || p.CanSetup) {
			return name, sb
		}
	}
	return "", nil
}

func primaryCanSetup(goos, goarch, preferred string, probes map[string]ProbeResult) bool {
	if preferred != "" && preferred != v1.VirtualDesktopBackendAuto {
		p, ok := probes[preferred]
		return ok && p.Supported && p.CanSetup
	}
	order := PlatformBackendOrder(goos, goarch)
	if len(order) == 0 {
		return false
	}
	p, ok := probes[order[0]]
	return ok && p.Supported && p.CanSetup
}

// Start prepares (if needed) and launches the isolated Linux desktop.
func (m *Manager) Start(ctx context.Context, workspaceOverride string, onProgress func(Progress)) (State, error) {
	return m.StartWithOptions(ctx, workspaceOverride, PrepareOptions{}, onProgress)
}

// StartWithOptions prepares (optionally forcing an image pull) and launches the isolated Linux desktop.
func (m *Manager) StartWithOptions(ctx context.Context, workspaceOverride string, opts PrepareOptions, onProgress func(Progress)) (State, error) {
	if err := m.acquireOp(ctx); err != nil {
		return m.Status(context.Background()), err
	}
	defer m.releaseOp()
	return m.startLockedOp(ctx, workspaceOverride, opts, onProgress)
}

func (m *Manager) startLockedOp(ctx context.Context, workspaceOverride string, opts PrepareOptions, onProgress func(Progress)) (State, error) {
	m.refreshConfig()
	probes := m.ProbeAll(ctx)
	m.mu.Lock()
	m.syncPersistedStateLocked()
	if !m.spec.Enabled {
		m.state.State = v1.VirtualDesktopStateOff
		m.persistLocked()
		st := m.state
		m.mu.Unlock()
		return st, ErrDisabled
	}
	selected, supported, errReason := SelectBackend(m.goos, m.goarch, m.spec.PreferredBackend, probes)
	m.state.SupportedBackends = supported
	if selected == "" {
		m.state.State = v1.VirtualDesktopStateUnavailable
		m.state.ErrorReason = errReason
		m.persistLocked()
		st := m.state
		m.mu.Unlock()
		return st, fmt.Errorf("virtual desktop unavailable: %s", errReason)
	}
	backend := m.backends[selected]
	// Reuse already running instance when backend and image match and no force-pull was requested.
	imageMatches := m.state.RunningImage == "" || m.state.RunningImage == m.spec.Image
	if !opts.ForcePull && imageMatches && m.state.Backend == selected && m.state.State == v1.VirtualDesktopStateRunning && backend.IsRunning(ctx, m.state) {
		now := m.now().UTC()
		m.state.LastActivityAt = &now
		m.persistLocked()
		st := m.state
		m.mu.Unlock()
		return st, nil
	}
	spec := m.spec
	mount := m.resolveMount(spec, workspaceOverride)
	m.mu.Unlock()

	if _, err := m.prepareLockedOp(ctx, opts, onProgress); err != nil {
		return m.Status(ctx), err
	}

	m.mu.Lock()
	m.state.Backend = selected
	m.state.State = v1.VirtualDesktopStateStarting
	m.state.PreparingPID = os.Getpid()
	m.state.ErrorReason = ""
	m.state.ErrorDetail = ""
	m.persistLocked()
	m.mu.Unlock()

	inst, err := backend.Start(ctx, spec, mount)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.PreparingPID = 0
	if err != nil {
		m.state.State = v1.VirtualDesktopStateError
		m.state.ErrorReason = "start_failed"
		m.state.ErrorDetail = err.Error()
		m.clearRuntimeFieldsLocked()
		m.persistLocked()
		return m.state, err
	}
	now := m.now().UTC()
	m.state.State = v1.VirtualDesktopStateRunning
	m.state.Backend = inst.Backend
	m.state.RunningImage = spec.Image
	m.state.ImageDigest = inst.ImageDigest
	m.state.Progress = 100
	m.state.ProgressPhase = ""
	m.state.ErrorReason = ""
	m.state.ErrorDetail = ""
	m.state.StreamPort = inst.StreamPort
	m.state.StreamToken = inst.StreamToken
	m.state.Display = inst.Display
	m.state.PID = inst.PID
	m.state.AuxPIDs = inst.AuxPIDs
	m.state.DBusAddress = inst.DBusAddress
	m.state.ATSPIAddress = inst.ATSPIAddress
	m.state.HomeDir = inst.HomeDir
	m.state.RuntimeDir = inst.RuntimeDir
	m.state.InstanceID = inst.InstanceID
	m.state.WorkspaceMount = inst.WorkspaceMount
	m.state.StartedAt = &now
	m.state.LastActivityAt = &now
	m.applyActivityAttributionLocked()
	m.persistLocked()
	return m.state, nil
}

// Stop puts the virtual desktop to sleep (or off when disabled) while preserving persistent user data.
func (m *Manager) Stop(ctx context.Context) (State, error) {
	m.CancelPrepare()
	if err := m.acquireOp(ctx); err != nil {
		return m.Status(context.Background()), err
	}
	defer m.releaseOp()
	return m.stopLockedOp(ctx)
}

func (m *Manager) stopLockedOp(ctx context.Context) (State, error) {
	m.refreshConfig()
	m.mu.Lock()
	m.syncPersistedStateLocked()
	st := m.state
	backend := m.backends[st.Backend]
	m.mu.Unlock()

	var stopErr error
	if backend != nil {
		stopErr = backend.Stop(ctx, st)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearRuntimeFieldsLocked()
	m.state.State = idleStateFor(m.spec.Enabled)
	m.state.Progress = 0
	m.state.ProgressPhase = ""
	m.state.ErrorReason = ""
	m.state.ErrorDetail = ""
	m.persistLocked()
	return m.state, stopErr
}

// Restart stops and cleanly starts the virtual desktop with the current configuration.
func (m *Manager) Restart(ctx context.Context, workspaceOverride string, onProgress func(Progress)) (State, error) {
	return m.RestartWithOptions(ctx, workspaceOverride, PrepareOptions{}, onProgress)
}

// RestartWithOptions pulls the target image first when force-pulling or switching images so a failed
// pull does not disrupt a running desktop, then recreates the container while preserving user data.
func (m *Manager) RestartWithOptions(ctx context.Context, workspaceOverride string, opts PrepareOptions, onProgress func(Progress)) (State, error) {
	if err := m.acquireOp(ctx); err != nil {
		return m.Status(context.Background()), err
	}
	defer m.releaseOp()
	m.refreshConfig()
	m.mu.Lock()
	m.syncPersistedStateLocked()
	enabled := m.spec.Enabled
	imageChanged := m.state.RunningImage != "" && m.state.RunningImage != m.spec.Image
	m.mu.Unlock()

	if enabled && (opts.ForcePull || imageChanged) {
		if _, err := m.prepareLockedOp(ctx, opts, onProgress); err != nil {
			return m.Status(ctx), err
		}
	}
	if _, err := m.stopLockedOp(ctx); err != nil {
		m.logger.Warn("vdesktop_stop_before_restart_failed", "error", err.Error())
	}
	return m.startLockedOp(ctx, workspaceOverride, PrepareOptions{}, onProgress)
}

// Reset stops the virtual desktop and wipes its persistent home volume/directory.
func (m *Manager) Reset(ctx context.Context) (State, error) {
	m.CancelPrepare()
	if err := m.acquireOp(ctx); err != nil {
		return m.Status(context.Background()), err
	}
	defer m.releaseOp()
	m.refreshConfig()
	probes := m.ProbeAll(ctx)
	m.mu.Lock()
	m.syncPersistedStateLocked()
	st := m.state
	name := st.Backend
	if name == "" {
		selected, _, _ := SelectBackend(m.goos, m.goarch, m.spec.PreferredBackend, probes)
		name = selected
	}
	backend := m.backends[name]
	m.mu.Unlock()

	var resetErr error
	if backend != nil {
		resetErr = backend.Reset(ctx, st)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearRuntimeFieldsLocked()
	m.state.State = idleStateFor(m.spec.Enabled)
	m.state.Progress = 0
	m.state.ProgressPhase = ""
	m.state.ErrorReason = ""
	m.state.ErrorDetail = ""
	m.persistLocked()
	return m.state, resetErr
}

// Exec runs argv inside the isolated virtual desktop, automatically starting it if sleeping.
func (m *Manager) Exec(ctx context.Context, argv []string, workspaceOverride string, opts ExecOptions) (ExecResult, error) {
	st, err := m.Start(ctx, workspaceOverride, nil)
	if err != nil {
		return ExecResult{ExitCode: 1}, err
	}
	m.mu.Lock()
	backend := m.backends[st.Backend]
	m.mu.Unlock()
	if backend == nil {
		return ExecResult{ExitCode: 1}, fmt.Errorf("unknown backend %q", st.Backend)
	}
	res, execErr := backend.Exec(ctx, st, argv, opts)
	m.TouchActivity()
	return res, execErr
}

// CopyIn copies a file or directory from the host into the running virtual desktop.
func (m *Manager) CopyIn(ctx context.Context, hostPath, guestPath, workspaceOverride string) error {
	st, err := m.Start(ctx, workspaceOverride, nil)
	if err != nil {
		return err
	}
	backend := m.backends[st.Backend]
	if backend == nil {
		return fmt.Errorf("unknown backend %q", st.Backend)
	}
	err = backend.CopyIn(ctx, st, hostPath, guestPath)
	m.TouchActivity()
	return err
}

// CopyOut copies a file or directory from the running virtual desktop back to the host.
func (m *Manager) CopyOut(ctx context.Context, guestPath, hostPath, workspaceOverride string) error {
	st, err := m.Start(ctx, workspaceOverride, nil)
	if err != nil {
		return err
	}
	backend := m.backends[st.Backend]
	if backend == nil {
		return fmt.Errorf("unknown backend %q", st.Backend)
	}
	err = backend.CopyOut(ctx, st, guestPath, hostPath)
	m.TouchActivity()
	return err
}

// TouchActivity refreshes the idle-sleep deadline and records active run provenance on disk.
func (m *Manager) TouchActivity() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncPersistedStateLocked()
	now := m.now().UTC()
	m.state.LastActivityAt = &now
	m.applyActivityAttributionLocked()
	m.persistLocked()
}

func (m *Manager) applyActivityAttributionLocked() {
	if topicID := strings.TrimSpace(os.Getenv("PODGENTS_TOPIC_ID")); topicID != "" {
		m.state.LastTopicID = topicID
		m.state.LastTopicTitle = strings.TrimSpace(os.Getenv("PODGENTS_TOPIC_TITLE"))
	}
	if agentID := strings.TrimSpace(os.Getenv("PODGENTS_AGENT_ID")); agentID != "" {
		m.state.LastAgentID = agentID
		m.state.LastAgentName = strings.TrimSpace(os.Getenv("PODGENTS_AGENT_NAME"))
	}
}

// CheckIdleOnce stops the virtual desktop if it has exceeded idle_sleep_minutes with zero viewers.
func (m *Manager) CheckIdleOnce(ctx context.Context) bool {
	m.refreshConfig()
	m.mu.Lock()
	m.syncPersistedStateLocked()
	if !m.spec.Enabled || m.spec.IdleSleepMinutes <= 0 || m.state.State != v1.VirtualDesktopStateRunning {
		m.mu.Unlock()
		return false
	}
	port := m.state.StreamPort
	last := m.state.LastActivityAt
	if last == nil {
		last = m.state.StartedAt
	}
	idleMinutes := m.spec.IdleSleepMinutes
	idleLimit := time.Duration(idleMinutes) * time.Minute
	now := m.now().UTC()
	m.mu.Unlock()

	if health, ok := m.probeHealth(ctx, port); ok && health.Viewers > 0 {
		m.TouchActivity()
		return false
	}
	if last == nil || now.Sub(*last) < idleLimit {
		return false
	}
	if _, err := m.Stop(ctx); err != nil {
		m.logger.Warn("vdesktop_idle_sleep_failed", "error", err.Error())
		return false
	}
	m.logger.Info("vdesktop_idle_slept", "idle_minutes", idleMinutes)
	return true
}

// RunIdleLoop periodically checks whether a running virtual desktop should sleep.
func (m *Manager) RunIdleLoop(ctx context.Context) {
	ticker := time.NewTicker(m.idleCheckEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.CheckIdleOnce(ctx)
		}
	}
}

func (m *Manager) resolveMount(spec Spec, override string) string {
	if !spec.MountWorkspace {
		return ""
	}
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	return m.workspaceMount
}

func (m *Manager) syncPersistedStateLocked() {
	if persisted, ok := ReadState(m.dataDir); ok {
		// Preserve concurrent CLI updates written by `vdesktop` subprocesses.
		if m.state.UpdatedAt.IsZero() ||
			persisted.UpdatedAt.After(m.state.UpdatedAt) ||
			(persisted.UpdatedAt.Equal(m.state.UpdatedAt) && m.state.Backend == "" && persisted.Backend != "") {
			m.state = persisted
		}
	}
	m.syncSpecIntoStateLocked()
}

func (m *Manager) reconcileLocked(ctx context.Context, probes map[string]ProbeResult) {
	m.syncPersistedStateLocked()
	selected, supported, errReason := SelectBackend(m.goos, m.goarch, m.spec.PreferredBackend, probes)
	m.state.SupportedBackends = supported

	recoveredStale := false
	if m.state.State == v1.VirtualDesktopStatePreparing || m.state.State == v1.VirtualDesktopStateStarting {
		// Recover cleanly when a setup/prepare subprocess was terminated abruptly (for example TerminateProcess on Windows).
		if m.state.PreparingPID > 0 && !m.isPIDAliveFn(m.state.PreparingPID) {
			m.state.PreparingPID = 0
			m.state.Progress = 0
			m.state.ProgressPhase = ""
			m.state.State = idleStateFor(m.spec.Enabled)
			recoveredStale = true
		} else {
			return
		}
	}
	if !m.spec.Enabled {
		if selected == "" {
			m.state.State = v1.VirtualDesktopStateUnavailable
			m.state.ErrorReason = errReason
			m.state.CanSetup = primaryCanSetup(m.goos, m.goarch, m.spec.PreferredBackend, probes)
		} else {
			m.state.Backend = selected
			m.state.State = v1.VirtualDesktopStateOff
			m.state.ErrorReason = ""
			m.state.CanSetup = false
		}
		if recoveredStale {
			m.persistLocked()
		}
		return
	}
	if selected == "" {
		m.state.State = v1.VirtualDesktopStateUnavailable
		m.state.ErrorReason = errReason
		m.state.CanSetup = primaryCanSetup(m.goos, m.goarch, m.spec.PreferredBackend, probes)
		if recoveredStale {
			m.persistLocked()
		}
		return
	}
	m.state.CanSetup = false
	activeBackend := m.state.Backend
	if activeBackend == "" {
		activeBackend = selected
		m.state.Backend = selected
	}
	if b := m.backends[activeBackend]; b != nil && m.state.StreamPort > 0 && b.IsRunning(ctx, m.state) {
		m.state.State = v1.VirtualDesktopStateRunning
		m.state.ErrorReason = ""
		if recoveredStale {
			m.persistLocked()
		}
		return
	}
	m.clearRuntimeFieldsLocked()
	m.state.Backend = selected
	if m.state.State != v1.VirtualDesktopStateError || m.state.ErrorReason == "setup_failed" {
		m.state.State = v1.VirtualDesktopStateSleeping
		m.state.ErrorReason = ""
		m.state.ErrorDetail = ""
	}
	if recoveredStale {
		m.persistLocked()
	}
}

func (m *Manager) syncSpecIntoStateLocked() {
	m.state.Enabled = m.spec.Enabled
	m.state.PreferredBackend = m.spec.PreferredBackend
	m.state.Resolution = m.spec.Resolution
	m.state.Profile = m.spec.Profile
	m.state.IdleSleepMinutes = m.spec.IdleSleepMinutes
	m.state.MountWorkspace = m.spec.MountWorkspace
	m.state.Image = m.spec.Image
}

func (m *Manager) clearRuntimeFieldsLocked() {
	m.state.StreamPort = 0
	m.state.StreamToken = ""
	m.state.Display = ""
	m.state.PID = 0
	m.state.PreparingPID = 0
	m.state.AuxPIDs = nil
	m.state.DBusAddress = ""
	m.state.ATSPIAddress = ""
	m.state.InstanceID = ""
	m.state.RunningImage = ""
	m.state.ImageDigest = ""
	m.state.StartedAt = nil
}

func (m *Manager) persistLocked() {
	m.state.UpdatedAt = m.now().UTC()
	if m.dataDir != "" {
		if err := WriteState(m.dataDir, m.state); err != nil {
			m.logger.Warn("vdesktop_state_write_failed", "error", err.Error())
		}
	}
}

func idleStateFor(enabled bool) string {
	if enabled {
		return v1.VirtualDesktopStateSleeping
	}
	return v1.VirtualDesktopStateOff
}

func clampPercent(p int) int {
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}
