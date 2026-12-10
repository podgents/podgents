package httpapi

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/team"
)

// Scope guard for delegated credentials.
//
// Design notes:
//   - Classification is by route template + method, centralized here rather than
//     repeated in every handler.
//   - Classification is an upper bound, not authorization: role, app grants and
//     topic visibility are still decided by each handler's authorize; this only
//     rejects credentials whose scope is insufficient.
//   - Unclassified routes fail closed and return forbidden; the full chi.Walk
//     comparison in scope_test catches missing classifications.
//   - Interactive-only paths (credential management, escalation approval, browser
//     pairing codes) are checked before scope so delegated credentials get
//     interactive_session_required instead of an insufficient-scope error.

// Scope categories are exported so tests and other packages share the same constants.
const (
	ScopeRead        = auth.ScopeRead
	ScopeWrite       = auth.ScopeWrite
	ScopeSecrets     = auth.ScopeSecrets
	ScopeDestructive = auth.ScopeDestructive
)

// automationRejections maps actions delegated credentials must not perform to a stable reason:
//   - Credential management and browser pairing codes are interactive-session
//     capabilities; granting them to a credential is privilege escalation.
//   - Escalation approval is limited to interactive sessions.
//   - Logout revokes a session, not a credential; returning success would falsely
//     report a revocation.
var automationRejections = map[string]string{
	"POST /api/v1/automation-tokens":                                            "interactive_session_required",
	"GET /api/v1/automation-tokens":                                             "interactive_session_required",
	"DELETE /api/v1/automation-tokens/{token_id}":                               "interactive_session_required",
	"POST /api/v1/auth/cli/sessions":                                            "interactive_session_required",
	"POST /api/v1/workspaces/{workspace_id}/operations/{operation_id}/decision": "interactive_session_required",
	"DELETE /api/v1/auth/session":                                               "automation_credential_requires_token_revoke",
}

// destructiveSuffixes lists suffixes of write actions that detach, destroy, remove,
// drain, restart or shrink scope. DELETE is always destructive, so only POST/PUT
// actions are listed here.
var destructiveSuffixes = []string{
	"/detach", "/destroy", "/drain", "/remove", "/restart",
	"/transfer-superadmin", "/replicas", "/scale", "/cordon",
}

// RequiredScope returns the minimum scope category the request needs. A false
// second result means the route is unclassified: callers must fail closed, and
// the full scope test catches omissions.
func RequiredScope(method, pattern string) (string, bool) {
	if pattern == "" {
		return "", false
	}
	path := strings.TrimPrefix(pattern, "/api/v1")
	if path == pattern {
		return "", false // non-/api/v1 routes (healthz, SPA, etc.) have no credential scope
	}
	switch method {
	case http.MethodGet, http.MethodHead:
		return ScopeRead, true
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return "", false
	}
	if method == http.MethodDelete {
		return ScopeDestructive, true
	}
	for _, suffix := range destructiveSuffixes {
		if strings.HasSuffix(path, suffix) {
			return ScopeDestructive, true
		}
	}
	if isSecretsPath(path) {
		return ScopeSecrets, true
	}
	return ScopeWrite, true
}

// isSecretsPath matches paths whose writes carry secrets: connection keys,
// certificate private keys, cluster CA and credentials, node join tokens, agent
// sensitive variables and app config secrets. Only these paths, not whole
// resource families, are marked secrets.
func isSecretsPath(path string) bool {
	switch {
	case strings.Contains(path, "/connections"):
		return true
	case strings.HasSuffix(path, "/certificates"):
		return true
	case strings.HasSuffix(path, "/credential"):
		return true
	case strings.HasSuffix(path, "/nodes"):
		return true
	case strings.HasSuffix(path, "/config"):
		return true
	case strings.HasSuffix(path, "/config/save-and-restart"):
		return true
	case strings.Contains(path, "/monitoring/configs"):
		return true
	case strings.HasSuffix(path, "/agents"):
		return true
	case strings.Contains(path, "/agents/"):
		return true
	case strings.HasSuffix(path, "/clusters"):
		return true
	}
	return false
}

// credentialGuard is the shared entry guard for delegated credentials: bound
// workspace, interactive-only, scope, then write audit.
func (s *Server) credentialGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok || !principal.IsAutomation() {
			next.ServeHTTP(w, r)
			return
		}
		pattern := chi.RouteContext(r.Context()).RoutePattern()
		if reason, rejected := automationRejections[r.Method+" "+pattern]; rejected {
			s.fail(w, r, codeForbidden, map[string]any{"reason": reason})
			return
		}
		if workspaceID := chi.URLParam(r, "workspace_id"); workspaceID != "" &&
			workspaceID != principal.Credential.WorkspaceID {
			// Defense in depth: membership is already narrowed to the bound workspace,
			// and reject by credential binding too so future routes that skip
			// requireWorkspace cannot leak cross-workspace resource existence.
			s.fail(w, r, codeWorkspaceScope, nil)
			return
		}
		scope, known := RequiredScope(r.Method, pattern)
		if !known {
			s.Logger.Error("credential_scope_unclassified", "route", pattern, "method", r.Method,
				"request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
			s.fail(w, r, codeForbidden, map[string]any{"reason": "scope_unclassified"})
			return
		}
		if !principal.Credential.HasScope(scope) {
			s.fail(w, r, codeForbidden, map[string]any{
				"reason": "scope_required", "required_scope": scope,
			})
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		if status >= 200 && status < 300 && s.Identity != nil {
			// Audit attribution: credential ID and scopes are recorded with the write;
			// failure does not affect the main response.
			if err := s.Identity.WriteCredentialUse(r.Context(), identity.CredentialUse{
				WorkspaceID: principal.Credential.WorkspaceID, UserID: principal.UserID,
				CredentialID: principal.Credential.ID, CredentialLabel: principal.Credential.Label,
				Scopes: principal.Credential.Scopes,
				Method: r.Method, TargetKind: pattern, TargetID: lastResourceParam(r),
				RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
			}); err != nil {
				s.Logger.Error("credential_audit", "error", err,
					"request_id", requestID(r.Context()), "credential_id", principal.Credential.ID)
			}
		}
	})
}

// lastResourceParam returns the last non-workspace path parameter (resource ID)
// for audit location.
func lastResourceParam(r *http.Request) string {
	routeContext := chi.RouteContext(r.Context())
	if routeContext == nil {
		return ""
	}
	for index := len(routeContext.URLParams.Keys) - 1; index >= 0; index-- {
		key := routeContext.URLParams.Keys[index]
		if key == "workspace_id" {
			continue
		}
		return routeContext.URLParams.Values[index]
	}
	return ""
}

// requireInteractiveSession lets interactive-only handlers confirm again defensively.
func (s *Server) requireInteractiveSession(w http.ResponseWriter, r *http.Request) bool {
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return false
	}
	if principal.IsAutomation() {
		s.fail(w, r, codeForbidden, map[string]any{"reason": "interactive_session_required"})
		return false
	}
	return true
}

// boundWorkspaces narrows the workspace list to the credential's bound workspace:
// delegated credentials must not see other workspace names even when the user is
// still a member. Interactive sessions get the list unchanged.
func boundWorkspaces(principal auth.Principal, items []team.Summary) []team.Summary {
	if !principal.IsAutomation() {
		return items
	}
	bound := make([]team.Summary, 0, 1)
	for _, item := range items {
		if item.ID == principal.Credential.WorkspaceID {
			bound = append(bound, item)
			break
		}
	}
	return bound
}
