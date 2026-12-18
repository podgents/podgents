package executor

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/desktopgate"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/filechanges"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
)

// runLease executes one lease until the attempt ends (result written to the local ledger).
func (e *Executor) runLease(ctx context.Context, lease *v1.RunLease) error {
	record := AttemptRecord{
		RunID: lease.RunID, AttemptID: lease.AttemptID, WorkspaceID: "", TopicID: lease.TopicID,
		AgentID: lease.AgentID, Tool: lease.Tool, StartedAt: time.Now().UTC(),
	}
	// The workspace ID comes from the dir ref (<workspace>/topics/<topic>/agents/<agent>).
	if workspaceID, ok := parseWorkspaceID(lease.DirRef); ok {
		record.WorkspaceID = workspaceID
	}
	dir, dirExisted, err := e.prepareDir(record.WorkspaceID, lease)
	if err != nil {
		e.finishWithFailure(record, "spawn", false, "workspace_dir_unusable", "workspace_dir_unusable", err)
		return err
	}
	record.Dir = dir
	e.cleanStaleRunProfiles(dir)
	// File change tracking: baseline is recorded before the tool starts. Sampling failure only
	// records a reason and does not affect execution.
	changes := filechanges.Begin(dir, filechanges.DefaultTimeout)

	// MCP injection normalizes first, then runs a real initialize probe: unreachable, auth
	// failure and protocol mismatch become coded failures at startup instead of fake replies.
	mcpServers, err := resolveLeaseMcp(lease.Execution)
	if err != nil {
		reason, stage, continueKey, retryable := classifyStartFailure(err)
		e.finishWithFailure(record, stage, retryable, continueKey, reason, err)
		return err
	}
	if len(mcpServers) > 0 {
		if err := toolchain.ProbeMcp(ctx, mcpServers, toolchain.McpProbeTimeout); err != nil {
			reason, stage, continueKey, retryable := classifyStartFailure(err)
			e.finishWithFailure(record, stage, retryable, continueKey, reason, err)
			return err
		}
	}

	reuse, gap := e.contextReuse(record, lease, dir, dirExisted)
	startedReq := v1.RunStartedRequest{
		AttemptID: lease.AttemptID, DaemonInstance: e.opts.DaemonInstance,
		Tool: lease.Tool, ToolVersion: lease.ToolVersion, Model: lease.Model,
		SessionReuse: reuse.sessionReuse, DirReuse: reuse.dirReuse,
		SessionRef: reuse.sessionID, DirRef: lease.DirRef, ContextGap: gap,
		StartedAt: record.StartedAt,
	}
	_, err = e.startRun(ctx, lease, startedReq)
	if err != nil {
		if reason := controlplane.ReasonOf(err); reason == "session_not_recorded" ||
			reason == "dir_not_recorded" || reason == "required_when_rebuilding_session" ||
			reason == "required_when_recreating_dir" {
			// The server cannot verify the resume: retry once by rebuilding and disclose the gap.
			// Also update reuse so the tool actually starts a fresh session with the full bootstrap prompt.
			reuse.sessionReuse = "rebuilt"
			reuse.sessionID = ""
			startedReq.SessionReuse = "rebuilt"
			startedReq.SessionRef = ""
			startedReq.DirReuse = "recreated"
			startedReq.ContextGap = "server_required_rebuild"
			_, err = e.startRun(ctx, lease, startedReq)
		}
		if err != nil {
			if controlplane.IsRejected(err) {
				// Deterministic rejection: repeating yields the same result.
				e.finishWithFailure(record, "context", false, "start_rejected", "start_rejected", err)
			} else {
				// Control plane temporarily unreachable: hand back to the scheduler; one deploy must not consume this attempt.
				e.finishWithFailure(record, "spawn", true, "retry_run", ReasonToolStartFailed, err)
			}
			return err
		}
	}

	// Cancellation may precede startup: check once so no tool process starts for a cancelled run.
	if cancelled, err := e.cancelRequested(ctx, lease); err == nil && cancelled {
		e.finishWithCancel(record, lease)
		return nil
	}

	// Write skills before starting: the tool discovers SKILL.md from the project dir, so it must exist first.
	vdMode, vdMeta := e.resolveVirtualDesktopMode(lease)
	runSkills := e.skillsForRunMode(lease.Execution.Skills, vdMode)
	if _, _, err := materializeSkills(dir, lease.Tool, runSkills); err != nil {
		e.finishWithFailure(record, "skills", false, "skill_write_failed", "skill_write_failed", err)
		return err
	}
	builtinEnv, err := e.ensureBuiltinSkillCLIs(ctx, lease)
	if err != nil {
		e.finishWithFailure(record, "skills", true, "retry_run", "builtin_cli_unavailable", err)
		return err
	}
	if lease.ForceNewSession {
		_ = e.store.ClearSession(record.WorkspaceID, record.TopicID, record.AgentID, record.Tool)
	}
	// Materialize attachments, then put local paths in the prompt: images and text are read as local files.
	// When resuming an active session with a delta ResumePrompt, scope attachments to newly arrived messages.
	usingResumePrompt := reuse.sessionReuse == "resumed" && strings.TrimSpace(lease.ResumePrompt) != ""
	attachmentsForRun := lease.Attachments
	if usingResumePrompt && lease.ResumeAfterSequence > 0 {
		deltaAttachments := make([]v1.RunAttachment, 0, len(lease.Attachments))
		for _, att := range lease.Attachments {
			if att.Sequence == 0 || att.Sequence > lease.ResumeAfterSequence {
				deltaAttachments = append(deltaAttachments, att)
			}
		}
		attachmentsForRun = deltaAttachments
	}
	materialized := e.materializeAttachments(ctx, lease.RunID, dir, attachmentsForRun)
	nativeSystemPrompt := toolchain.SupportsNativeSystemPrompt(tools.Tool(lease.Tool), lease.PromptPrefix)
	var systemPrompt string
	if nativeSystemPrompt {
		systemPrompt = lease.PromptPrefix
	}
	var prompt string
	if usingResumePrompt {
		prompt = lease.ResumePrompt + attachmentPromptSection(materialized)
	} else if nativeSystemPrompt {
		prompt = lease.DynamicContext + attachmentPromptSection(materialized)
	} else {
		prompt = lease.PromptPrefix + "\n\n" + lease.DynamicContext + attachmentPromptSection(materialized)
	}
	env := append(environmentPairs(lease.Execution), e.runCredentialEnv(lease, record.WorkspaceID)...)
	env = append(env, e.repositoryEnv(record.WorkspaceID)...)
	env = append(env, e.foregroundEnv(lease)...)
	env = append(env, e.virtualDesktopEnvForMode(dir, lease.AgentID, vdMode, vdMeta)...)
	env = append(env, builtinEnv.Env...)
	env = append(env, stageAttributionEnv(lease, env)...)
	defer desktopgate.ReleaseOwnerFromEnv(lease.RunID)
	defer e.recordStageRunStart(lease, record.WorkspaceID)()
	model := lease.Model
	officialEnv, officialModel, err := e.officialRuntimeEnv(lease, record.WorkspaceID)
	if err != nil {
		e.finishWithFailure(record, "spawn", false, "official_runtime_unusable", "official_runtime_unusable", err)
		return err
	}
	env = append(env, officialEnv...)
	if officialModel != "" {
		model = officialModel
	}
	logDir := e.opts.LogDir
	if logDir == "" {
		logDir = filepath.Join(e.layout.Root, "..", "logs")
	}
	// A desktop run loads only the shipped and workspace skills, so the toggles for skills
	// discovered in the user's directories do not apply to it.
	runtimeSkills := e.runtimeSkills(lease)
	e.prepareDesktopCursor(ctx)
	session, err := e.engine.Start(ctx, StartRequest{
		Tool: lease.Tool, Model: model, ThinkingLevel: lease.ThinkingLevel,
		ServiceTier: lease.ServiceTier, LaunchArgs: executionLaunchArgs(lease), Dir: dir,
		SessionID: reuse.sessionID, Resume: reuse.sessionReuse == "resumed",
		SystemPrompt: systemPrompt, Prompt: prompt, Timeout: e.opts.RunTimeout, Env: env, LogDir: logDir,
		RuntimeSkills: runtimeSkills, SkillsDir: skillsRoot(dir, lease.Tool),
		NoUserSkills: e.opts.NoUserSkills,
		Mcp:          mcpServers, McpDir: e.mcpDir(logDir), ShimDir: e.shimDirForRunMode(vdMode),
		ToolsDir: builtinEnv.BinDir, CLIDir: e.cliDir(), Binary: e.bundledBinary(lease),
	})
	if err != nil {
		reason, stage, continueKey, retryable := classifyStartFailure(err)
		e.finishWithFailure(record, stage, retryable, continueKey, reason, err)
		return err
	}
	record.PID = session.PID()
	if token, ok := processStartToken(record.PID); ok {
		record.PIDToken = token
	}
	_ = e.store.SaveAttempt(record)
	_ = e.store.SaveSession(record.WorkspaceID, record.TopicID, record.AgentID, record.Tool,
		session.SessionID(), dir)

	leaseDuration := time.Until(lease.LeaseExpiresAt)
	if leaseDuration <= 0 {
		leaseDuration = time.Minute
	}
	renewEvery := leaseDuration / time.Duration(e.opts.RenewFraction)
	if renewEvery < time.Second {
		renewEvery = time.Second
	}
	renewTicker := time.NewTicker(renewEvery)
	defer renewTicker.Stop()
	inputTicker := time.NewTicker(e.opts.InputPollInterval)
	defer inputTicker.Stop()

	waitCh := make(chan error, 1)
	go func() { waitCh <- session.Wait() }()

	// Control-plane polling: cancellation is not pushed as an event; the executor asks on a fixed
	// cadence so it does not depend on output density.
	controlTicker := time.NewTicker(e.opts.ControlPollInterval)
	defer controlTicker.Stop()
	// Log upload cadence: batch-send accumulated runtime log chunks.
	logTicker := time.NewTicker(logFlushInterval)
	defer logTicker.Stop()
	logs := newRunLogger(e.client, e.logger(), lease, e.opts.DaemonInstance)

	events := session.Events()
	var stop stopReason
	appendBroken := !lease.AppendSupported
	closeRequested := false
	var lastProgress time.Time
	// lastActivity is the time of the last tool event; only the idle watchdog reads it.
	lastActivity := time.Now()
	renewFailures := 0
	toolCalls := make([]v1.RunToolCall, 0, 8)
	errorText := ""

	// idleTicker starts only when an idle budget is configured (0 disables it).
	// The check cadence is at most a quarter of the budget, not a fixed 30s: a short budget
	// needs more frequent checks, or a 5-minute budget could be noticed only after 30s.
	var idleTicker *time.Ticker
	var idleCh <-chan time.Time
	if e.opts.IdleTimeout > 0 {
		poll := e.opts.IdleTimeout / 4
		if poll > idlePollInterval {
			poll = idlePollInterval
		}
		if poll <= 0 {
			poll = time.Second
		}
		idleTicker = time.NewTicker(poll)
		defer idleTicker.Stop()
		idleCh = idleTicker.C
	}

	// handleEvent processes one tool event: tool calls, logs and visible progress.
	// Extracted because events must be drained before finishing; when "process exited" and
	// "last event" are both ready, the last event (log and tool call) must not be lost.
	handleEvent := func(event Event) {
		// Explicit idle declarations warn the user without resetting the watchdog silence timer.
		if event.Kind != toolchain.EventToolIdle {
			lastActivity = time.Now()
		}
		applyToolEvent(event, &toolCalls, &errorText)
		if stream, content := logEntryFor(event); content != "" {
			logs.Add(stream, content)
		}
		// Forward only visible phases and tool calls; do not flood the topic with all output.
		if event.Kind == toolchain.EventToolStarted || event.Kind == toolchain.EventToolFinished ||
			event.Kind == toolchain.EventProgress {
			if time.Since(lastProgress) > time.Second || event.Kind != toolchain.EventProgress {
				lastProgress = time.Now()
				phase := "thinking"
				if event.Kind == toolchain.EventToolStarted {
					phase = "tool_call"
				} else if event.Kind == toolchain.EventToolFinished {
					phase = "tool_result"
				}
				_ = e.client.ReportProgress(ctx, lease.RunID, v1.RunProgressRequest{
					AttemptID: lease.AttemptID, DaemonInstance: e.opts.DaemonInstance,
					Phase:      phase,
					ToolCallID: event.ToolCallID, ToolName: event.ToolName,
					SummaryKey: event.Kind, ElapsedMS: event.DurationMS,
				})
			}
		}
		if event.Kind == toolchain.EventTurnCompleted || event.Kind == toolchain.EventFinished {
			if !closeRequested {
				closeRequested = true
				_ = session.CloseInput()
			}
		}
	}
	drainEvents := func() {
		for {
			select {
			case event, ok := <-events:
				if !ok {
					events = nil
					return
				}
				handleEvent(event)
			default:
				return
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			e.stopSession(session, lease.RunID)
			_ = session.Wait()
			if events != nil {
				for range events {
				}
			}
			if stop == stopCancelled {
				e.finishWithCancel(record, lease)
				return nil
			}
			e.finishWithFailure(record, "unknown", false, "daemon_stopped", "daemon_stopped", ctx.Err())
			return nil
		case event, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			handleEvent(event)
		case <-renewTicker.C:
			if stop != stopNone {
				continue
			}
			response, err := e.renewLease(ctx, lease)
			if err == nil {
				renewFailures = 0
				if response.CancelRequested && stop == stopNone {
					stop = stopCancelled
					e.stopSession(session, lease.RunID)
				}
				resetRenewTicker(renewTicker, response.LeaseExpiresAt, e.opts.RenewFraction, renewEvery)
				continue
			}
			// The control plane says this attempt no longer belongs here. Reconcile first: a failed
			// renew is only a symptom; reconciliation is the only trustworthy fact, and a working
			// process must not be killed without evidence.
			if controlplane.ErrLeaseLost(err) {
				if verdict, rerr := e.reconcileRunning(ctx, lease); rerr == nil {
					renewFailures = 0
					switch verdict.Action {
					case v1.ReconcileContinue:
						// The attempt is still ours: the lease was refreshed, keep running.
						resetRenewTicker(renewTicker, verdict.LeaseExpiresAt, e.opts.RenewFraction, renewEvery)
						continue
					case v1.ReconcileSubmitResult:
						// The control plane awaits the local result: settle and report the existing tool output.
						stop = stopSettle
						_ = session.CloseInput()
						continue
					default:
						// superseded / fail: nobody wants this attempt; terminate it and produce no more side effects.
						stop = stopLeaseLost
						e.stopSession(session, lease.RunID)
						continue
					}
				}
			} else if controlplane.ErrAttemptSuperseded(err) {
				// A new attempt took over: the local result is meaningless; settle quietly without reporting.
				stop = stopLeaseLost
				e.stopSession(session, lease.RunID)
				continue
			}
			// Transport failure, proxy 5xx, control-plane restart: keep running and retry with
			// seconds-scale backoff instead of failing the run.
			renewFailures++
			delay := renewRetryDelay(renewFailures)
			renewTicker.Reset(delay)
			if renewFailures == 1 || renewFailures%10 == 0 {
				e.logger().Warn("lease_renew_failed", "run_id", lease.RunID,
					"failures", renewFailures, "retry_in", delay.String(), "error", err.Error())
			}
		case <-controlTicker.C:
			if stop != stopNone {
				continue
			}
			cancelled, err := e.cancelRequested(ctx, lease)
			if err != nil || !cancelled {
				continue
			}
			stop = stopCancelled
			e.stopSession(session, lease.RunID)
		case <-idleCh:
			if stop != stopNone || time.Since(lastActivity) < e.opts.IdleTimeout {
				continue
			}
			// The tool is fully silent: settle as a hang instead of waiting for an arbitrary run limit.
			e.logger().Warn("run_idle_timeout", "run_id", lease.RunID,
				"idle", time.Since(lastActivity).String(), "budget", e.opts.IdleTimeout.String())
			stop = stopIdle
			e.stopSession(session, lease.RunID)
		case <-logTicker.C:
			logs.Flush(ctx)
		case <-inputTicker.C:
			if appendBroken || stop != stopNone {
				continue
			}
			e.deliverInputs(ctx, lease, session, &appendBroken)
		case waitErr := <-waitCh:
			drainEvents()
			logs.Flush(ctx)
			return e.finishAttempt(ctx, record, lease, session, reuse.sessionReuse == "resumed", waitErr, stop, lastActivity, toolCalls, errorText, changes)
		}
	}
}
