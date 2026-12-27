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
	// In-process authentication budgets; see ratelimit.go for their scope.
	cliCodeLimiter     *windowLimiter
	cliExchangeLimiter *windowLimiter
	loginEmailLimiter  *windowLimiter
	loginIPLimiter     *windowLimiter
	resetIPLimiter     *windowLimiter
	resetEmailLimiter  *windowLimiter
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
		resetIPLimiter:     newWindowLimiter(time.Minute, 10),
		resetEmailLimiter:  newWindowLimiter(time.Minute, 1),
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
		passwordHash = ""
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
