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

// LoginOAuth exchanges an authorization code for an external identity and creates a platform session.
// redirectURI must match the one used to obtain the code; Google rejects the exchange otherwise.
func (s *Service) LoginOAuth(ctx context.Context, provider, code, redirectURI string, meta RequestMeta) (User, Session, error) {
	client, ok := s.oauth[provider]
	if !ok {
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnsupported, map[string]any{
			"reason":       v1.DetailsReasonProviderNotConfigured,
			"operation_id": "login:" + provider,
		})
	}
	if strings.TrimSpace(code) == "" {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "code"})
	}
	identity, err := client.FetchIdentity(ctx, code, redirectURI)
	if err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "oauth_code_rejected"})
	}
	var user User
	var session Session
	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		user, err = s.upsertOAuthUser(ctx, tx, provider, identity)
		if err != nil {
			return err
		}
		session, err = s.createSession(ctx, tx, user.ID)
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			ActorKind: "user", ActorID: user.ID, Action: "auth.login",
			TargetKind: "user", TargetID: user.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"provider": provider},
		})
	})
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			return User{}, Session{}, apiErr
		}
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return user, session, nil
}

// Hold the user row through binding and session issuance. Never filter a disabled
// subject out of this lookup: it must not fall through to a different email owner.
func (s *Service) upsertOAuthUser(ctx context.Context, tx pgx.Tx, provider string, identity OAuthIdentity) (User, error) {
	var user User
	var disabledAt *time.Time
	err := tx.QueryRow(ctx, `
		SELECT u.id, u.email, u.display_name, u.locale, u.timezone, coalesce(u.avatar, ''), coalesce(u.avatar_color, ''), u.disabled_at
		FROM user_identities i JOIN users u ON u.id = i.user_id
		WHERE i.provider = $1 AND i.provider_user_id = $2 FOR SHARE`, provider, identity.Subject,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor, &disabledAt)
	if err == nil {
		if disabledAt != nil {
			return User{}, v1.NewAPIError(v1.ErrInvalidCredentials, nil)
		}
		return user, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	email := normalizeEmail(identity.VerifiedEmail)
	if validateEmail(email) != nil {
		return User{}, v1.NewAPIError(v1.ErrInvalidCredentials, map[string]any{"reason": "oauth_email_unavailable"})
	}
	user, disabled, found, err := s.userByEmail(ctx, tx, email)
	if err != nil {
		return User{}, err
	}
	if disabled {
		return User{}, v1.NewAPIError(v1.ErrInvalidCredentials, nil)
	}
	if !found {
		if !s.allowRegistration {
			return User{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "registration_disabled"})
		}
		displayName := strings.TrimSpace(identity.DisplayName)
		if displayName == "" {
			displayName = strings.Split(email, "@")[0]
		}
		if len([]rune(displayName)) > 80 {
			displayName = string([]rune(displayName)[:80])
		}
		user, err = s.insertEmailUser(ctx, tx, email, displayName, s.defaultLocale, "UTC")
		if err != nil {
			return User{}, err
		}
	}
	tag, err := tx.Exec(ctx,
		`INSERT INTO user_identities (provider, provider_user_id, user_id, email) VALUES ($1,$2,$3,$4)
		 ON CONFLICT (provider, provider_user_id) DO NOTHING`,
		provider, identity.Subject, user.ID, email)
	if err != nil {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// A concurrent binding won. Do not issue a session for the losing candidate.
	if tag.RowsAffected() != 1 {
		return User{}, v1.NewAPIError(v1.ErrInvalidCredentials, nil)
	}
	return user, nil
}
