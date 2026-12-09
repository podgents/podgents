package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
	"github.com/podgents/podgents/server/internal/workflow"
)

type botTestEnv struct {
	*t05Env
	bots          *bot.Service
	vdesktopPool  *vdesktoppool.Service
	workflows     *workflow.Service
	notifications *notification.Service
	clockMu       sync.Mutex
	clock         time.Time
}

func (e *botTestEnv) now() time.Time {
	e.clockMu.Lock()
	defer e.clockMu.Unlock()
	return e.clock
}

func (e *botTestEnv) setNow(t time.Time) {
	e.clockMu.Lock()
	e.clock = t.UTC()
	e.clockMu.Unlock()
}

func (e *botTestEnv) advance(d time.Duration) {
	e.clockMu.Lock()
	e.clock = e.clock.Add(d)
	e.clockMu.Unlock()
}

type testBotMemoryRecaller struct {
	bots *bot.Service
}

func (r testBotMemoryRecaller) RecallForPrompt(ctx context.Context, workspaceID, agentID, cue string, limit int) ([]run.BotRecalledMemory, error) {
	items, err := r.bots.RecallForPrompt(ctx, workspaceID, agentID, cue, limit)
	if err != nil {
		return nil, err
	}
	out := make([]run.BotRecalledMemory, 0, len(items))
	for _, item := range items {
		out = append(out, run.BotRecalledMemory{
			ID:         item.Entry.ID,
			Kind:       item.Entry.Kind,
			Summary:    item.Entry.Summary,
			Content:    item.Entry.Content,
			Tags:       item.Entry.Tags,
			Importance: item.Entry.Importance,
			Pinned:     item.Entry.Pinned,
			Provenance: item.Entry.Provenance,
			Score:      item.Score,
			UpdatedAt:  item.Entry.UpdatedAt,
		})
	}
	return out, nil
}

func newBotTestEnv(t *testing.T, schema string) *botTestEnv {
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
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	hub := events.NewHub()
	notifService := notification.New(pool, logger)
	publisher := &events.Publisher{Journal: db, Hub: hub, Observers: []events.Observer{notifService}}

	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	skillService := skill.New(pool)
	agentService := agent.New(pool, secretVault, skillService, publisher,
		agent.Options{ElevationTTL: cfg.Agent.ElevationTTL, OfflineAfter: cfg.Machine.OfflineAfter, Logger: logger})
	topicService := topic.New(pool, agentService, publisher, topic.Options{Logger: logger})
	runService := run.New(pool, topicService, agentService, publisher, run.Options{
		Logger:              logger,
		RetryMaxAttempts:    cfg.Limits.RunRetryMaxAttempts,
		HeartbeatTimeout:    cfg.Limits.RunHeartbeatTimeout,
		ReconcileTimeout:    cfg.Limits.RunReconcileTimeout,
		ContextBudgetTokens: cfg.Limits.RunContextBudgetTokens,
		RetryBackoffBase:    time.Millisecond,
	})
	env := &botTestEnv{
		clock:         time.Now().UTC().Truncate(time.Second),
		notifications: notifService,
	}
	workflowService := workflow.New(pool, topicService, nil, workflow.Options{
		Logger:     logger,
		Now:        env.now,
		RunTimeout: cfg.Limits.AutomationRunTimeout,
	})
	env.workflows = workflowService
	botService := bot.New(pool, agentService, topicService, publisher, notifService, bot.Options{
		Logger:    logger,
		Now:       env.now,
		Vault:     secretVault,
		PublicURL: cfg.HTTP.PublicURL,
	})
	env.bots = botService
	agentService.SetBotSummaryLoader(botService)
	agentService.SetRunVisibility(topicService.NewRunVisibility(runService))
	workflowService.SetBotHook(botService)
	runService.SetBotMemoryRecaller(testBotMemoryRecaller{bots: botService})
	topicService.SetWorkflowEvents(workflowService)
	publisher.Observers = append(publisher.Observers, botService)

	machineService := machine.New(pool, machine.Options{Installer: testInstaller(t, cfg)})
	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{}, run.Reaper{})
	reapers.MarkPending("clusters", "applications")
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	server := httpapi.New(cfg, db, hub, auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Connections = connection.New(pool, secretVault)
	server.Files = fileService
	server.Fields = field.New(pool)
	server.Machines = machineService
	server.Agents = agentService
	server.Bots = botService
	server.VDesktopPool = vdesktoppool.New(pool, vdesktoppool.Options{
		Logger: logger,
		HasActiveViewers: func(workspaceID, agentID, sessionName string) bool {
			return server.BotStage.Status(workspaceID, agentID, sessionName).ViewerCount > 0
		},
	})
	env.vdesktopPool = server.VDesktopPool
	server.Skills = skillService
	server.Topics = topicService
	server.Runs = runService
	server.Workflows = workflowService
	server.Notifications = notifService
	server.FileVisibility = topicService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	server.Mailer = &captureMailer{}
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	env.t05Env = &t05Env{
		t07Env: &t07Env{
			t02Env: &t02Env{
				t: t, server: httpServer, pool: pool, store: db,
				identity: identityService, filesDir: filesDir, logs: logBuffer,
			},
			agents: agentService,
			topics: topicService,
		},
		runs:     runService,
		machines: machineService,
	}
	return env
}

func decodeArray(t *testing.T, resp response) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal(resp.raw, &out); err != nil {
		t.Fatalf("decode array from %s: %v", string(resp.raw), err)
	}
	return out
}

func decodeItems(t *testing.T, resp response) []map[string]any {
	t.Helper()
	var env struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(resp.raw, &env); err != nil {
		t.Fatalf("decode items from %s: %v", string(resp.raw), err)
	}
	return env.Items
}

func (e *botTestEnv) enrollDualToolMachine(token, workspaceID string, capacity int) (string, string) {
	e.t.Helper()
	connect := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens", token, nil)
	expectStatus(e.t, connect, http.StatusCreated, "create connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "dual-host", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0", "capacity": capacity,
	})
	expectStatus(e.t, enrolled, http.StatusCreated, "enroll machine")
	machineID, machineToken := str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
	hb := e.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": capacity,
		"tools": []map[string]any{
			{
				"tool": "claude-code", "installed": true, "version": "2.1.0",
				"authenticated": true, "version_supported": true,
				"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
			},
			{
				"tool": "codex", "installed": true, "version": "1.0.0",
				"authenticated": true, "version_supported": true,
				"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
			},
		},
	})
	expectStatus(e.t, hb, http.StatusOK, "dual tool heartbeat")
	return machineID, machineToken
}

func (e *botTestEnv) createDualSlotAgent(token, workspaceID, machineID, name, visibility string) string {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", token, map[string]any{
		"name":        name,
		"visibility":  visibility,
		"machine_id":  machineID,
		"tool":        "claude-code",
		"role_prompt": "You are " + name + ".",
		"runtime_pool": map[string]any{
			"scheduling_mode": "priority",
			"failover":        map[string]any{"enabled": false},
			"slots": []map[string]any{
				{
					"id": "primary", "enabled": true, "priority": 0, "weight": 1,
					"runtime_kind": "machine", "machine_id": machineID,
					"tool": "claude-code", "model": "claude-sonnet-4-5",
				},
				{
					"id": "cheap", "enabled": true, "priority": 1, "weight": 1,
					"runtime_kind": "machine", "machine_id": machineID,
					"tool": "codex", "model": "gpt-5-codex",
				},
			},
		},
	})
	expectStatus(e.t, resp, http.StatusCreated, "create dual-slot agent")
	return str(resp.body, "id")
}

