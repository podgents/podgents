package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/topic"
)

func approval(id string) Step {
	return Step{ID: id, Kind: StepHumanGate, Gate: topic.MessageBlock{"type": "confirm", "id": "approval", "title": "Release?"}}
}

func TestHumanGateValidation(t *testing.T) {
	for _, gate := range []topic.MessageBlock{nil, {"type": "confirm"}, {"type": "form", "title": "Missing fields"}, {"type": "actions", "title": "Bad"}} {
		in := Write{Name: "Review", Steps: []Step{{Kind: StepHumanGate, Gate: gate}}}
		if _, err := normalizeWrite(&in, time.Now(), false); err == nil {
			t.Fatalf("accepted %v", gate)
		}
	}
	ex := execution{gate: &GateResult{Decision: "cancelled", Note: "confirmed"}}
	if ok, err := ex.evaluate("gate.approved"); ok || err != nil {
		t.Fatal("cancelled decision taken as approval", err)
	}
	if ok, err := ex.evaluate("gate.decision == cancelled"); !ok || err != nil {
		t.Fatal("failed exact comparison", err)
	}
}

func (f *resumeFixture) waitGate(s *Service, run Run, stepID string) (Run, RunStep) {
	f.t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		detail, err := s.GetRun(f.ctx, f.workspace, run.WorkflowID, run.ID, f.userID)
		if err != nil || detail.Status == StatusFailed {
			f.t.Fatalf("run: %+v: %v", detail, err)
		}
		if detail.Status == StatusWaiting && !s.isRunActive(run.ID) {
			for _, step := range detail.Steps {
				if step.StepID == stepID && step.Status == StatusWaiting && step.MessageID != "" && step.BlockID != "" {
					return detail, step
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	f.t.Fatalf("gate %s not reached", stepID)
	return Run{}, RunStep{}
}

func (f *resumeFixture) answer(run Run, step RunStep, payload map[string]any) error {
	_, err := f.topics.SubmitInteraction(f.ctx, f.workspace, run.TopicID, step.MessageID, step.BlockID, topic.UserActor(f.userID), topic.SubmitInteractionInput{Payload: payload}, topic.RequestMeta{})
	return err
}

func TestHumanGateReleasesSlotAndReplaysAfterRestart(t *testing.T) {
	f := newResumeFixture(t, "workflow_gate_restart")
	opts := Options{MaxConcurrentRuns: 1, RunTimeout: time.Minute, PollInterval: 20 * time.Millisecond}
	s := New(f.pool, f.topics, nil, opts)
	f.topics.SetWorkflowEvents(s)
	wf, err := s.Create(f.ctx, f.workspace, f.userID, Write{Name: "Approval", Steps: []Step{
		{ID: "loop", Kind: StepLoop, MaxIterations: 2, Body: []Step{approval("review"), {ID: "approved", Kind: StepCondition, Condition: "gate.approved", TrueSteps: []Step{{ID: "done", Kind: StepBreak}}}}},
		{ID: "publish", Kind: StepAgent, AgentID: f.agentID, Instruction: "Publish {{previous}}"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.RunNow(f.ctx, f.workspace, wf.ID, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	run, first := f.waitGate(s, run, "review")
	if len(s.slots) != 0 || first.Iteration != 1 {
		t.Fatal("still owns a slot or wrong iteration")
	}
	if _, err := s.RunNow(f.ctx, f.workspace, wf.ID, f.userID); err == nil {
		t.Fatal("concurrent run accepted")
	}
	other := f.createWorkflow("Other", []Step{})
	secondRun, err := s.RunNow(f.ctx, f.workspace, other, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	f.waitForRunStatus(secondRun.ID, StatusSucceeded)
	s.Shutdown(f.ctx)
	f.exec(`UPDATE workflow_runs SET started_at=started_at-interval '2 days',created_at=created_at-interval '2 days' WHERE id=$1`, run.ID)
	f.exec(`UPDATE workflow_run_steps SET started_at=started_at-interval '2 days',created_at=created_at-interval '2 days' WHERE run_id=$1`, run.ID)
	f.exec(`UPDATE workflows SET steps='[]' WHERE id=$1`, wf.ID)
	// Simulate a committed response whose dispatching process has stopped.
	if err := f.answer(run, first, map[string]any{"decision": "cancelled", "note": "confirmed"}); err != nil {
		t.Fatal(err)
	}
	s = New(f.pool, f.topics, nil, opts)
	defer s.Shutdown(f.ctx)
	f.topics.SetWorkflowEvents(s)
	s.reconcileInterrupted(f.ctx)
	run, second := f.waitGate(s, run, "review")
	if second.Iteration != 2 || first.MessageID == second.MessageID {
		t.Fatalf("wrong replay: %+v", run)
	}
	s.reconcileInterrupted(f.ctx)
	if err := f.answer(run, first, map[string]any{"decision": "confirmed"}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := f.answer(run, second, map[string]any{"decision": "confirmed"}); err != nil {
		t.Fatal(err)
	}
	_, topicID, workID := f.waitForStepWorkItem(run.ID, "publish")
	var prompt string
	f.scan(&prompt, `SELECT body FROM topic_messages WHERE topic_id=$1 ORDER BY sequence DESC LIMIT 1`, topicID)
	if !strings.Contains(prompt, `"decision":"confirmed"`) || !strings.Contains(prompt, second.MessageID) {
		t.Fatal(prompt)
	}
	var roundID string
	f.scan(&roundID, "SELECT round_id::text FROM topic_work_items WHERE id=$1", workID)
	worker := runInputsFixture{t: t, pool: f.pool, ctx: f.ctx, workspace: f.workspace, userID: f.userID}
	worker.completeDirectWork(topicID, roundID, f.agentID, workID, "Released")
	f.waitForRunStatus(run.ID, StatusSucceeded)
	var count string
	f.scan(&count, `SELECT count(*)::text FROM topic_work_items WHERE topic_id=$1`, topicID)
	if count != "1" {
		t.Fatalf("unexpected work count: %s", count)
	}
}

func TestHumanGateDeletedWorkflowCannotResume(t *testing.T) {
	f := newResumeFixture(t, "workflow_gate_delete")
	s := New(f.pool, f.topics, nil, Options{})
	defer s.Shutdown(f.ctx)
	f.topics.SetWorkflowEvents(s)
	id := f.createWorkflow("Review", []Step{approval("review")})
	run, err := s.RunNow(f.ctx, f.workspace, id, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	run, step := f.waitGate(s, run, "review")
	if err := s.Delete(f.ctx, f.workspace, id, f.userID); err != nil {
		t.Fatal(err)
	}
	if err := f.answer(run, step, map[string]any{"decision": "confirmed"}); err == nil {
		t.Fatal("stale submission accepted")
	}
	f.waitForRunStatus(run.ID, StatusCancelled)
}
