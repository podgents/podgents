// Package terminal runs interactive shell sessions claimed by the Daemon: a login shell on the
// machine itself, or a kubectl exec inside a cluster pod.
//
// The server owns authorization and session lifetime; this package only starts the process,
// moves terminal bytes and reports the exit status. Cluster credentials arrive in the claim
// response and are written to a 0600 kubeconfig for the lifetime of the pod process.
package terminal

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

// ControlPlane is the subset of the control-plane client the terminal worker uses.
type ControlPlane interface {
	ClaimShell(ctx context.Context, wait time.Duration) (*controlplane.ShellSession, error)
	ShellInput(ctx context.Context, sessionID string, after int64, wait time.Duration) (controlplane.ShellInput, error)
	PostShellOutput(ctx context.Context, sessionID string, frames []controlplane.ShellFrame) (controlplane.ShellOutputAck, error)
	PostShellExit(ctx context.Context, sessionID string, exitCode int, errorCode, detail string) error
}

// Options configure the terminal worker.
type Options struct {
	// DataDir holds the temporary directory for pod kubeconfigs (0700).
	DataDir string
	Logger  *slog.Logger
	// Gate pauses new claims during a daemon update; running terminals keep going.
	Gate *draingate.Gate
	// MaxSessions is how many claim loops run in parallel.
	MaxSessions int
	// ClaimWait is the long-poll hold time for new sessions.
	ClaimWait time.Duration
	// KubectlPath overrides kubectl discovery; empty searches PATH and k3s locations.
	KubectlPath string
	// Now is injectable for tests.
	Now func() time.Time
}

// Worker claims and runs terminal sessions for one workspace registration.
type Worker struct {
	client ControlPlane
	opts   Options
}

// New constructs a terminal worker.
func New(client ControlPlane, opts Options) *Worker {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.MaxSessions <= 0 {
		opts.MaxSessions = 4
	}
	if opts.ClaimWait <= 0 {
		opts.ClaimWait = 20 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Worker{client: client, opts: opts}
}

// Run blocks until ctx is canceled, keeping MaxSessions claim loops alive.
func (w *Worker) Run(ctx context.Context) error {
	var group sync.WaitGroup
	for index := 0; index < w.opts.MaxSessions; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			w.claimLoop(ctx)
		}()
	}
	group.Wait()
	return nil
}

func (w *Worker) claimLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		if w.opts.Gate != nil && w.opts.Gate.Paused() {
			// A daemon update drains running tools; terminals also stop starting new processes.
			w.sleep(ctx, 500*time.Millisecond)
			continue
		}
		claim, err := w.client.ClaimShell(ctx, w.opts.ClaimWait)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.opts.Logger.Warn("terminal_claim_failed", "error", err.Error())
			w.sleep(ctx, 2*time.Second)
			continue
		}
		if claim == nil {
			continue
		}
		w.runSession(ctx, *claim)
	}
}

// runSession starts one shell process, streams it and reports the exit status.
func (w *Worker) runSession(ctx context.Context, session controlplane.ShellSession) {
	logger := w.opts.Logger.With("session_id", session.ID, "target", session.Target)
	if w.opts.Gate != nil {
		if !w.opts.Gate.Enter() {
			logger.Info("terminal_draining_rejected")
			reportCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = w.client.PostShellExit(reportCtx, session.ID, 1, "daemon_draining", "machine daemon is updating")
			return
		}
		defer w.opts.Gate.Exit()
	}
	launch, err := w.buildLaunch(session)
	if err != nil {
		logger.Warn("terminal_launch_failed", "error", err.Error())
		_ = w.client.PostShellExit(context.Background(), session.ID, 1, "launch_failed", err.Error())
		return
	}
	defer launch.cleanup()
	process, err := startProcess(launch.command, session.TTY, session.Cols, session.Rows, launch.env)
	if err != nil {
		logger.Warn("terminal_start_failed", "error", err.Error())
		_ = w.client.PostShellExit(context.Background(), session.ID, 1, "start_failed", err.Error())
		return
	}
	logger.Info("terminal_started", "tty", session.TTY)
	defer process.close()

	outputCtx, stopOutput := context.WithCancel(ctx)
	defer stopOutput()

	outputs := make(chan controlplane.ShellFrame, 64)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		w.postOutput(outputCtx, session.ID, outputs, logger)
	}()

	var readers sync.WaitGroup
	readers.Add(1)
	go pumpOutput(outputCtx, writerDone, process.stdout, "stdout", outputs, &readers)
	if process.stderr != nil {
		readers.Add(1)
		go pumpOutput(outputCtx, writerDone, process.stderr, "stderr", outputs, &readers)
	}
	readersDone := make(chan struct{})
	go func() {
		readers.Wait()
		close(readersDone)
	}()

	inputCtx, stopInput := context.WithCancel(ctx)
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		w.pumpInput(inputCtx, session.ID, process, logger)
	}()

	// Terminate the shell process promptly when the daemon shuts down.
	processDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			process.terminate()
		case <-processDone:
		}
	}()

	// Observe the primary shell's exit independently of pipe/PTY EOF so a descendant holding
	// inherited stdout/stderr/TTY fds cannot pin the session or drain gate indefinitely.
	waitErr := process.command.Wait()
	process.markExited()
	close(processDone)
	stopInput()

	drained := waitForChannel(readersDone, outputDrainGrace)
	if !drained {
		process.reapDescendants()
		drained = waitForChannel(readersDone, outputDrainHardLimit)
	}
	if drained {
		close(outputs)
	} else {
		stopOutput()
	}
	<-writerDone
	select {
	case <-inputDone:
	case <-time.After(2 * time.Second):
		// The input long-poll is canceled above; this only prevents a stuck transport from
		// delaying the exit report forever.
	}

	code := exitCode(waitErr)
	errorCode, detail := "", ""
	if waitErr != nil && code == 0 {
		errorCode, detail = "exit_unavailable", waitErr.Error()
	}
	reportCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.client.PostShellExit(reportCtx, session.ID, code, errorCode, detail); err != nil {
		logger.Warn("terminal_exit_report_failed", "error", err.Error())
	}
	logger.Info("terminal_finished", "exit_code", code)
}

