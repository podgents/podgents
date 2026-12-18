package identity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/auth"
)

// Delegated credentials and browser pairing codes.
//
// Boundaries:
//   - A credential belongs to a user, not a new account; capability = user's current permissions ∩ credential scopes ∩ bound workspace.
//   - Plaintext appears only once in the create response; only sha256 is stored.
//   - Delegated credentials cannot manage credentials or approve privilege escalation (rejected by the httpapi interactive-session guard).
//   - Once the user is disabled, removed from the workspace, or the credential is revoked, subsequent requests fail immediately.

const (
	automationTokenPrefix = "ts_pat_"
	cliLoginCodePrefix    = "ts_cli_"

	// Scope levels: read < write < secrets < destructive; higher levels imply lower ones.
	scopeRead        = "read"
	scopeWrite       = "write"
	scopeSecrets     = "secrets"
	scopeDestructive = "destructive"

	minAutomationTTL     = time.Hour
	maxAutomationTTL     = 90 * 24 * time.Hour
	defaultAutomationTTL = 30 * 24 * time.Hour

	// cliLoginCodeTTL is 60 seconds and single-use.
	cliLoginCodeTTL = 60 * time.Second
)

// AutomationToken is externally visible credential metadata; it never contains plaintext or digest.
type AutomationToken struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	WorkspaceID string     `json:"workspace_id"`
	Scopes      []string   `json:"scopes"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	TokenHint   string     `json:"token_hint"`
}

// CreatedAutomationToken is the create response; Token appears only here, once.
type CreatedAutomationToken struct {
	AutomationToken
	Token string `json:"token"`
}

// CLILoginCode is the browser pairing code result; Code is returned only to the browser session that started pairing.
type CLILoginCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

// NormalizeScopes validates and expands scopes: dedupes and sorts, secrets/destructive imply write,
// write implies read. The return order is fixed for contract test comparison.
func NormalizeScopes(raw []string) ([]string, error) {
	requested := map[string]bool{}
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			scope := strings.ToLower(strings.TrimSpace(part))
			if scope == "" {
				continue
			}
			switch scope {
			case scopeRead, scopeWrite, scopeSecrets, scopeDestructive:
				requested[scope] = true
			default:
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "scopes", "reason": "unknown_scope", "value": scope,
				})
			}
		}
	}
	if len(requested) == 0 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "scopes", "reason": "scope_required",
		})
	}
	if requested[scopeWrite] || requested[scopeSecrets] || requested[scopeDestructive] {
		requested[scopeRead] = true
	}
	if requested[scopeSecrets] || requested[scopeDestructive] {
		requested[scopeWrite] = true
	}
	out := make([]string, 0, len(requested))
	for _, scope := range []string{scopeRead, scopeWrite, scopeSecrets, scopeDestructive} {
		if requested[scope] {
			out = append(out, scope)
		}
	}
	return out, nil
}

// validateAutomationTTL clamps expires_in to 1h–90d; uses a 30-day default when unset.
func validateAutomationTTL(ttl time.Duration) (time.Duration, error) {
	if ttl == 0 {
		return defaultAutomationTTL, nil
	}
	if ttl < minAutomationTTL || ttl > maxAutomationTTL {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "expires_in", "reason": "out_of_range",
			"min_hours": int(minAutomationTTL.Hours()), "max_hours": int(maxAutomationTTL.Hours()),
		})
	}
	return ttl, nil
}

// tokenHint keeps only human-recognizable head and tail fragments; plaintext cannot be recovered from the hint.
func tokenHint(token string) string {
	if len(token) <= len(automationTokenPrefix)+8 {
		return automationTokenPrefix + "…"
	}
	return token[:len(automationTokenPrefix)+4] + "…" + token[len(token)-4:]
}

// CreateAutomationToken creates a delegated credential for a user in the given workspace. Callers must first confirm an interactive session.
func (s *Service) CreateAutomationToken(ctx context.Context, userID, workspaceID, label string, scopes []string, ttl time.Duration, meta RequestMeta) (CreatedAutomationToken, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "workspace_id"})
	}
	label = strings.TrimSpace(label)
	if label == "" || len([]rune(label)) > 80 {
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "label"})
	}
	normalized, err := NormalizeScopes(scopes)
	if err != nil {
		return CreatedAutomationToken{}, err
	}
	effectiveTTL, err := validateAutomationTTL(ttl)
	if err != nil {
		return CreatedAutomationToken{}, err
	}
	// Creating a credential does not expand permissions: the user must be an active member;
	// non-members and missing workspaces return the same error to avoid leaking workspace existence.
	var role string
	err = s.pool.QueryRow(ctx, `
		SELECT m.role FROM workspace_members m JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL AND w.deleted_at IS NULL`,
		workspaceID, userID,
	).Scan(&role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	token, digest, err := NewToken(automationTokenPrefix)
	if err != nil {
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	expires := s.now().Add(effectiveTTL)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tokenID string
	var createdAt time.Time
	if err := tx.QueryRow(ctx, `
		INSERT INTO automation_tokens (user_id, workspace_id, label, token_hash, token_hint, scopes, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id, created_at`,
		userID, workspaceID, label, digest, tokenHint(token), normalized, expires,
	).Scan(&tokenID, &createdAt); err != nil {
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Audit records metadata only, never plaintext or digest.
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: userID,
		Action: "auth.automation_token.create", TargetKind: "automation_token", TargetID: tokenID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"label": label, "scopes": normalized, "expires_at": expires.Format(time.RFC3339)},
	}); err != nil {
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return CreatedAutomationToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return CreatedAutomationToken{
		AutomationToken: AutomationToken{
			ID: tokenID, Label: label, WorkspaceID: workspaceID, Scopes: normalized,
			CreatedAt: createdAt.UTC(), ExpiresAt: expires.UTC(), TokenHint: tokenHint(token),
		},
		Token: token,
	}, nil
}

// ListAutomationTokens lists only the caller's credentials; never returns plaintext or digest.
func (s *Service) ListAutomationTokens(ctx context.Context, userID string) ([]AutomationToken, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, label, workspace_id, scopes, created_at, expires_at, last_used_at, revoked_at, token_hint
		FROM automation_tokens WHERE user_id = $1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]AutomationToken, 0)
	for rows.Next() {
		var item AutomationToken
		if err := rows.Scan(&item.ID, &item.Label, &item.WorkspaceID, &item.Scopes,
			&item.CreatedAt, &item.ExpiresAt, &item.LastUsedAt, &item.RevokedAt, &item.TokenHint); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.ExpiresAt = item.ExpiresAt.UTC()
		if item.LastUsedAt != nil {
			used := item.LastUsedAt.UTC()
			item.LastUsedAt = &used
		}
		if item.RevokedAt != nil {
			revoked := item.RevokedAt.UTC()
			item.RevokedAt = &revoked
		}
		out = append(out, item)
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// RevokeAutomationToken revokes only the caller's credentials; already-revoked stays 204 idempotent, others/missing return a uniform 404.
func (s *Service) RevokeAutomationToken(ctx context.Context, userID, tokenID string, meta RequestMeta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var owner string
	var revokedAt *time.Time
	var label, workspaceID string
	var tokenHash []byte
	err = tx.QueryRow(ctx,
		`SELECT user_id, revoked_at, label, workspace_id, token_hash FROM automation_tokens WHERE id = $1 FOR UPDATE`,
		tokenID).Scan(&owner, &revokedAt, &label, &workspaceID, &tokenHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		// An invalid UUID is handled like a missing row; internal causes are not distinguished.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if owner != userID {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if revokedAt != nil {
		return nil
	}
	if _, err := tx.Exec(ctx,
		`UPDATE automation_tokens SET revoked_at = now(), revoked_by = $2 WHERE id = $1`, tokenID, userID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: userID,
		Action: "auth.automation_token.revoke", TargetKind: "automation_token", TargetID: tokenID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"label": label},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.InvalidateToken(tokenHash)
	s.InvalidateCredential(tokenID)
	return nil
}

// IsAutomationToken lets the resolver dispatch by prefix instead of guessing the credential kind from error types.
func IsAutomationToken(token string) bool {
	return strings.HasPrefix(strings.TrimSpace(token), automationTokenPrefix)
}

// ResolveAutomationToken resolves a delegated credential using the short-TTL auth cache with synchronous invalidation.
// The returned principal contains only the bound workspace; other workspaces are rejected with workspace_scope_mismatch.
func (s *Service) ResolveAutomationToken(ctx context.Context, token string) (auth.Principal, error) {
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
	loader := s.loadAutomationToken
	if s.automationLoader != nil {
		loader = s.automationLoader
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

func (s *Service) loadAutomationToken(ctx context.Context, digest []byte, now time.Time) (auth.Principal, time.Time, error) {
	var principal auth.Principal
	var credentialID, workspaceID, label string
	var scopes []string
	var expiresAt time.Time
	var revokedAt, disabledAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.workspace_id, t.label, t.scopes, t.expires_at, t.revoked_at,
		       u.id, u.display_name, u.disabled_at
		FROM automation_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = $1`, digest,
	).Scan(&credentialID, &workspaceID, &label, &scopes, &expiresAt, &revokedAt,
		&principal.UserID, &principal.DisplayName, &disabledAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.Principal{}, time.Time{}, auth.ErrUnauthenticated
		}
		return auth.Principal{}, time.Time{}, err
	}
	switch {
	case revokedAt != nil, disabledAt != nil:
		return auth.Principal{}, time.Time{}, auth.ExpiredError{Reason: "token_revoked"}
	case !now.Before(expiresAt.UTC()):
		return auth.Principal{}, time.Time{}, auth.ExpiredError{Reason: "token_expired"}
	}
	memberships, err := s.Memberships(ctx, principal.UserID)
	if err != nil {
		return auth.Principal{}, time.Time{}, err
	}
	bound := make([]auth.Membership, 0, 1)
	for _, membership := range memberships {
		if membership.WorkspaceID == workspaceID {
			bound = append(bound, membership)
			break
		}
	}
	if len(bound) == 0 {
		// Revoked membership invalidates the credential without per-token revocation; whether the original workspace still exists is not leaked.
		return auth.Principal{}, time.Time{}, auth.ExpiredError{Reason: "workspace_membership_revoked"}
	}
	principal.Memberships = bound
	principal.Credential = &auth.Credential{
		Kind: "automation", ID: credentialID, WorkspaceID: workspaceID, Scopes: scopes, Label: label,
	}
	// Last-used time is written at most once every 5 minutes to avoid amplifying writes on reads.
	_, _ = s.pool.Exec(ctx, `
		UPDATE automation_tokens SET last_used_at = now()
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '5 minutes')`, credentialID)
	return principal, expiresAt.UTC(), nil
}

