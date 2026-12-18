package httpapi_test

import (
	"context"
	"encoding/json"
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
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
	"github.com/podgents/podgents/server/internal/workflow"
)

type triageTestEnv struct {
	*t02Env
	apiServer *httpapi.Server
	agents    *agent.Service
	bots      *bot.Service
	topics    *topic.Service
	runs      *run.Service
	workflows *workflow.Service
	alerting  *alerting.Service
}

func newTriageTestEnv(t *testing.T, schema string) *triageTestEnv {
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
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	pub := &events.Publisher{Journal: db, Hub: events.NewHub()}

	skillService := skill.New(pool)
	agentService := agent.New(pool, secretVault, skillService, pub, agent.Options{
		ElevationTTL: cfg.Agent.ElevationTTL,
		Logger:       logger,
	})
	topicService := topic.New(pool, agentService, pub, topic.Options{Logger: logger})
	runService := run.New(pool, topicService, agentService, pub, run.Options{Logger: logger})
	agentService.SetRunVisibility(topicService.NewRunVisibility(runService))
	botService := bot.New(pool, agentService, topicService, pub, nil, bot.Options{Logger: logger})
	workflowService := workflow.New(pool, topicService, nil, workflow.Options{Logger: logger})
	alertingService := alerting.New(pool, nil, nil, secretVault, logger)

	server := httpapi.New(cfg, db, pub.Hub, auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Files = fileService
	server.Machines = machine.New(pool, machine.Options{})
	server.Agents = agentService
	server.Bots = botService
	server.Skills = skillService
	server.Topics = topicService
	server.Runs = runService
	server.Workflows = workflowService
	server.Alerting = alertingService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	server.Mailer = &captureMailer{}

	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &triageTestEnv{
		t02Env: &t02Env{
			t:        t,
			server:   httpServer,
			pool:     pool,
			store:    db,
			identity: identityService,
			filesDir: filesDir,
			logs:     logBuffer,
		},
		apiServer: server,
		agents:    agentService,
		bots:      botService,
		topics:    topicService,
		runs:      runService,
		workflows: workflowService,
		alerting:  alertingService,
	}
}

func (e *triageTestEnv) registerUser(email, name string) (string, string) {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody(email, "correct horse battery", name))
	expectStatus(e.t, resp, http.StatusCreated, "register "+email)
	return str(resp.body, "token"), str(resp.body["user"].(map[string]any), "id")
}

func (e *triageTestEnv) createWorkspace(token, name string) string {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": name})
	expectStatus(e.t, resp, http.StatusCreated, "create workspace")
	return str(resp.body, "id")
}

func (e *triageTestEnv) invite(token, workspaceID, email, role, targetToken string) {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", token,
		map[string]any{"email": email, "role": role})
	expectStatus(e.t, resp, http.StatusCreated, "invite "+email)
	accepted := e.request(http.MethodPost, "/api/v1/auth/invitations/accept", targetToken,
		map[string]any{"token": str(resp.body, "token")})
	expectStatus(e.t, accepted, http.StatusCreated, "accept "+email)
}

