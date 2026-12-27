package workflow

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// pausedUsage holds the old owner's topic transaction open across lease transfer.
type pausedUsage struct {
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (u *pausedUsage) CheckUsageWith(ctx context.Context, _ sqlkit.Querier, _, _, _ string, _ bool) (authz.Decision, error) {
	u.once.Do(func() {
		close(u.entered)
		select {
		case <-u.release:
		case <-ctx.Done():
		}
	})
	return authz.Decision{Allowed: true}, ctx.Err()
}

func (f *resumeFixture) assertDispatchCounts(steps, topics, messages, work int) {
	f.t.Helper()
	var got [4]int
	if err := f.pool.QueryRow(f.ctx, `SELECT
		(SELECT count(*) FROM workflow_run_steps WHERE workspace_id = $1),
		(SELECT count(*) FROM topics WHERE workspace_id = $1),
		(SELECT count(*) FROM topic_messages WHERE workspace_id = $1 AND author_kind = 'user'),
		(SELECT count(*) FROM topic_work_items WHERE workspace_id = $1)`, f.workspace).
		Scan(&got[0], &got[1], &got[2], &got[3]); err != nil {
		f.t.Fatal(err)
	}
	if want := [4]int{steps, topics, messages, work}; got != want {
		f.t.Fatalf("steps/topics/messages/work = %v, want %v", got, want)
	}
}

func (f *resumeFixture) pauseFirstDispatch(ttl time.Duration) (*Service, Run, string, func()) {
	t := f.t
	t.Helper()
	step := Step{ID: "build", Kind: StepAgent, AgentID: f.agentID, Instruction: "Build"}
	workflowID := f.createWorkflow("Build", []Step{step})
	gate := &pausedUsage{entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(gate.release) })
	opts := Options{PollInterval: 30 * time.Millisecond, LeaseTTL: ttl}
	old := New(f.pool, topic.New(f.pool, gate, nil, topic.Options{}), nil, opts)
	t.Cleanup(func() { old.Shutdown(f.ctx) })
	t.Cleanup(release)
	run, err := old.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first owner did not enter dispatch")
	}
	var token string
	f.scan(&token, `UPDATE workflow_runs SET lease_expires_at = now() - interval '1 second' WHERE id = $1 RETURNING lease_owner`, run.ID)
	return old, run, token, release
}

