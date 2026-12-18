package httpapi_test

import (
	"bytes"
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

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelquota"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/shell"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/sshgw"
	"github.com/podgents/podgents/server/internal/stats"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

type governanceTestEnv struct {
	t      *testing.T
	pool   *pgxpool.Pool
	db     *store.Store
	pub    *events.Publisher
	server *httpapi.Server
	http   *httptest.Server
	ops    *ops.Service
	cfg    config.Config
}

func newGovernanceTestEnv(t *testing.T, schema string) *governanceTestEnv {
	t.Helper()
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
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
		t.Fatalf("connect pool: %v", err)
	}
	t.Cleanup(pool.Close)

	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate schema: %v", err)
	}

	cfg := config.Default()
	cfg.InstanceMode = config.ModeHosted
	cfg.HTTP.PublicURL = "https://podgents.test"
	cfg.Agent.ElevationTTL = 30 * time.Minute
	cfg.Limits.EventReplayMax = 200
	cfg.Limits.EventStreamHeartbeat = 5 * time.Second
	cfg.Limits.RunHeartbeatTimeout = 45 * time.Second
	cfg.Limits.RunRetryMaxAttempts = 2

	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	fileSvc, err := file.New(pool, t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identitySvc := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	notifSvc := notification.New(pool, logger)
	hub := events.NewHub()
	pub := &events.Publisher{Journal: db, Hub: hub, Observers: []events.Observer{notifSvc}, SyncObservers: true}
	skillSvc := skill.New(pool)
	agentSvc := agent.New(pool, secretVault, skillSvc, pub, agent.Options{ElevationTTL: cfg.Agent.ElevationTTL, Logger: logger})
	topicSvc := topic.New(pool, agentSvc, pub, topic.Options{Logger: logger})
	runSvc := run.New(pool, topicSvc, agentSvc, pub, run.Options{
		Logger: logger, RetryMaxAttempts: 2, HeartbeatTimeout: 45 * time.Second,
		ReconcileTimeout: 45 * time.Second, ContextBudgetTokens: 8000, RetryBackoffBase: time.Millisecond,
	})
	agentSvc.SetRunVisibility(topicSvc.NewRunVisibility(runSvc))
	machineSvc := machine.New(pool, machine.Options{Installer: testInstaller(t, cfg)})
	appSvc := app.New(pool, secretVault, pub, machineSvc, nil, app.Options{Logger: logger})
	topicSvc.Projects().SetAppDirectory(appSvc)
	opsSvc := ops.New(pool, topicSvc, agentSvc, notifSvc, logger)
	pub.Observers = append(pub.Observers, opsSvc)
	logStore := logstore.NewPGStore(pool, logger)
	statsSvc := stats.New(pool, stats.Options{})
	quotaSvc := modelquota.New(pool)
	auditSvc := audit.NewService(pool)
	shellSvc := shell.New(pool, shell.Options{})

	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{}, run.Reaper{})
	teamSvc := team.New(pool, time.Hour, reapers)
	teamSvc.SetBlobCleaner(fileSvc)

	srv := httpapi.New(cfg, db, hub, auth.Chain{identitySvc}, logger)
	srv.Identity = identitySvc
	srv.Team = teamSvc
	srv.Connections = connection.New(pool, secretVault)
	srv.Files = fileSvc
	srv.Fields = field.New(pool)
	srv.Machines = machineSvc
	srv.Agents = agentSvc
	srv.Skills = skillSvc
	srv.Idempotency = idempotency.New(pool, 24*time.Hour)
	srv.Topics = topicSvc
	srv.Runs = runSvc
	srv.App = appSvc
	srv.Ops = opsSvc
	srv.LogStore = logStore
	srv.Stats = statsSvc
	srv.ModelQuotas = quotaSvc
	srv.Audit = auditSvc
	srv.Shell = shellSvc
	srv.FileVisibility = topicSvc
	hostKey, err := sshgw.HostKey(cfg.Secrets.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	srv.SSHHostKey = hostKey.Authorized
	srv.SSHFingerprint = hostKey.Fingerprint
	srv.SSHGateway = sshgw.New(shellSvc, srv, hostKey.Signer, sshgw.Options{Logger: logger})

	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return &governanceTestEnv{
		t: t, pool: pool, db: db, pub: pub, server: srv, http: ts, ops: opsSvc, cfg: cfg,
	}
}

