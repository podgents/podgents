package workflow

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

// openUsage lets the fixture's user trigger the recipe's public agent.
type openUsage struct{}

func (openUsage) CheckUsageWith(context.Context, sqlkit.Querier, string, string, string, bool) (authz.Decision, error) {
	return authz.Decision{Allowed: true}, nil
}

// detachFixture is a workspace with one recipe whose only step posts into a real run topic.
// No executor claims the work, so the step can only end by spending the recipe's budget.
type detachFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	topics    *topic.Service
	workspace string
	userID    string
	agentID   string
	workflow  string
	topicID   string
	runID     string
}

func newDetachFixture(t *testing.T, name string) *detachFixture {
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
	f := &detachFixture{t: t, ctx: ctx, pool: pool, workspace: uuid.NewString(), userID: uuid.NewString()}
	f.exec(`INSERT INTO users (id, email, display_name) VALUES ($1,$2,'Detach')`,
		f.userID, "detach-"+f.userID[:8]+"@example.dev")
	f.exec(`INSERT INTO workspaces (id, name) VALUES ($1,'Detach')`, f.workspace)
	f.exec(`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1,$2,'superadmin')`,
		f.workspace, f.userID)
	if err := pool.QueryRow(ctx, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'Pi','public','pi',$2) RETURNING id::text`, f.workspace, f.userID).Scan(&f.agentID); err != nil {
		t.Fatalf("agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,'自动发版',$2::jsonb,$3) RETURNING id::text`,
		f.workspace, `[{"id":"release","kind":"agent","target":"fixed","instruction":"对仓库执行一次发版"}]`,
		f.userID).Scan(&f.workflow); err != nil {
		t.Fatalf("workflow: %v", err)
	}
	f.topics = topic.New(pool, openUsage{}, nil, topic.Options{})
	// A directed topic with the agent on it; posting a step message then queues work that no
	// executor claims, which is what a step can only leave by spending its budget.
	if err := pool.QueryRow(ctx, `INSERT INTO topics
		(workspace_id, title, visibility, mode, owner_kind, owner_id, created_by,
		 creator_kind, creator_id, started_at)
		VALUES ($1,'自动化 · 自动发版','private','directed','user',$2,$2,'user',$2,now())
		RETURNING id::text`, f.workspace, f.userID).Scan(&f.topicID); err != nil {
		t.Fatalf("topic: %v", err)
	}
	f.exec(`INSERT INTO topic_participants (workspace_id, topic_id, participant_kind, participant_id, role, added_by)
		VALUES ($1,$2,'user',$3,'owner',$3), ($1,$2,'agent',$4,'member',$3)`,
		f.workspace, f.topicID, f.userID, f.agentID)
	f.exec(`INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, watermark)
		VALUES ($1,$2,'open','directed',1)`, f.workspace, f.topicID)
	return f
}

func (f *detachFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, query, args...); err != nil {
		f.t.Fatalf("exec: %v", err)
	}
}

// queuedRun pins the recipe and points the run at the topic the step will post into.
func (f *detachFixture) queuedRun(steps []Step) {
	f.t.Helper()
	definition, err := json.Marshal(runDefinition{Name: "自动发版", HideTopic: true, Steps: steps})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO workflow_runs
		(workspace_id, workflow_id, status, trigger, created_by, topic_id, definition_version, definition)
		VALUES ($1,$2,'queued','manual',$3,$4,1,$5) RETURNING id::text`,
		f.workspace, f.workflow, f.userID, f.topicID, definition).Scan(&f.runID); err != nil {
		f.t.Fatalf("run: %v", err)
	}
}

// runFields reads the run's verdict.
func (f *detachFixture) runFields() (status, output, message string, detached bool) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, `SELECT status, output, error, detached_at IS NOT NULL FROM workflow_runs
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.runID).
		Scan(&status, &output, &message, &detached); err != nil {
		f.t.Fatal(err)
	}
	return status, output, message, detached
}

