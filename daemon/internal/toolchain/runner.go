package toolchain

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// eventQueue decouples events from the tool process reader goroutine: producers
// are not blocked by slow consumers, while consumers still receive all events
// in order.
type eventQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	items  []Event
	closed bool
	out    chan Event
}

func newEventQueue() *eventQueue {
	queue := &eventQueue{out: make(chan Event, 128)}
	queue.cond = sync.NewCond(&queue.mu)
	go queue.feed()
	return queue
}

func (q *eventQueue) feed() {
	for {
		q.mu.Lock()
		for len(q.items) == 0 && !q.closed {
			q.cond.Wait()
		}
		if len(q.items) == 0 && q.closed {
			q.mu.Unlock()
			close(q.out)
			return
		}
		item := q.items[0]
		q.items[0] = Event{}
		q.items = q.items[1:]
		if len(q.items) == 0 && cap(q.items) > 128 {
			q.items = nil
		}
		q.mu.Unlock()
		q.out <- item
	}
}

func (q *eventQueue) push(event Event) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.items = append(q.items, event)
	q.cond.Signal()
	q.mu.Unlock()
}

func (q *eventQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Signal()
	q.mu.Unlock()
}

func (r *Registry) start(ctx context.Context, tool tools.Tool, req Request, sessionID string, resume bool, logDir string) (*Run, error) {
	adapter, ok := r.adapters[tool]
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", tool)
	}
	binary, err := r.Binary(tool)
	if override := strings.TrimSpace(req.Binary); override != "" {
		binary, err = r.lookPath(override)
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Dir) == "" {
		return nil, fmt.Errorf("start %s: working directory is required", tool)
	}
	info, err := os.Stat(req.Dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("start %s: working directory %s is not usable", tool, req.Dir)
	}
	// Tools with hard working-directory constraints (e.g. Pi derives session
	// directory names from cwd) are rejected before launch; otherwise we only
	// get an unexplained exit that the scheduler treats as retryable.
	if checker, ok := adapter.(preflighter); ok {
		if err := checker.preflight(req); err != nil {
			return nil, err
		}
	}
	// Tools without a per-run approval switch (OpenClaw) are verified here: the run starts only
	// when the effective policy never prompts.
	if guard, ok := adapter.(launchGuard); ok {
		if err := guard.guardLaunch(ctx, binary); err != nil {
			return nil, err
		}
	}

	if sessionID == "" && (tool == tools.ClaudeCode || tool == tools.CodeBuddy || tool == tools.Pi) {
		sessionID = newUUID()
	}
	runID := newUUID()
	// MCP injection writes config/env before building args; cleanup must also
	// run if config was written but launch fails, so a defer guards it until
	// ownership moves to Run.
	plan, err := prepareMcp(tool, req, runID)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			plan.cleanup()
		}
	}()
	req.Env = append(req.Env, plan.env...)
	req.mcpFile = plan.file

	// Runtime skill toggle: Claude uses a per-run private --settings file,
	// Codex/Pi add flags directly.
	if tool == tools.ClaudeCode {
		skillSettings, skillCleanup, err := writeClaudeSkillSettings(req.McpDir, runID, req.RuntimeSkills, req.SkillsDir)
		if err != nil {
			plan.cleanup()
			return nil, err
		}
		req.skillSettingsFile = skillSettings
		mcpCleanup := plan.cleanup
		plan.cleanup = func() {
			skillCleanup()
			mcpCleanup()
		}
	}

	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, fmt.Errorf("create tool log dir: %w", err)
	}
	if tool == tools.Pi && strings.TrimSpace(req.SystemPrompt) != "" {
		promptDir := strings.TrimSpace(req.McpDir)
		if promptDir == "" {
			promptDir = logDir
		}
		if err := os.MkdirAll(promptDir, 0o700); err != nil {
			return nil, fmt.Errorf("create system prompt dir: %w", err)
		}
		promptPath := filepath.Join(promptDir, "pi-system-prompt-"+runID+".md")
		if err := os.WriteFile(promptPath, []byte(req.SystemPrompt), 0o600); err != nil {
			return nil, fmt.Errorf("write system prompt file: %w", err)
		}
		req.systemPromptFile = promptPath
		prevCleanup := plan.cleanup
		plan.cleanup = func() {
			_ = os.Remove(promptPath)
			prevCleanup()
		}
	}

	args, err := adapter.command(req, sessionID, resume, binary)
	if err != nil {
		return nil, err
	}
	logPath := filepath.Join(logDir, string(tool)+"-"+runID+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open tool log: %w", err)
	}

	runCtx := ctx
	cancel := func() {}
	if req.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
	}
	defer func() {
		if !committed {
			cancel()
		}
	}()

	command := exec.CommandContext(runCtx, args[0], args[1:]...)
	command.SysProcAttr = processGroupAttr()
	command.Cancel = func() error { return terminateProcessGroup(command) }
	command.WaitDelay = 3 * time.Second
	if err := tools.PrepareLaunch(command, args); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start %s: %w", tool, err)
	}
	command.Dir = req.Dir
	command.Env = tools.EnvWithResolvedPath(r.resolver(), binary, req.ShimDir, req.ToolsDir, req.CLIDir)
	switch tool {
	case tools.CodeBuddy:
		command.Env = append(command.Env, "CODEBUDDY_CODE_DISABLE_BACKGROUND_TASKS=1")
	case tools.OpenCode, tools.DevEco, tools.CodeArts:
		command.Env = append(command.Env, "PWD="+req.Dir)
	}
	command.Env = append(command.Env, req.Env...)

	appendSupported := adapter.stdinDriven()
	if reporter, ok := adapter.(appendCapabilityReporter); ok {
		appendSupported = reporter.appendSupported()
	}

	run := &Run{
		ID:              runID,
		Tool:            tool,
		Dir:             req.Dir,
		LogPath:         logPath,
		StartedAt:       time.Now().UTC(),
		AppendSupported: appendSupported,
		events:          make(chan Event, 128),
		done:            make(chan struct{}),
		logFile:         logFile,
		cleanup:         plan.cleanup,
		writeInitial:    adapter.writeInitial,
		writeAppend:     adapter.writeAppend,
		state:           newRunState(),
	}
	if protocol, ok := adapter.(protocolAdapter); ok {
		// Bidirectional protocol (Codex app-server): handshake, session
		// creation, and turn start advance via responses, so input writing
		// and appends are delegated to it rather than a one-line prompt.
		protocol.prepareSession(req, sessionID, resume, run)
		run.writeInitial = func(w io.Writer, text string) error { return protocol.writeSessionInitial(run, w, text) }
		run.writeAppend = func(w io.Writer, text string) error { return protocol.writeSessionAppend(run, w, text) }
	}

	stdout, err := command.StdoutPipe()
	if err != nil {
		_ = logFile.Close()
		return nil, err
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		_ = logFile.Close()
		return nil, err
	}
	if adapter.stdinDriven() {
		stdin, err := command.StdinPipe()
		if err != nil {
			_ = logFile.Close()
			return nil, err
		}
		run.stdin = stdin
		_, isACP := adapter.(acpAdapter)
		run.closer = func(w io.WriteCloser) error {
			closeErr := w.Close()
			if isACP {
				// Some ACP servers (e.g. gemini --acp) do not exit on stdin EOF alone;
				// once the turn is complete and input is closed, give the process a brief
				// grace window to exit cleanly before terminating it.
				go func() {
					select {
					case <-run.done:
					case <-time.After(250 * time.Millisecond):
						run.mu.Lock()
						done := run.state.completed || run.state.failure != ""
						run.mu.Unlock()
						if done {
							_ = terminateProcessGroup(command)
						}
					}
				}()
			}
			return closeErr
		}
	} else if prompter, ok := adapter.(oneShotStdinPrompter); ok {
		payload, useStdin, err := prompter.oneShotStdin(req, sessionID, resume)
		if err != nil {
			_ = logFile.Close()
			return nil, err
		}
		if useStdin {
			command.Stdin = strings.NewReader(payload)
		}
	}

	run.queue = newEventQueue()
	run.events = run.queue.out
	if sessionID != "" {
		run.setSession(sessionID)
	}

	if err := command.Start(); err != nil {
		_ = logFile.Close()
		run.queue.close()
		return nil, fmt.Errorf("start %s: %w", tool, err)
	}
	run.cmd = command
	// Windows has no process group: contain the tool and everything it spawns in a job object
	// so descendants end with the run instead of outliving it. Assignment happens right after
	// start, so a child created in that window can escape, and a failure here keeps the run alive
	// with a warning in the tool log. Other platforms already start the tool in its own process group.
	if releaseTree, treeErr := tools.TrackProcessTree(command); treeErr == nil {
		run.releaseTree = releaseTree
	} else {
		_, _ = fmt.Fprintf(logFile, "warning process_tree_not_contained: %v\n", treeErr)
	}

	// The started event carries the preallocated session ID; the tool's real
	// init event may correct it.
	run.emit(Event{At: time.Now().UTC(), Kind: EventStarted, RawType: "launch", Text: sessionID})

	if adapter.stdinDriven() {
		// A failed probe does not affect the run: a missing log line beats
		// failing to start.
		if prober, ok := adapter.(startupProber); ok {
			_ = prober.probeStartup(req, run, run.stdin)
		}
		if err := run.writeInitial(run.stdin, req.Prompt); err != nil {
			_ = terminateProcessGroup(command)
			_ = command.Wait()
			if run.releaseTree != nil {
				run.releaseTree()
			}
			_ = logFile.Close()
			run.queue.close()
			return nil, fmt.Errorf("send prompt to %s: %w", tool, err)
		}
	}

	// Process started and initial prompt sent: cleanup and context cancellation are now owned
	// by Run and performed by the exit goroutine on normal exit, timeout, or cancellation.
	committed = true

	stdoutDone := make(chan struct{})
	stderrDone := make(chan struct{})
	go func() {
		run.consume(stdout, adapter)
		close(stdoutDone)
	}()
	go func() {
		run.consumeStderr(stderr, adapter)
		close(stderrDone)
	}()

	go func() {
		err := command.Wait()
		// Close the job first: descendants that still hold the output pipes would otherwise
		// keep the readers waiting after the tool itself has exited.
		if run.releaseTree != nil {
			run.releaseTree()
		}
		// Wait for the output readers to parse all lines first, so the last
		// result/usage event is not dropped.
		<-stdoutDone
		<-stderrDone
		run.mu.Lock()
		stderr := run.state.stderr.String()
		failure := run.state.failure
		completed := run.state.completed
		closed := run.closed
		run.mu.Unlock()
		if closed && completed && failure == "" && runCtx.Err() == nil {
			err = nil
		}
		// Timeouts end the process via exec.CommandContext's signal: Wait only
		// returns "signal: killed", with no deadline. Attribute via the context
		// itself, otherwise a timeout is treated as an abnormal tool exit and
		// retried.
		finalErr := classifyExit(err, stderr, runCtx.Err())
		if finalErr == nil && failure != "" {
			finalErr = errors.New(failure)
		} else if finalErr != nil && failure != "" && !strings.Contains(finalErr.Error(), failure) {
			// Preserve structured stdout error messages (e.g. context overflow or stale session)
			// when a tool exits non-zero with empty or generic stderr.
			finalErr = fmt.Errorf("%s (%w)", failure, finalErr)
		}
		run.mu.Lock()
		run.finalErr = finalErr
		usage := run.state.usage
		run.mu.Unlock()

		if finalErr != nil {
			run.emit(Event{
				At: time.Now().UTC(), Kind: EventError, RawType: "process.exit",
				Error: finalErr.Error(), Usage: usagePointer(usage),
			})
		} else if !adapter.stdinDriven() && run.markTurnCompleted() {
			run.emit(Event{
				At: time.Now().UTC(), Kind: EventTurnCompleted, RawType: "process.exit",
				Text: run.Result(), Usage: usagePointer(usage),
			})
		}
		run.emit(Event{
			At: time.Now().UTC(), Kind: EventFinished, RawType: "process.exit",
			Usage: usagePointer(usage),
		})
		run.queue.close()
		cancel()
		_ = logFile.Close()
		// Clean up injected artifacts after the run ends (normal exit,
		// timeout, or cancellation).
		run.cleanup()
		close(run.done)
	}()

	return run, nil
}

