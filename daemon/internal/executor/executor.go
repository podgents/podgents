package executor

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/draingate"
	"github.com/podgents/podgents/daemon/internal/tools"
	"github.com/podgents/podgents/daemon/internal/workspace"
)

// Stable failure reason codes: the UI localizes by code rather than parsing free text;
// free text is diagnostic only. New codes must also be documented in the controlplane
// docs and the failure fields in docs/ARCHITECTURE.md#4-contracts.
const (
	ReasonToolStartFailed         = "tool_start_failed"
	ReasonToolNotAvailable        = "tool_not_available"
	ReasonWorkdirTooLong          = "workdir_too_long"
	ReasonToolExited              = "tool_exited"
	ReasonToolTimeout             = "tool_timeout"
	ReasonMcpUnreachable          = "mcp_unreachable"
	ReasonMcpUnauthorized         = "mcp_unauthorized"
	ReasonMcpUnavailable          = "mcp_unavailable"
	ReasonMcpTransportUnsupported = "mcp_transport_unsupported"
	ReasonMcpEndpointInvalid      = "mcp_endpoint_invalid"
	ReasonMcpConfigConflict       = "mcp_config_conflict"
	// ReasonToolIdleTimeout is set by the idle watchdog when the tool produces no output.
	// Distinct from tool_timeout: one means silence, the other means the budget was exceeded.
	ReasonToolIdleTimeout = "tool_idle_timeout"
	ReasonQuotaExceeded   = "quota_exceeded"
	ReasonRateLimited     = "rate_limited"
	ReasonAuthExpired     = "auth_expired"
	ReasonContextOverflow = "context_overflow"
	ReasonStaleSession    = "stale_session"
)

// ControlPlane is the minimal control-plane protocol the executor needs
// (*controlplane.Client implements it).
type ControlPlane interface {
	ClaimRun(ctx context.Context, request v1.RunClaimRequest) (v1.RunClaimResponse, error)
	RenewRunLease(ctx context.Context, runID string, request v1.RunLeaseRenewRequest) (v1.RunLeaseRenewResponse, error)
	StartRun(ctx context.Context, runID string, request v1.RunStartedRequest) (v1.RunStartedResponse, error)
	ReportProgress(ctx context.Context, runID string, request v1.RunProgressRequest) error
	ListRunInputs(ctx context.Context, runID string) ([]v1.RunInput, error)
	ConsumeRunInput(ctx context.Context, runID, workID string) error
	ReportRunResult(ctx context.Context, runID string, request v1.RunResultRequest) (v1.RunResultResponse, error)
	ReconcileRun(ctx context.Context, runID string, request v1.RunReconcileRequest) (v1.RunReconcileResponse, error)
	// Control checks whether the run was asked to cancel; OpenAttachment fetches an attachment's contents.
	Control(ctx context.Context, runID, attemptID string) (v1.RunControlResponse, error)
	OpenAttachment(ctx context.Context, runID, fileID string) (io.ReadCloser, string, error)
	// AppendRunLogs uploads runtime log chunks in batches; best effort, never blocks run completion.
	AppendRunLogs(ctx context.Context, runID string, request v1.RunLogAppendRequest) error
}