// TestBotMigration0007Reversible checks that migrations down through 0007 roll back cleanly and reapply.
func TestBotMigration0007Reversible(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_mig_it")
	ctx := context.Background()

	// Roll back any migrations newer than 0015 first and verify 0018 drops topic_state_hash cleanly.
	var topRolled, rolled15 int64
	for {
		rolled, err := env.store.MigrateDown(ctx)
		if err != nil {
			t.Fatalf("MigrateDown failed: %v", err)
		}
		if topRolled == 0 {
			topRolled = rolled
		}
		if rolled == 18 {
			var hasTopicStateCol bool
			if err := env.pool.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM information_schema.columns
					WHERE table_schema = current_schema() AND table_name = 'run_contexts' AND column_name = 'topic_state_hash'
				)`).Scan(&hasTopicStateCol); err != nil {
				t.Fatalf("check topic_state_hash column: %v", err)
			}
			if hasTopicStateCol {
				t.Fatal("topic_state_hash column should be dropped after rolling back migration 18")
			}
		}
		if rolled <= 15 {
			rolled15 = rolled
			break
		}
	}
	if rolled15 != 15 {
		t.Fatalf("expected rollback of migration 15, got %d", rolled15)
	}

	rolled14, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 14 failed: %v", err)
	}
	if rolled14 != 14 {
		t.Fatalf("expected rollback of migration 14, got %d", rolled14)
	}
	var ctxReg *string
	if err := env.pool.QueryRow(ctx, `SELECT to_regclass('agent_bot_context_summaries')::text`).Scan(&ctxReg); err != nil {
		t.Fatalf("check agent_bot_context_summaries regclass: %v", err)
	}
	if ctxReg != nil {
		t.Fatalf("agent_bot_context_summaries should be dropped after MigrateDown 14, got %q", *ctxReg)
	}

	rolled13, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 13 failed: %v", err)
	}
	if rolled13 != 13 {
		t.Fatalf("expected rollback of migration 13, got %d", rolled13)
	}
	var memEntriesReg *string
	if err := env.pool.QueryRow(ctx, `SELECT to_regclass('agent_bot_memory_entries')::text`).Scan(&memEntriesReg); err != nil {
		t.Fatalf("check agent_bot_memory_entries regclass: %v", err)
	}
	if memEntriesReg != nil {
		t.Fatalf("agent_bot_memory_entries should be dropped after MigrateDown 13, got %q", *memEntriesReg)
	}

	rolled12, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 12 failed: %v", err)
	}
	if rolled12 != 12 {
		t.Fatalf("expected rollback of migration 12, got %d", rolled12)
	}

	rolled11, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 11 failed: %v", err)
	}
	if rolled11 != 11 {
		t.Fatalf("expected rollback of migration 11, got %d", rolled11)
	}

	rolled10, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 10 failed: %v", err)
	}
	if rolled10 != 10 {
		t.Fatalf("expected rollback of migration 10, got %d", rolled10)
	}
	var takeoversReg *string
	if err := env.pool.QueryRow(ctx, `SELECT to_regclass('agent_bot_takeovers')::text`).Scan(&takeoversReg); err != nil {
		t.Fatalf("check agent_bot_takeovers regclass: %v", err)
	}
	if takeoversReg != nil {
		t.Fatalf("agent_bot_takeovers should be dropped after MigrateDown 10, got %q", *takeoversReg)
	}

	rolled9, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 9 failed: %v", err)
	}
	if rolled9 != 9 {
		t.Fatalf("expected rollback of migration 9, got %d", rolled9)
	}
	var watchersReg *string
	if err := env.pool.QueryRow(ctx, `SELECT to_regclass('agent_bot_watchers')::text`).Scan(&watchersReg); err != nil {
		t.Fatalf("check agent_bot_watchers regclass: %v", err)
	}
	if watchersReg != nil {
		t.Fatalf("agent_bot_watchers should be dropped after MigrateDown 9, got %q", *watchersReg)
	}

	rolled8, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 8 failed: %v", err)
	}
	if rolled8 != 8 {
		t.Fatalf("expected rollback of migration 8, got %d", rolled8)
	}
	var hasOriginCol bool
	if err := env.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'agent_bot_wakeups' AND column_name = 'origin_user_id'
		)`).Scan(&hasOriginCol); err != nil {
		t.Fatalf("check origin_user_id column: %v", err)
	}
	if hasOriginCol {
		t.Fatal("origin_user_id column should be dropped after rolling back migration 8")
	}

	rolled7, err := env.store.MigrateDown(ctx)
	if err != nil {
		t.Fatalf("MigrateDown 7 failed: %v", err)
	}
	if rolled7 != 7 {
		t.Fatalf("expected rollback of migration 7, got %d", rolled7)
	}
	var reg *string
	if err := env.pool.QueryRow(ctx, `SELECT to_regclass('agent_bots')::text`).Scan(&reg); err != nil {
		t.Fatalf("check regclass: %v", err)
	}
	if reg != nil {
		t.Fatalf("agent_bots table should be dropped after MigrateDown, got %q", *reg)
	}

	applied, err := env.store.MigrateUp(ctx)
	if err != nil {
		t.Fatalf("MigrateUp after rollback failed: %v", err)
	}
	wantCount := int(topRolled - 7 + 1)
	if len(applied) != wantCount {
		t.Fatalf("expected re-applying migrations 7..%d (%d total), got %+v", topRolled, wantCount, applied)
	}
	for i, v := range applied {
		if v != int64(7+i) {
			t.Fatalf("expected re-applying migrations 7..%d in order, got %+v", topRolled, applied)
		}
	}
}

// TestBotLifecycleHistoryVisibilityAndTopicHome verifies enable/disable/re-enable history preservation,
// bot_home hiding in default topic lists, direct triggering without @mention, delegator guards,
// and visibility synchronization when toggling an agent from public to private.
func TestBotLifecycleHistoryVisibilityAndTopicHome(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_lifecycle_it")
	ownerToken, ownerID := env.registerUser("owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("member@example.dev", "Member")

	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Bot Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	// Add second user as regular member directly into workspace_members.
	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		wsID, memberID); err != nil {
		t.Fatalf("add workspace member: %v", err)
	}

	machineID, machineToken := env.enrollMachine(ownerToken, wsID, 4)
	agentID := env.createRunAgent(ownerToken, wsID, machineID, "OpsBot")
	otherID := env.createRunAgent(ownerToken, wsID, machineID, "PlainAgent")
	_ = otherID

	// Unconfigured bot returns disabled view.
	before := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot", ownerToken, nil)
	expectStatus(t, before, http.StatusOK, "get unconfigured bot")
	if before.body["configured"] != false || before.body["enabled"] != false {
		t.Fatalf("expected unconfigured disabled view, got %s", before.raw)
	}
	if st, _ := before.body["status"].(map[string]any); str(st, "state") != bot.StateDisabled {
		t.Fatalf("state = %v, want disabled", st)
	}

	// Enable bot: creates public bot_home topic and empty memory row.
	enabled := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/enable", ownerToken, nil)
	expectStatus(t, enabled, http.StatusOK, "enable bot")
	homeTopicID := str(enabled.body, "home_topic_id")
	if homeTopicID == "" || enabled.body["enabled"] != true || str(enabled.body, "delegated_by") != ownerID {
		t.Fatalf("unexpected enabled bot: %s", enabled.raw)
	}
	if st, _ := enabled.body["status"].(map[string]any); str(st, "state") != bot.StateSleeping {
		t.Fatalf("enabled state = %v, want sleeping", st)
	}

	// Agent list ?bot=true filters and sets X-PodGents-Count-bot.
	botAgentsResp := env.request(http.MethodGet, base+"/agents?bot=true", ownerToken, nil)
	expectStatus(t, botAgentsResp, http.StatusOK, "list bot agents")
	botAgents := decodeArray(t, botAgentsResp)
	if len(botAgents) != 1 || str(botAgents[0], "id") != agentID {
		t.Fatalf("expected only OpsBot in ?bot=true, got %s", botAgentsResp.raw)
	}
	if got := botAgentsResp.headers.Get("X-PodGents-Count-bot"); got != "1" {
		t.Fatalf("X-PodGents-Count-bot = %q, want 1", got)
	}
	if bSum, _ := botAgents[0]["bot"].(map[string]any); bSum == nil || bSum["enabled"] != true || str(bSum, "home_topic_id") != homeTopicID {
		t.Fatalf("agent summary missing bot block: %s", botAgentsResp.raw)
	}

	// Standard topic creation vs bot_home filtering.
	stdTopic := env.createMentionTopic(ownerToken, wsID, otherID, "Regular", "hello")
	stdTopicID := str(stdTopic, "id")
	// Drain mention run on otherID so claims below only reflect OpsBot.
	otherLease := leaseOf(t, env.claim(machineToken), "claim plain agent")
	_ = env.startRun(machineToken, str(otherLease, "run_id"), str(otherLease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, stdTopicID, otherID),
	})
	_ = env.reportResult(machineToken, str(otherLease, "run_id"), map[string]any{
		"attempt_id": str(otherLease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})

	defaultTopics := decodeItems(t, env.request(http.MethodGet, base+"/topics", ownerToken, nil))
	if len(defaultTopics) != 1 || str(defaultTopics[0], "id") != stdTopicID {
		t.Fatalf("default topic list must exclude bot_home: %+v", defaultTopics)
	}
	homeTopics := decodeItems(t, env.request(http.MethodGet, base+"/topics?kind=bot_home", ownerToken, nil))
	if len(homeTopics) != 1 || str(homeTopics[0], "id") != homeTopicID || str(homeTopics[0], "kind") != "bot_home" {
		t.Fatalf("kind=bot_home mismatch: %+v", homeTopics)
	}
	allTopics := decodeItems(t, env.request(http.MethodGet, base+"/topics?kind=all", ownerToken, nil))
	if len(allTopics) != 2 {
		t.Fatalf("kind=all expected 2 topics, got %d", len(allTopics))
	}

	// Posting in bot_home WITHOUT @mention triggers OpsBot under speaker's origin_user_id.
	postResp := env.request(http.MethodPost, base+"/topics/"+homeTopicID+"/messages", memberToken, map[string]any{
		"body_format": "markdown",
		"body":        "Check production disk usage without mentioning you.",
	})
	expectStatus(t, postResp, http.StatusOK, "member post in public bot_home")
	lease := leaseOf(t, env.claim(machineToken), "claim direct bot_home run")
	if str(lease, "agent_id") != agentID || str(lease, "topic_id") != homeTopicID {
		t.Fatalf("unexpected lease: agent=%s topic=%s", str(lease, "agent_id"), str(lease, "topic_id"))
	}
	var originUserID string
	if err := env.pool.QueryRow(context.Background(), `SELECT origin_user_id::text FROM runs WHERE id = $1`, str(lease, "run_id")).Scan(&originUserID); err != nil {
		t.Fatalf("query origin_user_id: %v", err)
	}
	if originUserID != memberID {
		t.Fatalf("human message in public bot_home must run under speaker %s, got %s", memberID, originUserID)
	}
	_ = env.startRun(machineToken, str(lease, "run_id"), str(lease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, agentID),
	})
	_ = env.reportResult(machineToken, str(lease, "run_id"), map[string]any{
		"attempt_id": str(lease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "replied", "duration_ms": 20,
		"reply": map[string]any{"body_format": "markdown", "body": "Disk looks healthy."},
	})

	// Persist memory and todo, disable bot, then re-enable and verify history preservation.
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+agentID+"/bot/memory", ownerToken,
		map[string]any{"content": "Keep an eye on Redis latency."}), http.StatusOK, "set memory")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/todos", ownerToken,
		map[string]any{"title": "Rotate TLS cert"}), http.StatusCreated, "create todo")

	disabled := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/disable", ownerToken, nil)
	expectStatus(t, disabled, http.StatusOK, "disable bot")
	if disabled.body["enabled"] != false || str(disabled.body, "home_topic_id") != homeTopicID {
		t.Fatalf("disable must preserve home_topic_id: %s", disabled.raw)
	}

	reEnabled := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/enable", ownerToken, nil)
	expectStatus(t, reEnabled, http.StatusOK, "re-enable bot")
	if str(reEnabled.body, "home_topic_id") != homeTopicID {
		t.Fatalf("re-enable created new home_topic_id %s, want %s", str(reEnabled.body, "home_topic_id"), homeTopicID)
	}
	mem := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot/memory", ownerToken, nil)
	expectStatus(t, mem, http.StatusOK, "get memory after re-enable")
	if str(mem.body, "content") != "Keep an eye on Redis latency." {
		t.Fatalf("memory lost across disable/enable: %s", mem.raw)
	}
	todos := decodeArray(t, env.request(http.MethodGet, base+"/agents/"+agentID+"/bot/todos", ownerToken, nil))
	if len(todos) != 1 || str(todos[0], "title") != "Rotate TLS cert" {
		t.Fatalf("todos lost across disable/enable: %+v", todos)
	}

	// Owner cannot set delegated_by to another user.
	badDelegate := env.request(http.MethodPatch, base+"/agents/"+agentID+"/bot", ownerToken,
		map[string]any{"delegated_by": memberID})
	expectStatus(t, badDelegate, http.StatusForbidden, "reject delegating to another user")

	// Flipping public agent -> private hides bot_home from other members and resets delegated_by.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE agent_bots SET delegated_by = $1 WHERE agent_id = $2`, memberID, agentID); err != nil {
		t.Fatalf("seed delegated_by: %v", err)
	}
	privBody := agentBody(machineID, "OpsBot", "private", "claude-code")
	privBody["role_prompt"] = "You are OpsBot."
	flip := env.request(http.MethodPut, base+"/agents/"+agentID, ownerToken, privBody)
	expectStatus(t, flip, http.StatusOK, "flip agent private")
	var homeVis string
	if err := env.pool.QueryRow(context.Background(), `SELECT visibility FROM topics WHERE id = $1`, homeTopicID).Scan(&homeVis); err != nil {
		t.Fatalf("query home topic visibility: %v", err)
	}
	if homeVis != "private" {
		t.Fatalf("bot_home visibility = %q, want private", homeVis)
	}
	afterFlip := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot", ownerToken, nil)
	expectStatus(t, afterFlip, http.StatusOK, "get bot after flip")
	if str(afterFlip.body, "delegated_by") != ownerID {
		t.Fatalf("delegated_by = %s, want reset to creator %s", str(afterFlip.body, "delegated_by"), ownerID)
	}
}

