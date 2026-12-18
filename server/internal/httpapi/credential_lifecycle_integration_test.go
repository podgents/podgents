package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
)

// Real-database integration tests for delegated credentials and CLI pairing.
// Each case runs full migrations in an isolated schema without touching development data.
const t30Schema = "podgents_t30_it"

type t30Env struct {
	t        *testing.T
	server   *httptest.Server
	pool     *pgxpool.Pool
	identity *identity.Service
	logs     *syncBuffer
}

func newT30Env(t *testing.T) *t30Env {
	t.Helper()
	dsn := pgtest.DSN(t, t30Schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+t30Schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+t30Schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+t30Schema)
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
	cfg.Auth.Providers = []string{"password"}

	reapers := team.NewRegistry(team.CoreReaper{})
	teamService := team.New(pool, time.Hour, reapers)
	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))

	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Fields = field.New(pool)
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t30Env{t: t, server: httpServer, pool: pool, identity: identityService, logs: logBuffer}
}

func (e *t30Env) request(method, path, token string, body any) response {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = strings.NewReader(string(payload))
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
		strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		if err := json.Unmarshal(raw, &out.body); err != nil {
			e.t.Fatalf("decode %s %s: %v (%s)", method, path, err, raw)
		}
	}
	return out
}

// registerUser creates an account and returns (sessionToken, userID).
func (e *t30Env) registerUser(email, password string) (string, string) {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email": email, "password": password, "display_name": email,
	})
	expectStatus(e.t, resp, http.StatusCreated, "register "+email)
	return str(resp.body, "token"), str(resp.body["user"].(map[string]any), "id")
}

func (e *t30Env) createWorkspace(token, name string) string {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": name})
	expectStatus(e.t, resp, http.StatusCreated, "create workspace "+name)
	return str(resp.body, "id")
}

func (e *t30Env) inviteMember(ownerToken, workspaceID, email string) string {
	e.t.Helper()
	invitation := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken,
		map[string]any{"email": email, "role": "member"})
	expectStatus(e.t, invitation, http.StatusCreated, "invite "+email)
	return str(invitation.body, "token")
}

func (e *t30Env) acceptInvitation(token, invitationToken string) {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/v1/auth/invitations/accept", token,
		map[string]any{"token": invitationToken})
	expectStatus(e.t, resp, http.StatusCreated, "accept invitation")
}

func (e *t30Env) createToken(sessionToken, workspaceID, label string, scopes []string, expiresIn string) response {
	e.t.Helper()
	body := map[string]any{"label": label, "workspace_id": workspaceID, "scopes": scopes}
	if expiresIn != "" {
		body["expires_in"] = expiresIn
	}
	return e.request(http.MethodPost, "/api/v1/automation-tokens", sessionToken, body)
}

