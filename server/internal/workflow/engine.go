package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

var errBreak = errors.New("workflow: break")

// errDetached ends the execution of a run whose budget ran out while an agent was still
// working. The run stays open: the agent's own outcome is what settles it.
var errDetached = errors.New("workflow: run detached")

// errShutdown pauses an in-flight execution when the control plane shuts down so a
// replacement process can resume the run without marking any step failed.
var errShutdown = errors.New("workflow: control plane shutting down")

// errLostLease stops an execution whose run was cancelled externally or claimed elsewhere.
var errLostLease = errors.New("workflow: run lease lost")

// execution carries one recipe run's in-memory state. The topic is created lazily on the first
// agent step so a recipe made only of conditions does not leave an empty chat behind.
type execution struct {
	service      *Service
	ctx          context.Context
	workflow     Workflow
	run          Run
	actorID      string
	topicID      string
	lastAgent    string
	leaseToken   string
	gate         *GateResult
	stepSeq      int
	last         string
	outputs      []string
	history      *stepHistory
	shuttingDown *atomic.Bool
	lostLease    *atomic.Bool
}

// execute is the background entry point. It is deliberately detached from the HTTP request:
// a manual run returns its run id immediately and keeps executing after the response.
func (s *Service) execute(runID, workflowID, workspaceID string) {
	if !s.acquireSlot() {
		return
	}
	defer func() { <-s.slots }()

	initCtx, initCancel := context.WithTimeout(context.Background(), 15*time.Second)
	run, err := s.loadRun(initCtx, workspaceID, runID)
	initCancel()
	if err != nil {
		s.logger().Error("workflow_run_load_failed", "run_id", runID, "error", err)
		return
	}
	if run.Status != StatusQueued {
		return
	}
	initCtx, initCancel = context.WithTimeout(context.Background(), 15*time.Second)
	workflow, err := s.workflowForRun(initCtx, workspaceID, workflowID, run)
	initCancel()
	if err != nil {
		s.finishRun(context.Background(), runID, StatusFailed, "", "workflow_not_found", time.Time{})
		return
	}
	leaseToken := s.newLeaseToken()
	claimCtx, claimCancel := context.WithTimeout(context.Background(), 10*time.Second)
	// The slot is held now. End the gate's budget pause atomically with the
	// lease claim so a crash or a competing worker cannot charge it twice.
	tag, err := s.pool.Exec(claimCtx, `WITH claimed AS (
		UPDATE workflow_runs
		SET status = 'running', started_at = coalesce(started_at, now()), detached_at = NULL,
		    lease_owner = $2, lease_expires_at = now() + make_interval(secs => $3)
		WHERE id = $1 AND status = 'queued' AND (started_at IS NULL) = $4
		RETURNING id
	), resumed AS (
		UPDATE workflow_run_steps g SET finished_at = clock_timestamp()
		FROM claimed WHERE g.run_id = claimed.id AND g.kind = 'human_gate'
		  AND g.status = 'succeeded' AND g.finished_at IS NULL
	)
	SELECT id FROM claimed`, runID, leaseToken, s.opts.LeaseTTL.Seconds(), run.StartedAt == nil)
	claimCancel()
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	// A submitted gate is queued again, but must replay its pinned history.
	if run.StartedAt != nil {
		s.resumeWithSlot(runID, workflowID, workspaceID, leaseToken)
		return
	}
	s.runExecution(run, workflow, leaseToken, s.opts.RunTimeout, nil)
}

// resumeWithSlot continues a running workflow whose previous owner exited while budget remained.
// The caller must already hold both a concurrency slot and leaseToken in workflow_runs.
func (s *Service) resumeWithSlot(runID, workflowID, workspaceID, leaseToken string) {
	initCtx, initCancel := context.WithTimeout(context.Background(), 15*time.Second)
	run, err := s.loadRun(initCtx, workspaceID, runID)
	initCancel()
	if err != nil {
		s.logger().Error("workflow_run_resume_load_failed", "run_id", runID, "error", err)
		s.releaseLease(runID, leaseToken)
		return
	}
	if run.Status != StatusRunning {
		return
	}
	startedAt := run.CreatedAt
	if run.StartedAt != nil {
		startedAt = *run.StartedAt
	}
	remaining := s.opts.RunTimeout - time.Since(startedAt)
	if remaining <= 0 {
		s.releaseLease(runID, leaseToken)
		return
	}
	initCtx, initCancel = context.WithTimeout(context.Background(), 15*time.Second)
	workflow, err := s.workflowForRun(initCtx, workspaceID, workflowID, run)
	initCancel()
	if err != nil {
		s.finishRun(context.Background(), runID, StatusFailed, "", "workflow_not_found", time.Time{})
		return
	}
	histCtx, histCancel := context.WithTimeout(context.Background(), 15*time.Second)
	history, err := s.loadStepHistory(histCtx, workspaceID, runID)
	histCancel()
	if err != nil {
		s.logger().Error("workflow_run_resume_steps_failed", "run_id", runID, "error", err)
		s.releaseLease(runID, leaseToken)
		return
	}
	s.runExecution(run, workflow, leaseToken, remaining, history)
}

func (s *Service) acquireSlot() bool {
	select {
	case <-s.shutdownCtx.Done():
		return false
	case s.slots <- struct{}{}:
		if s.shutdownCtx.Err() != nil {
			<-s.slots
			return false
		}
		return true
	}
}

