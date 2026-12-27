package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
	"log/slog"
	"net/http/httptest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/store"
)

const t05Schema = "podgents_t05_it"

type t05Env struct {
	*t07Env
	runs     *run.Service
	machines *machine.Service
}

func newT05Env(t *testing.T) *t05Env {
	t.Helper()
	return newT05EnvWithSchema(t, t05Schema)
}

// newT05EnvWithSchema lets one test use a separate schema so cases do not DROP each other.
func newT05EnvWithSchema(t *testing.T, schema string) *t05Env {
	t.Helper()
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+schema)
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
	cfg.Limits.RunHeartbeatTimeout = 45 * time.Second
	cfg.Limits.RunRetryMaxAttempts = 2

	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	filesDir := t.TempDir()
	fileService, err := file.New(pool, filesDir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	skillService := skill.New(pool)
	agentService := agent.New(pool, secretVault, skillService,
		&events.Publisher{Journal: db, Hub: events.NewHub()},
		agent.Options{ElevationTTL: cfg.Agent.ElevationTTL, Logger: logger})
	topicService := topic.New(pool, agentService, &events.Publisher{Journal: db, Hub: events.NewHub()},
		topic.Options{Logger: logger})
	runService := run.New(pool, topicService, agentService, &events.Publisher{Journal: db, Hub: events.NewHub()},
		run.Options{
			Logger: logger, RetryMaxAttempts: cfg.Limits.RunRetryMaxAttempts,
			HeartbeatTimeout:    cfg.Limits.RunHeartbeatTimeout,
			ReconcileTimeout:    cfg.Limits.RunReconcileTimeout,
			ContextBudgetTokens: cfg.Limits.RunContextBudgetTokens,
			RetryBackoffBase:    time.Nanosecond, // Retry claims in this fixture are immediate.
		})
	agentService.SetRunVisibility(topicService.NewRunVisibility(runService))
	machineService := machine.New(pool, machine.Options{Installer: testInstaller(t, cfg)})

	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{}, run.Reaper{})
	reapers.MarkPending("clusters", "applications")
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Connections = connection.New(pool, secretVault)
	server.Files = fileService
	server.Fields = field.New(pool)
	server.Machines = machineService
	server.Agents = agentService
	server.Skills = skillService
	server.Topics = topicService
	server.Runs = runService
	server.FileVisibility = topicService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	server.Mailer = &captureMailer{}
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t05Env{
		t07Env: &t07Env{
			t02Env: &t02Env{t: t, server: httpServer, pool: pool, store: db,
				identity: identityService, filesDir: filesDir, logs: logBuffer},
			agents: agentService,
			topics: topicService,
		},
		runs:     runService,
		machines: machineService,
	}
}

// enrollMachine exchanges a real connect token for machine credentials, then reports capacity and the tool matrix.
func (e *t05Env) enrollMachine(token, workspaceID string, capacity int) (string, string) {
	e.t.Helper()
	connect := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens", token, nil)
	expectStatus(e.t, connect, http.StatusCreated, "create connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "mac-studio", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0", "capacity": capacity,
	})
	expectStatus(e.t, enrolled, http.StatusCreated, "enroll machine")
	machineID, machineToken := str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
	yes := true
	heartbeat := e.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": capacity,
		"tools": []map[string]any{{
			"tool": "claude-code", "installed": true, "version": "2.1.0",
			"authenticated": yes, "version_supported": yes,
			"capabilities": []map[string]any{
				{"name": "append_input", "status": "supported"},
				{"name": "resume_session", "status": "supported"},
				{"name": "tool_events", "status": "supported"},
				{"name": "usage_report", "status": "supported"},
				{"name": "model_select", "status": "supported"},
				{"name": "mcp", "status": "supported"},
				{"name": "skills", "status": "supported"},
			},
		}},
	})
	expectStatus(e.t, heartbeat, http.StatusOK, "machine heartbeat")
	return machineID, machineToken
}

func (e *t05Env) createRunAgent(token, workspaceID, machineID, name string) string {
	e.t.Helper()
	body := agentBody(machineID, name, "public", "claude-code")
	body["role_prompt"] = "你是" + name + "，负责处理话题里的工作。"
	created := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", token, body)
	expectStatus(e.t, created, http.StatusCreated, "create agent "+name)
	agentID := str(created.body, "id")
	// Permissions follow the user: the creator grants themselves the release permission.
	granted := e.request(http.MethodPut,
		"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", token,
		map[string]any{"permission_points": []string{string(v1.PermAppRelease)}})
	expectStatus(e.t, granted, http.StatusOK, "grant own permissions on "+name)
	return agentID
}

func (e *t05Env) createMentionTopic(token, workspaceID, agentID, title, body string) map[string]any {
	e.t.Helper()
	created := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": title, "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": body, "mentions": []string{agentID},
		},
	})
	expectStatus(e.t, created, http.StatusCreated, "create topic "+title)
	return created.body
}

func (e *t05Env) postMention(token, workspaceID, topicID, agentID, body string) map[string]any {
	e.t.Helper()
	posted := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", token, map[string]any{
		"body_format": "markdown", "body": body, "mentions": []string{agentID},
	})
	expectStatus(e.t, posted, http.StatusOK, "post message")
	return posted.body
}

func (e *t05Env) claim(machineToken string) map[string]any {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-test-1",
	})
	expectStatus(e.t, resp, http.StatusOK, "claim run")
	return resp.body
}

