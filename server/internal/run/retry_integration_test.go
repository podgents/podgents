package run

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

type retryFixtureUsage struct{}

func (retryFixtureUsage) CheckUsageWith(context.Context, sqlkit.Querier, string, string, string, bool) (authz.Decision, error) {
	return authz.Decision{Allowed: true}, nil
}

type retryFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	pub       *events.Publisher
	runs      *Service
	userID    string
	workspace string
	agentID   string
	topicID   string
	roundID   string
	machineID string
}

func newRetryFixture(t *testing.T, name string) *retryFixture {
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
	f := &retryFixture{t: t, ctx: ctx, pool: pool, userID: uuid.NewString(), workspace: uuid.NewString()}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1,$2,'Retry')`,
		f.userID, "retry-"+f.userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1,'Retry')`, f.workspace); err != nil {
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
	if err := pool.QueryRow(ctx, `INSERT INTO machines (workspace_id, name, os, arch, daemon_state)
		VALUES ($1,'machine','darwin','arm64','offline') RETURNING id::text`, f.workspace).Scan(&f.machineID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO topics
		(workspace_id, title, visibility, mode, owner_kind, owner_id, created_by,
		 creator_kind, creator_id, started_at)
		VALUES ($1,'Topic','public','free','user',$2,$2,'user',$2,now()) RETURNING id::text`,
		f.workspace, f.userID).Scan(&f.topicID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, watermark)
		VALUES ($1,$2,'open','free',1) RETURNING id::text`, f.workspace, f.topicID).Scan(&f.roundID); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	f.pub = &events.Publisher{Journal: db, Hub: events.NewHub(), SyncObservers: true}
	topics := topic.New(pool, retryFixtureUsage{}, f.pub, topic.Options{Logger: logger})
	f.pub.Observers = append(f.pub.Observers, topic.NewRunNoticeObserver(topics, logger))
	f.runs = New(pool, topics, nil, f.pub, Options{
		Logger:           logger,
		HeartbeatTimeout: 45 * time.Second,
		ReconcileTimeout: time.Hour,
		Now:              time.Now,
	})
	return f
}

// finishedRun creates the work item and the run of one settled execution.
func (f *retryFixture) finishedRun(state string) (runID, workID string) {
	f.t.Helper()
	var workErr error
	workErr = f.pool.QueryRow(f.ctx, `
		INSERT INTO topic_work_items
			(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
			 input_watermark, origin_user_id, state, outcome, completed_at)
		VALUES ($1,$2,$3,$4,$5,'{mention}',1,$6,$7,$8,now())
		RETURNING id::text`,
		f.workspace, f.topicID, f.roundID, f.agentID, "message:"+uuid.NewString(),
		f.userID, workState(state), workOutcome(state)).Scan(&workID)
	if workErr != nil {
		f.t.Fatal(workErr)
	}
	if err := f.pool.QueryRow(f.ctx, `
		INSERT INTO runs
			(workspace_id, topic_id, round_id, agent_id, machine_id, work_item_id, correlation_id,
			 trigger, input_watermark, origin_user_id, config_version, state, failure_stage,
			 failure_reason, retryable, continue_key)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'free',1,$8,1,$9,'tool','tool_timeout',true,'retry_run')
		RETURNING id::text`,
		f.workspace, f.topicID, f.roundID, f.agentID, f.machineID, workID,
		uuid.NewString(), f.userID, state).Scan(&runID); err != nil {
		f.t.Fatal(err)
	}
	return runID, workID
}

// workState/workOutcome pair the run state with the work item the run left behind.
func workState(runState string) string {
	if runState == string(v1.RunFailed) || runState == string(v1.RunUnknown) {
		return "completed"
	}
	return "claimed"
}

func workOutcome(runState string) string {
	if runState == string(v1.RunFailed) || runState == string(v1.RunUnknown) {
		return "failed"
	}
	return ""
}

func (f *retryFixture) runState(runID string) (state, failureStage, failureReason string, retryable bool) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, `
		SELECT state, failure_stage, failure_reason, retryable FROM runs
		WHERE workspace_id = $1 AND id = $2`, f.workspace, runID).
		Scan(&state, &failureStage, &failureReason, &retryable); err != nil {
		f.t.Fatal(err)
	}
	return
}