func (s *Service) runExecution(run Run, workflow Workflow, leaseToken string, budget time.Duration, history *stepHistory) {
	runCtx, cancelRun := context.WithTimeout(context.Background(), budget)
	defer cancelRun()
	execCtx, cancelExec := context.WithCancel(runCtx)
	defer cancelExec()

	var shuttingDown atomic.Bool
	var lostLease atomic.Bool
	stopLease := make(chan struct{})
	leaseDone := make(chan struct{})
	go func() {
		defer close(leaseDone)
		ticker := time.NewTicker(s.leaseRenewInterval())
		defer ticker.Stop()
		for {
			select {
			case <-stopLease:
				return
			case <-s.shutdownCtx.Done():
				shuttingDown.Store(true)
				cancelExec()
				return
			case <-ticker.C:
				if !s.renewLease(run.ID, leaseToken) {
					lostLease.Store(true)
					cancelExec()
					return
				}
			}
		}
	}()

	actorID := run.CreatedBy
	if actorID == "" {
		actorID = workflow.CreatedBy
	}
	ex := &execution{
		service: s, ctx: execCtx, workflow: workflow, run: run,
		actorID: actorID, topicID: run.TopicID, history: history, leaseToken: leaseToken,
		shuttingDown: &shuttingDown, lostLease: &lostLease,
	}
	err := ex.executeSteps(workflow.Steps, "", 0)

	close(stopLease)
	<-leaseDone

	if errors.Is(err, errGateWaiting) {
		return
	}
	if shuttingDown.Load() || errors.Is(err, errShutdown) {
		s.releaseLease(run.ID, leaseToken)
		s.logger().Info("workflow_run_yielded_for_shutdown", "run_id", run.ID, "workflow_id", workflow.ID)
		return
	}
	if lostLease.Load() || errors.Is(err, errLostLease) {
		s.logger().Info("workflow_run_lease_lost", "run_id", run.ID, "workflow_id", workflow.ID)
		return
	}
	if errors.Is(err, errDetached) {
		s.markDetached(run.ID)
		s.logger().Info("workflow_run_detached", "run_id", run.ID, "workflow_id", workflow.ID)
		return
	}
	if err != nil {
		message := errorText(err)
		s.finishRun(execCtx, run.ID, StatusFailed, ex.last, message, time.Time{})
		s.logger().Info("workflow_run_failed", "run_id", run.ID, "workflow_id", workflow.ID, "reason", message)
		return
	}
	s.finishRun(execCtx, run.ID, StatusSucceeded, ex.last, "", time.Time{})
}

func (s *Service) renewLease(runID, leaseToken string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tag, err := s.pool.Exec(ctx, `
		UPDATE workflow_runs
		SET lease_expires_at = now() + make_interval(secs => $3)
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		runID, leaseToken, s.opts.LeaseTTL.Seconds())
	if err != nil {
		// Transient DB errors keep the current execution alive until the lease actually expires.
		s.logger().Warn("workflow_run_lease_renew_failed", "run_id", runID, "error", err)
		return true
	}
	return tag.RowsAffected() == 1
}

func (s *Service) releaseLease(runID, leaseToken string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(ctx, `
		UPDATE workflow_runs
		SET lease_owner = '', lease_expires_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		runID, leaseToken); err != nil {
		s.logger().Error("workflow_run_lease_release_failed", "run_id", runID, "error", err)
	}
}

// markDetached records that the execution let go of the run while an agent kept working,
// so the sweep can tell a spent budget from a lost process.
func (s *Service) markDetached(runID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(ctx, `
		UPDATE workflow_runs
		SET detached_at = now(), lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status = 'running'`, runID); err != nil {
		s.logger().Error("workflow_run_detach_failed", "run_id", runID, "error", err)
	}
}

// runDefinition is the snapshot pinned when a run is queued. Editing the
// workflow afterwards must not change what this run executes.
type runDefinition struct {
	Name            string `json:"name"`
	WorkGroupID     string `json:"work_group_id"`
	BotAgentID      string `json:"bot_agent_id,omitempty"`
	TargetTopicID   string `json:"target_topic_id,omitempty"`
	SilentOnNoReply bool   `json:"silent_on_no_reply,omitempty"`
	SlotID          string `json:"slot_id,omitempty"`
	HideTopic       bool   `json:"hide_topic"`
	Steps           []Step `json:"steps"`
}

func (s *Service) workflowForRun(ctx context.Context, workspaceID, workflowID string, run Run) (Workflow, error) {
	if len(run.Definition) > 2 {
		var pinned runDefinition
		if err := json.Unmarshal(run.Definition, &pinned); err == nil && pinned.Steps != nil {
			return Workflow{
				ID: workflowID, WorkspaceID: workspaceID, Name: pinned.Name,
				WorkGroupID: pinned.WorkGroupID, BotAgentID: pinned.BotAgentID,
				TargetTopicID: pinned.TargetTopicID, SilentOnNoReply: pinned.SilentOnNoReply,
				SlotID: pinned.SlotID, HideTopic: pinned.HideTopic,
				Steps: pinned.Steps, CreatedBy: run.CreatedBy,
			}, nil
		}
	}
	return s.loadWorkflow(ctx, workspaceID, workflowID)
}

