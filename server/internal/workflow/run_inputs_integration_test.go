package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

type runInputsFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	topics    *topic.Service
	workspace string
	userID    string
	agentA    string
	agentB    string
}

func newRunInputsFixture(t *testing.T, name string) *runInputsFixture {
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
	f := &runInputsFixture{
		t:         t,
		ctx:       ctx,
		pool:      pool,
		topics:    topic.New(pool, openUsage{}, nil, topic.Options{}),
		workspace: uuid.NewString(),
		userID:    uuid.NewString(),
	}
	f.exec(`INSERT INTO users (id, email, display_name) VALUES ($1,$2,'RunInputs')`,
		f.userID, "runinputs-"+f.userID[:8]+"@example.dev")
	f.exec(`INSERT INTO workspaces (id, name) VALUES ($1,'RunInputs')`, f.workspace)
	f.exec(`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1,$2,'superadmin')`,
		f.workspace, f.userID)
	f.scan(&f.agentA, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'AgentAlpha','public','pi',$2) RETURNING id::text`, f.workspace, f.userID)
	f.scan(&f.agentB, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'AgentBeta','public','pi',$2) RETURNING id::text`, f.workspace, f.userID)
	return f
}

func (f *runInputsFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, query, args...); err != nil {
		f.t.Fatalf("exec: %v", err)
	}
}

func (f *runInputsFixture) scan(dest *string, query string, args ...any) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, query, args...).Scan(dest); err != nil {
		f.t.Fatalf("scan: %v", err)
	}
}

func (f *runInputsFixture) appendAgentMessage(topicID, agentID, body string) string {
	f.t.Helper()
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
		f.workspace, topicID, agentID, body)
	return messageID
}

func (f *runInputsFixture) startActiveRun(topicID, roundID, agentID string) (workID, runID string) {
	f.t.Helper()
	f.scan(&workID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
		 input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{mention}',1,$6,'claimed') RETURNING id::text`,
		f.workspace, topicID, roundID, agentID, "mention:"+uuid.NewString(), f.userID)
	f.scan(&runID, `INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state)
		VALUES ($1,$2,$3,$4,$5,$6,'mention',1,$7,1,'running') RETURNING id::text`,
		f.workspace, topicID, roundID, agentID, workID, uuid.NewString(), f.userID)
	return workID, runID
}

func (f *runInputsFixture) consumeWorkIntoRun(runID, workItemID string) {
	f.t.Helper()
	var msgID string
	var watermark int64
	if err := f.pool.QueryRow(f.ctx, `SELECT coalesce(trigger_message_id::text, ''), input_watermark
		FROM topic_work_items WHERE workspace_id = $1 AND id = $2`,
		f.workspace, workItemID).Scan(&msgID, &watermark); err != nil {
		f.t.Fatalf("load work item: %v", err)
	}
	var nullableMsg any
	if msgID != "" {
		nullableMsg = msgID
	}
	f.exec(`INSERT INTO run_inputs (workspace_id, run_id, work_item_id, message_id, watermark, mode, state, consumed_at)
		VALUES ($1,$2,$3,$4,$5,'appended','consumed',now())
		ON CONFLICT (workspace_id, work_item_id) DO UPDATE
		SET run_id = EXCLUDED.run_id, mode = EXCLUDED.mode, state = 'consumed', consumed_at = now()`,
		f.workspace, runID, workItemID, nullableMsg, watermark)
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, workItemID)
}