// CreateCLILoginCode generates a 60-second single-use pairing code for a logged-in browser session.
// redirect_uri must be a loopback callback; challenge must be base64url(SHA-256(verifier)).
func (s *Service) CreateCLILoginCode(ctx context.Context, userID, challenge, redirectURI, clientIP string, meta RequestMeta) (CLILoginCode, error) {
	if err := ValidateLoopbackRedirect(redirectURI); err != nil {
		return CLILoginCode{}, err
	}
	if err := validatePKCEChallenge(challenge); err != nil {
		return CLILoginCode{}, err
	}
	// Two rate limits, per user and per source, so repeated "log in CLI" clicks don't amplify into bulk codes.
	if allowed, retryAfter := s.cliCodeLimiter.allow("user:"+userID, s.now()); !allowed {
		return CLILoginCode{}, rateLimited(retryAfter)
	}
	if clientIP != "" {
		if allowed, retryAfter := s.cliCodeLimiter.allow("ip:"+clientIP, s.now()); !allowed {
			return CLILoginCode{}, rateLimited(retryAfter)
		}
	}
	code, digest, err := NewToken(cliLoginCodePrefix)
	if err != nil {
		return CLILoginCode{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	expires := s.now().Add(cliLoginCodeTTL)
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO cli_login_codes (user_id, code_hash, challenge, redirect_uri, expires_at)
		VALUES ($1,$2,$3,$4,$5)`,
		userID, digest, challenge, redirectURI, expires); err != nil {
		return CLILoginCode{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		ActorKind: "user", ActorID: userID, Action: "auth.cli_pairing.create",
		TargetKind: "user", TargetID: userID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	})
	return CLILoginCode{Code: code, ExpiresAt: expires.UTC()}, nil
}

// ExchangeCLILoginCode exchanges code + PKCE verifier for a regular web session token.
// Failures return only a reason, without distinguishing "missing" from "used", to limit enumeration.
func (s *Service) ExchangeCLILoginCode(ctx context.Context, code, verifier, redirectURI, clientIP string, meta RequestMeta) (User, Session, error) {
	if strings.TrimSpace(code) == "" || strings.TrimSpace(verifier) == "" {
		return User{}, Session{}, cliCodeError("cli_code_invalid")
	}
	if clientIP != "" {
		if allowed, retryAfter := s.cliExchangeLimiter.allow("ip:"+clientIP, s.now()); !allowed {
			return User{}, Session{}, rateLimited(retryAfter)
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var codeID, userID, challenge, storedRedirect string
	var expiresAt time.Time
	var usedAt, disabledAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT c.id, c.user_id, c.challenge, c.redirect_uri, c.expires_at, c.used_at, u.disabled_at
		FROM cli_login_codes c JOIN users u ON u.id = c.user_id
		WHERE c.code_hash = $1 FOR UPDATE OF c`, TokenDigest(code),
	).Scan(&codeID, &userID, &challenge, &storedRedirect, &expiresAt, &usedAt, &disabledAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, Session{}, cliCodeError("cli_code_invalid")
		}
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if usedAt != nil || disabledAt != nil {
		return User{}, Session{}, cliCodeError("cli_code_invalid")
	}
	if !s.now().Before(expiresAt.UTC()) {
		return User{}, Session{}, cliCodeError("cli_code_expired")
	}
	if !strings.EqualFold(strings.TrimSpace(storedRedirect), strings.TrimSpace(redirectURI)) {
		return User{}, Session{}, cliCodeError("cli_challenge_mismatch")
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(verifier)))
	if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) != 1 {
		return User{}, Session{}, cliCodeError("cli_challenge_mismatch")
	}
	if _, err := tx.Exec(ctx, `UPDATE cli_login_codes SET used_at = now() WHERE id = $1`, codeID); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	var user User
	if err := tx.QueryRow(ctx, `
		SELECT id, email, display_name, locale, timezone, coalesce(avatar, ''), coalesce(avatar_color, '')
		FROM users WHERE id = $1`, userID,
	).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Locale, &user.Timezone, &user.Avatar, &user.AvatarColor); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "cli_code_invalid"})
	}
	session, err := s.createSession(ctx, tx, user.ID)
	if err != nil {
		return User{}, Session{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		ActorKind: "user", ActorID: user.ID, Action: "auth.login",
		TargetKind: "user", TargetID: user.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"provider": "cli_pairing"},
	}); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, Session{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return user, session, nil
}

