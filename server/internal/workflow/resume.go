package workflow

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// recordedStep holds one persisted workflow_run_steps row used to replay completed work and
// resume an interrupted step after a control-plane restart.
type recordedStep struct {
	id           string
	stepID       string
	parentStepID string
	kind         string
	status       string
	iteration    int
	output       string
	errText      string
	decisionID   string
	workItemID   string
}

type stepKey struct {
	stepID       string
	parentStepID string
	iteration    int
}

// stepHistory indexes persisted step rows in execution order so a resumed run walks the
// recipe tree deterministically without re-executing already completed steps.
type stepHistory struct {
	byKey map[stepKey][]recordedStep
}

func (s *Service) loadStepHistory(ctx context.Context, workspaceID, runID string) (*stepHistory, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, step_id, coalesce(parent_step_id, ''), kind, status, iteration,
		       output, error, coalesce(decision_id::text, ''), coalesce(work_item_id::text, '')
		FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2
		ORDER BY created_at ASC, id ASC`, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	history := &stepHistory{byKey: map[stepKey][]recordedStep{}}
	for rows.Next() {
		var item recordedStep
		if err := rows.Scan(&item.id, &item.stepID, &item.parentStepID, &item.kind, &item.status,
			&item.iteration, &item.output, &item.errText, &item.decisionID, &item.workItemID); err != nil {
			return nil, unavailable()
		}
		key := stepKey{stepID: item.stepID, parentStepID: item.parentStepID, iteration: item.iteration}
		history.byKey[key] = append(history.byKey[key], item)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return history, nil
}

func (h *stepHistory) pop(stepID, parentStepID string, iteration int) (recordedStep, bool) {
	if h == nil {
		return recordedStep{}, false
	}
	key := stepKey{stepID: stepID, parentStepID: parentStepID, iteration: iteration}
	queue := h.byKey[key]
	if len(queue) == 0 {
		return recordedStep{}, false
	}
	head := queue[0]
	if len(queue) == 1 {
		delete(h.byKey, key)
	} else {
		h.byKey[key] = queue[1:]
	}
	return head, true
}

func (h *stepHistory) hasChildInIteration(parentStepID string, iteration int) bool {
	if h == nil {
		return false
	}
	for key, queue := range h.byKey {
		if len(queue) > 0 && key.parentStepID == parentStepID && key.iteration == iteration {
			return true
		}
	}
	return false
}

// detectConditionBranch infers which branch a running condition entered by inspecting
// persisted child steps when the condition row itself did not record a branch label yet.
func (h *stepHistory) detectConditionBranch(step Step, iteration int) (string, bool) {
	if h == nil {
		return "", false
	}
	for key, queue := range h.byKey {
		if len(queue) == 0 || key.parentStepID != step.ID || key.iteration != iteration {
			continue
		}
		if containsStepID(step.TrueSteps, key.stepID) {
			return "true", true
		}
		if containsStepID(step.FalseSteps, key.stepID) {
			return "false", true
		}
	}
	return "", false
}

func containsStepID(steps []Step, target string) bool {
	for _, step := range steps {
		if step.ID == target {
			return true
		}
	}
	return false
}

// resumeAgentStep reconnects to an in-flight agent work item if one already exists for rec,
// or starts the step cleanly when the previous process exited before dispatching work.
func (ex *execution) resumeAgentStep(step Step, rec recordedStep) error {
	workID := rec.workItemID
	if workID == "" {
		workID = ex.findExistingWorkItem(rec)
	}
	if workID != "" {
		output, err := ex.waitForWorkItem(workID, rec.id)
		if err != nil {
			ex.failStep(rec.id, output, err)
			return err
		}
		endedAt := ex.service.chainEndedAt(ex.ctx, ex.workflow.WorkspaceID, workID)
		ex.service.finishStep(rec.id, StatusSucceeded, output, "", endedAt)
		ex.lastAgent = ex.resolveWorkItemAgent(workID, step.AgentID)
		ex.keep(output)
		return nil
	}
	output, err := ex.runAgentStep(step, rec.id)
	if err != nil {
		ex.failStep(rec.id, output, err)
		return err
	}
	ex.finishStep(rec.id, StatusSucceeded, output, "")
	return nil
}

// resumeHandoffStep reconnects to a persisted handoff work item or completes a terminal
// routing decision without creating a duplicate handoff.
func (ex *execution) resumeHandoffStep(step Step, rec recordedStep) error {
	workID := rec.workItemID
	if workID == "" && rec.decisionID != "" {
		workID = ex.findDecisionWorkItem(rec.decisionID)
	}
	if workID != "" {
		output, err := ex.waitForWorkItem(workID, rec.id)
		if err != nil {
			ex.failStep(rec.id, output, err)
			return err
		}
		endedAt := ex.service.chainEndedAt(ex.ctx, ex.workflow.WorkspaceID, workID)
		ex.service.finishStep(rec.id, StatusSucceeded, output, "", endedAt)
		ex.lastAgent = ex.resolveWorkItemAgent(workID, step.AgentID)
		ex.keep(output)
		return nil
	}
	if rec.decisionID != "" {
		var action string
		if err := ex.service.pool.QueryRow(ex.ctx, `
			SELECT action FROM topic_routing_decisions
			WHERE workspace_id = $1 AND id = $2`,
			ex.workflow.WorkspaceID, rec.decisionID).Scan(&action); err == nil && action == "end" {
			ex.finishStep(rec.id, StatusSucceeded, "", "")
			return nil
		}
	}
	output, err := ex.handoffStep(step, ex.renderInstruction(step.Note), rec.id)
	if err != nil {
		ex.failStep(rec.id, output, err)
		return err
	}
	ex.keep(output)
	ex.finishStep(rec.id, StatusSucceeded, output, "")
	return nil
}

// findExistingWorkItem locates a work item already created for rec when the prior process
// exited before linkStep persisted work_item_id on workflow_run_steps.
func (ex *execution) findExistingWorkItem(rec recordedStep) string {
	if rec.decisionID != "" {
		if workID := ex.findDecisionWorkItem(rec.decisionID); workID != "" {
			return workID
		}
	}
	if ex.topicID == "" {
		return ""
	}
	var workID string
	silentKey := fmt.Sprintf("automation_run:%s:step:%s", ex.run.ID, rec.id)
	if err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT id::text FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND source_event_key = $3
		ORDER BY created_at ASC LIMIT 1`,
		ex.workflow.WorkspaceID, ex.topicID, silentKey).Scan(&workID); err == nil && workID != "" {
		return workID
	}
	if err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT w.id::text
		FROM topic_messages m
		JOIN topic_work_items w
		  ON w.workspace_id = m.workspace_id
		 AND w.topic_id = m.topic_id
		 AND w.source_event_key = 'message:' || m.id::text
		WHERE m.workspace_id = $1 AND m.topic_id = $2
		  AND m.meta->>'automation_run_id' = $3
		  AND m.meta->>'automation_step_id' = $4
		ORDER BY w.created_at ASC LIMIT 1`,
		ex.workflow.WorkspaceID, ex.topicID, ex.run.ID, rec.id).Scan(&workID); err == nil && workID != "" {
		return workID
	}
	if rec.parentStepID == "" && len(ex.workflow.Steps) > 0 && rec.stepID == ex.workflow.Steps[0].ID && ex.workflow.TargetTopicID == "" {
		if err := ex.service.pool.QueryRow(ex.ctx, `
			SELECT w.id::text
			FROM topic_messages m
			JOIN topic_work_items w
			  ON w.workspace_id = m.workspace_id
			 AND w.topic_id = m.topic_id
			 AND w.source_event_key = 'message:' || m.id::text
			WHERE m.workspace_id = $1 AND m.topic_id = $2
			  AND m.sequence = 1
			  AND m.meta->>'automation_run_id' = $3
			ORDER BY w.created_at ASC LIMIT 1`,
			ex.workflow.WorkspaceID, ex.topicID, ex.run.ID).Scan(&workID); err == nil && workID != "" {
			return workID
		}
	}
	return ""
}

func (ex *execution) findDecisionWorkItem(decisionID string) string {
	var workID string
	err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT w.id::text
		FROM topic_handoffs h
		JOIN topic_work_items w
		  ON w.workspace_id = h.workspace_id
		 AND w.trigger_handoff_id = h.id
		WHERE h.workspace_id = $1 AND h.decision_id = $2
		ORDER BY w.created_at ASC LIMIT 1`,
		ex.workflow.WorkspaceID, decisionID).Scan(&workID)
	if err != nil {
		return ""
	}
	return workID
}