func (e *triageTestEnv) seedMachine(workspaceID string) string {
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
	var machineID string
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO machines (workspace_id, name, os, arch, daemon_version, daemon_state, last_seen_at, tools)
		VALUES ($1, 'triage-node', 'linux', 'amd64', '0.1.0', 'online', now(), $2)
		RETURNING id`, workspaceID, payload).Scan(&machineID); err != nil {
		e.t.Fatalf("seed machine: %v", err)
	}
	return machineID
}

func (e *triageTestEnv) createAgent(token, workspaceID, machineID, name, visibility string) string {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", token, map[string]any{
		"name":        name,
		"description": "triage agent",
		"visibility":  visibility,
		"machine_id":  machineID,
		"tool":        "claude-code",
		"model":       "claude-sonnet-4-5",
	})
	expectStatus(e.t, resp, http.StatusCreated, "create agent "+name)
	return str(resp.body, "id")
}

type triageAPIResp struct {
	Total  int `json:"total"`
	Counts struct {
		Elevation   int `json:"elevation"`
		Takeover    int `json:"takeover"`
		Interaction int `json:"interaction"`
		Alert       int `json:"alert"`
		Failure     int `json:"failure"`
	} `json:"counts"`
	Items            []map[string]any `json:"items"`
	HasMore          bool             `json:"has_more"`
	UnavailableKinds []string         `json:"unavailable_kinds"`
}

func (e *triageTestEnv) fetchTriage(token, workspaceID, query string) triageAPIResp {
	e.t.Helper()
	path := "/api/v1/workspaces/" + workspaceID + "/triage"
	if query != "" {
		path += "?" + query
	}
	resp := e.request(http.MethodGet, path, token, nil)
	expectStatus(e.t, resp, http.StatusOK, "get triage "+query)
	var out triageAPIResp
	if err := json.Unmarshal(resp.raw, &out); err != nil {
		e.t.Fatalf("decode triage response: %v (%s)", err, resp.raw)
	}
	return out
}

func hasTriageItem(items []map[string]any, id string) (map[string]any, bool) {
	for _, item := range items {
		if item["id"] == id {
			return item, true
		}
	}
	return nil, false
}

// TestTriageAggregationPermissionsAndActions verifies all five triage categories, strict RBAC/visibility
// isolation, kind filtering, and immediate clearing when items are resolved in place.
func TestTriageAggregationPermissionsAndActions(t *testing.T) {
	env := newTriageTestEnv(t, "podgents_triage_it")
	ctx := context.Background()

	ownerToken, ownerID := env.registerUser("triage-owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("triage-member@example.dev", "Member")
	restrictedToken, restrictedID := env.registerUser("triage-restricted@example.dev", "Restricted")

	wsID := env.createWorkspace(ownerToken, "Triage WS")
	base := "/api/v1/workspaces/" + wsID
	env.invite(ownerToken, wsID, "triage-member@example.dev", "member", memberToken)
	env.invite(ownerToken, wsID, "triage-restricted@example.dev", "member", restrictedToken)

	// Give restricted member a custom role with only app.read (no infra.read, no collab.topic.message, no collab.automation.manage).
	customRoleResp := env.request(http.MethodPost, base+"/roles", ownerToken, map[string]any{
		"name":              "App Viewer Only",
		"permission_points": []string{string(v1.PermAppRead)},
	})
	expectStatus(t, customRoleResp, http.StatusCreated, "create custom role")
	customRoleID := str(customRoleResp.body, "id")
	assignResp := env.request(http.MethodPut, base+"/members/"+restrictedID+"/role", ownerToken, map[string]any{
		"role":    "member",
		"role_id": customRoleID,
	})
	expectStatus(t, assignResp, http.StatusOK, "assign custom role")

	machineID := env.seedMachine(wsID)
	publicAgentID := env.createAgent(ownerToken, wsID, machineID, "Public Triage Bot", "public")
	privateAgentID := env.createAgent(ownerToken, wsID, machineID, "Private Triage Bot", "private")

	// Enable bot mode on privateAgentID (bots are always private to their owner) and create a public + private topic.
	enableBotResp := env.request(http.MethodPost, base+"/agents/"+privateAgentID+"/bot/enable", ownerToken, map[string]any{
		"delegated_by": ownerID,
	})
	expectStatus(t, enableBotResp, http.StatusOK, "enable owner bot")

	pubTopicResp := env.request(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title":         "Public Incident Topic",
		"visibility":    "public",
		"mode":          "free",
		"first_message": map[string]any{"body": "starting"},
		"participants": []map[string]any{
			{"kind": "agent", "id": publicAgentID},
			{"kind": "agent", "id": privateAgentID},
		},
	})
	expectStatus(t, pubTopicResp, http.StatusCreated, "create public topic")
	pubTopicID := str(pubTopicResp.body, "id")

	privTopicResp := env.request(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title":         "Private Secret Topic",
		"visibility":    "private",
		"mode":          "free",
		"first_message": map[string]any{"body": "secret"},
		"participants": []map[string]any{
			{"kind": "agent", "id": privateAgentID},
		},
	})
	expectStatus(t, privTopicResp, http.StatusCreated, "create private topic")
	privTopicID := str(privTopicResp.body, "id")

	// 1. Seed interactive confirm blocks in both public and private topics.
	pubConfirmResp := env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/messages", ownerToken, map[string]any{
		"body": "Approve deploy?",
		"blocks": []map[string]any{{
			"id":          "confirm_pub",
			"type":        "confirm",
			"title":       "Deploy release v2.4",
			"severity":    "warn",
			"respondent":  "owner",
			"description": "Applies to production",
		}},
	})
	expectStatus(t, pubConfirmResp, http.StatusOK, "post public confirm block")
	pubConfirmMsgID := str(pubConfirmResp.body, "id")

	privConfirmResp := env.request(http.MethodPost, base+"/topics/"+privTopicID+"/messages", ownerToken, map[string]any{
		"body": "Private form",
		"blocks": []map[string]any{{
			"id":    "confirm_priv",
			"type":  "confirm",
			"title": "Secret private approval",
		}},
	})
	expectStatus(t, privConfirmResp, http.StatusOK, "post private confirm block")
	privConfirmMsgID := str(privConfirmResp.body, "id")

	// 2. Seed takeover on owner's bot in public topic + private bot home topic.
	pubTkResp := env.request(http.MethodPost, base+"/agents/"+privateAgentID+"/bot/takeovers", ownerToken, map[string]any{
		"reason":     "Complete OAuth login",
		"target_url": "https://example.dev/login",
		"topic_id":   pubTopicID,
	})
	expectStatus(t, pubTkResp, http.StatusCreated, "request public topic takeover")
	pubTkID := str(pubTkResp.body, "id")

	privTkResp := env.request(http.MethodPost, base+"/agents/"+privateAgentID+"/bot/takeovers", ownerToken, map[string]any{
		"reason": "Private home takeover",
	})
	expectStatus(t, privTkResp, http.StatusCreated, "request private home takeover")
	privTkID := str(privTkResp.body, "id")

	// 3. Seed failed runs + pending elevation requests in both public and private topics.
	pubRunID := uuid.NewString()
	privRunID := uuid.NewString()
	pubRoundID := uuid.NewString()
	privRoundID := uuid.NewString()
	pubWorkID := uuid.NewString()
	privWorkID := uuid.NewString()
	now := time.Now().UTC()

	for _, seed := range []struct {
		runID, topicID, roundID, workID, agentID string
	}{
		{pubRunID, pubTopicID, pubRoundID, pubWorkID, publicAgentID},
		{privRunID, privTopicID, privRoundID, privWorkID, privateAgentID},
	} {
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO topic_rounds (id, workspace_id, topic_id, mode, state, opened_at, ended_at)
			VALUES ($1, $2, $3, 'free', 'ended', $4, $4)`,
			seed.roundID, wsID, seed.topicID, now); err != nil {
			t.Fatalf("seed round: %v", err)
		}
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO topic_work_items (
				id, workspace_id, topic_id, round_id, agent_id, source_event_key,
				triggers, input_watermark, origin_user_id, state, outcome, created_at, completed_at
			) VALUES ($1, $2, $3, $4, $5, $6, ARRAY['mention'], 1, $7, 'completed', 'failed', $8, $8)`,
			seed.workID, wsID, seed.topicID, seed.roundID, seed.agentID, "seed:"+seed.workID, ownerID, now); err != nil {
			t.Fatalf("seed work item: %v", err)
		}
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO runs (
				id, workspace_id, topic_id, round_id, agent_id, machine_id, work_item_id,
				correlation_id, trigger, input_watermark, origin_user_id, config_version,
				state, attempt_count, failure_stage, failure_reason, failure_detail, retryable,
				created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7,
				$8, 'mention', 1, $9, 1,
				'failed', 1, 'execute', 'executor_error', 'exit code 1', true,
				$10, $10
			)`,
			seed.runID, wsID, seed.topicID, seed.roundID, seed.agentID, machineID, seed.workID, "corr-"+seed.runID, ownerID, now); err != nil {
			t.Fatalf("seed failed run: %v", err)
		}
	}

	pubOp, err := env.agents.RequestOperation(ctx, agent.OperationRequest{
		WorkspaceID: wsID, RunID: pubRunID, TopicID: pubTopicID, AgentID: publicAgentID,
		RequestedBy: ownerID, Point: v1.PermClusterDestroy, Target: "/clusters/prod",
		Params: map[string]any{"force": true}, SummaryKey: "agent.http.infra.cluster.destroy",
	}, agent.RequestMeta{})
	if err != nil {
		t.Fatalf("request public op: %v", err)
	}
	privOp, err := env.agents.RequestOperation(ctx, agent.OperationRequest{
		WorkspaceID: wsID, RunID: privRunID, TopicID: privTopicID, AgentID: privateAgentID,
		RequestedBy: ownerID, Point: v1.PermClusterDestroy, Target: "/clusters/secret",
		Params: map[string]any{"force": true}, SummaryKey: "agent.http.infra.cluster.destroy",
	}, agent.RequestMeta{})
	if err != nil {
		t.Fatalf("request private op: %v", err)
	}

	// 4. Seed failed automation run.
	wfResp := env.request(http.MethodPost, base+"/automations", ownerToken, map[string]any{
		"name":    "Nightly Backup",
		"enabled": true,
		"trigger": map[string]any{"kind": "manual"},
		"steps":   []map[string]any{{"kind": "condition", "condition": "true"}},
	})
	expectStatus(t, wfResp, http.StatusCreated, "create workflow")
	wfID := str(wfResp.body, "id")
	wfRunID := uuid.NewString()
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO workflow_runs (id, workspace_id, workflow_id, status, trigger, error, created_by, created_at, finished_at)
		VALUES ($1, $2, $3, 'failed', 'manual', 'backup timeout', $4, $5, $5)`,
		wfRunID, wsID, wfID, ownerID, now); err != nil {
		t.Fatalf("seed failed workflow run: %v", err)
	}

	// 5. Seed firing alerts: one infra alert, two app alerts (appA authorized for restricted user, appB not).
	appAID := uuid.NewString()
	appBID := uuid.NewString()
	infraAlertID := uuid.NewString()
	appAAlertID := uuid.NewString()
	appBAlertID := uuid.NewString()
	silencedAlertID := uuid.NewString()

	// Grant restricted member access only to appA.
	if _, err := env.pool.Exec(ctx, `
		UPDATE workspace_members SET app_ids = ARRAY[$3::text]
		WHERE workspace_id = $1 AND user_id = $2`, wsID, restrictedID, appAID); err != nil {
		t.Fatalf("grant appA to restricted member: %v", err)
	}
	env.apiServer.Identity.InvalidateUser(restrictedID)

	for _, ev := range []struct {
		id, name, scopeKind, scopeID, target, severity string
		silenced                                       bool
	}{
		{infraAlertID, "High Node CPU", "machine", machineID, "triage-node", "critical", false},
		{appAAlertID, "App A 5xx Spike", "app", appAID, "billing-api", "warning", false},
		{appBAlertID, "App B Latency", "app", appBID, "secret-api", "warning", false},
		{silencedAlertID, "Silenced Disk Warn", "machine", machineID, "triage-node", "warning", true},
	} {
		var silenceArg any
		if ev.silenced {
			silenceID := uuid.NewString()
			if _, err := env.pool.Exec(ctx, `
				INSERT INTO alert_silences (id, workspace_id, name, scope_kind, starts_at, ends_at, created_at)
				VALUES ($1, $2, 'maintenance', 'machine', $3, $4, $3)`,
				silenceID, wsID, now.Add(-time.Minute), now.Add(time.Hour)); err != nil {
				t.Fatalf("seed silence: %v", err)
			}
			silenceArg = silenceID
		}
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO alert_events (
				id, workspace_id, fingerprint, rule_name, scope_kind, scope_id, target_name,
				severity, state, metric_name, trigger_expr, trigger_value, threshold, operator,
				started_at, last_eval_at, silenced_by_id, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, NULLIF($6, '')::uuid, $7,
				$8, 'firing', 'cpu_usage', 'cpu_usage > 90', 95.5, 90, '>',
				$9, $9, $10, $9, $9
			)`,
			ev.id, wsID, "fp-"+ev.id[:8], ev.name, ev.scopeKind, ev.scopeID, ev.target,
			ev.severity, now, silenceArg); err != nil {
			t.Fatalf("seed alert event %s: %v", ev.name, err)
		}
	}

	// --- Owner sees all active items across all 5 categories (excluding silenced alert). ---
	ownerTriage := env.fetchTriage(ownerToken, wsID, "")
	if ownerTriage.Counts.Elevation != 2 {
		t.Fatalf("owner elevation count = %d, want 2", ownerTriage.Counts.Elevation)
	}
	if ownerTriage.Counts.Takeover != 2 {
		t.Fatalf("owner takeover count = %d, want 2", ownerTriage.Counts.Takeover)
	}
	if ownerTriage.Counts.Interaction != 2 {
		t.Fatalf("owner interaction count = %d, want 2", ownerTriage.Counts.Interaction)
	}
	if ownerTriage.Counts.Alert != 3 {
		t.Fatalf("owner alert count = %d, want 3 (silenced excluded)", ownerTriage.Counts.Alert)
	}
	if ownerTriage.Counts.Failure != 3 {
		t.Fatalf("owner failure count = %d, want 3 (2 runs + 1 automation)", ownerTriage.Counts.Failure)
	}
	if ownerTriage.Total != 12 {
		t.Fatalf("owner total = %d, want 12", ownerTriage.Total)
	}
	if _, ok := hasTriageItem(ownerTriage.Items, "alert:"+silencedAlertID); ok {
		t.Fatal("silenced firing alert must not appear in triage")
	}

	// Kind filter narrows items while preserving full counts.
	elevOnly := env.fetchTriage(ownerToken, wsID, "kind=elevation")
	if len(elevOnly.Items) != 2 || elevOnly.Total != 12 || elevOnly.Counts.Alert != 3 {
		t.Fatalf("kind=elevation filter mismatch: items=%d total=%d alertCount=%d", len(elevOnly.Items), elevOnly.Total, elevOnly.Counts.Alert)
	}

	// --- Regular member sees ONLY public topic/agent items, never private items, and accurate can_act flags. ---
	memberTriage := env.fetchTriage(memberToken, wsID, "")
	if _, ok := hasTriageItem(memberTriage.Items, "elevation:"+privOp.ID); ok {
		t.Fatal("member must not see private topic elevation")
	}
	if _, ok := hasTriageItem(memberTriage.Items, "takeover:"+privTkID); ok {
		t.Fatal("member must not see private home topic takeover")
	}
	if _, ok := hasTriageItem(memberTriage.Items, "interaction:"+privConfirmMsgID+":confirm_priv"); ok {
		t.Fatal("member must not see private topic interaction")
	}
	if _, ok := hasTriageItem(memberTriage.Items, "failure:run:"+privRunID); ok {
		t.Fatal("member must not see private topic failed run")
	}

	pubOpItem, ok := hasTriageItem(memberTriage.Items, "elevation:"+pubOp.ID)
	if !ok {
		t.Fatal("member should see public topic elevation")
	}
	if pubOpItem["can_act"] != false {
		t.Fatalf("member without cluster.destroy should have can_act=false on elevation, got %v", pubOpItem["can_act"])
	}

	pubConfirmItem, ok := hasTriageItem(memberTriage.Items, "interaction:"+pubConfirmMsgID+":confirm_pub")
	if !ok {
		t.Fatal("member should see public topic confirm card")
	}
	if pubConfirmItem["can_act"] != false {
		t.Fatalf("non-owner member on respondent=owner confirm card should have can_act=false, got %v", pubConfirmItem["can_act"])
	}

	if _, ok := hasTriageItem(memberTriage.Items, "takeover:"+pubTkID); ok {
		t.Fatal("member must not see owner's private bot takeover even in a public topic")
	}
	if _, ok := hasTriageItem(memberTriage.Items, "failure:run:"+pubRunID); !ok {
		t.Fatal("member should see public topic failed run")
	}
	// Default member preset holds infra.read + alert.respond, so firing infra alerts are actionable.
	memberInfraAlert, ok := hasTriageItem(memberTriage.Items, "alert:"+infraAlertID)
	if !ok {
		t.Fatalf("member (%s) with preset infra.read should see infra alert", memberID)
	}
	if memberInfraAlert["can_act"] != true {
		t.Fatalf("member with preset alert.respond should have can_act=true on alert, got %v", memberInfraAlert["can_act"])
	}

	// --- Restricted app.read-only member sees ONLY appA alert and nothing else. ---
	restrictedTriage := env.fetchTriage(restrictedToken, wsID, "")
	if restrictedTriage.Counts.Alert != 1 {
		t.Fatalf("restricted member alert count = %d, want 1 (only appA)", restrictedTriage.Counts.Alert)
	}
	appAItem, ok := hasTriageItem(restrictedTriage.Items, "alert:"+appAAlertID)
	if !ok {
		t.Fatal("restricted member should see authorized appA alert")
	}
	if appAItem["can_act"] != false {
		t.Fatalf("restricted member without alert.respond should have can_act=false, got %v", appAItem["can_act"])
	}
	if _, ok := hasTriageItem(restrictedTriage.Items, "alert:"+appBAlertID); ok {
		t.Fatal("restricted member must not see unauthorized appB alert")
	}
	if _, ok := hasTriageItem(restrictedTriage.Items, "alert:"+infraAlertID); ok {
		t.Fatal("restricted member must not see infra alert")
	}
	if restrictedTriage.Counts.Interaction != 0 || restrictedTriage.Counts.Failure != 0 {
		t.Fatalf("restricted member without topic/automation permissions should see 0 interactions/failures, got %+v", restrictedTriage.Counts)
	}

	// --- In-place resolution actions immediately clear items from triage. ---
	decideResp := env.request(http.MethodPost, base+"/operations/"+pubOp.ID+"/decision", ownerToken, map[string]any{
		"decision":      "approved",
		"params_digest": pubOp.ParamsDigest,
	})
	expectStatus(t, decideResp, http.StatusOK, "approve elevation")

	tkCompleteResp := env.request(http.MethodPost, base+"/agents/"+privateAgentID+"/bot/takeovers/"+pubTkID+"/complete", ownerToken, map[string]any{
		"note": "logged in",
	})
	expectStatus(t, tkCompleteResp, http.StatusOK, "complete takeover")

	submitResp := env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/messages/"+pubConfirmMsgID+"/interactions/confirm_pub/submit", ownerToken, map[string]any{
		"payload": map[string]any{"decision": "confirmed"},
	})
	expectStatus(t, submitResp, http.StatusOK, "submit confirm interaction")

	ackResp := env.request(http.MethodPost, base+"/alerting/events/"+infraAlertID+"/ack", ownerToken, map[string]any{
		"note": "investigating",
	})
	expectStatus(t, ackResp, http.StatusOK, "ack firing alert")

	retryResp := env.request(http.MethodPost, base+"/runs/"+pubRunID+"/retry", ownerToken, nil)
	expectStatus(t, retryResp, http.StatusOK, "retry failed run")

	afterTriage := env.fetchTriage(ownerToken, wsID, "")
	for _, clearedID := range []string{
		"elevation:" + pubOp.ID,
		"takeover:" + pubTkID,
		"interaction:" + pubConfirmMsgID + ":confirm_pub",
		"alert:" + infraAlertID,
		"failure:run:" + pubRunID,
	} {
		if _, stillThere := hasTriageItem(afterTriage.Items, clearedID); stillThere {
			t.Fatalf("resolved item %s should have been cleared from triage", clearedID)
		}
	}
	if afterTriage.Total != ownerTriage.Total-5 {
		t.Fatalf("after resolving 5 items, total = %d, want %d", afterTriage.Total, ownerTriage.Total-5)
	}
}