// openStep returns the step the sweep will read and the work item it waits on.
func (f *detachFixture) openStep() (stepID, status, workItemID string) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, `SELECT id::text, status, coalesce(work_item_id::text, '')
		FROM workflow_run_steps WHERE workspace_id = $1 AND run_id = $2 ORDER BY created_at DESC LIMIT 1`,
		f.workspace, f.runID).Scan(&stepID, &status, &workItemID); err != nil {
		f.t.Fatal(err)
	}
	return stepID, status, workItemID
}

// settleAfter marks the agent's own run as finished at the given moment and moves the run
// past the sweep's staleness window, the way a restarted control plane would find it later.
func (f *detachFixture) settleAfter(workItemID, body string) time.Time {
	f.t.Helper()
	var messageID string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO topic_messages
		(workspace_id, topic_id, sequence, author_kind, author_id, body_format, body)
		VALUES ($1,$2,(SELECT coalesce(max(sequence),0)+1 FROM topic_messages WHERE workspace_id=$1 AND topic_id=$2),
		        'agent',$3,'markdown',$4) RETURNING id::text`,
		f.workspace, f.topicID, f.agentID, body).Scan(&messageID); err != nil {
		f.t.Fatal(err)
	}
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, workItemID)
	var roundID string
	if err := f.pool.QueryRow(f.ctx, `SELECT round_id::text FROM topic_work_items
		WHERE workspace_id = $1 AND id = $2`, f.workspace, workItemID).Scan(&roundID); err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state, result_outcome, result_message_id)
		VALUES ($1,$2,$3,$4,$5,$6,'schedule',1,$7,1,'succeeded','replied',$8)`,
		f.workspace, f.topicID, roundID, f.agentID, workItemID, uuid.NewString(), f.userID, messageID)
	ended := time.Now().UTC().Add(-90 * time.Minute).Truncate(time.Second)
	f.exec(`UPDATE runs SET updated_at = $3 WHERE workspace_id = $1 AND work_item_id = $2`,
		f.workspace, workItemID, ended)
	f.exec(`UPDATE workflow_runs SET started_at = now() - interval '2 hours' WHERE id = $1`, f.runID)
	return ended
}

// TestDetachedRunWaitsForItsAgent: a step that spends the recipe's budget keeps its record
// open, and the sweep then reports what the agent did rather than a failure.
func TestDetachedRunWaitsForItsAgent(t *testing.T) {
	f := newDetachFixture(t, "workflow_detach_settle")
	steps := []Step{{ID: "release", Kind: StepAgent, Target: TargetFixed, AgentID: "fixed", Instruction: "对仓库执行一次发版"}}
	steps[0].AgentID = f.agentID
	f.queuedRun(steps)
	service := New(f.pool, f.topics, nil, Options{RunTimeout: 1200 * time.Millisecond, PollInterval: 50 * time.Millisecond})

	service.execute(f.runID, f.workflow, f.workspace)

	status, _, _, detached := f.runFields()
	if status != StatusRunning || !detached {
		t.Fatalf("run after budget = %q detached=%v, want running and detached", status, detached)
	}
	stepID, stepStatus, workItemID := f.openStep()
	if stepStatus != StatusRunning || workItemID == "" {
		t.Fatalf("step after budget = %q work=%q, want running with a work item", stepStatus, workItemID)
	}

	ended := f.settleAfter(workItemID, "发版完成，0.1.2.7 已上线。")
	service.reconcileInterrupted(f.ctx)

	status, output, message, _ := f.runFields()
	if status != StatusSucceeded || message != "" {
		t.Fatalf("settled run = %q %q, want succeeded", status, message)
	}
	if output != "发版完成，0.1.2.7 已上线。" {
		t.Fatalf("settled output = %q", output)
	}
	// The duration belongs to the agent's work, not to the moment the sweep found the run.
	var finishedAt time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT finished_at FROM workflow_runs WHERE workspace_id = $1 AND id = $2`,
		f.workspace, f.runID).Scan(&finishedAt); err != nil {
		t.Fatal(err)
	}
	if finishedAt.Sub(ended).Abs() > 2*time.Second {
		t.Fatalf("run finished_at = %s, want the agent's finish %s", finishedAt, ended)
	}
	var stepFinished time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT finished_at FROM workflow_run_steps WHERE workspace_id = $1 AND id = $2`,
		f.workspace, stepID).Scan(&stepFinished); err != nil {
		t.Fatal(err)
	}
	if stepFinished.Sub(ended).Abs() > 2*time.Second {
		t.Fatalf("step finished_at = %s, want the agent's finish %s", stepFinished, ended)
	}
	var finalStep string
	if err := f.pool.QueryRow(f.ctx, `SELECT status FROM workflow_run_steps WHERE workspace_id = $1 AND id = $2`,
		f.workspace, stepID).Scan(&finalStep); err != nil {
		t.Fatal(err)
	}
	if finalStep != StatusSucceeded {
		t.Fatalf("settled step = %q, want succeeded", finalStep)
	}
}

