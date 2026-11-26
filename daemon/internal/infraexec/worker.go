package infraexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

// Client is the infrastructure protocol the executor needs; satisfied by controlplane.Client.
type Client interface {
	ClaimInfraStep(ctx context.Context) (*controlplane.InfraStep, error)
	ReportInfraStepProgress(ctx context.Context, stepID string, in controlplane.InfraStepProgress) error
	ReportInfraStepResult(ctx context.Context, stepID string, in controlplane.InfraStepResult) (json.RawMessage, error)
}

// Failure is the structured location of a step failure.
type Failure struct {
	Stage   string
	Code    string
	Message string
}

func (f Failure) Error() string {
	if f.Message != "" {
		return f.Code + ": " + f.Message
	}
	return f.Code
}

// StepOutcome is the result of executing a step.
type StepOutcome struct {
	Result  map[string]any
	Secrets map[string]string
}

// Options are the executor parameters.
type Options struct {
	// DataDir holds the install marker and temporary install scripts (0700).
	DataDir string
	// PollInterval is the re-claim interval when no step is available.
	PollInterval time.Duration
	// ProgressInterval is the lease-renewal/heartbeat interval for long steps.
	ProgressInterval time.Duration
	// StepTimeout is the total time limit for a single step.
	StepTimeout time.Duration
	// CommandTimeout is the default timeout for a single external command.
	CommandTimeout time.Duration
	// RetryInterval is the retry interval for wait-style checks (cluster ready, controller ready).
	RetryInterval time.Duration
	// IngressReadyTimeout bounds the wait for the unified ingress controller to be ready; zero uses the 10-minute default.
	IngressReadyTimeout time.Duration
	Logger              *slog.Logger
	Runner              Runner
	FS                  HostFS
	Downloader          Downloader
	// Probe collects system facts; defaults to reading local /proc and disks.
	Probe func() (SystemFacts, error)
	// Versions pins default install versions for the local executor.
	Versions Versions
	// Gate is the drain gate before upgrades: once paused, no new steps are claimed and in-flight steps finish normally.
	Gate *draingate.Gate
	// Now lets tests control time.
	Now func() time.Time
}

// Versions are the pinned versions used for install and join.
type Versions struct {
	// K3s is the k3s release version (including the +k3s1 suffix).
	K3s string
	// InstallScriptURL is the official k3s install script URL.
	InstallScriptURL string
}

// Worker claims and executes infrastructure steps in a loop.
type Worker struct {
	client Client
	opts   Options
	exec   *stepExecutor
}

// New constructs the executor.
func New(client Client, opts Options) *Worker {
	if opts.PollInterval <= 0 {
		opts.PollInterval = 15 * time.Second
	}
	if opts.ProgressInterval <= 0 {
		opts.ProgressInterval = 30 * time.Second
	}
	if opts.StepTimeout <= 0 {
		opts.StepTimeout = 30 * time.Minute
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = 15 * time.Minute
	}
	if opts.RetryInterval <= 0 {
		opts.RetryInterval = 5 * time.Second
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Runner == nil {
		opts.Runner = execRunner{}
	}
	if opts.FS == nil {
		opts.FS = osFS{}
	}
	if opts.Downloader == nil {
		opts.Downloader = httpDownloader{}
	}
	if opts.Probe == nil {
		opts.Probe = probeSystem
	}
	if opts.Versions.K3s == "" {
		opts.Versions.K3s = "v1.30.5+k3s1"
	}
	if opts.Versions.InstallScriptURL == "" {
		opts.Versions.InstallScriptURL = "https://get.k3s.io"
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if strings.TrimSpace(opts.DataDir) == "" {
		opts.DataDir = "."
	}
	worker := &Worker{client: client, opts: opts}
	worker.exec = &stepExecutor{opts: opts}
	return worker
}

// Run blocks claiming and executing steps until ctx is canceled.
func (w *Worker) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		// The claim request itself counts as in-flight work: upgrade draining must wait for it to
		// return so a just-claimed step is not interrupted.
		gateHeld := false
		if w.opts.Gate != nil {
			if !w.opts.Gate.Enter() {
				sleep(ctx, w.opts.PollInterval)
				continue
			}
			gateHeld = true
		}
		step, err := w.client.ClaimInfraStep(ctx)
		if err != nil {
			if gateHeld {
				w.opts.Gate.Exit()
			}
			if ctx.Err() != nil {
				return nil
			}
			// A claim failure only affects this round: claiming resumes after a disconnect or
			// restart, without swallowing the error or retrying forever.
			w.opts.Logger.Warn("infra_step_claim_failed", "error", err.Error())
			sleep(ctx, w.opts.PollInterval)
			continue
		}
		if step == nil {
			if gateHeld {
				w.opts.Gate.Exit()
			}
			sleep(ctx, w.opts.PollInterval)
			continue
		}
		w.handle(ctx, step)
		if gateHeld {
			w.opts.Gate.Exit()
		}
	}
}