func (f *retryFixture) workItemState(workID string) string {
	f.t.Helper()
	var state string
	if err := f.pool.QueryRow(f.ctx, `SELECT state FROM topic_work_items
		WHERE workspace_id = $1 AND id = $2`, f.workspace, workID).Scan(&state); err != nil {
		f.t.Fatal(err)
	}
	return state
}

func TestRetryQueuesSameLogicalWork(t *testing.T) {
	f := newRetryFixture(t, "run_retry")
	runID, workID := f.finishedRun(string(v1.RunFailed))

	retried, err := f.runs.Retry(f.ctx, f.workspace, runID, f.userID)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if retried.ID != runID || retried.State != string(v1.RunQueued) {
		t.Fatalf("retried run = %s/%s, want same run queued", retried.ID, retried.State)
	}
	state, stage, reason, retryable := f.runState(runID)
	if state != string(v1.RunQueued) || stage != "" || reason != "" || retryable {
		t.Fatalf("stored run = %s stage=%q reason=%q retryable=%v, want clean queued", state, stage, reason, retryable)
	}
	if got := f.workItemState(workID); got != "claimed" {
		t.Fatalf("work item = %q, want claimed", got)
	}
	var runCount int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM runs
		WHERE workspace_id = $1 AND work_item_id = $2`, f.workspace, workID).Scan(&runCount); err != nil {
		t.Fatal(err)
	}
	if runCount != 1 {
		t.Fatalf("runs for the work item = %d, want 1 (retry does not create logical work)", runCount)
	}
	var queuedEvents int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM event_journal
		WHERE workspace_id = $1 AND type = 'run.queued' AND subject->>'run_id' = $2`,
		f.workspace, runID).Scan(&queuedEvents); err != nil {
		t.Fatal(err)
	}
	if queuedEvents != 1 {
		t.Fatalf("run.queued events = %d, want 1", queuedEvents)
	}

	// A second click while the run is already queued returns the snapshot without starting over.
	if again, err := f.runs.Retry(f.ctx, f.workspace, runID, f.userID); err != nil {
		t.Fatalf("repeat retry: %v", err)
	} else if again.State != string(v1.RunQueued) {
		t.Fatalf("repeat retry state = %s", again.State)
	}
}

func TestRetryRefusesCancelledRun(t *testing.T) {
	f := newRetryFixture(t, "run_retry_cancelled")
	runID, _ := f.finishedRun(string(v1.RunCancelled))

	_, err := f.runs.Retry(f.ctx, f.workspace, runID, f.userID)
	assertReason(t, err, "run_not_retryable")
}

func TestRetryRefusesDisabledAgent(t *testing.T) {
	f := newRetryFixture(t, "run_retry_disabled")
	runID, _ := f.finishedRun(string(v1.RunFailed))
	if _, err := f.pool.Exec(f.ctx, `UPDATE agents SET enabled = false WHERE id = $1`, f.agentID); err != nil {
		t.Fatal(err)
	}

	_, err := f.runs.Retry(f.ctx, f.workspace, runID, f.userID)
	assertReason(t, err, "agent_disabled")
}