// TestTriagePaginationSilencedOverflowAndPartialFailure verifies post-filter counting, per-kind fetch
// when another category overflows the page limit, offset pagination, SQL-level silenced alert exclusion,
// and explicit unavailable_kinds reporting when a collector fails.
func TestTriagePaginationSilencedOverflowAndPartialFailure(t *testing.T) {
	env := newTriageTestEnv(t, "podgents_triage_page_it")
	ctx := context.Background()

	ownerToken, ownerID := env.registerUser("triage-page-owner@example.dev", "Page Owner")
	wsID := env.createWorkspace(ownerToken, "Triage Page WS")
	base := "/api/v1/workspaces/" + wsID

	machineID := env.seedMachine(wsID)
	agentID := env.createAgent(ownerToken, wsID, machineID, "Page Agent", "public")

	topicResp := env.request(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title":         "Overflow Topic",
		"visibility":    "public",
		"mode":          "free",
		"first_message": map[string]any{"body": "seed"},
	})
	expectStatus(t, topicResp, http.StatusCreated, "create overflow topic")
	topicID := str(topicResp.body, "id")

	// Seed 1 failed run (lower sort priority than elevations) and 5 pending elevations.
	now := time.Now().UTC()
	roundID := uuid.NewString()
	failedRunID := uuid.NewString()
	wiID := uuid.NewString()
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO topic_rounds (id, workspace_id, topic_id, mode, state, opened_at, ended_at)
		VALUES ($1, $2, $3, 'free', 'ended', $4, $4)`,
		roundID, wsID, topicID, now); err != nil {
		t.Fatalf("insert round: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO topic_work_items (
			id, workspace_id, topic_id, round_id, agent_id, source_event_key,
			triggers, input_watermark, origin_user_id, state, outcome, created_at, completed_at
		) VALUES ($1, $2, $3, $4, $5, $6, ARRAY['mention'], 1, $7, 'completed', 'failed', $8, $8)`,
		wiID, wsID, topicID, roundID, agentID, "seed:"+wiID, ownerID, now); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO runs (
			id, workspace_id, topic_id, round_id, agent_id, machine_id, work_item_id,
			correlation_id, trigger, input_watermark, origin_user_id, config_version,
			state, attempt_count, failure_stage, failure_reason, failure_detail, retryable,
			created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, 'mention', 1, $9, 1,
			'failed', 1, 'execute', 'executor_error', 'boom', true,
			$10, $10
		)`,
		failedRunID, wsID, topicID, roundID, agentID, machineID, wiID, "corr-"+failedRunID, ownerID, now); err != nil {
		t.Fatalf("insert failed run: %v", err)
	}

	elevIDs := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		op, err := env.agents.RequestOperation(ctx, agent.OperationRequest{
			WorkspaceID: wsID,
			RunID:       failedRunID,
			TopicID:     topicID,
			AgentID:     agentID,
			RequestedBy: ownerID,
			Point:       v1.PermClusterDestroy,
			Target:      "/clusters/prod-" + string(rune('a'+i)),
			Params:      map[string]any{"idx": i},
			SummaryKey:  "agent.http.infra.cluster.destroy",
		}, agent.RequestMeta{})
		if err != nil {
			t.Fatalf("request elevation %d: %v", i, err)
		}
		elevIDs = append(elevIDs, "elevation:"+op.ID)
	}

	// Global page 1 (limit=3) is completely filled by elevations, yet counts still report failure=1 and has_more=true.
	page1 := env.fetchTriage(ownerToken, wsID, "limit=3")
	if page1.Counts.Elevation != 5 || page1.Counts.Failure != 1 || page1.Total != 6 {
		t.Fatalf("page1 counts mismatch: total=%d counts=%+v", page1.Total, page1.Counts)
	}
	if len(page1.Items) != 3 || !page1.HasMore {
		t.Fatalf("page1 len=%d has_more=%v, want 3 and true", len(page1.Items), page1.HasMore)
	}
	for _, item := range page1.Items {
		if item["kind"] != "elevation" {
			t.Fatalf("page1 expected elevation-first ordering, got %v", item["kind"])
		}
	}

	// Filtering directly by kind=failure fetches the failure even though elevations overflowed page 1.
	failOnly := env.fetchTriage(ownerToken, wsID, "kind=failure&limit=3")
	if failOnly.Counts.Elevation != 5 || failOnly.Counts.Failure != 1 || failOnly.Total != 6 {
		t.Fatalf("kind=failure counts mismatch: total=%d counts=%+v", failOnly.Total, failOnly.Counts)
	}
	if len(failOnly.Items) != 1 || failOnly.HasMore {
		t.Fatalf("kind=failure len=%d has_more=%v, want 1 and false", len(failOnly.Items), failOnly.HasMore)
	}
	if _, ok := hasTriageItem(failOnly.Items, "failure:run:"+failedRunID); !ok {
		t.Fatalf("kind=failure missing failed run %s", failedRunID)
	}

	// Offset pagination continues cleanly across pages with zero duplicates.
	page2 := env.fetchTriage(ownerToken, wsID, "limit=3&offset=3")
	if len(page2.Items) != 3 || page2.HasMore {
		t.Fatalf("page2 len=%d has_more=%v, want 3 and false", len(page2.Items), page2.HasMore)
	}
	seen := map[string]bool{}
	for _, item := range append(page1.Items, page2.Items...) {
		id, _ := item["id"].(string)
		if seen[id] {
			t.Fatalf("duplicate item %s across paginated pages", id)
		}
		seen[id] = true
	}
	if len(seen) != 6 {
		t.Fatalf("unique paginated items = %d, want 6", len(seen))
	}
	for _, id := range elevIDs {
		if !seen[id] {
			t.Fatalf("missing elevation %s across paginated pages", id)
		}
	}
	if !seen["failure:run:"+failedRunID] {
		t.Fatalf("missing failed run across paginated pages")
	}

	// Seed 4 newer silenced firing alerts + 1 older unsilenced firing alert; limit=2 must still return the unsilenced alert.
	silenceID := uuid.NewString()
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO alert_silences (id, workspace_id, name, matchers, starts_at, ends_at, created_by, created_at)
		VALUES ($1, $2, 'Overflow silence', '[]'::jsonb, $3, $4, $5, $3)`,
		silenceID, wsID, now.Add(-time.Hour), now.Add(time.Hour), ownerID); err != nil {
		t.Fatalf("insert silence: %v", err)
	}
	unsilencedAlertID := uuid.NewString()
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO alert_events (id, workspace_id, fingerprint, rule_name, scope_kind, scope_id, target_name, severity, state, metric_name, trigger_expr, trigger_value, threshold, operator, started_at, last_eval_at, created_at, updated_at)
		VALUES ($1, $2, 'fp-unsilenced-older', 'Older Unsilenced Alert', 'machine', $3, 'node-live', 'warning', 'firing', 'cpu', 'cpu > 80', 88, 80, '>', $4, $4, $4, $4)`,
		unsilencedAlertID, wsID, machineID, now.Add(-30*time.Minute)); err != nil {
		t.Fatalf("insert unsilenced alert: %v", err)
	}
	for i := 0; i < 4; i++ {
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO alert_events (id, workspace_id, fingerprint, rule_name, scope_kind, scope_id, target_name, severity, state, metric_name, trigger_expr, trigger_value, threshold, operator, silenced_by_id, started_at, last_eval_at, created_at, updated_at)
			VALUES ($1, $2, $3, 'Newer Silenced Alert', 'machine', $4, 'node-muted', 'critical', 'firing', 'cpu', 'cpu > 90', 99, 90, '>', $5, $6, $6, $6, $6)`,
			uuid.NewString(), wsID, "fp-silenced-newer-"+string(rune('a'+i)), machineID, silenceID, now.Add(-time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("insert silenced alert %d: %v", i, err)
		}
	}

	alertsOnly := env.fetchTriage(ownerToken, wsID, "kind=alert&limit=2")
	if alertsOnly.Counts.Alert != 1 || len(alertsOnly.Items) != 1 || alertsOnly.HasMore {
		t.Fatalf("silenced overflow: counts.alert=%d len=%d has_more=%v, want 1, 1, false",
			alertsOnly.Counts.Alert, len(alertsOnly.Items), alertsOnly.HasMore)
	}
	if _, ok := hasTriageItem(alertsOnly.Items, "alert:"+unsilencedAlertID); !ok {
		t.Fatalf("unsilenced alert %s was pushed out by silenced alerts", unsilencedAlertID)
	}

	// Verify prefix-consistent cross-page ordering for interactions (older danger confirm must appear on page 1 before newer warn confirm).
	olderDangerResp := env.request(http.MethodPost, base+"/topics/"+topicID+"/messages", ownerToken, map[string]any{
		"body": "Danger confirm",
		"blocks": []map[string]any{{
			"id":       "confirm_danger_old",
			"type":     "confirm",
			"title":    "Drop staging cluster",
			"severity": "danger",
		}},
	})
	expectStatus(t, olderDangerResp, http.StatusOK, "post older danger confirm")
	olderDangerMsgID := str(olderDangerResp.body, "id")

	newerWarnResp := env.request(http.MethodPost, base+"/topics/"+topicID+"/messages", ownerToken, map[string]any{
		"body": "Warn confirm",
		"blocks": []map[string]any{{
			"id":       "confirm_warn_new",
			"type":     "confirm",
			"title":    "Restart worker",
			"severity": "warn",
		}},
	})
	expectStatus(t, newerWarnResp, http.StatusOK, "post newer warn confirm")
	newerWarnMsgID := str(newerWarnResp.body, "id")

	// Force explicit timestamps so the danger confirm is strictly older than the warn confirm.
	if _, err := env.pool.Exec(ctx, `UPDATE topic_messages SET created_at = $1 WHERE id = $2`, now.Add(-10*time.Minute), olderDangerMsgID); err != nil {
		t.Fatalf("backdate danger confirm: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE topic_messages SET created_at = $1 WHERE id = $2`, now.Add(-1*time.Minute), newerWarnMsgID); err != nil {
		t.Fatalf("set warn confirm timestamp: %v", err)
	}

	interPage1 := env.fetchTriage(ownerToken, wsID, "kind=interaction&limit=1&offset=0")
	interPage2 := env.fetchTriage(ownerToken, wsID, "kind=interaction&limit=1&offset=1")
	wantDangerID := "interaction:" + olderDangerMsgID + ":confirm_danger_old"
	wantWarnID := "interaction:" + newerWarnMsgID + ":confirm_warn_new"
	if len(interPage1.Items) != 1 || interPage1.Items[0]["id"] != wantDangerID || !interPage1.HasMore {
		t.Fatalf("interaction page 1 = %v (has_more=%v), want [%s] with has_more=true", interPage1.Items, interPage1.HasMore, wantDangerID)
	}
	if len(interPage2.Items) != 1 || interPage2.Items[0]["id"] != wantWarnID || interPage2.HasMore {
		t.Fatalf("interaction page 2 = %v (has_more=%v), want [%s] with has_more=false", interPage2.Items, interPage2.HasMore, wantWarnID)
	}

	// Verify prefix-consistent cross-page ordering for elevations (later-expiring actionable op must appear before earlier-expiring blocked op).
	memberToken, memberID := env.registerUser("triage-page-member@example.dev", "Page Member")
	env.invite(ownerToken, wsID, "triage-page-member@example.dev", "member", memberToken)
	memberRoleResp := env.request(http.MethodPost, base+"/roles", ownerToken, map[string]any{
		"name":              "Project Approver",
		"permission_points": []string{string(v1.PermTopicMessage), string(v1.PermProjectManage)},
	})
	expectStatus(t, memberRoleResp, http.StatusCreated, "create project approver role")
	assignMemberResp := env.request(http.MethodPut, base+"/members/"+memberID+"/role", ownerToken, map[string]any{
		"role":    "member",
		"role_id": str(memberRoleResp.body, "id"),
	})
	expectStatus(t, assignMemberResp, http.StatusOK, "assign project approver role")

	actionableOp, err := env.agents.RequestOperation(ctx, agent.OperationRequest{
		WorkspaceID: wsID,
		RunID:       failedRunID,
		TopicID:     topicID,
		AgentID:     agentID,
		RequestedBy: ownerID,
		Point:       v1.PermProjectManage,
		Target:      "/projects/core",
		Params:      map[string]any{"tag": "v1"},
		SummaryKey:  "agent.http.project.manage",
	}, agent.RequestMeta{})
	if err != nil {
		t.Fatalf("request actionable op: %v", err)
	}
	// Make actionableOp expire LATER than all 5 non-actionable cluster.destroy ops so SQL order alone would put it last.
	if _, err := env.pool.Exec(ctx, `UPDATE operation_journal SET expires_at = $1 WHERE id = $2`, now.Add(2*time.Hour), actionableOp.ID); err != nil {
		t.Fatalf("extend actionable op expires_at: %v", err)
	}

	elevPage1 := env.fetchTriage(memberToken, wsID, "kind=elevation&limit=1&offset=0")
	elevPage2 := env.fetchTriage(memberToken, wsID, "kind=elevation&limit=1&offset=1")
	wantActionableID := "elevation:" + actionableOp.ID
	if len(elevPage1.Items) != 1 || elevPage1.Items[0]["id"] != wantActionableID || !elevPage1.HasMore {
		t.Fatalf("member elevation page 1 = %v (has_more=%v), want actionable [%s]", elevPage1.Items, elevPage1.HasMore, wantActionableID)
	}
	if len(elevPage2.Items) != 1 || elevPage2.Items[0]["id"] == wantActionableID {
		t.Fatalf("member elevation page 2 = %v, must not duplicate %s", elevPage2.Items, wantActionableID)
	}

	// Partial collector failure reports unavailable_kinds instead of silently treating failed categories as zero.
	closedPool, err := pgxpool.New(ctx, pgtest.DSN(t, "podgents_triage_page_it"))
	if err != nil {
		t.Fatalf("create disposable pool: %v", err)
	}
	closedPool.Close()
	origAlerting := env.apiServer.Alerting
	env.apiServer.Alerting = alerting.New(closedPool, nil, nil, nil, slog.Default())
	t.Cleanup(func() { env.apiServer.Alerting = origAlerting })

	partial := env.fetchTriage(ownerToken, wsID, "limit=10")
	if len(partial.UnavailableKinds) != 1 || partial.UnavailableKinds[0] != "alert" {
		t.Fatalf("unavailable_kinds = %v, want [alert]", partial.UnavailableKinds)
	}
	if partial.Counts.Elevation != 6 || partial.Counts.Interaction != 2 || partial.Counts.Failure != 1 {
		t.Fatalf("healthy collectors should still return exact counts during partial failure, got %+v", partial.Counts)
	}
}