func (e *t05Env) startRun(machineToken, runID, attemptID string, body map[string]any) response {
	e.t.Helper()
	payload := map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"tool": "claude-code", "tool_version": "2.1.0", "model": "claude-sonnet-4-5",
	}
	for key, value := range body {
		payload[key] = value
	}
	return e.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/started", machineToken, payload)
}

func (e *t05Env) reportResult(machineToken, runID string, body map[string]any) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/result", machineToken, body)
}

func (e *t05Env) runDetail(token, workspaceID, runID string) map[string]any {
	e.t.Helper()
	resp := e.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID, token, nil)
	expectStatus(e.t, resp, http.StatusOK, "get run")
	return resp.body
}

func leaseOf(t *testing.T, body map[string]any, label string) map[string]any {
	t.Helper()
	lease, ok := body["lease"].(map[string]any)
	if !ok || lease == nil {
		t.Fatalf("%s: expected lease, got %s", label, mustJSON(body))
	}
	return lease
}

func mustJSON(value any) string {
	payload, _ := json.Marshal(value)
	return string(payload)
}

func dirRef(workspaceID, topicID, agentID string) string {
	return workspaceID + "/topics/" + topicID + "/agents/" + agentID + "/apps/demo"
}

func (e *t05Env) reportProgress(machineToken, runID, attemptID, instance, phase, toolName string) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/progress", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": instance, "phase": phase,
		"tool_call_id": "call-1", "tool_name": toolName, "summary_key": "tool.call.started",
		"elapsed_ms": 37,
	})
}

// TestSchedulingCapacityInputsAndResult covers same-topic/same-agent serialization,
// capacity queueing, mid-run input, result persistence, and traceable details.
func TestSchedulingCapacityInputsAndResult(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentA := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	agentB := env.createRunAgent(linToken, workspaceID, machineID, "构建助手")

	topicA := env.createMentionTopic(linToken, workspaceID, agentA, "发布计划", "请给出发布步骤")
	topicAID := str(topicA, "id")
	roundID := str(topicA["round"].(map[string]any), "id")

	// Claim: serial plus capacity 1 yields only one lease for A.
	lease := leaseOf(t, env.claim(machineToken), "first claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	if str(lease, "agent_id") != agentA || str(lease, "topic_id") != topicAID {
		t.Fatalf("lease bound to wrong work: %s", mustJSON(lease))
	}
	if str(lease, "prompt_prefix") == "" || str(lease, "prompt_prefix_hash") == "" {
		t.Fatal("lease must carry a stable prompt prefix and hash")
	}
	execution := lease["execution"].(map[string]any)
	if str(execution, "role_prompt") == "" {
		t.Fatal("lease must carry the effective execution config")
	}
	noWork := env.claim(machineToken)
	if noWork["lease"] != nil || noWork["reason"] != "capacity" {
		t.Fatalf("capacity=1 must not hand out a second lease: %s", mustJSON(noWork))
	}

	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicAID, agentA),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	// Follow-up input goes to the current run and is delivered as "appended" per machine capability.
	follow := env.postMention(linToken, workspaceID, topicAID, agentA, "补充：先说明回滚方案")
	followID := str(follow, "id")
	if round := str(follow, "round_id"); round != roundID {
		t.Fatalf("follow-up must stay in the same round, got %s want %s", round, roundID)
	}
	env.claim(machineToken) // Triggers input delivery; no new lease while capacity is full
	inputsResp := env.request(http.MethodGet, "/api/v1/machines/runs/"+runID+"/inputs", machineToken, nil)
	expectStatus(t, inputsResp, http.StatusOK, "list inputs")
	var inputs []map[string]any
	if err := json.Unmarshal(inputsResp.raw, &inputs); err != nil {
		t.Fatalf("decode inputs: %v (%s)", err, inputsResp.raw)
	}
	if len(inputs) != 1 || str(inputs[0], "message_id") != followID || str(inputs[0], "mode") != "appended" {
		t.Fatalf("input not delivered as appended: %s", inputsResp.raw)
	}
	workID := str(inputs[0], "id")
	consumed := env.request(http.MethodPost,
		"/api/v1/machines/runs/"+runID+"/inputs/"+workID+"/consumed", machineToken, nil)
	expectStatus(t, consumed, http.StatusAccepted, "consume input")
	workItems := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicAID+"/work-items", linToken, nil)
	expectStatus(t, workItems, http.StatusOK, "list work items")
	var items []map[string]any
	if err := json.Unmarshal(workItems.raw, &items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if str(item, "id") == workID && str(item, "state") != "completed" {
			t.Fatalf("consumed input work item state = %s, want completed", str(item, "state"))
		}
	}

	// Persist result: visible reply, final run state, and usage.
	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 1200,
		"reply": map[string]any{"body_format": "markdown", "body": "发布步骤：1. 预检 2. 灰度 3. 回滚"},
		"usage": map[string]any{"input_tokens": 120, "output_tokens": 60, "completeness": "complete"},
	})
	expectStatus(t, result, http.StatusOK, "report result")
	if str(result.body, "state") != "succeeded" || str(result.body, "result_message_id") == "" {
		t.Fatalf("result not persisted: %s", result.raw)
	}
	duplicate := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 1200,
		"reply": map[string]any{"body_format": "markdown", "body": "发布步骤：1. 预检 2. 灰度 3. 回滚"},
	})
	expectStatus(t, duplicate, http.StatusOK, "duplicate result")
	if duplicate.body["duplicate"] != true {
		t.Fatalf("duplicate result must be flagged: %s", duplicate.raw)
	}
	detail := env.runDetail(linToken, workspaceID, runID)
	if str(detail, "state") != "succeeded" || str(detail, "trigger") != "mention" {
		t.Fatalf("run detail missing final state/trigger: %s", mustJSON(detail))
	}
	attempts := detail["attempts"].([]any)
	if len(attempts) != 1 {
		t.Fatalf("attempts = %d, want 1", len(attempts))
	}
	first := attempts[0].(map[string]any)
	if str(first, "session_reuse") != "new" || str(first, "dir_reuse") != "new" {
		t.Fatalf("attempt must record session/dir reuse independently: %s", mustJSON(first))
	}
	if detail["usage"] == nil {
		t.Fatal("run detail must expose usage")
	}

	// Another agent's work is not blocked by A's run; it can be claimed after capacity frees up.
	topicB := env.createMentionTopic(linToken, workspaceID, agentB, "构建计划", "请给出构建步骤")
	next := leaseOf(t, env.claim(machineToken), "second agent claim")
	if str(next, "agent_id") != agentB || str(next, "topic_id") != str(topicB, "id") {
		t.Fatalf("next lease bound to wrong agent: %s", mustJSON(next))
	}

	// Finish B's lease first so capacity 1 does not block A's next run.
	startedB := env.startRun(machineToken, str(next, "run_id"), str(next, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, str(topicB, "id"), agentB),
	})
	expectStatus(t, startedB, http.StatusOK, "start agent B run")
	finishedB := env.reportResult(machineToken, str(next, "run_id"), map[string]any{
		"attempt_id": str(next, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 100,
	})
	expectStatus(t, finishedB, http.StatusOK, "finish agent B run")

	// Unchanged agent config keeps the stable prefix byte-for-byte identical, even across topics.
	topicA2 := env.createMentionTopic(linToken, workspaceID, agentA, "第二次发布", "请再给出发布步骤")
	second := leaseOf(t, env.claim(machineToken), "same agent next run")
	if str(second, "prompt_prefix") != str(lease, "prompt_prefix") ||
		str(second, "prompt_prefix_hash") != str(lease, "prompt_prefix_hash") {
		t.Fatalf("stable prompt prefix must not change between runs of the same config")
	}
	if str(second, "topic_id") != str(topicA2, "id") {
		t.Fatalf("second agent A lease bound to wrong topic")
	}
}