const (
	streamLineReadBufferSize = 64 * 1024
	maxStdoutLineBytes       = 16 * 1024 * 1024
	maxStderrLineBytes       = 1 * 1024 * 1024
)

// scanLinesDrained reads r line by line and drains lines exceeding maxBytes to the next newline
// so oversized outputs never stop pipe consumption or deadlock the child process.
func scanLinesDrained(r io.Reader, maxBytes int, onLine func(line string, truncated bool)) {
	reader := bufio.NewReaderSize(r, streamLineReadBufferSize)
	var buf bytes.Buffer
	for {
		buf.Reset()
		truncated := false
		eof := false
		for {
			frag, err := reader.ReadSlice('\n')
			if len(frag) > 0 {
				if err == nil {
					frag = bytes.TrimRight(frag, "\r\n")
				}
				if !truncated {
					remaining := maxBytes - buf.Len()
					if len(frag) <= remaining {
						_, _ = buf.Write(frag)
					} else {
						if remaining > 0 {
							_, _ = buf.Write(frag[:remaining])
						}
						truncated = true
					}
				}
			}
			if err == nil {
				break
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			eof = true
			break
		}
		if eof && buf.Len() == 0 && !truncated {
			return
		}
		line := strings.TrimSuffix(buf.String(), "\r")
		onLine(line, truncated)
		if eof {
			return
		}
	}
}

// consume parses tool output line by line; raw lines go only to the local log.
func (r *Run) consume(stdout io.Reader, adapter Adapter) {
	scanLinesDrained(stdout, maxStdoutLineBytes, func(line string, truncated bool) {
		if truncated {
			r.logLine("stdout", fmt.Sprintf("[truncated line > %d bytes]", maxStdoutLineBytes))
			return
		}
		r.logLine("stdout", line)
		for _, event := range adapter.parse(line, r) {
			if event.At.IsZero() {
				event.At = time.Now().UTC()
			}
			r.emit(event)
		}
	})
}

// stderrParser is optionally implemented by adapters that extract specific structured signals from stderr.
type stderrParser interface {
	parseStderr(line string, run *Run) []Event
}

func (r *Run) consumeStderr(stderr io.Reader, adapter Adapter) {
	parser, hasParser := adapter.(stderrParser)
	scanLinesDrained(stderr, maxStderrLineBytes, func(line string, truncated bool) {
		if truncated {
			r.logLine("stderr", fmt.Sprintf("[truncated line > %d bytes]", maxStderrLineBytes))
			return
		}
		r.logLine("stderr", line)
		if hasParser {
			for _, event := range parser.parseStderr(line, r) {
				if event.At.IsZero() {
					event.At = time.Now().UTC()
				}
				r.emit(event)
			}
		}
		r.mu.Lock()
		if r.state.stderr.Len() < 64*1024 {
			r.state.stderr.WriteString(line)
			r.state.stderr.WriteString("\n")
		}
		r.mu.Unlock()
	})
}

func (r *Run) logLine(stream, line string) {
	if r.logFile == nil {
		return
	}
	// Logs are separate from structured events: logs are for diagnostics and
	// do not go into topic messages.
	_, _ = fmt.Fprintf(r.logFile, "%s %s\n", stream, line)
}

func (r *Run) emit(event Event) {
	if event.Kind == EventToolStarted || event.Kind == EventToolFinished {
		r.mu.Lock()
		if r.state != nil {
			r.state.sawToolCall = true
		}
		r.mu.Unlock()
	}
	r.queue.push(event)
}

// classifyExit maps a process exit to a readable reason.
//
// ctxErr is the run context's terminal state: exec.CommandContext kills the
// process directly at the deadline, yielding an exit signal rather than a
// context error, so the context result must be passed separately; otherwise a
// timeout cannot be distinguished from being killed by a signal.
func classifyExit(err error, stderr string, ctxErr error) error {
	// The process's own exit status takes precedence: a nil Wait means the run
	// ended successfully. Output draining and stderr copying happen afterwards,
	// and if the deadline falls in that window ctxErr becomes
	// DeadlineExceeded; attributing by context then reports success as a
	// timeout (and the controller silently reruns the whole task).
	if err == nil {
		return nil
	}
	if ctxErr != nil {
		switch {
		case errors.Is(ctxErr, context.DeadlineExceeded):
			return fmt.Errorf("tool run timed out: %w", ctxErr)
		case errors.Is(ctxErr, context.Canceled):
			return fmt.Errorf("tool run cancelled: %w", ctxErr)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("tool run timed out: %w", err)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("tool run cancelled: %w", err)
	}
	if strings.TrimSpace(stderr) != "" {
		return fmt.Errorf("tool exited with error: %w; stderr: %s", err, truncate(stderr, 400))
	}
	return fmt.Errorf("tool exited with error: %w", err)
}

// ---- Helpers for parsers to update run state ----

func (r *Run) setSession(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	r.mu.Lock()
	r.state.session = sessionID
	r.mu.Unlock()
}

func (r *Run) clearSession() {
	r.mu.Lock()
	r.state.session = ""
	r.mu.Unlock()
}

func (r *Run) sessionID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.session
}

func (r *Run) setResult(text string) {
	r.mu.Lock()
	r.state.result.Reset()
	r.state.result.WriteString(text)
	r.mu.Unlock()
}

func (r *Run) appendResult(text string) {
	if text == "" {
		return
	}
	r.mu.Lock()
	r.state.result.WriteString(text)
	r.mu.Unlock()
}

func (r *Run) setUsage(usage Usage) {
	r.mu.Lock()
	r.state.usage = r.applyUsageObservationsLocked(usage)
	r.mu.Unlock()
}

// observeStepUsage records a single LLM step's usage so multi-step runs preserve both the first
// step's cross-turn cache hit and the last step's live context occupancy.
func (r *Run) observeStepUsage(step Usage) {
	r.mu.Lock()
	if step.ContextWindow > 0 {
		r.state.contextWindow = step.ContextWindow
	}
	if step.CacheTTLSeconds > 0 {
		r.state.cacheTTLSeconds = step.CacheTTLSeconds
	}
	ctxTokens := step.ContextTokens
	if ctxTokens <= 0 {
		ctxTokens = step.InputTokens
	}
	if ctxTokens > 0 {
		if !r.state.hasInitialUsage {
			r.state.hasInitialUsage = true
			if step.HasInitialSample && step.InitialInputTokens > 0 {
				r.state.initialInputTokens = step.InitialInputTokens
				r.state.initialCacheReadTokens = step.InitialCacheReadTokens
			} else {
				r.state.initialInputTokens = ctxTokens
				r.state.initialCacheReadTokens = step.CacheReadInputTokens
			}
		}
		r.state.lastContextTokens = ctxTokens
	}
	r.mu.Unlock()
}

// observeContextOccupancy records live context size and window without fabricating cache-read samples.
func (r *Run) observeContextOccupancy(used, window int64) {
	if used <= 0 && window <= 0 {
		return
	}
	r.mu.Lock()
	if used > 0 {
		r.state.lastContextTokens = used
	}
	if window > 0 {
		r.state.contextWindow = window
	}
	if r.state.usage.Completeness != "" && r.state.usage.Completeness != CompletenessMissing {
		r.state.usage = r.applyUsageObservationsLocked(r.state.usage)
	}
	r.mu.Unlock()
}

// observeAggregateUsage extracts explicit TTL, window, and step fields from a terminal usage payload,
// falling back to treating it as a single step only when no tool calls occurred in the run.
func (r *Run) observeAggregateUsage(usage Usage) {
	r.mu.Lock()
	if usage.ContextWindow > 0 {
		r.state.contextWindow = usage.ContextWindow
	}
	if usage.CacheTTLSeconds > 0 {
		r.state.cacheTTLSeconds = usage.CacheTTLSeconds
	}
	if usage.HasInitialSample && usage.InitialInputTokens > 0 && !r.state.hasInitialUsage {
		r.state.hasInitialUsage = true
		r.state.initialInputTokens = usage.InitialInputTokens
		r.state.initialCacheReadTokens = usage.InitialCacheReadTokens
	}
	if usage.ContextTokens > 0 {
		r.state.lastContextTokens = usage.ContextTokens
	}
	if !r.state.hasInitialUsage && !r.state.sawToolCall && usage.InputTokens > 0 {
		r.state.hasInitialUsage = true
		r.state.initialInputTokens = usage.InputTokens
		r.state.initialCacheReadTokens = usage.CacheReadInputTokens
		if r.state.lastContextTokens == 0 {
			r.state.lastContextTokens = usage.InputTokens
		}
	}
	r.mu.Unlock()
}

func (r *Run) applyUsageObservationsLocked(usage Usage) Usage {
	if r.state.lastContextTokens > 0 {
		usage.ContextTokens = r.state.lastContextTokens
	}
	if r.state.contextWindow > 0 {
		usage.ContextWindow = r.state.contextWindow
	}
	if r.state.hasInitialUsage {
		usage.HasInitialSample = true
		usage.InitialInputTokens = r.state.initialInputTokens
		usage.InitialCacheReadTokens = r.state.initialCacheReadTokens
	}
	if r.state.cacheTTLSeconds > 0 {
		usage.CacheTTLSeconds = r.state.cacheTTLSeconds
	}
	return usage
}

func (r *Run) noteToolName(id, name string) {
	if id == "" || name == "" {
		return
	}
	r.mu.Lock()
	r.state.sawToolCall = true
	if r.state.toolNames == nil {
		r.state.toolNames = map[string]string{}
	}
	r.state.toolNames[id] = name
	r.mu.Unlock()
}

func (r *Run) toolName(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.toolNames[id]
}

func (r *Run) sawToolCalls() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.sawToolCall
}

