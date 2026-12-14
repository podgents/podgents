package workflow

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

func TestHumanGateHandoffNoteLimit(t *testing.T) {
	value := strings.Repeat("界", 2000)
	result := GateResult{Decision: "submitted", Values: map[string]any{"answer": value}}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	ex := execution{last: string(data), gate: &result}
	for _, instruction := range []string{"Route", "Review {{previous}}"} {
		note := handoffNote(ex.renderInstruction(instruction))
		if !utf8.ValidString(note) || utf8.RuneCountInString(note) != maxHandoffNote || !strings.HasSuffix(note, "…") {
			t.Fatalf("invalid rendered handoff note: %q", note)
		}
	}
	if handoffNote(value) != value || ex.last != string(data) || ex.gate.Values["answer"] != value {
		t.Fatal("truncated a valid note or the original decision")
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
	// Two more hours pass after submission, before a replacement worker
	// claims the continuation. Neither wait consumes the one-minute budget.
	f.exec(`UPDATE workflow_runs SET started_at=started_at-interval '2 hours',created_at=created_at-interval '2 hours' WHERE id=$1`, run.ID)
	f.exec(`UPDATE workflow_run_steps SET started_at=started_at-interval '2 hours',created_at=created_at-interval '2 hours',
        finished_at=finished_at-interval '2 hours' WHERE run_id=$1`, run.ID)
	s = New(f.pool, f.topics, nil, opts)
	defer s.Shutdown(f.ctx)
	f.topics.SetWorkflowEvents(s)
	s.reconcileInterrupted(f.ctx)
	run, second := f.waitGate(s, run, "review")
	if second.Iteration != 2 || first.MessageID == second.MessageID || run.Steps[1].FinishedAt == nil || time.Since(*run.Steps[1].FinishedAt) > time.Minute {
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

func TestHumanGateCannotReuseAnotherCardsReceipt(t *testing.T) {
	f := newResumeFixture(t, "workflow_gate_receipts")
	s := New(f.pool, f.topics, nil, Options{})
	defer s.Shutdown(f.ctx)
	f.topics.SetWorkflowEvents(s)
	id := f.createWorkflow("Reviews", []Step{approval("first"), approval("second")})
	run, err := s.RunNow(f.ctx, f.workspace, id, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	run, first := f.waitGate(s, run, "first")
	submit := func(step RunStep, clientID, decision string) (topic.SubmitInteractionResult, error) {
		return f.topics.SubmitInteraction(f.ctx, f.workspace, run.TopicID, step.MessageID, step.BlockID,
			topic.UserActor(f.userID), topic.SubmitInteractionInput{ClientMessageID: clientID, Payload: map[string]any{"decision": decision}}, topic.RequestMeta{})
	}
	a, err := submit(first, "review-1", "confirmed")
	if err != nil {
		t.Fatal(err)
	}
	_, second := f.waitGate(s, run, "second")
	if _, err := submit(second, "review-1", "cancelled"); err == nil || !strings.Contains(errorText(err), "client_message_id_reused") {
		t.Fatalf("expected conflicting receipt, got %v", err)
	}
	b, err := submit(second, "review-2", "cancelled")
	if err != nil {
		t.Fatal(err)
	}
	if a.Interaction.ReplyMessageID == b.Interaction.ReplyMessageID || b.ReplyMessage.Meta["source_message_id"] != second.MessageID {
		t.Fatalf("wrong gate receipt: %+v", b)
	}
	f.waitForRunStatus(run.ID, StatusSucceeded)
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
