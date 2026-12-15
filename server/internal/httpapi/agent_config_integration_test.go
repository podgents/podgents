package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/vault"
)

const t06Schema = "podgents_t06_it"

type t06Visibility struct {
	mu      sync.Mutex
	allowed map[string]map[string]bool
}

func newT06Visibility() *t06Visibility {
	return &t06Visibility{allowed: map[string]map[string]bool{}}
}

func (v *t06Visibility) allow(runID string, userIDs ...string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.allowed[runID] == nil {
		v.allowed[runID] = map[string]bool{}
	}
	for _, userID := range userIDs {
		v.allowed[runID][userID] = true
	}
}

func (v *t06Visibility) Visible(_ context.Context, _ string, runID, userID string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.allowed[runID][userID], nil
}

type t06Env struct {
	*t02Env
	skills     *skill.Service
	agents     *agent.Service
	visibility *t06Visibility
}

func newT06Env(t *testing.T) *t06Env {
	t.Helper()
	dsn := pgtest.DSN(t, t06Schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+t06Schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+t06Schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+t06Schema)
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
	reapers := team.NewRegistry(team.CoreReaper{}, agent.Reaper{})
	reapers.MarkPending("clusters", "applications", "machines")
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))

	skillService := skill.New(pool)
	visibility := newT06Visibility()
	agentService := agent.New(pool, secretVault, skillService,
		&events.Publisher{Journal: db, Hub: events.NewHub()},
		agent.Options{ElevationTTL: cfg.Agent.ElevationTTL, RunVisibility: visibility, Logger: logger})

	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Files = fileService
	server.Connections = connection.New(pool, secretVault)
	server.Skills = skillService
	server.Agents = agentService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t06Env{
		t02Env:     &t02Env{t: t, server: httpServer, pool: pool, store: db, identity: identityService, filesDir: filesDir, logs: logBuffer},
		skills:     skillService,
		agents:     agentService,
		visibility: visibility,
	}
}

// registerUser registers an account and returns its token and user id.
func (e *t06Env) registerUser(email, name string) (string, string) {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody(email, "correct horse battery", name))
	expectStatus(e.t, resp, http.StatusCreated, "register "+email)
	return str(resp.body, "token"), str(resp.body["user"].(map[string]any), "id")
}

// seedMachine writes a machine registration with the same tool capability shape used elsewhere.
func (e *t06Env) seedMachine(workspaceID string) string {
	e.t.Helper()
	yes := true
	tools := []machine.Tool{
		{
			Tool: "claude-code", Installed: true, Version: "2.1.0", Authenticated: &yes, VersionSupported: &yes,
			Capabilities: []machine.Capability{
				{Name: "append_input", Status: "supported"},
				{Name: "resume_session", Status: "supported"},
				{Name: "tool_events", Status: "supported"},
				{Name: "usage_report", Status: "supported"},
				{Name: "model_select", Status: "supported"},
				{Name: "mcp", Status: "supported", Note: "claude mcp"},
				{Name: "skills", Status: "supported", Note: "plugin-dir"},
			},
		},
		{
			Tool: "codex", Installed: true, Version: "0.9.0", VersionSupported: &yes,
			Capabilities: []machine.Capability{
				{Name: "skills", Status: "unsupported", Note: "旧版本 Codex 没有原生技能机制"},
				{Name: "mcp", Status: "supported"},
				{Name: "model_select", Status: "supported"},
			},
		},
		{
			Tool: "pi", Installed: true, Version: "0.4.0", VersionSupported: &yes,
			Capabilities: []machine.Capability{
				{Name: "skills", Status: "unsupported", Note: "当前版本未暴露 --skill 开关"},
				{Name: "mcp", Status: "supported"},
				{Name: "model_select", Status: "supported"},
			},
		},
	}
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

func (e *t06Env) createSkill(token, workspaceID, name, content string) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/skills", token, map[string]any{
		"name": name, "description": "工作流", "content": content,
	})
}

func (e *t06Env) createConnection(token, workspaceID, kind, name string, secret string) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/connections", token, map[string]any{
		"kind": kind, "name": name, "endpoint": "https://mcp.example.dev", "secret": secret,
		"config": map[string]any{"transport": "stdio"},
	})
}

// agentBody returns a usable config; callers override fields as needed.
// Operation grants are not part of the config: write your own with grantPermissions.
func agentBody(machineID, name, visibility, tool string) map[string]any {
	return map[string]any{
		"name": name, "visibility": visibility, "machine_id": machineID, "tool": tool,
		"model": "claude-sonnet-4-5", "role_prompt": "你是发布助手", "work_dir": "apps/demo",
	}
}

// grantPermissions sets the caller's personal grant for this agent.
func (e *t06Env) grantPermissions(token, workspaceID, agentID string, points ...v1.PermissionPoint) response {
	e.t.Helper()
	values := make([]string, 0, len(points))
	for _, point := range points {
		values = append(values, string(point))
	}
	return e.request(http.MethodPut,
		"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", token,
		map[string]any{"permission_points": values})
}

// expectErrorReason asserts the error code and reason rather than human text.
func expectErrorReason(t *testing.T, err error, code v1.ErrorCode, reason, label string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected error %s, got nil", label, code)
	}
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("%s: expected APIError, got %T (%v)", label, err, err)
	}
	if apiErr.Code != code {
		t.Fatalf("%s: code = %s, want %s (details %v)", label, apiErr.Code, code, apiErr.Details)
	}
	if got, _ := apiErr.Details["reason"].(string); got != reason {
		t.Fatalf("%s: reason = %q, want %q (details %v)", label, got, reason, apiErr.Details)
	}
}

func identityMeta() identity.RequestMeta {
	return identity.RequestMeta{RequestID: uuid.NewString(), TraceID: uuid.NewString()}
}