func (f *runInputsFixture) finishRunSucceeded(topicID, runID, workID, agentID, replyBody string, updatedAt time.Time) {
	f.t.Helper()
	msgID := f.appendAgentMessage(topicID, agentID, replyBody)
	if workID != "" {
		f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
			WHERE workspace_id = $1 AND id = $2`, f.workspace, workID)
	}
	if updatedAt.IsZero() {
		f.exec(`UPDATE runs SET state = 'succeeded', result_outcome = 'replied', result_message_id = $3, updated_at = now()
			WHERE workspace_id = $1 AND id = $2`, f.workspace, runID, msgID)
		return
	}
	f.exec(`UPDATE runs SET state = 'succeeded', result_outcome = 'replied', result_message_id = $3, updated_at = $4
		WHERE workspace_id = $1 AND id = $2`, f.workspace, runID, msgID, updatedAt)
}

func (f *runInputsFixture) completeDirectWork(topicID, roundID, agentID, workID, replyBody string) {
	f.t.Helper()
	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		f.t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()

	var msgID string
	if err := tx.QueryRow(f.ctx, `WITH next_seq AS (
		UPDATE topics SET last_message_sequence = last_message_sequence + 1
		WHERE workspace_id = $1 AND id = $2
		RETURNING last_message_sequence
	)
	INSERT INTO topic_messages
		(workspace_id, topic_id, sequence, author_kind, author_id, body_format, body)
		SELECT $1, $2, last_message_sequence, 'agent', $3, 'markdown', $4 FROM next_seq
		RETURNING id::text`,
		f.workspace, topicID, agentID, replyBody).Scan(&msgID); err != nil {
		f.t.Fatalf("insert reply: %v", err)
	}
	if _, err := tx.Exec(f.ctx, `INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state, result_outcome, result_message_id)
		VALUES ($1,$2,$3,$4,$5,$6,'automation',1,$7,1,'succeeded','replied',$8)`,
		f.workspace, topicID, roundID, agentID, workID, uuid.NewString(), f.userID, msgID); err != nil {
		f.t.Fatalf("insert run: %v", err)
	}
	if _, err := tx.Exec(f.ctx, `UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, workID); err != nil {
		f.t.Fatalf("complete work item: %v", err)
	}
	if err := tx.Commit(f.ctx); err != nil {
		f.t.Fatalf("commit tx: %v", err)
	}
}

func (f *runInputsFixture) waitForStepWork(runID, stepID string) (stepRowID, topicID, roundID, workID string) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		err := f.pool.QueryRow(f.ctx, `
			SELECT s.id::text, coalesce(r.topic_id::text, ''), coalesce(w.round_id::text, ''), coalesce(s.work_item_id::text, '')
			FROM workflow_run_steps s
			JOIN workflow_runs r ON r.id = s.run_id
			LEFT JOIN topic_work_items w ON w.id = s.work_item_id AND w.workspace_id = s.workspace_id
			WHERE s.workspace_id = $1 AND s.run_id = $2 AND s.step_id = $3
			ORDER BY s.created_at DESC LIMIT 1`,
			f.workspace, runID, stepID).Scan(&stepRowID, &topicID, &roundID, &workID)
		if err == nil && stepRowID != "" && topicID != "" && roundID != "" && workID != "" {
			return stepRowID, topicID, roundID, workID
		}
		time.Sleep(25 * time.Millisecond)
	}
	f.t.Fatalf("timed out waiting for step %s work item on run %s", stepID, runID)
	return "", "", "", ""
}

func (f *runInputsFixture) waitForWorkflowStatus(runID, want string) (status, output, errText string) {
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
		time.Sleep(25 * time.Millisecond)
	}
	f.t.Fatalf("workflow run %s stayed %q (err=%q), want %q", runID, status, errText, want)
	return status, output, errText
}