// TestContextBudgetTrimsHistory covers trimming long history over budget while
// disclosing sources; the latest message and pending inputs are still included.
func TestContextBudgetTrimsHistory(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	// Build long history without triggering, mention the agent only last; the work-item watermark covers all history.
	createdTopic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", linToken, map[string]any{
		"title": "长历史", "visibility": "public", "mode": "directed",
		"participants":  []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{"body_format": "markdown", "body": "第一条：背景"},
	})
	expectStatus(t, createdTopic, http.StatusCreated, "create long-history topic")
	topicID := str(createdTopic.body, "id")
	roundID := str(createdTopic.body["round"].(map[string]any), "id")
	longBody := strings.Repeat("历史细节", 120)
	for index := 0; index < 12; index++ {
		posted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", linToken, map[string]any{
			"body_format": "markdown", "body": longBody,
		})
		expectStatus(t, posted, http.StatusOK, "post history")
	}
	latest := env.postMention(linToken, workspaceID, topicID, agentID, "最新关键变更：请据此回答")

	credential, err := env.machines.Authenticate(context.Background(), machineToken)
	if err != nil {
		t.Fatalf("authenticate machine: %v", err)
	}
	// Assemble the same run with a smaller budget to verify trimming and source disclosure.
	compact := run.New(env.pool, env.topics, env.agents,
		&events.Publisher{Journal: env.store, Hub: events.NewHub()},
		run.Options{ContextBudgetTokens: 500, HeartbeatTimeout: time.Minute})
	response, err := compact.Claim(context.Background(), credential, v1.RunClaimRequest{DaemonInstance: "daemon-budget"})
	if err != nil {
		t.Fatalf("claim with small budget: %v", err)
	}
	if response.Lease == nil {
		t.Fatalf("expected a lease, got %s", mustJSON(response))
	}
	trimmed, _ := response.Lease.TrimmedMessages, 0
	if trimmed == 0 {
		t.Fatalf("long history must be trimmed at a 500-token budget: %s", mustJSON(response.Lease))
	}
	if len(response.Lease.Sources) == 0 {
		t.Fatal("sources must be retained after trimming")
	}
	if !strings.Contains(response.Lease.DynamicContext, "最新关键变更") {
		t.Fatal("the newest message must never be trimmed away")
	}
	if !strings.Contains(response.Lease.DynamicContext, "上下文按预算裁剪") {
		t.Fatal("trimming must be disclosed in the dynamic context")
	}
	if str(latest, "round_id") != roundID {
		t.Fatal("history messages must stay in the same round")
	}
}

