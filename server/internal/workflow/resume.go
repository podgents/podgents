package workflow

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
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
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, step_id, coalesce(parent_step_id, ''), kind, status, iteration,
		       output, error, coalesce(decision_id::text, ''), coalesce(work_item_id::text, '')
		FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2
		ORDER BY created_at ASC, id ASC`, func(r sqlkit.Scanner) (recordedStep, error) {
		var item recordedStep
		err := r.Scan(&item.id, &item.stepID, &item.parentStepID, &item.kind, &item.status,
			&item.iteration, &item.output, &item.errText, &item.decisionID, &item.workItemID)
		return item, err
	}, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	history := &stepHistory{byKey: make(map[stepKey][]recordedStep, len(items))}
	for _, item := range items {
		key := stepKey{stepID: item.stepID, parentStepID: item.parentStepID, iteration: item.iteration}
		history.byKey[key] = append(history.byKey[key], item)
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

// resumeDispatch waits on the existing dispatch, including rule-targeted agent
// steps and terminal handoffs. Only a confirmed absence permits a new dispatch.
func (ex *execution) resumeDispatch(step Step, rec recordedStep) (bool, error) {
	workID := rec.workItemID
	if workID == "" {
		prior, err := ex.findDispatch(step, rec)
		if err != nil {
			ex.failStep(rec.id, "", err)
			return false, err
		}
		if prior.topicID == "" {
			return false, nil
		}
		err = pgx.BeginFunc(ex.ctx, ex.service.pool, func(tx pgx.Tx) error {
			return ex.linkDispatch(rec.id, nil)(tx, prior.topicID, prior.workID, prior.decisionID)
		})
		if err != nil {
			ex.failStep(rec.id, "", err)
			return false, err
		}
		ex.topicID = prior.topicID
		workID = prior.workID
		if workID == "" {
			ex.finishStep(rec.id, StatusSucceeded, "", "")
			return true, nil
		}
	}
	output, err := ex.waitForWorkItem(workID)
	if err != nil {
		ex.failStep(rec.id, output, err)
		return true, err
	}
	endedAt := ex.service.chainEndedAt(ex.ctx, ex.workflow.WorkspaceID, workID)
	ex.service.finishStepWithLease(rec.id, StatusSucceeded, output, "", endedAt, ex.leaseToken)
	ex.lastAgent = ex.resolveWorkItemAgent(workID, step.AgentID)
	ex.keep(output)
	return true, nil
}

type dispatch struct{ topicID, workID, decisionID string }

// Older writers committed the topic, work and step link separately. Look up
// their provenance even if the first topic never made it onto the run.
func (ex *execution) findDispatch(step Step, rec recordedStep) (dispatch, error) {
	var d dispatch
	if rec.decisionID != "" || step.Kind == StepHandoff || (ex.workflow.WorkGroupID != "" && step.Target == TargetRule) {
		var action string
		legacyKey := fmt.Sprintf("workflow:%s:%d", ex.run.ID, ex.stepSeq)
		err := ex.service.pool.QueryRow(ex.ctx, `
			SELECT d.topic_id::text, d.id::text, d.action, coalesce(w.id::text, '')
			FROM topic_routing_decisions d
			LEFT JOIN topic_handoffs h ON h.workspace_id = d.workspace_id AND h.decision_id = d.id
			LEFT JOIN topic_work_items w ON w.workspace_id = d.workspace_id AND w.trigger_handoff_id = h.id
			WHERE d.workspace_id = $1 AND d.topic_id = NULLIF($2, '')::uuid
			  AND (d.id = NULLIF($3, '')::uuid OR ($3 = '' AND d.dedupe_key IN (
			    'agent:' || d.from_agent_id::text || ':' || $4, 'agent:' || d.from_agent_id::text || ':' || $5)))
			ORDER BY d.created_at LIMIT 1`, ex.workflow.WorkspaceID, ex.topicID, rec.decisionID, ex.dispatchKey(rec.id), legacyKey).
			Scan(&d.topicID, &d.decisionID, &action, &d.workID)
		if errors.Is(err, pgx.ErrNoRows) && rec.decisionID == "" {
			return dispatch{}, nil
		}
		if err != nil || (d.workID == "" && action != "end") {
			return dispatch{}, unavailable()
		}
		return d, nil
	}
	topicID := ex.topicID
	if topicID == "" {
		topicID = ex.workflow.TargetTopicID
	}
	if topicID != "" {
		err := ex.service.pool.QueryRow(ex.ctx, `
			SELECT topic_id::text, id::text FROM topic_work_items
			WHERE workspace_id = $1 AND topic_id = $2 AND source_event_key = $3
			ORDER BY created_at LIMIT 1`, ex.workflow.WorkspaceID, topicID, ex.dispatchKey(rec.id)).Scan(&d.topicID, &d.workID)
		if err == nil {
			return d, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return dispatch{}, unavailable()
		}
	}
	first := rec.parentStepID == "" && len(ex.workflow.Steps) > 0 && rec.stepID == ex.workflow.Steps[0].ID && ex.workflow.TargetTopicID == ""
	err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT m.topic_id::text, w.id::text
		FROM topic_messages m
		JOIN topic_work_items w ON w.workspace_id = m.workspace_id AND w.topic_id = m.topic_id
		  AND w.source_event_key = 'message:' || m.id::text
		WHERE m.workspace_id = $1 AND ($2 = '' OR m.topic_id = NULLIF($2, '')::uuid)
		  AND m.meta->>'automation_run_id' = $3
		  AND (m.meta->>'automation_step_id' = $4 OR ($5 AND m.sequence = 1 AND m.meta->>'automation_step_id' IS NULL))
		ORDER BY w.created_at LIMIT 1`, ex.workflow.WorkspaceID, topicID, ex.run.ID, rec.id, first).Scan(&d.topicID, &d.workID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dispatch{}, nil
	}
	if err != nil {
		return dispatch{}, unavailable()
	}
	return d, nil
}

func (ex *execution) resolveWorkItemAgent(workID, fallback string) string {
	if workID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		agentID, err := sqlkit.QueryScalar[string](ctx, ex.service.pool, `
			SELECT agent_id::text FROM topic_work_items
			WHERE workspace_id = $1 AND id = $2`,
			ex.workflow.WorkspaceID, workID)
		if err == nil && agentID != "" {
			return agentID
		}
		if !sqlkit.IsNotFound(err) && err != nil {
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
