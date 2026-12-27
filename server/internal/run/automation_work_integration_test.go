package run

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

// automationUsage lets every trigger through: these tests are about queue hygiene, not eligibility.
type automationUsage struct{}

func (automationUsage) CheckUsageWith(context.Context, sqlkit.Querier, string, string, string, bool) (authz.Decision, error) {
	return authz.Decision{Allowed: true}, nil
}

// automationFixture is one workspace with an agent and a recipe. Each queuedAutomationWork call adds
// one recipe run, its automation topic and the pending work item that topic's first message creates —
// exactly the leftovers a stopped automation leaves behind.
type automationFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	runs      *Service
	workspace string
	userID    string
	agentID   string
}

func newAutomationFixture(t *testing.T, name string, expiry time.Duration) *automationFixture {
	t.Helper()
	dsn := pgtest.DSN(t, name)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := &automationFixture{t: t, ctx: ctx, pool: pool, workspace: uuid.NewString(), userID: uuid.NewString()}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1,$2,'Automation')`,
		f.userID, "automation-"+f.userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1,'Automation')`, f.workspace); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'Pi','public','pi',$2) RETURNING id::text`, f.workspace, f.userID).Scan(&f.agentID); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pub := &events.Publisher{Journal: db, Hub: events.NewHub()}
	topics := topic.New(pool, automationUsage{}, pub, topic.Options{Logger: logger})
	f.runs = New(pool, topics, nil, pub, Options{
		Logger: logger, HeartbeatTimeout: 45 * time.Second, ReconcileTimeout: time.Hour,
		AutomationWorkExpiry: expiry, Now: time.Now,
	})
	return f
}

// queuedAutomationWork queues one automation request created at the given time, behind a workflow
// run in runStatus. Each request gets its own recipe because one recipe may only have one active run.
// It returns the work item id.
func (f *automationFixture) queuedAutomationWork(runStatus string, created time.Time) string {
	f.t.Helper()
	var topicID, roundID, runID, messageID, workID string
	recipeName := "桌面端出包部署 " + uuid.NewString()[:8]
	var workflowID string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,$2,'[]'::jsonb,$3) RETURNING id::text`,
		f.workspace, recipeName, f.userID).Scan(&workflowID); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO topics
		(workspace_id, title, visibility, mode, owner_kind, owner_id, created_by,
		 creator_kind, creator_id, started_at)
		VALUES ($1,'自动化 · 桌面端出包部署','private','directed','user',$2,$2,'user',$2,now())
		RETURNING id::text`, f.workspace, f.userID).Scan(&topicID); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, watermark)
		VALUES ($1,$2,'open','directed',1) RETURNING id::text`, f.workspace, topicID).Scan(&roundID); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO workflow_runs
		(workspace_id, workflow_id, status, trigger, created_by, topic_id, definition_version, definition)
		VALUES ($1,$2,$3,'schedule',$4,$5,1,'{}'::jsonb) RETURNING id::text`,
		f.workspace, workflowID, runStatus, f.userID, topicID).Scan(&runID); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO topic_messages
		(workspace_id, topic_id, sequence, author_kind, author_id, body_format, body, meta)
		VALUES ($1,$2,1,'user',$3,'markdown','出包',jsonb_build_object('automation_run_id',$4::text))
		RETURNING id::text`, f.workspace, topicID, f.userID, runID).Scan(&messageID); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO topic_work_items
		(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
		 trigger_message_id, input_watermark, origin_user_id, state, created_at)
		VALUES ($1,$2,$3,$4,$5,'{automation}',$6,1,$7,'pending',$8) RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentID, "message:"+messageID, messageID, f.userID, created).Scan(&workID); err != nil {
		f.t.Fatal(err)
	}
	return workID
}

func (f *automationFixture) workItemState(workID string) string {
	f.t.Helper()
	var state string
	if err := f.pool.QueryRow(f.ctx, `SELECT state FROM topic_work_items WHERE workspace_id = $1 AND id = $2`,
		f.workspace, workID).Scan(&state); err != nil {
		f.t.Fatal(err)
	}
	return state
}

// TestReapCancelsWorkOfStoppedRecipe covers the reported failure: archiving the automation stopped
// future ticks, but the request it had queued kept waiting and ran later as if it had fired again.
func TestReapCancelsWorkOfStoppedRecipe(t *testing.T) {
	f := newAutomationFixture(t, "run_automation_stopped", 12*time.Hour)
	for _, status := range []string{"cancelled", "failed"} {
		stopped := f.queuedAutomationWork(status, time.Now())
		if _, err := f.runs.ReapWorkspace(f.ctx, f.workspace); err != nil {
			t.Fatalf("reap: %v", err)
		}
		if got := f.workItemState(stopped); got != "cancelled" {
			t.Fatalf("work of a %s recipe run = %q, want cancelled", status, got)
		}
	}
}

