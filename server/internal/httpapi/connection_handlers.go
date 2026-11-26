package httpapi

import (
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/identity"
)

// handleListConnections returns connection metadata; secrets are never echoed.
func (s *Server) handleListConnections(w http.ResponseWriter, r *http.Request) {
	if s.Connections == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Connections.List(r.Context(), pathParam(r, "workspace_id"))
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

// handleCreateConnection creates a public connection; the secret is write-only.
func (s *Server) handleCreateConnection(w http.ResponseWriter, r *http.Request) {
	if s.Connections == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermConnectionManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body connection.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Connections.Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body,
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleUpdateConnection updates a connection; secret_operation selects keep/replace/clear.
func (s *Server) handleUpdateConnection(w http.ResponseWriter, r *http.Request) {
	if s.Connections == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermConnectionManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body connection.Update
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Connections.Update(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "connection_id"), body, ifMatch,
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDeleteConnection deletes a connection and purges its secret versions.
func (s *Server) handleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	if s.Connections == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermConnectionManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Connections.Delete(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "connection_id"),
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// Keep the strings package explicitly used in this file (path params may contain whitespace).
var _ = strings.TrimSpace