// TestWorkflowStepConsumedViaRunInputsAdvancesPipeline verifies that when an automation step's
// work item is absorbed into an in-flight run via append_input, the workflow waits for that run
// to complete, collects its reply, and continues to subsequent steps instead of failing.
func TestWorkflowStepConsumedViaRunInputsAdvancesPipeline(t *testing.T) {
	f := newRunInputsFixture(t, "workflow_run_inputs_pipeline")
	steps := []Step{
		{ID: "step-1", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentA, Instruction: "Draft summary"},
		{ID: "step-2", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentB, Instruction: "Review draft"},
		{ID: "step-3", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentA, Instruction: "Finalize using {{previous}}"},
	}
	rawSteps, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	var wfID string
	f.scan(&wfID, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,'append-input-pipeline',$2::jsonb,$3) RETURNING id::text`, f.workspace, rawSteps, f.userID)
	svc := New(f.pool, f.topics, nil, Options{PollInterval: 30 * time.Millisecond})
	t.Cleanup(func() { svc.Shutdown(context.Background()) })

	run, err := svc.RunNow(f.ctx, f.workspace, wfID, f.userID)
	if err != nil {
		t.Fatalf("run workflow: %v", err)
	}

	// Step 1 finishes normally, while Agent B already starts an active mention run on the topic.
	_, topicID, roundID, step1Work := f.waitForStepWork(run.ID, "step-1")
	mentionWorkID, absorbingRunID := f.startActiveRun(topicID, roundID, f.agentB)
	f.completeDirectWork(topicID, roundID, f.agentA, step1Work, "Draft ready @AgentBeta")

	// Step 2 dispatches its work item, which is absorbed by Agent B's in-flight run.
	_, _, _, step2Work := f.waitForStepWork(run.ID, "step-2")
	f.consumeWorkIntoRun(absorbingRunID, step2Work)

	// While the absorbing run is still active, the workflow must remain running and must not start step 3.
	time.Sleep(150 * time.Millisecond)
	var wfStatus, wfErr string
	if err := f.pool.QueryRow(f.ctx, `SELECT status, error FROM workflow_runs WHERE workspace_id = $1 AND id = $2`,
		f.workspace, run.ID).Scan(&wfStatus, &wfErr); err != nil {
		t.Fatal(err)
	}
	if wfStatus != StatusRunning || wfErr != "" {
		t.Fatalf("workflow while absorbing run active = %q %q, want running", wfStatus, wfErr)
	}
	var step3Count int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2 AND step_id = 'step-3'`,
		f.workspace, run.ID).Scan(&step3Count); err != nil {
		t.Fatal(err)
	}
	if step3Count != 0 {
		t.Fatalf("step-3 started prematurely before absorbing run completed")
	}

	// Finish the absorbing run; step 2 should collect its reply and advance to step 3.
	f.finishRunSucceeded(topicID, absorbingRunID, mentionWorkID, f.agentB, "Review approved by Beta", time.Time{})
	_, _, _, step3Work := f.waitForStepWork(run.ID, "step-3")

	var step2Output string
	if err := f.pool.QueryRow(f.ctx, `SELECT output FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2 AND step_id = 'step-2'`,
		f.workspace, run.ID).Scan(&step2Output); err != nil {
		t.Fatal(err)
	}
	if step2Output != "Review approved by Beta" {
		t.Fatalf("step-2 output = %q, want %q", step2Output, "Review approved by Beta")
	}
	var step3Prompt string
	if err := f.pool.QueryRow(f.ctx, `SELECT m.body
		FROM topic_work_items w
		JOIN topic_messages m ON m.id = w.trigger_message_id AND m.workspace_id = w.workspace_id
		WHERE w.workspace_id = $1 AND w.id = $2`,
		f.workspace, step3Work).Scan(&step3Prompt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(step3Prompt, "Review approved by Beta") {
		t.Fatalf("step-3 prompt = %q, want absorbing run reply", step3Prompt)
	}

	f.completeDirectWork(topicID, roundID, f.agentA, step3Work, "Final release published")

	status, output, errText := f.waitForWorkflowStatus(run.ID, StatusSucceeded)
	if status != StatusSucceeded || errText != "" {
		t.Fatalf("workflow = %q %q, want succeeded", status, errText)
	}
	if output != "Final release published" {
		t.Fatalf("workflow output = %q, want %q", output, "Final release published")
	}
}