func (s *Service) loadRun(ctx context.Context, workspaceID, runID string) (Run, error) {
	if _, err := uuid.Parse(runID); err != nil {
		return Run{}, notFound()
	}
	run, err := scanRun(s.pool.QueryRow(ctx, `
		SELECT id::text, workspace_id::text, workflow_id::text, status, trigger,
		       input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		       definition_version, definition, created_at, CASE WHEN status = 'running' THEN `+budgetStart+` ELSE started_at END, finished_at
		FROM workflow_runs WHERE workspace_id = $1 AND id = $2`, workspaceID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, notFound()
	}
	return run, err
}

func (s *Service) loadWorkflow(ctx context.Context, workspaceID, workflowID string) (Workflow, error) {
	item, err := scanWorkflow(s.pool.QueryRow(ctx, `
		SELECT `+workflowColumns+`
		FROM workflows w
		LEFT JOIN work_groups g ON g.id = w.work_group_id AND g.workspace_id = w.workspace_id
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL`, workspaceID, workflowID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Workflow{}, notFound()
	}
	return item, err
}

// finishRun records the terminal status. It always writes on its own short-lived context: the
// execution context can be spent by a long step or cancelled on shutdown, and the run would
// otherwise stay "running" forever. A zero end time means "now".
func (s *Service) finishRun(ctx context.Context, runID, status, output, message string, endedAt time.Time) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(writeCtx, `UPDATE workflow_runs
		SET status = $2, output = $3, error = $4, finished_at = coalesce($5::timestamptz, now()),
		    lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status IN ('queued', 'running')`,
		runID, status, truncateRunes(output, 20000), message, stamp(endedAt)); err != nil {
		s.logger().Error("workflow_run_finish_failed", "run_id", runID, "error", err)
	}
}

// stamp passes a zero end time as NULL so the statement writes its own now(); pgx would
// otherwise encode it as year 1.
func stamp(at time.Time) any {
	if at.IsZero() {
		return nil
	}
	return at
}

// executeSteps walks one level of the tree. errBreak is the only control-flow error and is
// consumed by the nearest loop.
func (ex *execution) executeSteps(steps []Step, parentID string, iteration int) error {
	for _, step := range steps {
		if err := ex.executeStep(step, parentID, iteration); err != nil {
			return err
		}
	}
	return nil
}

func (ex *execution) executeStep(step Step, parentID string, iteration int) error {
	switch step.Kind {
	case StepAgent:
		return ex.executeAgentStep(step, parentID, iteration)
	case StepHumanGate:
		return ex.executeGate(step, parentID, iteration)
	case StepHandoff:
		return ex.executeHandoffStep(step, parentID, iteration)
	case StepCondition:
		return ex.executeConditionStep(step, parentID, iteration)
	case StepLoop:
		return ex.runLoop(step, parentID, iteration)
	case StepBreak:
		if _, ok := ex.history.pop(step.ID, parentID, iteration); ok {
			ex.stepSeq++
			return errBreak
		}
		recordID, err := ex.startStep(step, parentID, iteration, "")
		if err != nil {
			return err
		}
		ex.finishStep(recordID, StatusSucceeded, "break", "")
		return errBreak
	default:
		return fmt.Errorf("workflow: unknown step kind %q", step.Kind)
	}
}

func (ex *execution) executeAgentStep(step Step, parentID string, iteration int) error {
	if rec, ok := ex.history.pop(step.ID, parentID, iteration); ok {
		ex.stepSeq++
		switch rec.status {
		case StatusSucceeded:
			ex.keep(rec.output)
			ex.lastAgent = ex.resolveWorkItemAgent(rec.workItemID, step.AgentID)
			return nil
		case StatusRunning:
			return ex.resumeAgentStep(step, rec)
		default:
			return stepFailure(rec)
		}
	}
	recordID, err := ex.startStep(step, parentID, iteration, step.Instruction)
	if err != nil {
		return err
	}
	output, err := ex.runAgentStep(step, recordID)
	if err != nil {
		ex.failStep(recordID, output, err)
		return err
	}
	ex.finishStep(recordID, StatusSucceeded, output, "")
	return nil
}

func (ex *execution) executeHandoffStep(step Step, parentID string, iteration int) error {
	if rec, ok := ex.history.pop(step.ID, parentID, iteration); ok {
		ex.stepSeq++
		switch rec.status {
		case StatusSucceeded:
			ex.keep(rec.output)
			ex.lastAgent = ex.resolveWorkItemAgent(rec.workItemID, step.AgentID)
			return nil
		case StatusRunning:
			return ex.resumeHandoffStep(step, rec)
		default:
			return stepFailure(rec)
		}
	}
	recordID, err := ex.startStep(step, parentID, iteration, step.Note)
	if err != nil {
		return err
	}
	output, err := ex.handoffStep(step, ex.renderInstruction(step.Note), recordID)
	if err != nil {
		ex.failStep(recordID, output, err)
		return err
	}
	ex.keep(output)
	ex.finishStep(recordID, StatusSucceeded, output, "")
	return nil
}

func (ex *execution) executeConditionStep(step Step, parentID string, iteration int) error {
	var recordID string
	var label string
	var branch []Step
	if rec, ok := ex.history.pop(step.ID, parentID, iteration); ok {
		ex.stepSeq++
		switch rec.status {
		case StatusSucceeded:
			branch = step.FalseSteps
			if strings.HasPrefix(rec.output, "true") {
				branch = step.TrueSteps
			}
			if err := ex.executeSteps(branch, step.ID, iteration); err != nil {
				return err
			}
			if strings.Contains(rec.output, "break") {
				return errBreak
			}
			return nil
		case StatusRunning:
			recordID = rec.id
			switch rec.output {
			case "true":
				label = "true"
				branch = step.TrueSteps
			case "false":
				label = "false"
				branch = step.FalseSteps
			default:
				if detected, found := ex.history.detectConditionBranch(step, iteration); found {
					label = detected
					if detected == "true" {
						branch = step.TrueSteps
					} else {
						branch = step.FalseSteps
					}
					ex.setStepOutput(recordID, label)
				}
			}
		default:
			return stepFailure(rec)
		}
	} else {
		var err error
		recordID, err = ex.startStep(step, parentID, iteration, step.Condition)
		if err != nil {
			return err
		}
	}
	if label == "" {
		matched, err := ex.evaluate(step.Condition)
		if err != nil {
			ex.failStep(recordID, "", err)
			return err
		}
		branch = step.FalseSteps
		label = "false"
		if matched {
			branch = step.TrueSteps
			label = "true"
		}
		ex.setStepOutput(recordID, label)
	}
	err := ex.executeSteps(branch, step.ID, iteration)
	if errors.Is(err, errBreak) {
		ex.finishStep(recordID, StatusSucceeded, label+" / break", "")
		return err
	}
	if err != nil {
		ex.failStep(recordID, label, err)
		return err
	}
	ex.finishStep(recordID, StatusSucceeded, label, "")
	return nil
}

func (ex *execution) runLoop(step Step, parentID string, iteration int) error {
	maxIterations := step.MaxIterations
	if maxIterations <= 0 {
		maxIterations = defaultLoopRepeats
	}
	var recordID string
	if rec, ok := ex.history.pop(step.ID, parentID, iteration); ok {
		ex.stepSeq++
		switch rec.status {
		case StatusSucceeded:
			replayLimit := maxIterations
			if executedRounds, parsed := parseLoopExecutedRounds(rec.output); parsed {
				replayLimit = executedRounds
			}
			for round := 1; round <= replayLimit; round++ {
				if !ex.history.hasChildInIteration(step.ID, round) {
					break
				}
				err := ex.executeSteps(step.Body, step.ID, round)
				if errors.Is(err, errBreak) {
					break
				}
				if err != nil {
					return err
				}
			}
			return nil
		case StatusRunning:
			recordID = rec.id
		default:
			return stepFailure(rec)
		}
	} else {
		var err error
		recordID, err = ex.startStep(step, parentID, iteration, step.Condition)
		if err != nil {
			return err
		}
	}
	completed := 0
	broke := false
	for round := 1; round <= maxIterations; round++ {
		replayingRound := ex.history.hasChildInIteration(step.ID, round)
		if !replayingRound && strings.TrimSpace(step.Condition) != "" {
			keep, err := ex.evaluate(step.Condition)
			if err != nil {
				ex.failStep(recordID, fmt.Sprintf("round %d", completed), err)
				return err
			}
			if !keep {
				break
			}
		}
		err := ex.executeSteps(step.Body, step.ID, round)
		if errors.Is(err, errBreak) {
			broke = true
			break
		}
		if err != nil {
			ex.failStep(recordID, fmt.Sprintf("round %d", completed), err)
			return err
		}
		completed++
	}
	summary := fmt.Sprintf("rounds=%d", completed)
	if broke {
		summary += " break"
	}
	ex.finishStep(recordID, StatusSucceeded, summary, "")
	return nil
}

func (ex *execution) startStep(step Step, parentID string, iteration int, input string) (string, error) {
	ex.stepSeq++
	var id string
	err := ex.service.pool.QueryRow(ex.ctx, `
		INSERT INTO workflow_run_steps (
			workspace_id, run_id, step_id, parent_step_id, kind, status, iteration, input, started_at
		) VALUES ($1, $2, $3, $4, $5, 'running', $6, $7, now())
		RETURNING id::text`,
		ex.run.WorkspaceID, ex.run.ID, step.ID, parentID, step.Kind, iteration,
		truncateRunes(input, 4000)).Scan(&id)
	if err != nil {
		return "", unavailable()
	}
	return id, nil
}

func (ex *execution) setStepDecision(stepID, decisionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = ex.service.pool.Exec(ctx, `UPDATE workflow_run_steps SET decision_id = $2 WHERE id = $1`, stepID, decisionID)
}

func (ex *execution) setStepOutput(stepID, output string) {
	if stepID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = ex.service.pool.Exec(ctx,
		`UPDATE workflow_run_steps SET output = $2 WHERE id = $1 AND status = 'running'`,
		stepID, truncateRunes(output, 12000))
}

func (ex *execution) finishStep(id, status, output, message string) {
	ex.service.finishStep(id, status, output, message, time.Time{})
}

// failStep closes a step on its way out, except when the execution is letting go of a run
// because the budget expired while an agent is still working, the control plane is shutting
// down, or the lease was lost.
func (ex *execution) failStep(recordID, output string, err error) {
	if errors.Is(err, errGateWaiting) || errors.Is(err, errDetached) || errors.Is(err, errShutdown) || errors.Is(err, errLostLease) {
		return
	}
	ex.finishStep(recordID, StatusFailed, output, errorText(err))
}

// finishStep closes a step record. It keeps its own short context so the trace is
// written even when the recipe's context is already spent.
func (s *Service) finishStep(id, status, output, message string, endedAt time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = s.pool.Exec(ctx, `UPDATE workflow_run_steps
		SET status = $2, output = $3, error = $4, finished_at = coalesce($5::timestamptz, now())
		WHERE id = $1 AND status = 'running'`,
		id, status, truncateRunes(output, 12000), message, stamp(endedAt))
}

// linkStep records the work item a step is waiting on, so a run whose process
// disappears can still be concluded from the agent's own outcome.
func (ex *execution) linkStep(recordID, workItemID string) {
	if recordID == "" || workItemID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = ex.service.pool.Exec(ctx,
		`UPDATE workflow_run_steps SET work_item_id = $2 WHERE id = $1`, recordID, workItemID)
}

// runAgentStep posts a message into the recipe's private topic and waits for the
// existing run scheduler to execute it. Group steps may target the first handler,
// a fixed member, or the group's routing rules; the last option is evaluated by
// the topic service so a recipe and a live handoff use the same decision path.
func (ex *execution) runAgentStep(step Step, recordID string) (string, error) {
	created, err := ex.ensureTopic(step, recordID)
	if err != nil {
		return "", err
	}
	if created.ID != "" {
		output, err := ex.waitForMessage(created, ex.lastAgent, recordID)
		if err != nil {
			return "", err
		}
		return ex.keep(output), nil
	}

	prompt := ex.renderInstruction(step.Instruction)
	mode := step.Target
	if ex.workflow.WorkGroupID == "" {
		mode = TargetFixed
	}
	if ex.workflow.WorkGroupID != "" && mode == "" {
		// Existing group recipes without an explicit target keep the first-handler
		// behavior; new steps choose first, fixed or rule in the editor.
		mode = TargetFirst
	}
	switch mode {
	case TargetRule:
		output, err := ex.handoffStep(step, prompt, recordID)
		if err != nil {
			return "", err
		}
		return ex.keep(output), nil
	case TargetFirst:
		target, err := ex.firstTarget()
		if err != nil {
			return "", err
		}
		return ex.postAndWait(prompt, target, recordID)
	case TargetFixed:
		if step.AgentID == "" {
			return "", fmt.Errorf("workflow: agent step has no agent")
		}
		return ex.postAndWait(prompt, step.AgentID, recordID)
	default:
		return "", fmt.Errorf("workflow: unknown agent target %q", mode)
	}
}

// postAndWait queues a work item on the topic (silently for bot routines with silent_on_no_reply)
// and waits for its causal run chain to settle.
func (ex *execution) postAndWait(prompt, target, recordID string) (string, error) {
	if ex.workflow.TargetTopicID != "" && ex.workflow.BotAgentID != "" && target == ex.workflow.BotAgentID && ex.workflow.SilentOnNoReply {
		sourceKey := fmt.Sprintf("automation_run:%s:step:%s", ex.run.ID, recordID)
		work, err := ex.enqueueSilentRoutine(target, prompt, sourceKey)
		if err != nil {
			return "", err
		}
		output, err := ex.waitForWorkItem(work.ID, recordID)
		if err != nil {
			return "", err
		}
		ex.lastAgent = target
		return ex.keep(output), nil
	}
	message, err := ex.post(prompt, target, recordID)
	if err != nil {
		return "", err
	}
	if ex.workflow.BotAgentID != "" && target == ex.workflow.BotAgentID {
		var workID string
		if qErr := ex.service.pool.QueryRow(ex.ctx, `
			SELECT id::text FROM topic_work_items
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND source_event_key = $4`,
			ex.workflow.WorkspaceID, ex.topicID, target, "message:"+message.ID).Scan(&workID); qErr == nil && workID != "" {
			ex.recordBotRoutineWakeup(target, prompt, workID)
		}
	}
	output, err := ex.waitForMessage(message, target, recordID)
	if err != nil {
		return "", err
	}
	ex.lastAgent = target
	return ex.keep(output), nil
}

func (ex *execution) effectiveSlotID(target string) string {
	slotID := strings.TrimSpace(ex.workflow.SlotID)
	if slotID == "" && ex.workflow.BotAgentID != "" && target == ex.workflow.BotAgentID && ex.service.botHook != nil {
		slotID = ex.service.botHook.ResolveRoutineSlot(ex.ctx, ex.workflow.WorkspaceID, target, slotID)
	}
	return slotID
}

func (ex *execution) messageMeta(target, recordID string) map[string]any {
	meta := map[string]any{"automation_run_id": ex.run.ID}
	if recordID != "" {
		meta["automation_step_id"] = recordID
	}
	if slotID := ex.effectiveSlotID(target); slotID != "" {
		meta["slot_id"] = slotID
	}
	return meta
}

func (ex *execution) enqueueSilentRoutine(agentID, prompt, sourceKey string) (topic.WorkItem, error) {
	if ex.service.botHook != nil {
		return ex.service.botHook.EnqueueSilentRoutineWork(ex.ctx, ex.workflow.WorkspaceID, ex.topicID,
			agentID, ex.actorID, sourceKey, ex.workflow.ID, prompt, ex.workflow.SlotID)
	}
	tx, err := ex.service.pool.Begin(ex.ctx)
	if err != nil {
		return topic.WorkItem{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ex.ctx) }()
	work, err := ex.service.topics.EnqueueSilentWorkTx(ex.ctx, tx, ex.workflow.WorkspaceID, ex.topicID,
		agentID, ex.actorID, sourceKey, []string{topic.TriggerAutomation})
	if err != nil {
		return topic.WorkItem{}, err
	}
	effectiveSlot := strings.TrimSpace(ex.workflow.SlotID)
	if effectiveSlot == "" {
		_ = tx.QueryRow(ex.ctx, `
			SELECT wake_slot_id FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
			ex.workflow.WorkspaceID, agentID).Scan(&effectiveSlot)
		effectiveSlot = strings.TrimSpace(effectiveSlot)
	}
	if _, err := tx.Exec(ex.ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
			origin_user_id, prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,'routine',$3,'system','workflow',NULLIF($4,'')::uuid,$5,$6,$7,'queued',$8,$7)
		ON CONFLICT (workspace_id, work_item_id) WHERE work_item_id IS NOT NULL DO NOTHING`,
		ex.workflow.WorkspaceID, agentID, ex.workflow.ID, strings.TrimSpace(ex.actorID),
		strings.TrimSpace(prompt), effectiveSlot, ex.service.now().UTC(), work.ID); err != nil {
		return topic.WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ex.ctx); err != nil {
		return topic.WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return work, nil
}

func (ex *execution) recordBotRoutineWakeup(agentID, prompt, workItemID string) {
	if ex.service.botHook != nil {
		if err := ex.service.botHook.RecordRoutineWakeup(ex.ctx, ex.workflow.WorkspaceID, agentID,
			ex.actorID, ex.workflow.ID, prompt, ex.workflow.SlotID, workItemID); err != nil {
			ex.service.logger().Warn("workflow_bot_wakeup_record_failed",
				"workflow_id", ex.workflow.ID, "agent_id", agentID, "error", err)
		}
		return
	}
	// Fallback when BotHook is not wired (e.g. isolated workflow tests): persist wakeup so slot_id
	// and dynamic wakeup prompt injection still resolve cleanly.
	_, _ = ex.service.pool.Exec(ex.ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
			origin_user_id, prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,'routine',$3,'system','workflow',NULLIF($4,'')::uuid,$5,$6,$7,'queued',NULLIF($8,'')::uuid,$7)
		ON CONFLICT (workspace_id, work_item_id) WHERE work_item_id IS NOT NULL DO NOTHING`,
		ex.workflow.WorkspaceID, agentID, ex.workflow.ID, strings.TrimSpace(ex.actorID),
		strings.TrimSpace(prompt), strings.TrimSpace(ex.workflow.SlotID), ex.service.now().UTC(), workItemID)
}

func (ex *execution) keep(output string) string {
	if output != "" {
		ex.last = output
		ex.outputs = append(ex.outputs, output)
	}
	return output
}

func (ex *execution) ensureTopic(step Step, recordID string) (topic.Message, error) {
	if ex.topicID != "" {
		return topic.Message{}, nil
	}
	if ex.workflow.TargetTopicID != "" {
		var alive bool
		if err := ex.service.pool.QueryRow(ex.ctx, `
			SELECT EXISTS (
				SELECT 1 FROM topics WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			)`, ex.workflow.WorkspaceID, ex.workflow.TargetTopicID).Scan(&alive); err != nil {
			return topic.Message{}, unavailable()
		}
		if !alive {
			return topic.Message{}, fmt.Errorf("workflow: target topic unavailable")
		}
		ex.topicID = ex.workflow.TargetTopicID
		if _, err := ex.service.pool.Exec(ex.ctx,
			`UPDATE workflow_runs SET topic_id = $2 WHERE workspace_id = $1 AND id = $3`,
			ex.workflow.WorkspaceID, ex.topicID, ex.run.ID); err != nil {
			return topic.Message{}, unavailable()
		}
		return topic.Message{}, nil
	}
	owner := ex.actorID
	if owner == "" {
		return topic.Message{}, fmt.Errorf("workflow: creator missing")
	}
	if ex.workflow.WorkGroupID != "" && step.Target == TargetRule {
		return topic.Message{}, fmt.Errorf("workflow: rule target needs a previous agent")
	}
	target := step.AgentID
	if ex.workflow.WorkGroupID != "" {
		first, roster, err := ex.loadGroupRoster()
		if err != nil {
			return topic.Message{}, err
		}
		if len(roster) == 0 {
			return topic.Message{}, fmt.Errorf("workflow: work group has no agents")
		}
		target = first
		if target == "" {
			target = roster[0]
		}
		if step.Target == TargetFixed && step.AgentID != "" {
			target = step.AgentID
		}
	}
	if target == "" {
		return topic.Message{}, fmt.Errorf("workflow: agent step has no agent")
	}
	input := ex.runTopicInput()
	input.FirstMessage = topic.MessageInput{
		BodyFormat: "markdown", Body: ex.renderInstruction(step.Instruction),
		Mentions: []string{target}, Meta: ex.messageMeta(target, recordID),
	}
	created, err := ex.service.topics.CreateWithActor(ex.ctx, ex.workflow.WorkspaceID,
		topic.UserActor(owner), input, topic.RequestMeta{})
	if err != nil {
		return topic.Message{}, err
	}
	ex.topicID = created.ID
	ex.lastAgent = target
	if _, err := ex.service.pool.Exec(ex.ctx,
		`UPDATE workflow_runs SET topic_id = $2 WHERE workspace_id = $1 AND id = $3`,
		ex.workflow.WorkspaceID, ex.topicID, ex.run.ID); err != nil {
		return topic.Message{}, unavailable()
	}
	var message topic.Message
	if err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT id::text, topic_id::text, sequence, author_kind, author_id, body_format, body,
		       coalesce(mentions::text[], '{}'::text[]), state, created_at
		FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2
		ORDER BY sequence LIMIT 1`,
		ex.workflow.WorkspaceID, ex.topicID).Scan(&message.ID, &message.TopicID, &message.Sequence,
		&message.AuthorKind, &message.AuthorID, &message.BodyFormat, &message.Body,
		&message.Mentions, &message.State, &message.CreatedAt); err != nil {
		return topic.Message{}, unavailable()
	}
	message.CreatedAt = message.CreatedAt.UTC()
	return message, nil
}

func (ex *execution) runTopicInput() topic.CreateInput {
	input := topic.CreateInput{
		Title:                  truncateRunes("自动化 · "+ex.workflow.Name, 80),
		Visibility:             "private",
		Mode:                   "directed",
		Owner:                  &topic.ParticipantInput{Kind: "user", ID: ex.actorID},
		SuppressWorkflowEvents: true,
		Hidden:                 ex.workflow.HideTopic,
	}
	if ex.workflow.WorkGroupID != "" {
		input.GroupID = ex.workflow.WorkGroupID
	} else {
		for _, agentID := range recipeAgentIDs(ex.workflow.Steps) {
			input.Participants = append(input.Participants, topic.ParticipantInput{Kind: "agent", ID: agentID})
		}
	}
	return input
}

func recipeAgentIDs(steps []Step) []string {
	seen := map[string]bool{}
	order := make([]string, 0)
	var walk func([]Step)
	walk = func(items []Step) {
		for _, step := range items {
			if step.Kind == StepAgent && step.AgentID != "" && !seen[step.AgentID] {
				seen[step.AgentID] = true
				order = append(order, step.AgentID)
			}
			walk(step.TrueSteps)
			walk(step.FalseSteps)
			walk(step.Body)
		}
	}
	walk(steps)
	return order
}

func (ex *execution) loadGroupRoster() (string, []string, error) {
	var first string
	var roster []string
	err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT coalesce(g.first_handler_agent_id::text, ''),
		       coalesce(array_agg(gm.agent_id::text ORDER BY gm.added_at)
		                FILTER (WHERE gm.agent_id IS NOT NULL), '{}')
		FROM work_groups g
		LEFT JOIN work_group_members gm
		  ON gm.workspace_id = g.workspace_id AND gm.group_id = g.id
		WHERE g.workspace_id = $1 AND g.id = $2 AND g.deleted_at IS NULL
		GROUP BY g.id, g.first_handler_agent_id`,
		ex.workflow.WorkspaceID, ex.workflow.WorkGroupID).Scan(&first, &roster)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, fmt.Errorf("workflow: work group not found")
	}
	if err != nil {
		return "", nil, unavailable()
	}
	known := map[string]bool{}
	for _, id := range roster {
		known[id] = true
	}
	if !known[first] {
		first = ""
	}
	return first, roster, nil
}

func (ex *execution) post(body, mention, recordID string) (topic.Message, error) {
	owner := ex.actorID
	if ex.topicID == "" {
		return topic.Message{}, fmt.Errorf("workflow: topic missing")
	}
	return ex.service.topics.PostMessage(ex.ctx, ex.workflow.WorkspaceID, ex.topicID,
		topic.UserActor(owner), topic.MessageInput{
			BodyFormat: "markdown", Body: body, Mentions: []string{mention},
			ClientMessageID: uuid.NewString(),
			Meta:            ex.messageMeta(mention, recordID),
		}, topic.RequestMeta{})
}

// Limit only the rendered handoff, including its ellipsis. The full previous
// result stays available to conditions, other steps and the run trace.
func handoffNote(rendered string) string {
	if utf8.RuneCountInString(rendered) <= maxHandoffNote {
		return rendered
	}
	return truncateRunes(rendered, maxHandoffNote-1)
}

// handoffStep evaluates the group's routing rules and waits for the resulting
// work item, including any further handoffs in the same chain.
func (ex *execution) handoffStep(step Step, note, recordID string) (string, error) {
	if ex.workflow.WorkGroupID == "" {
		return "", fmt.Errorf("workflow: handoff requires a work group")
	}
	if ex.topicID == "" {
		return "", fmt.Errorf("workflow: handoff needs a previous agent")
	}
	if ex.lastAgent == "" {
		return "", fmt.Errorf("workflow: no previous agent to hand off from")
	}
	sourceRun, _ := ex.lastRunForAgent()
	result, err := ex.service.topics.Handoff(ex.ctx, ex.workflow.WorkspaceID,
		topic.UserActor(ex.actorID), topic.HandoffInput{
			TopicID: ex.topicID, FromAgentID: ex.lastAgent, ToAgentID: step.AgentID,
			Outcome: step.Outcome, Note: handoffNote(note), SourceRunID: sourceRun,
			AutomationRunID: ex.run.ID,
			DedupeKey:       fmt.Sprintf("workflow:%s:%d", ex.run.ID, ex.stepSeq),
		}, topic.RequestMeta{})
	if err != nil {
		return "", err
	}
	if recordID != "" {
		ex.setStepDecision(recordID, result.Decision.ID)
	}
	if result.WorkItem == nil {
		return "", nil
	}
	target := ""
	if len(result.Decision.TargetAgentIDs) == 1 {
		target = result.Decision.TargetAgentIDs[0]
	}
	output, err := ex.waitForWorkItem(result.WorkItem.ID, recordID)
	if err != nil {
		return "", err
	}
	if target != "" {
		ex.lastAgent = target
	}
	return output, nil
}

// lastRunForAgent links a workflow handoff to the run that produced the work,
// so a downstream handoff stays part of the same wait chain.
func (ex *execution) lastRunForAgent() (string, error) {
	var runID string
	err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT id::text FROM runs
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3
		ORDER BY created_at DESC LIMIT 1`,
		ex.workflow.WorkspaceID, ex.topicID, ex.lastAgent).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", unavailable()
	}
	return runID, nil
}