// TestTriageDismissFailures verifies dismissing both automation and agent run failures,
// permission and visibility boundaries, idempotency, conflict on non-failed runs,
// and resurfacing when a newer failure occurs.
func TestTriageDismissFailures(t *testing.T) {
	env := newTriageTestEnv(t, "podgents_triage_dismiss_it")
	ctx := context.Background()

	ownerToken, ownerID := env.registerUser("triage-dismiss-owner@example.dev", "Owner")
	memberToken, _ := env.registerUser("triage-dismiss-member@example.dev", "Member")
	restrictedToken, restrictedID := env.registerUser("triage-dismiss-restricted@example.dev", "Restricted")

	wsID := env.createWorkspace(ownerToken, "Dismiss WS")
	base := "/api/v1/workspaces/" + wsID
	env.invite(ownerToken, wsID, "triage-dismiss-member@example.dev", "member", memberToken)
	env.invite(ownerToken, wsID, "triage-dismiss-restricted@example.dev", "member", restrictedToken)

	customRoleResp := env.request(http.MethodPost, base+"/roles", ownerToken, map[string]any{
		"name":              "App Viewer Only",
		"permission_points": []string{string(v1.PermAppRead)},
	})
	expectStatus(t, customRoleResp, http.StatusCreated, "create viewer role")
	assignResp := env.request(http.MethodPut, base+"/members/"+restrictedID+"/role", ownerToken, map[string]any{
		"role":    "member",
		"role_id": str(customRoleResp.body, "id"),
	})
	expectStatus(t, assignResp, http.StatusOK, "assign viewer role")

	machineID := env.seedMachine(wsID)
	agentID := env.createAgent(ownerToken, wsID, machineID, "Dismiss Bot", "public")

	// Seed an automation with a failed run owned by owner.
	wfResp := env.request(http.MethodPost, base+"/automations", ownerToken, map[string]any{
		"name":    "Daily Product Sync",
		"enabled": true,
		"trigger": map[string]any{"kind": "manual"},
		"steps":   []map[string]any{{"kind": "condition", "condition": "true"}},
	})
	expectStatus(t, wfResp, http.StatusCreated, "create automation")
	wfID := str(wfResp.body, "id")
	wfRunID := uuid.NewString()
	now := time.Now().UTC()
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO workflow_runs (id, workspace_id, workflow_id, status, trigger, error, created_by, created_at, finished_at)
		VALUES ($1, $2, $3, 'failed', 'schedule', 'control_plane_restarted', $4, $5, $5)`,
		wfRunID, wsID, wfID, ownerID, now); err != nil {
		t.Fatalf("seed failed workflow run: %v", err)
	}

	// Seed failed runs in a public topic and a private topic.
	pubTopicResp := env.request(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title":         "Public Topic",
		"visibility":    "public",
		"mode":          "free",
		"first_message": map[string]any{"body": "start"},
		"participants":  []map[string]any{{"kind": "agent", "id": agentID}},
	})
	expectStatus(t, pubTopicResp, http.StatusCreated, "create public topic")
	pubTopicID := str(pubTopicResp.body, "id")

	privTopicResp := env.request(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title":         "Private Topic",
		"visibility":    "private",
		"mode":          "free",
		"first_message": map[string]any{"body": "secret"},
		"participants":  []map[string]any{{"kind": "agent", "id": agentID}},
	})
	expectStatus(t, privTopicResp, http.StatusCreated, "create private topic")
	privTopicID := str(privTopicResp.body, "id")

	pubRunID := uuid.NewString()
	privRunID := uuid.NewString()
	succeededRunID := uuid.NewString()
	for _, seed := range []struct {
		runID, topicID, state, outcome string
		ts                             time.Time
	}{
		{pubRunID, pubTopicID, "failed", "failed", now},
		{privRunID, privTopicID, "failed", "failed", now},
		{succeededRunID, pubTopicID, "succeeded", "replied", now.Add(-time.Minute)},
	} {
		roundID := uuid.NewString()
		workID := uuid.NewString()
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO topic_rounds (id, workspace_id, topic_id, mode, state, opened_at, ended_at)
			VALUES ($1, $2, $3, 'free', 'ended', $4, $4)`,
			roundID, wsID, seed.topicID, seed.ts); err != nil {
			t.Fatalf("seed round: %v", err)
		}
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO topic_work_items (
				id, workspace_id, topic_id, round_id, agent_id, source_event_key,
				triggers, input_watermark, origin_user_id, state, outcome, created_at, completed_at
			) VALUES ($1, $2, $3, $4, $5, $6, ARRAY['mention'], 1, $7, 'completed', $8, $9, $9)`,
			workID, wsID, seed.topicID, roundID, agentID, "seed:"+workID, ownerID, seed.outcome, seed.ts); err != nil {
			t.Fatalf("seed work item: %v", err)
		}
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO runs (
				id, workspace_id, topic_id, round_id, agent_id, machine_id, work_item_id,
				correlation_id, trigger, input_watermark, origin_user_id, config_version,
				state, attempt_count, failure_stage, failure_reason, failure_detail, retryable,
				created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7,
				$8, 'mention', 1, $9, 1,
				$10, 1, 'execute', 'executor_error', 'exit code 1', true,
				$11, $11
			)`,
			seed.runID, wsID, seed.topicID, roundID, agentID, machineID, workID, "corr-"+seed.runID, ownerID, seed.state, seed.ts); err != nil {
			t.Fatalf("seed run %s: %v", seed.runID, err)
		}
	}

	// Capture initial failure_version for pubRunID from triage before any dismissal.
	initialOwnerTriage := env.fetchTriage(ownerToken, wsID, "kind=failure")
	pubRunItem, ok := hasTriageItem(initialOwnerTriage.Items, "failure:run:"+pubRunID)
	if !ok {
		t.Fatal("owner should see public failed run item")
	}
	pubRunFailure, _ := pubRunItem["failure"].(map[string]any)
	pubRunVersion, _ := pubRunFailure["failure_version"].(string)
	if pubRunVersion == "" {
		t.Fatalf("expected non-empty failure_version on run failure item, got %+v", pubRunFailure)
	}

	// Non-creator member sees can_act=false on owner's automation failure and gets 403 when trying to dismiss it.
	memberTriage := env.fetchTriage(memberToken, wsID, "kind=failure")
	autoItem, ok := hasTriageItem(memberTriage.Items, "failure:automation:"+wfRunID)
	if !ok {
		t.Fatal("member with automation permission should see failed automation item")
	}
	if autoItem["can_act"] != false {
		t.Fatalf("non-creator member should have can_act=false on automation failure, got %v", autoItem["can_act"])
	}
	nonMgrDismiss := env.request(http.MethodPost, base+"/triage/failures/dismiss", memberToken, map[string]any{
		"source":      "automation",
		"workflow_id": wfID,
		"run_id":      wfRunID,
	})
	expectStatus(t, nonMgrDismiss, http.StatusForbidden, "non-manager dismiss automation failure")

	// Omitting failure_version for a run failure returns 400 invalid_argument.
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", ownerToken, map[string]any{
		"source": "run",
		"run_id": pubRunID,
	}), http.StatusBadRequest, "dismiss run without failure_version")

	// Non-participant member cannot dismiss private topic run failure (404 hides existence).
	privRunDismiss := env.request(http.MethodPost, base+"/triage/failures/dismiss", memberToken, map[string]any{
		"source":          "run",
		"run_id":          privRunID,
		"failure_version": "1:0",
	})
	expectStatus(t, privRunDismiss, http.StatusNotFound, "member dismiss private topic run failure")

	// Restricted user without permissions gets 403 on both sources.
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", restrictedToken, map[string]any{
		"source":      "automation",
		"workflow_id": wfID,
		"run_id":      wfRunID,
	}), http.StatusForbidden, "restricted dismiss automation")
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", restrictedToken, map[string]any{
		"source":          "run",
		"run_id":          pubRunID,
		"failure_version": pubRunVersion,
	}), http.StatusForbidden, "restricted dismiss run")

	// Dismissing a succeeded run returns 409 conflict.
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", ownerToken, map[string]any{
		"source":          "run",
		"run_id":          succeededRunID,
		"failure_version": "1:0",
	}), http.StatusConflict, "dismiss succeeded run")

	// Owner dismisses the automation failure; item disappears while run status stays failed.
	dismissAuto := env.request(http.MethodPost, base+"/triage/failures/dismiss", ownerToken, map[string]any{
		"source":      "automation",
		"workflow_id": wfID,
		"run_id":      wfRunID,
	})
	expectStatus(t, dismissAuto, http.StatusOK, "dismiss automation failure")

	// Repeated dismissal is idempotent.
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", ownerToken, map[string]any{
		"source":      "automation",
		"workflow_id": wfID,
		"run_id":      wfRunID,
	}), http.StatusOK, "idempotent dismiss automation failure")

	var wfStatus string
	if err := env.pool.QueryRow(ctx, `SELECT status FROM workflow_runs WHERE id = $1`, wfRunID).Scan(&wfStatus); err != nil {
		t.Fatalf("query workflow run status: %v", err)
	}
	if wfStatus != workflow.StatusFailed {
		t.Fatalf("workflow run status after dismiss = %q, want %q", wfStatus, workflow.StatusFailed)
	}

	// Owner dismisses the public failed run; repeated call with the same failure_version is idempotent.
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", ownerToken, map[string]any{
		"source":          "run",
		"run_id":          pubRunID,
		"failure_version": pubRunVersion,
	}), http.StatusOK, "dismiss public run failure")
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", ownerToken, map[string]any{
		"source":          "run",
		"run_id":          pubRunID,
		"failure_version": pubRunVersion,
	}), http.StatusOK, "idempotent dismiss public run failure")

	afterDismiss := env.fetchTriage(ownerToken, wsID, "kind=failure")
	if _, stillThere := hasTriageItem(afterDismiss.Items, "failure:automation:"+wfRunID); stillThere {
		t.Fatal("dismissed automation failure should be cleared from triage")
	}
	if _, stillThere := hasTriageItem(afterDismiss.Items, "failure:run:"+pubRunID); stillThere {
		t.Fatal("dismissed public run failure should be cleared from triage")
	}
	if afterDismiss.Counts.Failure != 1 {
		t.Fatalf("remaining failure count = %d, want 1 (only private failed run)", afterDismiss.Counts.Failure)
	}

	// A newer failed execution on the same automation resurfaces in triage.
	wfRun2ID := uuid.NewString()
	later := now.Add(time.Minute)
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO workflow_runs (id, workspace_id, workflow_id, status, trigger, error, created_by, created_at, finished_at)
		VALUES ($1, $2, $3, 'failed', 'schedule', 'run_timed_out', $4, $5, $5)`,
		wfRun2ID, wsID, wfID, ownerID, later); err != nil {
		t.Fatalf("seed second failed workflow run: %v", err)
	}
	resurfaced := env.fetchTriage(ownerToken, wsID, "kind=failure")
	if _, ok := hasTriageItem(resurfaced.Items, "failure:automation:"+wfRun2ID); !ok {
		t.Fatal("newer failed run on previously dismissed automation should resurface in triage")
	}

	// Retrying a previously dismissed failed run clears its dismissal marker so a subsequent failure resurfaces,
	// and a stale card holding the old failure_version must not dismiss the newer failure.
	retryResp := env.request(http.MethodPost, base+"/runs/"+pubRunID+"/retry", ownerToken, nil)
	expectStatus(t, retryResp, http.StatusOK, "retry dismissed run")
	var dismissedAt *time.Time
	if err := env.pool.QueryRow(ctx, `SELECT triage_dismissed_at FROM runs WHERE id = $1`, pubRunID).Scan(&dismissedAt); err != nil {
		t.Fatalf("check run triage_dismissed_at after retry: %v", err)
	}
	if dismissedAt != nil {
		t.Fatalf("retrying a run should clear triage_dismissed_at, got %v", dismissedAt)
	}

	// Simulate the retried run failing again on attempt 2.
	secondFailAt := now.Add(2 * time.Minute)
	if _, err := env.pool.Exec(ctx, `
		UPDATE runs
		SET state = 'failed', attempt_count = 2, failure_detail = 'second attempt failed', updated_at = $2
		WHERE id = $1`, pubRunID, secondFailAt); err != nil {
		t.Fatalf("fail retried run again: %v", err)
	}

	// Stale dismiss with the first failure's version must fail with 409 stale_failure_version and leave the new failure visible.
	staleDismiss := env.request(http.MethodPost, base+"/triage/failures/dismiss", memberToken, map[string]any{
		"source":          "run",
		"run_id":          pubRunID,
		"failure_version": pubRunVersion,
	})
	expectStatus(t, staleDismiss, http.StatusConflict, "stale card cannot dismiss newer failure")
	if errObj, _ := staleDismiss.body["error"].(map[string]any); errObj != nil {
		details, _ := errObj["details"].(map[string]any)
		if details["reason"] != "stale_failure_version" {
			t.Fatalf("stale dismiss reason = %v, want stale_failure_version", details["reason"])
		}
	}

	afterStale := env.fetchTriage(ownerToken, wsID, "kind=failure")
	newPubRunItem, ok := hasTriageItem(afterStale.Items, "failure:run:"+pubRunID)
	if !ok {
		t.Fatal("newer failure after retry must remain in triage after stale dismiss rejection")
	}
	newPubRunFailure, _ := newPubRunItem["failure"].(map[string]any)
	newPubRunVersion, _ := newPubRunFailure["failure_version"].(string)
	if newPubRunVersion == "" || newPubRunVersion == pubRunVersion {
		t.Fatalf("new failure_version = %q, want a new value distinct from %q", newPubRunVersion, pubRunVersion)
	}

	// Dismissing with the refreshed failure_version succeeds and clears the newer failure.
	expectStatus(t, env.request(http.MethodPost, base+"/triage/failures/dismiss", memberToken, map[string]any{
		"source":          "run",
		"run_id":          pubRunID,
		"failure_version": newPubRunVersion,
	}), http.StatusOK, "dismiss newer failure with refreshed failure_version")

	afterFreshDismiss := env.fetchTriage(ownerToken, wsID, "kind=failure")
	if _, stillThere := hasTriageItem(afterFreshDismiss.Items, "failure:run:"+pubRunID); stillThere {
		t.Fatal("newer failure should be cleared after dismissing with matching failure_version")
	}
}
