package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Email sign-in codes are short-lived, single-use secrets shared out of band.
// Only a digest is stored; issuing a new code invalidates the previous one.
const (
	emailCodeTTL            = 10 * time.Minute
	emailCodeLength         = 6
	emailCodeMaxAttempts    = 5
	emailCodeResendInterval = 60 * time.Second
	emailCodeWindow         = time.Hour
	emailCodeWindowLimit    = 6
)

// EmailCode is a freshly issued sign-in code. The plaintext appears once, for delivery only.
type EmailCode struct {
	Code        string
	ExpiresIn   int
	ResendAfter int
	ShouldSend  bool
}

// IssueEmailCode creates a one-time sign-in code for the address.
//
// ShouldSend is false when no account exists and self-registration is closed: the
// caller still answers the same way, so the endpoint does not reveal account existence.
func (s *Service) IssueEmailCode(ctx context.Context, email string) (EmailCode, error) {
	email = normalizeEmail(email)
	if err := validateEmail(email); err != nil {
		return EmailCode{}, err
	}
	now := s.now()
	var recent int
	var newest time.Time
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*), coalesce(max(created_at), to_timestamp(0))
		FROM email_login_codes
		WHERE lower(email) = $1 AND created_at > $2`,
		email, now.Add(-emailCodeWindow),
	).Scan(&recent, &newest); err != nil {
		return EmailCode{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if recent >= emailCodeWindowLimit {
		return EmailCode{}, rateLimited(int(emailCodeWindow.Seconds()))
	}
	if recent > 0 {
		if wait := emailCodeResendInterval - now.Sub(newest); wait > 0 {
			return EmailCode{}, rateLimited(int(wait.Seconds()) + 1)
		}
	}

	code, err := generateEmailCode()
	if err != nil {
		return EmailCode{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	digest := sha256.Sum256([]byte(code))

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return EmailCode{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`DELETE FROM email_login_codes WHERE lower(email) = $1 AND consumed_at IS NULL`, email); err != nil {
		return EmailCode{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO email_login_codes (email, code_hash, expires_at) VALUES ($1, $2, $3)`,
		email, digest[:], now.Add(emailCodeTTL)); err != nil {
		return EmailCode{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	var accountExists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE lower(email) = $1)`, email,
	).Scan(&accountExists); err != nil {
		return EmailCode{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return EmailCode{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return EmailCode{
		Code:        code,
		ExpiresIn:   int(emailCodeTTL.Seconds()),
		ResendAfter: int(emailCodeResendInterval.Seconds()),
		ShouldSend:  accountExists || s.allowRegistration,
	}, nil
}

// LoginEmail verifies a sign-in code and creates a session.
//
// A verified address without an account starts one when self-registration is open;
// the display name falls back to the address local part, the same rule OAuth uses.
func (s *Service) LoginEmail(ctx context.Context, email, code, displayName, locale, timezone string, meta RequestMeta) (User, Session, error) {
	email = normalizeEmail(email)
	if err := validateEmail(email); err != nil {
		return User{}, Session{}, err
	}
	code = strings.TrimSpace(code)
	if !validEmailCode(code) {
		return User{}, Session{}, emailCodeError()
	}
	now := s.now()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var codeID string
	var digest []byte
	var attempts int
	err = tx.QueryRow(ctx, `
		SELECT id, code_hash, attempts
		FROM email_login_codes
		WHERE lower(email) = $1 AND consumed_at IS NULL AND expires_at > $2
		ORDER BY created_at DESC
		LIMIT 1
		FOR UPDATE`, email, now,
	).Scan(&codeID, &digest, &attempts)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, Session{}, emailCodeError()
		}
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if attempts >= emailCodeMaxAttempts {
		return User{}, Session{}, emailCodeError()
	}
	actual := sha256.Sum256([]byte(code))
	if subtle.ConstantTimeCompare(digest, actual[:]) != 1 {
		attempts++
		var consumed any
		if attempts >= emailCodeMaxAttempts {
			consumed = now
		}
		if _, err := tx.Exec(ctx,
			`UPDATE email_login_codes SET attempts = $2, consumed_at = COALESCE($3, consumed_at) WHERE id = $1`,
			codeID, attempts, consumed); err != nil {
			return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return User{}, Session{}, emailCodeError()
	}

	user, disabled, found, err := s.userByEmail(ctx, tx, email)
	if err != nil {
		return User{}, Session{}, err
	}
	if found && disabled {
		// Consume the code so a disabled account cannot be probed repeatedly.
		if _, err := tx.Exec(ctx, `UPDATE email_login_codes SET consumed_at = $2 WHERE id = $1`, codeID, now); err != nil {
			return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return User{}, Session{}, emailCodeError()
	}
	created := false
	if !found {
		if !s.allowRegistration {
			return User{}, Session{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "registration_disabled"})
		}
		displayName = strings.TrimSpace(displayName)
		if displayName == "" {
			displayName = email
			if at := strings.LastIndex(email, "@"); at > 0 {
				displayName = email[:at]
			}
		}
		if len([]rune(displayName)) > 80 {
			return User{}, Session{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "display_name"})
		}
		if err := s.validateTimezoneCandidate(timezone); err != nil {
			return User{}, Session{}, err
		}
		user, err = s.insertEmailUser(ctx, tx, email, displayName, locale, timezone)
		if err != nil {
			return User{}, Session{}, err
		}
		created = true
	}
	if _, err := tx.Exec(ctx, `UPDATE email_login_codes SET consumed_at = $2 WHERE id = $1`, codeID, now); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	session, err := s.createSession(ctx, tx, user.ID)
	if err != nil {
		return User{}, Session{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		ActorKind: "user", ActorID: user.ID, Action: "auth.login",
		TargetKind: "user", TargetID: user.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"provider": "email", "account_created": created},
	}); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return user, session, nil
}

func (s *Service) userByEmail(ctx context.Context, tx pgx.Tx, email string) (User, bool, bool, error) {
	var user User
	var disabledAt *time.Time
	err := tx.QueryRow(ctx, `
		SELECT id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, ''), disabled_at
		FROM users WHERE lower(email) = $1 FOR SHARE`, email,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor, &disabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, false, nil
	}
	if err != nil {
		return User{}, false, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return user, disabledAt != nil, true, nil
}

func (s *Service) insertEmailUser(ctx context.Context, tx pgx.Tx, email, displayName, locale, timezone string) (User, error) {
	locale = s.resolveLocale(locale)
	timezone = normalizeTimezone(timezone, "UTC")
	var user User
	err := tx.QueryRow(ctx, `
		INSERT INTO users (email, display_name, locale, timezone)
		VALUES ($1, $2, $3, $4)
		RETURNING id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, '')`,
		email, displayName, locale, timezone,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor)
	if err != nil {
		if isUniqueViolation(err) {
			return User{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "email_exists"})
		}
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return user, nil
}

// generateEmailCode returns a uniformly distributed numeric code.
func generateEmailCode() (string, error) {
	digits := make([]byte, emailCodeLength)
	for i := range digits {
		value, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		digits[i] = byte('0' + value.Int64())
	}
	return string(digits), nil
}

func validEmailCode(code string) bool {
	if len(code) != emailCodeLength {
		return false
	}
	for _, char := range code {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// emailCodeError stays indistinct across missing, expired, consumed and wrong codes.
func emailCodeError() error {
	return v1.NewAPIError(v1.ErrInvalidCredentials, map[string]any{"reason": "email_code_invalid"})
}
