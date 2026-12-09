package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
	"github.com/podgents/podgents/server/internal/workflow"
)

const t07Schema = "podgents_t07_it"

type t07Env struct {
	*t02Env
	agents *agent.Service
	topics *topic.Service
}

func newT07Env(t *testing.T) *t07Env {
	t.Helper()
	return newT07EnvWithOptions(t, topic.Options{})
}

func newT07EnvWithOptions(t *testing.T, topicOptions topic.Options) *t07Env {
	t.Helper()
	dsn := pgtest.DSN(t, t07Schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+t07Schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+t07Schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+t07Schema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate test schema: %v", err)
	}

	cfg := config.Default()
	cfg.InstanceMode = config.ModeHosted
	cfg.HTTP.PublicURL = "https://podgents.test"
	cfg.Agent.ElevationTTL = 30 * time.Minute

	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	filesDir := t.TempDir()
	fileService, err := file.New(pool, filesDir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{})
	reapers.MarkPending("clusters", "applications")
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	skillService := skill.New(pool)
	agentService := agent.New(pool, secretVault, skillService,
		&events.Publisher{Journal: db, Hub: events.NewHub()},
		agent.Options{ElevationTTL: cfg.Agent.ElevationTTL, Logger: logger})
	topicOptions.Logger = logger
	topicService := topic.New(pool, agentService, &events.Publisher{Journal: db, Hub: events.NewHub()}, topicOptions)

	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Connections = connection.New(pool, secretVault)
	server.Files = fileService
	server.Fields = field.New(pool)
	server.Machines = machine.New(pool, machine.Options{})
	server.Agents = agentService
	server.Skills = skillService
	server.Topics = topicService
	server.Workflows = workflow.New(pool, topicService, nil, workflow.Options{Logger: logger})
	topicService.SetWorkflowEvents(server.Workflows)
	server.FileVisibility = topicService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	server.Mailer = &captureMailer{}
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t07Env{
		t02Env: &t02Env{t: t, server: httpServer, pool: pool, store: db,
			identity: identityService, filesDir: filesDir, logs: logBuffer},
		agents: agentService,
		topics: topicService,
	}
}

func (e *t07Env) registerUser(email, name string) (string, string) {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody(email, "correct horse battery", name))
	expectStatus(e.t, resp, http.StatusCreated, "register "+email)
	return str(resp.body, "token"), str(resp.body["user"].(map[string]any), "id")
}

func (e *t07Env) createWorkspace(token, name string) string {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": name})
	expectStatus(e.t, resp, http.StatusCreated, "create workspace")
	return str(resp.body, "id")
}

func (e *t07Env) invite(token, workspaceID, email, role, targetToken string) {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", token,
		map[string]any{"email": email, "role": role})
	expectStatus(e.t, resp, http.StatusCreated, "invite "+email)
	accepted := e.request(http.MethodPost, "/api/v1/auth/invitations/accept", targetToken,
		map[string]any{"token": str(resp.body, "token")})
	expectStatus(e.t, accepted, http.StatusCreated, "accept "+email)
}

func (e *t07Env) seedT07Machine(workspaceID string) string {
	e.t.Helper()
	yes := true
	tools := []machine.Tool{{
		Tool: "claude-code", Installed: true, Version: "2.1.0", Authenticated: &yes, VersionSupported: &yes,
		Capabilities: []machine.Capability{
			{Name: "append_input", Status: "supported"},
			{Name: "resume_session", Status: "supported"},
			{Name: "tool_events", Status: "supported"},
			{Name: "usage_report", Status: "supported"},
			{Name: "model_select", Status: "supported"},
			{Name: "mcp", Status: "supported"},
			{Name: "skills", Status: "supported"},
		},
	}}
	payload, err := json.Marshal(tools)
	if err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO machines (workspace_id, name, os, arch, daemon_version, daemon_state, last_seen_at, tools)
		VALUES ($1, 'mac-studio', 'darwin', 'arm64', '0.1.0', 'online', now(), $2)
		RETURNING id`, workspaceID, payload).Scan(&id); err != nil {
		e.t.Fatalf("seed machine: %v", err)
	}
	return id
}

func t07AgentBody(machineID, name, visibility string) map[string]any {
	return map[string]any{
		"name": name, "visibility": visibility, "machine_id": machineID, "tool": "claude-code",
		"role_prompt": "你是协作助手",
	}
}

// createAgent creates an agent and grants the given permission points to the creator's own personal authorization.
func (e *t07Env) createAgent(token, workspaceID, machineID, name, visibility string, points []string) string {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", token,
		t07AgentBody(machineID, name, visibility))
	expectStatus(e.t, resp, http.StatusCreated, "create agent "+name)
	agentID := str(resp.body, "id")
	if len(points) > 0 {
		granted := e.request(http.MethodPut,
			"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", token,
			map[string]any{"permission_points": points})
		expectStatus(e.t, granted, http.StatusOK, "grant permissions on "+name)
	}
	return agentID
}

func t07TopicBody(title, visibility, mode string, agents []string) map[string]any {
	participants := make([]map[string]any, 0, len(agents))
	for _, agentID := range agents {
		participants = append(participants, map[string]any{"kind": "agent", "id": agentID})
	}
	return map[string]any{
		"title": title, "visibility": visibility, "mode": mode, "participants": participants,
		"first_message": map[string]any{"body_format": "markdown", "body": "开始讨论"},
	}
}

func (e *t07Env) createTopic(token, workspaceID string, body map[string]any) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, body)
}

func (e *t07Env) workItems(token, workspaceID, topicID string) []map[string]any {
	e.t.Helper()
	resp := e.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/work-items", token, nil)
	expectStatus(e.t, resp, http.StatusOK, "list work items")
	var items []map[string]any
	if err := json.Unmarshal(resp.raw, &items); err != nil {
		e.t.Fatalf("decode work items: %v (%s)", err, resp.raw)
	}
	return items
}

func (e *t07Env) messages(token, workspaceID, topicID string) []map[string]any {
	e.t.Helper()
	resp := e.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages?limit=200", token, nil)
	expectStatus(e.t, resp, http.StatusOK, "list messages")
	items, _ := resp.body["items"].([]any)
	out := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		out = append(out, raw.(map[string]any))
	}
	return out
}

func (e *t07Env) uploadFile(token, workspaceID, name, content string) string {
	e.t.Helper()
	body := &bytes.Buffer{}
	contentType := multipartWriter(e.t, body, name, "text/plain", content)
	request, err := http.NewRequest(http.MethodPost, e.server.URL+"/api/v1/workspaces/"+workspaceID+"/files", body)
	if err != nil {
		e.t.Fatal(err)
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", uuid.NewString())
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		e.t.Fatalf("upload file: status %d (%s)", resp.StatusCode, raw)
	}
	var uploaded map[string]any
	if err := json.Unmarshal(raw, &uploaded); err != nil {
		e.t.Fatal(err)
	}
	return str(uploaded, "id")
}

func (e *t07Env) eventCount(workspaceID, eventType string) int {
	e.t.Helper()
	var count int
	if err := e.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM event_journal WHERE workspace_id = $1 AND type = $2`,
		workspaceID, eventType).Scan(&count); err != nil {
		e.t.Fatalf("count events: %v", err)
	}
	return count
}

