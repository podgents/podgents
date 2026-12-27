package identity

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/podgents/podgents/server/internal/config"
)

func TestOAuthVerifiedEmail(t *testing.T) {
	const email = "owner@example.dev"
	const github = `{"id":101,"email":"public@example.dev","email_verified":true}`
	for _, tc := range []struct {
		name, kind, profile, emails, subject, verified string
	}{
		{"Google verified", "google", `{"sub":"sub1","email":"owner@example.dev","email_verified":true}`, "", "sub1", email},
		{"Google false", "google", `{"sub":"sub1","email":"owner@example.dev","email_verified":false}`, "", "sub1", ""},
		{"Google missing", "google", `{"sub":"sub1","email":"owner@example.dev"}`, "", "sub1", ""},
		{"Google wrong type", "google", `{"sub":"sub1","email":"owner@example.dev","email_verified":"true"}`, "", "sub1", ""},
		{"Google missing subject", "google", `{"id":101,"email":"owner@example.dev","email_verified":true}`, "", "", ""},
		{"GitHub public email ignored", "github", github, `[{"email":"owner@example.dev","verified":true,"primary":true}]`, "101", email},
		{"GitHub private", "github", `{"id":101,"email":null}`, `[{"email":"owner@example.dev","verified":true,"primary":true}]`, "101", email},
		{"GitHub unverified", "github", github, `[{"email":"public@example.dev","primary":true,"verified":false}]`, "101", ""},
		{"GitHub secondary only", "github", github, `[{"email":"owner@example.dev","primary":false,"verified":true}]`, "101", ""},
		{"GitHub no scope", "github", github, "", "101", ""},
		{"GitHub malformed list", "github", github, "bad", "101", ""},
		{"GitHub invalid ID", "github", `{"id":0,"sub":"a"}`, "", "", ""},
		{"GitLab confirmed", "gitlab", `{"id":123,"email":"owner@example.dev","confirmed_at":"2026-01-01T10:11:12.345Z"}`, "", "123", email},
		{"GitLab OpenID", "gitlab", `{"sub":"123","email":"owner@example.dev","email_verified":true}`, "", "123", email},
		{"GitLab missing", "gitlab", `{"id":123,"email":"owner@example.dev"}`, "", "123", ""},
		{"GitLab null", "gitlab", `{"id":123,"email":"owner@example.dev","confirmed_at":null}`, "", "123", ""},
		{"GitLab invalid time", "gitlab", `{"id":123,"email":"owner@example.dev","confirmed_at":"yes"}`, "", "123", ""},
		{"GitLab explicit denial", "gitlab", `{"id":123,"email":"owner@example.dev","email_verified":false,"confirmed_at":"2026-01-01T10:11:12Z"}`, "", "123", ""},
		{"unknown provider", "unknown", `{"sub":"sub1","email":"owner@example.dev","email_verified":true}`, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					_, _ = io.WriteString(w, `{"access_token":"test"}`)
					return
				}
				if r.Header.Get("Authorization") != "Bearer test" {
					t.Error("missing token")
				}
				switch r.URL.Path {
				case "/user":
					_, _ = io.WriteString(w, tc.profile)
				case "/user/emails":
					if tc.emails == "" {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					_, _ = io.WriteString(w, tc.emails)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer server.Close()
			client := NewOAuthClient(tc.kind, config.OAuthProvider{
				ClientID: "client", ClientSecret: "secret", TokenURL: server.URL + "/token", UserInfoURL: server.URL + "/user",
			}, server.Client())
			got, err := client.FetchIdentity(t.Context(), "code", "")
			if (err != nil) != (tc.subject == "") || got.Subject != tc.subject || got.VerifiedEmail != tc.verified {
				t.Fatalf("identity = %+v, error = %v; want subject %q, verified email %q", got, err, tc.subject, tc.verified)
			}
		})
	}
}