func (e *t06Env) eventCount(workspaceID, eventType string) int {
	e.t.Helper()
	var count int
	if err := e.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM event_journal WHERE workspace_id = $1 AND type = $2`,
		workspaceID, eventType).Scan(&count); err != nil {
		e.t.Fatalf("count events: %v", err)
	}
	return count
}

func (e *t06Env) auditCount(workspaceID, action string) int {
	e.t.Helper()
	var count int
	if err := e.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_log WHERE workspace_id = $1 AND action = $2`,
		workspaceID, action).Scan(&count); err != nil {
		e.t.Fatalf("count audit rows: %v", err)
	}
	return count
}

// TestAgentConfigAndExtensions: config versions, public and private visibility,
// management separated from use, skill version binding, capability checks and secret injection.
func TestAgentConfigAndExtensions(t *testing.T) {
	env := newT06Env(t)

	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	ningToken, ningID := env.registerUser("ning@example.dev", "周宁")
	chenToken, chenID := env.registerUser("chen@example.dev", "陈夏")
	xuToken, xuID := env.registerUser("xu@example.dev", "徐婷")

	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	for _, invite := range []struct {
		email, role string
	}{{"ning@example.dev", "admin"}, {"chen@example.dev", "member"}, {"xu@example.dev", "member"}} {
		resp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", linToken,
			map[string]any{"email": invite.email, "role": invite.role})
		expectStatus(t, resp, http.StatusCreated, "invite "+invite.email)
		token := map[string]string{"ning@example.dev": ningToken, "chen@example.dev": chenToken, "xu@example.dev": xuToken}[invite.email]
		accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", token, map[string]any{"token": str(resp.body, "token")})
		expectStatus(t, accepted, http.StatusCreated, "accept "+invite.email)
	}

	machineID := env.seedMachine(workspaceID)

	// --- Skill catalog ---
	deniedSkill := env.createSkill(chenToken, workspaceID, "发布流程", "步骤：先预检")
	expectCode(t, deniedSkill, "role_required", "member creates skill")
	createdSkill := env.createSkill(ningToken, workspaceID, "发布流程", "步骤：先预检")
	expectStatus(t, createdSkill, http.StatusCreated, "create skill")
	skillID := str(createdSkill.body, "id")
	if version := int(createdSkill.body["version"].(float64)); version != 1 {
		t.Fatalf("skill version = %d, want 1", version)
	}
	updatedSkill := env.requestWithHeaders(http.MethodPatch,
		"/api/v1/workspaces/"+workspaceID+"/skills/"+skillID, ningToken,
		map[string]any{"content": "步骤：先预检，再灰度"}, map[string]string{"If-Match": "1"})
	expectStatus(t, updatedSkill, http.StatusOK, "update skill")
	if version := int(updatedSkill.body["version"].(float64)); version != 2 {
		t.Fatalf("skill version = %d, want 2", version)
	}
	staleSkill := env.requestWithHeaders(http.MethodPatch,
		"/api/v1/workspaces/"+workspaceID+"/skills/"+skillID, ningToken,
		map[string]any{"content": "被旧版本覆盖"}, map[string]string{"If-Match": "1"})
	expectCode(t, staleSkill, "precondition_failed", "stale skill update")
	memberReadsSkills := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/skills", chenToken, nil)
	expectStatus(t, memberReadsSkills, http.StatusOK, "member reads skill catalog")

	// Another workspace cannot reference these skills, and existence is not leaked.
	otherWorkspace := env.request(http.MethodPost, "/api/v1/workspaces", xuToken, map[string]any{"name": "乙空间"})
	expectStatus(t, otherWorkspace, http.StatusCreated, "create second workspace")
	otherWorkspaceID := str(otherWorkspace.body, "id")
	otherMachineID := env.seedMachine(otherWorkspaceID)
	crossBody := agentBody(otherMachineID, "越界助手", "private", "claude-code")
	crossBody["skills"] = []string{skillID}
	crossSkill := env.request(http.MethodPost, "/api/v1/workspaces/"+otherWorkspaceID+"/agents", xuToken, crossBody)
	expectCode(t, crossSkill, "invalid_argument", "cross-workspace skill binding")
	if !strings.Contains(string(crossSkill.raw), "skill_unavailable") {
		t.Fatalf("cross-space skill must be reported unavailable, got %s", crossSkill.raw)
	}

	// --- MCP connections and sensitive variables ---
	mcpConn := env.createConnection(ningToken, workspaceID, "mcp", "测试 MCP", "mcp-super-secret")
	expectStatus(t, mcpConn, http.StatusCreated, "create mcp connection")
	mcpID := str(mcpConn.body, "id")
	gitConn := env.createConnection(ningToken, workspaceID, "git", "代码仓库", "")
	expectStatus(t, gitConn, http.StatusCreated, "create git connection")

	// --- Create a private agent ---
	const secretValue = "sk-live-should-never-echo"
	body := agentBody(machineID, "发布助手", "private", "claude-code")
	body["skills"] = []string{skillID}
	body["mcp_servers"] = []string{mcpID}
	body["variables"] = []map[string]any{
		{"key": "API_TOKEN", "secret": true, "value": secretValue},
		{"key": "REGION", "value": "cn-hangzhou"},
	}
	agentResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, body)
	expectStatus(t, agentResp, http.StatusCreated, "create agent")
	agentID := str(agentResp.body, "id")
	chenGrant := env.grantPermissions(chenToken, workspaceID, agentID, v1.PermAppRelease, v1.PermAppRestart)
	expectStatus(t, chenGrant, http.StatusOK, "creator grants own permissions")
	if points, _ := chenGrant.body["permission_points"].([]any); len(points) != 2 {
		t.Fatalf("own grant must persist two points: %s", chenGrant.raw)
	}
	if int(agentResp.body["config_version"].(float64)) != 1 {
		t.Fatalf("config_version = %v, want 1", agentResp.body["config_version"])
	}
	if agentResp.body["public"] != false {
		t.Fatal("private agent must report public=false")
	}
	if strings.Contains(string(agentResp.raw), secretValue) || strings.Contains(env.logs.String(), secretValue) {
		t.Fatal("secret variable leaked into response or logs")
	}
	skillsOut, _ := agentResp.body["skills"].([]any)
	if len(skillsOut) != 1 {
		t.Fatalf("agent skills = %v", agentResp.body["skills"])
	}
	if version := int(skillsOut[0].(map[string]any)["version"].(float64)); version != 2 {
		t.Fatalf("agent must pin the current skill version 2, got %d", version)
	}
	variablesOut, _ := agentResp.body["variables"].([]any)
	if len(variablesOut) != 2 {
		t.Fatalf("agent variables = %v", agentResp.body["variables"])
	}
	for _, raw := range variablesOut {
		variable := raw.(map[string]any)
		if secret, _ := variable["secret"].(bool); secret {
			if _, leaked := variable["value"]; leaked {
				t.Fatal("secret variable must never expose a value field")
			}
			if variable["configured"] != true {
				t.Fatal("secret variable should be reported as configured")
			}
		}
	}
	var ciphertext []byte
	if err := env.pool.QueryRow(context.Background(), `
		SELECT ciphertext FROM secrets WHERE workspace_id = $1 AND purpose = 'agent_variable'`,
		workspaceID).Scan(&ciphertext); err != nil {
		t.Fatalf("read stored secret: %v", err)
	}
	if strings.Contains(string(ciphertext), secretValue) {
		t.Fatal("secret must be stored encrypted")
	}

	// Idempotency: the same key and body return the first result, a different body is rejected.
	idemBody := agentBody(machineID, "幂等助手", "private", "claude-code")
	idemKey := uuid.NewString()
	firstCreate := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents",
		chenToken, idemBody, map[string]string{"Idempotency-Key": idemKey})
	expectStatus(t, firstCreate, http.StatusCreated, "idempotent agent create")
	replayCreate := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents",
		chenToken, idemBody, map[string]string{"Idempotency-Key": idemKey})
	expectStatus(t, replayCreate, http.StatusCreated, "idempotent replay")
	if str(replayCreate.body, "id") != str(firstCreate.body, "id") {
		t.Fatalf("idempotent replay returned a different agent: %s vs %s", firstCreate.raw, replayCreate.raw)
	}
	reusedBody := agentBody(machineID, "另一个名字", "private", "claude-code")
	reusedKey := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents",
		chenToken, reusedBody, map[string]string{"Idempotency-Key": idemKey})
	expectCode(t, reusedKey, "idempotency_key_reused", "same key different body")

	// --- Capability checks before saving ---
	unsupportedBody := agentBody(machineID, "Codex 助手", "private", "codex")
	unsupportedBody["skills"] = []string{skillID}
	unsupported := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, unsupportedBody)
	expectCode(t, unsupported, "unsupported", "machine reports codex skills unsupported")
	if !strings.Contains(string(unsupported.raw), "tool_capability_unsupported") ||
		!strings.Contains(string(unsupported.raw), "skills") {
		t.Fatalf("unsupported response must name the capability: %s", unsupported.raw)
	}
	piUnsupportedBody := agentBody(machineID, "Pi 助手", "private", "pi")
	piUnsupportedBody["skills"] = []string{skillID}
	piUnsupported := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, piUnsupportedBody)
	expectCode(t, piUnsupported, "unsupported", "pi skills unsupported")
	if !strings.Contains(string(piUnsupported.raw), "tool_capability_unsupported") {
		t.Fatalf("unsupported capability must not be reported as supported: %s", piUnsupported.raw)
	}
	kindMismatch := agentBody(machineID, "错连接", "private", "claude-code")
	kindMismatch["mcp_servers"] = []string{str(gitConn.body, "id")}
	mismatch := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, kindMismatch)
	expectCode(t, mismatch, "invalid_argument", "non-mcp connection binding")
	badPoint := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions",
		chenToken, map[string]any{"permission_points": []string{"app.release.everything"}})
	expectCode(t, badPoint, "invalid_argument", "unknown permission point")
	if !strings.Contains(string(badPoint.raw), "app.release.everything") {
		t.Fatalf("unknown point must be reported explicitly: %s", badPoint.raw)
	}
	// A grant cannot exceed your role: a member selecting admin points is refused without changes.
	overreach := env.grantPermissions(chenToken, workspaceID, agentID, v1.PermWorkspaceDelete)
	expectCode(t, overreach, "role_required", "member grants an admin point to self")
	maskedBody := agentBody(machineID, "掩码变量", "private", "claude-code")
	maskedBody["variables"] = []map[string]any{{"key": "API_TOKEN", "secret": true, "value": "••••••"}}
	masked := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, maskedBody)
	expectCode(t, masked, "invalid_argument", "masked secret value")
	if !strings.Contains(string(masked.raw), "masked_value") {
		t.Fatalf("masked value must be rejected explicitly: %s", masked.raw)
	}
	missingMachine := agentBody(uuid.NewString(), "无机器", "private", "claude-code")
	noMachine := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, missingMachine)
	expectCode(t, noMachine, "invalid_argument", "unknown machine")

	// --- Visibility and management ---
	xuGet := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID, xuToken, nil)
	expectCode(t, xuGet, "not_found", "other member reads private agent")
	xuList := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents", xuToken, nil)
	expectStatus(t, xuList, http.StatusOK, "member lists agents")
	if strings.Contains(string(xuList.raw), agentID) {
		t.Fatal("private agent must not appear in another member's list")
	}
	adminGet := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID, ningToken, nil)
	expectStatus(t, adminGet, http.StatusOK, "admin reads private agent config")
	if strings.Contains(string(adminGet.raw), secretValue) {
		t.Fatal("admin reading config must not see secret values")
	}
	adminUpdateBody := agentBody(machineID, "发布助手", "private", "claude-code")
	adminUpdateBody["skills"] = []string{skillID}
	adminUpdateBody["mcp_servers"] = []string{mcpID}
	adminUpdateBody["variables"] = []map[string]any{
		{"key": "API_TOKEN", "secret": true, "operation": "keep"},
		{"key": "REGION", "value": "cn-hangzhou"},
	}
	adminUpdate := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID,
		ningToken, adminUpdateBody, map[string]string{"If-Match": "1"})
	expectStatus(t, adminUpdate, http.StatusOK, "admin updates private agent")
	if int(adminUpdate.body["config_version"].(float64)) != 2 {
		t.Fatalf("admin update must create config version 2: %s", adminUpdate.raw)
	}
	staleUpdate := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID,
		chenToken, adminUpdateBody, map[string]string{"If-Match": "1"})
	expectCode(t, staleUpdate, "precondition_failed", "stale agent update")

	// A public agent does not give regular members edit rights.
	publicBody := agentBody(machineID, "公开助手", "public", "claude-code")
	publicResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, publicBody)
	expectStatus(t, publicResp, http.StatusCreated, "create public agent")
	publicID := str(publicResp.body, "id")
	// Public means usable only: the creator's grants are not shared.
	publicCreatorGrant := env.grantPermissions(chenToken, workspaceID, publicID, v1.PermAppRelease)
	expectStatus(t, publicCreatorGrant, http.StatusOK, "creator grants permissions on public agent")
	xuSeesPublic := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents/"+publicID, xuToken, nil)
	expectStatus(t, xuSeesPublic, http.StatusOK, "member reads public agent")
	if points, _ := xuSeesPublic.body["my_permission_points"].([]any); len(points) != 0 {
		t.Fatalf("creator's grant must not be shared: %s", xuSeesPublic.raw)
	}
	// Each user grants their own set without affecting the creator.
	xuGrant := env.grantPermissions(xuToken, workspaceID, publicID, v1.PermAppLogs)
	expectStatus(t, xuGrant, http.StatusOK, "member grants own permissions on public agent")
	if points, _ := xuGrant.body["permission_points"].([]any); len(points) != 1 {
		t.Fatalf("member's own grant must persist: %s", xuGrant.raw)
	}
	chenSeesPublic := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents/"+publicID, chenToken, nil)
	expectStatus(t, chenSeesPublic, http.StatusOK, "creator reads own grant on public agent")
	if points, _ := chenSeesPublic.body["my_permission_points"].([]any); len(points) != 1 {
		t.Fatalf("creator's grant must stay unchanged: %s", chenSeesPublic.raw)
	}
	xuSees := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents/"+publicID, xuToken, nil)
	expectStatus(t, xuSees, http.StatusOK, "member reads public agent")
	xuEdit := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+publicID,
		xuToken, publicBody, nil)
	expectCode(t, xuEdit, "role_required", "member edits public agent")
	xuListPublic := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents", xuToken, nil)
	expectStatus(t, xuListPublic, http.StatusOK, "member lists public agents")
	if !strings.Contains(string(xuListPublic.raw), publicID) || strings.Contains(string(xuListPublic.raw), agentID) {
		t.Fatalf("list must contain public but not other members' private agents: %s", xuListPublic.raw)
	}

	// --- Use eligibility and server decisions ---
	ctx := context.Background()
	if decision, err := env.agents.CheckUsage(ctx, workspaceID, publicID, xuID, false); err != nil || !decision.Allowed {
		t.Fatalf("public agent usage: %+v err=%v", decision, err)
	}
	decision, err := env.agents.CheckUsage(ctx, workspaceID, agentID, xuID, false)
	if err != nil || decision.Allowed || decision.Code != v1.ErrAgentUsageDenied {
		t.Fatalf("private agent usage by other member: %+v err=%v", decision, err)
	}
	decision, err = env.agents.CheckUsage(ctx, workspaceID, agentID, chenID, false)
	if err != nil || !decision.Allowed {
		t.Fatalf("private agent usage by owner: %+v err=%v", decision, err)
	}
	decision, err = env.agents.CheckUsage(ctx, workspaceID, agentID, chenID, true)
	if err != nil || !decision.Allowed {
		t.Fatalf("arranged private work: %+v err=%v", decision, err)
	}
	decision, err = env.agents.CheckUsage(ctx, workspaceID, agentID, xuID, true)
	if err != nil || !decision.Allowed {
		t.Fatalf("arranged private work may be triggered by others: %+v err=%v", decision, err)
	}
	// Managing a private config does not imply using it.
	decision, err = env.agents.CheckUsage(ctx, workspaceID, agentID, ningID, false)
	if err != nil || decision.Allowed {
		t.Fatalf("admin cannot use a member's private agent: %+v err=%v", decision, err)
	}

	// --- Execution config and secret injection ---
	execution, err := env.agents.PrepareExecution(ctx, workspaceID, agentID, chenID)
	if err != nil {
		t.Fatalf("prepare execution: %v", err)
	}
	if execution.ConfigVersion != 2 || execution.SkillSetVersion == "" {
		t.Fatalf("execution must record config and skill versions: %+v", execution)
	}
	if execution.Variables["API_TOKEN"] != secretValue {
		t.Fatal("execution must inject the secret variable only here")
	}
	if execution.Variables["REGION"] != "cn-hangzhou" {
		t.Fatalf("plain variable not injected: %v", execution.Variables)
	}
	if len(execution.Skills) != 1 || !strings.Contains(execution.Skills[0].Content, "灰度") {
		t.Fatalf("skill content must resolve at the pinned version: %+v", execution.Skills)
	}
	if len(execution.McpServers) != 1 || execution.McpServers[0].Secret != "mcp-super-secret" {
		t.Fatalf("mcp injection wrong: %+v", execution.McpServers)
	}
	if execution.Tool != "claude-code" || execution.Model == "" || execution.WorkDir != "apps/demo" {
		t.Fatalf("execution config incomplete: %+v", execution)
	}
	if strings.Contains(env.logs.String(), secretValue) || strings.Contains(env.logs.String(), "mcp-super-secret") {
		t.Fatal("secret must not be written to logs")
	}

	// keep leaves the value, clear stops injecting it.
	keepBody := agentBody(machineID, "发布助手", "private", "claude-code")
	keepBody["skills"] = []string{skillID}
	keepBody["mcp_servers"] = []string{mcpID}
	keepBody["variables"] = []map[string]any{
		{"key": "API_TOKEN", "secret": true, "operation": "keep"},
		{"key": "REGION", "operation": "clear"},
	}
	keepResp := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID,
		chenToken, keepBody, map[string]string{"If-Match": "2"})
	expectStatus(t, keepResp, http.StatusOK, "keep and clear variables")
	execution, err = env.agents.PrepareExecution(ctx, workspaceID, agentID, chenID)
	if err != nil {
		t.Fatalf("prepare execution after clear: %v", err)
	}
	if execution.Variables["API_TOKEN"] != secretValue {
		t.Fatal("keep must not clear the existing secret")
	}
	if _, ok := execution.Variables["REGION"]; ok {
		t.Fatal("clear must remove the variable from injection")
	}

	// Deleting a connection still bound to an agent is refused, and if it is soft-deleted out of band execution fails clearly.
	blockedDelete := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/connections/"+mcpID, ningToken, nil)
	expectCode(t, blockedDelete, "conflict", "delete bound mcp connection must be rejected")
	if !strings.Contains(string(blockedDelete.raw), "connection_in_use") {
		t.Fatalf("delete bound mcp connection reason = %s", blockedDelete.raw)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE connections SET deleted_at = now() WHERE id = $1`, mcpID); err != nil {
		t.Fatalf("soft-delete mcp connection: %v", err)
	}
	_, execErr := env.agents.PrepareExecution(ctx, workspaceID, agentID, chenID)
	expectErrorReason(t, execErr, v1.ErrConflict, "connection_unavailable", "revoked connection")

	// Deleting a skill breaks execution, and new bindings are refused.
	deletedSkill := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/skills/"+skillID, ningToken, nil)
	expectStatus(t, deletedSkill, http.StatusNoContent, "delete skill")
	_, execErr = env.agents.PrepareExecution(ctx, workspaceID, agentID, chenID)
	expectErrorReason(t, execErr, v1.ErrConflict, "skill_unavailable", "deleted skill")
	rebind := agentBody(machineID, "重绑助手", "private", "claude-code")
	rebind["skills"] = []string{skillID}
	rebindResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, rebind)
	expectCode(t, rebindResp, "invalid_argument", "bind deleted skill")
	if !strings.Contains(string(rebindResp.raw), "skill_deleted") {
		t.Fatalf("deleted skill binding must be explicit: %s", rebindResp.raw)
	}

	// Disabled: no new runs, and history is kept.
	disableBody := agentBody(machineID, "发布助手", "private", "claude-code")
	disableEnabled := false
	disableBody["enabled"] = disableEnabled
	disableBody["variables"] = []map[string]any{{"key": "API_TOKEN", "secret": true, "operation": "keep"}}
	disableResp := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID,
		chenToken, disableBody, map[string]string{"If-Match": "3"})
	expectStatus(t, disableResp, http.StatusOK, "disable agent")
	if disableResp.body["enabled"] != false {
		t.Fatalf("agent should be disabled: %s", disableResp.raw)
	}
	if _, err := env.agents.PrepareExecution(ctx, workspaceID, agentID, chenID); err == nil {
		t.Fatal("disabled agent must not prepare execution")
	}
	if decision, err := env.agents.CheckUsage(ctx, workspaceID, agentID, chenID, false); err != nil || decision.Allowed {
		t.Fatalf("disabled agent must not accept new runs: %+v err=%v", decision, err)
	}
	history := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID, chenToken, nil)
	expectStatus(t, history, http.StatusOK, "disabled agent config remains readable")
	if int(history.body["config_version"].(float64)) != 4 {
		t.Fatalf("config history must keep every save: %s", history.raw)
	}

	// Removing a member revokes eligibility immediately, even for a public agent.
	removed := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/members/"+xuID, linToken, nil)
	expectStatus(t, removed, http.StatusNoContent, "remove member")
	decision, err = env.agents.CheckUsage(ctx, workspaceID, publicID, xuID, false)
	if err != nil || decision.Allowed || decision.Code != v1.ErrWorkspaceScope {
		t.Fatalf("removed member must lose usage eligibility: %+v err=%v", decision, err)
	}
}

// TestElevationLifecycle: one approval binds one logical operation,
// ineligible users cannot approve, and repeated, late or post-revocation approvals are handled.
func TestElevationLifecycle(t *testing.T) {
	env := newT06Env(t)

	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	ningToken, ningID := env.registerUser("ning@example.dev", "周宁")
	chenToken, chenID := env.registerUser("chen@example.dev", "陈夏")
	xuToken, xuID := env.registerUser("xu@example.dev", "徐婷")

	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	for _, invite := range []struct{ email, role, token string }{
		{"ning@example.dev", "admin", ningToken},
		{"chen@example.dev", "member", chenToken},
		{"xu@example.dev", "member", xuToken},
	} {
		resp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", linToken,
			map[string]any{"email": invite.email, "role": invite.role})
		expectStatus(t, resp, http.StatusCreated, "invite "+invite.email)
		accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", invite.token,
			map[string]any{"token": str(resp.body, "token")})
		expectStatus(t, accepted, http.StatusCreated, "accept "+invite.email)
	}
	machineID := env.seedMachine(workspaceID)

	// The creator of the private agent holds an app-orders grant; an admin approves.
	chenApp := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/members/"+chenID, linToken,
		map[string]any{"app_ids": []string{"app-orders"}})
	expectStatus(t, chenApp, http.StatusOK, "grant app to chen")

	body := agentBody(machineID, "测试助手", "private", "claude-code")
	agentResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", chenToken, body)
	expectStatus(t, agentResp, http.StatusCreated, "create agent")
	agentID := str(agentResp.body, "id")
	// Grants follow the user: both points are in their own grant.
	grants := env.grantPermissions(chenToken, workspaceID, agentID, v1.PermAppRelease, v1.PermAppRestart)
	expectStatus(t, grants, http.StatusOK, "creator grants own permissions")

	ctx := context.Background()
	runID := uuid.NewString()
	topicID := uuid.NewString()
	params := map[string]any{"replicas": float64(3), "image": "demo:v2"}
	// app.instance.scale is not in the user's grant, so the request takes a one-off elevation;
	// the approver still needs app authorization for app-users (an admin passes by role).
	base := agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: chenID, Point: v1.PermAppScale, AppID: "app-users",
		Target: "app-users/env-prod/cluster-1", Params: params, SummaryKey: "operation.app.scale",
	}

	// An existing permission point passes without an application.
	allowed, err := env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: chenID, Point: v1.PermAppRelease, AppID: "app-orders",
		Target: "app-orders/env-prod", Params: params,
	}, identityMeta())
	if err != nil || !allowed.Allowed || allowed.Elevated {
		t.Fatalf("granted capability must pass without elevation: %+v err=%v", allowed, err)
	}

	// The creator's grant is not shared: another user is refused even on a public agent.
	// app.read is not elevatable, so the refusal stays a plain forbidden and creates no operation.
	_, err = env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: xuID, Point: v1.PermAppRead, AppID: "app-orders",
		Target: "app-orders/env-prod", Params: params,
	}, identityMeta())
	expectErrorReason(t, err, v1.ErrForbidden,
		"permission point is not granted to this user for the agent", "creator's grant is not shared")

	// A non-member cannot act through an old run's identity; revocation is immediate.
	_, err = env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: uuid.NewString(), Point: v1.PermAppRelease, AppID: "app-orders",
		Target: "app-orders/env-prod", Params: params,
	}, identityMeta())
	expectErrorReason(t, err, v1.ErrWorkspaceScope, "requester is not an active member", "non-member requester")

	// Missing point: one application is created; repeats create no second one.
	first, err := env.agents.AuthorizeTool(ctx, base, identityMeta())
	if err != nil {
		t.Fatalf("authorize tool: %v", err)
	}
	if first.Allowed || first.Operation == nil || first.Operation.State != "requested" {
		t.Fatalf("expected a requested operation: %+v", first)
	}
	operationID := first.Operation.ID
	if first.Operation.ParamsDigest != agent.Digest(params) {
		t.Fatalf("params digest = %q", first.Operation.ParamsDigest)
	}
	second, err := env.agents.AuthorizeTool(ctx, base, identityMeta())
	if err != nil || second.Operation == nil || second.Operation.ID != operationID {
		t.Fatalf("repeat request must reuse the same operation: %+v err=%v", second, err)
	}
	if count := env.eventCount(workspaceID, "operation.requested"); count != 1 {
		t.Fatalf("operation.requested events = %d, want 1", count)
	}

	// A member without run visibility can neither see nor approve.
	adminDecide := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+operationID+"/decision", ningToken,
		map[string]any{"decision": "approved", "params_digest": first.Operation.ParamsDigest})
	expectCode(t, adminDecide, "not_found", "approver without run visibility")

	env.visibility.allow(runID, ningID)
	// A user with view rights but no eligibility is refused without changing the application.
	env.visibility.allow(runID, xuID)

	// The list reports read-only eligibility, so the page can disable approval.
	// The server stays authoritative and re-decides with the same rule.
	operationEligibilityFor := func(token string) (bool, string) {
		resp := env.request(http.MethodGet,
			"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/operations", token, nil)
		expectStatus(t, resp, http.StatusOK, "list operations")
		var items []map[string]any
		if err := json.Unmarshal(resp.raw, &items); err != nil {
			t.Fatalf("decode operations: %v (%s)", err, resp.raw)
		}
		if len(items) != 1 {
			t.Fatalf("operations = %d, want 1 (%s)", len(items), resp.raw)
		}
		canDecide, ok := items[0]["can_decide"].(bool)
		if !ok {
			t.Fatalf("operation must expose can_decide: %s", resp.raw)
		}
		reason, _ := items[0]["decision_blocked_reason"].(string)
		return canDecide, reason
	}
	if canDecide, reason := operationEligibilityFor(ningToken); !canDecide || reason != "" {
		t.Fatalf("admin with app authorization must be able to decide: can=%v reason=%q", canDecide, reason)
	}
	if canDecide, reason := operationEligibilityFor(xuToken); canDecide || reason != "app_not_authorized" {
		t.Fatalf("member without app authorization: can=%v reason=%q, want false/app_not_authorized", canDecide, reason)
	}
	// Read-only checks write no audit rows.
	if count := env.auditCount(workspaceID, "operation.approved"); count != 0 {
		t.Fatalf("listing operations must not write decision audit: %d", count)
	}
	unqualified := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+operationID+"/decision", xuToken,
		map[string]any{"decision": "approved"})
	expectCode(t, unqualified, "elevation_denied", "approver without app authorization")
	if !strings.Contains(string(unqualified.raw), "approver_not_qualified") {
		t.Fatalf("unqualified approval must explain the reason: %s", unqualified.raw)
	}
	// A mismatched parameter summary is refused.
	mismatch := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+operationID+"/decision", ningToken,
		map[string]any{"decision": "approved", "params_digest": "sha256:deadbeef"})
	expectCode(t, mismatch, "conflict", "params mismatch")

	approved := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+operationID+"/decision", ningToken,
		map[string]any{"decision": "approved", "params_digest": first.Operation.ParamsDigest, "note": "已核对"})
	expectStatus(t, approved, http.StatusOK, "approve operation")
	if str(approved.body, "state") != "approved" || str(approved.body, "decided_by") != ningID {
		t.Fatalf("approved operation: %s", approved.raw)
	}
	if count := env.eventCount(workspaceID, "operation.decided"); count != 1 {
		t.Fatalf("operation.decided events = %d, want 1", count)
	}
	// After a decision the list no longer offers approval and the reason matches the outcome.
	if canDecide, reason := operationEligibilityFor(ningToken); canDecide || reason != "already_decided" {
		t.Fatalf("decided operation: can=%v reason=%q, want false/already_decided", canDecide, reason)
	}
	// Repeating an approval creates no extra change or event.
	repeat := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+operationID+"/decision", ningToken,
		map[string]any{"decision": "approved"})
	expectStatus(t, repeat, http.StatusOK, "repeat approval")
	if str(repeat.body, "state") != "approved" {
		t.Fatalf("repeat approval changed state: %s", repeat.raw)
	}
	if count := env.eventCount(workspaceID, "operation.decided"); count != 1 {
		t.Fatalf("repeat approval must not emit another event, got %d", count)
	}

	// An approved credential is valid only for its target and parameters.
	granted, err := env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: chenID, Point: v1.PermAppScale, AppID: "app-users",
		Target: "app-users/env-prod/cluster-1", Params: params, OperationID: operationID,
	}, identityMeta())
	if err != nil || !granted.Allowed || !granted.Elevated {
		t.Fatalf("approved operation should authorize exactly this call: %+v err=%v", granted, err)
	}
	_, err = env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: chenID, Point: v1.PermAppScale, AppID: "app-users",
		Target: "app-users/env-prod/cluster-2", Params: params, OperationID: operationID,
	}, identityMeta())
	expectErrorReason(t, err, v1.ErrElevationExpired, "elevation grant expired, voided or bound to another operation", "grant bound to another target")
	// The same logical operation reuses the approval and writes no permanent grant.
	noLongTerm, err := env.agents.AuthorizeTool(ctx, base, identityMeta())
	if err != nil || !noLongTerm.Allowed || !noLongTerm.Elevated || noLongTerm.Operation == nil {
		t.Fatalf("already approved binding must reuse the grant: %+v err=%v", noLongTerm, err)
	}
	if noLongTerm.Operation.ID != operationID {
		t.Fatalf("approved operation should be reused, got %s", noLongTerm.Operation.ID)
	}
	// The long-term grant is unchanged, so another target needs a new application.
	elsewhere := base
	elsewhere.Target = "app-users/env-prod/cluster-9"
	fresh, err := env.agents.AuthorizeTool(ctx, elsewhere, identityMeta())
	if err != nil || fresh.Allowed || fresh.Operation == nil || fresh.Operation.ID == operationID {
		t.Fatalf("approval must not become a long-term capability: %+v err=%v", fresh, err)
	}

	// After reporting a result the credential cannot act again.
	applied, err := env.agents.RecordResult(ctx, agent.ResultInput{
		WorkspaceID: workspaceID, OperationID: operationID, State: "applied", Evidence: "deployment/42",
	}, identityMeta())
	if err != nil || applied.State != "applied" {
		t.Fatalf("record result: %+v err=%v", applied, err)
	}
	if count := env.eventCount(workspaceID, "operation.result"); count != 1 {
		t.Fatalf("operation.result events = %d, want 1", count)
	}
	_, err = env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: chenID, Point: v1.PermAppScale, AppID: "app-users",
		Target: "app-users/env-prod/cluster-1", Params: params, OperationID: operationID,
	}, identityMeta())
	expectErrorReason(t, err, v1.ErrConflict, "operation_already_applied", "applied operation replay")
	// Reporting the same result twice is idempotent and adds no event.
	repeatResult, err := env.agents.RecordResult(ctx, agent.ResultInput{
		WorkspaceID: workspaceID, OperationID: operationID, State: "applied", Evidence: "deployment/99",
	}, identityMeta())
	if err != nil || repeatResult.State != "applied" {
		t.Fatalf("repeat result must be idempotent: %+v err=%v", repeatResult, err)
	}
	if repeatResult.ExternalEvidence != "deployment/42" {
		t.Fatalf("repeat result must not overwrite evidence: %q", repeatResult.ExternalEvidence)
	}
	if count := env.eventCount(workspaceID, "operation.result"); count != 1 {
		t.Fatalf("repeat result must not emit another event, got %d", count)
	}

	// A new parameter set is a new application; after a refusal it is not retried.
	otherParams := map[string]any{"replicas": float64(1)} // A parameter change requires a new elevation request
	otherWork := base
	otherWork.Params = otherParams
	rejectable, err := env.agents.AuthorizeTool(ctx, otherWork, identityMeta())
	if err != nil || rejectable.Operation == nil || rejectable.Operation.ID == operationID {
		t.Fatalf("changed params must create a new operation: %+v err=%v", rejectable, err)
	}
	rejected := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+rejectable.Operation.ID+"/decision", ningToken,
		map[string]any{"decision": "rejected", "note": "生产禁止缩容"})
	expectStatus(t, rejected, http.StatusOK, "reject operation")
	if str(rejected.body, "state") != "rejected" {
		t.Fatalf("rejected operation: %s", rejected.raw)
	}
	_, err = env.agents.AuthorizeTool(ctx, otherWork, identityMeta())
	expectErrorReason(t, err, v1.ErrElevationDenied, "operation_rejected", "rejected operation re-request")
	// Three applications exist; repeats after the refusal add no events.
	if count := env.eventCount(workspaceID, "operation.requested"); count != 3 {
		t.Fatalf("rejected re-request must not create another event, got %d", count)
	}

	// Expiry: a late approval does not revive the request.
	expiredWork := base
	expiredWork.Params = map[string]any{"replicas": float64(9)}
	expiredOp, err := env.agents.AuthorizeTool(ctx, expiredWork, identityMeta())
	if err != nil || expiredOp.Operation == nil {
		t.Fatalf("create operation for expiry: %+v err=%v", expiredOp, err)
	}
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE operation_journal SET expires_at = now() - interval '1 minute' WHERE id = $1`,
		expiredOp.Operation.ID); err != nil {
		t.Fatal(err)
	}
	late := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+expiredOp.Operation.ID+"/decision", ningToken,
		map[string]any{"decision": "approved"})
	expectCode(t, late, "elevation_expired", "late approval")
	var expiredState string
	if err := env.pool.QueryRow(context.Background(),
		`SELECT state FROM operation_journal WHERE id = $1`, expiredOp.Operation.ID).Scan(&expiredState); err != nil {
		t.Fatal(err)
	}
	if expiredState != "expired" {
		t.Fatalf("expired operation state = %q", expiredState)
	}
	if count := env.eventCount(workspaceID, "operation.expired"); count != 1 {
		t.Fatalf("operation.expired events = %d, want 1", count)
	}
	// expireDue marks the row expired, so the list reports can_decide=false.
	expiredList := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/operations", ningToken, nil)
	expectStatus(t, expiredList, http.StatusOK, "list operations with expired row")
	var expiredItems []map[string]any
	if err := json.Unmarshal(expiredList.raw, &expiredItems); err != nil {
		t.Fatalf("decode operations: %v", err)
	}
	var expiredFound bool
	for _, item := range expiredItems {
		if str(item, "id") != expiredOp.Operation.ID {
			continue
		}
		expiredFound = true
		if str(item, "state") != "expired" {
			t.Fatalf("due operation must be persisted as expired first: %s", expiredList.raw)
		}
		if canDecide, _ := item["can_decide"].(bool); canDecide {
			t.Fatalf("expired operation must not be decidable: %s", expiredList.raw)
		}
		if reason, _ := item["decision_blocked_reason"].(string); reason != "expired" {
			t.Fatalf("expired reason = %q, want expired", reason)
		}
	}
	if !expiredFound {
		t.Fatalf("expired operation missing from list: %s", expiredList.raw)
	}

	// Clearing your grant voids pending applications and stops later tool requests.
	revoked := env.grantPermissions(chenToken, workspaceID, agentID)
	expectStatus(t, revoked, http.StatusOK, "revoke own permissions")
	if points, _ := revoked.body["permission_points"].([]any); len(points) != 0 {
		t.Fatalf("revoke must persist an empty grant: %s", revoked.raw)
	}
	if count := env.eventCount(workspaceID, "operation.voided"); count == 0 {
		t.Fatal("revoking a capability must void pending operations")
	}
	_, err = env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: chenID, Point: v1.PermAppScale, AppID: "app-users",
		Target: "app-users/env-prod/cluster-1", Params: params, OperationID: operationID,
	}, identityMeta())
	// An applied application is not voided by revocation but cannot execute again.
	expectErrorReason(t, err, v1.ErrConflict, "operation_already_applied", "revoked capability with applied grant")

	// After revocation the missing point asks for a new elevation instead of being hard-rejected.
	revokedWork, err := env.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: workspaceID, AgentID: agentID, RunID: runID, TopicID: topicID,
		RequestedBy: chenID, Point: v1.PermAppRestart, AppID: "app-users",
		Target: "app-users/env-prod/cluster-7", Params: params,
	}, identityMeta())
	if err != nil || revokedWork.Allowed || revokedWork.Operation == nil {
		t.Fatalf("revoked capability must request a one-time elevation: %+v err=%v", revokedWork, err)
	}
	restored := env.grantPermissions(chenToken, workspaceID, agentID, v1.PermAppRelease, v1.PermAppRestart)
	expectStatus(t, restored, http.StatusOK, "restore own permissions")

	// A finished run voids the application; a late approval does not revive it.
	runEndWork := base
	runEndWork.Params = map[string]any{"replicas": float64(11)}
	pending, err := env.agents.AuthorizeTool(ctx, runEndWork, identityMeta())
	if err != nil || pending.Operation == nil {
		t.Fatalf("create pending operation: %+v err=%v", pending, err)
	}
	voided, err := env.agents.VoidRunOperations(ctx, workspaceID, runID, "run_finished", identityMeta())
	if err != nil {
		t.Fatalf("void run operations: %v", err)
	}
	if voided < 1 {
		t.Fatal("run end must void pending operations")
	}
	lateRun := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+pending.Operation.ID+"/decision", ningToken,
		map[string]any{"decision": "approved"})
	expectCode(t, lateRun, "operation_voided", "late approval after run end")

	// The run-level list is constrained by run visibility, with readable parameters and state.
	env.visibility.allow(runID, chenID)
	list := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/operations", chenToken, nil)
	expectStatus(t, list, http.StatusOK, "list run operations")
	if !strings.Contains(string(list.raw), operationID) {
		t.Fatalf("run operations missing: %s", list.raw)
	}
	unrelatedRun := uuid.NewString()
	hidden := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+unrelatedRun+"/operations", xuToken, nil)
	expectCode(t, hidden, "not_found", "run operations without visibility")
}