func (e *t07Env) claim(t *testing.T, workspaceID, topicID, agentID string) topic.WorkItem {
	t.Helper()
	item, ok, err := e.topics.ClaimNextWork(context.Background(), workspaceID, topicID, agentID)
	if err != nil {
		t.Fatalf("claim work: %v", err)
	}
	if !ok {
		t.Fatalf("expected pending work for agent %s", agentID)
	}
	return item
}

func workStates(items []map[string]any) map[string]string {
	out := map[string]string{}
	for _, item := range items {
		out[str(item, "agent_id")] = str(item, "state")
	}
	return out
}

func countWorkForAgent(items []map[string]any, agentID string) int {
	count := 0
	for _, item := range items {
		if str(item, "agent_id") == agentID {
			count++
		}
	}
	return count
}

// TestTopicMessagesRoundsAndTriggers covers directed and free triggers, dedupe, no self-triggering, and silent rounds.
func TestTopicMessagesRoundsAndTriggers(t *testing.T) {
	env := newT07Env(t)
	ctx := context.Background()

	linToken, linID := env.registerUser("lin@example.dev", "林澈")
	ningToken, ningID := env.registerUser("ning@example.dev", "周宁")
	chenToken, _ := env.registerUser("chen@example.dev", "陈夏")
	workspaceID := env.createWorkspace(linToken, "协作空间")
	env.invite(linToken, workspaceID, "ning@example.dev", "member", ningToken)
	env.invite(linToken, workspaceID, "chen@example.dev", "member", chenToken)
	machineID := env.seedT07Machine(workspaceID)

	agentA := env.createAgent(linToken, workspaceID, machineID, "助手甲", "private",
		[]string{"collab.topic.message", "collab.topic.manage"})
	agentB := env.createAgent(ningToken, workspaceID, machineID, "助手乙", "public", nil)
	agentC := env.createAgent(chenToken, workspaceID, machineID, "助手丙", "public", nil)

	// A mentioned agent must already be a participant; a mention does not pull in strangers.
	badMentionBody := t07TopicBody("非法提及", "private", "directed", []string{agentA})
	badMentionBody["first_message"] = map[string]any{
		"body_format": "markdown", "body": "提到未参与的人", "mentions": []string{agentC},
	}
	expectCode(t, env.createTopic(linToken, workspaceID, badMentionBody), "invalid_argument", "mention without participant")

	// --- Directed mode: the first @ wakes only the target; ordinary messages trigger nothing ---
	body := t07TopicBody("发布计划", "private", "directed", []string{agentA, agentB})
	body["first_message"] = map[string]any{
		"body_format": "markdown", "body": "先做预检", "mentions": []string{agentA},
	}
	created := env.createTopic(linToken, workspaceID, body)
	expectStatus(t, created, http.StatusCreated, "create directed topic")
	directedID := str(created.body, "id")
	if str(created.body, "status") != "todo" || str(created.body, "mode") != "directed" {
		t.Fatalf("topic defaults = %s", created.raw)
	}
	roundID := str(created.body["round"].(map[string]any), "id")

	items := env.workItems(linToken, workspaceID, directedID)
	if len(items) != 1 || str(items[0], "agent_id") != agentA || str(items[0], "state") != "pending" {
		t.Fatalf("directed first message work = %v", items)
	}
	triggers, _ := items[0]["triggers"].([]any)
	if len(triggers) != 1 || triggers[0] != "mention" {
		t.Fatalf("directed trigger sources = %v", items[0]["triggers"])
	}

	ordinary := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+directedID+"/messages",
		linToken, map[string]any{"body_format": "markdown", "body": "普通消息不应唤起任何人"})
	expectStatus(t, ordinary, http.StatusOK, "post ordinary message")
	if str(ordinary.body, "state") != "processed" {
		t.Fatalf("message without target must be processed, got %s", ordinary.body["state"])
	}
	if str(ordinary.body, "round_id") != roundID {
		t.Fatal("user message in an open round must stay in that round")
	}
	if len(env.workItems(linToken, workspaceID, directedID)) != 1 {
		t.Fatal("ordinary message in directed mode must not create work")
	}

	// Idempotent replay: same key and body return the same message without re-triggering.
	key := uuid.NewString()
	payload := map[string]any{"body_format": "markdown", "body": "重复投递"}
	firstPost := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+directedID+"/messages",
		linToken, payload, map[string]string{"Idempotency-Key": key})
	expectStatus(t, firstPost, http.StatusOK, "first idempotent post")
	replayPost := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+directedID+"/messages",
		linToken, payload, map[string]string{"Idempotency-Key": key})
	expectStatus(t, replayPost, http.StatusOK, "replay idempotent post")
	if str(firstPost.body, "id") != str(replayPost.body, "id") {
		t.Fatal("idempotent replay must return the same message")
	}
	if len(env.workItems(linToken, workspaceID, directedID)) != 1 {
		t.Fatal("idempotent replay must not duplicate work items")
	}
	// Retrying the same client message ID with a new idempotency key still yields one message.
	clientBody := map[string]any{
		"body_format": "markdown", "body": "客户端重试", "client_message_id": "client-msg-1",
	}
	firstClient := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+directedID+"/messages",
		linToken, clientBody, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, firstClient, http.StatusOK, "first client message")
	eventsBeforeRetry := env.eventCount(workspaceID, "message.created")
	secondClient := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+directedID+"/messages",
		linToken, clientBody, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, secondClient, http.StatusOK, "client message retry")
	if str(firstClient.body, "id") != str(secondClient.body, "id") {
		t.Fatal("client_message_id must dedupe retries across idempotency keys")
	}
	if env.eventCount(workspaceID, "message.created") != eventsBeforeRetry {
		t.Fatal("client message retry must not emit a second message.created event")
	}

	// With no queued work after the directed reply, the round is derived as silent.
	claimA := env.claim(t, workspaceID, directedID, agentA)
	reply, err := env.topics.AppendAgentMessage(ctx, workspaceID, topic.AgentMessageInput{
		TopicID: directedID, AgentID: agentA, WorkID: claimA.ID, RunID: uuid.NewString(),
		BodyFormat: "markdown", Body: "预检结果如下", DedupeKey: "directed-reply-1", RequestedBy: linID,
	}, identityMeta())
	if err != nil {
		t.Fatalf("append directed reply: %v", err)
	}
	if reply.RoundID != roundID || reply.AuthorKind != "agent" {
		t.Fatalf("agent reply = %+v", reply)
	}
	if len(env.workItems(linToken, workspaceID, directedID)) != 1 {
		t.Fatal("directed reply must not trigger further work")
	}
	if env.eventCount(workspaceID, "round.silent") < 1 {
		t.Fatal("round.silent must be emitted when no work remains")
	}
	if env.eventCount(workspaceID, "message.processed") < 1 {
		t.Fatal("agent reply must record message.processed")
	}
	// Re-submitting the same reply returns the same message without duplicate billing or triggers.
	replay, err := env.topics.AppendAgentMessage(ctx, workspaceID, topic.AgentMessageInput{
		TopicID: directedID, AgentID: agentA, WorkID: claimA.ID, RunID: claimA.ID,
		BodyFormat: "markdown", Body: "预检结果如下", DedupeKey: "directed-reply-1", RequestedBy: linID,
	}, identityMeta())
	if err != nil {
		t.Fatalf("replay agent reply: %v", err)
	}
	if replay.ID != reply.ID {
		t.Fatal("duplicate agent reply must reuse the same message")
	}

	// --- Free mode: agents decide on their own; an agent's own message never triggers it ---
	freeBody := t07TopicBody("自由讨论", "public", "free", []string{agentA, agentB, agentC})
	createdFree := env.createTopic(linToken, workspaceID, freeBody)
	expectStatus(t, createdFree, http.StatusCreated, "create free topic")
	freeID := str(createdFree.body, "id")
	freeRound := str(createdFree.body["round"].(map[string]any), "id")
	if got := countWorkForAgent(env.workItems(linToken, workspaceID, freeID), agentA); got != 1 {
		t.Fatalf("free topic must enqueue the private owner agent once, got %d", got)
	}
	if len(env.workItems(linToken, workspaceID, freeID)) != 3 {
		t.Fatalf("free topic work = %d, want 3", len(env.workItems(linToken, workspaceID, freeID)))
	}

	claimFreeA := env.claim(t, workspaceID, freeID, agentA)
	freeReply, err := env.topics.AppendAgentMessage(ctx, workspaceID, topic.AgentMessageInput{
		TopicID: freeID, AgentID: agentA, WorkID: claimFreeA.ID, RunID: uuid.NewString(),
		BodyFormat: "markdown", Body: "甲的看法", DedupeKey: "free-reply-a1", RequestedBy: linID,
	}, identityMeta())
	if err != nil {
		t.Fatalf("append free reply: %v", err)
	}
	if freeReply.RoundID != freeRound {
		t.Fatal("agent reply must belong to the round it was triggered in")
	}
	items = env.workItems(linToken, workspaceID, freeID)
	if countWorkForAgent(items, agentA) != 1 {
		t.Fatal("an agent's own message must not trigger itself")
	}
	// A's new message triggers B and C, one extra item each; their first-message work is still queued.
	if countWorkForAgent(items, agentB) != 2 || countWorkForAgent(items, agentC) != 2 {
		t.Fatalf("free trigger fan-out = %v", workStates(items))
	}

	// B decides not to speak: no chat message, no triggers, only the watermark advances.
	claimB := env.claim(t, workspaceID, freeID, agentB)
	beforeMessages := len(env.messages(linToken, workspaceID, freeID))
	beforeWork := len(env.workItems(linToken, workspaceID, freeID))
	if _, err := env.topics.RecordNoReply(ctx, workspaceID, topic.NoReplyInput{
		TopicID: freeID, AgentID: agentB, WorkID: claimB.ID, RunID: uuid.NewString(),
	}, identityMeta()); err != nil {
		t.Fatalf("record no reply: %v", err)
	}
	if len(env.messages(linToken, workspaceID, freeID)) != beforeMessages {
		t.Fatal("no_reply must not create a chat message")
	}
	if len(env.workItems(linToken, workspaceID, freeID)) != beforeWork {
		t.Fatal("no_reply must not trigger other agents")
	}

	// Ending the round cancels only unstarted free replies; in-flight work is kept.
	claimC := env.claim(t, workspaceID, freeID, agentC)
	ended := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+freeID+"/rounds/"+freeRound+"/end", linToken, nil)
	expectStatus(t, ended, http.StatusAccepted, "end round")
	if str(ended.body, "state") != "ended" {
		t.Fatalf("round state = %s", ended.body["state"])
	}
	if int(ended.body["in_flight"].(float64)) != 1 || int(ended.body["cancelled_free_replies"].(float64)) != 2 {
		t.Fatalf("end round counts = %s", ended.raw)
	}
	items = env.workItems(linToken, workspaceID, freeID)
	for _, item := range items {
		switch str(item, "id") {
		case claimC.ID:
			if str(item, "state") != "claimed" {
				t.Fatal("in-flight work must survive ending the round")
			}
		default:
			if str(item, "state") == "pending" {
				t.Fatalf("pending free work must be cancelled on round end: %v", item)
			}
		}
	}

	// A new user message opens a new round; a late reply from the old round triggers nothing.
	newRoundMsg := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+freeID+"/messages",
		linToken, map[string]any{"body_format": "markdown", "body": "新轮开始"})
	expectStatus(t, newRoundMsg, http.StatusOK, "post new round message")
	newRoundID := str(newRoundMsg.body, "round_id")
	if newRoundID == freeRound || newRoundID == "" {
		t.Fatalf("new user message must open a new round, got %s", newRoundID)
	}
	beforeLate := len(env.workItems(linToken, workspaceID, freeID))
	late, err := env.topics.AppendAgentMessage(ctx, workspaceID, topic.AgentMessageInput{
		TopicID: freeID, AgentID: agentC, WorkID: claimC.ID, RunID: uuid.NewString(),
		BodyFormat: "markdown", Body: "旧轮迟到的回复", DedupeKey: "free-reply-c1", RequestedBy: linID,
	}, identityMeta())
	if err != nil {
		t.Fatalf("append late reply: %v", err)
	}
	if late.RoundID != freeRound {
		t.Fatalf("late reply must stay in its original round, got %s", late.RoundID)
	}
	if len(env.workItems(linToken, workspaceID, freeID)) != beforeLate {
		t.Fatal("late reply in an ended round must not re-open discussion")
	}
	oldRound := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+freeID, linToken, nil)
	expectStatus(t, oldRound, http.StatusOK, "get free topic")
	if str(oldRound.body["round"].(map[string]any), "state") != "open" {
		t.Fatal("current round must be the newly opened one")
	}

	// Ending the round keeps explicitly mentioned work queued; only free replies are cut.
	explicitBody := t07TopicBody("明确工作保留", "private", "directed", []string{agentA, agentB})
	explicitBody["first_message"] = map[string]any{
		"body_format": "markdown", "body": "甲和乙都看一下", "mentions": []string{agentA, agentB},
	}
	explicit := env.createTopic(linToken, workspaceID, explicitBody)
	expectStatus(t, explicit, http.StatusCreated, "create explicit-work topic")
	explicitID := str(explicit.body, "id")
	explicitRound := str(explicit.body["round"].(map[string]any), "id")
	explicitItems := env.workItems(linToken, workspaceID, explicitID)
	if len(explicitItems) != 2 {
		t.Fatalf("explicit work items = %v", explicitItems)
	}
	claimExplicitA := env.claim(t, workspaceID, explicitID, agentA)
	endedExplicit := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+explicitID+"/rounds/"+explicitRound+"/end", linToken, nil)
	expectStatus(t, endedExplicit, http.StatusAccepted, "end explicit-work round")
	if int(endedExplicit.body["in_flight"].(float64)) != 1 ||
		int(endedExplicit.body["cancelled_free_replies"].(float64)) != 0 {
		t.Fatalf("explicit work must survive ending the round: %s", endedExplicit.raw)
	}
	for _, item := range env.workItems(linToken, workspaceID, explicitID) {
		switch str(item, "id") {
		case claimExplicitA.ID:
			if str(item, "state") != "claimed" {
				t.Fatal("claimed explicit work must stay in flight")
			}
		default:
			if str(item, "agent_id") != agentB || str(item, "state") != "pending" {
				t.Fatalf("pending explicit work must be preserved: %v", item)
			}
		}
	}

	// After removal an agent gets no new triggers; all its unstarted work is cancelled.
	freeCurrent := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+freeID, linToken, nil)
	expectStatus(t, freeCurrent, http.StatusOK, "free topic before participant removal")
	removedAgent := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+freeID,
		linToken, map[string]any{"participants": []map[string]any{
			{"kind": "user", "id": linID}, {"kind": "agent", "id": agentA}, {"kind": "agent", "id": agentC},
		}}, map[string]string{"If-Match": itoa(int(freeCurrent.body["version"].(float64)))})
	expectStatus(t, removedAgent, http.StatusOK, "remove agent participant")
	for _, item := range env.workItems(linToken, workspaceID, freeID) {
		if str(item, "agent_id") == agentB && str(item, "state") == "pending" {
			t.Fatalf("removed agent must not keep pending work: %v", item)
		}
	}

	// Business status can be changed freely without affecting execution.
	patched := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+directedID,
		linToken, map[string]any{"status": "awaiting_feedback"}, map[string]string{"If-Match": "1"})
	expectStatus(t, patched, http.StatusOK, "change topic status")
	if str(patched.body, "status") != "awaiting_feedback" {
		t.Fatalf("topic status = %s", patched.body["status"])
	}

	// An agent actor can also change the business status, but needs the collab.topic.manage permission point.
	agentStatus := "in_progress"
	updatedByAgent, err := env.topics.Update(ctx, workspaceID, freeID, topic.AgentActor(agentA, linID),
		topic.UpdateInput{Status: &agentStatus}, identityMeta())
	if err != nil || updatedByAgent.Status != "in_progress" {
		t.Fatalf("agent status update = %+v, err %v", updatedByAgent, err)
	}
	_, err = env.topics.Update(ctx, workspaceID, freeID, topic.AgentActor(agentB, ningID),
		topic.UpdateInput{Status: &agentStatus}, identityMeta())
	expectErrorReason(t, err, v1.ErrElevationRequired,
		"permission point is not granted; request a one-time elevation", "agent without manage point")

	// Work item state is visible to everyone who can see the topic, for pending-item display.
	if len(env.workItems(ningToken, workspaceID, freeID)) == 0 {
		t.Fatal("participant must be able to inspect work items")
	}
}

