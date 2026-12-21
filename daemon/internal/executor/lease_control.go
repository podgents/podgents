package executor

import (
	"context"
	"fmt"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// startRun reports that execution has begun. When the control plane is temporarily
// unreachable it retries with second-scale backoff: a deploy window is tens of seconds, and
// failing an attempt over one handshake loses the execution and wastes a retry budget.
// Deterministic rejections and lease verdicts are not retried; the caller classifies them.
func (e *Executor) startRun(ctx context.Context, lease *v1.RunLease,
	request v1.RunStartedRequest) (v1.RunStartedResponse, error) {
	var err error
	for attempt := 1; attempt <= startRetryAttempts; attempt++ {
		var response v1.RunStartedResponse
		if response, err = e.client.StartRun(ctx, lease.RunID, request); err == nil {
			return response, nil
		}
		if ctx.Err() != nil || controlplane.IsRejected(err) ||
			controlplane.ErrLeaseLost(err) || controlplane.ErrAttemptSuperseded(err) {
			return response, err
		}
		if attempt == startRetryAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return response, err
		case <-time.After(renewRetryDelay(attempt)):
		}
	}
	return v1.RunStartedResponse{}, err
}

// renewLease renews once. On failure the caller distinguishes "unreachable" from "lease
// truly gone": the first keeps running, the second reconciles first.
func (e *Executor) renewLease(ctx context.Context, lease *v1.RunLease) (v1.RunLeaseRenewResponse, error) {
	return e.client.RenewRunLease(ctx, lease.RunID, v1.RunLeaseRenewRequest{
		AttemptID: lease.AttemptID, DaemonInstance: e.opts.DaemonInstance,
	})
}

// renewRetryDelay returns the renew backoff: 2s, 4s, 8s… capped at renewRetryMax.
// Retrying starts at seconds because a delayed renew can miss the whole lease.
func renewRetryDelay(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	delay := renewRetryBase
	for index := 1; index < failures && delay < renewRetryMax; index++ {
		delay *= 2
	}
	if delay > renewRetryMax {
		delay = renewRetryMax
	}
	return delay
}

// reconcileRunning reconciles with the fact that we are still running; the control plane
// returns the only allowed action.
func (e *Executor) reconcileRunning(ctx context.Context, lease *v1.RunLease) (v1.RunReconcileResponse, error) {
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return e.client.ReconcileRun(checkCtx, lease.RunID, v1.RunReconcileRequest{
		AttemptID: lease.AttemptID, DaemonInstance: e.opts.DaemonInstance,
		ProcessState: "running",
	})
}

// resetRenewTicker schedules the next renewal from the server-provided expiry.
func resetRenewTicker(ticker *time.Ticker, expiresAt time.Time, fraction int, fallback time.Duration) {
	remaining := fallback
	if !expiresAt.IsZero() && fraction > 0 {
		if next := time.Until(expiresAt) / time.Duration(fraction); next > time.Second {
			remaining = next
		}
	}
	if remaining <= 0 {
		remaining = time.Second
	}
	ticker.Reset(remaining)
}

// Fixed cadences for cancellation: it is discovered by control-plane polling, and output is
// reported on a cadence.
const (
	// controlPollInterval is how often the executor asks whether to cancel: fast enough to feel
	// immediate, without hammering the control plane for every run.
	controlPollInterval = 2 * time.Second
	// renewRetryBase/renewRetryMax bound the renew backoff. Control-plane deploys, proxy
	// restarts and network jitter all look like seconds of unreachability; starting at 2s and
	// capping at 8s keeps retrying well before lease expiry instead of waiting a full cycle.
	renewRetryBase = 2 * time.Second
	renewRetryMax  = 8 * time.Second
	// idlePollInterval is the idle watchdog's check cadence.
	idlePollInterval = 30 * time.Second
	// startRetryAttempts is the number of start-report attempts: with renewRetryDelay it covers
	// about 14 seconds, enough to span a control-plane deploy; longer is left to scheduler retries.
	startRetryAttempts = 4
	// defaultIdleTimeout is the idle watchdog's default budget: a legitimate but quiet long step
	// (installing deps, full test run, reading a large repo) must not be mistaken for a hang.
	defaultIdleTimeout = 2 * time.Hour
)

// stopReason is why an attempt is wrapping up. It decides only how to settle, independent of
// control-plane reachability: reachability changes must not become a terminal state.
type stopReason int

const (
	// stopNone means still progressing.
	stopNone stopReason = iota
	// stopCancelled is user cancellation; it outranks other reasons.
	stopCancelled
	// stopSettle means the control plane ended this attempt and awaits the local result: settle and report.
	stopSettle
	// stopIdle means the tool produced no output for a long time; settle as a hang.
	stopIdle
	// stopLeaseLost means the control plane says the lease is no longer ours (superseded or
	// already settled): stop progressing and add no new side effects.
	stopLeaseLost
)

// cancelRequested asks the control plane whether this run was cancelled. A failed query counts
// as "not cancelled" and is retried next tick: cancellation is no failure path, so one network
// blip must not kill the run.
func (e *Executor) cancelRequested(ctx context.Context, lease *v1.RunLease) (bool, error) {
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := e.client.Control(checkCtx, lease.RunID, lease.AttemptID)
	if err != nil {
		return false, err
	}
	return response.CancelRequested || response.RunState == string(v1.RunCancelled), nil
}

// formatIdleHangDetail formats the human-readable idle timeout summary with the last output timestamp.
func formatIdleHangDetail(lastActivity time.Time) string {
	if lastActivity.IsZero() {
		lastActivity = time.Now()
	}
	return fmt.Sprintf("疑似命令挂死，最后输出于 %s", lastActivity.Local().Format("2006-01-02 15:04:05"))
}

// stopSession closes input and terminates the tool process tree. It snapshots descendants
// before closing stdin so children that escape the process group cannot reparent before tracking.
func (e *Executor) stopSession(session Session, runID string) {
	pid := session.PID()
	var (
		rootToken string
		snapshot  []processInfo
	)
	if pid > 0 {
		rootToken, _ = processStartToken(pid)
		snapshot = snapshotProcessTree(pid, rootToken)
	}
	_ = session.CloseInput()
	if pid > 0 {
		if err := terminateCapturedProcessTree(pid, rootToken, snapshot); err != nil {
			e.logger().Warn("cancel_terminate_failed", "run_id", runID, "error", err.Error())
		}
	}
}
