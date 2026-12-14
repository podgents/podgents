package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

type resumeFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	topics    *topic.Service
	workspace string
	userID    string
	agentID   string
}

func newResumeFixture(t *testing.T, name string) *resumeFixture {
	t.Helper()
	dsn := pgtest.DSN(t, name)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := &resumeFixture{
		t:         t,
		ctx:       ctx,
		pool:      pool,
		topics:    topic.New(pool, openUsage{}, nil, topic.Options{}),
		workspace: uuid.NewString(),
		userID:    uuid.NewString(),
	}
	f.exec(`INSERT INTO users (id, email, display_name) VALUES ($1,$2,'Resume')`,
		f.userID, "resume-"+f.userID[:8]+"@example.dev")
	f.exec(`INSERT INTO workspaces (id, name) VALUES ($1,'Resume')`, f.workspace)
	f.exec(`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1,$2,'superadmin')`,
		f.workspace, f.userID)
	f.scan(&f.agentID, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'ReleaseBot','public','pi',$2) RETURNING id::text`, f.workspace, f.userID)
	return f
}

func (f *resumeFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, query, args...); err != nil {
		f.t.Fatalf("exec: %v", err)
	}
}

func (f *resumeFixture) scan(dest *string, query string, args ...any) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, query, args...).Scan(dest); err != nil {
		f.t.Fatalf("scan: %v", err)
	}
}

func (f *resumeFixture) createWorkflow(name string, steps []Step) string {
	f.t.Helper()
	raw, err := json.Marshal(steps)
	if err != nil {
		f.t.Fatal(err)
	}
	var id string
	f.scan(&id, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,$2,$3::jsonb,$4) RETURNING id::text`, f.workspace, name, raw, f.userID)
	return id
}

func (f *resumeFixture) waitForStepWorkItem(runID, stepID string) (stepRowID, topicID, workItemID string) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var sID, tID, wID string
		err := f.pool.QueryRow(f.ctx, `
			SELECT s.id::text, coalesce(r.topic_id::text, ''), coalesce(s.work_item_id::text, '')
			FROM workflow_run_steps s
			JOIN workflow_runs r ON r.id = s.run_id
			WHERE s.workspace_id = $1 AND s.run_id = $2 AND s.step_id = $3
			ORDER BY s.created_at DESC LIMIT 1`,
			f.workspace, runID, stepID).Scan(&sID, &tID, &wID)
		if err == nil && sID != "" && tID != "" && wID != "" {
			return sID, tID, wID
		}
		time.Sleep(30 * time.Millisecond)
	}
	f.t.Fatalf("timed out waiting for step %s work item on run %s", stepID, runID)
	return "", "", ""
}

func (f *resumeFixture) completeWorkItem(topicID, workItemID, replyBody string) {
	f.t.Helper()
	var roundID string
	f.scan(&roundID, `SELECT round_id::text FROM topic_work_items
		WHERE workspace_id = $1 AND id = $2`, f.workspace, workItemID)
	var messageID string
	f.scan(&messageID, `WITH next_seq AS (
		UPDATE topics SET last_message_sequence = last_message_sequence + 1
		WHERE workspace_id = $1 AND id = $2
		RETURNING last_message_sequence
	)
	INSERT INTO topic_messages
		(workspace_id, topic_id, sequence, author_kind, author_id, body_format, body)
		SELECT $1, $2, last_message_sequence, 'agent', $3, 'markdown', $4 FROM next_seq
		RETURNING id::text`,
		f.workspace, topicID, f.agentID, replyBody)
	// Publish completion and the corresponding run in one snapshot for the poller.
	f.exec(`WITH completed AS (
		UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $5
	)
	INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state, result_outcome, result_message_id)
		VALUES ($1,$2,$3,$4,$5,$6,'automation',1,$7,1,'succeeded','replied',$8)`,
		f.workspace, topicID, roundID, f.agentID, workItemID, uuid.NewString(), f.userID, messageID)
}

