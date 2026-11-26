package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// tokenBytes is the entropy for session/reset/invitation tokens. 32 bytes resists guessing.
const tokenBytes = 32

// Token prefixes give log redaction and manual recognition a consistent rule; the value itself is still random.
const (
	sessionTokenPrefix = "ts_sess_"
	resetTokenPrefix   = "ts_reset_"
	// InvitationTokenPrefix marks space invitation tokens, distinct from login sessions for log redaction.
	InvitationTokenPrefix = "ts_inv_"
)

// ErrPasswordTooShort is mapped by callers to invalid_argument without exposing internals.
var ErrPasswordTooShort = errors.New("password too short")

// hashPassword uses bcrypt (cost 12); the hash is stored only in the database, never in logs or responses.
func hashPassword(password string, cost int) (string, error) {
	if cost <= 0 {
		cost = 12
	}
	digest, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		return "", err
	}
	return string(digest), nil
}

// verifyPassword runs a comparison even for missing accounts to avoid timing-based account enumeration.
func verifyPassword(hash, password string) bool {
	if hash == "" {
		// Fixed invalid hash keeps timing close to a real comparison.
		_ = bcrypt.CompareHashAndPassword([]byte("$2a$12$C6UzMDM.H6dfI/f/IKcEeO7Z0G1r8xJ0KQ0FhQ4p6h2r5f6K3sV1W"), []byte(password))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// NewToken generates a prefixed random token and returns the plaintext and its sha256 digest.
// Callers choose the prefix (session/reset/invitation); plaintext appears only once in the creation response.
// Plaintext appears only once in the creation response; the database stores only the digest.
func NewToken(prefix string) (string, []byte, error) {
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, fmt.Errorf("generate token: %w", err)
	}
	token := prefix + base64.RawURLEncoding.EncodeToString(buf)
	return token, TokenDigest(token), nil
}

// TokenDigest returns the sha256 digest of a token; the database stores only the digest.
func TokenDigest(token string) []byte {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return sum[:]
}

// normalizeEmail lowercases and trims for storage and comparison; display uses the original value, but normalization prevents duplicate accounts.
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
