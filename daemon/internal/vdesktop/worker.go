package vdesktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

// PoolControlPlane is the subset of controlplane.Client used by PoolWorker.
type PoolControlPlane interface {
	ClaimVDesktopCommand(ctx context.Context, wait time.Duration) (*v1.VirtualDesktopCommand, error)
	DownloadVDesktopPayload(ctx context.Context, commandID string) (io.ReadCloser, error)
	UploadVDesktopPayload(ctx context.Context, commandID string, body io.Reader, size int64) error
	PostVDesktopResult(ctx context.Context, commandID string, res v1.VirtualDesktopCommandResult) error
}

// PoolWorkerOptions tunes the daemon-side virtual desktop pool command worker.
type PoolWorkerOptions struct {
	WorkspaceID    string
	Manager        *PoolManager
	Gate           *draingate.Gate
	Logger         *slog.Logger
	MaxConcurrency int
	ClaimWait      time.Duration
	MaxStdoutBytes int
	MaxStderrBytes int
	MaxCopyBytes   int64
}

// PoolWorker maintains concurrent outbound long-poll loops claiming remote virtual desktop commands
// from the control plane and executing them against PoolManager.
type PoolWorker struct {
	client PoolControlPlane
	opts   PoolWorkerOptions
}

// NewPoolWorker constructs a worker bound to one workspace registration.
func NewPoolWorker(client PoolControlPlane, opts PoolWorkerOptions) *PoolWorker {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.MaxConcurrency <= 0 {
		opts.MaxConcurrency = 8
	}
	if opts.ClaimWait <= 0 {
		opts.ClaimWait = 25 * time.Second
	}
	if opts.MaxStdoutBytes <= 0 {
		opts.MaxStdoutBytes = DefaultMaxExecStdoutBytes
	}
	if opts.MaxStderrBytes <= 0 {
		opts.MaxStderrBytes = DefaultMaxExecStderrBytes
	}
	if opts.MaxCopyBytes <= 0 {
		opts.MaxCopyBytes = DefaultMaxCopyBytes
	}
	return &PoolWorker{client: client, opts: opts}
}

// Run blocks until ctx is canceled, serving up to MaxConcurrency commands in parallel.
func (w *PoolWorker) Run(ctx context.Context) error {
	if w.opts.Manager == nil {
		return nil
	}
	var wg sync.WaitGroup
	for i := 0; i < w.opts.MaxConcurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.claimLoop(ctx)
		}()
	}
	wg.Wait()
	return nil
}

func (w *PoolWorker) claimLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		if w.opts.Gate != nil && w.opts.Gate.Paused() {
			sleepContext(ctx, 500*time.Millisecond)
			continue
		}
		cmd, err := w.client.ClaimVDesktopCommand(ctx, w.opts.ClaimWait)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if controlplane.IsMachineRevoked(err) || controlplane.IsMachineCredentialExpired(err) {
				return
			}
			w.opts.Logger.Debug("vdesktop_pool_claim_failed", "workspace_id", w.opts.WorkspaceID, "error", err.Error())
			sleepContext(ctx, 2*time.Second)
			continue
		}
		if cmd == nil || cmd.ID == "" {
			continue
		}
		w.handleCommand(ctx, *cmd)
	}
}

