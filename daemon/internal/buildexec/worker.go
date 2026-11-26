package buildexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

// Client is the build protocol the executor needs; satisfied by controlplane.Client.
type Client interface {
	ClaimAppBuild(ctx context.Context) (*controlplane.AppBuildTask, error)
	ReportAppBuildProgress(ctx context.Context, buildID string, in controlplane.AppBuildProgress) error
	ReportAppBuildResult(ctx context.Context, buildID string, in controlplane.AppBuildResult) (json.RawMessage, error)
}

// Failure describes a build failure structurally; Code is a stable reason and Message contains only safely displayable text.
type Failure struct {
	Stage    string
	Code     string
	Message  string
	Conflict *controlplane.AppBuildMergeConflict
}

func (f Failure) Error() string { return f.Code + ": " + f.Message }

// Outcome is the traceable result of a successful build.
type Outcome struct {
	CommitSHA     string
	CommitMessage string
	CommitAuthor  string
	CommitAt      *time.Time
	MergeHeads    map[string]string
	ImageDigest   string
	Architecture  string
	OS            string
}

// Options holds build executor parameters.
type Options struct {
	// DataDir stores the temporary checkout and build context (0700); cleaned up after the build.
	DataDir string
	// PollInterval is the re-claim interval when no build task is available.
	PollInterval time.Duration
	// ProgressInterval is the lease-renewal heartbeat interval for long builds.
	ProgressInterval time.Duration
	// BuildTimeout is the total duration limit for a single build.
	BuildTimeout time.Duration
	// CommandTimeout is the default timeout for a single external command.
	CommandTimeout time.Duration
	Logger         *slog.Logger
	Runner         Runner
	FS             HostFS
	// Now lets tests control time.
	Now func() time.Time
	// Gate is the drain gate before an upgrade: once paused it stops claiming new builds and reactivates after in-flight builds finish.
	Gate *draingate.Gate
}

// Worker claims and executes build tasks in a loop.
type Worker struct {
	client  Client
	opts    Options
	builder *builder
}

// New constructs the executor.
func New(client Client, opts Options) *Worker {
	if opts.PollInterval <= 0 {
		opts.PollInterval = 15 * time.Second
	}
	if opts.ProgressInterval <= 0 {
		opts.ProgressInterval = 30 * time.Second
	}
	if opts.BuildTimeout <= 0 {
		opts.BuildTimeout = 60 * time.Minute
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = 30 * time.Minute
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
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Worker{
		client: client,
		opts:   opts,
		builder: &builder{
			runner: opts.Runner,
			fs:     opts.FS,
			opts:   opts,
		},
	}
}

// Run blocks claiming and executing builds until ctx is canceled.
func (w *Worker) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		// The claim request itself counts as in-flight work: a drain must wait for it to return so a just-claimed build is not interrupted.
		gateHeld := false
		if w.opts.Gate != nil {
			if !w.opts.Gate.Enter() {
				if !sleep(ctx, w.opts.PollInterval) {
					return nil
				}
				continue
			}
			gateHeld = true
		}
		task, err := w.client.ClaimAppBuild(ctx)
		if err != nil {
			if gateHeld {
				w.opts.Gate.Exit()
			}
			if ctx.Err() != nil {
				return nil
			}
			w.opts.Logger.Warn("build_claim_failed", "error", err.Error())
			if !sleep(ctx, w.opts.PollInterval) {
				return nil
			}
			continue
		}
		if task == nil {
			if gateHeld {
				w.opts.Gate.Exit()
			}
			if !sleep(ctx, w.opts.PollInterval) {
				return nil
			}
			continue
		}
		w.execute(ctx, task)
		if gateHeld {
			w.opts.Gate.Exit()
		}
	}
}

func sleep(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (w *Worker) execute(parent context.Context, task *controlplane.AppBuildTask) {
	ctx, cancel := context.WithTimeout(parent, w.opts.BuildTimeout)
	defer cancel()
	report := &reporter{client: w.client, buildID: task.BuildID, stage: "preparing",
		password: authPassword(task)}
	stopHeartbeat := make(chan struct{})
	var heartbeat sync.WaitGroup
	heartbeat.Add(1)
	go func() {
		defer heartbeat.Done()
		ticker := time.NewTicker(w.opts.ProgressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				report.heartbeat(ctx)
			}
		}
	}()
	w.opts.Logger.Info("build_started", "build_id", task.BuildID, "kind", task.Kind, "attempt", task.Attempt)
	outcome, failure := w.builder.execute(ctx, task, report)
	close(stopHeartbeat)
	heartbeat.Wait()

	result := controlplane.AppBuildResult{State: "failed", Stage: "failed"}
	if failure == nil {
		result.State = "succeeded"
		result.Stage = "succeeded"
		result.CommitSHA = outcome.CommitSHA
		result.CommitMessage = outcome.CommitMessage
		result.CommitAuthor = outcome.CommitAuthor
		result.CommitAt = outcome.CommitAt
		result.MergeHeads = outcome.MergeHeads
		result.ImageDigest = outcome.ImageDigest
		result.Architecture = outcome.Architecture
		result.OS = outcome.OS
	} else {
		result.Stage = failure.Stage
		result.Message = failure.Message
		result.Error = &struct {
			Stage   string `json:"stage,omitempty"`
			Code    string `json:"code,omitempty"`
			Message string `json:"message,omitempty"`
		}{Stage: failure.Stage, Code: failure.Code, Message: failure.Message}
		if failure.Conflict != nil {
			result.State = "conflict"
			result.Stage = "conflict"
			result.Conflict = failure.Conflict
			result.MergeHeads = failure.Conflict.MergeHeads
		} else if ctx.Err() != nil && !errors.Is(ctx.Err(), context.Canceled) {
			// Build timeout: the result is unknown (the push may still be running), so let the server mark it unknown by lease instead of falsely reporting failure.
			result.State = "unknown"
			result.Error.Code = "build_timeout"
		}
	}
	// Submit the result with an independent context: the parent may already be canceled by timeout, but the result must be delivered.
	reportCtx, reportCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer reportCancel()
	if _, err := w.client.ReportAppBuildResult(reportCtx, task.BuildID, result); err != nil {
		w.opts.Logger.Error("build_result_report_failed", "build_id", task.BuildID, "error", err.Error())
	}
	w.opts.Logger.Info("build_finished", "build_id", task.BuildID, "state", result.State, "stage", result.Stage)
	w.builder.cleanup(task.BuildID)
}