// TestCredentialLifecycleAndScope covers creation, listing, scope caps, workspace binding,
// immediate revocation and expiry, member removal, approval rejection, audit attribution, and secret redaction.
func TestCredentialLifecycleAndScope(t *testing.T) {
	env := newT30Env(t)
	ownerToken, _ := env.registerUser("owner@example.dev", "a long enough password")
	otherToken, otherID := env.registerUser("other@example.dev", "a long enough password")
	workspaceID := env.createWorkspace(ownerToken, "甲空间")
	otherWorkspaceID := env.createWorkspace(otherToken, "乙空间")
	env.acceptInvitation(otherToken, env.inviteMember(ownerToken, workspaceID, "other@example.dev"))
	env.acceptInvitation(ownerToken, env.inviteMember(otherToken, otherWorkspaceID, "owner@example.dev"))

	created := env.createToken(ownerToken, workspaceID, "ci-read", []string{"read"}, "720h")
	expectStatus(t, created, http.StatusCreated, "create read token")
	readToken := str(created.body, "token")
	if !strings.HasPrefix(readToken, "ts_pat_") {
		t.Fatalf("token = %q, want ts_pat_ prefix", readToken)
	}
	if len(readToken) != len("ts_pat_")+43 {
		t.Fatalf("token length = %d, want ts_pat_ + 43 base64url chars", len(readToken))
	}
	tokenID := str(created.body, "id")
	if hint := str(created.body, "token_hint"); strings.Contains(hint, readToken[len(readToken)-8:]) {
		t.Fatalf("token_hint %q leaks the token suffix", hint)
	}
	if cached := created.headers.Get("Cache-Control"); cached != "no-store" {
		t.Fatalf("create response Cache-Control = %q, want no-store", cached)
	}
	// Secrets are shown only once; list responses contain no plaintext.
	listed := env.request(http.MethodGet, "/api/v1/automation-tokens", ownerToken, nil)
	expectStatus(t, listed, http.StatusOK, "list tokens")
	if strings.Contains(string(listed.raw), readToken) {
		t.Fatal("token list must never expose plaintext")
	}
	// Plaintext must not appear in logs either.
	if strings.Contains(env.logs.String(), readToken) {
		t.Fatal("token must not appear in request logs")
	}

	// Read-only credential: reads succeed and writes are rejected by scope caps.
	if resp := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/fields", readToken, nil); resp.status != http.StatusOK {
		t.Fatalf("read with read scope: status %d (%s)", resp.status, resp.raw)
	}
	writeAttempt := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", readToken, map[string]any{
		"resource_kind": "topic", "key": "priority", "label": "优先级", "field_type": "text",
	})
	expectStatus(t, writeAttempt, http.StatusForbidden, "write with read scope")
	expectReason(t, writeAttempt, "scope_required")

	// Workspace binding: other workspaces are rejected even for members, without revealing existence.
	crossSpace := env.request(http.MethodGet, "/api/v1/workspaces/"+otherWorkspaceID+"/fields", readToken, nil)
	expectStatus(t, crossSpace, http.StatusForbidden, "cross workspace read")
	expectCode(t, crossSpace, "workspace_scope_mismatch", "cross workspace read")
	// Workspace list also returns only the bound workspace.
	workspaces := env.request(http.MethodGet, "/api/v1/workspaces", readToken, nil)
	expectStatus(t, workspaces, http.StatusOK, "list workspaces with token")
	items, _ := workspaces.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != workspaceID {
		t.Fatalf("token workspace list = %s, want only the bound workspace", workspaces.raw)
	}

	// Delegated credentials cannot manage credentials or obtain pairing codes (privilege escalation).
	manage := env.request(http.MethodGet, "/api/v1/automation-tokens", readToken, nil)
	expectStatus(t, manage, http.StatusForbidden, "token lists tokens")
	expectReason(t, manage, "interactive_session_required")
	manageCreate := env.createToken(readToken, workspaceID, "escalation", []string{"read"}, "")
	expectStatus(t, manageCreate, http.StatusForbidden, "token creates token")
	expectReason(t, manageCreate, "interactive_session_required")
	pairing := env.request(http.MethodPost, "/api/v1/auth/cli/sessions", readToken, map[string]any{
		"challenge": strings.Repeat("a", 43), "redirect_uri": "http://127.0.0.1:52873/callback",
	})
	expectStatus(t, pairing, http.StatusForbidden, "token creates pairing code")
	expectReason(t, pairing, "interactive_session_required")
	// Escalation approvals require an interactive session; delegated credentials are rejected at entry.
	decide := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/operations/"+uuid.NewString()+"/decision", readToken,
		map[string]any{"decision": "approve", "digest": strings.Repeat("a", 64)})
	expectStatus(t, decide, http.StatusForbidden, "token decides operation")
	expectReason(t, decide, "interactive_session_required")
	// PAT logout cannot pose as revocation: the server rejects it and the CLI only clears local state.
	logout := env.request(http.MethodDelete, "/api/v1/auth/session", readToken, nil)
	expectStatus(t, logout, http.StatusForbidden, "token logout")
	expectReason(t, logout, "automation_credential_requires_token_revoke")

	// Write credential: normal writes succeed; secret writes still require the secrets scope.
	writeCreated := env.createToken(ownerToken, workspaceID, "ci-write", []string{"write"}, "720h")
	expectStatus(t, writeCreated, http.StatusCreated, "create write token")
	writeToken := str(writeCreated.body, "token")
	writeOK := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/fields", writeToken,
		map[string]any{"resource_kind": "topic", "key": "size", "label": "规模", "field_type": "text"})
	expectStatus(t, writeOK, http.StatusCreated, "write with write scope")
	secretsAttempt := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/connections", writeToken,
		map[string]any{"type": "git", "name": "c", "endpoint": "https://git.example.com"})
	expectStatus(t, secretsAttempt, http.StatusForbidden, "secrets write with write scope")
	expectReason(t, secretsAttempt, "scope_required")

	// Write requests are audited: credential.use must include credential_id and credential_label,
	// and must not contain plaintext.
	credentialID := str(writeCreated.body, "id")
	var audited int
	var label string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*), coalesce(max(details->>'credential_label'), '')
		FROM audit_log WHERE action = 'credential.use' AND details->>'credential_id' = $1`,
		credentialID).Scan(&audited, &label); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if audited == 0 {
		t.Fatal("write via automation token must write a credential.use audit row")
	}
	if label != "ci-write" {
		t.Fatalf("audit credential_label = %q, want %q", label, "ci-write")
	}
	if strings.Contains(env.logs.String(), readToken) || strings.Contains(env.logs.String(), writeToken) {
		t.Fatal("request logs must not contain token plaintext")
	}

	// Revocation takes effect immediately and does not affect other credentials.
	revoked := env.request(http.MethodDelete, "/api/v1/automation-tokens/"+tokenID, ownerToken, nil)
	expectStatus(t, revoked, http.StatusNoContent, "revoke token")
	afterRevoke := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/fields", readToken, nil)
	expectStatus(t, afterRevoke, http.StatusUnauthorized, "revoked token")
	expectCode(t, afterRevoke, "session_expired", "revoked token")
	expectReason(t, afterRevoke, "token_revoked")
	if other := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/fields", writeToken, nil); other.status != http.StatusOK {
		t.Fatalf("revoking one token must not affect another: %d (%s)", other.status, other.raw)
	}
	// Revoking an already revoked token still returns 204 (idempotent).
	again := env.request(http.MethodDelete, "/api/v1/automation-tokens/"+tokenID, ownerToken, nil)
	expectStatus(t, again, http.StatusNoContent, "revoke twice")
	// Other users' credentials are invisible and cannot be revoked (uniform 404, no existence leaks).
	assertNotFound(t, env.request(http.MethodDelete, "/api/v1/automation-tokens/"+credentialID, otherToken, nil))
	// Revoked credentials remain in the list with revoked_at for audit traceability.
	after := env.request(http.MethodGet, "/api/v1/automation-tokens", ownerToken, nil)
	if !strings.Contains(string(after.raw), "revoked_at") {
		t.Fatalf("token list must keep revoked_at: %s", after.raw)
	}

	// Expiry: move expires_at into the past directly in the database instead of waiting.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE automation_tokens SET expires_at = now() - interval '1 minute' WHERE id = $1`, credentialID); err != nil {
		t.Fatalf("expire token: %v", err)
	}
	env.identity.InvalidateCredential(credentialID)
	expired := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/fields", writeToken, nil)
	expectStatus(t, expired, http.StatusUnauthorized, "expired token")
	expectReason(t, expired, "token_expired")

	// Credentials become invalid immediately after membership removal (no per-token revocation needed).
	third := env.createToken(otherToken, workspaceID, "member-token", []string{"read"}, "720h")
	expectStatus(t, third, http.StatusCreated, "create member token")
	thirdToken := str(third.body, "token")
	removed := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/members/"+otherID, ownerToken, nil)
	expectStatus(t, removed, http.StatusNoContent, "remove member")
	afterRemoval := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/fields", thirdToken, nil)
	expectStatus(t, afterRemoval, http.StatusUnauthorized, "token after membership removal")
	expectReason(t, afterRemoval, "workspace_membership_revoked")
}

