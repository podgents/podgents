package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/identity"
)

// TestEmailCodeSignIn covers code delivery, rejection, account creation on first use
// and the reuse of the account on the following sign-in.
func TestEmailCodeSignIn(t *testing.T) {
	env := newT02Env(t)

	issued := env.request(http.MethodPost, "/api/v1/auth/email/code", "", map[string]any{"email": "New@Example.dev"})
	expectStatus(t, issued, http.StatusAccepted, "request email code")
	if issued.body["expires_in_seconds"] != float64(600) {
		t.Fatalf("expires_in_seconds = %v", issued.body["expires_in_seconds"])
	}
	mail, ok := env.mail.last()
	if !ok {
		t.Fatal("sign-in code must be delivered through the configured transport")
	}
	code := emailCodeFromMail(t, mail.Body)

	resend := env.request(http.MethodPost, "/api/v1/auth/email/code", "", map[string]any{"email": "new@example.dev"})
	expectCode(t, resend, "rate_limited", "resend within the cooldown")

	wrong := env.request(http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"provider": "email", "email": "new@example.dev", "code": "000000",
	})
	expectStatus(t, wrong, http.StatusUnauthorized, "wrong code")
	expectCode(t, wrong, "invalid_credentials", "wrong code")

	first := env.request(http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"provider": "email", "email": "new@example.dev", "code": code, "locale": "zh-CN", "timezone": "Asia/Shanghai",
	})
	expectStatus(t, first, http.StatusOK, "code sign-in")
	token := str(first.body, "token")
	user := first.body["user"].(map[string]any)
	if str(user, "email") != "new@example.dev" {
		t.Fatalf("email must be normalized, got %q", str(user, "email"))
	}
	if str(user, "locale") != "zh-CN" || str(user, "timezone") != "Asia/Shanghai" {
		t.Fatalf("first sign-in must keep the provided preferences: %s", first.raw)
	}
	userID := str(user, "id")

	session := env.request(http.MethodGet, "/api/v1/auth/session", token, nil)
	expectStatus(t, session, http.StatusOK, "session from email code")

	// A second code proves the existing account is reused rather than duplicated.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE email_login_codes SET created_at = created_at - interval '2 minutes' WHERE lower(email) = $1`,
		"new@example.dev"); err != nil {
		t.Fatal(err)
	}
	env.request(http.MethodPost, "/api/v1/auth/email/code", "", map[string]any{"email": "new@example.dev"})
	secondMail, _ := env.mail.last()
	secondCode := emailCodeFromMail(t, secondMail.Body)
	second := env.request(http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"provider": "email", "email": "new@example.dev", "code": secondCode, "display_name": "Renamed",
	})
	expectStatus(t, second, http.StatusOK, "second code sign-in")
	secondUser := second.body["user"].(map[string]any)
	if str(secondUser, "id") != userID {
		t.Fatal("second code sign-in must reuse the account")
	}
	if str(secondUser, "display_name") == "Renamed" {
		t.Fatal("an existing account keeps its display name")
	}
}

// TestEmailCodeUnknownAddressDoesNotReveal covers the enumeration boundary: requesting a code
// for an address without an account answers the same and sends nothing when registration is closed.
func TestEmailCodeUnknownAddressDoesNotReveal(t *testing.T) {
	env := newT02Env(t)
	closed := identity.New(env.pool, config.Auth{
		Providers: []string{"email"}, SessionTTL: time.Hour, PasswordMinLength: 8,
		AllowRegistration: false, ResetTTL: time.Hour,
	}, []string{"zh-CN", "en"}, "en")
	issued, err := closed.IssueEmailCode(context.Background(), "missing@example.dev")
	if err != nil {
		t.Fatal(err)
	}
	if issued.ShouldSend {
		t.Fatal("an unknown address must not receive a code when registration is closed")
	}
	if _, _, err := closed.LoginEmail(context.Background(), "missing@example.dev", issued.Code, "", "", "UTC", identity.RequestMeta{}); err == nil {
		t.Fatal("an unknown address must not create an account when registration is closed")
	}
}

// TestGoogleOAuthLogin verifies the OpenID subject and email mapping used by Google.
func TestGoogleOAuthLogin(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			if r.FormValue("code") != "good-code" || r.FormValue("redirect_uri") != "https://podgents.test/login/oauth/google" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"google_token","token_type":"Bearer"}`))
		case "/user":
			if r.Header.Get("Authorization") != "Bearer google_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"sub":"google-sub-1","email":"gl@example.dev","email_verified":true,"name":"G 用户"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer provider.Close()

	env := newT02Env(t)
	oauth := config.OAuthProvider{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		TokenURL:     provider.URL + "/token",
		UserInfoURL:  provider.URL + "/user",
	}
	env.identity = identity.New(env.pool, config.Auth{
		Providers: []string{"password", "google"}, SessionTTL: time.Hour,
		PasswordMinLength: 8, AllowRegistration: true, ResetTTL: time.Hour,
		Google: oauth,
	}, []string{"zh-CN", "en"}, "en")
	env.identity.SetOAuthHTTPClient("google", provider.Client())

	cfg := httpapiConfig()
	cfg.Auth.Providers = []string{"password", "google"}
	server := httpapi.New(cfg, env.store, events.NewHub(), auth.Chain{env.identity}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	server.Identity = env.identity
	server.Team = env.teamService()
	server.Mailer = env.mail
	httpServer := httptest.NewServer(server.Routes())
	defer httpServer.Close()

	login := func(code string) response {
		payload, _ := json.Marshal(map[string]any{"provider": "google", "code": code})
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

	first := login("good-code")
	expectStatus(t, first, http.StatusOK, "google login")
	user := first.body["user"].(map[string]any)
	if str(user, "email") != "gl@example.dev" || str(user, "display_name") != "G 用户" {
		t.Fatalf("google identity not mapped: %s", first.raw)
	}
	firstID := str(user, "id")
	second := login("good-code")
	expectStatus(t, second, http.StatusOK, "google login again")
	if str(second.body["user"].(map[string]any), "id") != firstID {
		t.Fatal("repeated Google login must reuse the linked account")
	}
	expectCode(t, login("bad-code"), "unauthorized", "rejected google code")

	providersResp, err := http.Get(httpServer.URL + "/api/v1/auth/login/providers")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = providersResp.Body.Close() }()
	providersRaw, _ := io.ReadAll(providersResp.Body)
	var providers map[string]any
	if err := json.Unmarshal(providersRaw, &providers); err != nil {
		t.Fatal(err)
	}
	if !containsProvider(providers, "google") {
		t.Fatalf("configured google provider must be advertised: %s", providersRaw)
	}
}

func emailCodeFromMail(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`验证码：([0-9]{6})`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("mail body lacks a sign-in code: %q", body)
	}
	return match[1]
}

func containsProvider(body map[string]any, want string) bool {
	list, _ := body["providers"].([]any)
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
