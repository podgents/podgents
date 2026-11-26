package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/vault"
)

func TestSkillUpdatesAndFollowLatestEndToEnd(t *testing.T) {
	const schema = "podgents_skill_follow_it"
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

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
	upstreamContent := "---\nname: release\nversion: 1.0.0\n---\nstep 1"
	skillSvc.SetFetcher(func(_ context.Context, _ string) ([]byte, error) {
		return []byte(upstreamContent), nil
	})
	modelSvc := modelcfg.New(pool, secretVault)
	agentSvc := agent.New(pool, secretVault, skillSvc, publisher, agent.Options{
		Logger: logger, OfflineAfter: 90 * time.Second,
	})
	agentSvc.SetModelService(modelSvc)
	teamSvc := team.New(pool, time.Hour, team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}))

	srv := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identitySvc}, logger)
	srv.Identity = identitySvc
	srv.Team = teamSvc
	srv.Machines = machineSvc
	srv.ModelServices = modelSvc
	srv.Skills = skillSvc
	srv.Agents = agentSvc
	srv.Idempotency = idempotency.New(pool, 24*time.Hour)

	httpServer := httptest.NewServer(srv.Routes())
	t.Cleanup(httpServer.Close)
	env := &t02Env{t: t, server: httpServer, pool: pool, store: db, identity: identitySvc, logs: &syncBuffer{}}

	reg := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("skills-owner@example.dev", "correct horse battery", "Owner"))
	expectStatus(t, reg, http.StatusCreated, "register owner")
	token := str(reg.body, "token")
	var userID string
	if userMap, ok := reg.body["user"].(map[string]any); ok {
		userID, _ = userMap["id"].(string)
	}

	ws := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "SkillWS"})
	expectStatus(t, ws, http.StatusCreated, "create workspace")
	wsID := str(ws.body, "id")
	base := "/api/v1/workspaces/" + wsID

	// Create a manual skill, link a custom source, and bind it to two agents: one pinned, one follow-latest.
	created := env.request(http.MethodPost, base+"/skills", token, map[string]any{
		"name": "release", "description": "desc", "content": "step 1",
	})
	expectStatus(t, created, http.StatusCreated, "create manual skill")
	skillID := str(created.body, "id")

	linked := env.requestWithHeaders(http.MethodPut, base+"/skills/"+skillID+"/source", token, map[string]any{
		"url": "https://custom.example.org/skills/release/SKILL.md", "allow_custom": true,
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, linked, http.StatusOK, "link custom source")
	if linked.body["source"] != "repo" || linked.body["auto_update"] != false {
		t.Fatalf("unexpected linked skill: %+v", linked.body)
	}

	// Enroll a machine with codex installed so both agents have a valid runtime.
	tokResp := env.requestWithHeaders(http.MethodPost, base+"/machines/connect-tokens", token,
		map[string]any{}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, tokResp, http.StatusCreated, "connect token")
	enrollResp := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(tokResp.body, "token"), "name": "Worker", "hostname": "Worker",
		"os": "linux", "arch": "amd64", "daemon_version": "1.0.0", "capacity": 2,
	}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, enrollResp, http.StatusCreated, "enroll machine")
	macID := str(enrollResp.body, "machine_id")
	macToken := str(enrollResp.body, "machine_token")
	expectStatus(t, env.requestWithHeaders(http.MethodPost, "/api/v1/machines/heartbeat", macToken, map[string]any{
		"daemon_version": "1.0.0", "daemon_state": "online", "capacity": 2,
		"tools": []map[string]any{{
			"tool": "codex", "installed": true, "version": "1.0.0",
			"capabilities": []map[string]any{{"name": "skills", "status": "supported"}},
		}},
	}, map[string]string{"Idempotency-Key": uuid.NewString()}), http.StatusOK, "heartbeat")

	pinnedAgent := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name": "PinnedAgent", "visibility": "private", "runtime_kind": "machine",
		"machine_id": macID, "tool": "codex", "skills": []string{skillID},
	})
	expectStatus(t, pinnedAgent, http.StatusCreated, "create pinned agent")
	pinnedID := str(pinnedAgent.body, "id")

	followAgent := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name": "FollowAgent", "visibility": "private", "runtime_kind": "machine",
		"machine_id": macID, "tool": "codex", "skills": []string{skillID},
		"follow_latest_skills": []string{skillID},
	})
	expectStatus(t, followAgent, http.StatusCreated, "create follow-latest agent")
	followID := str(followAgent.body, "id")

	// Upstream changes -> check update -> apply update -> skill becomes v2.
	upstreamContent = "---\nname: release\nversion: 2.0.0\n---\nstep 2"
	checkResp := env.request(http.MethodPost, base+"/skills/"+skillID+"/check-update", token, map[string]any{})
	expectStatus(t, checkResp, http.StatusOK, "check update")
	if checkResp.body["update_available"] != true {
		t.Fatalf("expected update_available=true, got %+v", checkResp.body)
	}

	applyResp := env.requestWithHeaders(http.MethodPost, base+"/skills/"+skillID+"/update", token, map[string]any{},
		map[string]string{"If-Match": "1"})
	expectStatus(t, applyResp, http.StatusOK, "apply update")
	if applyResp.body["version"] != float64(2) || applyResp.body["update_available"] != false {
		t.Fatalf("expected v2 after update, got %+v", applyResp.body)
	}

	if userID == "" {
		// Look up owner user id for PrepareExecution.
		_ = pool.QueryRow(ctx, `SELECT id::text FROM users WHERE email = 'skills-owner@example.dev'`).Scan(&userID)
	}
	pinnedExec, err := agentSvc.PrepareExecution(ctx, wsID, pinnedID, userID)
	if err != nil {
		t.Fatalf("PrepareExecution pinned: %v", err)
	}
	if len(pinnedExec.Skills) != 1 || pinnedExec.Skills[0].Version != 1 || pinnedExec.Skills[0].Content != "step 1" {
		t.Fatalf("pinned agent must stay on v1, got %+v", pinnedExec.Skills)
	}

	followExec, err := agentSvc.PrepareExecution(ctx, wsID, followID, userID)
	if err != nil {
		t.Fatalf("PrepareExecution follow: %v", err)
	}
	if len(followExec.Skills) != 1 || followExec.Skills[0].Version != 2 || followExec.Skills[0].Content != "step 2" {
		t.Fatalf("follow-latest agent must resolve v2, got %+v", followExec.Skills)
	}

	// GET agent exposes latest_version and follow_latest flags cleanly.
	gotPinned := env.request(http.MethodGet, base+"/agents/"+pinnedID, token, nil)
	expectStatus(t, gotPinned, http.StatusOK, "get pinned agent")
	pinnedSkills, _ := gotPinned.body["skills"].([]any)
	firstPinned := pinnedSkills[0].(map[string]any)
	if firstPinned["version"] != float64(1) || firstPinned["latest_version"] != float64(2) || firstPinned["follow_latest"] == true {
		t.Fatalf("unexpected pinned skill ref: %+v", firstPinned)
	}
}
