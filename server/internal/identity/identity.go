// Package identity implements accounts, login, sessions, and personal preferences.
//
// Security constraints:
//   - Session tokens appear only once in the creation response; the database stores only their sha256; revocation takes effect on subsequent requests immediately.
//   - Only bcrypt hashes of passwords are stored; a wrong password and a missing account return the same error to prevent enumeration.
//   - Language and timezone are personal preferences affecting only the user; storage and requests use UTC.
package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/config"
)

// RequestMeta carries request identifiers for auditing and client rate-limit scoping.
type RequestMeta struct {
	RequestID string
	TraceID   string
	ClientIP  string
}

// User is the externally visible account info (excluding the password digest and internal state).
type User struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Locale      string    `json:"locale"`
	Timezone    string    `json:"timezone"`
	Avatar      string    `json:"avatar"`
	AvatarColor string    `json:"avatar_color"`
	CreatedAt   time.Time `json:"-"`
}

// Session is the result of creating a session; Token appears only once in the creation response.
type Session struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// ProfilePatch is a partial update of personal preferences; nil means unchanged.
type ProfilePatch struct {
	DisplayName *string
	Locale      *string
	Timezone    *string
	Avatar      *string
}

// Service is the single entry point for identity and sessions.
type Service struct {
	pool              *pgxpool.Pool
	now               func() time.Time
	sessionTTL        time.Duration
	resetTTL          time.Duration
	passwordMinLength int
	// In-process rate limiting for CLI browser pairing and password login; see the boundary notes in ratelimit.go.
	cliCodeLimiter     *windowLimiter
	cliExchangeLimiter *windowLimiter
	loginEmailLimiter  *windowLimiter
	loginIPLimiter     *windowLimiter
	bcryptCost         int
	allowRegistration  bool
	locales            []string
	defaultLocale      string
	oauth              map[string]*OAuthClient
	authCache          *authCache
	// Optional loaders for unit tests and benchmarks without a database pool.
	sessionLoader    func(ctx context.Context, digest []byte, now time.Time) (auth.Principal, time.Time, error)
	automationLoader func(ctx context.Context, digest []byte, now time.Time) (auth.Principal, time.Time, error)
}

// New constructs the identity service. OAuth clients are enabled per instance config; providers without client_id/client_secret are not advertised.
func New(pool *pgxpool.Pool, cfg config.Auth, locales []string, defaultLocale string) *Service {
	service := &Service{
		pool:               pool,
		now:                func() time.Time { return time.Now().UTC() },
		sessionTTL:         cfg.SessionTTL,
		resetTTL:           cfg.ResetTTL,
		passwordMinLength:  cfg.PasswordMinLength,
		cliCodeLimiter:     newWindowLimiter(time.Minute, 10),
		cliExchangeLimiter: newWindowLimiter(time.Minute, 20),
		loginEmailLimiter:  newWindowLimiter(5*time.Minute, 10),
		loginIPLimiter:     newWindowLimiter(time.Minute, 60),
		bcryptCost:         12,
		allowRegistration:  cfg.AllowRegistration,
		locales:            locales,
		defaultLocale:      defaultLocale,
		oauth:              map[string]*OAuthClient{},
		authCache:          newAuthCache(defaultAuthCacheTTL, defaultAuthCacheMaxEntries),
	}
	if client := NewOAuthClient("github", cfg.GitHub, defaultOAuthHTTPClient()); client != nil {
		service.oauth["github"] = client
	}
	if client := NewOAuthClient("gitlab", cfg.GitLab, defaultOAuthHTTPClient()); client != nil {
		service.oauth["gitlab"] = client
	}
	if client := NewOAuthClient("google", cfg.Google, defaultOAuthHTTPClient()); client != nil {
		service.oauth["google"] = client
	}
	return service
}

// SetOAuthHTTPClient lets tests inject a controllable OAuth endpoint client.
func (s *Service) SetOAuthHTTPClient(provider string, client *http.Client) {
	if existing, ok := s.oauth[provider]; ok {
		existing.HTTP = client
	}
}

// SetAuthCacheTTL configures the in-process token resolution cache TTL; values <= 0 disable caching.
func (s *Service) SetAuthCacheTTL(ttl time.Duration) {
	if s.authCache == nil {
		s.authCache = newAuthCache(ttl, defaultAuthCacheMaxEntries)
		return
	}
	s.authCache.setTTL(ttl)
}

