package topic

import (
	"context"
	"encoding/json"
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
)

type allowAllUsage struct{}

func (allowAllUsage) CheckUsageWith(context.Context, sqlkit.Querier, string, string, string, bool) (authz.Decision, error) {
	return authz.Decision{Allowed: true}, nil
}

type collabFixture struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	svc       *Service
	userID    string
	workspace string
	agentA    string
	agentB    string
}

func newCollabFixture(t *testing.T, name string) *collabFixture {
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
	userID, workspaceID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1,$2,'Collab')`,
		userID, "collab-"+userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1,'Collab')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role)
		VALUES ($1,$2,'superadmin')`, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	insertAgent := func(name string) string {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO agents (workspace_id, name, visibility, tool, created_by)
			VALUES ($1,$2,'public','pi',$3) RETURNING id::text`, workspaceID, name, userID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO agent_permission_grants
			(workspace_id, agent_id, user_id, permission_points)
			VALUES ($1,$2,$3,ARRAY['collab.subtopic.create','collab.topic.message','collab.topic.manage'])`,
			workspaceID, id, userID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pub := &events.Publisher{Journal: db, Hub: events.NewHub(), SyncObservers: true}
	svc := New(pool, allowAllUsage{}, pub, Options{Logger: logger})
	pub.Observers = append(pub.Observers, NewSubtopicNotifier(svc, logger))
	return &collabFixture{
		t: t, ctx: ctx, pool: pool, svc: svc, userID: userID, workspace: workspaceID,
		agentA: insertAgent("A"), agentB: insertAgent("B"),
	}
}

