package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/pgtest"
	runsvc "github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

func TestBuiltinDesktopSkillsEndToEnd(t *testing.T) {
	dsn := pgtest.DSN(t, "podgents_builtin_skills_it")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	const schema = "podgents_builtin_skills_it"
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
		t.Fatalf("drop schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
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
		t.Fatalf("migrate: %v", err)
	}

	cfg := config.Default()
	cfg.HTTP.PublicURL = "https://podgents.test"
	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identitySvc := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	machineSvc := machine.New(pool, machine.Options{
		Installer: testInstaller(t, cfg), ConnectTokenTTL: 30 * time.Minute,
		HeartbeatInterval: 30 * time.Second, OfflineAfter: 90 * time.Second,
	})
	publisher := &events.Publisher{Journal: db, Hub: events.NewHub()}
	skillSvc := skill.New(pool)
	modelSvc := modelcfg.New(pool, secretVault)
	agentSvc := agent.New(pool, secretVault, skillSvc, publisher, agent.Options{
		Logger: logger, OfflineAfter: 90 * time.Second,
	})
	agentSvc.SetModelService(modelSvc)
	topicSvc := topic.New(pool, agentSvc, publisher, topic.Options{Logger: logger})
	runSvc := runsvc.New(pool, topicSvc, agentSvc, publisher, runsvc.Options{
		Logger: logger, RetryMaxAttempts: 2, HeartbeatTimeout: 45 * time.Second,
		ContextBudgetTokens: 12000, RetryBackoffBase: time.Millisecond,
	})
	agentSvc.SetRunVisibility(topicSvc.NewRunVisibility(runSvc))
	teamSvc := team.New(pool, time.Hour, team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{}, runsvc.Reaper{}))

	srv := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identitySvc}, logger)
	srv.Identity = identitySvc
	srv.Team = teamSvc
	srv.Machines = machineSvc
	srv.ModelServices = modelSvc
	srv.Skills = skillSvc
	srv.Agents = agentSvc
	srv.Topics = topicSvc
	srv.Runs = runSvc
	srv.Idempotency = idempotency.New(pool, 24*time.Hour)

	httpServer := httptest.NewServer(srv.Routes())
	t.Cleanup(httpServer.Close)
	env := &t02Env{t: t, server: httpServer, pool: pool, store: db, identity: identitySvc, logs: &syncBuffer{}}

	reg := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("builtin@example.dev", "correct horse battery", "BuiltinOwner"))
	expectStatus(t, reg, http.StatusCreated, "register owner")
	userToken := str(reg.body, "token")

	ws := env.request(http.MethodPost, "/api/v1/workspaces", userToken, map[string]any{"name": "SkillsWS"})
	expectStatus(t, ws, http.StatusCreated, "create workspace")
	wsID := str(ws.body, "id")
	base := "/api/v1/workspaces/" + wsID

	// 1. Both built-in skills exist in the unified workspace catalog and cannot be deleted.
	listResp := env.request(http.MethodGet, base+"/skills", userToken, nil)
	expectStatus(t, listResp, http.StatusOK, "list skills")
	var skills []map[string]any
	if err := json.Unmarshal(listResp.raw, &skills); err != nil {
		t.Fatalf("decode skills: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("skills count = %d, want 2: %s", len(skills), listResp.raw)
	}
	byName := map[string]map[string]any{}
	for _, s := range skills {
		name, _ := s["name"].(string)
		byName[name] = s
		if s["is_builtin"] != true || s["source"] != "builtin" {
			t.Fatalf("expected builtin skill metadata, got %v", s)
		}
	}
	browserID := str(byName["agent-browser"], "id")
	desktopID := str(byName["agent-desktop"], "id")
	if browserID == "" || desktopID == "" {
		t.Fatalf("missing builtin skill IDs: %v", byName)
	}

	delResp := env.request(http.MethodDelete, base+"/skills/"+browserID, userToken, nil)
	expectCode(t, delResp, "conflict", "cannot delete builtin skill")
	if !strings.Contains(string(delResp.raw), "builtin_skill_cannot_delete") {
		t.Fatalf("expected builtin_skill_cannot_delete, got %s", delResp.raw)
	}

	// 2. Configure model service and enroll a desktop device.
	expectStatus(t, env.request(http.MethodPut, base+"/model-service", userToken, map[string]any{
		"base_url":      "https://api.example.com/v1",
		"api":           "openai-completions",
		"api_key":       "sk-test-1234",
		"default_model": "fast",
		"models":        []map[string]any{{"id": "fast", "name": "Fast"}},
	}), http.StatusOK, "configure model service")

	const deviceID = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	tokResp := env.requestWithHeaders(http.MethodPost, base+"/machines/local-runtime/connect-tokens", userToken,
		map[string]any{"device_id": deviceID}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, tokResp, http.StatusCreated, "issue desktop token")
	enrollResp := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(tokResp.body, "token"), "name": "MacBook", "hostname": "MacBook",
		"os": "darwin", "arch": "arm64", "daemon_version": "1.0.0", "capacity": 2,
		"device_id": deviceID,
	}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, enrollResp, http.StatusCreated, "enroll desktop")
	macID := str(enrollResp.body, "machine_id")
	macToken := str(enrollResp.body, "machine_token")
	expectStatus(t, env.requestWithHeaders(http.MethodPost, "/api/v1/machines/heartbeat", macToken, map[string]any{
		"daemon_version": "1.0.0", "daemon_state": "online", "capacity": 2,
		"bundled_tools": []map[string]any{{
			"tool": "pi", "installed": true, "version": "1.5.2",
			"capabilities": []map[string]any{
				{"name": "skills", "status": "supported"},
				{"name": "model_select", "status": "supported"},
			},
		}},
	}, map[string]string{"Idempotency-Key": uuid.NewString()}), http.StatusOK, "desktop heartbeat")

	// 3. Creating a Desktop Pi agent without explicit skills defaults to both built-in skills enabled.
	defaultAgent := env.request(http.MethodPost, base+"/agents", userToken, map[string]any{
		"name": "DesktopDefault", "visibility": "private", "runtime_kind": "local",
		"machine_id": macID, "tool": "pi", "model": "fast",
	})
	expectStatus(t, defaultAgent, http.StatusCreated, "create default desktop pi agent")
	defaultSkills, _ := defaultAgent.body["skills"].([]any)
	if len(defaultSkills) != 2 {
		t.Fatalf("default desktop Pi skills = %v, want 2 builtin skills", defaultAgent.body["skills"])
	}

	// 4. Creating a Desktop Pi agent with explicit empty skills keeps both disabled (user control).
	optOutAgent := env.request(http.MethodPost, base+"/agents", userToken, map[string]any{
		"name": "DesktopOptOut", "visibility": "private", "runtime_kind": "local",
		"machine_id": macID, "tool": "pi", "model": "fast",
		"skills": []string{},
	})
	expectStatus(t, optOutAgent, http.StatusCreated, "create opt-out desktop pi agent")
	if skillsList, _ := optOutAgent.body["skills"].([]any); len(skillsList) != 0 {
		t.Fatalf("opt-out desktop Pi skills = %v, want empty", skillsList)
	}

	// 5. Updating the default agent to disable agent-browser persists and updates the run lease & prompt.
	defaultAgentID := str(defaultAgent.body, "id")
	updated := env.request(http.MethodPut, base+"/agents/"+defaultAgentID, userToken, map[string]any{
		"name": "DesktopDefault", "visibility": "private", "runtime_kind": "local",
		"machine_id": macID, "tool": "pi", "model": "fast",
		"skills": []string{desktopID},
	})
	expectStatus(t, updated, http.StatusOK, "disable agent-browser on desktop agent")
	updatedSkills, _ := updated.body["skills"].([]any)
	if len(updatedSkills) != 1 || str(updatedSkills[0].(map[string]any), "id") != desktopID {
		t.Fatalf("updated skills = %v, want only agent-desktop", updatedSkills)
	}

	topicRes := env.request(http.MethodPost, base+"/topics", userToken, map[string]any{
		"title":        "Check desktop skills",
		"visibility":   "private",
		"mode":         "free",
		"participants": []map[string]any{{"kind": "agent", "id": defaultAgentID}},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "run check",
			"mentions":    []string{defaultAgentID},
		},
	})
	expectStatus(t, topicRes, http.StatusCreated, "create topic")

	claim := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/runs/claim", macToken, map[string]any{
		"daemon_instance": "mac-daemon-1", "capacity": 2,
	}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, claim, http.StatusOK, "claim run")
	lease, _ := claim.body["lease"].(map[string]any)
	if lease == nil {
		t.Fatalf("expected lease, got %s", claim.raw)
	}
	execution, _ := lease["execution"].(map[string]any)
	leaseSkills, _ := execution["skills"].([]any)
	if len(leaseSkills) != 1 || str(leaseSkills[0].(map[string]any), "name") != "agent-desktop" {
		t.Fatalf("lease skills = %v, want only agent-desktop", leaseSkills)
	}
	prefix, _ := lease["prompt_prefix"].(string)
	if strings.Contains(prefix, "优先使用平台自带的") {
		t.Fatalf("prompt prefix must not recommend agent-browser when disabled:\n%s", prefix)
	}
}