// Options holds executor parameters.
type Options struct {
	// DaemonInstance is this process's stable identity, used for leases and reconciliation.
	DaemonInstance string
	Capacity       int
	// PollInterval is the reclaim interval when no work is available.
	PollInterval time.Duration
	// InputPollInterval is the poll interval for inputs appended during a run.
	InputPollInterval time.Duration
	// RenewFraction sets renewal frequency: 1/RenewFraction of the lease duration.
	RenewFraction int
	// ResultRetryWindow bounds how long a result is kept locally and resubmitted. After it, the
	// local record is kept but automatic retry stops (a retention limit, not a discard). It must
	// far exceed any deploy or outage window.
	ResultRetryWindow time.Duration
	// RunTimeout is the hard limit for a single agent run; 0 means unlimited (ends when the
	// tool exits or cancellation is requested). Not an HTTP timeout: see config.ToolTimeout.
	RunTimeout time.Duration
	// IdleTimeout is the fallback for a totally silent tool: no events for this long counts as
	// a hang. It measures silence, not duration: a slow but active call (full build, large
	// clone) keeps emitting events and is not interrupted, so it can far exceed RunTimeout.
	// 0 disables the fallback.
	IdleTimeout time.Duration
	// LogDir is the directory for raw tool logs.
	LogDir string
	// ControlPollInterval is the cancel-check interval; 0 uses the default (2s).
	ControlPollInterval time.Duration
	// McpDir is the per-run MCP config directory for file-based tools; empty means a sibling of LogDir.
	McpDir string
	// CLIPath is the podgents CLI location. Agents use the same entry point as users: its
	// directory is prepended to the tool's PATH and credentials go through the CLI's own env.
	// Empty resolves from PATH; if unresolved only credentials are injected, without pretending
	// platform capabilities are available.
	CLIPath string
	// DataDir is the daemon data directory used for managed built-in tool binaries.
	DataDir string
	// ConfigPath is the daemon.yaml path passed to optional local helpers like vdesktop.
	ConfigPath string
	// DisableRunClaims pauses agent run claiming while keeping other daemon workers alive
	// (used when capacity is set to 0 for a dedicated virtual desktop host).
	DisableRunClaims bool
	// VirtualDesktopEnabled reports whether the optional isolated Linux virtual desktop is enabled.
	VirtualDesktopEnabled func() bool
	// ShimDir is the platform git shim directory; empty means git clone is not intercepted.
	ShimDir string
	// RealGit is the real git executable the shim uses for non-clone subcommands.
	RealGit string
	// RealAgentDesktop is the real agent-desktop executable invoked by the foreground approval shim.
	RealAgentDesktop string
	// RealAgentBrowser is the real agent-browser executable invoked by the headed browser approval shim.
	RealAgentBrowser string
	// RuntimeHome stores per-Agent tool homes for the bundled-Pi runtimes; empty disables injecting the
	// workspace model endpoint.
	RuntimeHome string
	// BundledTools are executables the host ships instead of installing them (the desktop app's
	// Pi). A run on the local runtime uses these; machine runs keep the user's own copy.
	BundledTools map[tools.Tool]string
	// NoUserSkills keeps the desktop app's Pi runs away from the user's own skill directories;
	// only the materialized workspace skills are loaded explicitly.
	NoUserSkills bool
	Logger       *slog.Logger
	// Gate is the pre-upgrade drain gate: when paused, no new work is claimed; in-flight work finishes.
	Gate *draingate.Gate
	// Version is this process's version, used only for diagnostics (below-minimum warnings).
	Version string
}

// Executor drives execution for all workspaces on this machine
// (one instance per workspace, each with its own machine credentials).
type Executor struct {
	workspaceID string
	client      ControlPlane
	engine      Engine
	store       *Store
	layout      workspace.Layout
	opts        Options
	// belowMinWarnedAt throttles the below-minimum-version log (unix seconds).
	belowMinWarnedAt atomic.Int64
	// desktopCursor guards the agent cursor overlay: it is switched on once the CLI reports a draw.
	desktopCursorMu sync.Mutex
	desktopCursorOn bool
}