// TestDetachedRunWithStepsLeftReportsItsBudget: a detach that leaves steps unrun is closed
// with the budget as the reason, not a control-plane restart.
func TestDetachedRunWithStepsLeftReportsItsBudget(t *testing.T) {
	steps := []Step{
		{ID: "release", Kind: StepAgent, Target: TargetFixed, Instruction: "对仓库执行一次发版"},
		{ID: "summary", Kind: StepAgent, Target: TargetFixed, Instruction: "写总结"},
	}
	f := newSettleFixture(t, "workflow_detach_left", `[{"id":"release","kind":"agent","target":"fixed","instruction":"发版"},{"id":"summary","kind":"agent","target":"fixed","instruction":"写总结"}]`)
	f.service = New(f.pool, topic.New(f.pool, nil, nil, topic.Options{}), nil, Options{})
	f.interruptedRun(steps, "release")
	f.exec(`UPDATE workflow_runs SET detached_at = now() WHERE workspace_id = $1 AND id = $2`, f.workspace, f.runID)
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.workID)
	f.agentRun("succeeded", "发版完成")

	f.settle()

	status, _, message := f.runFields()
	if status != StatusFailed || message != "run_timed_out" {
		t.Fatalf("run = %q %q, want closed as out of budget", status, message)
	}
}

// TestFinishedAtFallsBackToNow: closing a run or a step without an end time records the
// moment it closed, not year 1.
func TestFinishedAtFallsBackToNow(t *testing.T) {
	f := newDetachFixture(t, "workflow_finish_stamp")
	f.queuedRun([]Step{})
	service := New(f.pool, f.topics, nil, Options{})

	// A recipe without steps runs to completion here and closes the run right away.
	service.execute(f.runID, f.workflow, f.workspace)

	var status string
	var finishedAt time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT status, finished_at FROM workflow_runs
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.runID).Scan(&status, &finishedAt); err != nil {
		t.Fatal(err)
	}
	if status != StatusSucceeded {
		t.Fatalf("run = %q, want succeeded", status)
	}
	if delta := time.Since(finishedAt).Abs(); delta > 10*time.Second {
		t.Fatalf("run finished_at = %s, want about now", finishedAt)
	}

	var stepID string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO workflow_run_steps
		(workspace_id, run_id, step_id, parent_step_id, kind, status, started_at)
		VALUES ($1,$2,'release','','agent','running',now()) RETURNING id::text`,
		f.workspace, f.runID).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	service.finishStep(stepID, StatusSucceeded, "done", "", time.Time{})
	var stepStatus string
	var stepFinished time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT status, finished_at FROM workflow_run_steps
		WHERE workspace_id = $1 AND id = $2`, f.workspace, stepID).Scan(&stepStatus, &stepFinished); err != nil {
		t.Fatal(err)
	}
	if stepStatus != StatusSucceeded {
		t.Fatalf("step = %q, want succeeded", stepStatus)
	}
	if delta := time.Since(stepFinished).Abs(); delta > 10*time.Second {
		t.Fatalf("step finished_at = %s, want about now", stepFinished)
	}
}
