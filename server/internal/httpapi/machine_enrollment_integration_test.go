package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
)

const t04Schema = "podgents_t04_it"

type t04Env struct {
	*t02Env
	machines *machine.Service
	api      *httpapi.Server
}

func newT04Env(t *testing.T) *t04Env {
	t.Helper()
	dsn := pgtest.DSN(t, t04Schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+t04Schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+t04Schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+t04Schema)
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
	cfg.HTTP.PublicURL = "https://podgents.test"
	cfg.Machine.ConnectTokenTTL = 30 * time.Minute
	cfg.Machine.HeartbeatInterval = 30 * time.Second
	cfg.Machine.OfflineAfter = 90 * time.Second
	cfg.Machine.CredentialTTL = 30 * time.Minute

	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)

	filesDir := t.TempDir()
	fileService, err := file.New(pool, filesDir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{})
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	machineService := machine.New(pool, machine.Options{
		Installer:         testInstaller(t, cfg),
		ConnectTokenTTL:   cfg.Machine.ConnectTokenTTL,
		HeartbeatInterval: cfg.Machine.HeartbeatInterval,
		OfflineAfter:      cfg.Machine.OfflineAfter,
		CredentialTTL:     cfg.Machine.CredentialTTL,
	})
	machineService.SetClock(func() time.Time { return time.Now().UTC() })

	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Files = fileService
	server.Machines = machineService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t04Env{
		t02Env:   &t02Env{t: t, server: httpServer, pool: pool, store: db, identity: identityService, filesDir: filesDir, logs: logBuffer},
		machines: machineService,
		api:      server,
	}
}

