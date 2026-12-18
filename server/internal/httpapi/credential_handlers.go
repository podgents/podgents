package httpapi

import (
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/podgents/podgents/server/internal/auth"
)

func (s *Server) requireInteractiveIdentity(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	if !s.ready(w, r, s.Identity != nil) || !s.requireInteractiveSession(w, r) {
		return auth.Principal{}, false
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return auth.Principal{}, false
	}
	return principal, true
}

// handleCreateAutomationToken creates a delegated credential for the user in the given workspace.
func (s *Server) handleCreateAutomationToken(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireInteractiveIdentity(w, r)
	if !ok {
		return
	}
	type createBody struct {
		Label       string   `json:"label"`
		WorkspaceID string   `json:"workspace_id"`
		Scopes      []string `json:"scopes"`
		ExpiresIn   string   `json:"expires_in"`
	}
	body, ok := decodeJSON[createBody](s, w, r)
	if !ok {
		return
	}
	var ttl time.Duration
	if raw := strings.TrimSpace(body.ExpiresIn); raw != "" {
		parsed, err := time.ParseDuration(raw)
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
	w.Header().Set("Cache-Control", "no-store")
	s.respondJSON(w, r, http.StatusCreated, created)
}

// handleListAutomationTokens lists the caller's own delegated credentials.
func (s *Server) handleListAutomationTokens(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireInteractiveIdentity(w, r)
	if !ok {
		return
	}
	items, err := s.Identity.ListAutomationTokens(r.Context(), principal.UserID)
	s.respondItems(w, r, items, err)
}

// handleRevokeAutomationToken revokes one of the caller's delegated credentials.
func (s *Server) handleRevokeAutomationToken(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireInteractiveIdentity(w, r)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Identity.RevokeAutomationToken(r.Context(), principal.UserID, chi.URLParam(r, "token_id"), requestMeta(r)))
}

// handleCreateCLISession issues a 60-second pairing code from a logged-in browser session.
func (s *Server) handleCreateCLISession(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireInteractiveIdentity(w, r)
	if !ok {
		return
	}
	type pairBody struct {
		Challenge   string `json:"challenge"`
		RedirectURI string `json:"redirect_uri"`
	}
	body, ok := decodeJSON[pairBody](s, w, r)
	if !ok {
		return
	}
	code, err := s.Identity.CreateCLILoginCode(r.Context(), principal.UserID, body.Challenge, body.RedirectURI, clientIP(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.respondJSON(w, r, http.StatusCreated, code)
}

// handleExchangeCLISession exchanges a pairing code + PKCE verifier for a regular session token.
func (s *Server) handleExchangeCLISession(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Identity != nil) {
		return
	}
	type exchangeBody struct {
		Code        string `json:"code"`
		Verifier    string `json:"verifier"`
		RedirectURI string `json:"redirect_uri"`
	}
	body, ok := decodeJSON[exchangeBody](s, w, r)
	if !ok {
		return
	}
	user, session, err := s.Identity.ExchangeCLILoginCode(r.Context(), body.Code, body.Verifier, body.RedirectURI, clientIP(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.respondJSON(w, r, http.StatusOK, map[string]any{
		"token":      session.Token,
		"expires_at": session.ExpiresAt.UTC(),
		"user":       user,
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