func TestRunFailureNoticeCarriesRetryEntry(t *testing.T) {
	f := newRetryFixture(t, "run_notice")
	runID, _ := f.finishedRun(string(v1.RunUnknown))

	if _, err := f.pub.Append(f.ctx, v1.EventEnvelope{
		WorkspaceID: f.workspace, Type: v1.EventRunResultUnknown, SchemaVersion: v1.SchemaVersion,
		EventID: uuid.NewString(), OccurredAt: time.Now().UTC(),
		Source: v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject: v1.Subject{TopicID: f.topicID, RoundID: f.roundID, RunID: runID, AgentID: f.agentID,
			AttemptID: uuid.NewString()},
		Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: "corr"},
		Payload: mustPayload(v1.RunResultUnknownPayload{
			VerifyKey: "run.verify_external_state",
		}),
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}

	var body, meta, authorKind, authorID string
	if err := f.pool.QueryRow(f.ctx, `
		SELECT body, meta::text, author_kind, author_id::text FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND dedupe_key LIKE $3`,
		f.workspace, f.topicID, "run:"+runID+":failure:%").Scan(&body, &meta, &authorKind, &authorID); err != nil {
		t.Fatalf("notice message: %v", err)
	}
	if authorKind != "agent" || authorID != f.agentID {
		t.Fatalf("notice author = %s/%s, want the failed Agent", authorKind, authorID)
	}
	if body == "" || !strings.Contains(meta, `"type": "run_failed"`) || !strings.Contains(meta, `"can_retry": true`) ||
		!strings.Contains(meta, `"failure_reason": "tool_timeout"`) {
		t.Fatalf("notice body=%q meta=%s", body, meta)
	}

	// A duplicate terminal event for the same failure does not write a second note.
	if _, err := f.pub.Append(f.ctx, v1.EventEnvelope{
		WorkspaceID: f.workspace, Type: v1.EventRunResultUnknown, SchemaVersion: v1.SchemaVersion,
		EventID: uuid.NewString(), OccurredAt: time.Now().UTC(),
		Source: v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject: v1.Subject{TopicID: f.topicID, RoundID: f.roundID, RunID: runID, AgentID: f.agentID,
			AttemptID: uuid.NewString()},
		Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: "corr"},
		Payload:   mustPayload(v1.RunResultUnknownPayload{VerifyKey: "run.verify_external_state"}),
	}); err != nil {
		t.Fatalf("publish repeat: %v", err)
	}
	if notes := f.noticeCount(runID); notes != 1 {
		t.Fatalf("notes = %d, want 1", notes)
	}

	// A retry that fails again is a new failure and gets its own note, so the user sees it.
	if _, err := f.runs.Retry(f.ctx, f.workspace, runID, f.userID); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE runs SET state = 'failed', failure_stage = 'tool',
		failure_reason = 'tool_exited', updated_at = now() + interval '1 second' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.topics.PostRunFailureNoticeByRunID(f.ctx, f.workspace, runID); err != nil {
		t.Fatalf("notice after retry: %v", err)
	}
	if notes := f.noticeCount(runID); notes != 2 {
		t.Fatalf("notes after second failure = %d, want 2", notes)
	}
}

// noticeCount counts the failure notes of one run in its topic.
func (f *retryFixture) noticeCount(runID string) int {
	f.t.Helper()
	var notes int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND dedupe_key LIKE $3`,
		f.workspace, f.topicID, "run:"+runID+":failure:%").Scan(&notes); err != nil {
		f.t.Fatal(err)
	}
	return notes
}

func TestReapClosesRunOnOfflineMachine(t *testing.T) {
	f := newRetryFixture(t, "run_offline")
	runID, _ := f.finishedRun(string(v1.RunWaiting))
	if _, err := f.pool.Exec(f.ctx, `UPDATE runs SET state = 'waiting', waiting_reason = 'reconciling',
		updated_at = now() - interval '10 minutes' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO run_attempts
		(run_id, workspace_id, attempt_no, state, daemon_instance, machine_id, tool, config_version,
		 lease_expires_at, started_at)
		VALUES ($1,$2,1,'running','daemon-1',$3,'pi',1,now() - interval '9 minutes',
		 now() - interval '10 minutes')`, runID, f.workspace, f.machineID); err != nil {
		t.Fatal(err)
	}

	if _, err := f.runs.ReapWorkspace(f.ctx, f.workspace); err != nil {
		t.Fatalf("reap: %v", err)
	}
	state, stage, reason, retryable := f.runState(runID)
	if state != string(v1.RunUnknown) || stage != "reconcile" || reason != "machine_offline" || !retryable {
		t.Fatalf("run = %s stage=%q reason=%q retryable=%v, want unknown/machine_offline", state, stage, reason, retryable)
	}
}

func assertReason(t *testing.T, err error, reason string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected conflict %q, got nil", reason)
	}
	apiErr, ok := err.(v1.APIError)
	if !ok {
		t.Fatalf("error type %T, want APIError", err)
	}
	if apiErr.Code != v1.ErrConflict {
		t.Fatalf("code = %s, want conflict", apiErr.Code)
	}
	if got, _ := apiErr.Details["reason"].(string); got != reason {
		t.Fatalf("reason = %q, want %q", got, reason)
	}
}