func (r *Run) markFailed(reason string) {
	if strings.TrimSpace(reason) == "" {
		return
	}
	r.mu.Lock()
	if r.state.failure == "" {
		r.state.failure = reason
	}
	r.mu.Unlock()
}

// markTurnCompleted returns true only on the first completed turn.
//
// A tool may describe one completion with multiple events (e.g. Pi's
// agent_end and agent_settled); the completion event must fire only once,
// otherwise the executor closes input twice and the UI may see two endings.
func (r *Run) markTurnCompleted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.completed {
		return false
	}
	r.state.completed = true
	return true
}

type runState struct {
	session       string
	result        strings.Builder
	usage         Usage
	stderr        strings.Builder
	toolNames     map[string]string
	toolStarted   map[string]bool
	toolFinished  map[string]bool
	planToolCalls map[string]bool
	lastPlanKey   string
	stepUsages    map[int]Usage
	jsonBuf       strings.Builder
	failure       string
	// completed records that the turn-completed event was sent; duplicate
	// completion signals are not forwarded.
	completed              bool
	sawToolCall            bool
	hasInitialUsage        bool
	initialInputTokens     int64
	initialCacheReadTokens int64
	lastContextTokens      int64
	contextWindow          int64
	cacheTTLSeconds        int64
}

func newRunState() *runState {
	return &runState{
		toolNames:     map[string]string{},
		toolStarted:   map[string]bool{},
		toolFinished:  map[string]bool{},
		planToolCalls: map[string]bool{},
		stepUsages:    map[int]Usage{},
	}
}