// Workspace deletion soft-deletes agents and skills and clears variable ciphertext.
func TestWorkspaceDeletionReapsAgents(t *testing.T) {
	env := newT06Env(t)
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "丙空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID := env.seedMachine(workspaceID)

	body := agentBody(machineID, "收口助手", "private", "claude-code")
	body["variables"] = []map[string]any{{"key": "API_TOKEN", "secret": true, "value": "kept-secret"}}
	agentResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", linToken, body)
	expectStatus(t, agentResp, http.StatusCreated, "create agent")
	agentID := str(agentResp.body, "id")

	impact := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/deletion-impact", linToken, nil)
	expectStatus(t, impact, http.StatusOK, "deletion impact")
	if len(impact.body["blockers"].([]any)) != 0 {
		t.Fatalf("unexpected blockers: %s", impact.raw)
	}
	deletion := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, linToken,
		map[string]any{"confirm_name": "丙空间"})
	expectStatus(t, deletion, http.StatusAccepted, "delete workspace")
	results, _ := deletion.body["results"].([]any)
	found := false
	for _, raw := range results {
		if str(raw.(map[string]any), "resource") == "agents" {
			found = true
		}
	}
	if !found {
		t.Fatalf("deletion results must include the agents reaper: %s", deletion.raw)
	}
	var deletedAt *time.Time
	if err := env.pool.QueryRow(context.Background(),
		`SELECT deleted_at FROM agents WHERE id = $1`, agentID).Scan(&deletedAt); err != nil {
		t.Fatal(err)
	}
	if deletedAt == nil {
		t.Fatal("agents must be detached (soft deleted) on workspace deletion")
	}
	var clearedAt *time.Time
	if err := env.pool.QueryRow(context.Background(),
		`SELECT cleared_at FROM secrets WHERE workspace_id = $1 AND purpose = 'agent_variable'`,
		workspaceID).Scan(&clearedAt); err != nil {
		t.Fatal(err)
	}
	if clearedAt == nil {
		t.Fatal("agent variable secrets must be cleared on workspace deletion")
	}
}
