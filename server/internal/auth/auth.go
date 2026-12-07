// Package auth is the minimal skeleton for session resolution and request principals.
//
// This package fixes two things: the principal structure, and that CLI and browser
// sessions share one entry point; the CLI may not define bypass rules of its own.
// dev_tokens is available only in dev; production configs are rejected by config validation.
package auth

import (
	"context"
	"errors"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ErrUnauthenticated indicates missing or unrecognized credentials.
var ErrUnauthenticated = errors.New("unauthenticated")

// ErrSessionExpired indicates the token is valid but the session has expired or been revoked.
// It is separate from ErrUnauthenticated so clients know to re-login rather than check request format.
var ErrSessionExpired = errors.New("session expired")

// ExpiredError adds a machine-readable reason to ErrSessionExpired (e.g. token_revoked,
// token_expired) so the CLI can distinguish re-login from re-creating credentials,
// without exposing the reason in user-facing text.
type ExpiredError struct {
	Reason string
}

func (e ExpiredError) Error() string { return "session expired: " + e.Reason }

func (e ExpiredError) Unwrap() error { return ErrSessionExpired }

// Credential describes the kind and limits of the credential used by this request. nil means a normal interactive web session.
type Credential struct {
	// Kind is currently only "automation"; new kinds must also define scope mapping and audit fields.
	Kind string
	ID   string
	// WorkspaceID is the workspace the credential is bound to; if non-empty, the principal may only access that workspace.
	WorkspaceID string
	// Scopes is the upper bound of read/write/secrets/destructive, already expanded per implied relations.
	Scopes []string
	// Label is the user-supplied credential name, used only for audit readability and manual checks; it does not affect authorization.
	Label string
}

// ScopeRead/ScopeWrite/ScopeSecrets/ScopeDestructive are scope category constants.
const (
	ScopeRead        = "read"
	ScopeWrite       = "write"
	ScopeSecrets     = "secrets"
	ScopeDestructive = "destructive"
)

// HasScope reports whether the credential has the given scope; a nil credential (interactive session) is unrestricted.
func (c *Credential) HasScope(scope string) bool {
	if c == nil {
		return true
	}
	for _, candidate := range c.Scopes {
		if candidate == scope {
			return true
		}
	}
	return false
}

// Membership is the principal's membership in a workspace.
type Membership struct {
	WorkspaceID string
	// Role is the built-in tier: superadmin, admin or member. Custom roles sit on the member tier.
	Role v1.UserRole
	// RoleID is the custom role identifier; empty for built-in roles.
	RoleID string
	// RoleName is the custom role display name; empty for built-in roles.
	RoleName string
	// Permissions is the effective permission set of the assigned role.
	Permissions []v1.PermissionPoint
	// AppIDs are apps the member is directly authorized for; super admins/admins are allowed by role and do not depend on this list.
	AppIDs []string
}

// RunActor indicates this request was initiated by an Agent within a run (a run credential issued by the control plane).
// It is not a user: it holds no roles or app grants; authorization uses only the Agent's current permission points.
type RunActor struct {
	RunID        string
	AttemptID    string
	AgentID      string
	WorkspaceID  string
	OriginUserID string
	// Provenance identifies what triggered the run (human, automation, wakeup source); populated from live run facts.
	Provenance string
}

// IsExternalProvenance reports whether a run provenance originated from an untrusted watcher or inbound webhook.
func IsExternalProvenance(provenance string) bool {
	return provenance == "watcher" || provenance == "webhook"
}

// Principal is an authenticated request principal.
type Principal struct {
	UserID      string
	DisplayName string
	Memberships []Membership
	// A nil Credential means an interactive web session; non-nil means a delegated credential,
	// which still requires a second check against scopes and bound workspace (see httpapi scope guard).
	Credential *Credential
	// A non-nil Run means this request uses a run credential initiated by an Agent during a run.
	Run *RunActor
}

// IsAutomation reports whether this request uses a delegated credential rather than an interactive session.
func (p Principal) IsAutomation() bool {
	return p.Credential != nil && p.Credential.Kind == "automation"
}

// CredentialID returns the credential ID; interactive sessions return an empty string (access logs use this to distinguish).
func (p Principal) CredentialID() string {
	if p.Credential == nil {
		return ""
	}
	return p.Credential.ID
}

// MembershipIn returns the principal's membership in the target workspace; false if absent.
func (p Principal) MembershipIn(workspaceID string) (Membership, bool) {
	for _, membership := range p.Memberships {
		if membership.WorkspaceID == workspaceID {
			return membership, true
		}
	}
	return Membership{}, false
}

// Actor converts the principal into an Actor for authorization. MembershipIn must be confirmed first.
func (p Principal) Actor(workspaceID string) (Actor, bool) {
	membership, ok := p.MembershipIn(workspaceID)
	if !ok {
		return Actor{}, false
	}
	return Actor{
		Kind:        "user",
		ID:          p.UserID,
		WorkspaceID: workspaceID,
		Role:        membership.Role,
		Permissions: membership.Permissions,
		AppIDs:      membership.AppIDs,
	}, true
}

// Actor is used for authorization and mirrors contracts/go/v1/authz.Actor fields, keeping this package independent of the authorization implementation.
type Actor struct {
	Kind        string
	ID          string
	WorkspaceID string
	Role        v1.UserRole
	Permissions []v1.PermissionPoint
	AppIDs      []string
}

// Resolver resolves a token to a principal. Implementations must distinguish invalid credentials from a temporarily unavailable service.
type Resolver interface {
	Resolve(ctx context.Context, token string) (Principal, error)
}

// StaticResolver is a fixed-token resolver for the dev environment.
type StaticResolver struct {
	tokens map[string]Principal
}

// NewStaticResolver builds from config; token values are never logged.
func NewStaticResolver(entries []TokenEntry) *StaticResolver {
	tokens := make(map[string]Principal, len(entries))
	for _, entry := range entries {
		principal, ok := tokens[entry.Token]
		if !ok {
			principal = Principal{UserID: entry.UserID, DisplayName: entry.DisplayName}
		}
		principal.Memberships = append(principal.Memberships, Membership{
			WorkspaceID: entry.WorkspaceID,
			Role:        v1.UserRole(entry.Role),
			// Dev tokens use built-in roles, so their effective set is the role preset.
			Permissions: v1.PresetPermissionPoints(v1.UserRole(entry.Role)),
			AppIDs:      entry.AppIDs,
		})
		tokens[entry.Token] = principal
	}
	return &StaticResolver{tokens: tokens}
}

// TokenEntry is an input for building a StaticResolver.
type TokenEntry struct {
	Token       string
	UserID      string
	DisplayName string
	WorkspaceID string
	Role        string
	AppIDs      []string
}

// Resolve implements Resolver.
func (r *StaticResolver) Resolve(_ context.Context, token string) (Principal, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Principal{}, ErrUnauthenticated
	}
	principal, ok := r.tokens[token]
	if !ok {
		return Principal{}, ErrUnauthenticated
	}
	return principal, nil
}

// BearerToken extracts a Bearer token from the Authorization header.
func BearerToken(header string) (string, bool) {
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(header[len(prefix):]), true
}

// Chain tries multiple resolvers in order: database sessions first, with dev fixed tokens only as a local fallback.
// An explicit "session expired/revoked" is not overridden by later resolvers, preventing revoked tokens from being accepted via bypass.
type Chain []Resolver

// Resolve implements Resolver.
func (c Chain) Resolve(ctx context.Context, token string) (Principal, error) {
	var lastErr error = ErrUnauthenticated
	for _, resolver := range c {
		if resolver == nil {
			continue
		}
		principal, err := resolver.Resolve(ctx, token)
		if err == nil {
			return principal, nil
		}
		if errors.Is(err, ErrSessionExpired) {
			return Principal{}, err
		}
		lastErr = err
	}
	return Principal{}, lastErr
}