func (r *Run) markPlanToolCall(id string) {
	if r == nil || id == "" {
		return
	}
	r.mu.Lock()
	if r.state != nil {
		if r.state.planToolCalls == nil {
			r.state.planToolCalls = map[string]bool{}
		}
		r.state.planToolCalls[id] = true
	}
	r.mu.Unlock()
}

func (r *Run) isPlanToolCall(id string) bool {
	if r == nil || id == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == nil {
		return false
	}
	return r.state.planToolCalls[id]
}

// recordPlan deduplicates consecutive identical plan snapshots for the same run.
func (r *Run) recordPlan(plan *Plan) bool {
	key := planDigest(plan)
	if key == "" {
		return false
	}
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == nil {
		return true
	}
	if r.state.lastPlanKey == key {
		return false
	}
	r.state.lastPlanKey = key
	return true
}

func (r *Run) markToolStarted(id string) bool {
	if id == "" {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.toolStarted == nil {
		r.state.toolStarted = map[string]bool{}
	}
	if r.state.toolStarted[id] {
		return false
	}
	r.state.toolStarted[id] = true
	return true
}

func (r *Run) markToolFinished(id string) bool {
	if id == "" {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.toolFinished == nil {
		r.state.toolFinished = map[string]bool{}
	}
	if r.state.toolFinished[id] {
		return false
	}
	r.state.toolFinished[id] = true
	return true
}

func (r *Run) recordStepUsage(stepIndex int, usage Usage) Usage {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.stepUsages == nil {
		r.state.stepUsages = map[int]Usage{}
	}
	r.state.stepUsages[stepIndex] = usage
	total := Usage{Completeness: CompletenessComplete}
	for _, step := range r.state.stepUsages {
		total.InputTokens += step.InputTokens
		total.OutputTokens += step.OutputTokens
		total.CacheReadInputTokens += step.CacheReadInputTokens
		total.CacheWriteInputTokens += step.CacheWriteInputTokens
		if step.Completeness == CompletenessPartial {
			total.Completeness = CompletenessPartial
		}
	}
	total.TotalTokens = total.InputTokens + total.OutputTokens
	total = r.applyUsageObservationsLocked(total)
	r.state.usage = total
	return total
}

func (r *Run) hasStepUsage() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.state.stepUsages) > 0
}

