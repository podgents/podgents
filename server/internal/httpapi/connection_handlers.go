package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/connection"
)

// handleListConnections returns connection metadata; secrets are never echoed.
func (s *Server) handleListConnections(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Connections != nil, "")
	if !ok {
		return
	}
	items, err := s.Connections.List(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

// handleCreateConnection creates a public connection; the secret is write-only.
func (s *Server) handleCreateConnection(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Connections != nil, v1.PermConnectionManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[connection.Write](s, w, r)
	if !ok {
		return
	}
	item, err := s.Connections.Create(r.Context(), wsID, principal.UserID, body, reqMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleUpdateConnection updates a connection; secret_operation selects keep/replace/clear.
func (s *Server) handleUpdateConnection(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Connections != nil, v1.PermConnectionManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[connection.Update](s, w, r)
	if !ok {
		return
	}
	item, err := s.Connections.Update(r.Context(), wsID, principal.UserID, pathParam(r, "connection_id"), body, ifMatch, reqMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDeleteConnection deletes a connection and purges its secret versions.
func (s *Server) handleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Connections != nil, v1.PermConnectionManage)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Connections.Delete(r.Context(), wsID, principal.UserID, pathParam(r, "connection_id"), reqMeta(r)))
}
