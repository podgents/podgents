package workflow

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/store"
)

// Pause after the batch precheck, before the scheduler inserts the contested run.
type scheduleRaceGate struct {
	BotHook
	pid    uint32
	ready  chan struct{}
	resume chan struct{}
}

func (g *scheduleRaceGate) BeforeScheduledRoutine(ctx context.Context, tx pgx.Tx, _, _, _, userID, _ string, _ time.Time) (string, bool, *time.Time, func(), error) {
	g.pid = tx.Conn().PgConn().PID()
	close(g.ready)
	select {
	case <-g.resume:
		return userID, true, nil, nil, nil
	case <-ctx.Done():
		return "", false, nil, nil, ctx.Err()
	}
}

func (f *resumeFixture) dueRecipe(name string, offset int, agentID string) string {
	f.t.Helper()
	id := f.createWorkflow(name, []Step{})
	f.exec(`UPDATE workflows SET enabled = true, next_run_at = now() - $2 * interval '1 minute',
		trigger = '{"kind":"schedule","mode":"interval","interval_minutes":30,"timezone":"UTC"}',
		bot_agent_id = nullif($3, '')::uuid WHERE id = $1`, id, offset, agentID)
	return id
}

func (f *resumeFixture) pauseScan(ctx context.Context) (*Service, *scheduleRaceGate, <-chan error) {
	f.t.Helper()
	svc := New(f.pool, f.topics, nil, Options{})
	// Keep all runs queued so the test observes only the two writers.
	svc.Shutdown(f.ctx)
	gate := &scheduleRaceGate{ready: make(chan struct{}), resume: make(chan struct{})}
	svc.SetBotHook(gate)
	scan := make(chan error, 1)
	go func() { scan <- svc.scanDue(ctx) }()
	select {
	case <-gate.ready:
	case err := <-scan:
		f.t.Fatalf("scanner never reached gate: %v", err)
	case <-ctx.Done():
		f.t.Fatal(ctx.Err())
	}
	return svc, gate, scan
}

func TestScheduleManualConflictKeepsBatch(t *testing.T) {
	f := newResumeFixture(t, "schedule_manual_race")
	first := f.dueRecipe("first", 3, "")
	contested := f.dueRecipe("contested", 2, f.agentID)
	last := f.dueRecipe("last", 1, "")
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc, gate, scan := f.pauseScan(ctx)
	manual := make(chan error, 1)
	go func() {
		_, err := svc.RunNow(ctx, f.workspace, contested, f.userID)
		manual <- err
	}()
	// RunNow updates last_run_at after its insert commits, so it cannot
	// return until the scanner releases the workflow row.
	for {
		var inserted bool
		if err := f.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM workflow_runs
			WHERE workflow_id = $1 AND trigger = 'manual')`, contested).Scan(&inserted); err != nil {
			t.Fatal(err)
		}
		if inserted {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(gate.resume)
	if err := <-scan; err != nil {
		t.Fatalf("batch failed: %v", err)
	}
	if err := <-manual; err != nil {
		t.Fatalf("manual run: %v", err)
	}
	for id, want := range map[string]string{first: "schedule", contested: "manual", last: "schedule"} {
		var got string
		f.scan(&got, `SELECT string_agg(r.trigger, ',') FROM workflows w JOIN workflow_runs r ON r.workflow_id = w.id
			WHERE w.id = $1 AND w.next_run_at > now() AND w.last_run_at IS NOT NULL`, id)
		if got != want {
			t.Errorf("workflow %s: got %s, want only %s", id, got, want)
		}
	}
}

func TestScheduleHandoffConflictKeepsBatch(t *testing.T) {
	f := newResumeFixture(t, "schedule_handoff_race")
	other := f.dueRecipe("other", 2, "")
	contested := f.dueRecipe("contested", 1, f.agentID)
	var topicID, decisionID string
	f.scan(&topicID, `INSERT INTO topics (workspace_id, title, visibility, mode, owner_kind, owner_id, created_by, creator_kind, creator_id)
		VALUES ($1,'Routing','public','directed','user',$2,$2,'user',$2) RETURNING id::text`, f.workspace, f.userID)
	f.scan(&decisionID, `INSERT INTO topic_routing_decisions
		(workspace_id, topic_id, from_agent_id, rule_id, action, decided_by, dedupe_key, created_by, automation_id)
		VALUES ($1,$2,$3,'rule','automation','rule','handoff',$4,$5) RETURNING id::text`,
		f.workspace, topicID, f.agentID, f.userID, contested)
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	svc, gate, scan := f.pauseScan(ctx)
	handoff := make(chan error, 1)
	go func() {
		_, err := svc.StartAutomation(ctx, f.workspace, topicID, contested, decisionID)
		handoff <- err
	}()
	// Wait for an actual lock wait. Taking the unique index first would now
	// deadlock the two transactions when the scanner resumes.
	for {
		var waiting bool
		if err := f.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE datname = current_database() AND $1 = ANY(pg_blocking_pids(pid)))`, gate.pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(gate.resume)
	if err := <-scan; err != nil {
		t.Fatalf("batch failed: %v", err)
	}
	var apiErr v1.APIError
	if err := <-handoff; !errors.As(err, &apiErr) || apiErr.Code != v1.ErrConflict || apiErr.Details["reason"] != "workflow_run_active" {
		t.Fatalf("expected active-run conflict, got %v", err)
	}
	var scheduled int
	if err := f.pool.QueryRow(ctx, `SELECT count(DISTINCT workflow_id) FROM workflow_runs
		WHERE workflow_id IN ($1,$2) AND trigger = 'schedule'`, contested, other).Scan(&scheduled); err != nil || scheduled != 2 {
		t.Fatalf("scheduled workflows = %d, err = %v", scheduled, err)
	}
}