// TestBotMemoryTodosFollowupsAndOptimisticLock verifies byte limits, If-Match optimistic locking,
// todo deletion skipping linked followups, the 32-pending followup cap, and SSE event journal persistence.
func TestBotMemoryTodosFollowupsAndOptimisticLock(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_data_it")
	token, _ := env.registerUser("owner@example.dev", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Data Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, _ := env.enrollMachine(token, wsID, 2)
	agentID := env.createRunAgent(token, wsID, machineID, "MemoBot")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/enable", token, nil), http.StatusOK, "enable")

	// Memory set, optimistic lock, append, 32 KiB UTF-8 cap, clear.
	m1 := env.request(http.MethodPut, base+"/agents/"+agentID+"/bot/memory", token, map[string]any{"content": "line 1"})
	expectStatus(t, m1, http.StatusOK, "set memory")
	v1Num := int(m1.body["version"].(float64))

	staleMem := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID+"/bot/memory", token,
		map[string]any{"content": "stale"}, map[string]string{"If-Match": fmt.Sprintf(`"%d"`, v1Num+99)})
	expectStatus(t, staleMem, http.StatusPreconditionFailed, "stale memory If-Match")

	m2 := env.requestWithHeaders(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/append", token,
		map[string]any{"content": "line 2"}, map[string]string{"If-Match": fmt.Sprintf(`"%d"`, v1Num)})
	expectStatus(t, m2, http.StatusOK, "append memory")
	if !strings.Contains(str(m2.body, "content"), "line 1") || !strings.Contains(str(m2.body, "content"), "line 2") {
		t.Fatalf("unexpected appended memory: %s", m2.raw)
	}

	// Exact 32768 bytes succeeds; 32769 bytes fails (using 3-byte UTF-8 rune to verify byte, not rune, cap).
	if got := int(m2.body["max_bytes"].(float64)); got != bot.DefaultMemoryMaxBytes {
		t.Fatalf("memory max_bytes = %d, want %d", got, bot.DefaultMemoryMaxBytes)
	}
	exactLimit := strings.Repeat("a", bot.DefaultMemoryMaxBytes)
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+agentID+"/bot/memory", token,
		map[string]any{"content": exactLimit}), http.StatusOK, "exact 32768 bytes")
	overLimit := strings.Repeat("中", bot.DefaultMemoryMaxBytes/3+1) // 10923 * 3 = 32769 bytes
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+agentID+"/bot/memory", token,
		map[string]any{"content": overLimit}), http.StatusBadRequest, "over 32768 UTF-8 bytes")

	cleared := env.request(http.MethodDelete, base+"/agents/"+agentID+"/bot/memory", token, nil)
	expectStatus(t, cleared, http.StatusOK, "clear memory")
	if str(cleared.body, "content") != "" || int(cleared.body["size_bytes"].(float64)) != 0 {
		t.Fatalf("memory not cleared: %s", cleared.raw)
	}

	// Todo CRUD + If-Match + deleting todo marks linked scheduled followup skipped_done.
	todoResp := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/todos", token,
		map[string]any{"title": "Check PR #42", "note": "wait for CI"})
	expectStatus(t, todoResp, http.StatusCreated, "create todo")
	todoID := str(todoResp.body, "id")

	expectStatus(t, env.requestWithHeaders(http.MethodPatch, base+"/agents/"+agentID+"/bot/todos/"+todoID, token,
		map[string]any{"title": "stale"}, map[string]string{"If-Match": `"99"`}), http.StatusPreconditionFailed, "stale todo If-Match")

	linkedFup := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{
		"prompt": "Check PR #42 CI", "in_seconds": 600, "todo_id": todoID,
	})
	expectStatus(t, linkedFup, http.StatusCreated, "create linked followup")
	linkedFupID := str(linkedFup.body, "id")

	expectStatus(t, env.request(http.MethodDelete, base+"/agents/"+agentID+"/bot/todos/"+todoID, token, nil),
		http.StatusNoContent, "delete todo")

	var fupStatus, fupReason string
	if err := env.pool.QueryRow(context.Background(),
		`SELECT status, reason FROM agent_bot_wakeups WHERE id = $1`, linkedFupID).Scan(&fupStatus, &fupReason); err != nil {
		t.Fatalf("query linked followup: %v", err)
	}
	if fupStatus != bot.WakeupSkippedDone || fupReason != "todo_deleted" {
		t.Fatalf("linked followup after todo delete = (%q, %q), want (skipped_done, todo_deleted)", fupStatus, fupReason)
	}

	// 32 pending followups succeed; 33rd fails with 409 conflict; cancelling one frees a slot.
	var firstID string
	for i := 0; i < bot.MaxPendingFollowups; i++ {
		r := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{
			"prompt": fmt.Sprintf("fup-%d", i), "in_seconds": 3600 + i,
		})
		expectStatus(t, r, http.StatusCreated, fmt.Sprintf("create followup %d", i))
		if i == 0 {
			firstID = str(r.body, "id")
		}
	}
	overCap := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{
		"prompt": "fup-overflow", "in_seconds": 7200,
	})
	expectStatus(t, overCap, http.StatusConflict, "33rd pending followup rejected")

	cancelled := env.request(http.MethodDelete, base+"/agents/"+agentID+"/bot/followups/"+firstID, token, nil)
	expectStatus(t, cancelled, http.StatusOK, "cancel followup")
	if str(cancelled.body, "status") != bot.WakeupCancelled {
		t.Fatalf("cancelled followup status = %s", cancelled.raw)
	}
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{
		"prompt": "fup-replacement", "in_seconds": 7200,
	}), http.StatusCreated, "followup succeeds after cancel")

	// Verify all four bot.* SSE events are persisted in event_journal.
	rows, err := env.pool.Query(context.Background(),
		`SELECT DISTINCT type FROM event_journal WHERE workspace_id = $1 AND type LIKE 'bot.%'`, wsID)
	if err != nil {
		t.Fatalf("query event_journal: %v", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var et string
		if err := rows.Scan(&et); err != nil {
			t.Fatal(err)
		}
		seen[et] = true
	}
	for _, want := range []v1.EventType{v1.EventBotUpdated, v1.EventBotMemoryUpdated, v1.EventBotTodoUpdated, v1.EventBotWakeupUpdated} {
		if !seen[string(want)] {
			t.Fatalf("missing SSE event %q in event_journal (seen=%v)", want, seen)
		}
	}
}

