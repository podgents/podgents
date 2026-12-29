package httpapi_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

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
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

const directModelSchema = "podgents_dm_it"

type directModelEnv struct {
	*t05Env
	models *modelcfg.Service
}

func newDirectModelEnv(t *testing.T) *directModelEnv {
	t.Helper()
	dsn := pgtest.DSN(t, directModelSchema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+directModelSchema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+directModelSchema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+directModelSchema)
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
	modelService := modelcfg.New(pool, secretVault)
	pub := &events.Publisher{Journal: db, Hub: events.NewHub()}
	agentService := agent.New(pool, secretVault, skillService, pub, agent.Options{ElevationTTL: 15 * time.Minute, Logger: logger})
	agentService.SetModelService(modelService)
	topicService := topic.New(pool, agentService, pub, topic.Options{Logger: logger})
	topicService.SetDirectModels(modelService, agentService)
	runService := run.New(pool, topicService, agentService, pub, run.Options{
		Logger:              logger,
		HeartbeatTimeout:    45 * time.Second,
		ContextBudgetTokens: 16000,
	})
	agentService.SetRunVisibility(topicService.NewRunVisibility(runService))
	machineService := machine.New(pool, machine.Options{Installer: testInstaller(t, cfg)})
	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{}, run.Reaper{})
	teamService := team.New(pool, time.Hour, reapers)

	srv := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	srv.Identity = identityService
	srv.Team = teamService
	srv.Connections = connection.New(pool, secretVault)
	srv.Files = fileService
	srv.Fields = field.New(pool)
	srv.Machines = machineService
	srv.Agents = agentService
	srv.Skills = skillService
	srv.Topics = topicService
	srv.Runs = runService
	srv.ModelServices = modelService
	srv.FileVisibility = topicService
	srv.Idempotency = idempotency.New(pool, 24*time.Hour)
	srv.Mailer = &captureMailer{}
	httpServer := httptest.NewServer(srv.Routes())
	t.Cleanup(httpServer.Close)

	return &directModelEnv{
		t05Env: &t05Env{
			t07Env: &t07Env{
				t02Env: &t02Env{t: t, server: httpServer, pool: pool, store: db,
					identity: identityService, filesDir: filesDir, logs: logBuffer},
				agents: agentService,
				topics: topicService,
			},
			runs:     runService,
			machines: machineService,
		},
		models: modelService,
	}
}