func (w *PoolWorker) handleCommand(parent context.Context, cmd v1.VirtualDesktopCommand) {
	if w.opts.Gate != nil {
		if !w.opts.Gate.Enter() {
			w.reportResult(cmd.ID, v1.VirtualDesktopCommandResult{
				OK:          false,
				ExitCode:    1,
				ErrorCode:   "daemon_draining",
				ErrorDetail: "machine daemon is updating",
			})
			return
		}
		defer w.opts.Gate.Exit()
	}

	timeout := commandTimeout(cmd.Action, cmd.TimeoutSeconds)
	execCtx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	var result v1.VirtualDesktopCommandResult
	switch cmd.Action {
	case v1.VirtualDesktopCmdEnsureStarted:
		if cmd.Spec == nil {
			result = errResult("invalid_spec", "desktop spec is required")
		} else {
			st, err := w.opts.Manager.EnsureStarted(execCtx, w.opts.WorkspaceID, cmd.DesktopID, *cmd.Spec)
			if err != nil {
				code := st.ErrorReason
				if code == "" {
					code = "start_failed"
				}
				result = v1.VirtualDesktopCommandResult{
					OK:          false,
					ExitCode:    1,
					State:       st.State,
					ErrorCode:   code,
					ErrorDetail: err.Error(),
				}
			} else {
				result = v1.VirtualDesktopCommandResult{OK: true, ExitCode: 0, State: st.State}
			}
		}
	case v1.VirtualDesktopCmdExec:
		var stdinBytes []byte
		if cmd.StdinBase64 != "" {
			decoded, err := base64.StdEncoding.DecodeString(cmd.StdinBase64)
			if err != nil {
				result = errResult("invalid_stdin", "invalid base64 stdin payload")
				break
			}
			stdinBytes = decoded
		}
		out, err := w.opts.Manager.Exec(execCtx, w.opts.WorkspaceID, cmd.DesktopID, cmd.Spec, cmd.Argv, cmd.WorkDir, cmd.Env, stdinBytes, w.opts.MaxStdoutBytes, w.opts.MaxStderrBytes)
		result = v1.VirtualDesktopCommandResult{
			OK:           err == nil,
			ExitCode:     out.ExitCode,
			Truncated:    out.Truncated,
			State:        v1.VirtualDesktopStateRunning,
			StdoutBase64: base64.StdEncoding.EncodeToString(out.Stdout),
			StderrBase64: base64.StdEncoding.EncodeToString(out.Stderr),
		}
		if err != nil {
			result.ErrorCode = "exec_failed"
			result.ErrorDetail = err.Error()
		}
	case v1.VirtualDesktopCmdCopyIn:
		body, err := w.client.DownloadVDesktopPayload(execCtx, cmd.ID)
		if err != nil {
			result = errResult("payload_download_failed", err.Error())
			break
		}
		written, copyErr := w.opts.Manager.CopyIn(execCtx, w.opts.WorkspaceID, cmd.DesktopID, cmd.Spec, cmd.GuestPath, body, w.opts.MaxCopyBytes)
		_ = body.Close()
		if copyErr != nil {
			result = errResult("copy_in_failed", copyErr.Error())
		} else {
			result = v1.VirtualDesktopCommandResult{
				OK:        true,
				ExitCode:  0,
				State:     v1.VirtualDesktopStateRunning,
				SizeBytes: written,
			}
		}
	case v1.VirtualDesktopCmdCopyOut:
		var buf bytes.Buffer
		written, copyErr := w.opts.Manager.CopyOut(execCtx, w.opts.WorkspaceID, cmd.DesktopID, cmd.Spec, cmd.GuestPath, &buf, w.opts.MaxCopyBytes)
		if copyErr != nil {
			result = errResult("copy_out_failed", copyErr.Error())
			break
		}
		if upErr := w.client.UploadVDesktopPayload(execCtx, cmd.ID, bytes.NewReader(buf.Bytes()), written); upErr != nil {
			result = errResult("payload_upload_failed", upErr.Error())
			break
		}
		result = v1.VirtualDesktopCommandResult{
			OK:        true,
			ExitCode:  0,
			State:     v1.VirtualDesktopStateRunning,
			SizeBytes: written,
		}
	case v1.VirtualDesktopCmdStop:
		st, err := w.opts.Manager.Stop(execCtx, w.opts.WorkspaceID, cmd.DesktopID)
		if err != nil {
			result = errResult("stop_failed", err.Error())
			result.State = st.State
		} else {
			result = v1.VirtualDesktopCommandResult{OK: true, ExitCode: 0, State: st.State}
		}
	case v1.VirtualDesktopCmdReset:
		st, err := w.opts.Manager.Reset(execCtx, w.opts.WorkspaceID, cmd.DesktopID)
		if err != nil {
			result = errResult("reset_failed", err.Error())
			result.State = st.State
		} else {
			result = v1.VirtualDesktopCommandResult{OK: true, ExitCode: 0, State: st.State}
		}
	case v1.VirtualDesktopCmdRemove:
		if err := w.opts.Manager.Remove(execCtx, w.opts.WorkspaceID, cmd.DesktopID); err != nil {
			result = errResult("remove_failed", err.Error())
		} else {
			result = v1.VirtualDesktopCommandResult{OK: true, ExitCode: 0, State: v1.VirtualDesktopStateOff}
		}
	default:
		result = errResult("unknown_action", fmt.Sprintf("unsupported virtual desktop action %q", cmd.Action))
	}

	w.reportResult(cmd.ID, result)
}

func (w *PoolWorker) reportResult(commandID string, res v1.VirtualDesktopCommandResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := w.client.PostVDesktopResult(ctx, commandID, res); err != nil {
		w.opts.Logger.Warn("vdesktop_pool_result_failed", "command_id", commandID, "error", err.Error())
	}
}

func errResult(code, detail string) v1.VirtualDesktopCommandResult {
	return v1.VirtualDesktopCommandResult{
		OK:          false,
		ExitCode:    1,
		ErrorCode:   code,
		ErrorDetail: detail,
	}
}

func commandTimeout(action string, requestedSeconds int) time.Duration {
	if action == v1.VirtualDesktopCmdEnsureStarted {
		if requestedSeconds >= 10 && requestedSeconds <= 600 {
			return time.Duration(requestedSeconds) * time.Second
		}
		return 10 * time.Minute
	}
	if requestedSeconds >= 5 && requestedSeconds <= 300 {
		return time.Duration(requestedSeconds) * time.Second
	}
	return 2 * time.Minute
}

func sleepContext(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
