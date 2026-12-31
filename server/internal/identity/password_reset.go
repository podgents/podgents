package identity

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// CreatePasswordReset issues a one-time reset token for an existing account.
// Throttled, missing and disabled accounts all keep the same accepted response.
func (s *Service) CreatePasswordReset(ctx context.Context, email string, meta RequestMeta) (string, User, bool, error) {
	now := s.now()
	if allowed, _ := s.resetIPLimiter.allow(meta.ClientIP, now); !allowed {
		return "", User{}, false, nil
	}
	email = normalizeEmail(email)
	if validateEmail(email) != nil {
		return "", User{}, false, nil
	}
	if allowed, _ := s.resetEmailLimiter.allow(email, now); !allowed {
		return "", User{}, false, nil
	}

	// Serialize issuance per account across replicas. Check recent requests in a
	// separate statement after locking so a concurrent issuer's commit is visible.
	var user User
	token, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		err := tx.QueryRow(ctx, `
			SELECT id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, '')
			FROM users WHERE lower(email) = $1 AND disabled_at IS NULL FOR UPDATE`, email,
		).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor)
		if err != nil {
			return "", err
		}
		token, digest, err := NewToken(resetTokenPrefix)
		if err != nil {
			return "", err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO password_resets (user_id, token_hash, expires_at)
			SELECT $1, $2, $3 FROM password_resets
			WHERE user_id = $1 AND created_at > now() - interval '1 hour'
			HAVING count(*) < 6 AND count(*) FILTER (WHERE created_at > now() - interval '1 minute') = 0`,
			user.ID, digest, now.Add(s.resetTTL))
		if err != nil || tag.RowsAffected() == 0 {
			return "", err
		}
		err = audit.Write(ctx, tx, audit.Entry{
			ActorKind: "user", ActorID: user.ID, Action: "auth.password.reset_requested",
			TargetKind: "user", TargetID: user.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		})
		return token, err
	})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && token == "") {
		return "", User{}, false, nil
	}
	if err != nil {
		return "", User{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return token, user, true, nil
}

// ResetPassword sets a new password with a one-time token and revokes all of the user's sessions.
func (s *Service) ResetPassword(ctx context.Context, token, password string, meta RequestMeta) error {
	if strings.TrimSpace(token) == "" {
		return v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "reset_token_invalid"})
	}
	if err := s.validatePassword(password); err != nil {
		return err
	}
	hash, err := hashPassword(password, s.bcryptCost)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID string
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT user_id, expires_at FROM password_resets
		WHERE token_hash = $1 AND used_at IS NULL FOR UPDATE`, TokenDigest(token),
	).Scan(&userID, &expiresAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "reset_token_invalid"})
		}
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if !s.now().Before(expiresAt.UTC()) {
		return v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "reset_token_expired"})
	}
	if _, err := tx.Exec(ctx, `UPDATE password_resets SET used_at = now() WHERE token_hash = $1`, TokenDigest(token)); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1`, userID, hash); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE sessions SET revoked_at = now(), revoked_reason = 'password_reset'
		 WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		ActorKind: "user", ActorID: userID, Action: "auth.password.reset",
		TargetKind: "user", TargetID: userID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.InvalidateUser(userID)
	return nil
}