func TestDirectModelChatLifecycle(t *testing.T) {
	env := newDirectModelEnv(t)
	ownerToken, _ := env.registerUser("dm-owner@example.com", "Owner")
	wsID := env.createWorkspace(ownerToken, "Direct Model Space")
	memberToken, _ := env.registerUser("dm-member@example.com", "Member")
	env.invite(ownerToken, wsID, "dm-member@example.com", "member", memberToken)

	// Enroll a machine supporting both claude-code and codex with probed models and thinking levels.
	connect := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/machines/connect-tokens", ownerToken, nil)
	expectStatus(t, connect, http.StatusCreated, "connect token")
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "studio-box", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0", "capacity": 2,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID, machineToken := str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
	hb := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "capacity": 2,
		"tools": []map[string]any{
			{
				"tool": "claude-code", "installed": true, "version": "2.1.0", "version_supported": true,
				"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
				"models": []map[string]any{
					{"id": "claude-opus-4-6", "label": "Claude Opus 4.6", "thinking_levels": []string{"low", "medium", "high"}, "default_thinking_level": "medium", "fast_tier": "fast"},
					{"id": "claude-sonnet-4-6", "label": "Claude Sonnet 4.6", "thinking_levels": []string{"low", "high"}},
				},
			},
			{
				"tool": "codex", "installed": true, "version": "0.120.0", "version_supported": true,
				"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
				"models": []map[string]any{
					{"id": "gpt-5.4", "label": "GPT 5.4", "thinking_levels": []string{"medium", "high", "xhigh"}},
				},
			},
		},
	})
	expectStatus(t, hb, http.StatusOK, "heartbeat")

	// Regular member cannot write direct-models config.
	denied := env.request(http.MethodPut, "/api/v1/workspaces/"+wsID+"/direct-models", memberToken, map[string]any{
		"default_runtime_kind": "machine",
		"models":               []any{},
	})
	expectStatus(t, denied, http.StatusForbidden, "member cannot update direct-models")

	// Superadmin saves defaults + multi-runtime selectable models.
	saved := env.request(http.MethodPut, "/api/v1/workspaces/"+wsID+"/direct-models", ownerToken, map[string]any{
		"default_runtime_kind":   "machine",
		"default_machine_id":     machineID,
		"default_tool":           "claude-code",
		"default_thinking_level": "high",
		"default_fast_mode":      false,
		"default_model_id":       "opus",
		"models": []map[string]any{
			{"id": "opus", "label": "Claude Opus 4.6", "model": "claude-opus-4-6"},
			{"id": "gpt54", "label": "GPT 5.4", "model": "gpt-5.4", "tool": "codex", "thinking_level": "xhigh"},
		},
	})
	expectStatus(t, saved, http.StatusOK, "save direct-models")

	// Regular member reads workspace direct-models config.
	fetched := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/direct-models", memberToken, nil)
	expectStatus(t, fetched, http.StatusOK, "member reads direct-models")
	if str(fetched.body, "default_model_id") != "opus" {
		t.Fatalf("default_model_id = %q, want opus", str(fetched.body, "default_model_id"))
	}

	// Create a direct-model topic using preset + per-topic fast_mode override, in directed mode without @mention.
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics", memberToken, map[string]any{
		"visibility": "public",
		"mode":       "directed",
		"direct_model": map[string]any{
			"preset_id": "opus",
			"fast_mode": true,
		},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "Help me compare Raft and Paxos.",
		},
	})
	expectStatus(t, created, http.StatusCreated, "create direct-model topic")
	topicID := str(created.body, "id")
	dm, _ := created.body["direct_model"].(map[string]any)
	if dm == nil || str(dm, "model") != "claude-opus-4-6" || str(dm, "tool") != "claude-code" ||
		str(dm, "thinking_level") != "high" || dm["fast_mode"] != true {
		t.Fatalf("unexpected topic direct_model: %#v", dm)
	}
	dmAgentID := str(dm, "agent_id")
	if dmAgentID == "" {
		t.Fatal("missing direct_model.agent_id")
	}

	// Managed direct-model entity must NOT appear in GET /agents or GET /agents/{id}.
	agentsList := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents", ownerToken, nil)
	expectStatus(t, agentsList, http.StatusOK, "list agents")
	if items, _ := agentsList.body["items"].([]any); len(items) != 0 {
		t.Fatalf("direct-model entity leaked into GET /agents: %#v", items)
	}
	directGet := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+dmAgentID, ownerToken, nil)
	expectStatus(t, directGet, http.StatusNotFound, "GET /agents/{direct_model_id} must be 404")

	// Standard agent with identical name must still succeed (no name collision).
	stdAgent := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents", ownerToken, map[string]any{
		"name": "Claude Opus 4.6", "visibility": "public", "runtime_kind": "machine",
		"machine_id": machineID, "tool": "claude-code", "model": "claude-opus-4-6",
	})
	expectStatus(t, stdAgent, http.StatusCreated, "standard agent with same name as direct model")

	// Foreign direct-model agent ID cannot be added to another topic.
	rejectForeign := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics", ownerToken, map[string]any{
		"visibility":   "public",
		"mode":         "free",
		"participants": []map[string]any{{"kind": "agent", "id": dmAgentID}},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "Attempt foreign reuse",
		},
	})
	expectStatus(t, rejectForeign, http.StatusBadRequest, "reject foreign direct-model agent")

	// Daemon claims the run and receives direct-model prompt, resolved options, and basic collab permissions.
	claim := env.request(http.MethodPost, "/api/v1/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-dm-1", "capacity": 2,
	})
	expectStatus(t, claim, http.StatusOK, "claim direct-model run")
	lease, _ := claim.body["lease"].(map[string]any)
	if lease == nil {
		t.Fatalf("expected direct-model run lease, got %#v", claim.body)
	}
	if str(lease, "trigger") != "direct" || str(lease, "model") != "claude-opus-4-6" || str(lease, "thinking_level") != "high" {
		t.Fatalf("unexpected lease metadata: %#v", lease)
	}
	if !strings.Contains(str(lease, "prompt_prefix"), "直接与用户对话（当前模型：Claude Opus 4.6）") {
		t.Fatalf("unexpected direct-model prefix: %s", str(lease, "prompt_prefix"))
	}
	execObj, _ := lease["execution"].(map[string]any)
	rawPerms, _ := execObj["permission_points"].([]any)
	perms := make([]string, 0, len(rawPerms))
	for _, p := range rawPerms {
		if s, ok := p.(string); ok {
			perms = append(perms, s)
		}
	}
	for _, want := range []v1.PermissionPoint{v1.PermTopicMessage, v1.PermTopicManage, v1.PermFileUpload, v1.PermFileDownload} {
		if !slices.Contains(perms, string(want)) {
			t.Fatalf("lease missing basic collab permission %q: got %v", want, perms)
		}
	}

	// Mid-topic model switch via PATCH /topics/{id} updates to GPT 5.4 on codex.
	updated := env.request(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/topics/"+topicID, memberToken, map[string]any{
		"direct_model": map[string]any{
			"preset_id": "gpt54",
		},
	})
	expectStatus(t, updated, http.StatusOK, "switch direct model mid-topic")
	dmAfter, _ := updated.body["direct_model"].(map[string]any)
	if dmAfter == nil || str(dmAfter, "tool") != "codex" || str(dmAfter, "model") != "gpt-5.4" || str(dmAfter, "thinking_level") != "xhigh" {
		t.Fatalf("unexpected updated direct_model: %#v", dmAfter)
	}
	if fastVal, ok := dmAfter["fast_mode"].(bool); !ok || fastVal {
		t.Fatalf("expected explicit fast_mode=false in response, got %#v", dmAfter["fast_mode"])
	}

	// Partial mid-topic tweak without preset_id preserves current model/tool instead of falling back to workspace default.
	tweaked := env.request(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/topics/"+topicID, memberToken, map[string]any{
		"direct_model": map[string]any{
			"thinking_level": "medium",
		},
	})
	expectStatus(t, tweaked, http.StatusOK, "partial direct model tweak")
	dmTweaked, _ := tweaked.body["direct_model"].(map[string]any)
	if dmTweaked == nil || str(dmTweaked, "tool") != "codex" || str(dmTweaked, "model") != "gpt-5.4" || str(dmTweaked, "thinking_level") != "medium" {
		t.Fatalf("partial update drifted away from current model: %#v", dmTweaked)
	}
}
