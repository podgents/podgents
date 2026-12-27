package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/identity"
)

func TestOAuthSubjectAndBindingGuards(t *testing.T) {
	env := newT02Env(t)
	ctx := t.Context()
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO users (email, display_name, disabled_at) VALUES
		('owner@example.dev','owner',NULL), ('other@example.dev','other',NULL), ('off@example.dev','off',now());
		INSERT INTO user_identities (provider, provider_user_id, user_id, email)
		SELECT 'google','disabled',id,email FROM users WHERE email = 'off@example.dev'`); err != nil {
		t.Fatal(err)
	}
	profiles := map[string]string{
		"unverified":       `{"sub":"new","email":"owner@example.dev","email_verified":false}`,
		"missing":          `{"sub":"new","email":"new@example.dev"}`,
		"disabled-email":   `{"sub":"new","email":"off@example.dev","email_verified":true}`,
		"disabled-subject": `{"sub":"disabled","email":"owner@example.dev","email_verified":true}`,
		"verified":         `{"sub":"bound","email":"Owner@Example.Dev","email_verified":true}`,
		"changed":          `{"sub":"bound","email":"other@example.dev","email_verified":true}`,
		"no-email":         `{"sub":"bound"}`,
		"revoked-email":    `{"sub":"bound","email":"other@example.dev","email_verified":false}`,
		"closed":           `{"sub":"new","email":"new@example.dev","email_verified":true}`,
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = fmt.Fprintf(w, `{"access_token":%q}`, r.FormValue("code"))
			return
		}
		_, _ = io.WriteString(w, profiles[r.Header.Get("Authorization")[len("Bearer "):]])
	}))
	defer provider.Close()
	cfg := config.Default()
	cfg.Auth.Google = config.OAuthProvider{ClientID: "client", ClientSecret: "secret", TokenURL: provider.URL + "/token", UserInfoURL: provider.URL + "/user"}
	cfg.Auth.AllowRegistration = false
	svc := identity.New(env.pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	login := func(code string) (identity.User, identity.Session, error) {
		return svc.LoginOAuth(ctx, "google", code, "", identity.RequestMeta{})
	}
	checkCounts := func(bindings, logins int) {
		t.Helper()
		var users, links, sessions, audits int
		if err := env.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM user_identities),
			(SELECT count(*) FROM sessions), (SELECT count(*) FROM audit_log WHERE action = 'auth.login')`).Scan(&users, &links, &sessions, &audits); err != nil {
			t.Fatal(err)
		}
		if users != 3 || links != bindings || sessions != logins || audits != logins {
			t.Fatalf("users=%d bindings=%d sessions=%d audits=%d", users, links, sessions, audits)
		}
	}
	for _, code := range []string{"unverified", "missing", "disabled-email", "disabled-subject", "closed"} {
		want := v1.ErrInvalidCredentials
		if code == "closed" {
			want = v1.ErrForbidden
		}
		user, session, err := login(code)
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != want || session.Token != "" || user.ID != "" {
			t.Fatalf("%s: expected rejection %v, got %v", code, want, err)
		}
		checkCounts(1, 0)
	}
	for i, code := range []string{"verified", "changed", "no-email", "revoked-email"} {
		user, session, err := login(code)
		if err != nil || user.Email != "owner@example.dev" || session.Token == "" {
			t.Fatalf("%s: expected original owner, got %q, %v", code, user.Email, err)
		}
		checkCounts(2, i+1)
	}
}