// TestWorkflowStepConsumedViaRunInputsFollowsDownstreamHandoff verifies that chainState,
// collectRuns, and chainEndedAt follow only handoffs created after the absorbed input's
// watermark, ignoring earlier failed handoffs from the same absorbing run.
func TestWorkflowStepConsumedViaRunInputsFollowsDownstreamHandoff(t *testing.T) {
	f := newRunInputsFixture(t, "workflow_run_inputs_handoff")
	svc := New(f.pool, f.topics, nil, Options{})

	var topicID, roundID string
	f.scan(&topicID, `INSERT INTO topics
		(workspace_id, title, visibility, mode, owner_kind, owner_id, created_by, creator_kind, creator_id, started_at)
		VALUES ($1,'Handoff Chain','private','directed','user',$2,$2,'user',$2,now()) RETURNING id::text`,
		f.workspace, f.userID)
	f.scan(&roundID, `INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, watermark)
		VALUES ($1,$2,'open','directed',1) RETURNING id::text`, f.workspace, topicID)

	mentionWorkID, absorbingRunID := f.startActiveRun(topicID, roundID, f.agentA)

	// Earlier handoff issued by the absorbing run before the step input arrived (watermark 2 < 3),
	// whose downstream run failed; this must not be included in the step's wait chain.
	var earlyHandoffID, earlyWorkID string
	f.scan(&earlyHandoffID, `INSERT INTO topic_handoffs
		(workspace_id, topic_id, from_agent_id, to_agent_id, source_run_id, note, dedupe_key, created_by)
		VALUES ($1,$2,$3,$4,$5,'earlier task',$6,$7) RETURNING id::text`,
		f.workspace, topicID, f.agentA, f.agentB, absorbingRunID, uuid.NewString(), f.userID)
	f.scan(&earlyWorkID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers, trigger_handoff_id,
		 input_watermark, origin_user_id, state, outcome, completed_at)
		VALUES ($1,$2,$3,$4,$5,'{group_handoff}',$6,2,$7,'completed','failed',now()) RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentB, "handoff:"+earlyHandoffID, earlyHandoffID, f.userID)
	f.exec(`INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state, failure_stage, failure_reason, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'group_handoff',2,$7,1,'failed','tool','earlier_handoff_failed',now())`,
		f.workspace, topicID, roundID, f.agentB, earlyWorkID, uuid.NewString(), f.userID)

	// Step work item arrives at watermark 3 and is absorbed into the active run.
	var stepWorkID string
	f.scan(&stepWorkID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
		 input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{automation}',3,$6,'pending') RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentA, "automation:"+uuid.NewString(), f.userID)
	f.consumeWorkIntoRun(absorbingRunID, stepWorkID)

	// Later handoff issued after absorbing the step input (watermark 4 > 3).
	var handoffID, downstreamWorkID string
	f.scan(&handoffID, `INSERT INTO topic_handoffs
		(workspace_id, topic_id, from_agent_id, to_agent_id, source_run_id, note, dedupe_key, created_by)
		VALUES ($1,$2,$3,$4,$5,'please verify',$6,$7) RETURNING id::text`,
		f.workspace, topicID, f.agentA, f.agentB, absorbingRunID, uuid.NewString(), f.userID)
	f.scan(&downstreamWorkID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers, trigger_handoff_id,
		 input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{group_handoff}',$6,4,$7,'claimed') RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentB, "handoff:"+handoffID, handoffID, f.userID)
	var downstreamRunID string
	f.scan(&downstreamRunID, `INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state)
		VALUES ($1,$2,$3,$4,$5,$6,'group_handoff',4,$7,1,'running') RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentB, downstreamWorkID, uuid.NewString(), f.userID)

	t1 := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second)
	f.finishRunSucceeded(topicID, absorbingRunID, mentionWorkID, f.agentA, "Alpha handed off", t1)

	// Absorbing run is done, downstream post-absorption handoff is still active; earlier failed handoff is excluded.
	pending, active, runsCount, err := svc.chainState(f.ctx, f.workspace, stepWorkID)
	if err != nil {
		t.Fatalf("chainState: %v", err)
	}
	if pending != 1 || active != 1 || runsCount != 2 {
		t.Fatalf("chainState while downstream active = (%d,%d,%d), want (1,1,2)", pending, active, runsCount)
	}

	t2 := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Second)
	f.finishRunSucceeded(topicID, downstreamRunID, downstreamWorkID, f.agentB, "Beta verified", t2)

	pending, active, runsCount, err = svc.chainState(f.ctx, f.workspace, stepWorkID)
	if err != nil {
		t.Fatalf("chainState settled: %v", err)
	}
	if pending != 0 || active != 0 || runsCount != 2 {
		t.Fatalf("chainState settled = (%d,%d,%d), want (0,0,2)", pending, active, runsCount)
	}

	output, err := svc.collectRuns(f.ctx, f.workspace, stepWorkID)
	if err != nil {
		t.Fatalf("collectRuns: %v", err)
	}
	if !strings.Contains(output, "Alpha handed off") || !strings.Contains(output, "Beta verified") {
		t.Fatalf("collectRuns output = %q, want both absorbing and downstream replies", output)
	}
	endedAt := svc.chainEndedAt(f.ctx, f.workspace, stepWorkID)
	if endedAt.Sub(t2).Abs() > time.Second {
		t.Fatalf("chainEndedAt = %s, want downstream end %s", endedAt, t2)
	}
}

// TestWorkflowStepIgnoresRequeuedRunInputs verifies that an unconsumed run_inputs entry marked
// requeued after an unrelated run failed does not pollute the step's state, output, or failure.
func TestWorkflowStepIgnoresRequeuedRunInputs(t *testing.T) {
	f := newRunInputsFixture(t, "workflow_run_inputs_requeued")
	svc := New(f.pool, f.topics, nil, Options{})

	var topicID, roundID string
	f.scan(&topicID, `INSERT INTO topics
		(workspace_id, title, visibility, mode, owner_kind, owner_id, created_by, creator_kind, creator_id, started_at)
		VALUES ($1,'Requeue Isolation','private','directed','user',$2,$2,'user',$2,now()) RETURNING id::text`,
		f.workspace, f.userID)
	f.scan(&roundID, `INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, watermark)
		VALUES ($1,$2,'open','directed',1) RETURNING id::text`, f.workspace, topicID)

	var stepWorkID string
	f.scan(&stepWorkID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
		 input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{automation}',2,$6,'pending') RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentA, "automation:"+uuid.NewString(), f.userID)

	// An earlier active run received the input as delivered, then failed without consuming it.
	oldWorkID, oldRunID := f.startActiveRun(topicID, roundID, f.agentA)
	f.exec(`INSERT INTO run_inputs (workspace_id, run_id, work_item_id, watermark, mode, state)
		VALUES ($1,$2,$3,2,'appended','requeued')`, f.workspace, oldRunID, stepWorkID)
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'failed', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, oldWorkID)
	f.exec(`UPDATE runs SET state = 'failed', failure_stage = 'tool', failure_reason = 'old_run_crashed'
		WHERE workspace_id = $1 AND id = $2`, f.workspace, oldRunID)

	pending, active, runsCount, err := svc.chainState(f.ctx, f.workspace, stepWorkID)
	if err != nil {
		t.Fatalf("chainState after requeue: %v", err)
	}
	if pending != 1 || active != 0 || runsCount != 0 {
		t.Fatalf("chainState after requeue = (%d,%d,%d), want (1,0,0)", pending, active, runsCount)
	}

	// A new direct run claims the requeued work item and succeeds; the old failed run must be ignored.
	freshEnded := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
	var freshRunID string
	f.scan(&freshRunID, `INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state)
		VALUES ($1,$2,$3,$4,$5,$6,'automation',2,$7,1,'running') RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentA, stepWorkID, uuid.NewString(), f.userID)
	f.finishRunSucceeded(topicID, freshRunID, stepWorkID, f.agentA, "Fresh run succeeded", freshEnded)

	pending, active, runsCount, err = svc.chainState(f.ctx, f.workspace, stepWorkID)
	if err != nil {
		t.Fatalf("chainState after fresh run: %v", err)
	}
	if pending != 0 || active != 0 || runsCount != 1 {
		t.Fatalf("chainState after fresh run = (%d,%d,%d), want (0,0,1)", pending, active, runsCount)
	}
	output, err := svc.collectRuns(f.ctx, f.workspace, stepWorkID)
	if err != nil {
		t.Fatalf("collectRuns after requeue: %v", err)
	}
	if output != "Fresh run succeeded" {
		t.Fatalf("output = %q, want %q", output, "Fresh run succeeded")
	}
	endedAt := svc.chainEndedAt(f.ctx, f.workspace, stepWorkID)
	if endedAt.Sub(freshEnded).Abs() > time.Second {
		t.Fatalf("chainEndedAt = %s, want %s", endedAt, freshEnded)
	}
}