// InvalidateToken evicts a cached session or automation token by its SHA-256 digest.
func (s *Service) InvalidateToken(digest []byte) {
	if s.authCache == nil || len(digest) != 32 {
		return
	}
	var key [32]byte
	copy(key[:], digest)
	s.authCache.invalidateDigest(key)
}

// InvalidateUser evicts all cached sessions and automation tokens belonging to userID.
func (s *Service) InvalidateUser(userID string) {
	if s.authCache != nil {
		s.authCache.invalidateUser(userID)
	}
}

// InvalidateWorkspace evicts all cached principals that hold a membership in workspaceID.
func (s *Service) InvalidateWorkspace(workspaceID string) {
	if s.authCache != nil {
		s.authCache.invalidateWorkspace(workspaceID)
	}
}

// InvalidateCredential evicts a cached automation token by its credential row ID.
func (s *Service) InvalidateCredential(credentialID string) {
	if s.authCache != nil {
		s.authCache.invalidateCredential(credentialID)
	}
}

// InvalidateAll clears the entire in-process auth cache.
func (s *Service) InvalidateAll() {
	if s.authCache != nil {
		s.authCache.invalidateAll()
	}
}

// AllowRegistration reports whether the instance allows self-registration.
func (s *Service) AllowRegistration() bool { return s.allowRegistration }

// ProviderEnabled reports whether the login method is actually available on this instance (OAuth requires client credentials).
func (s *Service) ProviderEnabled(provider string) bool {
	if provider == "password" {
		return true
	}
	_, ok := s.oauth[provider]
	return ok
}

// Locales returns the instance's available locales.
func (s *Service) Locales() []string { return append([]string(nil), s.locales...) }