// TestRecoveryAttemptsAndLateReports covers bounded retries, late-report isolation,
// no rerun after disconnect, session/directory validation, and config versions.
func TestRecoveryAttemptsAndLateReports(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "发布计划", "请给出发布步骤")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, firstAttempt := str(lease, "run_id"), str(lease, "attempt_id")

	// Session validation: claiming "resumed" without history must be rejected, not silently accepted.
	resumed := env.startRun(machineToken, runID, firstAttempt, map[string]any{
		"session_reuse": "resumed", "session_ref": "sess-1", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectCode(t, resumed, "session_unavailable", "resume without recorded session")

	started := env.startRun(machineToken, runID, firstAttempt, map[string]any{
		"session_reuse": "new", "session_ref": "sess-1", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start first attempt")

	// Retryable failure: the run returns to the queue and the old attempt is kept.
	failed := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": firstAttempt, "daemon_instance": "daemon-test-1", "state": "failed",
		"duration_ms": 800,
		"failure":     map[string]any{"stage": "tool", "code": "timeout", "retryable": true},
	})
	expectStatus(t, failed, http.StatusOK, "report retryable failure")
	if str(failed.body, "state") != "queued" {
		t.Fatalf("attempt result state = %s, want queued", str(failed.body, "state"))
	}
	retried := leaseOf(t, env.claim(machineToken), "retry claim")
	if str(retried, "run_id") != runID || str(retried, "attempt_id") == firstAttempt {
		t.Fatalf("retry must keep the run and create a new attempt: %s", mustJSON(retried))
	}
	secondAttempt := str(retried, "attempt_id")
	// The second attempt uses rebuilt session and directory, so it must disclose the gap.
	rebuildDenied := env.startRun(machineToken, runID, secondAttempt, map[string]any{
		"session_reuse": "rebuilt", "session_ref": "sess-2", "dir_reuse": "recreated",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectCode(t, rebuildDenied, "invalid_argument", "rebuild without context gap")
	restarted := env.startRun(machineToken, runID, secondAttempt, map[string]any{
		"session_reuse": "rebuilt", "session_ref": "sess-2", "dir_reuse": "recreated",
		"dir_ref":     dirRef(workspaceID, topicID, agentID),
		"context_gap": "会话损坏，已重建背景；工作目录缺失，已按原目录重建",
	})
	expectStatus(t, restarted, http.StatusOK, "start rebuilt attempt")

	// Late success from the old attempt is rejected and does not overwrite the new attempt.
	late := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": firstAttempt, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 900,
		"reply": map[string]any{"body_format": "markdown", "body": "旧尝试的迟到结果"},
	})
	expectCode(t, late, "attempt_superseded", "late report from superseded attempt")

	// Disconnect: after a started attempt's lease expires it enters waiting/reconciling and is not rerun automatically.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() - interval '1 minute'
		WHERE id = $1`, secondAttempt); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runs.ReapWorkspace(context.Background(), workspaceID); err != nil {
		t.Fatalf("reap expired lease: %v", err)
	}
	waiting := env.runDetail(linToken, workspaceID, runID)
	if str(waiting, "state") != "waiting" || str(waiting, "waiting_reason") != "reconciling" {
		t.Fatalf("expired started attempt must wait for reconciliation, got %s", mustJSON(waiting))
	}
	queue := env.claim(machineToken)
	// A reconciling run holds capacity and is not rerun in parallel.
	if queue["lease"] != nil {
		t.Fatalf("reconciling run must not be re-executed: %s", mustJSON(queue))
	}
	reconcile := env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/reconcile", machineToken, map[string]any{
		"attempt_id": secondAttempt, "daemon_instance": "daemon-test-1",
		"process_state": "running", "local_result": false,
	})
	expectStatus(t, reconcile, http.StatusOK, "reconcile running process")
	if str(reconcile.body, "action") != "continue" {
		t.Fatalf("reconcile action = %s, want continue", str(reconcile.body, "action"))
	}

	// Unknown result: terminal state "unknown", no automatic retry, no visible reply.
	unknown := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": secondAttempt, "daemon_instance": "daemon-test-1", "state": "unknown",
		"duration_ms": 2000,
		"failure":     map[string]any{"stage": "tool", "retryable": false},
	})
	expectStatus(t, unknown, http.StatusOK, "report unknown")
	if str(unknown.body, "state") != "unknown" {
		t.Fatalf("unknown result state = %s", str(unknown.body, "state"))
	}
	final := env.runDetail(linToken, workspaceID, runID)
	if str(final, "state") != "unknown" {
		t.Fatalf("run must stay unknown, got %s", mustJSON(final))
	}
	if queueAfter := env.claim(machineToken); queueAfter["lease"] != nil {
		t.Fatalf("unknown run must not be retried automatically: %s", mustJSON(queueAfter))
	}
	attempts := final["attempts"].([]any)
	if len(attempts) != 2 {
		t.Fatalf("attempts = %d, want 2 (attempt chain preserved)", len(attempts))
	}
	first := attempts[0].(map[string]any)
	lateReports, _ := first["late_reports"].(float64)
	if str(first, "state") != "failed" || lateReports < 1 {
		t.Fatalf("superseded attempt must keep its failure and late report evidence: %s", mustJSON(first))
	}
	if str(first, "context_gap") != "" {
		t.Fatalf("first attempt must not carry a context gap: %s", mustJSON(first))
	}
	second := attempts[1].(map[string]any)
	if str(second, "context_gap") == "" {
		t.Fatalf("rebuilt attempt must disclose the context gap: %s", mustJSON(second))
	}
}

// TestToolAuthorizationAndAgentConfigVersion covers real-time tool authorization by
// latest personal grants; revocation applies immediately, and config version only affects the next run.
func TestToolAuthorizationAndAgentConfigVersion(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "发布计划", "请发布")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")
	if version := int(lease["config_version"].(float64)); version != 1 {
		t.Fatalf("lease config version = %d, want 1", version)
	}

	// Config includes app.release.deploy, so allow it directly.
	allowed := env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/tool-requests", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"permission_point": "app.release.deploy", "app_id": "app-demo", "target": "app:demo",
	})
	expectStatus(t, allowed, http.StatusOK, "tool request allowed")
	if allowed.body["allowed"] != true {
		t.Fatalf("expected allowed tool request: %s", allowed.raw)
	}

	// Clearing own grants: tool descriptions in the old session do not authorize; later requests are rejected immediately.
	// A missing elevatable point asks for a one-time approval instead of being hard-rejected.
	revoked := env.request(http.MethodPut,
		"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", linToken,
		map[string]any{"permission_points": []string{}})
	expectStatus(t, revoked, http.StatusOK, "revoke permission")
	afterRevoke := env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/tool-requests", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"permission_point": "app.release.deploy", "app_id": "app-demo", "target": "app:demo",
		"params": map[string]any{"env": "prod"}, "summary_key": "operation.deploy",
	})
	expectStatus(t, afterRevoke, http.StatusOK, "tool request after revoke")
	if afterRevoke.body["allowed"] != false {
		t.Fatalf("revoked grant must not be allowed: %s", afterRevoke.raw)
	}
	operation, _ := afterRevoke.body["operation"].(map[string]any)
	if operation == nil || operation["state"] != "requested" {
		t.Fatalf("revoked elevatable grant must create an elevation request: %s", afterRevoke.raw)
	}

	// Save a new config version (execution surface change): in-flight runs keep the start version; the next run reads the new version.
	updated := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID, linToken,
		map[string]any{
			"name": "发布助手", "visibility": "public", "machine_id": machineID, "tool": "claude-code",
			"model": "claude-sonnet-4-5", "role_prompt": "你是发布助手 v2", "work_dir": "apps/demo",
		})
	expectStatus(t, updated, http.StatusOK, "save new config version")

	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "no_reply", "duration_ms": 500,
	})
	expectStatus(t, result, http.StatusOK, "finish run")
	ops := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/operations", linToken, nil)
	expectStatus(t, ops, http.StatusOK, "list operations")
	var operations []map[string]any
	if err := json.Unmarshal(ops.raw, &operations); err != nil {
		t.Fatal(err)
	}
	if len(operations) != 1 || operations[0]["state"] != "voided" {
		t.Fatalf("ended run must void the pending elevation request: %s", ops.raw)
	}

	topic2 := env.createMentionTopic(linToken, workspaceID, agentID, "再次发布", "请再次发布")
	next := leaseOf(t, env.claim(machineToken), "next run claim")
	if int(next["config_version"].(float64)) != 2 {
		t.Fatalf("new run must use the latest config version, got %v", next["config_version"])
	}
	if str(next, "topic_id") != str(topic2, "id") {
		t.Fatalf("next lease bound to wrong topic")
	}
}

// TestWorkspaceDeletionBlocksInFlightRuns checks that in-flight runs block workspace deletion.
func TestWorkspaceDeletionBlocksInFlightRuns(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "发布计划", "请发布")
	topicID := str(topic, "id")
	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	impact := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/deletion-impact", linToken, nil)
	expectStatus(t, impact, http.StatusOK, "deletion impact")
	blockers := impact.body["blockers"].([]any)
	found := false
	for _, blocker := range blockers {
		if str(blocker.(map[string]any), "reason") == "in_flight_runs" {
			found = true
		}
	}
	if !found {
		t.Fatalf("in-flight run must block workspace deletion: %s", impact.raw)
	}
	deleted := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, linToken,
		map[string]any{"confirm_name": "甲空间"})
	expectCode(t, deleted, "workspace_delete_blocked", "delete workspace with in-flight run")
	_ = uuid.Nil
	_ = v1.RunQueued
}

// TestEndedRoundDoesNotAppendToOldRun checks that input after ending a round enters
// the new round queue instead of the old run; the new run starts after the old one ends.
func TestEndedRoundDoesNotAppendToOldRun(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "发布计划", "请给出发布步骤")
	topicID := str(topic, "id")
	roundID := str(topic["round"].(map[string]any), "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	ended := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/rounds/"+roundID+"/end", linToken, nil)
	expectStatus(t, ended, http.StatusAccepted, "end round")

	follow := env.postMention(linToken, workspaceID, topicID, agentID, "新轮：请继续补充")
	newRound := str(follow, "round_id")
	if newRound == roundID {
		t.Fatal("message after ending the round must open a new round")
	}
	if body := env.claim(machineToken); body["lease"] != nil {
		t.Fatalf("same topic+agent must stay serial even with capacity: %s", mustJSON(body))
	}
	inputsResp := env.request(http.MethodGet, "/api/v1/machines/runs/"+runID+"/inputs", machineToken, nil)
	expectStatus(t, inputsResp, http.StatusOK, "list inputs")
	var inputs []map[string]any
	if err := json.Unmarshal(inputsResp.raw, &inputs); err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 0 {
		t.Fatalf("new-round input must not be appended to the old run: %s", inputsResp.raw)
	}

	finished := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "no_reply", "duration_ms": 100,
	})
	expectStatus(t, finished, http.StatusOK, "finish old run")
	next := leaseOf(t, env.claim(machineToken), "claim next round")
	if str(next, "run_id") == runID || str(next, "round_id") != newRound {
		t.Fatalf("new round must get its own run: %s", mustJSON(next))
	}
}

// TestProgressRequiresExecutorIdentity checks that progress from the correct executor instance
// succeeds with a traceable run.progress event; wrong instances and superseded attempts are rejected,
// and late progress does not change run state.
func TestProgressRequiresExecutorIdentity(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "进度回报", "请给出发布步骤")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, firstAttempt := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, firstAttempt, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	// Correct instance: progress succeeds and the event traces the run, agent, attempt, and tool call.
	ok := env.reportProgress(machineToken, runID, firstAttempt, "daemon-test-1", "tool_call", "Bash")
	expectStatus(t, ok, http.StatusAccepted, "progress from current executor")
	var subjectJSON, payloadJSON []byte
	if err := env.pool.QueryRow(context.Background(), `
		SELECT subject, payload FROM event_journal
		WHERE workspace_id = $1 AND type = 'run.progress'
		ORDER BY sequence DESC LIMIT 1`, workspaceID).Scan(&subjectJSON, &payloadJSON); err != nil {
		t.Fatalf("read run.progress event: %v", err)
	}
	var subject map[string]any
	var payload map[string]any
	if err := json.Unmarshal(subjectJSON, &subject); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payloadJSON, &payload); err != nil {
		t.Fatal(err)
	}
	if subject["run_id"] != runID || subject["agent_id"] != agentID || subject["attempt_id"] != firstAttempt {
		t.Fatalf("run.progress subject not traceable: %s", subjectJSON)
	}
	if payload["phase"] != "tool_call" || payload["tool_name"] != "Bash" || payload["summary_key"] != "tool.call.started" {
		t.Fatalf("run.progress payload mismatch: %s", payloadJSON)
	}

	// Wrong instance: reject with an executor mismatch and write no progress event.
	wrong := env.reportProgress(machineToken, runID, firstAttempt, "daemon-other", "thinking", "")
	expectStatus(t, wrong, http.StatusForbidden, "progress from wrong executor")
	expectCode(t, wrong, "forbidden", "progress from wrong executor")
	details, _ := wrong.body["error"].(map[string]any)["details"].(map[string]any)
	if str(details, "reason") != "attempt_executor_mismatch" {
		t.Fatalf("wrong executor reason = %v, want attempt_executor_mismatch", details)
	}
	var progressCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM event_journal WHERE workspace_id = $1 AND type = 'run.progress'`,
		workspaceID).Scan(&progressCount); err != nil {
		t.Fatal(err)
	}
	if progressCount != 1 {
		t.Fatalf("rejected progress must not emit an event, count = %d", progressCount)
	}

	// After a new attempt is created, progress from the old attempt is rejected as late and does not overwrite the new attempt.
	failed := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": firstAttempt, "daemon_instance": "daemon-test-1", "state": "failed",
		"duration_ms": 500,
		"failure":     map[string]any{"stage": "tool", "code": "timeout", "retryable": true},
	})
	expectStatus(t, failed, http.StatusOK, "report retryable failure")
	retried := leaseOf(t, env.claim(machineToken), "retry claim")
	secondAttempt := str(retried, "attempt_id")
	if secondAttempt == firstAttempt {
		t.Fatal("retry must create a new attempt")
	}
	late := env.reportProgress(machineToken, runID, firstAttempt, "daemon-test-1", "thinking", "")
	expectCode(t, late, "attempt_superseded", "progress from superseded attempt")
	current := env.reportProgress(machineToken, runID, secondAttempt, "daemon-test-1", "tool_result", "Bash")
	expectStatus(t, current, http.StatusAccepted, "progress from current retry attempt")

	detail := env.runDetail(linToken, workspaceID, runID)
	attempts := detail["attempts"].([]any)
	lateReports, _ := attempts[0].(map[string]any)["late_reports"].(float64)
	if lateReports < 1 {
		t.Fatalf("superseded attempt must record late progress evidence: %s", mustJSON(attempts[0]))
	}
}