// TestMachineEnrollmentLifecycle covers positive and negative paths:
// one-time, expiring, workspace-bound enrollment; repeated start/registration stays isolated;
// revoking one workspace leaves another intact; tool capabilities; no credential echo; deletion only detaches.
func TestMachineEnrollmentLifecycle(t *testing.T) {
	env := newT04Env(t)

	registered := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("owner@example.dev", "correct horse battery", "Owner"))
	expectStatus(t, registered, http.StatusCreated, "register owner")
	token := str(registered.body, "token")

	workspaceA := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, workspaceA, http.StatusCreated, "create workspace A")
	workspaceAID := str(workspaceA.body, "id")

	// Non-admins cannot create connect tokens.
	outsider := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("outsider@example.dev", "correct horse battery", "Outsider"))
	expectStatus(t, outsider, http.StatusCreated, "register outsider")
	outsiderToken := str(outsider.body, "token")
	forbidden := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceAID+"/machines/connect-tokens", outsiderToken, nil)
	expectCode(t, forbidden, "workspace_scope_mismatch", "non-member cannot create connect token")

	// Admin creates a one-time, expiring, workspace-bound connect token.
	connect := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceAID+"/machines/connect-tokens", token, nil)
	expectStatus(t, connect, http.StatusCreated, "create connect token")
	connectToken := str(connect.body, "token")
	if len(connectToken) < 32 {
		t.Fatalf("connect token too short: %q", connectToken)
	}
	expiresAt := str(connect.body, "expires_at")
	if expiresAt == "" {
		t.Fatalf("connect token must carry expires_at: %s", connect.raw)
	}
	installCommand := str(connect.body, "install_command")
	// One command downloads, installs, configures, starts, and registers; users no longer install podgents-daemon first.
	if !strings.Contains(installCommand, "/install.sh") || !strings.Contains(installCommand, "https://podgents.test") {
		t.Fatalf("install command must use configured instance URL, got %q", installCommand)
	}
	if !strings.Contains(installCommand, "--workspace "+workspaceAID) || !strings.Contains(installCommand, "--token "+connectToken) {
		t.Fatalf("install command must carry workspace and one-time token, got %q", installCommand)
	}
	if strings.Contains(installCommand, "\n") {
		t.Fatalf("install command must stay single-line, got %q", installCommand)
	}
	if sessionID := str(connect.body, "session_id"); sessionID == "" {
		t.Fatalf("connect token must carry session_id: %s", connect.raw)
	}
	// The list does not echo connect tokens.
	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceAID+"/machines", token, nil)
	expectStatus(t, listed, http.StatusOK, "list machines before enroll")
	if strings.Contains(string(listed.raw), connectToken) {
		t.Fatalf("machine list must not echo connect token: %s", listed.raw)
	}

	// The connect token is exchanged for machine credentials; plaintext is returned only once.
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": connectToken, "name": "build-mac", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0", "capacity": 2,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID := str(enrolled.body, "machine_id")
	machineToken := str(enrolled.body, "machine_token")
	if str(enrolled.body, "workspace_id") != workspaceAID {
		t.Fatalf("enrollment must bind to the token's workspace: %s", enrolled.raw)
	}
	if machineID == "" || machineToken == "" {
		t.Fatalf("enroll response missing machine credential: %s", enrolled.raw)
	}

	// A connect token cannot be replayed.
	replay := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": connectToken, "name": "build-mac", "os": "darwin", "arch": "arm64",
	})
	expectStatus(t, replay, http.StatusConflict, "replay connect token")
	expectCode(t, replay, "conflict", "replay connect token")

	// Heartbeat reports tool capabilities; the server accepts only contract-defined names.
	heartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 2,
		"tools": []any{map[string]any{
			"tool": "claude-code", "installed": true, "version": "2.1.270",
			"authenticated": true, "version_supported": true,
			"capabilities": []any{map[string]any{"name": "append_input", "status": "supported", "note": "stream-json"}},
		}},
	})
	expectStatus(t, heartbeat, http.StatusOK, "heartbeat")
	if str(heartbeat.body, "state") != "active" || str(heartbeat.body, "workspace_id") != workspaceAID {
		t.Fatalf("heartbeat must confirm registration: %s", heartbeat.raw)
	}

	badHeartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"tools": []any{map[string]any{"tool": "unknown-tool", "installed": true}},
	})
	expectCode(t, badHeartbeat, "invalid_argument", "unknown tool rejected")

	listed = env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceAID+"/machines", token, nil)
	expectStatus(t, listed, http.StatusOK, "list machines after heartbeat")
	var items []map[string]any
	if err := json.Unmarshal(listed.raw, &items); err != nil || len(items) != 1 {
		t.Fatalf("expected exactly one machine, got %s", listed.raw)
	}
	machineRow := items[0]
	if str(machineRow, "daemon_state") != "online" || str(machineRow, "name") != "build-mac" {
		t.Fatalf("machine row not updated by heartbeat: %s", listed.raw)
	}
	if strings.Contains(string(listed.raw), machineToken) || strings.Contains(string(listed.raw), connectToken) {
		t.Fatalf("machine list must not leak credentials: %s", listed.raw)
	}

	// A second workspace independently enrolls the same physical machine: two separate records with no cross-reference.
	workspaceB := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "乙空间"})
	expectStatus(t, workspaceB, http.StatusCreated, "create workspace B")
	workspaceBID := str(workspaceB.body, "id")
	connectB := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceBID+"/machines/connect-tokens", token, nil)
	expectStatus(t, connectB, http.StatusCreated, "connect token B")
	enrolledB := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connectB.body, "token"), "name": "build-mac", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0",
	})
	expectStatus(t, enrolledB, http.StatusCreated, "enroll into workspace B")
	machineBID := str(enrolledB.body, "machine_id")
	machineBToken := str(enrolledB.body, "machine_token")

	// Revoking workspace A immediately invalidates its credential while workspace B's heartbeat remains valid.
	revoked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceAID+"/machines/"+machineID, token, nil)
	expectStatus(t, revoked, http.StatusOK, "revoke machine A")
	if str(revoked.body, "state") != "revoked" {
		t.Fatalf("revoke result should be revoked: %s", revoked.raw)
	}
	revokedHeartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{"daemon_state": "online"})
	expectStatus(t, revokedHeartbeat, http.StatusUnauthorized, "revoked credential heartbeat")
	expectCode(t, revokedHeartbeat, "unauthorized", "revoked credential heartbeat")
	if reason := revokedHeartbeat.body["error"].(map[string]any)["details"].(map[string]any)["reason"]; reason != "machine_revoked" {
		t.Fatalf("revoked heartbeat should carry reason=machine_revoked, got %v", reason)
	}
	otherHeartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineBToken, map[string]any{"daemon_state": "online"})
	expectStatus(t, otherHeartbeat, http.StatusOK, "other workspace heartbeat survives revocation")
	if str(otherHeartbeat.body, "workspace_id") != workspaceBID {
		t.Fatalf("other workspace heartbeat resolved wrong registration: %s", otherHeartbeat.raw)
	}

	// Revoking the other workspace only marks it revoked and leaves workspace A's history intact.
	revokedB := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceBID+"/machines/"+machineBID, token, nil)
	expectStatus(t, revokedB, http.StatusOK, "revoke machine B")
	listedB := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceBID+"/machines", token, nil)
	expectStatus(t, listedB, http.StatusOK, "list machines B")
	if !strings.Contains(string(listedB.raw), `"state":"revoked"`) {
		t.Fatalf("revoked machine should remain visible as history: %s", listedB.raw)
	}

	// Workspace deletion only detaches machines; it does not destroy physical machines.
	workspaceC := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "丙空间"})
	expectStatus(t, workspaceC, http.StatusCreated, "create workspace C")
	workspaceCID := str(workspaceC.body, "id")
	connectC := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceCID+"/machines/connect-tokens", token, nil)
	expectStatus(t, connectC, http.StatusCreated, "connect token C")
	enrolledC := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connectC.body, "token"), "name": "linux-1", "os": "linux", "arch": "amd64",
	})
	expectStatus(t, enrolledC, http.StatusCreated, "enroll into workspace C")
	machineCToken := str(enrolledC.body, "machine_token")

	deleted := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceCID, token, map[string]any{"confirm_name": "丙空间"})
	expectStatus(t, deleted, http.StatusAccepted, "delete workspace C")
	results, _ := deleted.body["results"].([]any)
	foundDetached := false
	for _, item := range results {
		row := item.(map[string]any)
		if row["resource"] == "machines" {
			foundDetached = row["state"] == "detached"
		}
	}
	if !foundDetached {
		t.Fatalf("workspace deletion must detach machines, got %s", deleted.raw)
	}
	deadHeartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineCToken, map[string]any{"daemon_state": "online"})
	expectStatus(t, deadHeartbeat, http.StatusUnauthorized, "machine revoked by workspace deletion")

	// Expired connect tokens cannot be used.
	expiring := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceBID+"/machines/connect-tokens", token, nil)
	expectStatus(t, expiring, http.StatusCreated, "create expiring connect token")
	env.machines.SetClock(func() time.Time { return time.Now().UTC().Add(31 * time.Minute) })
	expired := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(expiring.body, "token"), "name": "late", "os": "linux", "arch": "amd64",
	})
	expectStatus(t, expired, http.StatusConflict, "expired connect token")
	expectCode(t, expired, "conflict", "expired connect token")
	details := expired.body["error"].(map[string]any)["details"].(map[string]any)
	if details["reason"] != "connect_token_expired" {
		t.Fatalf("expired token reason mismatch: %v", details)
	}

	// Machine credentials can auto-expire; expiry affects only that registration and other workspaces keep working.
	expiringCredentialToken := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceBID+"/machines/connect-tokens", token, nil)
	expectStatus(t, expiringCredentialToken, http.StatusCreated, "credential expiry token")
	expiringCredential := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(expiringCredentialToken.body, "token"), "name": "short-lived", "os": "linux", "arch": "amd64",
	})
	expectStatus(t, expiringCredential, http.StatusCreated, "enroll short-lived credential")
	shortToken := str(expiringCredential.body, "machine_token")
	env.machines.SetClock(func() time.Time { return time.Now().UTC().Add(62 * time.Minute) })
	expiredCredential := env.request(http.MethodPost, "/api/v1/machines/heartbeat", shortToken, map[string]any{"daemon_state": "online"})
	expectStatus(t, expiredCredential, http.StatusUnauthorized, "expired credential heartbeat")
	credentialDetails := expiredCredential.body["error"].(map[string]any)["details"].(map[string]any)
	if credentialDetails["reason"] != "machine_credential_expired" {
		t.Fatalf("expired credential reason mismatch: %v", credentialDetails)
	}
	// Another workspace can re-enroll and remain usable after a credential expires.
	workspaceD := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "丁空间"})
	expectStatus(t, workspaceD, http.StatusCreated, "create workspace D")
	workspaceDID := str(workspaceD.body, "id")
	freshToken := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceDID+"/machines/connect-tokens", token, nil)
	expectStatus(t, freshToken, http.StatusCreated, "fresh token for workspace D")
	freshEnroll := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(freshToken.body, "token"), "name": "fresh", "os": "linux", "arch": "amd64",
	})
	expectStatus(t, freshEnroll, http.StatusCreated, "fresh enrollment after unrelated expiry")
	freshHeartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", str(freshEnroll.body, "machine_token"), map[string]any{"daemon_state": "online"})
	expectStatus(t, freshHeartbeat, http.StatusOK, "fresh credential works after another expired")

	// Audit records do not contain plaintext tokens.
	var auditContainsToken bool
	if err := env.pool.QueryRow(context.Background(), `
		SELECT EXISTS (
			SELECT 1 FROM audit_log
			WHERE workspace_id = $1 AND details::text LIKE '%' || $2 || '%'
		)`, workspaceAID, connectToken).Scan(&auditContainsToken); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if auditContainsToken {
		t.Fatal("audit log must not contain connect token plaintext")
	}

	// Machine registrations and credentials store only digests; the database contains no plaintext tokens.
	var plaintextCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM machine_credentials WHERE encode(token_hash, 'escape') LIKE '%' || $1 || '%'`,
		machineToken).Scan(&plaintextCount); err != nil {
		t.Fatalf("query credentials: %v", err)
	}
	if plaintextCount != 0 {
		t.Fatal("machine credential must be stored as a hash, not plaintext")
	}
}