func cliCodeError(reason string) error {
	return v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": reason})
}

// ValidateLoopbackRedirect accepts only http://127.0.0.1:<port>/callback and http://[::1]:<port>/callback.
// It rejects other hostnames, schemes, paths, and query strings to prevent open redirects and sending the code off-host.
func ValidateLoopbackRedirect(raw string) error {
	invalid := v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
		"field": "redirect_uri", "reason": "loopback_required",
	})
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "http" {
		return invalid
	}
	if parsed.Path != "/callback" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return invalid
	}
	host := parsed.Hostname()
	if host != "127.0.0.1" && host != "::1" {
		return invalid
	}
	port := parsed.Port()
	if port == "" {
		return invalid
	}
	if _, err := net.LookupPort("tcp", port); err != nil {
		return invalid
	}
	return nil
}

// validatePKCEChallenge accepts only S256 challenges: an unpadded base64url 32-byte digest (43 chars).
func validatePKCEChallenge(challenge string) error {
	challenge = strings.TrimSpace(challenge)
	invalid := v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
		"field": "challenge", "reason": "pkce_challenge_invalid",
	})
	if len(challenge) != 43 {
		return invalid
	}
	for _, r := range challenge {
		allowed := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if !allowed {
			return invalid
		}
	}
	return nil
}

// CredentialUse is one delegated-credential usage record, letting audit attribution answer which credential did what and when.
type CredentialUse struct {
	WorkspaceID     string
	UserID          string
	CredentialID    string
	CredentialLabel string
	Scopes          []string
	Method          string
	TargetKind      string
	TargetID        string
	RequestID       string
	TraceID         string
}

// WriteCredentialUse records attribution for credential write requests. Plaintext and digest never enter the record.
func (s *Service) WriteCredentialUse(ctx context.Context, use CredentialUse) error {
	// details includes method, credential_id, credential_label, and scopes.
	details := map[string]any{
		"method":           use.Method,
		"credential_id":    use.CredentialID,
		"credential_label": use.CredentialLabel,
		"scopes":           use.Scopes,
	}
	return audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: use.WorkspaceID, ActorKind: "user", ActorID: use.UserID,
		Action: "credential.use", TargetKind: use.TargetKind, TargetID: use.TargetID,
		RequestID: use.RequestID, TraceID: use.TraceID, Details: details,
	})
}