func (r *Run) addUsage(delta Usage) Usage {
	r.mu.Lock()
	defer r.mu.Unlock()
	total := r.state.usage
	total.InputTokens += delta.InputTokens
	total.OutputTokens += delta.OutputTokens
	total.CacheReadInputTokens += delta.CacheReadInputTokens
	total.CacheWriteInputTokens += delta.CacheWriteInputTokens
	total.TotalTokens = total.InputTokens + total.OutputTokens
	if delta.Completeness == CompletenessComplete || total.Completeness == CompletenessComplete {
		total.Completeness = CompletenessComplete
	} else if delta.Completeness != "" {
		total.Completeness = delta.Completeness
	}
	total = r.applyUsageObservationsLocked(total)
	r.state.usage = total
	return total
}

func usagePointer(usage Usage) *Usage {
	if usage.Completeness == "" || usage.Completeness == CompletenessMissing {
		return nil
	}
	copy := usage
	return &copy
}

func newUUID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	buffer[6] = (buffer[6] & 0x0f) | 0x40
	buffer[8] = (buffer[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buffer[0:4], buffer[4:6], buffer[6:8], buffer[8:10], buffer[10:16])
}

func digestValues(values ...any) string {
	payload, _ := json.Marshal(values)
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func digestText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func truncate(text string, limit int) string {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) <= limit {
		return trimmed
	}
	return trimmed[:limit] + "…"
}

