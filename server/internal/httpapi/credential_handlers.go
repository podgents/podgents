package httpapi

import (
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Delegated credential and CLI browser pairing endpoints.
//
// Security constraints:
//   - Credential management accepts interactive sessions only: delegated credentials get
//     forbidden(reason=interactive_session_required) and cannot create, enumerate or revoke
//     other credentials, nor exchange a pairing code for an interactive session (privilege escalation).
//   - The plaintext token appears only once in the create response; list/revoke/audit/logs never echo it.
//   - Pairing codes are 60-second single-use with PKCE and exact loopback match; failures expose only reason.

// handleCreateAutomationToken creates a delegated credential for the user in the given workspace.
func (s *Server) handleCreateAutomationToken(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.requireInteractiveSession(w, r) {
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body struct {
		Label       string   `json:"label"`
		WorkspaceID string   `json:"workspace_id"`
		Scopes      []string `json:"scopes"`
		ExpiresIn   string   `json:"expires_in"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	var ttl time.Duration
	if strings.TrimSpace(body.ExpiresIn) != "" {
		parsed, err := time.ParseDuration(strings.TrimSpace(body.ExpiresIn))
		if err != nil {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "expires_in"})
			return
		}
		ttl = parsed
	}
	created, err := s.Identity.CreateAutomationToken(r.Context(), principal.UserID, body.WorkspaceID,
		body.Label, body.Scopes, ttl, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	// One-time secret: respond with Cache-Control: no-store so intermediaries do not cache it to disk.
	w.Header().Set("Cache-Control", "no-store")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

// handleListAutomationTokens lists only the caller's own credentials; delegated credentials never reach here (rejected by the guard).
func (s *Server) handleListAutomationTokens(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.requireInteractiveSession(w, r) {
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	items, err := s.Identity.ListAutomationTokens(r.Context(), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleRevokeAutomationToken revokes the caller's own credential; already-revoked returns 204 (idempotent), others/missing return 404.
func (s *Server) handleRevokeAutomationToken(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.requireInteractiveSession(w, r) {
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	if err := s.Identity.RevokeAutomationToken(r.Context(), principal.UserID,
		chi.URLParam(r, "token_id"), requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleCreateCLISession exchanges a 60-second pairing code from a logged-in browser session.
func (s *Server) handleCreateCLISession(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.requireInteractiveSession(w, r) {
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body struct {
		Challenge   string `json:"challenge"`
		RedirectURI string `json:"redirect_uri"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	code, err := s.Identity.CreateCLILoginCode(r.Context(), principal.UserID, body.Challenge,
		body.RedirectURI, clientIP(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, code)
}

// handleExchangeCLISession exchanges a code + PKCE verifier for a regular session token; no existing auth required.
func (s *Server) handleExchangeCLISession(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Code        string `json:"code"`
		Verifier    string `json:"verifier"`
		RedirectURI string `json:"redirect_uri"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	user, session, err := s.Identity.ExchangeCLILoginCode(r.Context(), body.Code, body.Verifier,
		body.RedirectURI, clientIP(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      session.Token,
		"expires_at": session.ExpiresAt.UTC(),
		"user":       user,
	})
}

// clientIP returns the direct peer address; X-Forwarded-For is untrusted (no trusted proxy
// is configured, and a forged header must not bypass rate limiting).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
