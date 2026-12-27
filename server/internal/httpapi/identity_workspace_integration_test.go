package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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
	"github.com/podgents/podgents/server/internal/modelquota"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

// Integration tests run on a dedicated schema in a separate database (see pgtest) to avoid interfering with store migration rollback tests.
const t02Schema = "podgents_t02_it"

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type sentMail struct {
	To, Subject, Body string
}

type captureMailer struct {
	mu   sync.Mutex
	sent []sentMail
}

func (m *captureMailer) Configured() bool { return true }

func (m *captureMailer) Send(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, sentMail{To: to, Subject: subject, Body: body})
	return nil
}

func (m *captureMailer) last() (sentMail, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		return sentMail{}, false
	}
	return m.sent[len(m.sent)-1], true
}

type t02Env struct {
	t        *testing.T
	server   *httptest.Server
	pool     *pgxpool.Pool
	store    *store.Store
	mail     *captureMailer
	identity *identity.Service
	filesDir string
	logs     *syncBuffer
}

func newT02Env(t *testing.T) *t02Env {
	t.Helper()
	dsn := pgtest.DSN(t, t02Schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+t02Schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+t02Schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+t02Schema)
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
	cfg.Auth.Providers = []string{"password", "email", "github"}

	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	filesDir := t.TempDir()
	fileService, err := file.New(pool, filesDir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{})
	reapers.MarkPending("clusters", "applications")
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))

	topicService := topic.New(pool, nil, &events.Publisher{Journal: db, Hub: events.NewHub()}, topic.Options{Logger: logger})
	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Topics = topicService
	server.Connections = connection.New(pool, secretVault)
	server.Files = fileService
	server.Fields = field.New(pool)
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	server.ModelQuotas = modelquota.New(pool)
	server.Mailer = &captureMailer{}
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t02Env{
		t:        t,
		server:   httpServer,
		pool:     pool,
		store:    db,
		mail:     server.Mailer.(*captureMailer),
		identity: identityService,
		filesDir: filesDir,
		logs:     logBuffer,
	}
}

type response struct {
	status  int
	body    map[string]any
	raw     []byte
	headers http.Header
}

func (e *t02Env) request(method, path, token string, body any) response {
	e.t.Helper()
	return e.requestWithHeaders(method, path, token, body, nil)
}

func (e *t02Env) requestWithHeaders(method, path, token string, body any, headers map[string]string) response {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if method != http.MethodGet {
		request.Header.Set("Idempotency-Key", uuid.NewString())
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	out := response{status: resp.StatusCode, raw: raw, headers: resp.Header}
	if len(raw) > 0 && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") &&
		bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		if err := json.Unmarshal(raw, &out.body); err != nil {
			e.t.Fatalf("decode %s %s: %v (%s)", method, path, err, raw)
		}
	}
	return out
}

func expectStatus(t *testing.T, resp response, want int, label string) {
	t.Helper()
	if resp.status != want {
		t.Fatalf("%s: status = %d, want %d (body: %s)", label, resp.status, want, resp.raw)
	}
}

func expectCode(t *testing.T, resp response, want string, label string) {
	t.Helper()
	envelope, ok := resp.body["error"].(map[string]any)
	if !ok {
		t.Fatalf("%s: missing error envelope (status %d, body %s)", label, resp.status, resp.raw)
	}
	if code, _ := envelope["code"].(string); code != want {
		t.Fatalf("%s: error code = %q, want %q (body: %s)", label, code, want, resp.raw)
	}
}

func str(body map[string]any, key string) string {
	value, _ := body[key].(string)
	return value
}

func authBody(email, password, name string) map[string]any {
	return map[string]any{"email": email, "password": password, "display_name": name}
}