func (f *resumeFixture) waitForRunStatus(runID, want string) (status, output, errText string) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := f.pool.QueryRow(f.ctx, `SELECT status, output, error FROM workflow_runs
			WHERE workspace_id = $1 AND id = $2`, f.workspace, runID).Scan(&status, &output, &errText); err != nil {
			f.t.Fatal(err)
		}
		if status == want {
			return status, output, errText
		}
		time.Sleep(30 * time.Millisecond)
	}
	f.t.Fatalf("run %s stayed %q (err=%q), want %q", runID, status, errText, want)
	return status, output, errText
}

// TestResumeMultiStepAfterGracefulShutdown verifies that a multi-step recipe interrupted by a
// control-plane restart resumes immediately without losing the finished step or duplicating work.
func TestResumeMultiStepAfterGracefulShutdown(t *testing.T) {
	f := newResumeFixture(t, "workflow_resume_shutdown")
	steps := []Step{
		{ID: "prepare", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Prepare release PR"},
		{
			ID:        "check-ready",
			Kind:      StepCondition,
			Condition: "输出包含「RELEASE_READY」",
			TrueSteps: []Step{
				{ID: "tag-release", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Tag and publish"},
			},
		},
	}
	workflowID := f.createWorkflow("Manual Release", steps)

	svc1 := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	run, err := svc1.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	step1RowID, topicID, work1ID := f.waitForStepWorkItem(run.ID, "prepare")

	// Simulate control-plane graceful shutdown mid-step.
	shutdownCtx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc1.Shutdown(shutdownCtx)

	var runStatus, stepStatus, leaseOwner string
	if err := f.pool.QueryRow(f.ctx, `SELECT status, lease_owner FROM workflow_runs WHERE id = $1`, run.ID).
		Scan(&runStatus, &leaseOwner); err != nil {
		t.Fatal(err)
	}
	if runStatus != StatusRunning || leaseOwner != "" {
		t.Fatalf("after shutdown: run=%q lease_owner=%q, want running with cleared lease", runStatus, leaseOwner)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT status FROM workflow_run_steps WHERE id = $1`, step1RowID).
		Scan(&stepStatus); err != nil {
		t.Fatal(err)
	}
	if stepStatus != StatusRunning {
		t.Fatalf("after shutdown: step1=%q, want running", stepStatus)
	}

	// Agent finishes step 1 while the control plane is restarting.
	f.completeWorkItem(topicID, work1ID, "Release PR merged.\n\nRELEASE_READY")

	// Replacement control plane starts up and runs immediate reconciliation.
	svc2 := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	defer svc2.Shutdown(context.Background())
	svc2.reconcileInterrupted(f.ctx)

	_, _, work2ID := f.waitForStepWorkItem(run.ID, "tag-release")
	f.completeWorkItem(topicID, work2ID, "Release v0.1.0.2 published.")

	_, output, errText := f.waitForRunStatus(run.ID, StatusSucceeded)
	if errText != "" || output != "Release v0.1.0.2 published." {
		t.Fatalf("resumed run output=%q err=%q", output, errText)
	}

	var stepCount, userMsgCount int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2 AND status = 'succeeded'`, f.workspace, run.ID).Scan(&stepCount); err != nil {
		t.Fatal(err)
	}
	if stepCount != 3 {
		t.Fatalf("succeeded steps = %d, want 3 (prepare, check-ready, tag-release)", stepCount)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND author_kind = 'user'`, f.workspace, topicID).Scan(&userMsgCount); err != nil {
		t.Fatal(err)
	}
	if userMsgCount != 2 {
		t.Fatalf("user step messages = %d, want 2 (no duplicate dispatch)", userMsgCount)
	}
}

// TestResumeNestedConditionWithoutLinkedWorkItem verifies that a crash inside a condition branch
// with a missing work_item_id reconnects via automation_step_id metadata without reposting.
func TestResumeNestedConditionWithoutLinkedWorkItem(t *testing.T) {
	f := newResumeFixture(t, "workflow_resume_nested")
	steps := []Step{
		{ID: "prepare", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Prepare"},
		{
			ID:        "check-ready",
			Kind:      StepCondition,
			Condition: "输出包含「RELEASE_READY」",
			TrueSteps: []Step{
				{ID: "tag-release", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Publish"},
			},
		},
	}
	workflowID := f.createWorkflow("Nested Release", steps)

	svc1 := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	run, err := svc1.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	_, topicID, work1ID := f.waitForStepWorkItem(run.ID, "prepare")
	f.completeWorkItem(topicID, work1ID, "Merged.\nRELEASE_READY")

	step3RowID, _, work2ID := f.waitForStepWorkItem(run.ID, "tag-release")

	shutdownCtx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc1.Shutdown(shutdownCtx)

	// Simulate an older writer crashing before it persisted work_item_id and before
	// condition output was persisted.
	f.exec(`UPDATE workflow_run_steps SET work_item_id = NULL WHERE id = $1`, step3RowID)
	f.exec(`UPDATE workflow_run_steps SET output = '' WHERE run_id = $1 AND step_id = 'check-ready'`, run.ID)
	f.exec(`UPDATE workflow_runs SET lease_expires_at = now() - interval '1 second' WHERE id = $1`, run.ID)

	f.completeWorkItem(topicID, work2ID, "Published after crash.")

	svc2 := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	defer svc2.Shutdown(context.Background())
	svc2.reconcileInterrupted(f.ctx)

	_, output, errText := f.waitForRunStatus(run.ID, StatusSucceeded)
	if errText != "" || output != "Published after crash." {
		t.Fatalf("nested resumed run output=%q err=%q", output, errText)
	}

	var userMsgCount int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND author_kind = 'user'`, f.workspace, topicID).Scan(&userMsgCount); err != nil {
		t.Fatal(err)
	}
	if userMsgCount != 2 {
		t.Fatalf("user step messages = %d, want 2 (recovered existing work item without reposting)", userMsgCount)
	}
}

// TestResumeLoopIterationAfterCrash verifies that a loop interrupted mid-iteration finishes
// the active round and continues to subsequent iterations until break.
func TestResumeLoopIterationAfterCrash(t *testing.T) {
	f := newResumeFixture(t, "workflow_resume_loop")
	steps := []Step{
		{
			ID:            "review-loop",
			Kind:          StepLoop,
			MaxIterations: 3,
			Body: []Step{
				{ID: "review", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Run review"},
				{
					ID:        "approved",
					Kind:      StepCondition,
					Condition: "输出包含「APPROVED」",
					TrueSteps: []Step{{ID: "done", Kind: StepBreak}},
				},
			},
		},
	}
	workflowID := f.createWorkflow("Review Loop", steps)

	svc1 := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	run, err := svc1.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	_, topicID, round1WorkID := f.waitForStepWorkItem(run.ID, "review")

	shutdownCtx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc1.Shutdown(shutdownCtx)

	f.completeWorkItem(topicID, round1WorkID, "Needs fixes.")

	svc2 := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	defer svc2.Shutdown(context.Background())
	svc2.reconcileInterrupted(f.ctx)

	// Wait for round 2's review step to create a new work item.
	var round2WorkID string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		err := f.pool.QueryRow(f.ctx, `
			SELECT coalesce(work_item_id::text, '') FROM workflow_run_steps
			WHERE workspace_id = $1 AND run_id = $2 AND step_id = 'review' AND iteration = 2`,
			f.workspace, run.ID).Scan(&round2WorkID)
		if err == nil && round2WorkID != "" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if round2WorkID == "" {
		t.Fatalf("round 2 review work item was not created after resume")
	}
	f.completeWorkItem(topicID, round2WorkID, "Looks good, APPROVED")

	_, output, errText := f.waitForRunStatus(run.ID, StatusSucceeded)
	if errText != "" || output != "Looks good, APPROVED" {
		t.Fatalf("loop resumed run output=%q err=%q", output, errText)
	}

	var loopOutput string
	if err := f.pool.QueryRow(f.ctx, `SELECT output FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2 AND step_id = 'review-loop'`, f.workspace, run.ID).Scan(&loopOutput); err != nil {
		t.Fatal(err)
	}
	if loopOutput != "rounds=1 break" {
		t.Fatalf("loop output = %q, want %q", loopOutput, "rounds=1 break")
	}
}

// TestReconcileDispatchesOrphanedQueuedRun verifies that a queued run stranded by a restart
// before execute ran is picked up and executed rather than sitting until expiry.
func TestReconcileDispatchesOrphanedQueuedRun(t *testing.T) {
	f := newResumeFixture(t, "workflow_resume_queued")
	steps := []Step{
		{ID: "only-step", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Do work"},
	}
	workflowID := f.createWorkflow("Queued Recovery", steps)
	definition, err := json.Marshal(runDefinition{Name: "Queued Recovery", HideTopic: true, Steps: steps})
	if err != nil {
		t.Fatal(err)
	}
	var runID string
	f.scan(&runID, `INSERT INTO workflow_runs
		(workspace_id, workflow_id, status, trigger, created_by, definition_version, definition, created_at)
		VALUES ($1,$2,'queued','manual',$3,1,$4,now() - interval '2 minutes')
		RETURNING id::text`, f.workspace, workflowID, f.userID, definition)

	svc := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	defer svc.Shutdown(context.Background())
	svc.reconcileInterrupted(f.ctx)

	_, topicID, workID := f.waitForStepWorkItem(runID, "only-step")
	f.completeWorkItem(topicID, workID, "Recovered queued run.")

	_, output, errText := f.waitForRunStatus(runID, StatusSucceeded)
	if errText != "" || output != "Recovered queued run." {
		t.Fatalf("queued recovery output=%q err=%q", output, errText)
	}
}

// TestReconcileRespectsActiveLeaseAndExpiredBudget ensures another instance's live lease is
// never stolen and an expired-lease run past RunTimeout settles instead of resuming.
func TestReconcileRespectsActiveLeaseAndExpiredBudget(t *testing.T) {
	f := newResumeFixture(t, "workflow_resume_guards")
	steps := []Step{
		{ID: "step-a", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "A"},
		{ID: "step-b", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "B"},
	}
	workflowID := f.createWorkflow("Lease Guards", steps)
	definition, err := json.Marshal(runDefinition{Name: "Lease Guards", HideTopic: true, Steps: steps})
	if err != nil {
		t.Fatal(err)
	}

	var activeRunID string
	f.scan(&activeRunID, `INSERT INTO workflow_runs
		(workspace_id, workflow_id, status, trigger, created_by, definition_version, definition,
		 started_at, lease_owner, lease_expires_at)
		VALUES ($1,$2,'running','manual',$3,1,$4,now() - interval '1 minute','other-instance',now() + interval '5 minutes')
		RETURNING id::text`, f.workspace, workflowID, f.userID, definition)

	svc := New(f.pool, f.topics, nil, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   10 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	defer svc.Shutdown(context.Background())
	svc.reconcileInterrupted(f.ctx)

	var owner string
	if err := f.pool.QueryRow(f.ctx, `SELECT lease_owner FROM workflow_runs WHERE id = $1`, activeRunID).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != "other-instance" {
		t.Fatalf("active lease was stolen: owner=%q, want other-instance", owner)
	}

	// Expire both the lease and the RunTimeout budget: reconciliation must close the run as
	// interrupted rather than resuming remaining steps past budget.
	f.exec(`UPDATE workflow_runs
		SET started_at = now() - interval '20 minutes', lease_expires_at = now() - interval '5 seconds'
		WHERE id = $1`, activeRunID)
	f.exec(`INSERT INTO workflow_run_steps (workspace_id, run_id, step_id, parent_step_id, kind, status, started_at)
		VALUES ($1,$2,'step-a','','agent','running',now() - interval '20 minutes')`, f.workspace, activeRunID)

	svc.reconcileInterrupted(f.ctx)

	var status, errText string
	if err := f.pool.QueryRow(f.ctx, `SELECT status, error FROM workflow_runs WHERE id = $1`, activeRunID).
		Scan(&status, &errText); err != nil {
		t.Fatal(err)
	}
	if status != StatusFailed || errText != "control_plane_restarted" {
		t.Fatalf("over-budget expired run = %q %q, want failed control_plane_restarted", status, errText)
	}
}

// TestResumeWaitsForFreeSlotBeforeClaimingLease ensures a saturated concurrency pool does not
// claim a database lease that would sit unrenewed while waiting for a slot.
func TestResumeWaitsForFreeSlotBeforeClaimingLease(t *testing.T) {
	f := newResumeFixture(t, "workflow_resume_slot_full")
	steps := []Step{
		{ID: "step-1", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Step 1"},
	}
	workflowID := f.createWorkflow("Slot Guard", steps)

	svc1 := New(f.pool, f.topics, nil, Options{
		PollInterval:      30 * time.Millisecond,
		RunTimeout:        5 * time.Minute,
		LeaseTTL:          30 * time.Second,
		MaxConcurrentRuns: 1,
	})
	run, err := svc1.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	_, topicID, work1ID := f.waitForStepWorkItem(run.ID, "step-1")
	shutdownCtx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc1.Shutdown(shutdownCtx)
	f.completeWorkItem(topicID, work1ID, "Completed while down.")

	// Saturate svc2's only slot and ensure reconcile does not claim the lease.
	svc2 := New(f.pool, f.topics, nil, Options{
		PollInterval:      30 * time.Millisecond,
		RunTimeout:        5 * time.Minute,
		LeaseTTL:          30 * time.Second,
		MaxConcurrentRuns: 1,
	})
	defer svc2.Shutdown(context.Background())
	svc2.slots <- struct{}{}

	svc2.reconcileInterrupted(f.ctx)

	var leaseOwner string
	if err := f.pool.QueryRow(f.ctx, `SELECT lease_owner FROM workflow_runs WHERE id = $1`, run.ID).Scan(&leaseOwner); err != nil {
		t.Fatal(err)
	}
	if leaseOwner != "" {
		t.Fatalf("claimed lease %q while all concurrency slots were occupied", leaseOwner)
	}

	// Free the slot and verify resumption now claims a per-attempt lease token and completes.
	<-svc2.slots
	svc2.reconcileInterrupted(f.ctx)

	_, output, errText := f.waitForRunStatus(run.ID, StatusSucceeded)
	if errText != "" || output != "Completed while down." {
		t.Fatalf("resumed run output=%q err=%q", output, errText)
	}
}

// lastBlockConditionLLM decides YES/NO from the latest step output block only, so a
// condition inside an outer loop can evaluate each inner iteration independently.
type lastBlockConditionLLM struct{}

func (lastBlockConditionLLM) Enabled() bool { return true }

func (lastBlockConditionLLM) GenerateText(_ context.Context, _, userPrompt string) (string, error) {
	parts := strings.Split(userPrompt, "---")
	latest := parts[len(parts)-1]
	if strings.Contains(latest, "STOP_INNER") {
		return "YES", nil
	}
	return "NO", nil
}

// TestResumeNestedLoopWithVaryingInnerIterations verifies that replaying a completed inner
// loop from an earlier outer iteration never consumes rounds belonging to a later outer round.
func TestResumeNestedLoopWithVaryingInnerIterations(t *testing.T) {
	f := newResumeFixture(t, "workflow_resume_nested_loop")
	steps := []Step{
		{
			ID:            "outer",
			Kind:          StepLoop,
			MaxIterations: 2,
			Body: []Step{
				{
					ID:            "inner",
					Kind:          StepLoop,
					MaxIterations: 3,
					Body: []Step{
						{ID: "work", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentID, Instruction: "Do inner work"},
						{
							ID:        "stop-inner",
							Kind:      StepCondition,
							Condition: "latest output contains STOP_INNER",
							TrueSteps: []Step{{ID: "break-inner", Kind: StepBreak}},
						},
					},
				},
			},
		},
	}
	workflowID := f.createWorkflow("Nested Loop", steps)

	svc1 := New(f.pool, f.topics, lastBlockConditionLLM{}, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	run, err := svc1.RunNow(f.ctx, f.workspace, workflowID, f.userID)
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	waitForWorkStepNth := func(nth int) (topicID, workID string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			rows, err := f.pool.Query(f.ctx, `
				SELECT coalesce(r.topic_id::text, ''), coalesce(s.work_item_id::text, '')
				FROM workflow_run_steps s
				JOIN workflow_runs r ON r.id = s.run_id
				WHERE s.workspace_id = $1 AND s.run_id = $2 AND s.step_id = 'work'
				ORDER BY s.created_at ASC, s.id ASC`, f.workspace, run.ID)
			if err == nil {
				var list [][2]string
				for rows.Next() {
					var tID, wID string
					if scanErr := rows.Scan(&tID, &wID); scanErr == nil && tID != "" && wID != "" {
						list = append(list, [2]string{tID, wID})
					}
				}
				rows.Close()
				if len(list) >= nth {
					return list[nth-1][0], list[nth-1][1]
				}
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for work step #%d", nth)
		return "", ""
	}

	// Outer round 1: inner breaks after 1 iteration (summary: "rounds=0 break").
	topicID, w1 := waitForWorkStepNth(1)
	f.completeWorkItem(topicID, w1, "r1-i1 STOP_INNER")

	// Outer round 2: inner round 1 does not break, advancing to inner round 2.
	_, w2 := waitForWorkStepNth(2)
	f.completeWorkItem(topicID, w2, "r2-i1 continue")

	// Wait for outer round 2, inner round 2 to start, then simulate restart mid-step.
	_, w3 := waitForWorkStepNth(3)

	shutdownCtx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc1.Shutdown(shutdownCtx)

	f.completeWorkItem(topicID, w3, "r2-i2 STOP_INNER")

	svc2 := New(f.pool, f.topics, lastBlockConditionLLM{}, Options{
		PollInterval: 30 * time.Millisecond,
		RunTimeout:   5 * time.Minute,
		LeaseTTL:     30 * time.Second,
	})
	defer svc2.Shutdown(context.Background())
	svc2.reconcileInterrupted(f.ctx)

	_, output, errText := f.waitForRunStatus(run.ID, StatusSucceeded)
	if errText != "" || output != "r2-i2 STOP_INNER" {
		t.Fatalf("nested loop resumed output=%q err=%q", output, errText)
	}

	var userMsgCount int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND author_kind = 'user'`, f.workspace, topicID).Scan(&userMsgCount); err != nil {
		t.Fatal(err)
	}
	if userMsgCount != 3 {
		t.Fatalf("user messages = %d, want 3 (outer1:1 + outer2:2, no cross-round corruption)", userMsgCount)
	}
}

// TestShutdownConcurrentLaunchIsRaceFree verifies Shutdown and launchExecute can race
// concurrently without triggering a sync.WaitGroup panic or data race.
func TestShutdownConcurrentLaunchIsRaceFree(t *testing.T) {
	f := newResumeFixture(t, "workflow_shutdown_race")
	svc := New(f.pool, f.topics, nil, Options{
		PollInterval: 20 * time.Millisecond,
		RunTimeout:   time.Minute,
		LeaseTTL:     10 * time.Second,
	})
	var launchers sync.WaitGroup
	for i := 0; i < 16; i++ {
		launchers.Add(1)
		go func() {
			defer launchers.Done()
			svc.launchExecute(uuid.NewString(), uuid.NewString(), f.workspace)
		}()
	}
	shutdownCtx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc.Shutdown(shutdownCtx)
	launchers.Wait()

	// Launching after shutdown must be ignored cleanly.
	if svc.tryTrackRun(uuid.NewString()) {
		t.Fatal("tryTrackRun succeeded after Shutdown")
	}
	if token := svc.newLeaseToken(); !strings.HasPrefix(token, svc.instanceID+":") {
		t.Fatalf("unexpected lease token format: %q", token)
	}
}