// TestLeaseRenewRevivesLapsedAttempt checks that a renewal arriving after lease expiry
// still succeeds and returns the run to running when the attempt is current and the run is open.
// The lease is a liveness hint, not an ownership lock.
func TestLeaseRenewRevivesLapsedAttempt(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("renew@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "续租空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "发布计划", "请给出发布步骤")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "session_ref": "sess-1", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start attempt")

	// The lease has expired (the control plane was unreachable) but the run is still open.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() - interval '1 minute',
		       last_heartbeat_at = now() - interval '1 minute' WHERE id = $1`,
		attemptID); err != nil {
		t.Fatal(err)
	}

	renewed := env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/lease", machineToken,
		map[string]any{"attempt_id": attemptID, "daemon_instance": "daemon-test-1"})
	expectStatus(t, renewed, http.StatusOK, "renew a lapsed but still-current attempt")
	if str(renewed.body, "run_state") != "running" {
		t.Fatalf("续租后运行必须回到 running，got %s", mustJSON(renewed.body))
	}

	// Progress after revival must be accepted normally.
	progress := env.reportProgress(machineToken, runID, attemptID, "daemon-test-1", "tool_call", "Bash")
	expectStatus(t, progress, http.StatusAccepted, "progress after revived lease")

	reported := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "session_ref": "sess-1",
		"reply":        map[string]any{"body_format": "markdown", "body": "步骤如上"},
		"file_changes": map[string]any{"items": []any{}},
	})
	expectStatus(t, reported, http.StatusOK, "report result after revived lease")
	if detail := env.runDetail(linToken, workspaceID, runID); str(detail, "state") != "succeeded" {
		t.Fatalf("运行必须正常完成，got %s", mustJSON(detail))
	}
}

// TestReconcileTimeoutRequeuesRunInsteadOfLosingIt checks closure after executor loss:
// an expired started attempt enters waiting/reconciling and holds capacity; if the executor
// returns within limits.run_reconcile_timeout it continues (see RenewLease/Reconcile);
// after that window the run closes as unknown but is requeued within the retry budget,
// and the next claim resumes it on the same session; when the budget is exhausted it becomes
// terminal while keeping a manual continue entry point.
func TestReconcileTimeoutRequeuesRunInsteadOfLosingIt(t *testing.T) {
	// Uses the same test schema as the other run scheduling cases.
	env := newT05Env(t)
	linToken, _ := env.registerUser("reconcile@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "对账空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "发布计划", "请给出发布步骤")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "session_ref": "sess-1", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start attempt")

	// Expired lease -> waiting/reconciling while still holding capacity (the process may still be running).
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`,
		attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runs.ReapWorkspace(context.Background(), workspaceID); err != nil {
		t.Fatalf("reap expired lease: %v", err)
	}
	if waiting := env.runDetail(linToken, workspaceID, runID); str(waiting, "state") != "waiting" {
		t.Fatalf("run must wait for reconciliation, got %s", mustJSON(waiting))
	}
	if occupied := env.claim(machineToken); occupied["lease"] != nil {
		t.Fatalf("reconciling run must hold capacity: %s", mustJSON(occupied))
	}

	// No reconciliation after the window -> unknown result and requeue, not terminal.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE runs SET updated_at = now() - interval '2 hours' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runs.ReapWorkspace(context.Background(), workspaceID); err != nil {
		t.Fatalf("reap stale reconcile: %v", err)
	}
	requeued := env.runDetail(linToken, workspaceID, runID)
	if str(requeued, "state") != "queued" {
		t.Fatalf("结果不明的运行必须重新排队，got %s", mustJSON(requeued))
	}
	if str(requeued, "failure_reason") != "reconcile_timeout" || str(requeued, "failure_stage") != "reconcile" {
		t.Fatalf("requeued run must keep the reason: %s", mustJSON(requeued))
	}
	if requeued["retryable"] != true || str(requeued, "continue_key") != "retry_run" {
		t.Fatalf("requeued run must stay retryable: %s", mustJSON(requeued))
	}
	attempts := requeued["attempts"].([]any)
	if len(attempts) != 1 || str(attempts[0].(map[string]any), "state") != "abandoned" {
		t.Fatalf("attempt must be abandoned with the requeue: %s", mustJSON(attempts))
	}

	// Capacity is released and the next claim gets the same run: the task must finish without the user resending it.
	retried := leaseOf(t, env.claim(machineToken), "claim after reconcile timeout")
	if str(retried, "run_id") != runID {
		t.Fatalf("requeued run must be re-claimed, got %s", mustJSON(retried))
	}
	retryAttempt := str(retried, "attempt_id")
	if retryAttempt == attemptID {
		t.Fatal("retry must create a new attempt")
	}
	resumed := env.startRun(machineToken, runID, retryAttempt, map[string]any{
		"session_reuse": "resumed", "session_ref": "sess-1", "dir_reuse": "resumed",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, resumed, http.StatusOK, "start retry attempt on the same session")

	// Retry budget exhausted and still unreconciled -> terminal failure, but keep the manual continue entry point.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE runs SET attempt_count = 99 WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`,
		retryAttempt); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runs.ReapWorkspace(context.Background(), workspaceID); err != nil {
		t.Fatalf("reap retry lease: %v", err)
	}
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE runs SET updated_at = now() - interval '2 hours' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runs.ReapWorkspace(context.Background(), workspaceID); err != nil {
		t.Fatalf("reap stale retry: %v", err)
	}
	closed := env.runDetail(linToken, workspaceID, runID)
	if str(closed, "state") != "failed" || str(closed, "failure_reason") != "reconcile_timeout" {
		t.Fatalf("预算用尽后必须按 reconcile_timeout 收口，got %s", mustJSON(closed))
	}
	if closed["retryable"] != true || str(closed, "continue_key") != "retry_run" {
		t.Fatalf("终态也保留可继续入口：%s", mustJSON(closed))
	}
}

