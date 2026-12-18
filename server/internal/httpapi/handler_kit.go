package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/identity"
)

// decodeJSON decodes a required JSON request body into T, writing an API error on failure.
func decodeJSON[T any](s *Server, w http.ResponseWriter, r *http.Request) (T, bool) {
	var body T
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return body, false
	}
	return body, true
}

// decodeOptionalJSON decodes an optional JSON request body into T; empty bodies return the zero value.
func decodeOptionalJSON[T any](s *Server, w http.ResponseWriter, r *http.Request) (T, bool) {
	var body T
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return body, false
	}
	return body, true
}

// ready checks whether a required service dependency is configured, writing unavailable otherwise.
func (s *Server) ready(w http.ResponseWriter, r *http.Request, ok bool) bool {
	if !ok {
		s.failErr(w, r, s.serviceUnavailable())
		return false
	}
	return true
}

// guardPrincipal verifies service availability and extracts the authenticated principal.
func (s *Server) guardPrincipal(w http.ResponseWriter, r *http.Request, ready bool) (auth.Principal, bool) {
	if !s.ready(w, r, ready) {
		return auth.Principal{}, false
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return auth.Principal{}, false
	}
	return principal, true
}

// guard verifies service availability and workspace-level permission point authorization.
func (s *Server) guard(w http.ResponseWriter, r *http.Request, ready bool, point v1.PermissionPoint) (string, auth.Principal, bool) {
	return s.guardApp(w, r, ready, point, "")
}

// guardApp verifies service availability and app-scoped permission point authorization.
func (s *Server) guardApp(w http.ResponseWriter, r *http.Request, ready bool, point v1.PermissionPoint, appID string) (string, auth.Principal, bool) {
	if !s.ready(w, r, ready) {
		return "", auth.Principal{}, false
	}
	if point != "" {
		if err := s.authorize(r, point, appID); err != nil {
			s.failErr(w, r, err)
			return "", auth.Principal{}, false
		}
	}
	principal, _ := principalFrom(r.Context())
	return pathParam(r, "workspace_id"), principal, true
}

// guardAny verifies service availability and that the caller holds at least one of the listed points.
func (s *Server) guardAny(w http.ResponseWriter, r *http.Request, ready bool, first v1.PermissionPoint, alts ...v1.PermissionPoint) (string, auth.Principal, bool) {
	if !s.ready(w, r, ready) {
		return "", auth.Principal{}, false
	}
	points := make([]v1.PermissionPoint, 0, 1+len(alts))
	points = append(points, first)
	points = append(points, alts...)
	if !s.canAny(r, points...) {
		s.failErr(w, r, v1.NewAPIError(v1.ErrRoleRequired, map[string]any{"permission_point": string(first)}))
		return "", auth.Principal{}, false
	}
	principal, _ := principalFrom(r.Context())
	return pathParam(r, "workspace_id"), principal, true
}

// parseIfMatch parses an optional If-Match optimistic concurrency version header.
func (s *Server) parseIfMatch(w http.ResponseWriter, r *http.Request) (*int, bool) {
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return nil, false
	}
	return ifMatch, true
}

// reqMeta returns correlation request metadata for audit writes.
func reqMeta(r *http.Request) identity.RequestMeta {
	return identity.RequestMeta{
		RequestID: requestID(r.Context()),
		TraceID:   traceID(r.Context()),
	}
}

// respondJSON attaches correlation headers and writes a JSON response.
func (s *Server) respondJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	setCorrelationHeaders(w, r)
	writeJSON(w, status, body)
}

// respond writes a JSON response with status or delegates err to failErr.
func (s *Server) respond(w http.ResponseWriter, r *http.Request, status int, body any, err error) {
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, status, body)
}

// respondOK writes 200 OK JSON or delegates err to failErr.
func (s *Server) respondOK(w http.ResponseWriter, r *http.Request, body any, err error) {
	s.respond(w, r, http.StatusOK, body, err)
}

// respondCreated writes 201 Created JSON or delegates err to failErr.
func (s *Server) respondCreated(w http.ResponseWriter, r *http.Request, body any, err error) {
	s.respond(w, r, http.StatusCreated, body, err)
}

// respondAccepted writes 202 Accepted JSON or delegates err to failErr.
func (s *Server) respondAccepted(w http.ResponseWriter, r *http.Request, body any, err error) {
	s.respond(w, r, http.StatusAccepted, body, err)
}

// respondItems wraps items in {"items": items} on success or delegates err to failErr.
func (s *Server) respondItems(w http.ResponseWriter, r *http.Request, items any, err error) {
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// respondNoContent writes 204 No Content on success or delegates err to failErr.
func (s *Server) respondNoContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// respondPaged slices items using request pagination parameters and writes 200 OK JSON.
func respondPaged[T any](s *Server, w http.ResponseWriter, r *http.Request, items []T, err error) {
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

// wsRoutes registers workspace-scoped endpoints under /workspaces/{workspace_id} with consistent middleware and agent rules.
type wsRoutes struct {
	s         *Server
	protected chi.Router
}

func (rg wsRoutes) scoped(extra ...func(http.Handler) http.Handler) chi.Router {
	middlewares := append([]func(http.Handler) http.Handler{rg.s.requireWorkspace}, extra...)
	return rg.protected.With(middlewares...)
}

func (rg wsRoutes) mutating() chi.Router {
	return rg.scoped(rg.s.idempotent("workspace"))
}

func (rg wsRoutes) wsPath(sub string) string {
	return "/workspaces/{workspace_id}" + sub
}

func (rg wsRoutes) get(sub string, rule agentRule, h http.HandlerFunc) {
	rg.s.route(rg.scoped(), http.MethodGet, rg.wsPath(sub), rule, h)
}

func (rg wsRoutes) post(sub string, rule agentRule, h http.HandlerFunc) {
	rg.s.route(rg.mutating(), http.MethodPost, rg.wsPath(sub), rule, h)
}

func (rg wsRoutes) postScoped(sub string, rule agentRule, h http.HandlerFunc) {
	rg.s.route(rg.scoped(), http.MethodPost, rg.wsPath(sub), rule, h)
}

func (rg wsRoutes) postAuthIdem(sub string, rule agentRule, h http.HandlerFunc) {
	rg.s.route(rg.scoped(rg.s.idempotent("auth")), http.MethodPost, rg.wsPath(sub), rule, h)
}

func (rg wsRoutes) put(sub string, rule agentRule, h http.HandlerFunc) {
	rg.s.route(rg.mutating(), http.MethodPut, rg.wsPath(sub), rule, h)
}

func (rg wsRoutes) patch(sub string, rule agentRule, h http.HandlerFunc) {
	rg.s.route(rg.mutating(), http.MethodPatch, rg.wsPath(sub), rule, h)
}

func (rg wsRoutes) del(sub string, rule agentRule, h http.HandlerFunc) {
	rg.s.route(rg.mutating(), http.MethodDelete, rg.wsPath(sub), rule, h)
}