func (ex *execution) firstTarget() (string, error) {
	first, roster, err := ex.loadGroupRoster()
	if err != nil {
		return "", err
	}
	if first != "" {
		return first, nil
	}
	if len(roster) == 0 {
		return "", fmt.Errorf("workflow: work group has no agents")
	}
	return roster[0], nil
}

// waitForMessage resolves the work item created by one message and waits for
// that work item's causal chain, not unrelated work in the topic.
func (ex *execution) waitForMessage(message topic.Message, target, recordID string) (string, error) {
	var workID string
	if err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT id::text FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND source_event_key = $4`,
		ex.workflow.WorkspaceID, ex.topicID, target, "message:"+message.ID).Scan(&workID); err != nil {
		return "", fmt.Errorf("workflow: no agent was triggered")
	}
	return ex.waitForWorkItem(workID, recordID)
}

// waitForWorkItem waits for one work item and every handoff it caused to settle.
// Runs are collected from the same chain, so concurrent human messages in a live
// topic cannot extend a step. The recipe's own budget is the only clock: an agent
// that is still working is not a failure, so the step waits for its real outcome.
func (ex *execution) waitForWorkItem(workID, recordID string) (string, error) {
	ex.linkStep(recordID, workID)
	for {
		pending, active, runs, err := ex.service.chainState(ex.ctx, ex.workflow.WorkspaceID, workID)
		if err != nil {
			if interrupt := ex.ctxInterruption(); interrupt != nil {
				return "", interrupt
			}
			return "", err
		}
		if pending == 0 && active == 0 {
			if runs == 0 {
				return "", fmt.Errorf("workflow: no agent was triggered")
			}
			return ex.service.collectRuns(ex.ctx, ex.workflow.WorkspaceID, workID)
		}
		select {
		case <-ex.ctx.Done():
			return "", ex.ctxInterruption()
		case <-time.After(ex.service.opts.PollInterval):
		}
	}
}

// chainRunsCTE resolves every work item in a step's causal handoff chain and every
// run that executed them, either directly via runs.work_item_id or after being
// absorbed into an in-flight run via a consumed run_inputs record. For absorbed
// inputs, only handoffs created after the input's watermark belong to the chain.
const chainRunsCTE = `
	WITH RECURSIVE chain AS (
		SELECT id FROM topic_work_items WHERE workspace_id = $1 AND id = $2
		UNION
		SELECT w.id
		FROM chain c
		LEFT JOIN runs r
		  ON r.workspace_id = $1 AND r.work_item_id = c.id
		LEFT JOIN run_inputs ri
		  ON ri.workspace_id = $1 AND ri.work_item_id = c.id AND ri.state = 'consumed'
		JOIN topic_handoffs h
		  ON h.workspace_id = $1
		 AND (h.source_run_id = r.id OR h.source_run_id = ri.run_id)
		JOIN topic_work_items w
		  ON w.workspace_id = h.workspace_id AND w.trigger_handoff_id = h.id
		 AND (h.source_run_id = r.id OR (h.source_run_id = ri.run_id AND w.input_watermark > ri.watermark))
	),
	chain_runs AS (
		SELECT r.id
		FROM runs r
		JOIN chain c ON c.id = r.work_item_id
		WHERE r.workspace_id = $1
		UNION
		SELECT ri.run_id AS id
		FROM run_inputs ri
		JOIN chain c ON c.id = ri.work_item_id
		WHERE ri.workspace_id = $1 AND ri.state = 'consumed'
	)`

// chainState counts the work items and runs a step is still waiting on. The chain
// follows handoffs, so a group step settles only after every handoff it caused.
func (s *Service) chainState(ctx context.Context, workspaceID, workID string) (int, int, int, error) {
	var pending, active, runs int
	err := s.pool.QueryRow(ctx, chainRunsCTE+`
		SELECT
			(SELECT count(*) FROM topic_work_items
			  WHERE workspace_id = $1 AND id IN (SELECT id FROM chain) AND state IN ('pending', 'claimed')),
			(SELECT count(*) FROM runs
			  WHERE workspace_id = $1 AND id IN (SELECT id FROM chain_runs)
			    AND state IN ('queued', 'leased', 'running', 'waiting')),
			(SELECT count(*) FROM runs
			  WHERE workspace_id = $1 AND id IN (SELECT id FROM chain_runs))`,
		workspaceID, workID).Scan(&pending, &active, &runs)
	if err != nil {
		return 0, 0, 0, unavailable()
	}
	return pending, active, runs, nil
}

// collectRuns renders the outcome of a settled chain as the step's output.
func (s *Service) collectRuns(ctx context.Context, workspaceID, workID string) (string, error) {
	rows, err := s.pool.Query(ctx, chainRunsCTE+`
		SELECT r.state, coalesce(r.failure_reason, ''), coalesce(r.failure_detail, ''),
		       coalesce(r.result_outcome, ''), coalesce(a.name, ''),
		       coalesce(m.body, '')
		FROM runs r
		JOIN chain_runs cr ON cr.id = r.id
		LEFT JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		LEFT JOIN topic_messages m ON m.id = r.result_message_id
		  AND m.workspace_id = r.workspace_id AND m.topic_id = r.topic_id
		WHERE r.workspace_id = $1
		ORDER BY r.created_at`, workspaceID, workID)
	if err != nil {
		return "", unavailable()
	}
	defer rows.Close()
	type result struct {
		state, reason, detail, outcome, agent, body string
	}
	results := make([]result, 0)
	for rows.Next() {
		var item result
		if err := rows.Scan(&item.state, &item.reason, &item.detail, &item.outcome, &item.agent, &item.body); err != nil {
			return "", unavailable()
		}
		results = append(results, item)
	}
	if rows.Err() != nil {
		return "", unavailable()
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].agent < results[j].agent })
	parts := make([]string, 0, len(results))
	multiple := len(results) > 1
	for _, item := range results {
		switch item.state {
		case "failed":
			reason := item.reason
			if reason == "" {
				reason = "agent_run_failed"
			}
			return "", fmt.Errorf("workflow: %s", reason)
		case "unknown":
			return "", fmt.Errorf("workflow: agent_run_unknown")
		case "cancelled":
			return "", fmt.Errorf("workflow: agent_run_cancelled")
		case "succeeded":
			body := strings.TrimSpace(item.body)
			if body == "" || item.outcome == "no_reply" {
				continue
			}
			if multiple && item.agent != "" {
				body = item.agent + ":\n" + body
			}
			parts = append(parts, body)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

func (ex *execution) renderInstruction(instruction string) string {
	previous := ex.last
	rendered := strings.ReplaceAll(instruction, "{{previous}}", previous)
	rendered = strings.ReplaceAll(rendered, "{{workflow}}", ex.workflow.Name)
	if previous != "" && !strings.Contains(instruction, "{{previous}}") {
		rendered += "\n\n上一步的结果：\n" + truncateRunes(previous, 6000)
	}
	return rendered
}

func (ex *execution) contextText() string {
	if len(ex.outputs) == 0 {
		return ""
	}
	// Prefer recent output after a gate; a long earlier response must not
	// crowd the decision out of the helper model's context.
	if ex.gate != nil {
		var recent []string
		remaining := 12000
		for i := len(ex.outputs) - 1; i >= 0 && remaining > 0; i-- {
			output := truncateRunes(ex.outputs[i], remaining)
			recent = append(recent, output)
			remaining -= utf8.RuneCountInString(output) + 7
		}
		slices.Reverse(recent)
		return strings.Join(recent, "\n\n---\n\n")
	}
	return truncateRunes(strings.Join(ex.outputs, "\n\n---\n\n"), 12000)
}

// evaluate asks the helper model for a yes/no decision. When the helper model is disabled or
// fails, a small local rule set handles quoted substring, empty and success phrases; anything
// else is reported as unavailable instead of silently choosing a branch.
func (ex *execution) evaluate(condition string) (bool, error) {
	if strings.HasPrefix(condition, "gate.") {
		return ex.gateDecision(condition)
	}
	contextText := ex.contextText()
	if ex.service.llm != nil && ex.service.llm.Enabled() {
		answer, err := ex.service.llm.GenerateText(ex.ctx,
			"You decide a natural-language condition for an automation engine. Answer with exactly one word: YES or NO. Use only the supplied context.",
			"Condition:\n"+condition+"\n\nContext:\n"+truncateRunes(contextText, 12000))
		if err == nil {
			if value, ok := parseDecision(answer); ok {
				return value, nil
			}
		} else {
			if interrupt := ex.ctxInterruption(); interrupt != nil {
				return false, interrupt
			}
			ex.service.logger().Warn("workflow_condition_model_failed", "error", err)
		}
	}
	if value, ok := localDecision(condition, contextText); ok {
		return value, nil
	}
	return false, fmt.Errorf("workflow: condition needs a helper model")
}

func parseDecision(answer string) (bool, bool) {
	value := strings.ToLower(strings.TrimSpace(answer))
	value = strings.Trim(value, "。.!！\"'`")
	switch {
	case value == "yes" || value == "true" || value == "是" || strings.HasPrefix(value, "yes,") ||
		strings.HasPrefix(value, "yes.") || strings.HasPrefix(value, "是的"):
		return true, true
	case value == "no" || value == "false" || value == "否" || value == "不是" ||
		strings.HasPrefix(value, "no,") || strings.HasPrefix(value, "no.") || strings.HasPrefix(value, "不是"):
		return false, true
	}
	return false, false
}