// TestRunStartedRetryAfterLeaseClearedDoesNotPanicAndRestoresLease verifies that retrying /started
// after ReapWorkspace or Reconcile cleared lease_expires_at does not dereference nil and restores
// a valid lease alongside running state.
func TestRunStartedRetryAfterLeaseClearedDoesNotPanicAndRestoresLease(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "发布助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "发布计划", "请给出发布步骤")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	startBody := map[string]any{
		"session_reuse": "new",
		"session_ref":   "sess-1",
		"dir_reuse":     "new",
		"dir_ref":       dirRef(workspaceID, topicID, agentID),
	}
	started := env.startRun(machineToken, runID, attemptID, startBody)
	expectStatus(t, started, http.StatusOK, "initial start")

	// Expire lease and reap: run enters waiting/reconciling and run_attempts.lease_expires_at becomes NULL.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() - interval '1 minute'
		WHERE id = $1`, attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runs.ReapWorkspace(context.Background(), workspaceID); err != nil {
		t.Fatalf("reap expired lease: %v", err)
	}
	var leaseBefore *time.Time
	if err := env.pool.QueryRow(context.Background(), `
		SELECT lease_expires_at FROM run_attempts WHERE id = $1`, attemptID).Scan(&leaseBefore); err != nil {
		t.Fatal(err)
	}
	if leaseBefore != nil {
		t.Fatalf("expected nil lease_expires_at after reap, got %v", leaseBefore)
	}

	// Retrying /started must succeed with a restored future lease instead of panicking on nil LeaseExpiresAt.
	retried := env.startRun(machineToken, runID, attemptID, startBody)
	expectStatus(t, retried, http.StatusOK, "retry start after reap cleared lease")
	if str(retried.body, "run_state") != "running" {
		t.Fatalf("run_state = %q, want running", str(retried.body, "run_state"))
	}
	parsedExpiry, err := time.Parse(time.RFC3339Nano, str(retried.body, "lease_expires_at"))
	if err != nil || !parsedExpiry.After(time.Now().UTC()) {
		t.Fatalf("expected future lease_expires_at in response, got %q (err=%v)", str(retried.body, "lease_expires_at"), err)
	}

	var runState, waitingReason string
	var leaseAfter *time.Time
	if err := env.pool.QueryRow(context.Background(), `
		SELECT r.state, r.waiting_reason, a.lease_expires_at
		FROM runs r JOIN run_attempts a ON a.id = r.current_attempt_id
		WHERE r.id = $1`, runID).Scan(&runState, &waitingReason, &leaseAfter); err != nil {
		t.Fatal(err)
	}
	if runState != "running" || waitingReason != "" || leaseAfter == nil || !leaseAfter.After(time.Now().UTC()) {
		t.Fatalf("inconsistent state after start retry: state=%q waiting_reason=%q lease=%v", runState, waitingReason, leaseAfter)
	}

	// Reconcile(unknown) also clears lease_expires_at to NULL; a subsequent /started retry must still succeed safely.
	reconcile := env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/reconcile", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"process_state": "unknown", "local_result": false,
	})
	expectStatus(t, reconcile, http.StatusOK, "reconcile unknown")
	retriedAgain := env.startRun(machineToken, runID, attemptID, startBody)
	expectStatus(t, retriedAgain, http.StatusOK, "retry start after reconcile unknown cleared lease")

	// Completing the run after recovery must still work cleanly.
	done := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 500,
		"reply": map[string]any{"body_format": "markdown", "body": "已完成发布步骤"},
	})
	expectStatus(t, done, http.StatusOK, "report result after start retry")

	// Start a second run with rebuilt/recreated context_gap and verify retry metadata preservation.
	env.postMention(linToken, workspaceID, topicID, agentID, "补充第二轮发布检查")
	lease2 := leaseOf(t, env.claim(machineToken), "claim second run")
	run2ID, attempt2ID := str(lease2, "run_id"), str(lease2, "attempt_id")
	const originalGap = "会话损坏，已重建背景；工作目录缺失，已重建"
	rebuiltStart := map[string]any{
		"session_reuse": "rebuilt",
		"session_ref":   "sess-2",
		"dir_reuse":     "recreated",
		"dir_ref":       dirRef(workspaceID, topicID, agentID),
		"context_gap":   originalGap,
	}
	expectStatus(t, env.startRun(machineToken, run2ID, attempt2ID, rebuiltStart), http.StatusOK, "start rebuilt run")

	var origStartedAt time.Time
	if err := env.pool.QueryRow(context.Background(), `
		SELECT started_at FROM run_attempts WHERE id = $1`, attempt2ID).Scan(&origStartedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() - interval '1 minute'
		WHERE id = $1`, attempt2ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runs.ReapWorkspace(context.Background(), workspaceID); err != nil {
		t.Fatalf("reap second run lease: %v", err)
	}

	// Retrying with empty context_gap must be rejected and must not wipe the recorded context_gap.
	emptyGapRetry := map[string]any{
		"session_reuse": "rebuilt",
		"session_ref":   "sess-2",
		"dir_reuse":     "recreated",
		"dir_ref":       dirRef(workspaceID, topicID, agentID),
		"context_gap":   "",
	}
	expectCode(t, env.startRun(machineToken, run2ID, attempt2ID, emptyGapRetry), "invalid_argument", "retry with empty context_gap must fail")

	// Retrying with the same start metadata restores lease and running state without altering metadata.
	expectStatus(t, env.startRun(machineToken, run2ID, attempt2ID, rebuiltStart), http.StatusOK, "retry rebuilt start with matching gap")
	var storedGap string
	var storedStartedAt time.Time
	var restoredLease *time.Time
	if err := env.pool.QueryRow(context.Background(), `
		SELECT context_gap, started_at, lease_expires_at FROM run_attempts WHERE id = $1`, attempt2ID).
		Scan(&storedGap, &storedStartedAt, &restoredLease); err != nil {
		t.Fatal(err)
	}
	if storedGap != originalGap {
		t.Fatalf("context_gap = %q, want %q", storedGap, originalGap)
	}
	if !storedStartedAt.Equal(origStartedAt) {
		t.Fatalf("started_at changed on retry: got %v, want %v", storedStartedAt, origStartedAt)
	}
	if restoredLease == nil || !restoredLease.After(time.Now().UTC()) {
		t.Fatalf("expected restored future lease_expires_at, got %v", restoredLease)
	}
}