type recordingGate struct {
	BotHook
	ids []string
}

func (g *recordingGate) BeforeScheduledRoutine(_ context.Context, _ pgx.Tx, _, id, _, _, _ string, _ time.Time) (string, bool, *time.Time, func(), error) {
	g.ids = append(g.ids, id)
	return "", false, nil, nil, nil
}

func TestScheduleOrdersBotLocksWithinDueBatch(t *testing.T) {
	f := newResumeFixture(t, "schedule_bot_order")
	var second string
	f.scan(&second, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
		VALUES ($1,'Second','private','pi',$2) RETURNING id::text`, f.workspace, f.userID)
	a, b := min(f.agentID, second), max(f.agentID, second)
	b1 := f.dueRecipe("b1", 6, b)
	a1 := f.dueRecipe("a1", 5, a)
	b2 := f.dueRecipe("b2", 4, b)
	a2 := f.dueRecipe("a2", 3, a)
	b3 := f.dueRecipe("b3", 2, b)
	f.dueRecipe("next batch", 1, a)
	gate := &recordingGate{}
	svc := New(f.pool, f.topics, nil, Options{})
	svc.SetBotHook(gate)
	if err := svc.scanDue(f.ctx); err != nil {
		t.Fatal(err)
	}
	if want := []string{a1, a2, b1, b2, b3}; !slices.Equal(gate.ids, want) {
		t.Fatalf("gate order = %v, want %v", gate.ids, want)
	}
}

func TestScheduleBotGateSingleConnection(t *testing.T) {
	f := newResumeFixture(t, "schedule_bot_pool")
	id := f.dueRecipe("routine", 1, f.agentID)
	f.exec(`INSERT INTO agent_bots (workspace_id, agent_id, enabled, delegated_by, quiet_hours)
		VALUES ($1,$2,true,$3,'{"enabled":true,"start":"01:00","end":"04:00","timezone":"UTC"}')`, f.workspace, f.agentID, f.userID)
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	cfg := f.pool.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	journal := store.New(pool)
	pub := &events.Publisher{Journal: journal, Hub: events.NewHub()}
	svc := New(pool, f.topics, nil, Options{Now: func() time.Time {
		return time.Now().UTC().AddDate(0, 0, 1).Truncate(24 * time.Hour).Add(2 * time.Hour)
	}})
	svc.SetBotHook(bot.New(pool, nil, nil, pub, nil, bot.Options{}))
	if err := svc.scanDue(ctx); err != nil {
		t.Fatal(err)
	}
	var status string
	f.scan(&status, `SELECT status FROM agent_bot_wakeups WHERE source_id = $1`, id)
	if status != "skipped_quiet_hours" {
		t.Fatalf("wakeup status = %s", status)
	}
	if n, err := journal.LatestSequence(ctx, f.workspace); err != nil || n != 1 {
		t.Fatalf("post-commit wakeup sequence = %d, err = %v", n, err)
	}
}
