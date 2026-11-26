// Package runtoken issues and verifies "run credentials": each run is bound to a short-lived token
// so the executing Agent can operate the platform through the podgents CLI with the run initiator's
// personal authorization (AG-04, SEC-01).
// The credential does not distinguish commands: what it can do is decided by permission points,
// not by token tiers.
//
// Design trade-offs:
//   - Stateless HMAC, no new tables or config items: the signing key is derived from the existing
//     envelope encryption key as a purpose-separated subkey (different purposes under one key cannot be swapped).
//   - The token binds run + attempt + agent + workspace + originator + expiry: any mismatch is rejected,
//     and after the run ends the server rejects by run state (the token does not extend the run's lifetime).
//   - The token is issued only once in the claim response authenticated by machine credentials, and is
//     never written to logs, events, audit records, or run details (SEC-02).
package runtoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Prefix lets middleware recognize a run credential before parsing, without trying session parsing.
const Prefix = "trc_"

// ErrInvalid means the token's structure, signature, or validity period is invalid; the specific reason is not distinguished to avoid probing.
var ErrInvalid = errors.New("invalid run token")

// Claims are the facts carried by a run credential. All are written by the control plane at claim time and cannot be changed by the client.
type Claims struct {
	RunID        string `json:"run_id"`
	AttemptID    string `json:"attempt_id"`
	AgentID      string `json:"agent_id"`
	WorkspaceID  string `json:"workspace_id"`
	OriginUserID string `json:"origin_user_id"`
	ExpiresAt    int64  `json:"exp"`
}

// ValidAt reports whether the token is still valid at the given time.
func (c Claims) ValidAt(now time.Time) bool {
	return c.ExpiresAt > 0 && now.Unix() < c.ExpiresAt
}

// Sign builds a token. secret is the envelope encryption key; a separate signing subkey is derived internally.
func Sign(secret []byte, claims Claims) string {
	payload, err := json.Marshal(claims)
	if err != nil {
		// Claims holds only strings and integers, so marshaling cannot fail; return an empty string on failure so the caller fails closed.
		return ""
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return Prefix + body + "." + sign(secret, body)
}

// Verify checks the signature and expiry and returns the claimed facts.
func Verify(secret []byte, token string, now time.Time) (Claims, error) {
	if !strings.HasPrefix(token, Prefix) {
		return Claims{}, ErrInvalid
	}
	body, signature, ok := strings.Cut(strings.TrimPrefix(token, Prefix), ".")
	if !ok || body == "" || signature == "" {
		return Claims{}, ErrInvalid
	}
	expected := sign(secret, body)
	// Constant-time comparison to avoid timing differences from byte-wise early return.
	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return Claims{}, ErrInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return Claims{}, ErrInvalid
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return Claims{}, ErrInvalid
	}
	if claims.RunID == "" || claims.AttemptID == "" || claims.AgentID == "" ||
		claims.WorkspaceID == "" || claims.OriginUserID == "" {
		return Claims{}, ErrInvalid
	}
	if !claims.ValidAt(now) {
		return Claims{}, ErrInvalid
	}
	return claims, nil
}

// tokenDomain labels the signature and the subkey it is derived from. It is a fixed
// key-derivation label: changing it rejects every run token issued before the restart.
const tokenDomain = "podgents/run-token"

// sign signs with a domain-separated subkey: other uses of the same key do not affect this one.
func sign(secret []byte, body string) string {
	mac := hmac.New(sha256.New, deriveKey(secret))
	mac.Write([]byte(tokenDomain + "/v1:"))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func deriveKey(secret []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(tokenDomain + "/key/v1"))
	return mac.Sum(nil)
}