// Register creates an account and its first session. A duplicate email returns conflict and never takes over the existing account.
func (s *Service) Register(ctx context.Context, email, password, displayName, locale, timezone string, meta RequestMeta) (User, Session, error) {
	if !s.allowRegistration {
		return User{}, Session{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "registration_disabled"})
	}
	email = normalizeEmail(email)
	if err := validateEmail(email); err != nil {
		return User{}, Session{}, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || len([]rune(displayName)) > 80 {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "display_name"})
	}
	if err := s.validatePassword(password); err != nil {
		return User{}, Session{}, err
	}
	locale = s.resolveLocale(locale)
	if err := s.validateTimezoneCandidate(timezone); err != nil {
		return User{}, Session{}, err
	}
	timezone = normalizeTimezone(timezone, "UTC")

	hash, err := hashPassword(password, s.bcryptCost)
	if err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var user User
	err = tx.QueryRow(ctx, `
		INSERT INTO users (email, display_name, locale, timezone, password_hash)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, ''), created_at`,
		email, displayName, locale, timezone, hash,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor, &user.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return User{}, Session{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "email_exists"})
		}
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	session, err := s.createSession(ctx, tx, user.ID)
	if err != nil {
		return User{}, Session{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		ActorKind: "user", ActorID: user.ID, Action: "auth.register",
		TargetKind: "user", TargetID: user.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return user, session, nil
}

// LoginPassword creates a session with email and password. Failures do not distinguish "account missing" from "wrong password".
func (s *Service) LoginPassword(ctx context.Context, email, password string, meta RequestMeta) (User, Session, error) {
	email = normalizeEmail(email)
	now := s.now()
	if limited, retryAfter := s.loginIPLimiter.isLimited(meta.ClientIP, now); limited {
		return User{}, Session{}, rateLimited(retryAfter)
	}
	if limited, retryAfter := s.loginEmailLimiter.isLimited(email, now); limited {
		return User{}, Session{}, rateLimited(retryAfter)
	}
	var user User
	var passwordHash string
	var disabledAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, ''),
		       coalesce(password_hash, ''), disabled_at
		FROM users WHERE lower(email) = $1`, email,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor, &passwordHash, &disabledAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if err != nil || disabledAt != nil {
		verifyPassword("", password)
		s.loginEmailLimiter.record(email, now)
		s.loginIPLimiter.record(meta.ClientIP, now)
		return User{}, Session{}, v1.NewAPIError(v1.ErrInvalidCredentials, nil)
	}
	if passwordHash == "" {
		// The account logs in via OAuth only; hint at the right method without leaking account details.
		s.loginEmailLimiter.record(email, now)
		s.loginIPLimiter.record(meta.ClientIP, now)
		return User{}, Session{}, v1.NewAPIError(v1.ErrInvalidCredentials, nil)
	}
	if !verifyPassword(passwordHash, password) {
		s.loginEmailLimiter.record(email, now)
		s.loginIPLimiter.record(meta.ClientIP, now)
		return User{}, Session{}, v1.NewAPIError(v1.ErrInvalidCredentials, nil)
	}
	s.loginEmailLimiter.reset(email)
	session, err := s.createSession(ctx, s.pool, user.ID)
	if err != nil {
		return User{}, Session{}, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		ActorKind: "user", ActorID: user.ID, Action: "auth.login",
		TargetKind: "user", TargetID: user.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"provider": "password"},
	})
	return user, session, nil
}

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
	user, err := s.upsertOAuthUser(ctx, provider, identity)
	if err != nil {
		return User{}, Session{}, err
	}
	session, err := s.createSession(ctx, s.pool, user.ID)
	if err != nil {
		return User{}, Session{}, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		ActorKind: "user", ActorID: user.ID, Action: "auth.login",
		TargetKind: "user", TargetID: user.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"provider": provider},
	})
	return user, session, nil
}

func (s *Service) upsertOAuthUser(ctx context.Context, provider string, identity OAuthIdentity) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var user User
	err = tx.QueryRow(ctx, `
		SELECT u.id, u.email, u.display_name, u.locale, u.timezone, coalesce(u.avatar, ''), coalesce(u.avatar_color, '')
		FROM user_identities i JOIN users u ON u.id = i.user_id
		WHERE i.provider = $1 AND i.provider_user_id = $2`, provider, identity.Subject,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor)
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return User{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return user, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	email := normalizeEmail(identity.Email)
	if validateEmail(email) != nil {
		return User{}, v1.NewAPIError(v1.ErrInvalidCredentials, map[string]any{"reason": "oauth_email_unavailable"})
	}
	err = tx.QueryRow(ctx, `
		SELECT id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, '')
		FROM users WHERE lower(email) = $1`, email,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor)
	if errors.Is(err, pgx.ErrNoRows) {
		displayName := strings.TrimSpace(identity.DisplayName)
		if displayName == "" {
			displayName = strings.Split(email, "@")[0]
		}
		if len([]rune(displayName)) > 80 {
			displayName = string([]rune(displayName)[:80])
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO users (email, display_name, locale, timezone)
			VALUES ($1, $2, $3, 'UTC')
			RETURNING id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, '')`,
			email, displayName, s.defaultLocale,
		).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor)
	}
	if err != nil {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO user_identities (provider, provider_user_id, user_id, email) VALUES ($1,$2,$3,$4)
		 ON CONFLICT (provider, provider_user_id) DO NOTHING`,
		provider, identity.Subject, user.ID, email); err != nil {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return user, nil
}

// Resolve resolves a Bearer token to a principal using a short-TTL cache backed by synchronous write-path invalidation.
// Credential type is dispatched by prefix: ts_pat_ uses delegation tokens, everything else is treated as a web session.
func (s *Service) Resolve(ctx context.Context, token string) (auth.Principal, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	if IsAutomationToken(token) {
		return s.ResolveAutomationToken(ctx, token)
	}
	digest := tokenDigestArray(token)
	now := s.now()
	var cacheGen uint64
	if s.authCache != nil {
		var principal auth.Principal
		var ok bool
		if principal, cacheGen, ok = s.authCache.get(digest, now); ok {
			return principal, nil
		}
	}
	loader := s.loadSession
	if s.sessionLoader != nil {
		loader = s.sessionLoader
	}
	principal, expiresAt, err := loader(ctx, digest[:], now)
	if err != nil {
		return auth.Principal{}, err
	}
	if s.authCache != nil {
		s.authCache.set(digest, principal, expiresAt.UTC(), now, cacheGen)
	}
	return principal, nil
}

func (s *Service) loadSession(ctx context.Context, digest []byte, now time.Time) (auth.Principal, time.Time, error) {
	var principal auth.Principal
	var sessionID string
	var expiresAt time.Time
	var revokedAt *time.Time
	var disabledAt *time.Time
	var email, locale, timezone string
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.expires_at, s.revoked_at,
		       u.id, u.email, u.display_name, u.locale, u.timezone, u.disabled_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1`, digest,
	).Scan(&sessionID, &expiresAt, &revokedAt,
		&principal.UserID, &email, &principal.DisplayName, &locale, &timezone, &disabledAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.Principal{}, time.Time{}, auth.ErrUnauthenticated
		}
		return auth.Principal{}, time.Time{}, err
	}
	if revokedAt != nil || disabledAt != nil {
		return auth.Principal{}, time.Time{}, auth.ErrSessionExpired
	}
	if !now.Before(expiresAt.UTC()) {
		return auth.Principal{}, time.Time{}, auth.ErrSessionExpired
	}
	memberships, err := s.Memberships(ctx, principal.UserID)
	if err != nil {
		return auth.Principal{}, time.Time{}, err
	}
	principal.Memberships = memberships
	_, _ = s.pool.Exec(ctx,
		`UPDATE sessions SET last_seen_at = now() WHERE id = $1 AND last_seen_at < now() - interval '5 minutes'`, sessionID)
	return principal, expiresAt.UTC(), nil
}