func (e *governanceTestEnv) req(method, path, token string, body any, headers ...map[string]string) response {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	r, err := http.NewRequest(method, e.http.URL+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if method != http.MethodGet && method != http.MethodHead {
		r.Header.Set("Idempotency-Key", uuid.NewString())
	}
	for _, h := range headers {
		for k, v := range h {
			r.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var decoded map[string]any
	_ = json.Unmarshal(raw, &decoded)
	return response{status: resp.StatusCode, body: decoded, raw: raw, headers: resp.Header}
}

func (e *governanceTestEnv) registerAndWorkspace(email, name, wsName string) (token, userID, wsID string) {
	e.t.Helper()
	reg := e.req(http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email": email, "password": "correct horse battery", "display_name": name,
	})
	expectStatus(e.t, reg, http.StatusCreated, "register "+email)
	token = str(reg.body, "token")
	userID = str(reg.body["user"].(map[string]any), "id")
	if wsName != "" {
		ws := e.req(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": wsName})
		expectStatus(e.t, ws, http.StatusCreated, "create workspace "+wsName)
		wsID = str(ws.body, "id")
	}
	return token, userID, wsID
}

func (e *governanceTestEnv) inviteUser(ownerToken, wsID, email, name, role string) (token, userID string) {
	e.t.Helper()
	token, userID, _ = e.registerAndWorkspace(email, name, "")
	inv := e.req(http.MethodPost, "/api/v1/workspaces/"+wsID+"/invitations", ownerToken, map[string]any{
		"email": email, "role": role,
	})
	expectStatus(e.t, inv, http.StatusCreated, "invite "+email)
	acc := e.req(http.MethodPost, "/api/v1/auth/invitations/accept", token, map[string]any{
		"token": str(inv.body, "token"),
	})
	expectStatus(e.t, acc, http.StatusCreated, "accept "+email)
	return token, userID
}

func (e *governanceTestEnv) enrollMachine(ownerToken, wsID, name string) (machineID, machineToken string) {
	e.t.Helper()
	tok := e.req(http.MethodPost, "/api/v1/workspaces/"+wsID+"/machines/connect-tokens", ownerToken, map[string]any{})
	expectStatus(e.t, tok, http.StatusCreated, "connect token")
	enroll := e.req(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token":          str(tok.body, "token"),
		"name":           name,
		"os":             "linux",
		"arch":           "amd64",
		"daemon_version": "0.1.3",
		"capacity":       2,
	})
	expectStatus(e.t, enroll, http.StatusCreated, "enroll machine")
	machineID = str(enroll.body, "machine_id")
	machineToken = str(enroll.body, "machine_token")
	hb := e.req(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.3",
		"tools": []map[string]any{{
			"tool": "claude-code", "installed": true, "version": "1.0.0", "authenticated": true, "version_supported": true,
		}},
	})
	expectStatus(e.t, hb, http.StatusOK, "machine heartbeat")
	return machineID, machineToken
}

func (e *governanceTestEnv) createApp(token, wsID, name string, projectIDs ...string) string {
	e.t.Helper()
	payload := map[string]any{
		"name": name, "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "nginx:1.27"},
	}
	if len(projectIDs) > 0 {
		payload["project_ids"] = projectIDs
	}
	resp := e.req(http.MethodPost, "/api/v1/workspaces/"+wsID+"/apps", token, payload)
	expectStatus(e.t, resp, http.StatusCreated, "create app "+name)
	return str(resp.body, "id")
}

// TestObserveModeHardBlocking verifies observe-mode ops runs are blocked on mutating HTTP calls,
// SSH/PodExec sessions, and mutating tool-proxy requests while still allowing reads and own-topic replies.
func TestObserveModeHardBlocking(t *testing.T) {
	env := newGovernanceTestEnv(t, "podgents_gov_observe")
	ownerToken, _, wsID := env.registerAndWorkspace("obs-owner@example.dev", "ObsOwner", "ObserveWS")
	base := "/api/v1/workspaces/" + wsID
	machineID, machineToken := env.enrollMachine(ownerToken, wsID, "edge-obs")

	agentResp := env.req(http.MethodPost, base+"/agents", ownerToken, map[string]any{
		"name": "ObserverBot", "visibility": "public", "machine_id": machineID, "tool": "claude-code", "enabled": true,
	})
	expectStatus(t, agentResp, http.StatusCreated, "create observer agent")
	agentID := str(agentResp.body, "id")

	// Grant broad mutating permissions to the agent so only observe-mode hard blocking can stop mutations.
	grantResp := env.req(http.MethodPut, base+"/agents/"+agentID+"/permissions", ownerToken, map[string]any{
		"permission_points": []string{
			string(v1.PermTopicMessage), string(v1.PermProjectRead), string(v1.PermProjectManage),
			string(v1.PermInfraRead), string(v1.PermMachineShell), string(v1.PermPodExec), string(v1.PermAppRestart),
		},
	})
	expectStatus(t, grantResp, http.StatusOK, "grant agent permissions")

	proj := env.req(http.MethodPost, base+"/projects", ownerToken, map[string]any{"name": "ObsProject"})
	expectStatus(t, proj, http.StatusCreated, "create project")
	projectID := str(proj.body, "id")

	// Assign the agent in observe mode and trigger an on-demand patrol.
	assign := env.req(http.MethodPut, base+"/ops/assignments", ownerToken, map[string]any{
		"object_kind": "project", "object_id": projectID, "agent_id": agentID, "autonomy_mode": "observe",
	})
	expectStatus(t, assign, http.StatusOK, "assign observe ops agent")

	patrol := env.req(http.MethodPost, base+"/ops/objects/project/"+projectID+"/patrol", ownerToken, map[string]any{})
	expectStatus(t, patrol, http.StatusCreated, "trigger observe patrol")
	incidentTopicID := str(patrol.body, "topic_id")
	if str(patrol.body, "autonomy_mode") != "observe" {
		t.Fatalf("expected incident autonomy_mode=observe, got %s", patrol.raw)
	}

	// Claim the queued run as the machine to obtain the real run credential.
	claim := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "obs-daemon", "capacity": 1,
	})
	expectStatus(t, claim, http.StatusOK, "claim patrol run")
	lease, _ := claim.body["lease"].(map[string]any)
	if lease == nil {
		t.Fatalf("expected claimed lease, got %s", claim.raw)
	}
	runID := str(lease, "run_id")
	runToken := str(lease, "run_token")
	if runToken == "" {
		t.Fatalf("expected minted run_token: %s", claim.raw)
	}

	// Read-only HTTP request is permitted.
	readProj := env.req(http.MethodGet, base+"/projects", runToken, nil)
	expectStatus(t, readProj, http.StatusOK, "observe run reads projects")

	// Posting diagnosis reply to the incident's own topic is permitted.
	ownReply := env.req(http.MethodPost, base+"/topics/"+incidentTopicID+"/messages", runToken, map[string]any{
		"body_format": "markdown", "body": "Diagnosis summary in observe mode.",
	})
	expectStatus(t, ownReply, http.StatusOK, "observe run replies to incident topic")

	// Posting to an unrelated topic is blocked.
	otherTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "OtherTopic", "visibility": "public", "mode": "directed",
		"first_message": map[string]any{"body_format": "markdown", "body": "hi"},
	})
	expectStatus(t, otherTopic, http.StatusCreated, "create other topic")
	otherPost := env.req(http.MethodPost, base+"/topics/"+str(otherTopic.body, "id")+"/messages", runToken, map[string]any{
		"body_format": "markdown", "body": "cross-topic write",
	})
	expectStatus(t, otherPost, http.StatusForbidden, "observe run blocked from posting to other topic")
	if !strings.Contains(string(otherPost.raw), "ops_observe_mode_read_only") {
		t.Fatalf("expected ops_observe_mode_read_only, got %s", otherPost.raw)
	}

	// Mutating project creation is blocked even though agent holds PermProjectManage.
	createBlocked := env.req(http.MethodPost, base+"/projects", runToken, map[string]any{"name": "SneakyProject"})
	expectStatus(t, createBlocked, http.StatusForbidden, "observe run blocked from creating project")
	if !strings.Contains(string(createBlocked.raw), "ops_observe_mode_read_only") {
		t.Fatalf("expected ops_observe_mode_read_only, got %s", createBlocked.raw)
	}

	// SSH WebSocket handshake with observe run token is rejected before upgrade.
	sshHandshake := env.req(http.MethodGet, "/api/v1/shell/ssh", runToken, nil)
	expectStatus(t, sshHandshake, http.StatusForbidden, "observe run blocked from SSH WebSocket")
	if !strings.Contains(string(sshHandshake.raw), "ops_observe_mode_read_only") {
		t.Fatalf("expected ops_observe_mode_read_only on SSH, got %s", sshHandshake.raw)
	}

	// Tool-proxy mutating request from daemon is blocked in observe mode.
	toolBlocked := env.req(http.MethodPost, "/api/v1/machines/runs/"+runID+"/tool-requests", machineToken, map[string]any{
		"permission_point": string(v1.PermAppRestart),
		"target_resource":  "/apps/a1/environments/e1/restart",
		"summary_key":      "test.restart",
	})
	expectStatus(t, toolBlocked, http.StatusForbidden, "observe run blocked from mutating tool proxy")
	if !strings.Contains(string(toolBlocked.raw), "ops_observe_mode_read_only") {
		t.Fatalf("expected ops_observe_mode_read_only on tool proxy, got %s", toolBlocked.raw)
	}

	// Simulate the startup window before incident.topic_id/run_id are backfilled:
	// opening message metadata still ties the topic to the observe-mode incident.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE agent_ops_incidents SET topic_id = NULL, run_id = NULL WHERE workspace_id = $1`, wsID); err != nil {
		t.Fatalf("clear incident topic/run link: %v", err)
	}
	earlyBlocked := env.req(http.MethodPost, base+"/projects", runToken, map[string]any{"name": "EarlyWindowProject"})
	expectStatus(t, earlyBlocked, http.StatusForbidden, "observe run blocked via opening message link before backfill")
	if !strings.Contains(string(earlyBlocked.raw), "ops_observe_mode_read_only") {
		t.Fatalf("expected ops_observe_mode_read_only before backfill, got %s", earlyBlocked.raw)
	}
}