// summarizeArgs extracts a displayable argument summary: only short fields
// such as command/description/path, avoiding dumping full input into chat.
func summarizeArgs(input map[string]any) string {
	for _, key := range []string{"command", "description", "file_path", "path", "pattern", "query"} {
		if value, ok := input[key].(string); ok && strings.TrimSpace(value) != "" {
			return truncate(value, 200)
		}
	}
	if len(input) == 0 {
		return ""
	}
	return truncate(string(mustJSON(input)), 200)
}

func mustJSON(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		return []byte("{}")
	}
	return data
}

// resultLogLimit caps the text of a single tool result in the runtime log:
// enough to see what happened, without stuffing a large output (a whole file
// or build log) into events and the database.
const resultLogLimit = 4000

// resultText flattens a tool result (string, content-block array, or arbitrary
// JSON) into readable text.
func resultText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.RawMessage:
		return resultText(rawToAny(typed))
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			text := resultText(item)
			if strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		for _, key := range []string{"text", "content", "output", "stdout", "message"} {
			if inner, ok := typed[key]; ok {
				if text := resultText(inner); strings.TrimSpace(text) != "" {
					return text
				}
			}
		}
		encoded, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(encoded)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(encoded)
	}
}

// rawToAny decodes a RawMessage into a generic value; on failure it returns
// the raw text.
func rawToAny(raw json.RawMessage) any {
	if len(raw) == 0 {
		return ""
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	return value
}
