package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
	case StepAgent, StepHandoff:
		return ex.executeDispatchStep(step, parentID, iteration)
	case StepHumanGate:
		return ex.executeGate(step, parentID, iteration)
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

func (ex *execution) executeDispatchStep(step Step, parentID string, iteration int) error {
	var recordID string
	if rec, ok := ex.history.pop(step.ID, parentID, iteration); ok {
		ex.stepSeq++
		switch rec.status {
		case StatusSucceeded:
			ex.keep(rec.output)
			ex.lastAgent = ex.resolveWorkItemAgent(rec.workItemID, step.AgentID)
			return nil
		case StatusRunning:
			if handled, err := ex.resumeDispatch(step, rec); handled || err != nil {
				return err
			}
			recordID = rec.id
		default:
			return stepFailure(rec)
		}
	} else {
		var err error
		input := step.Instruction
		if step.Kind == StepHandoff {
			input = step.Note
		}
		recordID, err = ex.startStep(step, parentID, iteration, input)
		if err != nil {
			return err
		}
	}
	var output string
	var err error
	if step.Kind == StepHandoff {
		output, err = ex.handoffStep(step, ex.renderInstruction(step.Note), recordID)
	} else {
		output, err = ex.runAgentStep(step, recordID)
	}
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
					if err := ex.setStepOutput(recordID, label); err != nil {
						return err
					}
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
		if err := ex.setStepOutput(recordID, label); err != nil {
			return err
		}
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

// startStep serializes the insert with lease takeover so a successor observes the new row
// or the former owner can no longer create it.
func (ex *execution) startStep(step Step, parentID string, iteration int, input string) (string, error) {
	ex.stepSeq++
	id, err := sqlkit.QueryScalar[string](ex.ctx, ex.service.pool, `
		INSERT INTO workflow_run_steps (
			workspace_id, run_id, step_id, parent_step_id, kind, status, iteration, input, started_at
		) SELECT workspace_id, id, $3, $4, $5, 'running', $6, $7, now()
		  FROM workflow_runs
		  WHERE workspace_id = $1 AND id = $2 AND status = 'running'
		    AND lease_owner = $8 AND lease_expires_at > clock_timestamp()
		  FOR UPDATE
		RETURNING id::text`,
		ex.run.WorkspaceID, ex.run.ID, step.ID, parentID, step.Kind, iteration,
		truncateRunes(input, 4000), ex.leaseToken)
	if sqlkit.IsNotFound(err) {
		return "", errLostLease
	}
	if err != nil {
		return "", unavailable()
	}
	return id, nil
}

func (ex *execution) setStepOutput(stepID, output string) error {
	tag, err := ex.service.pool.Exec(ex.ctx, `
		UPDATE workflow_run_steps SET output = $2
		WHERE id = $1 AND status = 'running' AND run_id IN (
			SELECT id FROM workflow_runs WHERE id = $3 AND status = 'running'
			  AND lease_owner = $4 AND lease_expires_at > clock_timestamp()
			FOR UPDATE
		)`, stepID, truncateRunes(output, 12000), ex.run.ID, ex.leaseToken)
	if err != nil {
		return unavailable()
	}
	if tag.RowsAffected() != 1 {
		return errLostLease
	}
	return nil
}

func (ex *execution) finishStep(id, status, output, message string) {
	ex.service.finishStepWithLease(id, status, output, message, time.Time{}, ex.leaseToken)
}

// failStep closes a step on failure unless execution is pausing for a gate, detachment,
// shutdown, or lease loss.
func (ex *execution) failStep(recordID, output string, err error) {
	if errors.Is(err, errGateWaiting) || errors.Is(err, errDetached) || errors.Is(err, errShutdown) || errors.Is(err, errLostLease) {
		return
	}
	if ex.service.isShuttingDown() || (ex.lostLease != nil && ex.lostLease.Load()) {
		return
	}
	ex.finishStep(recordID, StatusFailed, output, errorText(err))
}

func (ex *execution) keep(output string) {
	if output != "" {
		ex.last = output
		ex.outputs = append(ex.outputs, output)
	}
}

// finishStep closes a step record on its own short context so traces persist after timeout.
func (s *Service) finishStep(id, status, output, message string, endedAt time.Time) {
	s.finishStepWithLease(id, status, output, message, endedAt, "")
}

func (s *Service) finishStepWithLease(id, status, output, message string, endedAt time.Time, leaseToken string) {
	s.finishStepsWithLease([]string{id}, status, output, message, endedAt, leaseToken)
}

func (s *Service) finishStepsWithLease(ids []string, status, output, message string, endedAt time.Time, leaseToken string) {
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = s.pool.Exec(ctx, `UPDATE workflow_run_steps
		SET status = $2, output = $3, error = $4, finished_at = coalesce($5::timestamptz, now())
		WHERE id = ANY($1::text[]::uuid[]) AND status = 'running' AND EXISTS (
			SELECT 1 FROM workflow_runs WHERE id = workflow_run_steps.run_id
			  AND `+finishLeasePredicate+`
			FOR UPDATE
		)`,
		ids, status, truncateRunes(output, 12000), message, stamp(endedAt), leaseToken)
}
