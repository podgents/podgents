package workflow

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

// settleFixture is a workspace whose recipe run lost its execution: the recipe row and its
// last step still say running, while the agent run the step was waiting on has settled.
type settleFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	service   *Service
	workspace string
	userID    string
	agentID   string
	workflow  string
	topicID   string
	roundID   string
	runID     string
	stepID    string
	workID    string
}

func newSettleFixture(t *testing.T, name string, steps string) *settleFixture {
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
	f := &settleFixture{t: t, ctx: ctx, pool: pool, workspace: uuid.NewString(), userID: uuid.NewString()}
	f.exec(`INSERT INTO users (id, email, display_name) VALUES ($1,$2,'Settle')`,
		f.userID, "settle-"+f.userID[:8]+"@example.dev")
	f.exec(`INSERT INTO workspaces (id, name) VALUES ($1,'Settle')`, f.workspace)
	f.exec(`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1,$2,'superadmin')`,
		f.workspace, f.userID)
	f.scan(&f.agentID, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'Pi','public','pi',$2) RETURNING id::text`, f.workspace, f.userID)
	f.scan(&f.workflow, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,'自动发版',$2::jsonb,$3) RETURNING id::text`, f.workspace, steps, f.userID)
	f.scan(&f.topicID, `INSERT INTO topics
		(workspace_id, title, visibility, mode, owner_kind, owner_id, created_by,
		 creator_kind, creator_id, started_at)
		VALUES ($1,'自动化 · 自动发版','private','directed','user',$2,$2,'user',$2,now())
		RETURNING id::text`, f.workspace, f.userID)
	f.scan(&f.roundID, `INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, watermark)
		VALUES ($1,$2,'open','directed',1) RETURNING id::text`, f.workspace, f.topicID)
	return f
}

func (f *settleFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, query, args...); err != nil {
		f.t.Fatalf("exec: %v", err)
	}
}

func (f *settleFixture) scan(dest *string, query string, args ...any) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, query, args...).Scan(dest); err != nil {
		f.t.Fatalf("scan: %v", err)
	}
}

// interruptedRun creates the workflow run whose process is gone: it started an hour ago,
// so past every grace period, and its single open step waits on the given work item.
func (f *settleFixture) interruptedRun(steps []Step, workStepID string) {
	f.interruptedRunAge(steps, workStepID, time.Hour)
}

// interruptedRunAge places the lost execution's start at the given age, so the sweep's
// staleness window and its absolute ceiling can be told apart.
func (f *settleFixture) interruptedRunAge(steps []Step, workStepID string, age time.Duration) {
	f.t.Helper()
	definition, err := json.Marshal(runDefinition{Name: "自动发版", HideTopic: true, Steps: steps})
	if err != nil {
		f.t.Fatal(err)
	}
	f.scan(&f.runID, `INSERT INTO workflow_runs
		(workspace_id, workflow_id, status, trigger, created_by, topic_id,
		 definition_version, definition, started_at)
		VALUES ($1,$2,'running','manual',$3,$4,1,$5,now() - make_interval(secs => $6))
		RETURNING id::text`, f.workspace, f.workflow, f.userID, f.topicID, definition, age.Seconds())
	f.scan(&f.workID, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
		 input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{automation}',1,$6,'claimed') RETURNING id::text`,
		f.workspace, f.topicID, f.roundID, f.agentID, "message:"+uuid.NewString(), f.userID)
	f.scan(&f.stepID, `INSERT INTO workflow_run_steps
		(workspace_id, run_id, step_id, parent_step_id, kind, status, input, started_at, work_item_id)
		VALUES ($1,$2,$3,'','agent','running','对仓库执行一次发版',now(),$4) RETURNING id::text`,
		f.workspace, f.runID, workStepID, f.workID)
}

// agentRun records the agent run of the waiting step; a settled run points at its reply,
// which is what the recipe reports as its output.
func (f *settleFixture) agentRun(state, body string) {
	f.t.Helper()
	var messageID any
	if body != "" {
		var id string
		f.scan(&id, `INSERT INTO topic_messages
			(workspace_id, topic_id, sequence, author_kind, author_id, body_format, body)
			VALUES ($1,$2,(SELECT coalesce(max(sequence),0)+1 FROM topic_messages WHERE workspace_id=$1 AND topic_id=$2),
			        'agent',$3,'markdown',$4) RETURNING id::text`,
			f.workspace, f.topicID, f.agentID, body)
		messageID = id
	}
	f.exec(`INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state, result_outcome, result_message_id)
		VALUES ($1,$2,$3,$4,$5,$6,'schedule',1,$7,1,$8,$9,$10)`,
		f.workspace, f.topicID, f.roundID, f.agentID, f.workID, uuid.NewString(), f.userID,
		state, outcomeFor(state, body), messageID)
}

func outcomeFor(state, body string) string {
	if state == "succeeded" && body != "" {
		return "replied"
	}
	return ""
}

func (f *settleFixture) runFields() (status, output, message string) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, `SELECT status, output, error FROM workflow_runs
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.runID).Scan(&status, &output, &message); err != nil {
		f.t.Fatal(err)
	}
	return status, output, message
}

func (f *settleFixture) stepFields() (status, output string) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, `SELECT status, output FROM workflow_run_steps
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.stepID).Scan(&status, &output); err != nil {
		f.t.Fatal(err)
	}
	return status, output
}

func (f *settleFixture) settle() {
	f.t.Helper()
	f.service.reconcileInterrupted(f.ctx)
}