// TestBotGuardrailsQuietHoursBudgetCooldownAndHeartbeat verifies scheduler skip/defer semantics:
// skipped_done for completed todos, quiet hours (with manual wake bypass), cooldown deferral,
// daily wake limit + single budget_reached notification, daily token budget, heartbeat, pause, and needs_you.
func TestBotGuardrailsQuietHoursBudgetCooldownAndHeartbeat(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_guardrails_it")
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	// Start at 23:00 Asia/Shanghai (inside quiet hours 22:00..08:00).
	env.setNow(time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai).UTC())

	token, ownerID := env.registerUser("owner@example.dev", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Guard Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollMachine(token, wsID, 4)
	agentID := env.createRunAgent(token, wsID, machineID, "GuardBot")

	en := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/enable", token, map[string]any{
		"daily_wake_limit":          2,
		"min_wake_interval_seconds": 300,
		"quiet_hours": map[string]any{
			"enabled": true, "start": "22:00", "end": "08:00", "timezone": "Asia/Shanghai",
		},
	})
	expectStatus(t, en, http.StatusOK, "enable with guardrails")
	homeTopicID := str(en.body, "home_topic_id")

	// 1. Quiet hours defers one-shot followup until window end (08:00), while manual wake still bypasses quiet hours.
	qhFup := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{
		"prompt": "night check", "in_seconds": 30,
	})
	expectStatus(t, qhFup, http.StatusCreated, "schedule night followup")
	env.advance(60 * time.Second)
	env.bots.ScanDue(context.Background())

	var st, qhReason string
	var deferredAt time.Time
	var qhFinished *time.Time
	if err := env.pool.QueryRow(context.Background(),
		`SELECT status, reason, scheduled_at, finished_at FROM agent_bot_wakeups WHERE id = $1`,
		str(qhFup.body, "id")).Scan(&st, &qhReason, &deferredAt, &qhFinished); err != nil {
		t.Fatal(err)
	}
	wantQuietEnd := time.Date(2026, 6, 2, 8, 0, 0, 0, shanghai).UTC()
	if st != bot.WakeupScheduled || qhReason != "quiet_hours_deferred" || !deferredAt.UTC().Equal(wantQuietEnd) || qhFinished != nil {
		t.Fatalf("night followup = (%q, %q, %s, %v), want (scheduled, quiet_hours_deferred, %s, nil)",
			st, qhReason, deferredAt.UTC(), qhFinished, wantQuietEnd)
	}

	manualWake := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/wake", token, map[string]any{"prompt": "urgent"})
	expectStatus(t, manualWake, http.StatusAccepted, "manual wake bypasses quiet hours")
	lease := leaseOf(t, env.claim(machineToken), "claim manual wake")
	_ = env.startRun(machineToken, str(lease, "run_id"), str(lease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, agentID),
	})
	_ = env.reportResult(machineToken, str(lease, "run_id"), map[string]any{
		"attempt_id": str(lease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})

	// Once quiet hours end at 08:00 Asia/Shanghai, the deferred followup dispatches instead of being lost.
	env.setNow(wantQuietEnd.Add(time.Minute))
	env.bots.ScanDue(context.Background())
	if err := env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(qhFup.body, "id")).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != bot.WakeupQueued {
		t.Fatalf("deferred followup after quiet hours = %q, want queued", st)
	}
	qhLease := leaseOf(t, env.claim(machineToken), "claim deferred followup")
	_ = env.startRun(machineToken, str(qhLease, "run_id"), str(qhLease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, agentID),
	})
	_ = env.reportResult(machineToken, str(qhLease, "run_id"), map[string]any{
		"attempt_id": str(qhLease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})

	// Move to next day 10:00 Asia/Shanghai (outside quiet hours, fresh daily window).
	env.setNow(time.Date(2026, 6, 3, 10, 0, 0, 0, shanghai).UTC())

	// 2. Completed linked todo -> skipped_done with zero work queued.
	todo := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/todos", token, map[string]any{"title": "already fixed"})
	expectStatus(t, todo, http.StatusCreated, "create todo")
	doneFup := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{
		"prompt": "verify fix", "in_seconds": 30, "todo_id": str(todo.body, "id"),
	})
	expectStatus(t, doneFup, http.StatusCreated, "create todo followup")
	expectStatus(t, env.request(http.MethodPatch, base+"/agents/"+agentID+"/bot/todos/"+str(todo.body, "id"), token,
		map[string]any{"status": "done"}), http.StatusOK, "mark todo done")
	env.advance(60 * time.Second)
	env.bots.ScanDue(context.Background())

	if err := env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(doneFup.body, "id")).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != bot.WakeupSkippedDone {
		t.Fatalf("completed-todo followup status = %q, want skipped_done", st)
	}

	// 3. Two due followups inside min_wake_interval_seconds=300: first runs, second defers.
	f1 := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{"prompt": "first", "in_seconds": 10})
	f2 := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{"prompt": "second", "in_seconds": 20})
	expectStatus(t, f1, http.StatusCreated, "f1")
	expectStatus(t, f2, http.StatusCreated, "f2")
	env.advance(30 * time.Second)
	env.bots.ScanDue(context.Background())

	var f1Status, f2Status, f2Reason string
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(f1.body, "id")).Scan(&f1Status)
	_ = env.pool.QueryRow(context.Background(), `SELECT status, reason FROM agent_bot_wakeups WHERE id = $1`, str(f2.body, "id")).Scan(&f2Status, &f2Reason)
	if f1Status != bot.WakeupQueued {
		t.Fatalf("f1 status = %q, want queued", f1Status)
	}
	if f2Status != bot.WakeupScheduled || f2Reason != "cooldown_deferred" {
		t.Fatalf("f2 expected deferred by cooldown, got (%q, %q)", f2Status, f2Reason)
	}
	// Finish f1 and confirm scheduled followup renders readable Chinese trigger intro.
	l1 := leaseOf(t, env.claim(machineToken), "claim f1")
	if dyn := str(l1, "dynamic_context"); !strings.Contains(dyn, "到达定时唤醒计划") || strings.Contains(dyn, "这轮轮到你：schedule") {
		t.Fatalf("scheduled followup prompt must render readable trigger text:\n%s", dyn)
	}
	_ = env.startRun(machineToken, str(l1, "run_id"), str(l1, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, agentID),
	})
	_ = env.reportResult(machineToken, str(l1, "run_id"), map[string]any{
		"attempt_id": str(l1, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})

	// Advance past cooldown -> f2 dispatches (2nd wake today, hits daily_wake_limit=2).
	env.advance(310 * time.Second)
	env.bots.ScanDue(context.Background())
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(f2.body, "id")).Scan(&f2Status)
	if f2Status != bot.WakeupQueued {
		t.Fatalf("f2 after cooldown = %q, want queued", f2Status)
	}
	l2 := leaseOf(t, env.claim(machineToken), "claim f2")
	_ = env.startRun(machineToken, str(l2, "run_id"), str(l2, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, agentID),
	})
	_ = env.reportResult(machineToken, str(l2, "run_id"), map[string]any{
		"attempt_id": str(l2, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})

	// 4. Third and fourth due followups hit daily_wake_limit=2 -> skipped_budget + exactly ONE notification.
	f3 := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{"prompt": "third", "in_seconds": 10})
	f4 := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{"prompt": "fourth", "in_seconds": 15})
	expectStatus(t, f3, http.StatusCreated, "f3")
	expectStatus(t, f4, http.StatusCreated, "f4")
	env.advance(310 * time.Second)
	env.bots.ScanDue(context.Background())

	var f3Status, f4Status string
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(f3.body, "id")).Scan(&f3Status)
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(f4.body, "id")).Scan(&f4Status)
	if f3Status != bot.WakeupSkippedBudget || f4Status != bot.WakeupSkippedBudget {
		t.Fatalf("expected skipped_budget, got f3=%q f4=%q", f3Status, f4Status)
	}
	var notifCount int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM notifications WHERE workspace_id = $1 AND recipient_user_id = $2 AND type = $3`,
		wsID, ownerID, notification.TypeBotBudgetReached).Scan(&notifCount); err != nil {
		t.Fatal(err)
	}
	if notifCount != 1 {
		t.Fatalf("expected exactly 1 bot.budget_reached notification per day, got %d", notifCount)
	}
	view := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot", token, nil)
	if stMap, _ := view.body["status"].(map[string]any); str(stMap, "state") != bot.StateBudgetReached {
		t.Fatalf("expected state=budget_reached, got %s", view.raw)
	}

	// 5. Daily token budget enforcement: raise wake limit, set daily_token_budget=1000, seed 1200 usage today.
	expectStatus(t, env.request(http.MethodPatch, base+"/agents/"+agentID+"/bot", token, map[string]any{
		"daily_wake_limit":   50,
		"daily_token_budget": 1000,
	}), http.StatusOK, "set token budget")
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE run_attempts SET created_at = $1, started_at = $1, usage = '{"input_tokens":700,"output_tokens":500}'::jsonb WHERE run_id = $2`,
		env.now().Add(-time.Minute), str(l2, "run_id")); err != nil {
		t.Fatalf("seed run_attempts usage: %v", err)
	}
	fTok := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/followups", token, map[string]any{"prompt": "over token", "in_seconds": 10})
	expectStatus(t, fTok, http.StatusCreated, "fTok")
	env.advance(310 * time.Second)
	env.bots.ScanDue(context.Background())
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(fTok.body, "id")).Scan(&st)
	if st != bot.WakeupSkippedBudget {
		t.Fatalf("over-token followup status = %q, want skipped_budget", st)
	}

	// 6. Heartbeat + Pause + NeedsYou precedence.
	expectStatus(t, env.request(http.MethodPatch, base+"/agents/"+agentID+"/bot", token, map[string]any{
		"daily_token_budget":         0,
		"heartbeat_enabled":          true,
		"heartbeat_interval_minutes": 10,
	}), http.StatusOK, "enable heartbeat")

	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/pause", token, nil), http.StatusOK, "pause bot")
	pausedView := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot", token, nil)
	if stMap, _ := pausedView.body["status"].(map[string]any); str(stMap, "state") != bot.StatePaused {
		t.Fatalf("expected paused state, got %s", pausedView.raw)
	}

	// Unexpired 'requested' operation_journal row flips state to needs_you (beats paused).
	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO operation_journal (id, workspace_id, agent_id, permission_point, target_resource, params_digest, state, requested_by, expires_at)
		 VALUES ($1, $2, $3, 'app.release.deploy', 'app-1', 'sha256:test', 'requested', $4, $5)`,
		uuid.NewString(), wsID, agentID, ownerID, env.now().Add(10*time.Minute)); err != nil {
		t.Fatalf("insert operation_journal row: %v", err)
	}
	needsView := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot", token, nil)
	if stMap, _ := needsView.body["status"].(map[string]any); str(stMap, "state") != bot.StateNeedsYou {
		t.Fatalf("expected needs_you state over paused, got %s", needsView.raw)
	}

	// Resume and advance past heartbeat interval -> fires exactly 1 heartbeat even on repeated ScanDue.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/resume", token, nil), http.StatusOK, "resume bot")
	env.advance(11 * time.Minute)
	env.bots.ScanDue(context.Background())
	env.bots.ScanDue(context.Background())

	var hbCount int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM agent_bot_wakeups WHERE agent_id = $1 AND source = 'heartbeat' AND status = 'queued'`,
		agentID).Scan(&hbCount); err != nil {
		t.Fatal(err)
	}
	if hbCount != 1 {
		t.Fatalf("expected exactly 1 queued heartbeat wakeup, got %d", hbCount)
	}
}