// TestCredentialValidation covers parameter and authorization boundaries: scope closure, TTL range, non-member creation, and invalid IDs.
func TestCredentialValidation(t *testing.T) {
	env := newT30Env(t)
	ownerToken, _ := env.registerUser("owner2@example.dev", "a long enough password")
	outsiderToken, _ := env.registerUser("outsider@example.dev", "a long enough password")
	workspaceID := env.createWorkspace(ownerToken, "闭包空间")

	scopes := env.createToken(ownerToken, workspaceID, "closure", []string{"secrets"}, "720h")
	expectStatus(t, scopes, http.StatusCreated, "create secrets token")
	var rawScopes []any
	if err := json.Unmarshal(mustMarshal(t, scopes.body["scopes"]), &rawScopes); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(rawScopes) != "[read write secrets]" {
		t.Fatalf("scopes = %v, want [read write secrets]（secrets 隐含 write 与 read）", rawScopes)
	}
	destructive := env.createToken(ownerToken, workspaceID, "destructive", []string{"destructive"}, "1h")
	expectStatus(t, destructive, http.StatusCreated, "create destructive token")
	if fmt.Sprint(destructive.body["scopes"]) != "[read write destructive]" &&
		!strings.Contains(fmt.Sprint(destructive.body["scopes"]), "destructive") {
		t.Fatalf("destructive scopes = %v", destructive.body["scopes"])
	}

	badScope := env.createToken(ownerToken, workspaceID, "bad", []string{"admin"}, "")
	expectStatus(t, badScope, http.StatusBadRequest, "unknown scope")
	expectCode(t, badScope, "invalid_argument", "unknown scope")
	emptyScope := env.createToken(ownerToken, workspaceID, "empty", nil, "")
	expectStatus(t, emptyScope, http.StatusBadRequest, "empty scope")
	tooShort := env.createToken(ownerToken, workspaceID, "short", []string{"read"}, "30m")
	expectStatus(t, tooShort, http.StatusBadRequest, "ttl below 1h")
	tooLong := env.createToken(ownerToken, workspaceID, "long", []string{"read"}, "3000h")
	expectStatus(t, tooLong, http.StatusBadRequest, "ttl above 90d")
	badLabel := env.createToken(ownerToken, workspaceID, strings.Repeat("标", 81), []string{"read"}, "")
	expectStatus(t, badLabel, http.StatusBadRequest, "label too long")
	outsider := env.createToken(outsiderToken, workspaceID, "outsider", []string{"read"}, "")
	expectStatus(t, outsider, http.StatusForbidden, "non-member creates token")
	expectCode(t, outsider, "workspace_scope_mismatch", "non-member creates token")

	// Invalid UUIDs and missing tokens both return 404 to avoid leaking internal differences.
	assertNotFound(t, env.request(http.MethodDelete, "/api/v1/automation-tokens/not-a-uuid", ownerToken, nil))
	assertNotFound(t, env.request(http.MethodDelete, "/api/v1/automation-tokens/"+uuid.NewString(), ownerToken, nil))
}

