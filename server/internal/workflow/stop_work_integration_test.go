package workflow

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

// stopFixture is a workspace with one recipe, the topic that recipe already opened, and the pending
// work its first message queued. Stopping the recipe must take that queued work with it, otherwise
// the request starts later and looks like the automation fired again after being stopped.
type stopFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	service   *Service
	workspace string
	userID    string
	agentID   string
	workflow  string
	work      string
}

func newStopFixture(t *testing.T, name string) *stopFixture {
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
	f := &stopFixture{t: t, ctx: ctx, pool: pool, workspace: uuid.NewString(), userID: uuid.NewString()}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1,$2,'Stop')`,
		f.userID, "stop-"+f.userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1,'Stop')`, f.workspace); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role)
		VALUES ($1,$2,'superadmin')`, f.workspace, f.userID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'Pi','public','pi',$2) RETURNING id::text`, f.workspace, f.userID).Scan(&f.agentID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,'桌面端出包部署','[]'::jsonb,$2) RETURNING id::text`,
		f.workspace, f.userID).Scan(&f.workflow); err != nil {
		t.Fatal(err)
	}
	f.service = New(pool, topic.New(pool, nil, nil, topic.Options{}), nil, Options{})
	f.work = f.queuedWork(f.workflow)
	return f
}

// queuedWork opens the recipe's topic with the automation message and the work item it triggers.
func (f *stopFixture) queuedWork(workflowID string) string {
	f.t.Helper()
	var topicID, roundID, runID, messageID, workID string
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
		VALUES ($1,$2,'running','schedule',$3,$4,1,'{}'::jsonb) RETURNING id::text`,
		f.workspace, workflowID, f.userID, topicID).Scan(&runID); err != nil {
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
		 trigger_message_id, input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,'{automation}',$6,1,$7,'pending') RETURNING id::text`,
		f.workspace, topicID, roundID, f.agentID, "message:"+messageID, messageID, f.userID).Scan(&workID); err != nil {
		f.t.Fatal(err)
	}
	return workID
}

func (f *stopFixture) workState(workID string) string {
	f.t.Helper()
	var state string
	if err := f.pool.QueryRow(f.ctx, `SELECT state FROM topic_work_items WHERE workspace_id = $1 AND id = $2`,
		f.workspace, workID).Scan(&state); err != nil {
		f.t.Fatal(err)
	}
	return state
}

// TestArchiveCancelsQueuedWork: archiving stops the schedule and the request it already queued.
func TestArchiveCancelsQueuedWork(t *testing.T) {
	f := newStopFixture(t, "workflow_archive_work")
	if _, err := f.service.SetArchived(f.ctx, f.workspace, f.workflow, f.userID, true); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if got := f.workState(f.work); got != "cancelled" {
		t.Fatalf("queued work after archive = %q, want cancelled", got)
	}
	// Restoring the recipe must not resurrect the request that was already dropped.
	if _, err := f.service.SetArchived(f.ctx, f.workspace, f.workflow, f.userID, false); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := f.workState(f.work); got != "cancelled" {
		t.Fatalf("queued work after restore = %q, want cancelled", got)
	}
}

// TestDeleteCancelsQueuedWork: deleting has to settle what the recipe queued, not only its runs.
func TestDeleteCancelsQueuedWork(t *testing.T) {
	f := newStopFixture(t, "workflow_delete_work")
	if err := f.service.Delete(f.ctx, f.workspace, f.workflow, f.userID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := f.workState(f.work); got != "cancelled" {
		t.Fatalf("queued work after delete = %q, want cancelled", got)
	}
	// The run is cancelled too, so nothing is left for the dispatcher to pick up.
	var status string
	if err := f.pool.QueryRow(f.ctx, `SELECT status FROM workflow_runs WHERE workspace_id = $1 AND workflow_id = $2`,
		f.workspace, f.workflow).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Fatalf("workflow run after delete = %q, want cancelled", status)
	}
}

// TestArchiveKeepsOtherRecipesWork: stopping one recipe must not touch another recipe's queue.
func TestArchiveKeepsOtherRecipesWork(t *testing.T) {
	f := newStopFixture(t, "workflow_archive_scope")
	var otherRecipe string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO workflows (workspace_id, name, steps, created_by)
		VALUES ($1,'另一个自动化','[]'::jsonb,$2) RETURNING id::text`,
		f.workspace, f.userID).Scan(&otherRecipe); err != nil {
		t.Fatal(err)
	}
	other := f.queuedWork(otherRecipe)
	if _, err := f.service.SetArchived(f.ctx, f.workspace, f.workflow, f.userID, true); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if got := f.workState(f.work); got != "cancelled" {
		t.Fatalf("archived recipe work = %q, want cancelled", got)
	}
	if got := f.workState(other); got != "pending" {
		t.Fatalf("other recipe work = %q, want pending", got)
	}
}