// TestSettleInterruptedAdoptsConsumedRunInputs verifies that detached/orphaned workflow
// reconciliation waits for an absorbing run and adopts its outcome and end timestamp.
func TestSettleInterruptedAdoptsConsumedRunInputs(t *testing.T) {
	steps := []Step{{ID: "release", Kind: StepAgent, Target: TargetFixed, Instruction: "Run release"}}
	f := newSettleFixture(t, "workflow_settle_run_inputs", `[{"id":"release","kind":"agent","target":"fixed","instruction":"Run release"}]`)
	f.service = New(f.pool, topic.New(f.pool, nil, nil, topic.Options{}), nil, Options{})
	f.interruptedRun(steps, "release")

	// Simulate the step work item being absorbed by another active run via run_inputs:
	// an absorbed work item transitions from pending directly to completed on consume,
	// while the absorbing run holds the single claimed slot for this agent.
	f.exec(`UPDATE topic_work_items SET state = 'pending' WHERE workspace_id = $1 AND id = $2`,
		f.workspace, f.workID)
	var mentionWorkID, absorbingRunID string
	f.scan(&mentionWorkID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
		 input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{mention}',1,$6,'claimed') RETURNING id::text`,
		f.workspace, f.topicID, f.roundID, f.agentID, "mention:"+uuid.NewString(), f.userID)
	f.scan(&absorbingRunID, `INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state)
		VALUES ($1,$2,$3,$4,$5,$6,'mention',1,$7,1,'running') RETURNING id::text`,
		f.workspace, f.topicID, f.roundID, f.agentID, mentionWorkID, uuid.NewString(), f.userID)
	f.exec(`INSERT INTO run_inputs (workspace_id, run_id, work_item_id, watermark, mode, state, consumed_at)
		VALUES ($1,$2,$3,2,'appended','consumed',now())`, f.workspace, absorbingRunID, f.workID)
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.workID)

	// While the absorbing run is still active, settle must leave the workflow run open.
	f.settle()
	if status, _, msg := f.runFields(); status != StatusRunning || msg != "" {
		t.Fatalf("run while absorbing active = %q %q, want running", status, msg)
	}

	// Once the absorbing run finishes, settle adopts its reply and finish timestamp.
	ended := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Second)
	var msgID string
	f.scan(&msgID, `INSERT INTO topic_messages
		(workspace_id, topic_id, sequence, author_kind, author_id, body_format, body)
		VALUES ($1,$2,(SELECT coalesce(max(sequence),0)+1 FROM topic_messages WHERE workspace_id=$1 AND topic_id=$2),
		        'agent',$3,'markdown','Absorbed release complete') RETURNING id::text`,
		f.workspace, f.topicID, f.agentID)
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, mentionWorkID)
	f.exec(`UPDATE runs SET state = 'succeeded', result_outcome = 'replied', result_message_id = $3, updated_at = $4
		WHERE workspace_id = $1 AND id = $2`, f.workspace, absorbingRunID, msgID, ended)

	f.settle()

	status, output, msg := f.runFields()
	if status != StatusSucceeded || msg != "" {
		t.Fatalf("settled run = %q %q, want succeeded", status, msg)
	}
	if output != "Absorbed release complete" {
		t.Fatalf("settled output = %q", output)
	}
	var finishedAt time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT finished_at FROM workflow_runs WHERE workspace_id = $1 AND id = $2`,
		f.workspace, f.runID).Scan(&finishedAt); err != nil {
		t.Fatal(err)
	}
	if finishedAt.Sub(ended).Abs() > 2*time.Second {
		t.Fatalf("finished_at = %s, want %s", finishedAt, ended)
	}
}

// TestWorkflowStepConsumedRunFailurePropagates verifies that when the absorbing run fails after
// consuming the step's input, the workflow reports that failure reason instead of no agent triggered.
func TestWorkflowStepConsumedRunFailurePropagates(t *testing.T) {
	f := newRunInputsFixture(t, "workflow_run_inputs_failure")
	svc := New(f.pool, f.topics, nil, Options{})

	var topicID, roundID string
	f.scan(&topicID, `INSERT INTO topics
		(workspace_id, title, visibility, mode, owner_kind, owner_id, created_by, creator_kind, creator_id, started_at)
		VALUES ($1,'Failure Propagation','private','directed','user',$2,$2,'user',$2,now()) RETURNING id::text`,
		f.workspace, f.userID)
	f.scan(&roundID, `INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, watermark)
		VALUES ($1,$2,'open','directed',1) RETURNING id::text`, f.workspace, topicID)

	var stepWorkID string
	f.scan(&stepWorkID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
		 input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{automation}',2,$6,'pending') RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentA, "automation:"+uuid.NewString(), f.userID)

	mentionWorkID, absorbingRunID := f.startActiveRun(topicID, roundID, f.agentA)
	f.consumeWorkIntoRun(absorbingRunID, stepWorkID)

	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'failed', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, mentionWorkID)
	f.exec(`UPDATE runs SET state = 'failed', failure_stage = 'provider', failure_reason = 'provider_timeout'
		WHERE workspace_id = $1 AND id = $2`, f.workspace, absorbingRunID)

	pending, active, runsCount, err := svc.chainState(f.ctx, f.workspace, stepWorkID)
	if err != nil {
		t.Fatalf("chainState: %v", err)
	}
	if pending != 0 || active != 0 || runsCount != 1 {
		t.Fatalf("chainState = (%d,%d,%d), want (0,0,1)", pending, active, runsCount)
	}
	_, err = svc.collectRuns(f.ctx, f.workspace, stepWorkID)
	if err == nil || err.Error() != "workflow: provider_timeout" {
		t.Fatalf("collectRuns err = %v, want workflow: provider_timeout", err)
	}
}

// TestResumeStepWithConsumedRunInputs verifies that a multi-step workflow resumed after a
// control-plane restart adopts a step consumed via run_inputs and proceeds to the next step.
func TestResumeStepWithConsumedRunInputs(t *testing.T) {
	f := newRunInputsFixture(t, "workflow_resume_run_inputs")
	steps := []Step{
		{ID: "step-1", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentA, Instruction: "Collect diagnostics"},
		{ID: "step-2", Kind: StepAgent, Target: TargetFixed, AgentID: f.agentB, Instruction: "Summarize {{previous}}"},
	}
	rawSteps, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	var wfID string
	f.scan(&wfID, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,'resume-run-inputs',$2::jsonb,$3) RETURNING id::text`, f.workspace, rawSteps, f.userID)

	svc1 := New(f.pool, f.topics, nil, Options{PollInterval: 30 * time.Millisecond, LeaseTTL: 30 * time.Second})
	run, err := svc1.RunNow(f.ctx, f.workspace, wfID, f.userID)
	if err != nil {
		t.Fatalf("run workflow: %v", err)
	}
	_, topicID, roundID, step1Work := f.waitForStepWork(run.ID, "step-1")

	// Shut down the first control plane while step-1's work item is still pending.
	svc1.Shutdown(context.Background())

	// While offline, an existing run for Agent A absorbs step-1 via run_inputs and finishes.
	mentionWorkID, absorbingRunID := f.startActiveRun(topicID, roundID, f.agentA)
	f.consumeWorkIntoRun(absorbingRunID, step1Work)
	f.finishRunSucceeded(topicID, absorbingRunID, mentionWorkID, f.agentA, "Diagnostics OK", time.Time{})

	// A replacement control plane resumes the workflow; step-1 adopts the absorbing run's reply and starts step-2.
	svc2 := New(f.pool, f.topics, nil, Options{PollInterval: 30 * time.Millisecond, LeaseTTL: 30 * time.Second})
	t.Cleanup(func() { svc2.Shutdown(context.Background()) })
	svc2.reconcileInterrupted(f.ctx)

	_, _, _, step2Work := f.waitForStepWork(run.ID, "step-2")
	var step1Output string
	if err := f.pool.QueryRow(f.ctx, `SELECT output FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2 AND step_id = 'step-1'`,
		f.workspace, run.ID).Scan(&step1Output); err != nil {
		t.Fatal(err)
	}
	if step1Output != "Diagnostics OK" {
		t.Fatalf("step-1 output = %q, want %q", step1Output, "Diagnostics OK")
	}
	var step2Prompt string
	if err := f.pool.QueryRow(f.ctx, `SELECT m.body
		FROM topic_work_items w
		JOIN topic_messages m ON m.id = w.trigger_message_id AND m.workspace_id = w.workspace_id
		WHERE w.workspace_id = $1 AND w.id = $2`,
		f.workspace, step2Work).Scan(&step2Prompt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(step2Prompt, "Diagnostics OK") {
		t.Fatalf("step-2 prompt = %q, want absorbed step-1 reply", step2Prompt)
	}

	f.completeDirectWork(topicID, roundID, f.agentB, step2Work, "Summary ready")

	status, output, errText := f.waitForWorkflowStatus(run.ID, StatusSucceeded)
	if status != StatusSucceeded || errText != "" {
		t.Fatalf("resumed workflow = %q %q, want succeeded", status, errText)
	}
	if output != "Summary ready" {
		t.Fatalf("resumed output = %q, want %q", output, "Summary ready")
	}
}
