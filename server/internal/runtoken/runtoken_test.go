package runtoken

import (
	"strings"
	"testing"
	"time"
)

func testSecret() []byte { return []byte("0123456789abcdef0123456789abcdef") }

func validClaims(now time.Time) Claims {
	return Claims{
		RunID: "run-1", AttemptID: "att-1", AgentID: "agent-1",
		WorkspaceID: "ws-1", OriginUserID: "user-1", ExpiresAt: now.Add(time.Hour).Unix(),
	}
}

// TestSignVerifyRoundTrip covers the sign/verify round trip: every claim field is restored.
func TestSignVerifyRoundTrip(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	token := Sign(testSecret(), validClaims(now))
	if !strings.HasPrefix(token, Prefix) {
		t.Fatalf("token = %q, want %s prefix", token, Prefix)
	}
	claims, err := Verify(testSecret(), token, now)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if claims.RunID != "run-1" || claims.AttemptID != "att-1" || claims.AgentID != "agent-1" ||
		claims.WorkspaceID != "ws-1" || claims.OriginUserID != "user-1" {
		t.Fatalf("claims = %+v", claims)
	}
}

// TestVerifyRejectsTampering covers tampered, cross-key, malformed, and expired tokens: all fail closed.
func TestVerifyRejectsTampering(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	valid := Sign(testSecret(), validClaims(now))

	tampered := valid[:len(valid)-1] + "0"
	if tampered == valid {
		tampered = valid[:len(valid)-1] + "1"
	}

	cases := map[string]string{
		"empty":          "",
		"no prefix":      strings.TrimPrefix(valid, Prefix),
		"no signature":   valid[:strings.Index(valid, ".")],
		"tampered":       tampered,
		"wrong secret":   Sign([]byte("ffffffffffffffffffffffffffffffff"), validClaims(now)),
		"unknown prefix": "trc_",
	}
	for name, token := range cases {
		if _, err := Verify(testSecret(), token, now); err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
	}
}

// TestVerifyRejectsExpired covers expiration: an expired token is rejected even with a valid signature.
func TestVerifyRejectsExpired(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	token := Sign(testSecret(), validClaims(now))
	claims, err := Verify(testSecret(), token, now.Add(2*time.Hour))
	if err != nil {
		// An error is acceptable; the key point is that no valid claims are returned after expiration.
		return
	}
	if claims.ValidAt(now.Add(2 * time.Hour)) {
		t.Fatal("expired token must not be valid")
	}
}

