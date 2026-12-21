package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

// runDefinition is the snapshot pinned when a run is queued so later edits do not affect it.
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
		s.finishRun(context.Background(), runID, "", StatusFailed, "", "workflow_not_found", time.Time{})
		return
	}
	leaseToken := s.newLeaseToken()
	claimCtx, claimCancel := context.WithTimeout(context.Background(), 10*time.Second)
	// End the gate's budget pause atomically with the lease claim.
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
		s.finishRun(context.Background(), runID, leaseToken, StatusFailed, "", "workflow_not_found", time.Time{})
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
	if shuttingDown.Load() || s.isShuttingDown() || errors.Is(err, errShutdown) {
		s.releaseLease(run.ID, leaseToken)
		s.logger().Info("workflow_run_yielded_for_shutdown", "run_id", run.ID, "workflow_id", workflow.ID)
		return
	}
	if lostLease.Load() || errors.Is(err, errLostLease) {
		s.logger().Info("workflow_run_lease_lost", "run_id", run.ID, "workflow_id", workflow.ID)
		return
	}
	if errors.Is(err, errDetached) {
		s.markDetached(run.ID, leaseToken)
		s.logger().Info("workflow_run_detached", "run_id", run.ID, "workflow_id", workflow.ID)
		return
	}
	if err != nil {
		message := errorText(err)
		s.finishRun(execCtx, run.ID, leaseToken, StatusFailed, ex.last, message, time.Time{})
		s.logger().Info("workflow_run_failed", "run_id", run.ID, "workflow_id", workflow.ID, "reason", message)
		return
	}
	s.finishRun(execCtx, run.ID, leaseToken, StatusSucceeded, ex.last, "", time.Time{})
}

func (s *Service) renewLease(runID, leaseToken string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tag, err := s.pool.Exec(ctx, `
		UPDATE workflow_runs
		SET lease_expires_at = now() + make_interval(secs => $3)
		WHERE id = $1 AND status = 'running' AND lease_owner = $2 AND lease_expires_at > clock_timestamp()`,
		runID, leaseToken, s.opts.LeaseTTL.Seconds())
	if err != nil {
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

// markDetached records that the execution let go of the run while an agent kept working.
func (s *Service) markDetached(runID, leaseToken string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(ctx, `
		UPDATE workflow_runs
		SET detached_at = now(), lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status = 'running' AND lease_owner = $2
		  AND lease_expires_at > clock_timestamp()`, runID, leaseToken); err != nil {
		s.logger().Error("workflow_run_detach_failed", "run_id", runID, "error", err)
	}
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
	return sqlkit.QueryOneOrNotFound(ctx, s.pool, notFound(), `
		SELECT id::text, workspace_id::text, workflow_id::text, status, trigger,
		       input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		       definition_version, definition, created_at, CASE WHEN status = 'running' THEN `+budgetStart+` ELSE started_at END, finished_at
		FROM workflow_runs WHERE workspace_id = $1 AND id = $2`, scanRun, workspaceID, runID)
}

func (s *Service) loadWorkflow(ctx context.Context, workspaceID, workflowID string) (Workflow, error) {
	return sqlkit.QueryOneOrNotFound(ctx, s.pool, notFound(), `
		SELECT `+workflowColumns+`
		FROM workflows w
		LEFT JOIN work_groups g ON g.id = w.work_group_id AND g.workspace_id = w.workspace_id
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL`, scanWorkflow, workspaceID, workflowID)
}

// finishLeasePredicate guards terminal updates so sweeper cleanup never supersedes a live owner.
const finishLeasePredicate = `(
	($6 <> '' AND lease_owner = $6 AND lease_expires_at > clock_timestamp()) OR
	($6 = '' AND (lease_owner = '' OR lease_expires_at <= now()))
)`

// finishRun records the terminal status on its own short-lived context so a spent run
// context cannot leave the run stuck in "running". A zero endedAt writes now().
func (s *Service) finishRun(ctx context.Context, runID, leaseToken, status, output, message string, endedAt time.Time) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(writeCtx, `UPDATE workflow_runs
		SET status = $2, output = $3, error = $4, finished_at = coalesce($5::timestamptz, now()),
		    lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status IN ('queued', 'running')
		  AND `+finishLeasePredicate,
		runID, status, truncateRunes(output, 20000), message, stamp(endedAt), leaseToken); err != nil {
		s.logger().Error("workflow_run_finish_failed", "run_id", runID, "error", err)
	}
}

func stamp(at time.Time) any {
	if at.IsZero() {
		return nil
	}
	return at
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
