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
	"unicode/utf8"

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
		secrets: authSecrets(task)}
	stopHeartbeat := make(chan struct{})
	var heartbeat sync.WaitGroup
	heartbeat.Add(1)
	go func() {
		defer heartbeat.Done()
		hbTicker := time.NewTicker(w.opts.ProgressInterval)
		flushTicker := time.NewTicker(500 * time.Millisecond)
		defer hbTicker.Stop()
		defer flushTicker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ctx.Done():
				return
			case <-flushTicker.C:
				report.flush(ctx)
			case <-hbTicker.C:
				report.flush(ctx)
				report.heartbeat(ctx)
			}
		}
	}()
	w.opts.Logger.Info("build_started", "build_id", task.BuildID, "kind", task.Kind, "attempt", task.Attempt)
	outcome, failure := w.builder.execute(ctx, task, report)
	close(stopHeartbeat)
	heartbeat.Wait()

	// Submit remaining buffered logs and the terminal result with an independent context so timeouts still deliver diagnostics.
	reportCtx, reportCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer reportCancel()
	report.flush(reportCtx)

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
		redactedMsg := report.redact(failure.Message)
		result.Stage = failure.Stage
		result.Message = redactedMsg
		result.Error = &struct {
			Stage   string `json:"stage,omitempty"`
			Code    string `json:"code,omitempty"`
			Message string `json:"message,omitempty"`
		}{Stage: failure.Stage, Code: failure.Code, Message: redactedMsg}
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
	if _, err := w.client.ReportAppBuildResult(reportCtx, task.BuildID, result); err != nil {
		w.opts.Logger.Error("build_result_report_failed", "build_id", task.BuildID, "error", err.Error())
	}
	w.opts.Logger.Info("build_finished", "build_id", task.BuildID, "state", result.State, "stage", result.Stage)
	w.builder.cleanup(task.BuildID)
}

// authSecrets collects every credential secret from the task so logs and errors redact both Git and Registry passwords.
func authSecrets(task *controlplane.AppBuildTask) []string {
	var out []string
	if task.GitAuth != nil && task.GitAuth.Password != "" {
		out = append(out, task.GitAuth.Password)
	}
	if task.RegistryAuth != nil && task.RegistryAuth.Password != "" {
		if len(out) == 0 || out[0] != task.RegistryAuth.Password {
			out = append(out, task.RegistryAuth.Password)
		}
	}
	return out
}

type bufferedLog struct {
	stage   string
	level   string
	message string
}

const (
	logBatchMaxLines = 20
	logBatchMaxBytes = 2800
	logFlushInterval = 300 * time.Millisecond
)

// reporter buffers log lines for batched reporting, tracks stage transitions, redacts credentials, and renews the lease.
type reporter struct {
	client  Client
	buildID string
	secrets []string

	// sendMu serializes all /progress HTTP calls so concurrent flushes, stage transitions, and heartbeats
	// cannot collide on build log sequence numbers or overwrite a newer stage with an older one.
	sendMu sync.Mutex

	mu        sync.Mutex
	stage     string
	buf       []bufferedLog
	bufBytes  int
	lastFlush time.Time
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

// stageChanged flushes buffered logs and reports a stage transition serially.
func (r *reporter) stageChanged(ctx context.Context, stage string) {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	r.flushLocked(ctx)
	r.setStage(stage)
	r.report(ctx, controlplane.AppBuildProgress{Stage: stage})
}

// log buffers build log lines and flushes them in batches so lines are never dropped.
func (r *reporter) log(ctx context.Context, stage, level, message string) {
	message = strings.TrimSpace(r.redact(message))
	if message == "" {
		return
	}
	message = truncateUTF8Prefix(message, 3000)
	if level == "" {
		level = "info"
	}
	shouldFlush := false
	r.mu.Lock()
	if len(r.buf) > 0 && (r.buf[len(r.buf)-1].stage != stage || r.buf[len(r.buf)-1].level != level) {
		shouldFlush = true
	}
	r.buf = append(r.buf, bufferedLog{stage: stage, level: level, message: message})
	r.bufBytes += len(message) + 1
	if len(r.buf) >= logBatchMaxLines || r.bufBytes >= logBatchMaxBytes || time.Since(r.lastFlush) >= logFlushInterval {
		shouldFlush = true
	}
	r.mu.Unlock()
	if shouldFlush {
		r.flush(ctx)
	}
}

// flush drains all buffered log lines into batched progress updates under sendMu.
func (r *reporter) flush(ctx context.Context) {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	r.flushLocked(ctx)
}

func (r *reporter) flushLocked(ctx context.Context) {
	r.mu.Lock()
	if len(r.buf) == 0 {
		r.mu.Unlock()
		return
	}
	pending := r.buf
	r.buf = nil
	r.bufBytes = 0
	r.lastFlush = time.Now()
	r.mu.Unlock()

	var (
		curStage string
		curLevel string
		chunk    strings.Builder
	)
	sendChunk := func() {
		if chunk.Len() == 0 {
			return
		}
		r.report(ctx, controlplane.AppBuildProgress{
			Stage:   curStage,
			Level:   curLevel,
			Message: chunk.String(),
		})
		chunk.Reset()
	}
	for _, entry := range pending {
		if chunk.Len() > 0 && (entry.stage != curStage || entry.level != curLevel || chunk.Len()+1+len(entry.message) > 3000) {
			sendChunk()
		}
		if chunk.Len() == 0 {
			curStage = entry.stage
			curLevel = entry.level
		} else {
			chunk.WriteByte('\n')
		}
		chunk.WriteString(entry.message)
	}
	sendChunk()
}

// heartbeat only renews the lease and writes no log.
func (r *reporter) heartbeat(ctx context.Context) {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	r.report(ctx, controlplane.AppBuildProgress{Stage: r.currentStage()})
}

func (r *reporter) redact(value string) string {
	for _, secret := range r.secrets {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "***")
		}
	}
	return value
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

func (b *builder) dockerConfigDir(buildID string) string {
	return filepath.Join(b.opts.DataDir, "docker-configs", buildID)
}

func (b *builder) cleanup(buildID string) {
	if strings.TrimSpace(b.opts.DataDir) == "" {
		return
	}
	_ = b.fs.RemoveAll(b.workDir(buildID))
	_ = b.fs.RemoveAll(b.dockerConfigDir(buildID))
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
	if redact != nil && report != nil && len(report.secrets) > 0 && len(command.Secrets) == 0 {
		command.Secrets = report.secrets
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
		var stderr, stdout string
		if result.HasDiag {
			stderr = strings.TrimSpace(result.DiagStderr)
			stdout = strings.TrimSpace(result.DiagStdout)
		} else {
			stderr = strings.TrimSpace(result.Stderr)
			stdout = strings.TrimSpace(result.Stdout)
		}
		var message string
		switch {
		case stderr != "" && stdout != "":
			message = stdout + "\n" + stderr
		case stderr != "":
			message = stderr
		case stdout != "":
			message = stdout
		default:
			message = err.Error()
		}
		if redact != nil {
			message = redact(message)
		}
		message = truncateUTF8Suffix(message, 1200)
		return result, &Failure{Stage: stage, Code: "command_failed", Message: message}
	}
	return result, nil
}

// truncateUTF8Prefix trims s to at most maxBytes without splitting a multi-byte UTF-8 rune.
func truncateUTF8Prefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// truncateUTF8Suffix keeps the trailing maxBytes of s without splitting a multi-byte UTF-8 rune.
func truncateUTF8Suffix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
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