// Memberships returns the user's role, effective permissions and app grants in all active workspaces.
func (s *Service) Memberships(ctx context.Context, userID string) ([]auth.Membership, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.workspace_id, m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''),
		       m.app_ids, coalesce(r.permission_points, '{}')
		FROM workspace_members m
		JOIN workspaces w ON w.id = m.workspace_id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.user_id = $1 AND m.removed_at IS NULL AND w.deleted_at IS NULL
		ORDER BY m.joined_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.Membership, 0)
	for rows.Next() {
		var membership auth.Membership
		var role string
		var points []string
		if err := rows.Scan(&membership.WorkspaceID, &role, &membership.RoleID,
			&membership.RoleName, &membership.AppIDs, &points); err != nil {
			return nil, err
		}
		membership.Role = v1.UserRole(role)
		membership.Permissions = effectivePermissions(membership.Role, membership.RoleID, points)
		out = append(out, membership)
	}
	return out, rows.Err()
}

// effectivePermissions uses the built-in preset unless a custom role is assigned.
func effectivePermissions(role v1.UserRole, roleID string, custom []string) []v1.PermissionPoint {
	if roleID == "" {
		return v1.PresetPermissionPoints(role)
	}
	out := make([]v1.PermissionPoint, 0, len(custom))
	for _, point := range custom {
		out = append(out, v1.PermissionPoint(point))
	}
	return out
}

// Logout revokes the current token and synchronously invalidates its cached principal.
func (s *Service) Logout(ctx context.Context, token string) error {
	digest := tokenDigestArray(token)
	_, err := s.pool.Exec(ctx,
		`UPDATE sessions SET revoked_at = now(), revoked_reason = 'logout'
		 WHERE token_hash = $1 AND revoked_at IS NULL`, digest[:])
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if s.authCache != nil {
		s.authCache.invalidateDigest(digest)
	}
	return nil
}