func authPassword(task *controlplane.AppBuildTask) string {
	if task.GitAuth != nil && task.GitAuth.Password != "" {
		return task.GitAuth.Password
	}
	if task.RegistryAuth != nil {
		return task.RegistryAuth.Password
	}
	return ""
}

// reporter throttles stage and log reporting and renews the lease.
type reporter struct {
	client   Client
	buildID  string
	password string

	mu       sync.Mutex
	stage    string
	lastSent time.Time
}

func (r *reporter) currentStage() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stage
}

func (r *reporter) setStage(stage string) {
	r.mu.Lock()
	r.stage = stage
	r.mu.Unlock()
}

func (r *reporter) report(ctx context.Context, in controlplane.AppBuildProgress) {
	if err := r.client.ReportAppBuildProgress(ctx, r.buildID, in); err != nil && ctx.Err() == nil {
		// A failed report does not abort the build: the lease may still be valid on the server, and the final result carries the full stage.
		_ = err
	}
}

// stageChanged reports a stage transition (without log text).
func (r *reporter) stageChanged(ctx context.Context, stage string) {
	r.setStage(stage)
	r.report(ctx, controlplane.AppBuildProgress{Stage: stage})
}

// log reports one build log line at most every 300ms; lines in between are skipped.
func (r *reporter) log(ctx context.Context, stage, level, message string) {
	message = strings.TrimSpace(r.redact(message))
	if message == "" {
		return
	}
	if len(message) > 3000 {
		message = message[:3000]
	}
	r.mu.Lock()
	if time.Since(r.lastSent) < 300*time.Millisecond {
		r.mu.Unlock()
		return
	}
	r.lastSent = time.Now()
	r.mu.Unlock()
	r.report(ctx, controlplane.AppBuildProgress{Stage: stage, Level: level, Message: message})
}

// heartbeat only renews the lease and writes no log.
func (r *reporter) heartbeat(ctx context.Context) {
	r.report(ctx, controlplane.AppBuildProgress{Stage: r.currentStage()})
}

func (r *reporter) redact(value string) string {
	if r.password == "" {
		return value
	}
	return strings.ReplaceAll(value, r.password, "***")
}

// builder executes the concrete build steps; Runner can be replaced with a fake.
type builder struct {
	runner Runner
	fs     HostFS
	opts   Options
}

func (b *builder) workDir(buildID string) string {
	return filepath.Join(b.opts.DataDir, "builds", buildID)
}

func (b *builder) cleanup(buildID string) {
	if strings.TrimSpace(b.opts.DataDir) == "" {
		return
	}
	_ = b.fs.RemoveAll(b.workDir(buildID))
}

func (b *builder) execute(ctx context.Context, task *controlplane.AppBuildTask,
	report *reporter) (Outcome, *Failure) {
	switch task.Kind {
	case "build":
		return b.buildFromSource(ctx, task, report)
	case "image":
		return b.resolveImage(ctx, task, report)
	default:
		return Outcome{}, &Failure{Stage: "preparing", Code: "unknown_build_kind",
			Message: "控制端下发了未知的构建类型"}
	}
}

func (b *builder) run(ctx context.Context, stage string, report *reporter,
	command Command, redact func(string) string) (CommandResult, *Failure) {
	if command.Timeout == 0 {
		command.Timeout = b.opts.CommandTimeout
	}
	handler := func(line string) {
		if redact != nil {
			line = redact(line)
		}
		report.log(ctx, stage, "info", line)
	}
	result, err := b.runner.Run(ctx, command, handler)
	if err != nil {
		if ctx.Err() != nil {
			return result, &Failure{Stage: stage, Code: "build_interrupted", Message: "构建被中断"}
		}
		message := strings.TrimSpace(result.Stdout)
		if message == "" {
			message = err.Error()
		}
		if len(message) > 800 {
			message = message[len(message)-800:]
		}
		return result, &Failure{Stage: stage, Code: "command_failed", Message: message}
	}
	return result, nil
}

func parseParams(task *controlplane.AppBuildTask) error {
	if task.Params.Kind == "" {
		task.Params.Kind = task.Kind
	}
	return nil
}

func ensureParams(task *controlplane.AppBuildTask) error {
	if err := parseParams(task); err != nil {
		return err
	}
	if task.Kind == "build" && task.Params.Git == nil {
		return fmt.Errorf("build params missing git source")
	}
	if task.Kind == "image" && task.Params.Image == nil {
		return fmt.Errorf("build params missing image reference")
	}
	return nil
}
