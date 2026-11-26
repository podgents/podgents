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
	runsvc "github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

// TestMultiDeviceDesktopLocalRuntime verifies end-to-end over HTTP that one user can enroll
// multiple desktop devices simultaneously, bind local Agents to specific devices, claim only
// matching device work, and disconnect one device without affecting the other.
func TestMultiDeviceDesktopLocalRuntime(t *testing.T) {
	dsn := pgtest.DSN(t, "podgents_multi_desktop_it")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	const schema = "podgents_multi_desktop_it"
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
	srv.Agents = agentSvc
	srv.Topics = topicSvc
	srv.Runs = runSvc
	srv.Idempotency = idempotency.New(pool, 24*time.Hour)

	httpServer := httptest.NewServer(srv.Routes())
	t.Cleanup(httpServer.Close)
	env := &t02Env{t: t, server: httpServer, pool: pool, store: db, identity: identitySvc, logs: &syncBuffer{}}

	reg := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("multidesk@example.dev", "correct horse battery", "MultiDesk"))
	expectStatus(t, reg, http.StatusCreated, "register owner")
	userToken := str(reg.body, "token")
	ws := env.request(http.MethodPost, "/api/v1/workspaces", userToken, map[string]any{"name": "MultiDesk"})
	expectStatus(t, ws, http.StatusCreated, "create workspace")
	wsID := str(ws.body, "id")
	base := "/api/v1/workspaces/" + wsID

	// Configure workspace model service required for local runtime agents.
	modelRes := env.request(http.MethodPut, base+"/model-service", userToken, map[string]any{
		"base_url":      "https://api.example.com/v1",
		"api":           "openai-completions",
		"api_key":       "sk-test-1234",
		"default_model": "fast",
		"models":        []map[string]any{{"id": "fast", "name": "Fast"}},
	})
	expectStatus(t, modelRes, http.StatusOK, "configure model service")

	const macDeviceID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const winDeviceID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	enrollDesktop := func(name, osName, arch, deviceID string) (string, string) {
		tokResp := env.requestWithHeaders(http.MethodPost, base+"/machines/local-runtime/connect-tokens", userToken,
			map[string]any{"device_id": deviceID}, map[string]string{"Idempotency-Key": uuid.NewString()})
		expectStatus(t, tokResp, http.StatusCreated, "issue desktop token for "+name)
		connectToken := str(tokResp.body, "token")

		enrollResp := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
			"token": connectToken, "name": name, "hostname": name,
			"os": osName, "arch": arch, "daemon_version": "1.0.0", "capacity": 2,
			"device_id": deviceID,
		}, map[string]string{"Idempotency-Key": uuid.NewString()})
		expectStatus(t, enrollResp, http.StatusCreated, "enroll "+name)
		mID := str(enrollResp.body, "machine_id")
		mTok := str(enrollResp.body, "machine_token")

		hbResp := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/heartbeat", mTok, map[string]any{
			"daemon_version": "1.0.0", "daemon_state": "online", "capacity": 2,
			"bundled_tools": []map[string]any{{
				"tool": "pi", "installed": true, "version": "1.5.2",
				"capabilities": []map[string]any{
					{"name": "skills", "status": "supported"},
					{"name": "mcp", "status": "supported"},
					{"name": "model_select", "status": "supported"},
				},
			}},
		}, map[string]string{"Idempotency-Key": uuid.NewString()})
		expectStatus(t, hbResp, http.StatusOK, "heartbeat "+name)
		return mID, mTok
	}

	macID, macToken := enrollDesktop("MacBook", "darwin", "arm64", macDeviceID)
	winID, winToken := enrollDesktop("Windows-PC", "windows", "amd64", winDeviceID)
	if macID == winID {
		t.Fatalf("expected distinct machine IDs for MacBook and Windows-PC, both got %q", macID)
	}

	// Both devices must remain active in local-runtime status queries and machine heartbeats.
	macStatus := env.request(http.MethodGet, base+"/machines/local-runtime?device_id="+macDeviceID, userToken, nil)
	expectStatus(t, macStatus, http.StatusOK, "mac local-runtime status")
	if str(macStatus.body, "state") != "active" || str(macStatus.body, "machine_id") != macID {
		t.Fatalf("mac status = %v, want active %q", macStatus.body, macID)
	}
	winStatus := env.request(http.MethodGet, base+"/machines/local-runtime?device_id="+winDeviceID, userToken, nil)
	expectStatus(t, winStatus, http.StatusOK, "windows local-runtime status")
	if str(winStatus.body, "state") != "active" || str(winStatus.body, "machine_id") != winID {
		t.Fatalf("windows status = %v, want active %q", winStatus.body, winID)
	}
	macHB := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/heartbeat", macToken, map[string]any{
		"daemon_version": "1.0.0", "daemon_state": "online", "capacity": 2,
		"bundled_tools": []map[string]any{{
			"tool": "pi", "installed": true, "version": "1.5.2",
			"capabilities": []map[string]any{
				{"name": "skills", "status": "supported"},
				{"name": "mcp", "status": "supported"},
				{"name": "model_select", "status": "supported"},
			},
		}},
	}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, macHB, http.StatusOK, "mac heartbeat stays active after windows enrolls")

	// Create two local Agents, one pinned to MacBook and one pinned to Windows-PC.
	macAgentRes := env.request(http.MethodPost, base+"/agents", userToken, map[string]any{
		"name": "MacAgent", "visibility": "private", "runtime_kind": "local",
		"machine_id": macID, "tool": "pi", "model": "fast",
	})
	expectStatus(t, macAgentRes, http.StatusCreated, "create mac local agent")
	macAgentID := str(macAgentRes.body, "id")
	if str(macAgentRes.body, "machine_id") != macID {
		t.Fatalf("mac agent machine_id = %q, want %q", str(macAgentRes.body, "machine_id"), macID)
	}

	winAgentRes := env.request(http.MethodPost, base+"/agents", userToken, map[string]any{
		"name": "WinAgent", "visibility": "private", "runtime_kind": "local",
		"machine_id": winID, "tool": "pi", "model": "fast",
	})
	expectStatus(t, winAgentRes, http.StatusCreated, "create windows local agent")
	winAgentID := str(winAgentRes.body, "id")
	if str(winAgentRes.body, "machine_id") != winID {
		t.Fatalf("windows agent machine_id = %q, want %q", str(winAgentRes.body, "machine_id"), winID)
	}

	// Trigger work for both Agents in a topic, and verify each desktop only claims its own Agent's work.
	topicRes := env.request(http.MethodPost, base+"/topics", userToken, map[string]any{
		"title":      "Multi-device routing",
		"visibility": "private",
		"mode":       "free",
		"participants": []map[string]any{
			{"kind": "agent", "id": macAgentID},
			{"kind": "agent", "id": winAgentID},
		},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "run on your respective machines",
			"mentions":    []string{macAgentID, winAgentID},
		},
	})
	expectStatus(t, topicRes, http.StatusCreated, "create topic")

	winClaim := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/runs/claim", winToken, map[string]any{
		"daemon_instance": "win-daemon-1", "capacity": 2,
	}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, winClaim, http.StatusOK, "windows claim")
	winLease, _ := winClaim.body["lease"].(map[string]any)
	if winLease == nil || str(winLease, "agent_id") != winAgentID {
		t.Fatalf("windows claimed lease = %v, want agent %q", winLease, winAgentID)
	}
	// Windows must not steal MacAgent's pending work on a second claim.
	winClaim2 := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/runs/claim", winToken, map[string]any{
		"daemon_instance": "win-daemon-1", "capacity": 2,
	}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, winClaim2, http.StatusOK, "windows second claim")
	if winClaim2.body["lease"] != nil {
		t.Fatalf("windows must not claim mac agent work, got lease %v", winClaim2.body["lease"])
	}

	macClaim := env.requestWithHeaders(http.MethodPost, "/api/v1/machines/runs/claim", macToken, map[string]any{
		"daemon_instance": "mac-daemon-1", "capacity": 2,
	}, map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, macClaim, http.StatusOK, "mac claim")
	macLease, _ := macClaim.body["lease"].(map[string]any)
	if macLease == nil || str(macLease, "agent_id") != macAgentID {
		t.Fatalf("mac claimed lease = %v, want agent %q", macLease, macAgentID)
	}

	// Parameterless DELETE must refuse when multiple active desktop devices exist.
	emptyDisc := env.request(http.MethodDelete, base+"/machines/local-runtime", userToken, nil)
	expectStatus(t, emptyDisc, http.StatusBadRequest, "reject ambiguous disconnect without target")

	// Updating MacAgent without machine_id must preserve its existing MacBook binding instead of moving it.
	macUpdate := env.request(http.MethodPut, base+"/agents/"+macAgentID, userToken, map[string]any{
		"name": "MacAgent", "visibility": "private", "runtime_kind": "local",
		"tool": "pi", "model": "fast", "role_prompt": "updated",
	})
	expectStatus(t, macUpdate, http.StatusOK, "update mac agent without machine_id")
	if str(macUpdate.body, "machine_id") != macID {
		t.Fatalf("mac agent machine_id after omit update = %q, want preserved %q", str(macUpdate.body, "machine_id"), macID)
	}

	// Malformed JSON body on connect-token issuance must return 400 instead of silently dropping target params.
	badTok := env.requestWithHeaders(http.MethodPost, base+"/machines/local-runtime/connect-tokens", userToken,
		"{not-json", map[string]string{"Idempotency-Key": uuid.NewString()})
	expectStatus(t, badTok, http.StatusBadRequest, "reject malformed token body")

	// Disconnecting Windows by device_id leaves MacBook active.
	discRes := env.request(http.MethodDelete, base+"/machines/local-runtime?device_id="+winDeviceID, userToken, nil)
	expectStatus(t, discRes, http.StatusOK, "disconnect windows by device_id")
	macAfter := env.request(http.MethodGet, base+"/machines/local-runtime?machine_id="+macID, userToken, nil)
	expectStatus(t, macAfter, http.StatusOK, "mac status after windows disconnect")
	if str(macAfter.body, "state") != "active" {
		t.Fatalf("mac status after windows disconnect = %v, want active", macAfter.body)
	}
}