// New constructs an executor.
func New(client ControlPlane, engine Engine, store *Store, layout workspace.Layout, opts Options) *Executor {
	if opts.Capacity <= 0 {
		opts.Capacity = 1
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 5 * time.Second
	}
	if opts.InputPollInterval <= 0 {
		opts.InputPollInterval = 2 * time.Second
	}
	if opts.RenewFraction <= 0 {
		opts.RenewFraction = 3
	}
	if opts.ResultRetryWindow <= 0 {
		opts.ResultRetryWindow = 7 * 24 * time.Hour
	}
	if opts.RunTimeout < 0 {
		opts.RunTimeout = 0
	}
	if opts.IdleTimeout < 0 {
		opts.IdleTimeout = defaultIdleTimeout
	}
	if opts.ControlPollInterval <= 0 {
		opts.ControlPollInterval = controlPollInterval
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.CLIPath == "" {
		// The daemon binary is the CLI: prefer it so Agents call the version that is running, and fall back
		// to a PATH entry only when the running binary cannot be resolved.
		if self, err := os.Executable(); err == nil {
			opts.CLIPath = self
		} else if resolved, err := exec.LookPath("podgents"); err == nil {
			opts.CLIPath = resolved
		}
	}
	return &Executor{
		client: client, engine: engine, store: store, layout: layout, opts: opts,
	}
}

// Run blocks in the claim and result-resubmit loop until ctx is cancelled.
func (e *Executor) Run(ctx context.Context) error {
	e.recoverLocalAttempts(ctx)
	if e.opts.DisableRunClaims {
		e.submitPending(ctx)
		<-ctx.Done()
		return nil
	}
	slots := make(chan struct{}, e.opts.Capacity)
	var workers sync.WaitGroup
	defer workers.Wait()

	// Claim failures back off exponentially: an unreachable control plane should not log every
	// 5 seconds or turn retries into a hot loop.
	claimFailures := 0
	claimTimer := time.NewTimer(e.opts.PollInterval)
	defer claimTimer.Stop()
	submitTicker := time.NewTicker(e.opts.PollInterval)
	defer submitTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-claimTimer.C:
			_, err := e.claimOnce(ctx, slots, &workers)
			delay := e.opts.PollInterval
			if err != nil {
				claimFailures++
				delay = retryDelay(e.opts.PollInterval, claimFailures, maxClaimBackoff)
			} else {
				claimFailures = 0
			}
			claimTimer.Reset(delay)
		case <-submitTicker.C:
			e.submitPending(ctx)
		}
	}
}

// Maximum claim backoff.
const maxClaimBackoff = time.Minute

// claimOnce tries to claim one unit of work and runs it in the background. A local semaphore
// enforces capacity first; the control plane validates again.
//
// The gate is taken before the claim request: the request itself counts as in-flight work,
// otherwise an activation flow could see "idle" the moment the lease returns and restart,
// interrupting a just-claimed run into an unknown result.
func (e *Executor) claimOnce(ctx context.Context, slots chan struct{}, workers *sync.WaitGroup) (bool, error) {
	gateHeld := false
	if e.opts.Gate != nil {
		if !e.opts.Gate.Enter() {
			return false, nil
		}
		gateHeld = true
	}
	select {
	case slots <- struct{}{}:
	default:
		if gateHeld {
			e.opts.Gate.Exit()
		}
		return false, nil
	}
	claimed := false
	defer func() {
		if !claimed {
			<-slots
			if gateHeld {
				e.opts.Gate.Exit()
			}
		}
	}()
	response, err := e.client.ClaimRun(ctx, v1.RunClaimRequest{
		DaemonInstance: e.opts.DaemonInstance, Capacity: e.opts.Capacity,
	})
	if err != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		e.logger().Warn("claim_failed", "error", err.Error())
		return false, err
	}
	if response.Lease == nil {
		// Log an actionable (throttled) line when blocked by the minimum version; otherwise the
		// machine looks online but idle with no clue in the control plane.
		if response.Reason == v1.ClaimReasonBelowMinVersion {
			e.warnBelowMinVersion()
		}
		return false, nil
	}
	lease := response.Lease
	claimed = true
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer func() { <-slots }()
		if gateHeld {
			defer e.opts.Gate.Exit()
		}
		if err := e.runLease(ctx, lease); err != nil && ctx.Err() == nil {
			e.logger().Error("run_failed_locally", "error", err.Error(), "run_id", lease.RunID)
		}
	}()
	return true, nil
}

func (e *Executor) logger() *slog.Logger { return e.opts.Logger }

// belowMinWarnInterval throttles the "below minimum version, claiming stopped" log:
// heartbeat and claim loops run every few seconds, so the reason need not repeat each time.
const belowMinWarnInterval = 10 * time.Minute

func (e *Executor) warnBelowMinVersion() {
	now := time.Now()
	if last := e.belowMinWarnedAt.Load(); last > 0 && now.Unix()-last < int64(belowMinWarnInterval.Seconds()) {
		return
	}
	e.belowMinWarnedAt.Store(now.Unix())
	e.logger().Warn("claim_blocked_daemon_below_min_version",
		"detail", "本机 Daemon 版本低于控制端要求的下限，已停止领取新工作；升级后自动恢复",
		"version", e.opts.Version)
}
