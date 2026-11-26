package identity

import (
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestNormalizeScopesClosure pins scope closure and ordering: secrets/destructive imply write,
// write implies read; unknown scopes and empty sets are rejected as invalid_argument.
func TestNormalizeScopesClosure(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"read", []string{"read"}, "read"},
		{"write", []string{"write"}, "read,write"},
		{"secrets", []string{"secrets"}, "read,write,secrets"},
		{"destructive", []string{"destructive"}, "read,write,destructive"},
		{"unordered", []string{"secretS", "read", "write"}, "read,write,secrets"},
		{"comma list", []string{"read,write"}, "read,write"},
	}
	for _, testCase := range cases {
		got, err := NormalizeScopes(testCase.in)
		if err != nil {
			t.Fatalf("%s: unexpected error %v", testCase.name, err)
		}
		if strings.Join(got, ",") != testCase.want {
			t.Errorf("%s: scopes = %v, want %s", testCase.name, got, testCase.want)
		}
	}
	for _, invalid := range [][]string{nil, {}, {"admin"}, {"read", "superuser"}} {
		if _, err := NormalizeScopes(invalid); err == nil {
			t.Errorf("scopes %v must be rejected", invalid)
		} else {
			var apiErr v1.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
				t.Errorf("scopes %v: error = %v, want invalid_argument", invalid, err)
			}
		}
	}
}

// TestAutomationTTLBounds pins the 1h–90d TTL limits and default.
func TestAutomationTTLBounds(t *testing.T) {
	if ttl, err := validateAutomationTTL(0); err != nil || ttl != defaultAutomationTTL {
		t.Fatalf("default ttl = %s, err = %v", ttl, err)
	}
	for _, allowed := range []int{1, 24, 2160} {
		if _, err := validateAutomationTTL(hours(allowed)); err != nil {
			t.Errorf("%dh must be allowed: %v", allowed, err)
		}
	}
	for _, rejected := range []time.Duration{-time.Hour, 30 * time.Minute, hours(2161)} {
		if _, err := validateAutomationTTL(rejected); err == nil {
			t.Errorf("%s must be rejected", rejected)
		}
	}
}

// TestLoopbackRedirectValidation pins pairing callback rules: only http + 127.0.0.1/[::1] + /callback.
func TestLoopbackRedirectValidation(t *testing.T) {
	valid := []string{
		"http://127.0.0.1:52873/callback",
		"http://127.0.0.1:1/callback",
		"http://[::1]:52873/callback",
	}
	for _, uri := range valid {
		if err := ValidateLoopbackRedirect(uri); err != nil {
			t.Errorf("%s must be accepted: %v", uri, err)
		}
	}
	invalid := []string{
		"",
		"https://127.0.0.1:52873/callback",
		"http://localhost:52873/callback",
		"http://127.0.0.1/callback",
		"http://127.0.0.1:52873/callback/extra",
		"http://127.0.0.1:52873/callback?x=1",
		"http://127.0.0.1:52873/callback#f",
		"http://user@127.0.0.1:52873/callback",
		"http://192.168.1.2:52873/callback",
		"http://evil.example.com:52873/callback",
	}
	for _, uri := range invalid {
		if err := ValidateLoopbackRedirect(uri); err == nil {
			t.Errorf("%s must be rejected", uri)
		}
	}
}

// TestPKCEChallengeValidation pins the S256 challenge shape (base64url 32 bytes = 43 chars).
func TestPKCEChallengeValidation(t *testing.T) {
	if err := validatePKCEChallenge(strings.Repeat("a", 43)); err != nil {
		t.Fatalf("43-char challenge must be accepted: %v", err)
	}
	for _, bad := range []string{"", strings.Repeat("a", 42), strings.Repeat("a", 44), strings.Repeat("a", 42) + "+", strings.Repeat("a", 42) + "="} {
		if err := validatePKCEChallenge(bad); err == nil {
			t.Errorf("challenge %q must be rejected", bad)
		}
	}
}

// TestTokenHintMasksPlaintext verifies list hints do not contain the full token.
func TestTokenHintMasksPlaintext(t *testing.T) {
	token := automationTokenPrefix + strings.Repeat("Z", 43)
	hint := tokenHint(token)
	if strings.Contains(hint, token) || len(hint) >= len(token) {
		t.Fatalf("hint %q must not contain the whole token", hint)
	}
	if !strings.HasPrefix(hint, automationTokenPrefix) {
		t.Fatalf("hint %q must keep the recognizable prefix", hint)
	}
}

func hours(n int) time.Duration { return time.Duration(n) * time.Hour }

