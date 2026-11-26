package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := hashPassword("correct horse battery", 12)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, "correct horse battery") {
		t.Fatal("hash must not contain the plaintext password")
	}
	if !verifyPassword(hash, "correct horse battery") {
		t.Fatal("correct password must verify")
	}
	if verifyPassword(hash, "wrong password") {
		t.Fatal("wrong password must not verify")
	}
	if verifyPassword("", "anything") {
		t.Fatal("empty hash (OAuth-only account) must not authenticate by password")
	}
}

func TestTokensAreRandomPrefixedAndHashed(t *testing.T) {
	first, digest, err := NewToken(sessionTokenPrefix)
	if err != nil {
		t.Fatal(err)
	}
	second, secondDigest, err := NewToken(sessionTokenPrefix)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("tokens must be unique")
	}
	if !strings.HasPrefix(first, sessionTokenPrefix) {
		t.Fatalf("token %q missing prefix", first)
	}
	if len(digest) != 32 {
		t.Fatalf("digest length = %d, want 32 bytes (sha256)", len(digest))
	}
	if string(digest) == first {
		t.Fatal("digest must not equal the token")
	}
	if string(digest) != string(TokenDigest(first)) {
		t.Fatal("digest must be stable for the same token")
	}
	if string(digest) == string(secondDigest) {
		t.Fatal("different tokens must hash differently")
	}
	if string(TokenDigest("  "+first+"  ")) != string(digest) {
		t.Fatal("digest must normalize surrounding whitespace like the resolver does")
	}
}

func TestNormalizeAndValidateEmail(t *testing.T) {
	if got := NormalizeEmail("  Lin@Example.DEV "); got != "lin@example.dev" {
		t.Fatalf("normalize = %q", got)
	}
	for _, bad := range []string{"", "no-at-sign", "a@b", "a@b.", "@example.com", "a b@example.com"} {
		if err := ValidateEmail(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
	if err := ValidateEmail("lin@example.dev"); err != nil {
		t.Errorf("valid email rejected: %v", err)
	}
}

func TestServiceRejectsShortPasswordsAndBadLocale(t *testing.T) {
	service := &Service{passwordMinLength: 8, locales: []string{"zh-CN", "en"}, defaultLocale: "en"}
	if err := service.validatePassword("short"); err == nil {
		t.Fatal("short password must be rejected")
	}
	if err := service.validatePassword("long enough password"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	if got := service.resolveLocale("fr"); got != "en" {
		t.Fatalf("unsupported locale should fall back to the instance default, got %q", got)
	}
	if got := service.resolveLocale("zh-CN"); got != "zh-CN" {
		t.Fatalf("supported locale must be kept, got %q", got)
	}
	if service.localeAllowed("fr") {
		t.Fatal("fr must not be allowed in v1")
	}
}

func TestPasswordLoginRateLimiting(t *testing.T) {
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	limiter := newWindowLimiter(5*time.Minute, 3)

	for i := 0; i < 3; i++ {
		if limited, _ := limiter.isLimited("user@example.dev", now); limited {
			t.Fatalf("unexpected limit before threshold at attempt %d", i)
		}
		limiter.record("user@example.dev", now)
	}
	if limited, retry := limiter.isLimited("user@example.dev", now); !limited || retry <= 0 {
		t.Fatalf("expected rate limit after 3 failures, got limited=%v retry=%d", limited, retry)
	}
	limiter.reset("user@example.dev")
	if limited, _ := limiter.isLimited("user@example.dev", now); limited {
		t.Fatal("expected reset to clear failure counter")
	}

	service := &Service{
		now:            func() time.Time { return now },
		loginIPLimiter: newWindowLimiter(time.Minute, 2),
	}
	for i := 0; i < 2; i++ {
		service.loginIPLimiter.record("198.51.100.10", now)
	}
	_, _, err := service.LoginPassword(context.Background(), "user@example.dev", "wrong", RequestMeta{ClientIP: "198.51.100.10"})
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrRateLimited {
		t.Fatalf("expected rate_limited error from LoginPassword, got %v", err)
	}
}
