package identity

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
)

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