func TestPasswordResetConcurrentIssuers(t *testing.T) {
	env := newT02Env(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := env.pool.Exec(ctx, `INSERT INTO users (email, display_name) VALUES ('owner@example.dev','owner')`); err != nil {
		t.Fatal(err)
	}

	// Hold the first issuer after token insertion but before commit. The second
	// must wait on the account row, not insert a second token and reach the audit.
	gate, err := env.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gate.Rollback(t.Context()) }()
	if _, err := gate.Exec(ctx, `LOCK TABLE audit_log IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	type result struct {
		found, hasToken, hasUser bool
		err                      error
	}
	results := make(chan result, 2)
	for range 2 {
		svc := identity.New(env.pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
		go func() {
			token, user, found, err := svc.CreatePasswordReset(ctx, "owner@example.dev", identity.RequestMeta{})
			results <- result{found, token != "", user.ID != "", err}
		}()
	}
	for {
		var blocked int
		if err := env.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := gate.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	issued := 0
	for range 2 {
		r := <-results
		if r.err != nil || r.found != r.hasToken || r.found != r.hasUser {
			t.Fatalf("inconsistent reset result: %+v", r)
		}
		if r.found {
			issued++
		}
	}
	var tokens, audits int
	if err := env.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM password_resets),
		(SELECT count(*) FROM audit_log WHERE action = 'auth.password.reset_requested')`).Scan(&tokens, &audits); err != nil {
		t.Fatal(err)
	}
	if issued != 1 || tokens != 1 || audits != 1 {
		t.Fatalf("concurrent resets: issued=%d tokens=%d audits=%d", issued, tokens, audits)
	}
}

func TestPasswordResetProxyLimitsAndCooldown(t *testing.T) {
	env := newT02Env(t)
	ctx := t.Context()
	if _, err := env.pool.Exec(ctx, `INSERT INTO users (email, display_name) VALUES ('owner@example.dev','owner')`); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.HTTP.TrustedProxyCIDRs = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	s := httpapi.New(cfg, env.store, events.NewHub(), auth.Chain{env.identity}, nil)
	s.Identity, s.Mailer = env.identity, env.mail
	env.server = httptest.NewServer(s.Routes())
	defer env.server.Close()
	request := func(email, ip string) {
		t.Helper()
		result := env.requestWithHeaders(http.MethodPost, "/api/v1/auth/password/forgot", "", map[string]any{"email": email}, map[string]string{"X-Forwarded-For": ip})
		expectStatus(t, result, http.StatusAccepted, "request reset")
		if len(result.body) != 1 || result.body["accepted"] != true {
			t.Fatalf("unexpected response: %s", result.raw)
		}
	}
	for i := range 10 {
		request(fmt.Sprintf("missing%d@example.dev", i), "192.0.2.1")
	}
	request("owner@example.dev", "192.0.2.1")
	if _, ok := env.mail.last(); ok {
		t.Fatal("IP limit must suppress delivery")
	}
	request("owner@example.dev", "192.0.2.2")
	request(" Owner@Example.Dev ", "192.0.2.3")
	env.mail.mu.Lock()
	deliveries := len(env.mail.sent)
	env.mail.mu.Unlock()
	if deliveries != 1 {
		t.Fatalf("expected one delivery across IPs, got %d", deliveries)
	}
	// Fresh services have empty process-local budgets but share the same database.
	issue := func(want bool) {
		t.Helper()
		svc := identity.New(env.pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
		token, user, found, err := svc.CreatePasswordReset(ctx, "owner@example.dev", identity.RequestMeta{})
		if err != nil || found != want || (token != "") != want || (user.ID != "") != want {
			t.Fatalf("reset: found=%v, want %v, err=%v", found, want, err)
		}
	}
	issue(false)
	for i := range 6 {
		if _, err := env.pool.Exec(ctx, `UPDATE password_resets SET created_at = created_at - interval '2 minutes'`); err != nil {
			t.Fatal(err)
		}
		issue(i < 5)
	}
	var tokens, audits int
	if err := env.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM password_resets),
		(SELECT count(*) FROM audit_log WHERE action = 'auth.password.reset_requested')`).Scan(&tokens, &audits); err != nil {
		t.Fatal(err)
	}
	if tokens != 6 || audits != 6 {
		t.Fatalf("unexpected reset side effects: tokens=%d audits=%d", tokens, audits)
	}
}