func localDecision(condition, contextText string) (bool, bool) {
	text := strings.ToLower(condition)
	quoted := quotedFragments(condition)
	negative := containsAny(text, "不包含", "不含", "没有包含", "没有提到", "does not contain", "not contain", "doesn't contain", "not include", "without")
	positive := containsAny(text, "包含", "含有", "提到", "出现", "contains", "includes", "mentions")
	if len(quoted) > 0 && (positive || negative) {
		matched := false
		lowerContext := strings.ToLower(contextText)
		for _, fragment := range quoted {
			if strings.Contains(lowerContext, strings.ToLower(fragment)) {
				matched = true
				break
			}
		}
		if negative {
			return !matched, true
		}
		return matched, true
	}
	if containsAny(text, "不为空", "有内容", "not empty", "non-empty") {
		return strings.TrimSpace(contextText) != "", true
	}
	if containsAny(text, "为空", "没有内容", "empty", "blank") {
		return strings.TrimSpace(contextText) == "", true
	}
	if containsAny(text, "成功", "succeeded", "successful") {
		return strings.TrimSpace(contextText) != "" && !containsAny(strings.ToLower(contextText), "失败", "failed", "error"), true
	}
	if containsAny(text, "失败", "failed", "error") {
		return containsAny(strings.ToLower(contextText), "失败", "failed", "error"), true
	}
	return false, false
}

func quotedFragments(value string) []string {
	pairs := [][2]string{{"「", "」"}, {"“", "”"}, {"\"", "\""}, {"'", "'"}, {"`", "`"}}
	out := make([]string, 0)
	for _, pair := range pairs {
		rest := value
		for {
			start := strings.Index(rest, pair[0])
			if start < 0 {
				break
			}
			rest = rest[start+len(pair[0]):]
			end := strings.Index(rest, pair[1])
			if end < 0 {
				break
			}
			fragment := strings.TrimSpace(rest[:end])
			if fragment != "" {
				out = append(out, fragment)
			}
			rest = rest[end+len(pair[1]):]
		}
	}
	return out
}

func containsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			return string(apiErr.Code) + ":" + reason
		}
		return string(apiErr.Code)
	}
	return err.Error()
}