// TestCLIPairingFlow covers the protocol: loopback validation, a 60-second one-time code,
// PKCE binding, replay and bad-challenge handling, and a normal interactive exchanged session.
func TestCLIPairingFlow(t *testing.T) {
	env := newT30Env(t)
	sessionToken, _ := env.registerUser("pair@example.dev", "a long enough password")
	workspaceID := env.createWorkspace(sessionToken, "配对空间")

	verifier := strings.Repeat("v", 64)
	challenge := pkceChallenge(verifier)
	redirect := "http://127.0.0.1:52873/callback"

	// Non-loopback redirects are rejected (open-redirect protection).
	for _, invalid := range []string{
		"https://127.0.0.1:52873/callback",
		"http://evil.example.com:52873/callback",
		"http://127.0.0.1:52873/other",
		"http://127.0.0.1:52873/callback?next=https://evil.example.com",
		"http://localhost:52873/callback",
	} {
		resp := env.request(http.MethodPost, "/api/v1/auth/cli/sessions", sessionToken, map[string]any{
			"challenge": challenge, "redirect_uri": invalid,
		})
		expectStatus(t, resp, http.StatusBadRequest, "reject redirect "+invalid)
	}

	issued := env.request(http.MethodPost, "/api/v1/auth/cli/sessions", sessionToken, map[string]any{
		"challenge": challenge, "redirect_uri": redirect,
	})
	expectStatus(t, issued, http.StatusCreated, "create pairing code")
	code := str(issued.body, "code")
	if !strings.HasPrefix(code, "ts_cli_") {
		t.Fatalf("code = %q, want ts_cli_ prefix", code)
	}
	expiresAt := str(issued.body, "expires_at")
	deadline, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		t.Fatalf("parse expires_at %q: %v", expiresAt, err)
	}
	if delta := time.Until(deadline); delta > 61*time.Second || delta < 50*time.Second {
		t.Fatalf("code ttl = %s, want ~60s", delta)
	}

	bad := env.request(http.MethodPost, "/api/v1/auth/cli/sessions/exchange", "", map[string]any{
		"code": code, "verifier": strings.Repeat("x", 64), "redirect_uri": redirect,
	})
	expectStatus(t, bad, http.StatusUnauthorized, "wrong verifier")
	expectReason(t, bad, "cli_challenge_mismatch")

	exchanged := env.request(http.MethodPost, "/api/v1/auth/cli/sessions/exchange", "", map[string]any{
		"code": code, "verifier": verifier, "redirect_uri": redirect,
	})
	expectStatus(t, exchanged, http.StatusOK, "exchange code")
	pairToken := str(exchanged.body, "token")
	if !strings.HasPrefix(pairToken, "ts_sess_") {
		t.Fatalf("paired token = %q, want ts_sess_ session token", pairToken)
	}
	// The exchanged session is a normal interactive session and can manage credentials (not a delegated credential).
	manage := env.request(http.MethodGet, "/api/v1/automation-tokens", pairToken, nil)
	expectStatus(t, manage, http.StatusOK, "paired session manages tokens")

	// Replaying the same code fails.
	replay := env.request(http.MethodPost, "/api/v1/auth/cli/sessions/exchange", "", map[string]any{
		"code": code, "verifier": verifier, "redirect_uri": redirect,
	})
	expectStatus(t, replay, http.StatusUnauthorized, "replay code")
	expectReason(t, replay, "cli_code_invalid")

	// Expired code: move expires_at into the past directly in the database.
	second := env.request(http.MethodPost, "/api/v1/auth/cli/sessions", sessionToken, map[string]any{
		"challenge": challenge, "redirect_uri": redirect,
	})
	expectStatus(t, second, http.StatusCreated, "create second code")
	secondCode := str(second.body, "code")
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE cli_login_codes SET expires_at = now() - interval '1 second' WHERE user_id IS NOT NULL`); err != nil {
		t.Fatalf("expire pairing code: %v", err)
	}
	expired := env.request(http.MethodPost, "/api/v1/auth/cli/sessions/exchange", "", map[string]any{
		"code": secondCode, "verifier": verifier, "redirect_uri": redirect,
	})
	expectStatus(t, expired, http.StatusUnauthorized, "expired code")
	expectReason(t, expired, "cli_code_expired")

	// A redirect_uri that is not an exact match (different port or path) also fails.
	third := env.request(http.MethodPost, "/api/v1/auth/cli/sessions", sessionToken, map[string]any{
		"challenge": challenge, "redirect_uri": redirect,
	})
	expectStatus(t, third, http.StatusCreated, "create third code")
	mismatch := env.request(http.MethodPost, "/api/v1/auth/cli/sessions/exchange", "", map[string]any{
		"code": str(third.body, "code"), "verifier": verifier, "redirect_uri": "http://127.0.0.1:52874/callback",
	})
	expectStatus(t, mismatch, http.StatusUnauthorized, "redirect mismatch")
	expectReason(t, mismatch, "cli_challenge_mismatch")

	// Invalid challenges are rejected at creation time.
	badChallenge := env.request(http.MethodPost, "/api/v1/auth/cli/sessions", sessionToken, map[string]any{
		"challenge": "short", "redirect_uri": redirect,
	})
	expectStatus(t, badChallenge, http.StatusBadRequest, "invalid challenge")
	_ = workspaceID
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func mustMarshal(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// expectReason asserts error details.reason (stable semantics for why a request was rejected).
func expectReason(t *testing.T, resp response, want string) {
	t.Helper()
	errBody, ok := resp.body["error"].(map[string]any)
	if !ok {
		t.Fatalf("response has no error object: %s", resp.raw)
	}
	details, _ := errBody["details"].(map[string]any)
	if got, _ := details["reason"].(string); got != want {
		t.Fatalf("error reason = %q, want %q (%s)", got, want, resp.raw)
	}
}

func assertNotFound(t *testing.T, resp response) {
	t.Helper()
	expectStatus(t, resp, http.StatusNotFound, "not found")
	expectCode(t, resp, "not_found", "not found")
}