// TestIdentityWorkspaceAndSecurityLifecycle covers the main and rejection paths for WS-01-WS-05, SEC-01/02, AG-08, and I18N-01/03.
func TestIdentityWorkspaceAndSecurityLifecycle(t *testing.T) {
	env := newT02Env(t)

	// --- Accounts and sessions (WS-01) ---
	registered := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("Lin@Example.dev", "correct horse battery", "林澈"))
	expectStatus(t, registered, http.StatusCreated, "register")
	token := str(registered.body, "token")
	if !strings.HasPrefix(token, "ts_sess_") {
		t.Fatalf("session token = %q, want ts_sess_ prefix", token)
	}
	user := registered.body["user"].(map[string]any)
	if str(user, "email") != "lin@example.dev" {
		t.Fatalf("email must be normalized, got %q", str(user, "email"))
	}
	if _, leaks := user["password"]; leaks {
		t.Fatal("register response must not echo the password")
	}
	userID := str(user, "id")

	duplicate := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("lin@example.dev", "correct horse battery", "dup"))
	expectStatus(t, duplicate, http.StatusConflict, "duplicate register")
	expectCode(t, duplicate, "conflict", "duplicate register")

	badLogin := env.request(http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"provider": "password", "email": "lin@example.dev", "password": "wrong password",
	})
	expectCode(t, badLogin, "invalid_credentials", "wrong password")

	// Personal preferences affect only the current user (I18N-01/03).
	prefs := env.request(http.MethodPatch, "/api/v1/me", token, map[string]any{"locale": "zh-CN", "timezone": "Asia/Shanghai"})
	expectStatus(t, prefs, http.StatusOK, "update preferences")
	if str(prefs.body, "locale") != "zh-CN" || str(prefs.body, "timezone") != "Asia/Shanghai" {
		t.Fatalf("preferences not saved: %s", prefs.raw)
	}
	badLocale := env.request(http.MethodPatch, "/api/v1/me", token, map[string]any{"locale": "fr"})
	expectCode(t, badLocale, "invalid_argument", "unsupported locale")
	badZone := env.request(http.MethodPatch, "/api/v1/me", token, map[string]any{"timezone": "Mars/Olympus"})
	expectCode(t, badZone, "invalid_argument", "invalid timezone")

	// Account avatars draw from the shared preset/icon/emoji pool; uploads belong to a workspace.
	avatar := env.request(http.MethodPatch, "/api/v1/me", token, map[string]any{"avatar": "set:group:group-01-duo-terra"})
	expectStatus(t, avatar, http.StatusOK, "update avatar")
	if str(avatar.body, "avatar") != "set:group:group-01-duo-terra" {
		t.Fatalf("avatar not saved: %s", avatar.raw)
	}
	me := env.request(http.MethodGet, "/api/v1/me", token, nil)
	if str(me.body, "avatar") != "set:group:group-01-duo-terra" {
		t.Fatalf("avatar not returned by me: %s", me.raw)
	}
	uploadAvatar := env.request(http.MethodPatch, "/api/v1/me", token, map[string]any{
		"avatar": "upload:2f1d7c4e-1111-2222-3333-444455556666",
	})
	expectCode(t, uploadAvatar, "invalid_argument", "account avatar rejects uploads")
	unknownIcon := env.request(http.MethodPatch, "/api/v1/me", token, map[string]any{"avatar": "icon:not-an-icon"})
	expectCode(t, unknownIcon, "invalid_argument", "account avatar rejects unknown icons")

	second := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("chen@example.dev", "another long password", "陈夏"))
	expectStatus(t, second, http.StatusCreated, "register second user")
	secondToken := str(second.body, "token")
	secondID := str(second.body["user"].(map[string]any), "id")
	if locale := str(second.body["user"].(map[string]any), "locale"); locale != "en" {
		t.Fatalf("other user's locale must not be changed by the first user's preference, got %q", locale)
	}

	// --- Workspaces, invitations, and roles (WS-01/03/04) ---
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	if str(created.body, "role") != "superadmin" {
		t.Fatalf("creator must become superadmin: %s", created.raw)
	}

	got := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID, token, nil)
	expectStatus(t, got, http.StatusOK, "get workspace")
	version := int(got.body["version"].(float64))

	invitation := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", token, map[string]any{
		"email": "chen@example.dev", "role": "member",
	})
	expectStatus(t, invitation, http.StatusCreated, "create invitation")
	invitationToken := str(invitation.body, "token")
	if !strings.HasPrefix(invitationToken, "ts_inv_") {
		t.Fatalf("invitation token = %q, want ts_inv_ prefix", invitationToken)
	}
	if strings.Contains(env.logs.String(), invitationToken) {
		t.Fatal("invitation token must not be written to logs")
	}
	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/invitations", token, nil)
	expectStatus(t, listed, http.StatusOK, "list invitations")
	if strings.Contains(string(listed.raw), invitationToken) {
		t.Fatal("invitation list must never expose the token")
	}

	superadminInvite := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", token, map[string]any{
		"email": "other@example.dev", "role": "superadmin",
	})
	expectCode(t, superadminInvite, "invalid_argument", "superadmin invitation must use transfer")

	accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", secondToken, map[string]any{"token": invitationToken})
	expectStatus(t, accepted, http.StatusCreated, "accept invitation")
	if str(accepted.body, "role") != "member" {
		t.Fatalf("accepted role = %s", accepted.raw)
	}
	replayInvite := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", secondToken, map[string]any{"token": invitationToken})
	expectCode(t, replayInvite, "invitation_invalid", "invitation replay")

	members := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/members", token, nil)
	expectStatus(t, members, http.StatusOK, "list members")
	if !strings.Contains(string(members.raw), "chen@example.dev") {
		t.Fatalf("members missing invited user: %s", members.raw)
	}
	if !strings.Contains(string(members.raw), "set:group:group-01-duo-terra") {
		t.Fatalf("members missing account avatar: %s", members.raw)
	}

	// App authorization: admins grant access; revocation applies immediately to subsequent requests.
	granted := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/members/"+secondID, token, map[string]any{
		"app_ids": []string{"app-orders"},
	})
	expectStatus(t, granted, http.StatusOK, "grant app")
	if !strings.Contains(string(granted.raw), "app-orders") {
		t.Fatalf("app grant not saved: %s", granted.raw)
	}

	// Members' direct updates to workspace settings must be rejected (direct request, not relying on hidden buttons).
	denied := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID, secondToken, map[string]any{"name": "hacked"})
	expectCode(t, denied, "role_required", "member updates settings")
	deniedInvite := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/invitations", secondToken, nil)
	expectCode(t, deniedInvite, "role_required", "member lists invitations")

	// --- Shared connections and write-only secrets (AG-08, SEC-02) ---
	const secret = "ghp_SuperSecretValue123"
	conn := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/connections", token, map[string]any{
		"kind": "git", "name": "github-main", "endpoint": "https://github.com", "secret": secret,
		"config": map[string]any{"region": "cn", "access_token": secret},
	})
	expectStatus(t, conn, http.StatusCreated, "create connection")
	connectionID := str(conn.body, "id")
	if conn.body["secret_configured"] != true {
		t.Fatalf("secret_configured = %v", conn.body["secret_configured"])
	}
	if strings.Contains(string(conn.raw), secret) {
		t.Fatal("connection response must never echo the secret")
	}
	if config, ok := conn.body["config"].(map[string]any); ok {
		if _, leaked := config["access_token"]; leaked {
			t.Fatal("sensitive config keys must not be stored or returned")
		}
	}
	listConn := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/connections", secondToken, nil)
	expectStatus(t, listConn, http.StatusOK, "member reads connection metadata")
	if strings.Contains(string(listConn.raw), secret) || strings.Contains(env.logs.String(), secret) {
		t.Fatal("secret leaked into list response or logs")
	}
	var ciphertext []byte
	if err := env.pool.QueryRow(context.Background(),
		`SELECT ciphertext FROM secrets WHERE workspace_id = $1`, workspaceID).Scan(&ciphertext); err != nil {
		t.Fatalf("load ciphertext: %v", err)
	}
	if bytes.Contains(ciphertext, []byte(secret)) {
		t.Fatal("secret must be stored encrypted, not as plaintext")
	}

	masked := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/connections/"+connectionID, token, map[string]any{
		"secret_operation": "set", "secret": "••••••••",
	})
	expectCode(t, masked, "invalid_argument", "masked secret write-back")
	stale := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/connections/"+connectionID, token,
		map[string]any{"secret_operation": "keep"}, map[string]string{"If-Match": "999"})
	expectCode(t, stale, "precondition_failed", "stale If-Match")

	// --- Files and download authorization (SEC-01, TP-06) ---
	uploadBody := &bytes.Buffer{}
	writer := multipartWriter(t, uploadBody, "report.txt", "text/plain", "hello podgents attachment")
	uploadRequest, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/workspaces/"+workspaceID+"/files", uploadBody)
	uploadRequest.Header.Set("Content-Type", writer)
	uploadRequest.Header.Set("Authorization", "Bearer "+secondToken)
	uploadRequest.Header.Set("Idempotency-Key", uuid.NewString())
	uploadResp, err := http.DefaultClient.Do(uploadRequest)
	if err != nil {
		t.Fatal(err)
	}
	uploadRaw, _ := io.ReadAll(uploadResp.Body)
	_ = uploadResp.Body.Close()
	if uploadResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload status = %d (%s)", uploadResp.StatusCode, uploadRaw)
	}
	var uploaded map[string]any
	if err := json.Unmarshal(uploadRaw, &uploaded); err != nil {
		t.Fatal(err)
	}
	fileID := str(uploaded, "id")

	download := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/files/"+fileID+"/content", secondToken, nil)
	expectStatus(t, download, http.StatusOK, "download file")
	if string(download.raw) != "hello podgents attachment" {
		t.Fatalf("download body = %q", download.raw)
	}
	if cache := download.headers.Get("Cache-Control"); !strings.Contains(cache, "no-store") {
		t.Fatalf("download Cache-Control = %q, want no-store", cache)
	}

	// Re-uploading identical content returns the same file (deduplication is idempotent).
	reuploadBody := &bytes.Buffer{}
	reuploadType := multipartWriter(t, reuploadBody, "report.txt", "text/plain", "hello podgents attachment")
	reuploadRequest, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/workspaces/"+workspaceID+"/files", reuploadBody)
	reuploadRequest.Header.Set("Content-Type", reuploadType)
	reuploadRequest.Header.Set("Authorization", "Bearer "+secondToken)
	reuploadRequest.Header.Set("Idempotency-Key", uuid.NewString())
	reuploadResp, err := http.DefaultClient.Do(reuploadRequest)
	if err != nil {
		t.Fatal(err)
	}
	reuploadRaw, _ := io.ReadAll(reuploadResp.Body)
	_ = reuploadResp.Body.Close()
	if !strings.Contains(string(reuploadRaw), fileID) {
		t.Fatalf("re-upload must return the same file: %s", reuploadRaw)
	}

	// --- Cross-workspace denial (WS-02) ---
	other := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("yi@example.dev", "third long password", "乙用户"))
	otherToken := str(other.body, "token")
	crossRead := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/members", otherToken, nil)
	expectCode(t, crossRead, "workspace_scope_mismatch", "cross workspace read")
	crossFile := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/files/"+fileID+"/content", otherToken, nil)
	expectCode(t, crossFile, "workspace_scope_mismatch", "cross workspace file")

	// --- Idempotency keys (contracts/CONTRACTS.md §4) ---
	fieldBody := map[string]any{"resource_kind": "topic", "key": "owner_team", "label": "负责团队", "field_type": "text"}
	key := uuid.NewString()
	first := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", token, fieldBody, map[string]string{"Idempotency-Key": key})
	expectStatus(t, first, http.StatusCreated, "create field")
	secondResp := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", token, fieldBody, map[string]string{"Idempotency-Key": key})
	expectStatus(t, secondResp, http.StatusCreated, "idempotent replay")
	if str(first.body, "id") != str(secondResp.body, "id") {
		t.Fatal("same key + same body must return the first result")
	}
	if secondResp.headers.Get("Idempotent-Replay") != "true" {
		t.Fatal("replay must be marked with Idempotent-Replay")
	}
	different := map[string]any{"resource_kind": "topic", "key": "other", "label": "其他", "field_type": "text"}
	reused := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", token, different, map[string]string{"Idempotency-Key": key})
	expectCode(t, reused, "idempotency_key_reused", "same key different body")
	missing := env.requestWithHeaders(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", token, fieldBody, map[string]string{"Idempotency-Key": ""})
	expectCode(t, missing, "invalid_argument", "missing idempotency key")

	// --- Revocation applies immediately to subsequent requests (WS-04, SEC-01) ---
	removed := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/members/"+secondID, token, nil)
	expectStatus(t, removed, http.StatusNoContent, "remove member")
	revokedRead := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/members", secondToken, nil)
	expectCode(t, revokedRead, "workspace_scope_mismatch", "removed member reads members")
	revokedDownload := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/files/"+fileID+"/content", secondToken, nil)
	expectCode(t, revokedDownload, "workspace_scope_mismatch", "removed member downloads old file link")

	// Audit records for removed members are retained.
	var auditCount int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE workspace_id = $1 AND target_id = $2`, workspaceID, secondID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount == 0 {
		t.Fatal("audit records must be kept after member removal")
	}

	// --- Workspace deletion (WS-05) ---
	impact := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/deletion-impact", token, nil)
	expectStatus(t, impact, http.StatusOK, "deletion impact")
	if impact.body["members"].(float64) != 1 || impact.body["files"].(float64) != 1 || impact.body["connections"].(float64) != 1 {
		t.Fatalf("unexpected impact: %s", impact.raw)
	}
	wrongName := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, token, map[string]any{"confirm_name": "错误名称"})
	expectCode(t, wrongName, "invalid_argument", "delete workspace with wrong name")

	deleted := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, token, map[string]any{"confirm_name": "甲空间"})
	expectStatus(t, deleted, http.StatusAccepted, "delete workspace")
	if str(deleted.body, "state") != "succeeded" {
		t.Fatalf("deletion state = %s", deleted.raw)
	}
	results, _ := deleted.body["results"].([]any)
	seen := map[string]string{}
	for _, entry := range results {
		item, _ := entry.(map[string]any)
		seen[str(item, "resource")] = str(item, "state")
	}
	if seen["core"] != "detached" {
		t.Fatalf("core detach result = %v", seen)
	}
	if seen["machines"] != "detached" || seen["clusters"] != "skipped" {
		t.Fatalf("machine module must be registered (detached) and unimplemented modules skipped, got %v", seen)
	}
	if _, err := os.Stat(filepath.Join(env.filesDir, workspaceID)); !os.IsNotExist(err) {
		t.Fatalf("workspace file blobs must be removed, stat err = %v", err)
	}
	if list := env.request(http.MethodGet, "/api/v1/workspaces", token, nil); !strings.Contains(string(list.raw), `"items":[]`) {
		t.Fatalf("deleted workspace must disappear from the list: %s", list.raw)
	}
	// Deletion records are visible to the requester; others get the same result as for a missing workspace, avoiding existence disclosure.
	record := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/deletion", token, nil)
	expectStatus(t, record, http.StatusOK, "requester reads deletion record")
	if str(record.body, "state") != "succeeded" {
		t.Fatalf("deletion record state = %s", record.raw)
	}
	outsiderRecord := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/deletion", otherToken, nil)
	expectCode(t, outsiderRecord, "workspace_scope_mismatch", "outsider reads deletion record")

	// --- Logout and revoked sessions (SEC-01) ---
	logout := env.request(http.MethodDelete, "/api/v1/auth/session", token, nil)
	expectStatus(t, logout, http.StatusNoContent, "logout")
	afterLogout := env.request(http.MethodGet, "/api/v1/me", token, nil)
	expectCode(t, afterLogout, "session_expired", "revoked session")

	// Secrets must not be written to logs.
	if strings.Contains(env.logs.String(), secret) {
		t.Fatal("secret must never appear in logs")
	}
	_ = userID
	_ = version
}

// TestOAuthLogin links a provider identity to a local account.
func TestOAuthLogin(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			if r.FormValue("code") != "good-code" || r.FormValue("redirect_uri") != "https://podgents.test/login/oauth/github" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"gho_test_token","token_type":"bearer"}`))
		case "/user":
			if r.Header.Get("Authorization") != "Bearer gho_test_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"id":4242,"login":"lin","name":"林澈","email":"public@oauth.dev"}`))
		case "/user/emails":
			_, _ = w.Write([]byte(`[{"email":"lin@oauth.dev","primary":true,"verified":true}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer provider.Close()

	env := newT02Env(t)
	cfg := config.OAuthProvider{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		TokenURL:     provider.URL + "/token",
		UserInfoURL:  provider.URL + "/user",
	}
	// Close the default instance, then rebuild an identity service with OAuth enabled.
	env.identity = identity.New(env.pool, config.Auth{
		Providers: []string{"password", "github"}, SessionTTL: time.Hour,
		PasswordMinLength: 8, AllowRegistration: true, ResetTTL: time.Hour,
		GitHub: cfg,
	}, []string{"zh-CN", "en"}, "en")
	env.identity.SetOAuthHTTPClient("github", provider.Client())

	// Mount a server that uses this identity service by replacing the original server's Identity.
	newServer := httpapi.New(httpapiConfig(), env.store, events.NewHub(), auth.Chain{env.identity}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	newServer.Identity = env.identity
	newServer.Team = env.teamService()
	newServer.Mailer = &captureMailer{}
	httpServer := httptest.NewServer(newServer.Routes())
	defer httpServer.Close()

	login := func() response {
		payload, _ := json.Marshal(map[string]any{"provider": "github", "code": "good-code"})
		request, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/api/v1/auth/login", bytes.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", uuid.NewString())
		resp, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		return response{status: resp.StatusCode, body: body, raw: raw, headers: resp.Header}
	}

	first := login()
	expectStatus(t, first, http.StatusOK, "oauth login")
	user := first.body["user"].(map[string]any)
	if str(user, "email") != "lin@oauth.dev" {
		t.Fatalf("oauth user email = %v", user["email"])
	}
	firstID := str(user, "id")
	second := login()
	expectStatus(t, second, http.StatusOK, "oauth login again")
	if str(second.body["user"].(map[string]any), "id") != firstID {
		t.Fatal("repeated OAuth login must reuse the linked account")
	}

	bad := func() response {
		payload, _ := json.Marshal(map[string]any{"provider": "github", "code": "bad"})
		request, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/api/v1/auth/login", bytes.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", uuid.NewString())
		resp, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		return response{status: resp.StatusCode, body: body, raw: raw, headers: resp.Header}
	}
	expectCode(t, bad(), "unauthorized", "rejected oauth code")
}

func (e *t02Env) teamService() *team.Service {
	reapers := team.NewRegistry(team.CoreReaper{})
	return team.New(e.pool, time.Hour, reapers)
}

func httpapiConfig() config.Config {
	cfg := config.Default()
	cfg.InstanceMode = config.ModeHosted
	cfg.HTTP.PublicURL = "https://podgents.test"
	cfg.Auth.Providers = []string{"password", "github"}
	return cfg
}

// TestPasswordResetRevokesAllSessions covers account recovery and invalidation of old credentials.
func TestPasswordResetRevokesAllSessions(t *testing.T) {
	env := newT02Env(t)
	registered := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("reset@example.dev", "old password 123", "找回用户"))
	expectStatus(t, registered, http.StatusCreated, "register")
	oldToken := str(registered.body, "token")

	requested := env.request(http.MethodPost, "/api/v1/auth/password/forgot", "", map[string]any{"email": "reset@example.dev"})
	expectStatus(t, requested, http.StatusAccepted, "request password reset")
	mail, ok := env.mail.last()
	if !ok {
		t.Fatal("reset mail must be delivered through the configured transport")
	}
	match := regexp.MustCompile(`token=([A-Za-z0-9_\-]+)`).FindStringSubmatch(mail.Body)
	if len(match) != 2 {
		t.Fatalf("reset mail missing token: %q", mail.Body)
	}
	resetToken := match[1]

	unknown := env.request(http.MethodPost, "/api/v1/auth/password/forgot", "", map[string]any{"email": "nobody@example.dev"})
	expectStatus(t, unknown, http.StatusAccepted, "unknown email keeps the same response (no enumeration)")

	reset := env.request(http.MethodPost, "/api/v1/auth/password/reset", "", map[string]any{"token": resetToken, "password": "brand new password"})
	expectStatus(t, reset, http.StatusNoContent, "reset password")
	replay := env.request(http.MethodPost, "/api/v1/auth/password/reset", "", map[string]any{"token": resetToken, "password": "another password 1"})
	expectCode(t, replay, "invitation_invalid", "reset token replay")

	revoked := env.request(http.MethodGet, "/api/v1/me", oldToken, nil)
	expectCode(t, revoked, "session_expired", "old session after reset")

	oldPassword := env.request(http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"provider": "password", "email": "reset@example.dev", "password": "old password 123",
	})
	expectCode(t, oldPassword, "invalid_credentials", "old password")
	newPassword := env.request(http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"provider": "password", "email": "reset@example.dev", "password": "brand new password",
	})
	expectStatus(t, newPassword, http.StatusOK, "new password login")
}

// TestDeletionBlockedByInFlightOperation verifies deletion waits for in-flight operations to converge instead of pretending to succeed.
func TestDeletionBlockedByInFlightOperation(t *testing.T) {
	env := newT02Env(t)
	registered := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("block@example.dev", "blocking password", "阻塞用户"))
	token := str(registered.body, "token")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "阻塞空间"})
	workspaceID := str(created.body, "id")

	if _, err := env.pool.Exec(context.Background(), `
		INSERT INTO operation_journal (id, workspace_id, permission_point, target_resource, params_digest, state, expires_at)
		VALUES (gen_random_uuid(), $1, 'app.release.deploy', 'app-1', 'digest', 'approved', now() + interval '10 minutes')`,
		workspaceID); err != nil {
		t.Fatalf("insert in-flight operation: %v", err)
	}

	blocked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, token, map[string]any{"confirm_name": "阻塞空间"})
	expectCode(t, blocked, "workspace_delete_blocked", "delete with in-flight operation")
	envelope, _ := blocked.body["error"].(map[string]any)
	details, _ := envelope["details"].(map[string]any)
	blockers, _ := details["blockers"].([]any)
	if len(blockers) == 0 {
		t.Fatalf("blocked response must list blockers: %s", blocked.raw)
	}

	stillThere := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID, token, nil)
	expectStatus(t, stillThere, http.StatusOK, "workspace stays until in-flight work converges")

	var state string
	var deleted *time.Time
	if err := env.pool.QueryRow(context.Background(),
		`SELECT deletion_state, deleted_at FROM workspaces WHERE id = $1`, workspaceID).Scan(&state, &deleted); err != nil {
		t.Fatal(err)
	}
	if state != "active" || deleted != nil {
		t.Fatalf("blocked deletion must not modify the workspace: state=%s deleted=%v", state, deleted)
	}

	if _, err := env.pool.Exec(context.Background(),
		`UPDATE operation_journal SET state = 'applied' WHERE workspace_id = $1`, workspaceID); err != nil {
		t.Fatal(err)
	}
	deletedResp := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, token, map[string]any{"confirm_name": "阻塞空间"})
	expectStatus(t, deletedResp, http.StatusAccepted, "delete after in-flight converged")
	if str(deletedResp.body, "state") != "succeeded" {
		t.Fatalf("deletion state = %s", deletedResp.raw)
	}

	// Accessing a deleted workspace: it is no longer available to members and does not reveal whether it exists.
	after := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/members", token, nil)
	expectCode(t, after, "workspace_scope_mismatch", "deleted workspace access")
}

// multipartWriter builds a minimal multipart form and returns the Content-Type.
func multipartWriter(t *testing.T, buf *bytes.Buffer, name, contentType, content string) string {
	t.Helper()
	boundary := "----podgents" + uuid.NewString()
	fmt.Fprintf(buf, "--%s\r\n", boundary)
	fmt.Fprintf(buf, "Content-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\n", name)
	fmt.Fprintf(buf, "Content-Type: %s\r\n\r\n", contentType)
	buf.WriteString(content)
	fmt.Fprintf(buf, "\r\n--%s--\r\n", boundary)
	return "multipart/form-data; boundary=" + boundary
}