// TestSettleInterruptedAdoptsAgentOutcome: the release finished after the control plane that
// was watching it restarted, so the record reports the agent's result instead of a failure.
func TestSettleInterruptedAdoptsAgentOutcome(t *testing.T) {
	steps := []Step{{ID: "release", Kind: StepAgent, Target: TargetFixed, AgentID: "x", Instruction: "发版"}}
	f := newSettleFixture(t, "workflow_settle_succeeded", `[{"id":"release","kind":"agent","target":"fixed","instruction":"发版"}]`)
	f.service = New(f.pool, topic.New(f.pool, nil, nil, topic.Options{}), nil, Options{})
	f.interruptedRun(steps, "release")
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.workID)
	f.agentRun("succeeded", "发版完成，0.1.2.7 已上线。")

	f.settle()

	status, output, message := f.runFields()
	if status != StatusSucceeded || message != "" {
		t.Fatalf("run = %q %q, want succeeded", status, message)
	}
	if output != "发版完成，0.1.2.7 已上线。" {
		t.Fatalf("run output = %q", output)
	}
	if stepStatus, _ := f.stepFields(); stepStatus != StatusSucceeded {
		t.Fatalf("step = %q, want succeeded", stepStatus)
	}
}

// TestSettleInterruptedWaitsForRunningAgent: while the agent is still working the run stays
// running, because the work is genuinely in flight.
func TestSettleInterruptedWaitsForRunningAgent(t *testing.T) {
	steps := []Step{{ID: "release", Kind: StepAgent, Target: TargetFixed, Instruction: "发版"}}
	f := newSettleFixture(t, "workflow_settle_running", `[{"id":"release","kind":"agent","target":"fixed","instruction":"发版"}]`)
	f.service = New(f.pool, topic.New(f.pool, nil, nil, topic.Options{}), nil, Options{})
	f.interruptedRun(steps, "release")
	f.agentRun("running", "")

	f.settle()

	if status, _, _ := f.runFields(); status != StatusRunning {
		t.Fatalf("run = %q, want running", status)
	}
	if stepStatus, _ := f.stepFields(); stepStatus != StatusRunning {
		t.Fatalf("step = %q, want running", stepStatus)
	}
}

// TestSettleInterruptedClosesStalledRun: a run that has been open for twice its budget while
// its agent work never settled stops holding the recipe's single active run.
func TestSettleInterruptedClosesStalledRun(t *testing.T) {
	steps := []Step{{ID: "release", Kind: StepAgent, Target: TargetFixed, Instruction: "发版"}}
	f := newSettleFixture(t, "workflow_settle_stalled", `[{"id":"release","kind":"agent","target":"fixed","instruction":"发版"}]`)
	f.service = New(f.pool, topic.New(f.pool, nil, nil, topic.Options{}), nil, Options{})
	f.interruptedRunAge(steps, "release", 3*45*time.Minute)
	f.agentRun("queued", "")

	f.settle()

	status, _, message := f.runFields()
	if status != StatusFailed || message != "run_never_settled" {
		t.Fatalf("run = %q %q, want closed as interrupted", status, message)
	}
	if stepStatus, _ := f.stepFields(); stepStatus != StatusFailed {
		t.Fatalf("step = %q, want failed", stepStatus)
	}
}

// TestSettleInterruptedFailsFailedAgent: a settled chain that failed is reported as failed.
func TestSettleInterruptedFailsFailedAgent(t *testing.T) {
	steps := []Step{{ID: "release", Kind: StepAgent, Target: TargetFixed, Instruction: "发版"}}
	f := newSettleFixture(t, "workflow_settle_failed", `[{"id":"release","kind":"agent","target":"fixed","instruction":"发版"}]`)
	f.service = New(f.pool, topic.New(f.pool, nil, nil, topic.Options{}), nil, Options{})
	f.interruptedRun(steps, "release")
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'failed', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.workID)
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO runs
		(workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
		 input_watermark, origin_user_id, config_version, state, failure_stage, failure_reason)
		VALUES ($1,$2,$3,$4,$5,$6,'schedule',1,$7,1,'failed','tool','agent_failed')`,
		f.workspace, f.topicID, f.roundID, f.agentID, f.workID, uuid.NewString(), f.userID); err != nil {
		t.Fatal(err)
	}

	f.settle()

	status, _, message := f.runFields()
	if status != StatusFailed || message != "workflow: agent_failed" {
		t.Fatalf("run = %q %q, want failed with the agent's reason", status, message)
	}
}

// TestSettleInterruptedClosesRunWithStepsLeft: when the interrupted step is not the last one
// the run cannot be concluded, so it is closed as interrupted rather than claiming a result.
func TestSettleInterruptedClosesRunWithStepsLeft(t *testing.T) {
	steps := []Step{
		{ID: "release", Kind: StepAgent, Target: TargetFixed, Instruction: "发版"},
		{ID: "summary", Kind: StepAgent, Target: TargetFixed, Instruction: "写总结"},
	}
	f := newSettleFixture(t, "workflow_settle_left", `[{"id":"release","kind":"agent","target":"fixed","instruction":"发版"},{"id":"summary","kind":"agent","target":"fixed","instruction":"写总结"}]`)
	f.service = New(f.pool, topic.New(f.pool, nil, nil, topic.Options{}), nil, Options{})
	f.interruptedRun(steps, "release")
	f.exec(`UPDATE topic_work_items SET state = 'completed', outcome = 'replied', completed_at = now()
		WHERE workspace_id = $1 AND id = $2`, f.workspace, f.workID)
	f.agentRun("succeeded", "发版完成")

	f.settle()

	status, _, message := f.runFields()
	if status != StatusFailed || message != "control_plane_restarted" {
		t.Fatalf("run = %q %q, want failed interrupted", status, message)
	}
	if stepStatus, _ := f.stepFields(); stepStatus != StatusFailed {
		t.Fatalf("step = %q, want failed", stepStatus)
	}
}