// TestVisibilityAttachmentsAndSubtopics covers topic visibility, attachments, and subtopics.
func TestVisibilityAttachmentsAndSubtopics(t *testing.T) {
	env := newT07Env(t)
	ctx := context.Background()

	linToken, linID := env.registerUser("lin@example.dev", "林澈")
	ningToken, ningID := env.registerUser("ning@example.dev", "周宁")
	chenToken, _ := env.registerUser("chen@example.dev", "陈夏")
	workspaceID := env.createWorkspace(linToken, "私密空间")
	env.invite(linToken, workspaceID, "ning@example.dev", "member", ningToken)
	env.invite(linToken, workspaceID, "chen@example.dev", "member", chenToken)

	unattachedFile := env.uploadFile(linToken, workspaceID, "公开说明.txt", "workspace file")

	topicBody := t07TopicBody("私密发布计划", "private", "directed", nil)
	topicBody["participants"] = []map[string]any{{"kind": "user", "id": ningID}}
	created := env.createTopic(linToken, workspaceID, topicBody)
	expectStatus(t, created, http.StatusCreated, "create private topic")
	topicID := str(created.body, "id")

	// Non-participants get not_found on direct requests and no titles in lists.
	expectCode(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, chenToken, nil),
		"not_found", "outsider reads private topic")
	list := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics", chenToken, nil)
	expectStatus(t, list, http.StatusOK, "outsider lists topics")
	shown, _ := list.body["items"].([]any)
	for _, raw := range shown {
		if str(raw.(map[string]any), "id") == topicID {
			t.Fatal("private topic must not appear in an outsider's list")
		}
	}
	expectCode(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages",
		chenToken, map[string]any{"body_format": "markdown", "body": "越权发言"}), "not_found", "outsider posts")

	// Attachments are downloaded under the topic's visibility.
	fileID := env.uploadFile(linToken, workspaceID, "预检结果.txt", "attachment body")
	withAttachment := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages",
		linToken, map[string]any{"body_format": "markdown", "body": "见附件", "attachment_ids": []string{fileID}})
	expectStatus(t, withAttachment, http.StatusOK, "post attachment message")
	attachments, _ := withAttachment.body["attachments"].([]any)
	if len(attachments) != 1 || str(attachments[0].(map[string]any), "file_id") != fileID {
		t.Fatalf("message attachments = %s", withAttachment.raw)
	}
	// Unified attachment list for the detail pane: deduped per topic, newest message first; non-participants get not_found.
	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/attachments", ningToken, nil)
	expectStatus(t, listed, http.StatusOK, "participant lists topic attachments")
	var listedAttachments []map[string]any
	if err := json.Unmarshal(listed.raw, &listedAttachments); err != nil {
		t.Fatalf("decode attachments: %v (%s)", err, listed.raw)
	}
	if len(listedAttachments) != 1 || str(listedAttachments[0], "file_id") != fileID {
		t.Fatalf("topic attachments = %s", listed.raw)
	}
	expectCode(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/attachments", chenToken, nil),
		"not_found", "outsider lists private topic attachments")

	// Resources mix files and links from message text: newest first, each listed once.
	withLink := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages",
		linToken, map[string]any{"body_format": "markdown",
			"body": "改动见 [修复登录](https://github.com/podgents/podgents/pull/128)。"})
	expectStatus(t, withLink, http.StatusOK, "post link message")
	// A code block is a log, not a shared link: its URL stays out of the resource list.
	withCode := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages",
		linToken, map[string]any{"body_format": "code",
			"body": "curl https://ci.example.dev/builds/42"})
	expectStatus(t, withCode, http.StatusOK, "post code message")
	resources := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/resources", ningToken, nil)
	expectStatus(t, resources, http.StatusOK, "participant lists topic resources")
	var listedResources []map[string]any
	if err := json.Unmarshal(resources.raw, &listedResources); err != nil {
		t.Fatalf("decode resources: %v (%s)", err, resources.raw)
	}
	if len(listedResources) != 2 {
		t.Fatalf("topic resources = %s", resources.raw)
	}
	firstLink, _ := listedResources[0]["link"].(map[string]any)
	if str(listedResources[0], "kind") != "link" || str(firstLink, "title") != "修复登录" {
		t.Fatalf("newest resource should be the link: %s", resources.raw)
	}
	firstFile, _ := listedResources[1]["file"].(map[string]any)
	if str(listedResources[1], "kind") != "file" || str(firstFile, "file_id") != fileID {
		t.Fatalf("file resource = %s", resources.raw)
	}
	expectCode(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/resources", chenToken, nil),
		"not_found", "outsider lists private topic resources")
	// Workspace files not referenced by a topic keep their original file permissions.
	expectStatus(t, env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/files/"+unattachedFile+"/content", chenToken, nil),
		http.StatusOK, "unattached file download")
	// Private topic attachments: 404 for non-participants, readable by participants.
	expectCode(t, env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/files/"+fileID+"/content", chenToken, nil),
		"not_found", "outsider downloads private attachment")
	expectStatus(t, env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/files/"+fileID+"/content", ningToken, nil),
		http.StatusOK, "participant downloads private attachment")
	// After removal the old download link stops working immediately.
	removed := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID,
		linToken, map[string]any{"participants": []map[string]any{{"kind": "user", "id": linID}}},
		map[string]string{"If-Match": "1"})
	expectStatus(t, removed, http.StatusOK, "remove participant")
	expectCode(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, ningToken, nil),
		"not_found", "removed participant reads topic")
	expectCode(t, env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/files/"+fileID+"/content", ningToken, nil),
		"not_found", "removed participant downloads attachment")

	// --- Subtopics: explicit participants, visibility inherited from parent, parent access grants no child read ---
	parentBody := t07TopicBody("父话题", "private", "directed", nil)
	parentBody["participants"] = []map[string]any{{"kind": "user", "id": ningID}}
	parent := env.createTopic(linToken, workspaceID, parentBody)
	expectStatus(t, parent, http.StatusCreated, "create parent topic")
	parentID := str(parent.body, "id")
	parentVersion := int(parent.body["version"].(float64))

	childBody := map[string]any{
		"title": "子话题", "mode": "directed",
		"owner":         map[string]any{"kind": "user", "id": ningID},
		"participants":  []map[string]any{{"kind": "user", "id": ningID}},
		"background":    "父话题的预检背景",
		"first_message": map[string]any{"body_format": "markdown", "body": "子话题开始"},
	}
	child := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID+"/subtopics",
		ningToken, childBody)
	expectStatus(t, child, http.StatusCreated, "create subtopic")
	childID := str(child.body, "id")
	if str(child.body, "visibility") != "private" || str(child.body, "parent_topic_id") != parentID {
		t.Fatalf("subtopic must inherit parent visibility: %s", child.raw)
	}
	// The parent owner is not a child participant: child content is unreadable and the parent shows only counts.
	expectCode(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+childID, linToken, nil),
		"not_found", "parent owner reads private child raw content")
	parentView := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID, linToken, nil)
	expectStatus(t, parentView, http.StatusOK, "parent detail")
	if subtopics, _ := parentView.body["subtopics"].([]any); len(subtopics) != 0 {
		t.Fatalf("private child title must not leak to non-participant: %v", subtopics)
	}
	progress, _ := parentView.body["subtopic_progress"].(map[string]any)
	if progress == nil || int(progress["total"].(float64)) != 1 {
		t.Fatalf("parent must show subtopic progress count: %s", parentView.raw)
	}
	// List endpoint batch-populates visible subtopics and progress with the same visibility boundary.
	findListedTopic := func(token string) map[string]any {
		resp := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics", token, nil)
		expectStatus(t, resp, http.StatusOK, "list topics with subtopics")
		items, _ := resp.body["items"].([]any)
		for _, raw := range items {
			row, _ := raw.(map[string]any)
			if str(row, "id") == parentID {
				return row
			}
		}
		t.Fatalf("parent topic %s missing from list: %s", parentID, resp.raw)
		return nil
	}
	linRow := findListedTopic(linToken)
	if subs, _ := linRow["subtopics"].([]any); len(subs) != 0 {
		t.Fatalf("list must not leak private child title to non-participant: %v", subs)
	}
	if lp, _ := linRow["subtopic_progress"].(map[string]any); lp == nil || int(lp["total"].(float64)) != 1 {
		t.Fatalf("list must include subtopic_progress count: %v", linRow)
	}
	ningRow := findListedTopic(ningToken)
	if subs, _ := ningRow["subtopics"].([]any); len(subs) != 1 || str(subs[0].(map[string]any), "id") != childID {
		t.Fatalf("list must include visible child summary for participant: %v", subs)
	}

	// The child discusses on its own and reports its conclusion and status back.
	childStatus := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+childID,
		ningToken, map[string]any{"status": "done"}, map[string]string{"If-Match": "1"})
	expectStatus(t, childStatus, http.StatusOK, "child status")
	conclusion := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+childID+"/conclusions",
		ningToken, map[string]any{"body": "预检通过，可以进入发布"})
	expectStatus(t, conclusion, http.StatusCreated, "post conclusion")
	if str(conclusion.body, "author_kind") != "system" {
		t.Fatalf("conclusion must be a system message: %s", conclusion.raw)
	}
	parentMessages := env.messages(linToken, workspaceID, parentID)
	foundConclusion := false
	for _, message := range parentMessages {
		meta, _ := message["meta"].(map[string]any)
		if meta != nil && str(meta, "type") == "conclusion" && str(meta, "child_topic_id") == childID {
			foundConclusion = true
			if str(meta, "child_status") != "done" {
				t.Fatalf("conclusion must carry child status: %v", meta)
			}
		}
	}
	if !foundConclusion {
		t.Fatal("parent must receive the explicit conclusion")
	}

	// Failure injection: a mid-way subtree update rolls back entirely, so no partial authorization state appears.
	if _, err := env.pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION t07_reject_child_public() RETURNS trigger AS $$
		BEGIN
			IF NEW.visibility = 'public' AND NEW.parent_topic_id IS NOT NULL THEN
				RAISE EXCEPTION 'injected child visibility failure';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql`); err != nil {
		t.Fatalf("create failure trigger function: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `
		CREATE TRIGGER t07_reject_child_public BEFORE UPDATE ON topics
		FOR EACH ROW EXECUTE FUNCTION t07_reject_child_public()`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	injected := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID,
		linToken, map[string]any{"visibility": "public"}, map[string]string{"If-Match": itoa(parentVersion)})
	expectStatus(t, injected, http.StatusInternalServerError, "injected subtree failure")
	afterFailure := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID, linToken, nil)
	if str(afterFailure.body, "visibility") != "private" {
		t.Fatalf("parent visibility must roll back after failure: %s", afterFailure.raw)
	}
	childAfterFailure := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+childID, ningToken, nil)
	if str(childAfterFailure.body, "visibility") != "private" {
		t.Fatalf("child visibility must roll back after failure: %s", childAfterFailure.raw)
	}
	if _, err := env.pool.Exec(ctx, `DROP TRIGGER t07_reject_child_public ON topics`); err != nil {
		t.Fatalf("drop failure trigger: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `DROP FUNCTION t07_reject_child_public()`); err != nil {
		t.Fatalf("drop failure trigger function: %v", err)
	}

	// Changing the parent's visibility updates the whole subtree consistently.
	publicParent := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID,
		linToken, map[string]any{"visibility": "public"}, map[string]string{"If-Match": itoa(parentVersion)})
	expectStatus(t, publicParent, http.StatusOK, "publish parent tree")
	expectStatus(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+childID, chenToken, nil),
		http.StatusOK, "child inherits public visibility")
	childView := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID, chenToken, nil)
	expectStatus(t, childView, http.StatusOK, "parent public view")
	if subtopics, _ := childView.body["subtopics"].([]any); len(subtopics) != 1 {
		t.Fatalf("public child must appear in parent detail: %s", childView.raw)
	}
	privateAgain := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID,
		linToken, map[string]any{"visibility": "private"}, map[string]string{"If-Match": itoa(int(publicParent.body["version"].(float64)))})
	expectStatus(t, privateAgain, http.StatusOK, "make parent private again")
	expectCode(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+childID, chenToken, nil),
		"not_found", "child becomes private with tree")

	// A child's visibility cannot be set on its own: the visibility field is ignored as unknown on create.
	invalidChild := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID+"/subtopics",
		ningToken, map[string]any{
			"title": "缺人员", "visibility": "public",
			"owner":         map[string]any{"kind": "user", "id": ningID},
			"first_message": map[string]any{"body_format": "markdown", "body": "x"},
		})
	expectCode(t, invalidChild, "invalid_argument", "subtopic without participants")
}

// TestWorkGroupsProjectsAndFields covers work groups, projects, and topic extension fields.
func TestWorkGroupsProjectsAndFields(t *testing.T) {
	env := newT07Env(t)
	ctx := context.Background()

	linToken, linID := env.registerUser("lin@example.dev", "林澈")
	ningToken, ningID := env.registerUser("ning@example.dev", "周宁")
	chenToken, chenID := env.registerUser("chen@example.dev", "陈夏")
	workspaceID := env.createWorkspace(linToken, "群组空间")
	env.invite(linToken, workspaceID, "ning@example.dev", "member", ningToken)
	env.invite(linToken, workspaceID, "chen@example.dev", "member", chenToken)
	machineID := env.seedT07Machine(workspaceID)

	agentA := env.createAgent(linToken, workspaceID, machineID, "发布助手", "private",
		[]string{"collab.topic.message", "collab.topic.manage", "collab.subtopic.create"})
	agentB := env.createAgent(ningToken, workspaceID, machineID, "复核助手", "public",
		[]string{"collab.topic.message"})
	agentC := env.createAgent(chenToken, workspaceID, machineID, "无关助手", "private",
		[]string{"collab.topic.message"})

	// --- Work group config and first handler ---
	group := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", linToken,
		map[string]any{
			"name": "研发群", "description": "发布协作", "group_prompt": "先预检再发布",
			"members": []string{agentA, agentB}, "first_handler_agent_id": agentA,
			"routing_rules": []map[string]any{{
				"id": "r-choose", "when": map[string]any{"kind": "always"},
				"then": map[string]any{"action": "choose", "agent_ids": []string{agentB}},
			}},
		})
	expectStatus(t, group, http.StatusCreated, "create work group")
	groupID := str(group.body, "id")
	if len(group.body["members"].([]any)) != 2 {
		t.Fatalf("group members = %s", group.raw)
	}
	badHandler := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", linToken,
		map[string]any{"name": "坏群", "members": []string{agentA}, "first_handler_agent_id": agentB})
	expectCode(t, badHandler, "invalid_argument", "first handler outside roster")
	// Another user's private agent cannot join a group.
	privateOther := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", linToken,
		map[string]any{"name": "越权群", "members": []string{agentC}})
	expectCode(t, privateOther, "agent_usage_denied", "private agent of another user in group")

	// Topics snapshot the group; the first message goes to the first handler.
	groupTopicBody := map[string]any{
		"title": "群任务", "visibility": "private", "mode": "directed", "group_id": groupID,
		"first_message": map[string]any{
			"body_format": "markdown", "body": "按群规则开始", "mentions": []string{agentA},
		},
	}
	groupTopic := env.createTopic(linToken, workspaceID, groupTopicBody)
	expectStatus(t, groupTopic, http.StatusCreated, "create topic from group")
	groupTopicID := str(groupTopic.body, "id")
	snapshot, _ := groupTopic.body["group"].(map[string]any)
	if snapshot == nil || str(snapshot, "first_handler_agent_id") != agentA || len(snapshot["roster"].([]any)) != 2 {
		t.Fatalf("group snapshot = %s", groupTopic.raw)
	}
	items := env.workItems(linToken, workspaceID, groupTopicID)
	if len(items) != 1 || str(items[0], "agent_id") != agentA {
		t.Fatalf("group first message work = %v", items)
	}
	// The first handler is also mentioned: both trigger paths merge into one work item with all sources kept.
	triggers, _ := items[0]["triggers"].([]any)
	if len(triggers) != 2 || triggers[0] != "group_first" || triggers[1] != "mention" {
		t.Fatalf("group first + mention must merge into one work item: %v", items[0]["triggers"])
	}
	// Group edits do not affect existing topic snapshots.
	updatedGroup := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/work-groups/"+groupID,
		linToken, map[string]any{
			"name": "研发群", "description": "新规则", "group_prompt": "先复核",
			"members": []string{agentB}, "first_handler_agent_id": agentB,
		}, map[string]string{"If-Match": "1"})
	expectStatus(t, updatedGroup, http.StatusOK, "update work group")
	oldTopic := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+groupTopicID, linToken, nil)
	if str(oldTopic.body["group"].(map[string]any), "first_handler_agent_id") != agentA {
		t.Fatal("existing topic must keep its group snapshot")
	}
	newGroupTopic := env.createTopic(linToken, workspaceID, map[string]any{
		"title": "群任务二", "visibility": "private", "mode": "directed", "group_id": groupID,
		"first_message": map[string]any{"body_format": "markdown", "body": "按新规则开始"},
	})
	expectStatus(t, newGroupTopic, http.StatusCreated, "create second topic from group")
	newItems := env.workItems(linToken, workspaceID, str(newGroupTopic.body, "id"))
	if len(newItems) != 1 || str(newItems[0], "agent_id") != agentB {
		t.Fatalf("new topic must use the new group config: %v", newItems)
	}

	// --- Handoff: the target must be in the roster and allowed; duplicate handoffs are deduped ---
	handoffInput := topic.HandoffInput{
		TopicID: groupTopicID, FromAgentID: agentA, ToAgentID: agentB,
		Note: "预检完成，交给复核", DedupeKey: "handoff-1", RequestedBy: linID,
	}
	handoff, err := env.topics.Handoff(ctx, workspaceID, topic.AgentActor(agentA, linID), handoffInput, identityMeta())
	if err != nil {
		t.Fatalf("handoff: %v", err)
	}
	if handoff.WorkItem == nil || handoff.WorkItem.AgentID != agentB ||
		len(handoff.WorkItem.Triggers) != 1 || handoff.WorkItem.Triggers[0] != "group_handoff" {
		t.Fatalf("handoff work = %+v", handoff)
	}
	if handoff.Decision.Action != "choose" || handoff.Decision.DecidedBy != "rule" {
		t.Fatalf("handoff decision = %+v", handoff.Decision)
	}
	beforeHandoff := len(env.workItems(linToken, workspaceID, groupTopicID))
	replayedHandoff, err := env.topics.Handoff(ctx, workspaceID, topic.AgentActor(agentA, linID), handoffInput, identityMeta())
	if err != nil {
		t.Fatalf("replay handoff: %v", err)
	}
	if replayedHandoff.WorkItem == nil || replayedHandoff.WorkItem.ID != handoff.WorkItem.ID {
		t.Fatal("duplicate handoff must reuse the same work item")
	}
	if len(env.workItems(linToken, workspaceID, groupTopicID)) != beforeHandoff {
		t.Fatal("duplicate handoff must not enqueue additional work")
	}
	_, err = env.topics.Handoff(ctx, workspaceID, topic.AgentActor(agentA, linID), topic.HandoffInput{
		TopicID: groupTopicID, FromAgentID: agentA, ToAgentID: agentC,
		DedupeKey: "handoff-outsider", RequestedBy: linID,
	}, identityMeta())
	expectErrorReason(t, err, v1.ErrForbidden, "handoff_target_not_allowed", "handoff to outsider")

	// --- Project and app associations ---
	project1 := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/projects", linToken,
		map[string]any{"name": "核心项目", "description": "订单域",
			"links": []string{"https://github.com/podgents/podgents", " https://github.com/podgents/podgents "}})
	expectStatus(t, project1, http.StatusCreated, "create project 1")
	project1ID := str(project1.body, "id")
	// Public links are deduped in the response.
	if links, _ := project1.body["links"].([]any); len(links) != 1 || links[0] != "https://github.com/podgents/podgents" {
		t.Fatalf("project links = %s", project1.raw)
	}
	project2 := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/projects", linToken,
		map[string]any{"name": "二号项目"})
	expectStatus(t, project2, http.StatusCreated, "create project 2")
	project2ID := str(project2.body, "id")

	// Renaming without links keeps existing links; invalid URLs are rejected; explicit links replace the list.
	renameOnly := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID, linToken,
		map[string]any{"name": "核心项目（改名）"})
	expectStatus(t, renameOnly, http.StatusOK, "rename project without links")
	if links, _ := renameOnly.body["links"].([]any); len(links) != 1 {
		t.Fatalf("omitted links must be kept: %s", renameOnly.raw)
	}
	badLink := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID, linToken,
		map[string]any{"name": "核心项目（改名）", "links": []string{"git@github.com:podgents/podgents.git"}})
	expectCode(t, badLink, "invalid_argument", "ssh link is not a public link")
	replacedLinks := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID, linToken,
		map[string]any{"name": "核心项目（改名）", "links": []string{
			"https://github.com/podgents/podgents/wiki", "https://gitlab.example.com/group/app"}})
	expectStatus(t, replacedLinks, http.StatusOK, "replace project links")
	if links, _ := replacedLinks.body["links"].([]any); len(links) != 2 {
		t.Fatalf("project links after replace = %s", replacedLinks.raw)
	}

	// Workspace-level candidates: links saved by projects are recorded once and readable by members.
	spaceLinks := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/links", ningToken, nil)
	expectStatus(t, spaceLinks, http.StatusOK, "list workspace links")
	var candidates []struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(spaceLinks.raw, &candidates); err != nil {
		t.Fatalf("decode workspace links: %v (%s)", err, spaceLinks.raw)
	}
	seenLinks := map[string]int{}
	for _, candidate := range candidates {
		seenLinks[candidate.URL]++
	}
	for _, want := range []string{
		"https://github.com/podgents/podgents",
		"https://github.com/podgents/podgents/wiki",
		"https://gitlab.example.com/group/app",
	} {
		if seenLinks[want] != 1 {
			t.Fatalf("workspace links must contain %q exactly once: %s", want, spaceLinks.raw)
		}
	}
	if len(candidates) != 3 {
		t.Fatalf("workspace links = %s", spaceLinks.raw)
	}

	// Without an app directory the endpoint returns unavailable instead of faking a link.
	unavailable := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID+"/apps/app-orders",
		linToken, nil)
	expectStatus(t, unavailable, http.StatusServiceUnavailable, "link app without directory")
	env.topics.Projects().SetAppDirectory(t07AppDirectory{allowed: map[string]bool{"app-orders": true}})
	linked1 := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID+"/apps/app-orders",
		linToken, nil)
	expectStatus(t, linked1, http.StatusOK, "link app to project 1")
	linked2 := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/projects/"+project2ID+"/apps/app-orders",
		linToken, nil)
	expectStatus(t, linked2, http.StatusOK, "link same app to project 2")
	denied := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/projects/"+project2ID+"/apps/app-secret",
		linToken, nil)
	expectCode(t, denied, "app_not_authorized", "link unavailable app")

	projectTopicBody := t07TopicBody("项目内话题", "private", "directed", nil)
	projectTopicBody["project_id"] = project1ID
	projectTopicBody["participants"] = []map[string]any{{"kind": "user", "id": ningID}}
	projectTopic := env.createTopic(linToken, workspaceID, projectTopicBody)
	expectStatus(t, projectTopic, http.StatusCreated, "create topic in project")
	projectTopicID := str(projectTopic.body, "id")
	projectDetail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID, ningToken, nil)
	expectStatus(t, projectDetail, http.StatusOK, "project detail for participant")
	topicsShown, _ := projectDetail.body["topics"].([]any)
	if len(topicsShown) != 1 {
		t.Fatalf("project topics = %s", projectDetail.raw)
	}
	outsiderDetail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID, chenToken, nil)
	expectStatus(t, outsiderDetail, http.StatusOK, "project detail for outsider")
	if outsiderTopics, _ := outsiderDetail.body["topics"].([]any); len(outsiderTopics) != 0 {
		t.Fatal("private topic must not leak through project overview")
	}
	unlinked := env.request(http.MethodDelete,
		"/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID+"/apps/app-orders", linToken, nil)
	expectStatus(t, unlinked, http.StatusOK, "unlink app from project 1")
	if apps, _ := unlinked.body["apps"].([]any); len(apps) != 0 {
		t.Fatalf("project 1 apps after unlink = %v", apps)
	}
	stillLinked := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/projects/"+project2ID, linToken, nil)
	if apps, _ := stillLinked.body["apps"].([]any); len(apps) != 1 || apps[0] != "app-orders" {
		t.Fatalf("project 2 must keep the association: %s", stillLinked.raw)
	}
	deletedProject := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/projects/"+project1ID, linToken, nil)
	expectStatus(t, deletedProject, http.StatusNoContent, "delete project 1")
	topicAfterDelete := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+projectTopicID, linToken, nil)
	if str(topicAfterDelete.body, "project_id") != "" {
		t.Fatal("deleting a project must clear the topic project link")
	}
	expectStatus(t, env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/projects/"+project2ID, linToken, nil),
		http.StatusOK, "project 2 survives project 1 deletion")

	// --- Extension fields: fill, validate, and keep values after the definition is deleted ---
	priorityField := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", linToken,
		map[string]any{"resource_kind": "topic", "key": "priority", "label": "优先级", "field_type": "number"})
	expectStatus(t, priorityField, http.StatusCreated, "create number field")
	priorityID := str(priorityField.body, "id")
	teamField := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", linToken,
		map[string]any{"resource_kind": "topic", "key": "owner_team", "label": "负责团队", "field_type": "text"})
	expectStatus(t, teamField, http.StatusCreated, "create text field")
	teamFieldID := str(teamField.body, "id")

	fieldTopicBody := t07TopicBody("带字段话题", "private", "directed", nil)
	fieldTopicBody["fields"] = map[string]any{priorityID: 3, teamFieldID: "平台组"}
	fieldTopic := env.createTopic(linToken, workspaceID, fieldTopicBody)
	expectStatus(t, fieldTopic, http.StatusCreated, "create topic with fields")
	fieldTopicID := str(fieldTopic.body, "id")
	if values, _ := fieldTopic.body["fields"].([]any); len(values) != 2 {
		t.Fatalf("topic fields = %s", fieldTopic.raw)
	}
	badFieldBody := t07TopicBody("坏字段话题", "private", "directed", nil)
	badFieldBody["fields"] = map[string]any{priorityID: "不是数字"}
	expectCode(t, env.createTopic(linToken, workspaceID, badFieldBody), "invalid_argument", "invalid field value")

	updatedField := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+fieldTopicID,
		linToken, map[string]any{"fields": map[string]any{priorityID: 5}},
		map[string]string{"If-Match": itoa(int(fieldTopic.body["version"].(float64)))})
	expectStatus(t, updatedField, http.StatusOK, "update field value")
	deletedField := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/fields/"+priorityID, linToken, nil)
	expectStatus(t, deletedField, http.StatusNoContent, "delete field definition")
	afterDelete := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+fieldTopicID, linToken, nil)
	foundRemoved := false
	for _, raw := range afterDelete.body["fields"].([]any) {
		value := raw.(map[string]any)
		if str(value, "field_id") == priorityID {
			foundRemoved = true
			if value["definition_removed"] != true {
				t.Fatalf("removed definition must be flagged: %v", value)
			}
		}
	}
	if !foundRemoved {
		t.Fatal("field value must survive deleting its definition")
	}

	// Non-participants cannot modify topics they cannot see; admins get no implicit private topic access.
	expectCode(t, env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+fieldTopicID,
		chenToken, map[string]any{"status": "cancelled"}, map[string]string{"If-Match": "1"}),
		"not_found", "outsider updates private topic")
	_ = ctx
	_ = chenID
	_ = ningID
}

type t07AppDirectory struct {
	allowed map[string]bool
	denied  map[string]bool
}

func (d t07AppDirectory) CanAssociate(_ context.Context, _, appID, userID string) (bool, error) {
	if d.denied[userID] {
		return false, nil
	}
	return d.allowed[appID], nil
}

type t07RunResolver struct {
	topics map[string]string
}

func (r t07RunResolver) TopicForRun(_ context.Context, _, runID string) (string, bool, error) {
	id, ok := r.topics[runID]
	return id, ok, nil
}

// TestRunVisibilityAdapter covers the topic visibility callback used by elevation approval:
// access requires a real run-to-topic mapping; without run ownership no requester-only access is assumed.
func TestRunVisibilityAdapter(t *testing.T) {
	env := newT07Env(t)
	ctx := context.Background()

	linToken, linID := env.registerUser("lin@example.dev", "林澈")
	ningToken, ningID := env.registerUser("ning@example.dev", "周宁")
	workspaceID := env.createWorkspace(linToken, "可见性空间")
	env.invite(linToken, workspaceID, "ning@example.dev", "member", ningToken)

	publicTopicBody := t07TopicBody("公开话题", "public", "directed", nil)
	publicTopic := env.createTopic(linToken, workspaceID, publicTopicBody)
	expectStatus(t, publicTopic, http.StatusCreated, "create public topic")
	publicID := str(publicTopic.body, "id")

	privateTopicBody := t07TopicBody("私有话题", "private", "directed", nil)
	privateTopicBody["participants"] = []map[string]any{{"kind": "user", "id": ningID}}
	privateTopic := env.createTopic(linToken, workspaceID, privateTopicBody)
	expectStatus(t, privateTopic, http.StatusCreated, "create private topic")
	privateID := str(privateTopic.body, "id")

	visibility := env.topics.NewRunVisibility(t07RunResolver{topics: map[string]string{
		"run-public": publicID, "run-private": privateID,
	}})
	if ok, err := visibility.Visible(ctx, workspaceID, "run-public", ningID); err != nil || !ok {
		t.Fatalf("public topic run must be visible: %v %v", ok, err)
	}
	if ok, _ := visibility.Visible(ctx, workspaceID, "run-private", ningID); !ok {
		t.Fatal("private topic participant must see the run")
	}
	chenToken, _ := env.registerUser("chen@example.dev", "陈夏")
	env.invite(linToken, workspaceID, "chen@example.dev", "member", chenToken)
	if ok, _ := visibility.Visible(ctx, workspaceID, "run-private", "00000000-0000-0000-0000-000000000000"); ok {
		t.Fatal("unknown user must not see a private run")
	}
	if ok, _ := visibility.Visible(ctx, workspaceID, "run-unknown", linID); ok {
		t.Fatal("unknown run must not be treated as visible")
	}
	unwired := env.topics.NewRunVisibility(nil)
	if ok, _ := unwired.Visible(ctx, workspaceID, "run-public", linID); ok {
		t.Fatal("visibility without a run resolver must not fabricate access")
	}
}

// A person speaking again resumes a topic that was finished or waiting; a cancelled topic keeps
// its status until someone reopens it on purpose, and automation posts do not count as a reply.
func TestStatusResumesWhenPeopleSpeakAgain(t *testing.T) {
	env := newT07Env(t)
	ctx := context.Background()

	linToken, linID := env.registerUser("lin@example.dev", "林澈")
	workspaceID := env.createWorkspace(linToken, "状态回退")
	machineID := env.seedT07Machine(workspaceID)
	agentA := env.createAgent(linToken, workspaceID, machineID, "助手甲", "private",
		[]string{"collab.topic.message", "collab.topic.manage"})

	created := env.createTopic(linToken, workspaceID, t07TopicBody("状态随发言回退", "private", "directed", []string{agentA}))
	expectStatus(t, created, http.StatusCreated, "create status topic")
	topicID := str(created.body, "id")

	setStatus := func(status string) {
		t.Helper()
		current := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, linToken, nil)
		expectStatus(t, current, http.StatusOK, "read topic before status change")
		patched := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID,
			linToken, map[string]any{"status": status},
			map[string]string{"If-Match": itoa(int(current.body["version"].(float64)))})
		expectStatus(t, patched, http.StatusOK, "set status "+status)
	}
	statusOf := func() string {
		t.Helper()
		current := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, linToken, nil)
		expectStatus(t, current, http.StatusOK, "read topic")
		return str(current.body, "status")
	}
	post := func(body string, mentions []string) {
		t.Helper()
		message := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages",
			linToken, map[string]any{"body_format": "markdown", "body": body, "mentions": mentions})
		expectStatus(t, message, http.StatusOK, "post "+body)
	}

	// A follow-up that queues no agent work waits in todo instead of claiming progress.
	setStatus("done")
	post("还有一点补充", nil)
	if got := statusOf(); got != "todo" {
		t.Fatalf("done topic after a plain follow-up = %s, want todo", got)
	}

	// A follow-up that wakes an agent is in progress right away.
	setStatus("done")
	post("继续处理", []string{agentA})
	if got := statusOf(); got != "in_progress" {
		t.Fatalf("done topic after queued work = %s, want in_progress", got)
	}

	// Answering a waiting agent resumes the task the same way.
	setStatus("awaiting_feedback")
	post("这是回答", nil)
	if got := statusOf(); got != "todo" {
		t.Fatalf("waiting topic after a plain answer = %s, want todo", got)
	}
	setStatus("awaiting_feedback")
	post("按这个方向继续", []string{agentA})
	if got := statusOf(); got != "in_progress" {
		t.Fatalf("waiting topic after queued work = %s, want in_progress", got)
	}

	// Automation posting into the topic is not a person replying.
	setStatus("done")
	if _, err := env.topics.PostMessage(ctx, workspaceID, topicID, topic.UserActor(linID), topic.MessageInput{
		BodyFormat: "markdown", Body: "自动巡检完成", Mentions: []string{agentA},
		Meta: map[string]any{"automation_run_id": uuid.NewString()},
	}, identityMeta()); err != nil {
		t.Fatalf("post automation message: %v", err)
	}
	if got := statusOf(); got != "done" {
		t.Fatalf("automation post changed status to %s, want done", got)
	}

	// Cancellation is deliberate: a follow-up does not bring the topic back by itself.
	setStatus("cancelled")
	post("取消后又说一句", []string{agentA})
	if got := statusOf(); got != "cancelled" {
		t.Fatalf("cancelled topic after a follow-up = %s, want cancelled", got)
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 8)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