func (ex *execution) resolveWorkItemAgent(workID, fallback string) string {
	if workID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var agentID string
		err := ex.service.pool.QueryRow(ctx, `
			SELECT agent_id::text FROM topic_work_items
			WHERE workspace_id = $1 AND id = $2`,
			ex.workflow.WorkspaceID, workID).Scan(&agentID)
		if err == nil && agentID != "" {
			return agentID
		}
		if !errors.Is(err, pgx.ErrNoRows) && err != nil {
			ex.service.logger().Warn("workflow_resolve_agent_failed", "work_item_id", workID, "error", err)
		}
	}
	if fallback != "" {
		return fallback
	}
	return ex.lastAgent
}

func (ex *execution) ctxInterruption() error {
	if ex.shuttingDown != nil && ex.shuttingDown.Load() {
		return errShutdown
	}
	if ex.lostLease != nil && ex.lostLease.Load() {
		return errLostLease
	}
	if ex.ctx.Err() != nil {
		return errDetached
	}
	return nil
}

// parseLoopExecutedRounds extracts how many iterations a completed loop entered from its
// recorded summary ("rounds=<N>" or "rounds=<N> break") so nested loop replay never consumes
// rounds belonging to a later outer iteration.
func parseLoopExecutedRounds(summary string) (int, bool) {
	fields := strings.Fields(strings.TrimSpace(summary))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "rounds=") {
		return 0, false
	}
	completed, err := strconv.Atoi(strings.TrimPrefix(fields[0], "rounds="))
	if err != nil || completed < 0 {
		return 0, false
	}
	if len(fields) > 1 && fields[1] == "break" {
		return completed + 1, true
	}
	return completed, true
}

func stepFailure(rec recordedStep) error {
	if strings.TrimSpace(rec.errText) != "" {
		return errors.New(rec.errText)
	}
	return fmt.Errorf("workflow: step %s %s", rec.stepID, rec.status)
}