func (f *collabFixture) parent(t *testing.T, visibility string) Topic {
	t.Helper()
	item, err := f.svc.CreateWithActor(f.ctx, f.workspace, UserActor(f.userID), CreateInput{
		Title: "Parent", Visibility: visibility, Mode: "directed",
		Participants: []ParticipantInput{{Kind: "agent", ID: f.agentA}, {Kind: "agent", ID: f.agentB}},
		FirstMessage: MessageInput{BodyFormat: "markdown", Body: "parent task"},
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if item.StartedAt == nil {
		t.Fatal("root topic must be started")
	}
	return item
}

func (f *collabFixture) subtopic(t *testing.T, parentID string, actor Actor, mode, first string) Topic {
	t.Helper()
	item, err := f.svc.CreateSubtopic(f.ctx, f.workspace, parentID, actor, SubtopicInput{
		Owner: ParticipantInput{Kind: "agent", ID: f.agentA},
		Participants: []ParticipantInput{
			{Kind: "agent", ID: f.agentA}, {Kind: "agent", ID: f.agentB}, {Kind: "user", ID: f.userID},
		},
		Mode: mode, Background: "background",
		FirstMessage: MessageInput{BodyFormat: "markdown", Body: first},
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("create subtopic: %v", err)
	}
	return item
}

func (f *collabFixture) work(t *testing.T, topicID string) []WorkItem {
	t.Helper()
	items, err := f.svc.ListWork(f.ctx, f.workspace, topicID, f.userID)
	if err != nil {
		t.Fatalf("list work: %v", err)
	}
	return items
}

func (f *collabFixture) notices(t *testing.T, parentID string) []Message {
	t.Helper()
	list, err := f.svc.ListMessages(f.ctx, f.workspace, parentID, f.userID, 0, 200)
	if err != nil {
		t.Fatalf("list parent messages: %v", err)
	}
	out := make([]Message, 0)
	for _, message := range list.Items {
		if message.Meta == nil || message.Meta["type"] != "subtopic_event" {
			continue
		}
		out = append(out, message)
	}
	return out
}

func noticeMeta(t *testing.T, message Message) map[string]any {
	t.Helper()
	raw, err := json.Marshal(message.Meta)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

// TestSubtopicCollaborationFlow covers the default dormant state, explicit start, settled
// notice, terminal notice and agent-creator wake-up.
func TestSubtopicCollaborationFlow(t *testing.T) {
	f := newCollabFixture(t, "subtopic_collab_flow")
	parent := f.parent(t, "private")

	child := f.subtopic(t, parent.ID, UserActor(f.userID), "free", "child task")
	if child.StartedAt != nil {
		t.Fatal("subtopic must start dormant")
	}
	if child.Round != nil {
		t.Fatal("a draft subtopic must not open a round")
	}
	if child.Creator.Kind != "user" || child.Creator.ID != f.userID {
		t.Fatalf("creator = %+v", child.Creator)
	}
	if items := f.work(t, child.ID); len(items) != 0 {
		t.Fatalf("draft work items = %d, want 0", len(items))
	}
	messages, err := f.svc.ListMessages(f.ctx, f.workspace, child.ID, f.userID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages.Items) != 1 || messages.Items[0].RoundID != "" {
		t.Fatalf("draft messages = %+v", messages.Items)
	}

	started, err := f.svc.Start(f.ctx, f.workspace, child.ID, UserActor(f.userID), RequestMeta{})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.StartedAt == nil || started.Round == nil || started.Round.State != "open" {
		t.Fatalf("started topic = %+v", started)
	}
	items := f.work(t, child.ID)
	if len(items) != 2 {
		t.Fatalf("start work items = %d, want 2", len(items))
	}
	for _, item := range items {
		if item.SourceEventKey != "start:"+child.ID || len(item.Triggers) != 1 || item.Triggers[0] != TriggerFree {
			t.Fatalf("start work item = %+v", item)
		}
	}

	again, err := f.svc.Start(f.ctx, f.workspace, child.ID, UserActor(f.userID), RequestMeta{})
	if err != nil {
		t.Fatalf("start again: %v", err)
	}
	if again.Round == nil || again.Round.ID != started.Round.ID || len(f.work(t, child.ID)) != 2 {
		t.Fatal("repeated start must be idempotent")
	}

	for _, agentID := range []string{f.agentA, f.agentB} {
		work, ok, err := f.svc.ClaimNextWork(f.ctx, f.workspace, child.ID, agentID)
		if err != nil || !ok {
			t.Fatalf("claim %s: ok=%v err=%v", agentID, ok, err)
		}
		if _, err := f.svc.RecordNoReply(f.ctx, f.workspace, NoReplyInput{
			TopicID: child.ID, AgentID: agentID, WorkID: work.ID,
		}, RequestMeta{}); err != nil {
			t.Fatalf("complete %s: %v", agentID, err)
		}
	}
	notices := f.notices(t, parent.ID)
	if len(notices) != 1 {
		t.Fatalf("idle notices = %d, want 1", len(notices))
	}
	idle := noticeMeta(t, notices[0])
	if idle["reason"] != SubtopicNoticeIdle || idle["child_status"] != "todo" {
		t.Fatalf("idle notice = %v", idle)
	}
	if _, leaked := idle["public_title"]; leaked {
		t.Fatal("private subtopic title must not reach the parent")
	}
	if len(notices[0].Mentions) != 1 || notices[0].Mentions[0] != f.userID {
		t.Fatalf("idle mentions = %v", notices[0].Mentions)
	}
	if !strings.Contains(notices[0].Body, "本轮已结束") || strings.Contains(notices[0].Body, child.Title) {
		t.Fatalf("idle body = %q", notices[0].Body)
	}

	done := "done"
	if _, err := f.svc.Update(f.ctx, f.workspace, child.ID, UserActor(f.userID),
		UpdateInput{Status: &done}, RequestMeta{}); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	notices = f.notices(t, parent.ID)
	if len(notices) != 2 {
		t.Fatalf("terminal notices = %d, want 2", len(notices))
	}
	terminal := noticeMeta(t, notices[1])
	if terminal["reason"] != "done" || terminal["child_status"] != "done" {
		t.Fatalf("terminal notice = %v", terminal)
	}
	// Re-setting the same status changes the version but is not a new terminal transition.
	if _, err := f.svc.Update(f.ctx, f.workspace, child.ID, UserActor(f.userID),
		UpdateInput{Status: &done}, RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if got := len(f.notices(t, parent.ID)); got != 2 {
		t.Fatalf("repeated status produced %d notices, want 2", got)
	}

	agentChild := f.subtopic(t, parent.ID, AgentActor(f.agentA, f.userID), "directed", "agent-created")
	if agentChild.Creator.Kind != "agent" || agentChild.Creator.ID != f.agentA {
		t.Fatalf("agent creator = %+v", agentChild.Creator)
	}
	if _, err := f.svc.Update(f.ctx, f.workspace, agentChild.ID, UserActor(f.userID),
		UpdateInput{Status: &done}, RequestMeta{}); err != nil {
		t.Fatalf("mark agent child done: %v", err)
	}
	notices = f.notices(t, parent.ID)
	if len(notices) != 3 {
		t.Fatalf("agent creator notices = %d, want 3", len(notices))
	}
	last := notices[len(notices)-1]
	if len(last.Mentions) != 1 || last.Mentions[0] != f.agentA {
		t.Fatalf("agent creator mentions = %v", last.Mentions)
	}
	var parentWork int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'pending'`,
		f.workspace, parent.ID, f.agentA).Scan(&parentWork); err != nil {
		t.Fatal(err)
	}
	if parentWork != 1 {
		t.Fatalf("creator parent work = %d, want 1", parentWork)
	}
	if parentItem, err := f.svc.Get(f.ctx, f.workspace, parent.ID, f.userID); err != nil {
		t.Fatal(err)
	} else if parentItem.Status != "todo" {
		t.Fatalf("parent status = %s, want todo", parentItem.Status)
	}
}

// TestSubtopicErrorNoticeAndPublicTitle covers terminal run failures and the public-title rule.
func TestSubtopicErrorNoticeAndPublicTitle(t *testing.T) {
	f := newCollabFixture(t, "subtopic_collab_error")
	parent := f.parent(t, "public")
	child := f.subtopic(t, parent.ID, UserActor(f.userID), "free", "public task")
	if _, err := f.svc.Start(f.ctx, f.workspace, child.ID, UserActor(f.userID), RequestMeta{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	work, ok, err := f.svc.ClaimNextWork(f.ctx, f.workspace, child.ID, f.agentA)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	var runID string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO runs (
			workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger,
			input_watermark, origin_user_id, config_version, state, failure_stage, retryable
		) VALUES ($1,$2,$3,$4,$5,'corr','free',1,$6,1,'failed','tool',false)
		RETURNING id::text`,
		f.workspace, child.ID, work.RoundID, f.agentA, work.ID, f.userID).Scan(&runID); err != nil {
		t.Fatalf("insert failed run: %v", err)
	}
	attemptID := uuid.NewString()
	f.svc.emit(f.ctx, v1.EventEnvelope{
		WorkspaceID: f.workspace, Type: v1.EventRunFailed,
		Subject: v1.Subject{TopicID: child.ID, RunID: runID, AgentID: f.agentA, AttemptID: attemptID},
		Payload: mustPayload(v1.RunFailedPayload{AttemptID: attemptID, FailureStage: "tool", Retryable: false}),
	})
	notices := f.notices(t, parent.ID)
	if len(notices) != 1 {
		t.Fatalf("failure notices = %d, want 1", len(notices))
	}
	meta := noticeMeta(t, notices[0])
	if meta["reason"] != SubtopicNoticeFailed || meta["run_id"] != runID {
		t.Fatalf("failure notice = %v", meta)
	}
	if meta["public_title"] != child.Title {
		t.Fatalf("public title = %v, want %q", meta["public_title"], child.Title)
	}
	if !strings.Contains(notices[0].Body, child.Title) || !strings.Contains(notices[0].Body, "执行出错") {
		t.Fatalf("failure body = %q", notices[0].Body)
	}
	// A repeated event for the same run is deduplicated.
	f.svc.emit(f.ctx, v1.EventEnvelope{
		WorkspaceID: f.workspace, Type: v1.EventRunFailed,
		Subject: v1.Subject{TopicID: child.ID, RunID: runID, AgentID: f.agentA, AttemptID: attemptID},
		Payload: mustPayload(v1.RunFailedPayload{AttemptID: attemptID, FailureStage: "tool", Retryable: false}),
	})
	if got := len(f.notices(t, parent.ID)); got != 1 {
		t.Fatalf("repeated failure produced %d notices, want 1", got)
	}
}

// TestSubtopicStartTargets covers directed mentions and the agent-owner fallback at start.
func TestSubtopicStartTargets(t *testing.T) {
	f := newCollabFixture(t, "subtopic_collab_targets")
	parent := f.parent(t, "private")

	mentioned := f.subtopic(t, parent.ID, UserActor(f.userID), "directed", "child task")
	// The first message was visible before start, so add an explicit mention without triggering.
	if _, err := f.svc.PostMessage(f.ctx, f.workspace, mentioned.ID, UserActor(f.userID),
		MessageInput{BodyFormat: "markdown", Body: "@B", Mentions: []string{f.agentB}}, RequestMeta{}); err != nil {
		t.Fatalf("pre-start mention: %v", err)
	}
	if _, err := f.svc.Start(f.ctx, f.workspace, mentioned.ID, UserActor(f.userID), RequestMeta{}); err != nil {
		t.Fatalf("start mentioned: %v", err)
	}
	items := f.work(t, mentioned.ID)
	if len(items) != 1 || items[0].AgentID != f.agentB ||
		len(items[0].Triggers) != 1 || items[0].Triggers[0] != TriggerMention {
		t.Fatalf("mentioned start work = %+v", items)
	}

	fallback := f.subtopic(t, parent.ID, UserActor(f.userID), "directed", "child task")
	if _, err := f.svc.Start(f.ctx, f.workspace, fallback.ID, UserActor(f.userID), RequestMeta{}); err != nil {
		t.Fatalf("start fallback: %v", err)
	}
	items = f.work(t, fallback.ID)
	if len(items) != 1 || items[0].AgentID != f.agentA ||
		len(items[0].Triggers) != 1 || items[0].Triggers[0] != TriggerStart {
		t.Fatalf("owner fallback start work = %+v", items)
	}
}

// TestSubtopicDraftDedupeReplay verifies a pre-start message retry returns the saved message
// instead of trying to load its absent round.
func TestSubtopicDraftDedupeReplay(t *testing.T) {
	f := newCollabFixture(t, "subtopic_collab_dedupe")
	parent := f.parent(t, "private")
	child := f.subtopic(t, parent.ID, UserActor(f.userID), "free", "child task")

	first, err := f.svc.PostMessage(f.ctx, f.workspace, child.ID, UserActor(f.userID), MessageInput{
		BodyFormat: "markdown", Body: "补充背景", ClientMessageID: "draft-retry",
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("post draft: %v", err)
	}
	second, err := f.svc.PostMessage(f.ctx, f.workspace, child.ID, UserActor(f.userID), MessageInput{
		BodyFormat: "markdown", Body: "补充背景", ClientMessageID: "draft-retry",
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("replay draft: %v", err)
	}
	if second.ID != first.ID || second.RoundID != "" {
		t.Fatalf("replay = %+v, want the saved draft %s", second, first.ID)
	}
	messages, err := f.svc.ListMessages(f.ctx, f.workspace, child.ID, f.userID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages.Items) != 2 {
		t.Fatalf("draft messages = %d, want 2", len(messages.Items))
	}
}