// TestReapKeepsWorkOfLiveRecipe is the control: a queued request whose recipe is still running must
// keep its place in the queue.
func TestReapKeepsWorkOfLiveRecipe(t *testing.T) {
	f := newAutomationFixture(t, "run_automation_live", 12*time.Hour)
	live := f.queuedAutomationWork("running", time.Now())
	if _, err := f.runs.ReapWorkspace(f.ctx, f.workspace); err != nil {
		t.Fatalf("reap: %v", err)
	}
	if got := f.workItemState(live); got != "pending" {
		t.Fatalf("work of a running recipe = %q, want pending", got)
	}
}

// TestReapExpiresStaleAutomationWork: a request that waited past the window is dropped instead of
// being executed hours later, and the cutoff respects the configured window exactly.
func TestReapExpiresStaleAutomationWork(t *testing.T) {
	f := newAutomationFixture(t, "run_automation_expiry", 12*time.Hour)
	stale := f.queuedAutomationWork("running", time.Now().Add(-13*time.Hour))
	fresh := f.queuedAutomationWork("running", time.Now().Add(-time.Hour))
	if _, err := f.runs.ReapWorkspace(f.ctx, f.workspace); err != nil {
		t.Fatalf("reap: %v", err)
	}
	if got := f.workItemState(stale); got != "cancelled" {
		t.Fatalf("13h-old automation work = %q, want cancelled", got)
	}
	if got := f.workItemState(fresh); got != "pending" {
		t.Fatalf("1h-old automation work = %q, want pending", got)
	}
}

// TestReapKeepsOldAutomationWorkWhenExpiryDisabled: zero means no expiry, so a deployment that wants
// long-lived automation queues keeps them.
func TestReapKeepsOldAutomationWorkWhenExpiryDisabled(t *testing.T) {
	f := newAutomationFixture(t, "run_automation_no_expiry", 0)
	old := f.queuedAutomationWork("running", time.Now().Add(-30*24*time.Hour))
	if _, err := f.runs.ReapWorkspace(f.ctx, f.workspace); err != nil {
		t.Fatalf("reap: %v", err)
	}
	if got := f.workItemState(old); got != "pending" {
		t.Fatalf("automation work with expiry disabled = %q, want pending", got)
	}
}

// TestReapLoopSweepsWorkspacesWithOnlyAutomationWork: the periodic sweep has to consider workspaces
// whose only leftovers are automation requests, because no run is in flight to reveal them.
func TestReapLoopSweepsWorkspacesWithOnlyAutomationWork(t *testing.T) {
	f := newAutomationFixture(t, "run_automation_sweep", 12*time.Hour)
	stale := f.queuedAutomationWork("running", time.Now().Add(-13*time.Hour))
	f.runs.reapAllWorkspaces(f.ctx)
	if got := f.workItemState(stale); got != "cancelled" {
		t.Fatalf("stale automation work after the scheduled sweep = %q, want cancelled", got)
	}
}

// TestClaimNeverLeasesWorkOfStoppedRecipe proves the ordering that matters on a machine coming back:
// the claim transaction reaps the stopped recipe's work before it looks for something to run.
func TestClaimNeverLeasesWorkOfStoppedRecipe(t *testing.T) {
	f := newAutomationFixture(t, "run_automation_claim", 12*time.Hour)
	stopped := f.queuedAutomationWork("cancelled", time.Now())
	var machineID string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO machines
		(workspace_id, name, os, arch, daemon_state, capacity, owner_user_id)
		VALUES ($1,'machine','darwin','arm64','online',4,$2) RETURNING id::text`,
		f.workspace, f.userID).Scan(&machineID); err != nil {
		t.Fatal(err)
	}
	credential := machine.Credential{MachineID: machineID, WorkspaceID: f.workspace, Capacity: 4, DaemonVersion: "0.1.0",
		OS: "darwin", Arch: "arm64"}
	response, err := f.runs.Claim(f.ctx, credential, v1.RunClaimRequest{DaemonInstance: "test-daemon", Capacity: 4})
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if response.Lease != nil {
		t.Fatalf("claimed %s, want no work: its recipe run was cancelled", response.Lease.RunID)
	}
	if got := f.workItemState(stopped); got != "cancelled" {
		t.Fatalf("work = %q after claim, want cancelled", got)
	}
}