// Me returns the caller's account info.
func (s *Service) Me(ctx context.Context, userID string) (User, error) {
	var user User
	err := s.pool.QueryRow(ctx, `
		SELECT id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, ''), created_at
		FROM users WHERE id = $1 AND disabled_at IS NULL`, userID,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return User{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return user, nil
}

// UpdateProfile updates only the caller's display name, locale, timezone, and avatar.
func (s *Service) UpdateProfile(ctx context.Context, userID string, patch ProfilePatch, meta RequestMeta) (User, error) {
	if patch.DisplayName == nil && patch.Locale == nil && patch.Timezone == nil && patch.Avatar == nil {
		return s.Me(ctx, userID)
	}
	user, err := s.Me(ctx, userID)
	if err != nil {
		return User{}, err
	}
	if patch.DisplayName != nil {
		name := strings.TrimSpace(*patch.DisplayName)
		if name == "" || len([]rune(name)) > 80 {
			return User{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "display_name"})
		}
		user.DisplayName = name
	}
	if patch.Locale != nil {
		locale := strings.TrimSpace(*patch.Locale)
		if !s.localeAllowed(locale) {
			return User{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "locale", "allowed": s.locales})
		}
		user.Locale = locale
	}
	if patch.Timezone != nil {
		timezone := strings.TrimSpace(*patch.Timezone)
		if err := s.validateTimezoneCandidate(timezone); err != nil {
			return User{}, err
		}
		user.Timezone = timezone
	}
	if patch.Avatar != nil {
		value, err := avatar.ParseAccount(*patch.Avatar)
		if err != nil {
			return User{}, err
		}
		user.Avatar = value.String()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`UPDATE users SET display_name = $2, locale = $3, timezone = $4, avatar = $5, updated_at = now() WHERE id = $1`,
		userID, user.DisplayName, user.Locale, user.Timezone, user.Avatar); err != nil {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		ActorKind: "user", ActorID: userID, Action: "user.profile.update",
		TargetKind: "user", TargetID: userID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"locale": user.Locale, "timezone": user.Timezone, "avatar": user.Avatar},
	}); err != nil {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.InvalidateUser(userID)
	return user, nil
}

// CreatePasswordReset issues a one-time reset token for an existing account.
// When the account does not exist it also returns found=false without a token, so callers keep the same response.
func (s *Service) CreatePasswordReset(ctx context.Context, email string, meta RequestMeta) (string, User, bool, error) {
	email = normalizeEmail(email)
	if validateEmail(email) != nil {
		return "", User{}, false, nil
	}
	var user User
	err := s.pool.QueryRow(ctx, `
		SELECT id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, '')
		FROM users WHERE lower(email) = $1 AND disabled_at IS NULL`, email,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", User{}, false, nil
		}
		return "", User{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	token, digest, err := NewToken(resetTokenPrefix)
	if err != nil {
		return "", User{}, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	expires := s.now().Add(s.resetTTL)
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO password_resets (user_id, token_hash, expires_at) VALUES ($1,$2,$3)`,
		user.ID, digest, expires); err != nil {
		return "", User{}, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		ActorKind: "user", ActorID: user.ID, Action: "auth.password.reset_requested",
		TargetKind: "user", TargetID: user.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	})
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

// sessionCreator lets the registration transaction share a connection with session creation.
type sessionCreator interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) createSession(ctx context.Context, db sessionCreator, userID string) (Session, error) {
	token, digest, err := NewToken(sessionTokenPrefix)
	if err != nil {
		return Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	expires := s.now().Add(s.sessionTTL)
	var stored time.Time
	if err := db.QueryRow(ctx, `
		INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1,$2,$3) RETURNING expires_at`,
		userID, digest, expires).Scan(&stored); err != nil {
		return Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.InvalidateToken(digest)
	return Session{Token: token, ExpiresAt: stored.UTC()}, nil
}

func (s *Service) validatePassword(password string) error {
	if len([]rune(password)) < s.passwordMinLength {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "password", "min_length": s.passwordMinLength,
		})
	}
	return nil
}

func (s *Service) resolveLocale(locale string) string {
	locale = strings.TrimSpace(locale)
	if s.localeAllowed(locale) {
		return locale
	}
	return s.defaultLocale
}

func (s *Service) localeAllowed(locale string) bool {
	for _, allowed := range s.locales {
		if allowed == locale {
			return true
		}
	}
	return false
}

func (s *Service) validateTimezoneCandidate(timezone string) error {
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		return nil
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "timezone"})
	}
	return nil
}

func normalizeTimezone(timezone, fallback string) string {
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		return fallback
	}
	return timezone
}

func validateEmail(email string) error {
	if email == "" || !strings.Contains(email, "@") || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "email"})
	}
	parts := strings.SplitN(email, "@", 2)
	local, domain := parts[0], parts[1]
	if local == "" || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "email"})
	}
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "email"})
	}
	lastDot := strings.LastIndex(domain, ".")
	if lastDot < 1 || len(domain)-lastDot-1 < 2 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "email"})
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ValidateEmail exposes the same email rules for modules such as invitations.
func ValidateEmail(email string) error { return validateEmail(normalizeEmail(email)) }

// NormalizeEmail unifies email comparison.
func NormalizeEmail(email string) string { return normalizeEmail(email) }