// TestStatsEventsLogsAndAuditAuthorization verifies custom-role permission checks, quota isolation,
// private topic/app event filtering, and workspace-scoped audit log queries.
func TestStatsEventsLogsAndAuditAuthorization(t *testing.T) {
	env := newGovernanceTestEnv(t, "podgents_gov_authz")
	ownerToken, ownerID, wsID := env.registerAndWorkspace("authz-owner@example.dev", "Owner", "AuthzWS")
	base := "/api/v1/workspaces/" + wsID

	// Create a second workspace to verify audit log isolation across workspaces.
	otherToken, _, otherWSID := env.registerAndWorkspace("other-ws@example.dev", "OtherOwner", "OtherWS")
	_ = env.req(http.MethodPost, "/api/v1/workspaces/"+otherWSID+"/projects", otherToken, map[string]any{"name": "OtherProj"})

	memberToken, memberID := env.inviteUser(ownerToken, wsID, "plain-member@example.dev", "PlainMember", "member")
	adminToken, _ := env.inviteUser(ownerToken, wsID, "ws-admin@example.dev", "WsAdmin", "admin")

	// Create a minimal custom role lacking stats, event, log, and audit read points.
	roleResp := env.req(http.MethodPost, base+"/roles", ownerToken, map[string]any{
		"name":              "MinimalRole",
		"permission_points": []string{string(v1.PermTopicMessage)},
	})
	expectStatus(t, roleResp, http.StatusCreated, "create minimal custom role")
	minimalRoleID := str(roleResp.body, "id")
	minToken, minUserID := env.inviteUser(ownerToken, wsID, "minimal@example.dev", "MinimalUser", "member")
	assignRole := env.req(http.MethodPut, base+"/members/"+minUserID+"/role", ownerToken, map[string]any{
		"role": "member", "role_id": minimalRoleID,
	})
	expectStatus(t, assignRole, http.StatusOK, "assign minimal custom role")

	// Minimal role is rejected on stats, events, event stream, workspace logs, projects, and audit logs.
	from := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	to := time.Now().UTC().Format(time.RFC3339)
	expectStatus(t, env.req(http.MethodGet, base+"/stats/overview?from="+from+"&to="+to, minToken, nil), http.StatusForbidden, "stats overview requires PermStatsRead")
	expectStatus(t, env.req(http.MethodGet, base+"/stats/quotas", minToken, nil), http.StatusForbidden, "stats quotas requires PermStatsRead")
	expectStatus(t, env.req(http.MethodGet, base+"/events", minToken, nil), http.StatusForbidden, "events requires PermEventRead")
	expectStatus(t, env.req(http.MethodGet, base+"/events/stream", minToken, nil), http.StatusForbidden, "event stream requires PermEventRead")
	expectStatus(t, env.req(http.MethodGet, base+"/logs", minToken, nil), http.StatusForbidden, "logs requires PermAppLogs")
	expectStatus(t, env.req(http.MethodGet, base+"/projects", minToken, nil), http.StatusForbidden, "projects requires PermProjectRead")
	expectStatus(t, env.req(http.MethodGet, base+"/audit-logs", minToken, nil), http.StatusForbidden, "audit logs requires PermAuditRead")

	// Plain member has stats read, but must NOT receive workspace-wide model_service usage/quotas.
	memberQuotas := env.req(http.MethodGet, base+"/stats/quotas", memberToken, nil)
	expectStatus(t, memberQuotas, http.StatusOK, "member reads own stats quotas")
	if memberQuotas.body["model_service"] != nil {
		t.Fatalf("plain member must not receive global model_service quotas: %s", memberQuotas.raw)
	}
	ownerQuotas := env.req(http.MethodGet, base+"/stats/quotas", ownerToken, nil)
	expectStatus(t, ownerQuotas, http.StatusOK, "superadmin reads stats quotas")
	if ownerQuotas.body["model_service"] == nil {
		t.Fatalf("superadmin should receive model_service quotas: %s", ownerQuotas.raw)
	}

	// Custom role (tier=member) with app.logs.read + appA grant sees appA logs but not appB logs.
	appA := env.createApp(ownerToken, wsID, "app-alpha")
	appB := env.createApp(ownerToken, wsID, "app-beta")
	logsRole := env.req(http.MethodPost, base+"/roles", ownerToken, map[string]any{
		"name":              "LogsReader",
		"permission_points": []string{string(v1.PermAppRead), string(v1.PermAppLogs), string(v1.PermAuditRead)},
	})
	expectStatus(t, logsRole, http.StatusCreated, "create logs custom role")
	logsUserToken, logsUserID := env.inviteUser(ownerToken, wsID, "logs-reader@example.dev", "LogsUser", "member")
	expectStatus(t, env.req(http.MethodPut, base+"/members/"+logsUserID+"/role", ownerToken, map[string]any{
		"role": "member", "role_id": str(logsRole.body, "id"),
	}), http.StatusOK, "assign logs custom role")
	expectStatus(t, env.req(http.MethodPatch, base+"/members/"+logsUserID, ownerToken, map[string]any{
		"app_ids": []string{appA},
	}), http.StatusOK, "grant appA to logs user")
	expectStatus(t, env.req(http.MethodGet, base+"/logs?source=app&resource_id="+appA, logsUserToken, nil), http.StatusOK, "custom role reads authorized app logs")
	expectStatus(t, env.req(http.MethodGet, base+"/logs?source=app&resource_id="+appB, logsUserToken, nil), http.StatusForbidden, "custom role blocked from unauthorized app logs")

	// Event filtering: grant appA (not appB) to plain member, create private topic (owner only) and public topic.
	expectStatus(t, env.req(http.MethodPatch, base+"/members/"+memberID, ownerToken, map[string]any{
		"app_ids": []string{appA},
	}), http.StatusOK, "grant appA to plain member")

	privTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "SecretRoom", "visibility": "private", "mode": "directed",
		"first_message": map[string]any{"body_format": "markdown", "body": "classified"},
	})
	expectStatus(t, privTopic, http.StatusCreated, "create private topic")
	privTopicID := str(privTopic.body, "id")

	pubTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "PublicRoom", "visibility": "public", "mode": "directed",
		"first_message": map[string]any{"body_format": "markdown", "body": "hello everyone"},
	})
	expectStatus(t, pubTopic, http.StatusCreated, "create public topic")
	pubTopicID := str(pubTopic.body, "id")

	// Emit app-scoped events for appA and appB.
	for _, appID := range []string{appA, appB} {
		if _, err := env.pub.Append(context.Background(), v1.EventEnvelope{
			EventID:       uuid.NewString(),
			Type:          v1.EventAppConfigSaved,
			SchemaVersion: v1.SchemaVersion,
			WorkspaceID:   wsID,
			OccurredAt:    time.Now().UTC(),
			Source:        v1.EventSource{Kind: v1.SourceKindUser, ID: ownerID},
			Subject:       v1.Subject{AppID: appID},
			Causality:     v1.Causality{TraceID: uuid.NewString()},
			Payload:       json.RawMessage(`{"environment_id":"env-1","config_version":1,"app_version_id":"v1","deploy_intent":false,"pending":false}`),
		}); err != nil {
			t.Fatalf("publish app event: %v", err)
		}
	}

	// Member polls GET /events: must see public topic and appA, never private topic or appB.
	evResp := env.req(http.MethodGet, base+"/events?after_sequence=0&limit=50", memberToken, nil)
	expectStatus(t, evResp, http.StatusOK, "member lists events")
	if strings.Contains(string(evResp.raw), privTopicID) {
		t.Fatalf("private topic leaked in GET /events: %s", evResp.raw)
	}
	if strings.Contains(string(evResp.raw), appB) {
		t.Fatalf("unauthorized appB leaked in GET /events: %s", evResp.raw)
	}
	if !strings.Contains(string(evResp.raw), pubTopicID) || !strings.Contains(string(evResp.raw), appA) {
		t.Fatalf("expected public topic and appA in GET /events: %s", evResp.raw)
	}

	// Member connects to SSE stream from sequence 0: replay must also filter private topic and appB.
	streamCtx, streamCancel := context.WithCancel(context.Background())
	defer streamCancel()
	streamReq, err := http.NewRequestWithContext(streamCtx, http.MethodGet, env.http.URL+base+"/events/stream?after_sequence=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	streamReq.Header.Set("Authorization", "Bearer "+memberToken)
	streamResp, err := http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = streamResp.Body.Close() }()
	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE stream status = %d, want 200", streamResp.StatusCode)
	}
	frames := readFrames(t, streamResp.Body, func(frames []frame) bool {
		seenPub, seenAppA := false, false
		for _, f := range frames {
			if strings.Contains(f.data, pubTopicID) {
				seenPub = true
			}
			if strings.Contains(f.data, appA) {
				seenAppA = true
			}
		}
		return seenPub && seenAppA
	}, 3*time.Second)
	streamCancel()
	for _, f := range frames {
		if strings.Contains(f.data, privTopicID) || strings.Contains(f.data, appB) {
			t.Fatalf("SSE replay leaked forbidden event: %+v", f)
		}
	}

	// Audit log queries: plain member gets 403; admin and custom role with workspace.audit.read get 200.
	expectStatus(t, env.req(http.MethodGet, base+"/audit-logs", memberToken, nil), http.StatusForbidden, "plain member denied audit logs")
	expectStatus(t, env.req(http.MethodGet, base+"/audit-logs?limit=2", logsUserToken, nil), http.StatusOK, "custom role with workspace.audit.read lists audit logs")
	page1 := env.req(http.MethodGet, base+"/audit-logs?limit=2", adminToken, nil)
	expectStatus(t, page1, http.StatusOK, "admin lists audit logs page 1")
	items1, _ := page1.body["items"].([]any)
	if len(items1) != 2 || page1.body["has_more"] != true {
		t.Fatalf("expected 2 items with has_more=true, got %s", page1.raw)
	}
	if strings.Contains(string(page1.raw), otherWSID) {
		t.Fatalf("audit logs must not leak other workspace: %s", page1.raw)
	}
	nextBefore := int64(page1.body["next_before_id"].(float64))
	page2 := env.req(http.MethodGet, base+"/audit-logs?limit=5&before_id="+itoa(int(nextBefore)), adminToken, nil)
	expectStatus(t, page2, http.StatusOK, "admin lists audit logs page 2")
	items2, _ := page2.body["items"].([]any)
	if len(items2) == 0 {
		t.Fatalf("expected page 2 items, got %s", page2.raw)
	}
	for _, rawItem := range items2 {
		rec := rawItem.(map[string]any)
		if int64(rec["id"].(float64)) >= nextBefore {
			t.Fatalf("page 2 id %v must be < next_before_id %d", rec["id"], nextBefore)
		}
	}
	filtered := env.req(http.MethodGet, base+"/audit-logs?action=app.created&target_id="+appA, adminToken, nil)
	expectStatus(t, filtered, http.StatusOK, "filter audit logs by action and target_id")
	filteredItems, _ := filtered.body["items"].([]any)
	if len(filteredItems) != 1 {
		t.Fatalf("expected 1 filtered audit item, got %s", filtered.raw)
	}
	if str(filteredItems[0].(map[string]any), "actor_name") != "Owner" {
		t.Fatalf("expected resolved actor_name=Owner, got %s", filtered.raw)
	}
	if str(filteredItems[0].(map[string]any), "target_name") != "app-alpha" {
		t.Fatalf("expected resolved target_name=app-alpha, got %s", filtered.raw)
	}
}