// TestBotPromptCacheInvarianceSlotOverrideNoReplyAndSelfAuth checks:
// - slot_id override selects the designated runtime pool slot ("cheap" codex)
// - bot_home skips first-run topic auto-rename and injects Bot dynamic context + fixed browser session
// - prompt_prefix and prompt_prefix_hash stay byte-identical when MEMORY.md and todos mutate
// - agent run tokens with collab.topic.message can manage self bot data, never another agent's bot
// - NO_REPLY settles wakeup as 'silent' with zero chat messages and zero notifications
func TestBotPromptCacheInvarianceSlotOverrideNoReplyAndSelfAuth(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_run_it")
	token, _ := env.registerUser("owner@example.dev", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Run Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 4)
	botA := env.createDualSlotAgent(token, wsID, machineID, "BotA", "public")
	botB := env.createDualSlotAgent(token, wsID, machineID, "BotB", "public")

	// Grant BotA only collab.topic.message (no workspace.agent.manage_any).
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botA+"/permissions", token,
		map[string]any{"permission_points": []string{string(v1.PermTopicMessage)}}), http.StatusOK, "grant BotA topic.message")

	enA := env.request(http.MethodPost, base+"/agents/"+botA+"/bot/enable", token, nil)
	expectStatus(t, enA, http.StatusOK, "enable BotA")
	homeA := str(enA.body, "home_topic_id")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botB+"/bot/enable", token, nil), http.StatusOK, "enable BotB")

	// First silent wake on cheap slot.
	w1 := env.request(http.MethodPost, base+"/agents/"+botA+"/bot/wake", token, map[string]any{
		"prompt": "quiet inspection", "slot_id": "cheap",
	})
	expectStatus(t, w1, http.StatusAccepted, "wake 1")
	w1ID := str(w1.body, "id")

	lease1 := leaseOf(t, env.claim(machineToken), "claim wake 1")
	if str(lease1, "tool") != "codex" || str(lease1, "model") != "gpt-5-codex" {
		t.Fatalf("slot_id=cheap should select codex/gpt-5-codex, got %s/%s", str(lease1, "tool"), str(lease1, "model"))
	}
	prefix1 := str(lease1, "prompt_prefix")
	hash1 := str(lease1, "prompt_prefix_hash")
	dyn1 := str(lease1, "dynamic_context")
	if strings.Contains(dyn1, "第一次运行") || strings.Contains(dyn1, "--title") {
		t.Fatalf("bot_home first run must not instruct topic auto-rename:\n%s", dyn1)
	}
	for _, want := range []string{"## Bot 上下文", "quiet inspection", "NO_REPLY", bot.BrowserSessionName(botA)} {
		if !strings.Contains(dyn1, want) {
			t.Fatalf("dynamic_context missing %q:\n%s", want, dyn1)
		}
	}

	// Agent run token can update own memory/todos/followups, and is blocked from touching BotB.
	runToken := str(lease1, "run_token")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botA+"/bot/memory/append", runToken,
		map[string]any{"content": "Learned staging endpoint is healthy."}), http.StatusOK, "agent appends own memory")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botA+"/bot/todos", runToken,
		map[string]any{"title": "Recheck cache hit ratio"}), http.StatusCreated, "agent adds own todo")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botA+"/bot/followups", runToken,
		map[string]any{"prompt": "later check", "in_seconds": 3600}), http.StatusCreated, "agent schedules own followup")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botB+"/bot/memory/append", runToken,
		map[string]any{"content": "hijack"}), http.StatusForbidden, "agent blocked from mutating other bot memory")

	// Start & settle wake 1 with NO_REPLY -> status='silent', 0 chat messages, 0 notifications.
	_ = env.startRun(machineToken, str(lease1, "run_id"), str(lease1, "attempt_id"), map[string]any{
		"tool": "codex", "tool_version": "1.0.0", "model": "gpt-5-codex",
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeA, botA),
	})
	expectStatus(t, env.reportResult(machineToken, str(lease1, "run_id"), map[string]any{
		"attempt_id": str(lease1, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 25,
	}), http.StatusOK, "report NO_REPLY")

	var w1Status string
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, w1ID).Scan(&w1Status)
	if w1Status != bot.WakeupSilent {
		t.Fatalf("NO_REPLY wakeup status = %q, want silent", w1Status)
	}
	var msgCount, notifCount int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE topic_id = $1`, homeA).Scan(&msgCount)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM notifications WHERE workspace_id = $1`, wsID).Scan(&notifCount)
	if msgCount != 0 || notifCount != 0 {
		t.Fatalf("silent wakeup must emit 0 messages and 0 notifications, got messages=%d notifications=%d", msgCount, notifCount)
	}

	// Second wake on the same slot after mutating MEMORY.md and todos: prompt_prefix and hash stay byte-identical.
	w2 := env.request(http.MethodPost, base+"/agents/"+botA+"/bot/wake", token, map[string]any{
		"prompt": "second check", "slot_id": "cheap",
	})
	expectStatus(t, w2, http.StatusAccepted, "wake 2")
	lease2 := leaseOf(t, env.claim(machineToken), "claim wake 2")
	if str(lease2, "prompt_prefix") != prefix1 || str(lease2, "prompt_prefix_hash") != hash1 {
		t.Fatalf("prompt_prefix changed after memory/todo mutation! hash1=%s hash2=%s", hash1, str(lease2, "prompt_prefix_hash"))
	}
	dyn2 := str(lease2, "dynamic_context")
	for _, want := range []string{"Learned staging endpoint is healthy.", "Recheck cache hit ratio", "second check"} {
		if !strings.Contains(dyn2, want) {
			t.Fatalf("second dynamic_context missing %q:\n%s", want, dyn2)
		}
	}
	_ = env.startRun(machineToken, str(lease2, "run_id"), str(lease2, "attempt_id"), map[string]any{
		"tool": "codex", "tool_version": "1.0.0", "model": "gpt-5-codex",
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeA, botA),
	})
	expectStatus(t, env.reportResult(machineToken, str(lease2, "run_id"), map[string]any{
		"attempt_id": str(lease2, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "replied", "duration_ms": 30,
		"reply": map[string]any{"body_format": "markdown", "body": "Cache ratio is 94%."},
	}), http.StatusOK, "report replied")

	var w2Status string
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_wakeups WHERE id = $1`, str(w2.body, "id")).Scan(&w2Status)
	if w2Status != bot.WakeupCompleted {
		t.Fatalf("replied wakeup status = %q, want completed", w2Status)
	}
}

// TestBotWorkflowRoutineReusesHomeTopicAndGuardrails verifies bot routines auto-fill home_topic_id,
// reuse it without creating throwaway topics, pass slot_id through, stay silent on NO_REPLY,
// and honor quiet hours and daily wake budget on scheduled scans.
func TestBotWorkflowRoutineReusesHomeTopicAndGuardrails(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_workflow_it")
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	// Start outside quiet hours: 10:00 Asia/Shanghai.
	env.setNow(time.Date(2026, 6, 3, 10, 0, 0, 0, shanghai).UTC())

	token, ownerID := env.registerUser("owner@example.dev", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Routine Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 4)
	botID := env.createDualSlotAgent(token, wsID, machineID, "RoutineBot", "public")
	en := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", token, map[string]any{
		"daily_wake_limit":          1,
		"min_wake_interval_seconds": 60,
		"quiet_hours": map[string]any{
			"enabled": true, "start": "22:00", "end": "08:00", "timezone": "Asia/Shanghai",
		},
	})
	expectStatus(t, en, http.StatusOK, "enable bot")
	homeTopicID := str(en.body, "home_topic_id")

	// Create routine omitting target_topic_id, silent_on_no_reply, and step agent_id.
	autoResp := env.request(http.MethodPost, base+"/automations", token, map[string]any{
		"name":         "Health sweep",
		"enabled":      true,
		"bot_agent_id": botID,
		"slot_id":      "cheap",
		"trigger": map[string]any{
			"kind": "schedule", "mode": "cron", "cron": "0 * * * *", "timezone": "Asia/Shanghai",
		},
		"steps": []map[string]any{
			{"id": "sweep", "kind": "agent", "instruction": "Inspect cluster health; reply NO_REPLY if fine."},
		},
	})
	expectStatus(t, autoResp, http.StatusCreated, "create bot routine")
	autoID := str(autoResp.body, "id")
	if str(autoResp.body, "target_topic_id") != homeTopicID || autoResp.body["silent_on_no_reply"] != true {
		t.Fatalf("routine did not auto-fill home_topic_id/silent_on_no_reply: %s", autoResp.raw)
	}

	listed := decodeArray(t, env.request(http.MethodGet, base+"/automations?bot_agent_id="+botID, token, nil))
	if len(listed) != 1 || str(listed[0], "id") != autoID {
		t.Fatalf("list automations by bot_agent_id failed: %+v", listed)
	}

	// Scheduled scan during quiet hours -> skipped_quiet_hours, no workflow run created.
	env.setNow(time.Date(2026, 6, 3, 23, 0, 0, 0, shanghai).UTC())
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE workflows SET next_run_at = $1 WHERE id = $2`, env.now().Add(-time.Minute), autoID); err != nil {
		t.Fatal(err)
	}
	env.workflows.ScanDue(context.Background())

	var wfRunCount int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM workflow_runs WHERE workflow_id = $1`, autoID).Scan(&wfRunCount)
	if wfRunCount != 0 {
		t.Fatalf("scheduled routine must skip during quiet hours, got %d runs", wfRunCount)
	}
	var skippedQH int
	_ = env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM agent_bot_wakeups WHERE agent_id = $1 AND source = 'routine' AND status = 'skipped_quiet_hours'`,
		botID).Scan(&skippedQH)
	if skippedQH != 1 {
		t.Fatalf("expected 1 skipped_quiet_hours routine wakeup, got %d", skippedQH)
	}

	// Move outside quiet hours next morning -> scheduled scan runs under delegated_by on cheap slot in home_topic_id.
	env.setNow(time.Date(2026, 6, 4, 10, 0, 0, 0, shanghai).UTC())
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE workflows SET next_run_at = $1 WHERE id = $2`, env.now().Add(-time.Minute), autoID); err != nil {
		t.Fatal(err)
	}
	env.workflows.ScanDue(context.Background())

	var topicCount int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM topics WHERE workspace_id = $1`, wsID).Scan(&topicCount)
	if topicCount != 1 {
		t.Fatalf("bot routine must reuse home_topic_id without creating a new topic, topicCount=%d", topicCount)
	}

	var lease map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		claimed := env.claim(machineToken)
		if l, ok := claimed["lease"].(map[string]any); ok && l != nil {
			lease = l
			break
		}
		if str(claimed, "run_id") != "" {
			lease = claimed
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if lease == nil {
		lease = leaseOf(t, env.claim(machineToken), "claim routine run")
	}
	if str(lease, "topic_id") != homeTopicID || str(lease, "tool") != "codex" {
		t.Fatalf("routine lease mismatch: topic=%s tool=%s", str(lease, "topic_id"), str(lease, "tool"))
	}
	var runOrigin string
	_ = env.pool.QueryRow(context.Background(), `SELECT origin_user_id::text FROM runs WHERE id = $1`, str(lease, "run_id")).Scan(&runOrigin)
	if runOrigin != ownerID {
		t.Fatalf("scheduled routine origin_user_id = %s, want delegated_by %s", runOrigin, ownerID)
	}
	_ = env.startRun(machineToken, str(lease, "run_id"), str(lease, "attempt_id"), map[string]any{
		"tool": "codex", "tool_version": "1.0.0", "model": "gpt-5-codex",
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	expectStatus(t, env.reportResult(machineToken, str(lease, "run_id"), map[string]any{
		"attempt_id": str(lease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 20,
	}), http.StatusOK, "settle routine NO_REPLY")

	var silentRoutine, homeMsgs int
	_ = env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM agent_bot_wakeups WHERE agent_id = $1 AND source = 'routine' AND status = 'silent'`,
		botID).Scan(&silentRoutine)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE topic_id = $1`, homeTopicID).Scan(&homeMsgs)
	if silentRoutine != 1 || homeMsgs != 0 {
		t.Fatalf("expected 1 silent routine wakeup and 0 home messages, got silent=%d msgs=%d", silentRoutine, homeMsgs)
	}
}

// TestBotPrivateSwitchRevokesFormerAdminDelegator verifies that when an admin enables Bot mode
// on another user's public agent and the creator later switches the agent to private, the former
// admin delegator is removed from home topic participants and can no longer read the private room.
func TestBotPrivateSwitchRevokesFormerAdminDelegator(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_priv_revoke_it")
	creatorToken, creatorID := env.registerUser("creator@example.dev", "Creator")
	adminToken, adminID := env.registerUser("admin@example.dev", "Admin")

	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", creatorToken, map[string]any{"name": "Privacy Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`,
		wsID, adminID); err != nil {
		t.Fatalf("add workspace admin: %v", err)
	}

	machineID, _ := env.enrollMachine(creatorToken, wsID, 2)
	agentID := env.createRunAgent(creatorToken, wsID, machineID, "CreatorBot")

	// Another admin enables Bot mode on the creator's public agent, becoming delegated_by and a participant.
	en := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/enable", adminToken, nil)
	expectStatus(t, en, http.StatusOK, "admin enables creator's public bot")
	homeTopicID := str(en.body, "home_topic_id")
	if str(en.body, "delegated_by") != adminID {
		t.Fatalf("delegated_by = %s, want admin %s", str(en.body, "delegated_by"), adminID)
	}
	expectStatus(t, env.request(http.MethodGet, base+"/topics/"+homeTopicID, adminToken, nil),
		http.StatusOK, "admin reads public bot_home before switch")

	// Create a subtopic under bot_home with the admin as participant to verify subtree pruning too.
	subResp := env.request(http.MethodPost, base+"/topics/"+homeTopicID+"/subtopics", adminToken, map[string]any{
		"title": "Public Subtopic",
		"owner": map[string]any{"kind": "agent", "id": agentID},
		"participants": []map[string]any{
			{"kind": "agent", "id": agentID},
			{"kind": "user", "id": adminID},
		},
		"first_message": map[string]any{"body_format": "markdown", "body": "initial"},
	})
	expectStatus(t, subResp, http.StatusCreated, "create subtopic under bot_home")
	subTopicID := str(subResp.body, "id")

	// Creator switches the agent to private.
	privBody := agentBody(machineID, "CreatorBot", "private", "claude-code")
	privBody["role_prompt"] = "You are CreatorBot."
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+agentID, creatorToken, privBody),
		http.StatusOK, "creator flips agent private")

	// Former admin delegator must lose access to both bot_home and its subtopic; creator retains access.
	expectStatus(t, env.request(http.MethodGet, base+"/topics/"+homeTopicID, adminToken, nil),
		http.StatusNotFound, "former admin must not read private bot_home")
	expectStatus(t, env.request(http.MethodGet, base+"/topics/"+homeTopicID+"/messages", adminToken, nil),
		http.StatusNotFound, "former admin must not read private bot_home messages")
	expectStatus(t, env.request(http.MethodGet, base+"/topics/"+subTopicID, adminToken, nil),
		http.StatusNotFound, "former admin must not read private bot_home subtopic")

	expectStatus(t, env.request(http.MethodGet, base+"/topics/"+homeTopicID, creatorToken, nil),
		http.StatusOK, "creator still reads private bot_home")
	afterBot := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot", creatorToken, nil)
	expectStatus(t, afterBot, http.StatusOK, "creator reads bot config")
	if str(afterBot.body, "delegated_by") != creatorID {
		t.Fatalf("delegated_by = %s, want creator %s", str(afterBot.body, "delegated_by"), creatorID)
	}
}

// TestBotStaleSlotFallsBackToPool verifies that disabling or deleting a runtime pool slot
// referenced by a queued silent wakeup falls back to default pool selection instead of stalling.
func TestBotStaleSlotFallsBackToPool(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_stale_slot_it")
	token, _ := env.registerUser("owner@example.dev", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Slot Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 4)
	botID := env.createDualSlotAgent(token, wsID, machineID, "FallbackBot", "public")
	en := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", token, map[string]any{
		"wake_slot_id": "cheap",
	})
	expectStatus(t, en, http.StatusOK, "enable bot with cheap slot")
	homeTopicID := str(en.body, "home_topic_id")

	// 1. Queue wake targeting "cheap", then disable "cheap" in the runtime pool.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", token, map[string]any{
		"prompt": "run after disable", "slot_id": "cheap",
	}), http.StatusAccepted, "queue wake before disabling cheap slot")

	disableCheap := map[string]any{
		"name":        "FallbackBot",
		"visibility":  "public",
		"machine_id":  machineID,
		"tool":        "claude-code",
		"role_prompt": "You are FallbackBot.",
		"runtime_pool": map[string]any{
			"scheduling_mode": "priority",
			"failover":        map[string]any{"enabled": false},
			"slots": []map[string]any{
				{
					"id": "primary", "enabled": true, "priority": 0, "weight": 1,
					"runtime_kind": "machine", "machine_id": machineID,
					"tool": "claude-code", "model": "claude-sonnet-4-5",
				},
				{
					"id": "cheap", "enabled": false, "priority": 1, "weight": 1,
					"runtime_kind": "machine", "machine_id": machineID,
					"tool": "codex", "model": "gpt-5-codex",
				},
			},
		},
	}
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botID, token, disableCheap),
		http.StatusOK, "disable cheap slot")

	l1 := leaseOf(t, env.claim(machineToken), "claim wake after cheap slot disabled")
	if str(l1, "tool") != "claude-code" {
		t.Fatalf("expected fallback to primary claude-code when cheap disabled, got %s", str(l1, "tool"))
	}
	_ = env.startRun(machineToken, str(l1, "run_id"), str(l1, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	expectStatus(t, env.reportResult(machineToken, str(l1, "run_id"), map[string]any{
		"attempt_id": str(l1, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 15,
	}), http.StatusOK, "settle wake 1")

	// 2. Remove "cheap" from the pool entirely while agent_bots.wake_slot_id still points to "cheap".
	removeCheap := map[string]any{
		"name":        "FallbackBot",
		"visibility":  "public",
		"machine_id":  machineID,
		"tool":        "claude-code",
		"role_prompt": "You are FallbackBot.",
		"runtime_pool": map[string]any{
			"scheduling_mode": "priority",
			"failover":        map[string]any{"enabled": false},
			"slots": []map[string]any{
				{
					"id": "primary", "enabled": true, "priority": 0, "weight": 1,
					"runtime_kind": "machine", "machine_id": machineID,
					"tool": "claude-code", "model": "claude-sonnet-4-5",
				},
			},
		},
	}
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botID, token, removeCheap),
		http.StatusOK, "remove cheap slot")

	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", token, map[string]any{
		"prompt": "run after removal",
	}), http.StatusAccepted, "queue wake inheriting deleted wake_slot_id")

	l2 := leaseOf(t, env.claim(machineToken), "claim wake after cheap slot deleted")
	if str(l2, "tool") != "claude-code" {
		t.Fatalf("expected fallback to primary claude-code when cheap removed, got %s", str(l2, "tool"))
	}
	_ = env.startRun(machineToken, str(l2, "run_id"), str(l2, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	expectStatus(t, env.reportResult(machineToken, str(l2, "run_id"), map[string]any{
		"attempt_id": str(l2, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 15,
	}), http.StatusOK, "settle wake 2")
}

// TestBotPublicMemberAttributionAndMemoryRestriction verifies that on a public Bot:
//   - Followups scheduled by a regular member (directly or via an agent run originated by that member)
//     execute under the member's own origin_user_id rather than elevating to delegated_by.
//   - Removing the member fails closed with origin_user_unavailable instead of falling back to delegated_by.
//   - Regular members cannot cancel another user's followup or mutate shared MEMORY.md, whereas the
//     creator, admins, and active delegator can.
//   - Prompt dynamic context includes provenance attribution and reference-data guidance.
//   - Scheduled workflows bound to a public Bot by a non-owner member run under the workflow creator.
func TestBotPublicMemberAttributionAndMemoryRestriction(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_authz_it")
	env.setNow(time.Date(2026, 6, 5, 10, 0, 0, 0, time.UTC))

	ownerToken, ownerID := env.registerUser("owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("member@example.dev", "Member")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Public Bot Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		wsID, memberID); err != nil {
		t.Fatalf("add workspace member: %v", err)
	}

	machineID, machineToken := env.enrollMachine(ownerToken, wsID, 4)
	botID := env.createRunAgent(ownerToken, wsID, machineID, "SharedBot")
	en := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", ownerToken, map[string]any{
		"min_wake_interval_seconds": 0,
		"daily_wake_limit":          50,
	})
	expectStatus(t, en, http.StatusOK, "enable public bot")
	homeTopicID := str(en.body, "home_topic_id")

	// Owner writes shared memory; regular member can read but cannot mutate it.
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botID+"/bot/memory", ownerToken,
		map[string]any{"content": "Owner baseline note"}), http.StatusOK, "owner sets memory")
	expectStatus(t, env.request(http.MethodGet, base+"/agents/"+botID+"/bot/memory", memberToken, nil),
		http.StatusOK, "member reads memory")
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botID+"/bot/memory", memberToken,
		map[string]any{"content": "Poisoned"}), http.StatusForbidden, "member blocked from set memory")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/memory/append", memberToken,
		map[string]any{"content": "Poisoned"}), http.StatusForbidden, "member blocked from append memory")
	expectStatus(t, env.request(http.MethodDelete, base+"/agents/"+botID+"/bot/memory", memberToken, nil),
		http.StatusForbidden, "member blocked from clear memory")

	// Owner's scheduled followup cannot be cancelled by another regular member.
	ownerFup := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/followups", ownerToken, map[string]any{
		"prompt": "owner task", "in_seconds": 3600,
	})
	expectStatus(t, ownerFup, http.StatusCreated, "owner creates followup")
	expectStatus(t, env.request(http.MethodDelete, base+"/agents/"+botID+"/bot/followups/"+str(ownerFup.body, "id"), memberToken, nil),
		http.StatusForbidden, "member blocked from cancelling owner followup")

	// Member creates a followup directly: attributed to member and executed under memberID.
	memberFup := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/followups", memberToken, map[string]any{
		"prompt": "member followup task", "in_seconds": 30,
	})
	expectStatus(t, memberFup, http.StatusCreated, "member creates followup")
	if str(memberFup.body, "created_by_kind") != "user" || str(memberFup.body, "origin_user_id") != memberID {
		t.Fatalf("unexpected followup attribution: %s", memberFup.raw)
	}

	// Member grants collab.topic.message so the agent run token initiated by member can call bot routes.
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botID+"/permissions", memberToken, map[string]any{
		"permission_points": []string{string(v1.PermTopicMessage)},
	}), http.StatusOK, "member grants topic.message")

	env.advance(60 * time.Second)
	env.bots.ScanDue(context.Background())

	l1 := leaseOf(t, env.claim(machineToken), "claim member followup")
	var runOrigin string
	if err := env.pool.QueryRow(context.Background(), `SELECT origin_user_id::text FROM runs WHERE id = $1`, str(l1, "run_id")).Scan(&runOrigin); err != nil {
		t.Fatal(err)
	}
	if runOrigin != memberID {
		t.Fatalf("member followup executed as %s, want member %s (not owner %s)", runOrigin, memberID, ownerID)
	}
	dyn := str(l1, "dynamic_context")
	for _, want := range []string{"共享参考记录", "最后更新 user:Owner", "发起：user:Member"} {
		if !strings.Contains(dyn, want) {
			t.Fatalf("dynamic_context missing provenance marker %q:\n%s", want, dyn)
		}
	}

	// During member's run, agent run token still cannot mutate shared memory, and any followup it creates
	// stays bound to memberID rather than ownerID.
	memberRunToken := str(l1, "run_token")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/memory/append", memberRunToken,
		map[string]any{"content": "indirect poison"}), http.StatusForbidden, "agent on member run blocked from mutating memory")
	agentFup := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/followups", memberRunToken, map[string]any{
		"prompt": "agent chained followup", "in_seconds": 30,
	})
	expectStatus(t, agentFup, http.StatusCreated, "agent schedules followup on member behalf")
	if str(agentFup.body, "created_by_kind") != "agent" || str(agentFup.body, "origin_user_id") != memberID {
		t.Fatalf("agent followup lost member attribution: %s", agentFup.raw)
	}
	_ = env.startRun(machineToken, str(l1, "run_id"), str(l1, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	expectStatus(t, env.reportResult(machineToken, str(l1, "run_id"), map[string]any{
		"attempt_id": str(l1, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	}), http.StatusOK, "finish member followup run")

	env.advance(60 * time.Second)
	env.bots.ScanDue(context.Background())
	l2 := leaseOf(t, env.claim(machineToken), "claim agent chained followup")
	if err := env.pool.QueryRow(context.Background(), `SELECT origin_user_id::text FROM runs WHERE id = $1`, str(l2, "run_id")).Scan(&runOrigin); err != nil {
		t.Fatal(err)
	}
	if runOrigin != memberID {
		t.Fatalf("agent chained followup executed as %s, want member %s", runOrigin, memberID)
	}
	_ = env.startRun(machineToken, str(l2, "run_id"), str(l2, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	expectStatus(t, env.reportResult(machineToken, str(l2, "run_id"), map[string]any{
		"attempt_id": str(l2, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	}), http.StatusOK, "finish agent chained followup")

	// Scheduled routine created by member runs under memberID, never owner's delegated_by.
	memberRoutine := env.request(http.MethodPost, base+"/automations", memberToken, map[string]any{
		"name":         "Member sweep",
		"enabled":      true,
		"bot_agent_id": botID,
		"trigger": map[string]any{
			"kind": "schedule", "mode": "interval", "interval_minutes": 60,
		},
		"steps": []map[string]any{
			{"id": "s1", "kind": "agent", "instruction": "Check queue."},
		},
	})
	expectStatus(t, memberRoutine, http.StatusCreated, "member creates bot routine")
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE workflows SET next_run_at = $1 WHERE id = $2`, env.now().Add(-time.Minute), str(memberRoutine.body, "id")); err != nil {
		t.Fatal(err)
	}
	env.workflows.ScanDue(context.Background())
	var lRoutine map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		claimed := env.claim(machineToken)
		if l, ok := claimed["lease"].(map[string]any); ok && l != nil {
			lRoutine = l
			break
		}
		if str(claimed, "run_id") != "" {
			lRoutine = claimed
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if lRoutine == nil {
		t.Fatal("expected routine lease for member routine")
	}
	if err := env.pool.QueryRow(context.Background(), `SELECT origin_user_id::text FROM runs WHERE id = $1`, str(lRoutine, "run_id")).Scan(&runOrigin); err != nil {
		t.Fatal(err)
	}
	if runOrigin != memberID {
		t.Fatalf("member routine executed as %s, want member %s (not owner %s)", runOrigin, memberID, ownerID)
	}
	_ = env.startRun(machineToken, str(lRoutine, "run_id"), str(lRoutine, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	_ = env.reportResult(machineToken, str(lRoutine, "run_id"), map[string]any{
		"attempt_id": str(lRoutine, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})

	// Removing member fails any pending followup closed without elevating to delegated_by.
	orphanFup := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/followups", memberToken, map[string]any{
		"prompt": "after removal", "in_seconds": 30,
	})
	expectStatus(t, orphanFup, http.StatusCreated, "schedule followup before removal")
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE workspace_members SET removed_at = now() WHERE workspace_id = $1 AND user_id = $2`,
		wsID, memberID); err != nil {
		t.Fatal(err)
	}
	env.advance(60 * time.Second)
	env.bots.ScanDue(context.Background())
	var fStatus, fReason string
	if err := env.pool.QueryRow(context.Background(),
		`SELECT status, reason FROM agent_bot_wakeups WHERE id = $1`, str(orphanFup.body, "id")).Scan(&fStatus, &fReason); err != nil {
		t.Fatal(err)
	}
	if fStatus != bot.WakeupFailed || fReason != "origin_user_unavailable" {
		t.Fatalf("removed member followup = (%q, %q), want (failed, origin_user_unavailable)", fStatus, fReason)
	}
}

// TestBotWakeupReconciliationAndUniqueness verifies that ScanDue reconciles wakeups stuck in
// queued/running after missed events (unblocking heartbeats) and that work_item_id uniqueness
// deduplicates retried routine wakeup inserts while allowing multiple runs of the same workflow.
func TestBotWakeupReconciliationAndUniqueness(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_reconcile_it")
	env.setNow(time.Date(2026, 6, 6, 10, 0, 0, 0, time.UTC))

	token, ownerID := env.registerUser("owner@example.dev", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Reconcile Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollMachine(token, wsID, 4)
	botID := env.createRunAgent(token, wsID, machineID, "ReconcileBot")
	en := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", token, map[string]any{
		"heartbeat_enabled":          true,
		"heartbeat_interval_minutes": 10,
		"min_wake_interval_seconds":  0,
	})
	expectStatus(t, en, http.StatusOK, "enable bot")
	homeTopicID := str(en.body, "home_topic_id")

	// Trigger a heartbeat, complete its run, then simulate a dropped terminal event by resetting the wakeup to running.
	env.advance(11 * time.Minute)
	env.bots.ScanDue(context.Background())
	hbLease := leaseOf(t, env.claim(machineToken), "claim heartbeat")
	_ = env.startRun(machineToken, str(hbLease, "run_id"), str(hbLease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	expectStatus(t, env.reportResult(machineToken, str(hbLease, "run_id"), map[string]any{
		"attempt_id": str(hbLease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	}), http.StatusOK, "finish heartbeat")

	var firstHBID string
	if err := env.pool.QueryRow(context.Background(),
		`UPDATE agent_bot_wakeups SET status = 'running', finished_at = NULL
		 WHERE workspace_id = $1 AND agent_id = $2 AND source = 'heartbeat'
		 RETURNING id::text`, wsID, botID).Scan(&firstHBID); err != nil {
		t.Fatal(err)
	}

	// Also insert an orphaned queued wakeup older than StaleWakeupOrphanGrace (neither run nor work item).
	var orphanID string
	if err := env.pool.QueryRow(context.Background(), `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, prompt, scheduled_at, status, created_at
		) VALUES ($1, $2, 'followup', 'lost', $3, 'queued', $3)
		RETURNING id::text`, wsID, botID, env.now().Add(-10*time.Minute)).Scan(&orphanID); err != nil {
		t.Fatal(err)
	}

	// Next ScanDue past heartbeat interval reconciles both stale rows AND unblocks the next heartbeat.
	env.advance(11 * time.Minute)
	if err := env.bots.ScanDue(context.Background()); err != nil {
		t.Fatalf("ScanDue: %v", err)
	}

	var hbStatus string
	var hbFinished *time.Time
	_ = env.pool.QueryRow(context.Background(),
		`SELECT status, finished_at FROM agent_bot_wakeups WHERE id = $1`, firstHBID).Scan(&hbStatus, &hbFinished)
	if hbStatus != bot.WakeupSilent || hbFinished == nil {
		t.Fatalf("reconciled heartbeat = (%q, %v), want (silent, non-nil)", hbStatus, hbFinished)
	}
	var orphanStatus, orphanReason string
	_ = env.pool.QueryRow(context.Background(),
		`SELECT status, reason FROM agent_bot_wakeups WHERE id = $1`, orphanID).Scan(&orphanStatus, &orphanReason)
	if orphanStatus != bot.WakeupFailed || orphanReason != "orphaned_wakeup" {
		t.Fatalf("reconciled orphan = (%q, %q), want (failed, orphaned_wakeup)", orphanStatus, orphanReason)
	}
	var newHBCount int
	_ = env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM agent_bot_wakeups WHERE workspace_id = $1 AND agent_id = $2 AND source = 'heartbeat' AND status = 'queued'`,
		wsID, botID).Scan(&newHBCount)
	if newHBCount != 1 {
		t.Fatalf("expected next heartbeat unblocked after reconciliation, got %d queued", newHBCount)
	}

	// Duplicate RecordRoutineWakeup on the same work_item_id is idempotent, while distinct work items for
	// the same workflow ID both insert cleanly.
	tx, err := env.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wi1, err := env.topics.EnqueueSilentWorkTx(context.Background(), tx, wsID, homeTopicID, botID, ownerID, "routine:dedupe:1", []string{topic.TriggerAutomation})
	if err != nil {
		t.Fatal(err)
	}
	wi2, err := env.topics.EnqueueSilentWorkTx(context.Background(), tx, wsID, homeTopicID, botID, ownerID, "routine:dedupe:2", []string{topic.TriggerAutomation})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	wfID := uuid.NewString()
	if err := env.bots.RecordRoutineWakeup(context.Background(), wsID, botID, ownerID, wfID, "p1", "", wi1.ID); err != nil {
		t.Fatalf("first RecordRoutineWakeup: %v", err)
	}
	if err := env.bots.RecordRoutineWakeup(context.Background(), wsID, botID, ownerID, wfID, "p1", "", wi1.ID); err != nil {
		t.Fatalf("duplicate RecordRoutineWakeup should be idempotent: %v", err)
	}
	if err := env.bots.RecordRoutineWakeup(context.Background(), wsID, botID, ownerID, wfID, "p2", "", wi2.ID); err != nil {
		t.Fatalf("second run RecordRoutineWakeup same workflow: %v", err)
	}
	var routineRows int
	_ = env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM agent_bot_wakeups WHERE workspace_id = $1 AND source = 'routine' AND source_id = $2`,
		wsID, wfID).Scan(&routineRows)
	if routineRows != 2 {
		t.Fatalf("routine rows = %d, want 2 (1 per distinct work_item_id)", routineRows)
	}
}

// TestBotWakeGuardrailsAndAgentSelfWake verifies that duplicate queued manual wakes are rejected
// and that agent-initiated wake calls obey pause, quiet hours, cooldown, and daily wake budget.
func TestBotWakeGuardrailsAndAgentSelfWake(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_wake_guard_it")
	env.setNow(time.Date(2026, 6, 7, 10, 0, 0, 0, time.UTC))

	token, ownerID := env.registerUser("owner@example.dev", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Wake Guard Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollMachine(token, wsID, 4)
	botID := env.createRunAgent(token, wsID, machineID, "WakeBot")
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botID+"/permissions", token, map[string]any{
		"permission_points": []string{string(v1.PermTopicMessage)},
	}), http.StatusOK, "grant WakeBot topic.message")
	en := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", token, map[string]any{
		"daily_wake_limit":          2,
		"min_wake_interval_seconds": 300,
		"quiet_hours": map[string]any{
			"enabled": true, "start": "22:00", "end": "08:00", "timezone": "UTC",
		},
	})
	expectStatus(t, en, http.StatusOK, "enable bot")
	homeTopicID := str(en.body, "home_topic_id")

	// Human wake succeeds; a second stacked wake while still queued is rejected.
	w1 := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", token, map[string]any{"prompt": "first"})
	expectStatus(t, w1, http.StatusAccepted, "first human wake")
	dup := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", token, map[string]any{"prompt": "second"})
	expectStatus(t, dup, http.StatusConflict, "duplicate queued manual wake rejected")

	// Claim and start human wake to obtain an agent run token.
	l1 := leaseOf(t, env.claim(machineToken), "claim human wake")
	_ = env.startRun(machineToken, str(l1, "run_id"), str(l1, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	runToken := str(l1, "run_token")

	// Agent self-wake fails when autonomy is paused.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/pause", token, nil), http.StatusOK, "pause")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", runToken, map[string]any{"prompt": "loop"}),
		http.StatusConflict, "agent wake blocked while paused")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/resume", token, nil), http.StatusOK, "resume")

	// Agent self-wake fails inside quiet hours.
	env.setNow(time.Date(2026, 6, 7, 23, 0, 0, 0, time.UTC))
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", runToken, map[string]any{"prompt": "night loop"}),
		http.StatusConflict, "agent wake blocked in quiet hours")

	// Outside quiet hours: first agent self-wake succeeds and counts against daily_wake_limit=1.
	env.setNow(time.Date(2026, 6, 8, 10, 0, 0, 0, time.UTC))
	agentW1 := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", runToken, map[string]any{"prompt": "self once"})
	expectStatus(t, agentW1, http.StatusAccepted, "agent wake allowed within budget")
	if str(agentW1.body, "created_by_kind") != "agent" || str(agentW1.body, "origin_user_id") != ownerID {
		t.Fatalf("unexpected agent wake attribution: %s", agentW1.raw)
	}

	view := env.request(http.MethodGet, base+"/agents/"+botID+"/bot", token, nil)
	if stMap, _ := view.body["status"].(map[string]any); stMap["today_wake_count"] != float64(1) {
		t.Fatalf("expected agent manual_wake counted in today_wake_count=1, got %v", stMap["today_wake_count"])
	}

	// Finish human wake and claim+finish agent self-wake, then check cooldown and daily_wake_limit=2.
	_ = env.reportResult(machineToken, str(l1, "run_id"), map[string]any{
		"attempt_id": str(l1, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})
	l2 := leaseOf(t, env.claim(machineToken), "claim agent wake")
	_ = env.startRun(machineToken, str(l2, "run_id"), str(l2, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	runToken2 := str(l2, "run_token")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", runToken2, map[string]any{"prompt": "inside cooldown"}),
		http.StatusConflict, "agent wake blocked by cooldown")

	// Past cooldown: 2nd agent self-wake succeeds (hits daily_wake_limit=2).
	env.advance(310 * time.Second)
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", runToken2, map[string]any{"prompt": "self twice"}),
		http.StatusAccepted, "second agent wake allowed after cooldown")
	_ = env.reportResult(machineToken, str(l2, "run_id"), map[string]any{
		"attempt_id": str(l2, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})
	l3 := leaseOf(t, env.claim(machineToken), "claim second agent wake")
	_ = env.startRun(machineToken, str(l3, "run_id"), str(l3, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, botID),
	})
	runToken3 := str(l3, "run_token")
	env.advance(310 * time.Second)
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", runToken3, map[string]any{"prompt": "over limit"}),
		http.StatusConflict, "third agent wake blocked by daily_wake_limit")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", runToken3, map[string]any{"prompt": "over limit again"}),
		http.StatusConflict, "fourth agent wake blocked by daily_wake_limit")

	var notifCount int
	_ = env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM notifications WHERE workspace_id = $1 AND recipient_user_id = $2 AND type = $3`,
		wsID, ownerID, notification.TypeBotBudgetReached).Scan(&notifCount)
	if notifCount != 1 {
		t.Fatalf("expected 1 budget notification across repeated agent wakes, got %d", notifCount)
	}

	// Human wake still succeeds as escape hatch even when daily autonomous limit is reached.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", token, map[string]any{"prompt": "human override"}),
		http.StatusAccepted, "human wake still overrides budget_reached")
}