func waitForOwnerExit(t *testing.T, old *Service, runID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for old.isRunActive(runID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if old.isRunActive(runID) {
		t.Fatal("old owner did not exit")
	}
}

// The old process is still alive and has not noticed the takeover on its renewal timer.
func TestTakeoverDuringFirstDispatch(t *testing.T) {
	f := newResumeFixture(t, "workflow_takeover_first")
	old, run, token, release := f.pauseFirstDispatch(3 * time.Minute)
	next := New(f.pool, f.topics, nil, Options{PollInterval: 30 * time.Millisecond})
	defer next.Shutdown(f.ctx)
	if old.renewLease(run.ID, token) {
		t.Fatal("expired lease was revived")
	}
	next.reconcileInterrupted(f.ctx)
	recordID, topicID, workID := f.waitForStepWorkItem(run.ID, "build")
	release()
	waitForOwnerExit(t, old, run.ID)
	stale := &execution{service: old, ctx: f.ctx, run: run, leaseToken: token}
	if _, err := stale.startStep(Step{ID: "build", Kind: StepAgent}, "", 0, "Build"); !errors.Is(err, errLostLease) {
		t.Fatalf("stale step insert: %v", err)
	}
	stale.finishStep(recordID, StatusFailed, "", "stale")
	old.markDetached(run.ID, token)
	old.finishRun(f.ctx, run.ID, token, StatusFailed, "", "stale", time.Time{})
	f.assertDispatchCounts(1, 1, 1, 1)
	f.completeWorkItem(topicID, workID, "built")
	f.waitForRunStatus(run.ID, StatusSucceeded)
	var status string
	f.scan(&status, `SELECT status FROM workflow_run_steps WHERE id = $1 AND work_item_id = $2`, recordID, workID)
	if status != StatusSucceeded {
		t.Fatalf("stale owner changed step: %s", status)
	}
}

// Renewal cancels the in-flight dispatch before a successor replaces the expired token.
func TestTakeoverAfterRenewalCancelsDispatch(t *testing.T) {
	f := newResumeFixture(t, "workflow_takeover_expired")
	old, run, token, _ := f.pauseFirstDispatch(3 * time.Second)
	waitForOwnerExit(t, old, run.ID)

	var recordID, status string
	if err := f.pool.QueryRow(f.ctx, `SELECT s.id::text, s.status
		FROM workflow_run_steps s JOIN workflow_runs r ON r.id = s.run_id
		WHERE r.id = $1 AND r.lease_owner = $2 AND r.lease_expires_at <= now()`, run.ID, token).Scan(&recordID, &status); err != nil {
		t.Fatal(err)
	}
	if status != StatusRunning {
		t.Fatalf("step after renewal cancellation = %s, want running", status)
	}
	f.assertDispatchCounts(1, 0, 0, 0)

	// Also cover writes that race expiry before the renewal goroutine notices.
	stale := &execution{service: old, ctx: f.ctx, run: run, leaseToken: token}
	if err := stale.setStepOutput(recordID, "stale"); !errors.Is(err, errLostLease) {
		t.Fatalf("expired output write: %v", err)
	}
	stale.finishStep(recordID, StatusFailed, "", "stale")
	old.finishRun(f.ctx, run.ID, token, StatusFailed, "", "stale", time.Time{})
	old.markDetached(run.ID, token)

	next := New(f.pool, f.topics, nil, Options{PollInterval: 30 * time.Millisecond})
	defer next.Shutdown(f.ctx)
	next.reconcileInterrupted(f.ctx)
	resumedID, topicID, workID := f.waitForStepWorkItem(run.ID, "build")
	if resumedID != recordID {
		t.Fatalf("resumed step = %s, want %s", resumedID, recordID)
	}
	f.completeWorkItem(topicID, workID, "built")
	f.waitForRunStatus(run.ID, StatusSucceeded)
	f.assertDispatchCounts(1, 1, 1, 1)
}

// Simulate a previous version that committed the topic but never recorded either ID.
func TestTakeoverRecoversUnlinkedFirstTopic(t *testing.T) {
	f := newResumeFixture(t, "workflow_takeover_unlinked")
	steps := []Step{
		{ID: "first", Kind: StepAgent, AgentID: f.agentID, Instruction: "Build"},
		{ID: "second", Kind: StepAgent, AgentID: f.agentID, Instruction: "Publish"},
	}
	workflowID := f.createWorkflow("Publish", steps)
	opts := Options{PollInterval: 30 * time.Millisecond}
	old := New(f.pool, f.topics, nil, opts)
	defer old.Shutdown(f.ctx)
	run, err := old.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	recordID, topicID, workID := f.waitForStepWorkItem(run.ID, "first")
	old.Shutdown(f.ctx)
	f.exec(`UPDATE workflow_runs SET topic_id = NULL WHERE id = $1`, run.ID)
	f.exec(`UPDATE workflow_run_steps SET work_item_id = NULL WHERE id = $1`, recordID)
	f.exec(`UPDATE topic_messages SET dedupe_key = NULL WHERE topic_id = $1`, topicID)
	f.completeWorkItem(topicID, workID, "built")
	next := New(f.pool, f.topics, nil, opts)
	defer next.Shutdown(f.ctx)
	next.reconcileInterrupted(f.ctx)
	second, resumedTopic, secondWork := f.waitForStepWorkItem(run.ID, "second")
	if resumedTopic != topicID || workID == secondWork {
		t.Fatal("expected a new step in the original topic")
	}
	// Replay a post even without consulting the history first.
	var token, replayed string
	f.scan(&token, `SELECT lease_owner FROM workflow_runs WHERE id = $1`, run.ID)
	ex := &execution{service: next, ctx: f.ctx, run: run, leaseToken: token}
	msg := ex.stepMessage("Publish", f.agentID, second, ex.linkDispatch(second, &replayed))
	if _, err := f.topics.PostMessage(f.ctx, f.workspace, topicID, topic.UserActor(f.userID), msg, topic.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if replayed != secondWork {
		t.Fatalf("replayed work = %q, want %q", replayed, secondWork)
	}
	f.completeWorkItem(topicID, secondWork, "published")
	f.waitForRunStatus(run.ID, StatusSucceeded)
	f.assertDispatchCounts(2, 1, 2, 2)
}

func TestTakeoverSilentRoutine(t *testing.T) {
	f := newResumeFixture(t, "workflow_takeover_silent")
	home, err := f.topics.CreateWithActor(f.ctx, f.workspace, topic.UserActor(f.userID), topic.CreateInput{
		Title: "Home", Visibility: "private", Mode: "directed", Participants: []topic.ParticipantInput{{Kind: "agent", ID: f.agentID}},
		FirstMessage: topic.MessageInput{Body: "Home"},
	}, topic.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	workflowID := f.createWorkflow("Check", []Step{{ID: "check", Kind: StepAgent, AgentID: f.agentID, Instruction: "Check"}})
	f.exec(`UPDATE workflows SET target_topic_id=$2,bot_agent_id=$3,silent_on_no_reply=true WHERE id=$1`, workflowID, home.ID, f.agentID)
	old := New(f.pool, f.topics, nil, Options{})
	defer old.Shutdown(f.ctx)
	old.SetBotHook(bot.New(f.pool, nil, f.topics, nil, nil, bot.Options{}))
	run, err := old.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	recordID, topicID, workID := f.waitForStepWorkItem(run.ID, "check")
	old.Shutdown(f.ctx)
	f.exec(`UPDATE workflow_run_steps SET work_item_id=NULL WHERE id=$1`, recordID)
	next := New(f.pool, f.topics, nil, Options{PollInterval: 30 * time.Millisecond})
	defer next.Shutdown(f.ctx)
	next.reconcileInterrupted(f.ctx)
	_, _, resumed := f.waitForStepWorkItem(run.ID, "check")
	if resumed != workID {
		t.Fatalf("replaced silent work %s with %s", workID, resumed)
	}
	f.completeWorkItem(topicID, workID, "checked")
	f.waitForRunStatus(run.ID, StatusSucceeded)
	f.assertDispatchCounts(1, 1, 1, 1)
	var count string
	f.scan(&count, `SELECT count(*)::text FROM agent_bot_wakeups WHERE workspace_id=$1 AND work_item_id=$2`, f.workspace, workID)
	if count != "1" {
		t.Fatalf("wakeups = %s, want 1", count)
	}
}

func TestTakeoverLegacyHandoff(t *testing.T) {
	f := newResumeFixture(t, "workflow_takeover_handoff")
	var reviewer, group string
	f.scan(&reviewer, `INSERT INTO agents (workspace_id,name,visibility,tool,created_by)
		VALUES ($1,'Reviewer','public','pi',$2) RETURNING id::text`, f.workspace, f.userID)
	f.scan(&group, `INSERT INTO work_groups (workspace_id,name,first_handler_agent_id,created_by)
		VALUES ($1,'Review',$2,$3) RETURNING id::text`, f.workspace, f.agentID, f.userID)
	f.exec(`INSERT INTO work_group_members (workspace_id,group_id,agent_id) VALUES ($1,$2,$3),($1,$2,$4)`, f.workspace, group, f.agentID, reviewer)
	workflowID := f.createWorkflow("Review", []Step{
		{ID: "build", Kind: StepAgent, Target: TargetFirst, Instruction: "Build"},
		{ID: "review", Kind: StepHandoff, AgentID: reviewer, Note: "Review"},
	})
	f.exec(`UPDATE workflows SET work_group_id = $2 WHERE id = $1`, workflowID, group)
	opts := Options{PollInterval: 30 * time.Millisecond}
	old := New(f.pool, f.topics, nil, opts)
	defer old.Shutdown(f.ctx)
	run, err := old.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	_, topicID, workID := f.waitForStepWorkItem(run.ID, "build")
	f.completeWorkItem(topicID, workID, "built")
	recordID, _, reviewWork := f.waitForStepWorkItem(run.ID, "review")
	old.Shutdown(f.ctx)
	var decisionID string
	f.scan(&decisionID, `SELECT decision_id::text FROM workflow_run_steps WHERE id=$1`, recordID)
	legacyKey := "agent:" + f.agentID + ":workflow:" + run.ID + ":2"
	// Emulate a decision committed by a writer using the old sequence-based key.
	f.exec(`UPDATE topic_routing_decisions SET dedupe_key=$2 WHERE id=$1`, decisionID, legacyKey)
	f.exec(`UPDATE topic_handoffs SET dedupe_key=$2 WHERE decision_id=$1`, decisionID, legacyKey)
	f.exec(`UPDATE workflow_run_steps SET decision_id=NULL, work_item_id=NULL WHERE id=$1`, recordID)
	next := New(f.pool, f.topics, nil, opts)
	defer next.Shutdown(f.ctx)
	next.reconcileInterrupted(f.ctx)
	_, _, resumed := f.waitForStepWorkItem(run.ID, "review")
	if resumed != reviewWork {
		t.Fatalf("replaced handoff %s with %s", reviewWork, resumed)
	}
	f.agentID = reviewer
	f.completeWorkItem(topicID, reviewWork, "reviewed")
	f.waitForRunStatus(run.ID, StatusSucceeded)
	f.assertDispatchCounts(2, 1, 1, 2)
	var linked string
	f.scan(&linked, `SELECT decision_id::text FROM workflow_run_steps WHERE id=$1`, recordID)
	if linked != decisionID {
		t.Fatalf("decision = %s, want %s", linked, decisionID)
	}
}