// pumpOutput forwards process output to the batching POST loop without blocking after cancellation.
func pumpOutput(ctx context.Context, writerDone <-chan struct{}, reader interface{ Read([]byte) (int, error) }, stream string, out chan<- controlplane.ShellFrame, group *sync.WaitGroup) {
	defer group.Done()
	buffer := make([]byte, 16<<10)
	for {
		count, err := reader.Read(buffer)
		if count > 0 {
			payload := make([]byte, count)
			copy(payload, buffer[:count])
			select {
			case out <- controlplane.ShellFrame{Stream: stream, Payload: payload}:
			case <-ctx.Done():
				return
			case <-writerDone:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// postOutput batches frames to one request per ~16ms or 32KiB, retrying backpressure and
// transient failures. Terminal output must not be dropped, so a batch is retried until stored.
func (w *Worker) postOutput(ctx context.Context, sessionID string, frames <-chan controlplane.ShellFrame, logger *slog.Logger) {
	batch := make([]controlplane.ShellFrame, 0, 64)
	bytes := 0
	flush := func() {
		if len(batch) == 0 {
			return
		}
		attempts := 0
		for {
			ack, err := w.client.PostShellOutput(ctx, sessionID, batch)
			if err == nil && (ack.Accepted || ack.State == "closed") {
				batch = batch[:0]
				bytes = 0
				return
			}
			if ctx.Err() != nil {
				return
			}
			attempts++
			// A terminal that already ended must still report its exit; after a bounded number
			// of retries the remaining output is dropped instead of blocking the session forever.
			if attempts >= 10 {
				logger.Warn("terminal_output_dropped", "frames", len(batch))
				batch = batch[:0]
				bytes = 0
				return
			}
			if err != nil {
				logger.Warn("terminal_output_failed", "error", err.Error())
				w.sleep(ctx, 500*time.Millisecond)
				continue
			}
			delay := time.Duration(ack.RetryAfterMS) * time.Millisecond
			if delay <= 0 {
				delay = 50 * time.Millisecond
			}
			w.sleep(ctx, delay)
		}
	}
	timer := time.NewTimer(16 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case frame, ok := <-frames:
			if !ok {
				flush()
				return
			}
			batch = append(batch, frame)
			bytes += len(frame.Payload)
			if bytes >= 32<<10 || len(batch) >= 64 {
				flush()
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(16 * time.Millisecond)
			}
		case <-timer.C:
			flush()
			timer.Reset(16 * time.Millisecond)
		}
	}
}

// pumpInput applies gateway frames until the session closes or the process exits.
func (w *Worker) pumpInput(ctx context.Context, sessionID string, process *shellProcess, logger *slog.Logger) {
	var after int64
	for {
		result, err := w.client.ShellInput(ctx, sessionID, after, 20*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Warn("terminal_input_failed", "error", err.Error())
			w.sleep(ctx, 500*time.Millisecond)
			continue
		}
		for _, frame := range result.Frames {
			after = frame.Seq
			switch frame.Stream {
			case "stdin":
				if _, err := process.stdin.Write(frame.Payload); err != nil {
					return
				}
			case "resize":
				if process.supportsResize {
					cols, rows, ok := parseSize(frame.Payload)
					if ok {
						process.resize(cols, rows)
					}
				}
			case "eof":
				if process.supportsResize {
					// On a PTY the canonical end-of-input is Ctrl-D, not closing the master.
					if _, err := process.stdin.Write([]byte{4}); err != nil {
						return
					}
				} else {
					_ = process.stdin.Close()
				}
			}
		}
		if result.State == "closed" {
			process.terminate()
			return
		}
	}
}

func (w *Worker) sleep(ctx context.Context, duration time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(duration):
	}
}

func waitForChannel(ch <-chan struct{}, limit time.Duration) bool {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	}
}

const (
	outputDrainGrace     = 250 * time.Millisecond
	outputDrainHardLimit = time.Second
)

var errNoShell = errors.New("terminal: no usable shell found")