// TestProjectGovernanceAtomicAppsAndArchiveGuards covers atomic project create/update with apps,
// UnlinkApp hardening, list topic batching, delete cleanup of ops assignments, and archived project guards.
func TestProjectGovernanceAtomicAppsAndArchiveGuards(t *testing.T) {
	env := newGovernanceTestEnv(t, "podgents_gov_proj")
	ownerToken, _, wsID := env.registerAndWorkspace("proj-owner@example.dev", "ProjOwner", "ProjWS")
	base := "/api/v1/workspaces/" + wsID

	memberToken, memberID := env.inviteUser(ownerToken, wsID, "proj-member@example.dev", "ProjMember", "member")
	app1 := env.createApp(ownerToken, wsID, "billing-api")
	app2 := env.createApp(ownerToken, wsID, "ledger-api")
	expectStatus(t, env.req(http.MethodPatch, base+"/members/"+memberID, ownerToken, map[string]any{
		"app_ids": []string{app1},
	}), http.StatusOK, "grant app1 to member")

	// Atomic project creation with linked apps.
	created := env.req(http.MethodPost, base+"/projects", ownerToken, map[string]any{
		"name": "CorePayments", "apps": []string{app1},
	})
	expectStatus(t, created, http.StatusCreated, "create project with apps")
	projectID := str(created.body, "id")
	if apps, _ := created.body["apps"].([]any); len(apps) != 1 || apps[0] != app1 {
		t.Fatalf("expected [app1], got %s", created.raw)
	}

	// Atomic project update with If-Match mismatch must roll back BOTH name and app links.
	badUpdate := env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "ShouldRollback", "apps": []string{app2},
	}, map[string]string{"If-Match": "99"})
	expectStatus(t, badUpdate, http.StatusPreconditionFailed, "stale If-Match rolls back atomic update")
	afterBad := env.req(http.MethodGet, base+"/projects/"+projectID, ownerToken, nil)
	expectStatus(t, afterBad, http.StatusOK, "fetch after failed atomic update")
	if str(afterBad.body, "name") != "CorePayments" {
		t.Fatalf("name changed after failed update: %s", afterBad.raw)
	}
	if apps, _ := afterBad.body["apps"].([]any); len(apps) != 1 || apps[0] != app1 {
		t.Fatalf("apps changed after failed update: %s", afterBad.raw)
	}

	// Atomic project update succeeding updates name and app links together.
	goodUpdate := env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "CorePaymentsV2", "apps": []string{app1, app2},
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, goodUpdate, http.StatusOK, "atomic update project name and apps")
	if apps, _ := goodUpdate.body["apps"].([]any); len(apps) != 2 {
		t.Fatalf("expected 2 apps after atomic update, got %s", goodUpdate.raw)
	}

	// UnlinkApp hardening: invalid project UUID -> 404; non-manager -> 403.
	expectStatus(t, env.req(http.MethodDelete, base+"/projects/not-a-uuid/apps/"+app1, ownerToken, nil), http.StatusNotFound, "unlink invalid project uuid")
	expectStatus(t, env.req(http.MethodDelete, base+"/projects/"+uuid.NewString()+"/apps/"+app1, ownerToken, nil), http.StatusNotFound, "unlink missing project")
	expectStatus(t, env.req(http.MethodDelete, base+"/projects/"+projectID+"/apps/"+app1, memberToken, nil), http.StatusForbidden, "non-manager cannot unlink app")

	// Topic created in project appears in batched GET /projects list (public visible to member, private hidden).
	pubTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "PublicProjectTopic", "visibility": "public", "mode": "directed", "project_id": projectID,
		"first_message": map[string]any{"body_format": "markdown", "body": "open"},
	})
	expectStatus(t, pubTopic, http.StatusCreated, "create public topic in project")
	privTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "PrivateProjectTopic", "visibility": "private", "mode": "directed", "project_id": projectID,
		"first_message": map[string]any{"body_format": "markdown", "body": "secret"},
	})
	expectStatus(t, privTopic, http.StatusCreated, "create private topic in project")

	// Non-manager cannot create a topic directly in someone else's project.
	memberTopicInOwnerProj := env.req(http.MethodPost, base+"/topics", memberToken, map[string]any{
		"title": "HijackTopic", "visibility": "public", "mode": "directed", "project_id": projectID,
		"first_message": map[string]any{"body_format": "markdown", "body": "nope"},
	})
	expectStatus(t, memberTopicInOwnerProj, http.StatusForbidden, "non-manager cannot attach topic to project")

	listForMember := env.req(http.MethodGet, base+"/projects", memberToken, nil)
	expectStatus(t, listForMember, http.StatusOK, "list projects for member")
	if !strings.Contains(string(listForMember.raw), "PublicProjectTopic") {
		t.Fatalf("list projects should include batched visible topics: %s", listForMember.raw)
	}
	if strings.Contains(string(listForMember.raw), "PrivateProjectTopic") {
		t.Fatalf("list projects must hide private topics from non-participants: %s", listForMember.raw)
	}

	// Assign an ops responsible agent to the project, then archive the project.
	machineID, _ := env.enrollMachine(ownerToken, wsID, "proj-ops-node")
	agentResp := env.req(http.MethodPost, base+"/agents", ownerToken, map[string]any{
		"name": "ProjOpsBot", "visibility": "public", "machine_id": machineID, "tool": "claude-code", "enabled": true,
	})
	expectStatus(t, agentResp, http.StatusCreated, "create ops agent")
	agentID := str(agentResp.body, "id")
	expectStatus(t, env.req(http.MethodPut, base+"/ops/assignments", ownerToken, map[string]any{
		"object_kind": "project", "object_id": projectID, "agent_id": agentID, "autonomy_mode": "observe",
	}), http.StatusOK, "assign ops agent to project")

	// Active project resolves ops agent for both project and inherited linked app.
	resolved, err := env.ops.ResolveResponsibleAgent(context.Background(), wsID, ops.ObjectApp, app1)
	if err != nil || resolved.Assignment == nil || resolved.Assignment.AgentID != agentID {
		t.Fatalf("expected active project inheritance for app1, got (%+v, %v)", resolved, err)
	}

	// Archive the project: mutations, app/topic attaches, and ops inheritance must all stop.
	expectStatus(t, env.req(http.MethodPatch, base+"/projects/"+projectID+"/archive", ownerToken, map[string]any{
		"archived": true,
	}), http.StatusOK, "archive project")

	expectStatus(t, env.req(http.MethodPut, base+"/projects/"+projectID+"/apps/"+app1, ownerToken, nil), http.StatusConflict, "link app to archived project")
	expectStatus(t, env.req(http.MethodDelete, base+"/projects/"+projectID+"/apps/"+app1, ownerToken, nil), http.StatusConflict, "unlink app from archived project")
	expectStatus(t, env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{"name": "EditedArchived"}), http.StatusConflict, "update archived project")
	expectStatus(t, env.req(http.MethodPost, base+"/apps", ownerToken, map[string]any{
		"name": "late-app", "source": "image", "project_ids": []string{projectID},
		"image": map[string]any{"reference": "nginx:1.27"},
	}), http.StatusConflict, "create app in archived project")
	expectStatus(t, env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "LateTopic", "visibility": "public", "mode": "directed", "project_id": projectID,
		"first_message": map[string]any{"body_format": "markdown", "body": "hi"},
	}), http.StatusConflict, "create topic in archived project")

	resDirect, errDirect := env.ops.ResolveResponsibleAgent(context.Background(), wsID, ops.ObjectProject, projectID)
	if errDirect != nil || resDirect.Assignment != nil {
		t.Fatalf("archived project must not resolve direct ops agent, got (%+v, %v)", resDirect, errDirect)
	}
	resInherited, errInherited := env.ops.ResolveResponsibleAgent(context.Background(), wsID, ops.ObjectApp, app1)
	if errInherited != nil || resInherited.Assignment != nil {
		t.Fatalf("archived project must not inherit ops agent to linked app, got (%+v, %v)", resInherited, errInherited)
	}

	// Deleting the project cleans up object_agent_assignments.
	expectStatus(t, env.req(http.MethodDelete, base+"/projects/"+projectID, ownerToken, nil), http.StatusNoContent, "delete project")
	var remaining int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM object_agent_assignments
		WHERE workspace_id = $1 AND object_kind = 'project' AND object_id = $2`,
		wsID, projectID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 remaining object_agent_assignments after project delete, got %d", remaining)
	}
}