func sleep(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// handle executes one step and reports the result to the control plane.
func (w *Worker) handle(ctx context.Context, step *controlplane.InfraStep) {
	w.opts.Logger.Info("infra_step_claimed", "step", step.Name, "operation_id", step.OperationID,
		"step_id", step.StepID, "attempt", step.Attempt)

	stepCtx, cancel := context.WithTimeout(ctx, w.opts.StepTimeout)
	defer cancel()
	stopHeartbeat := make(chan struct{})
	heartbeatDone := make(chan struct{})
	go w.keepLease(stepCtx, step, stopHeartbeat, heartbeatDone)
	outcome, failure := w.runStep(stepCtx, step)
	close(stopHeartbeat)
	<-heartbeatDone

	report := controlplane.InfraStepResult{State: "succeeded", Result: outcome.Result, Secrets: outcome.Secrets}
	if failure != nil {
		report.State = "failed"
		report.Detail = failure.Message
		report.Error = &controlplane.InfraStepError{Stage: failure.Stage, Code: failure.Code, Message: failure.Message}
		w.opts.Logger.Warn("infra_step_failed", "step", step.Name, "code", failure.Code,
			"stage", failure.Stage, "detail", failure.Message)
	} else {
		w.opts.Logger.Info("infra_step_succeeded", "step", step.Name, "operation_id", step.OperationID)
	}
	w.submitResult(ctx, step, report)
}

// runStep executes the step and catches executor panics: an internal error in one step must
// not exit the whole Daemon or count as success. A panic is recorded as a locatable failure
// code and retried after manual confirmation.
func (w *Worker) runStep(ctx context.Context, step *controlplane.InfraStep) (outcome StepOutcome, failure *Failure) {
	defer func() {
		if recovered := recover(); recovered != nil {
			w.opts.Logger.Error("infra_step_panic", "step", step.Name, "step_id", step.StepID,
				"error", fmt.Sprint(recovered))
			outcome = StepOutcome{}
			failure = &Failure{Stage: step.Name, Code: "executor_panic",
				Message: fmt.Sprintf("执行器内部错误：%v", recovered)}
		}
	}()
	return w.exec.run(ctx, step, func(stage, message string, attributes map[string]any) {
		w.progress(ctx, step, stage, message, attributes)
	})
}

// submitResult reports the result; on disconnect it retries a bounded number of times, then
// keeps the local record until the lease expires.
func (w *Worker) submitResult(ctx context.Context, step *controlplane.InfraStep, report controlplane.InfraStepResult) {
	backoff := time.Second
	for attempt := 1; attempt <= 3; attempt++ {
		_, err := w.client.ReportInfraStepResult(ctx, step.StepID, report)
		if err == nil {
			return
		}
		if controlplane.ErrLeaseLost(err) || controlplane.IsRejected(err) {
			// Lease lost or step superseded: the local result can no longer advance the
			// operation, so log it explicitly and discard.
			w.opts.Logger.Warn("infra_step_result_rejected", "step", step.Name,
				"step_id", step.StepID, "error", err.Error())
			return
		}
		w.opts.Logger.Warn("infra_step_result_failed", "step", step.Name, "attempt", attempt, "error", err.Error())
		if attempt == 3 || ctx.Err() != nil {
			return
		}
		sleep(ctx, backoff)
		backoff *= 2
	}
}

// keepLease periodically reports progress during long steps; the server extends the lease accordingly.
func (w *Worker) keepLease(ctx context.Context, step *controlplane.InfraStep, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(w.opts.ProgressInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-ticker.C:
			err := w.client.ReportInfraStepProgress(ctx, step.StepID, controlplane.InfraStepProgress{
				Stage: step.Name, Message: "执行中", Level: "info",
				Attributes: map[string]any{"heartbeat": true},
			})
			if err != nil {
				// A renewal failure does not stop local execution: the result can still be
				// submitted and the server decides whether to accept it based on the lease.
				w.opts.Logger.Warn("infra_step_heartbeat_failed", "step", step.Name, "error", err.Error())
			}
		}
	}
}

// progress reports one stage update (also renewing the lease). Failures do not affect execution, only logged.
func (w *Worker) progress(ctx context.Context, step *controlplane.InfraStep, stage, message string, attributes map[string]any) {
	err := w.client.ReportInfraStepProgress(ctx, step.StepID, controlplane.InfraStepProgress{
		Stage: stage, Message: message, Level: "info", Attributes: attributes,
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		w.opts.Logger.Warn("infra_step_progress_failed", "step", step.Name, "error", err.Error())
	}
}
