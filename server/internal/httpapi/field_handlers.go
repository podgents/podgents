package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/field"
)

// handleListFields returns workspace custom field definitions.
func (s *Server) handleListFields(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Fields != nil, "")
	if !ok {
		return
	}
	items, err := s.Fields.List(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

// handleCreateField creates a custom field definition.
func (s *Server) handleCreateField(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Fields != nil, v1.PermFieldDefine)
	if !ok {
		return
	}
	body, ok := decodeJSON[field.Write](s, w, r)
	if !ok {
		return
	}
	item, err := s.Fields.Create(r.Context(), wsID, principal.UserID, body, reqMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleUpdateField updates a field definition while keeping existing snapshots intact.
func (s *Server) handleUpdateField(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Fields != nil, v1.PermFieldDefine)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[field.Update](s, w, r)
	if !ok {
		return
	}
	item, err := s.Fields.Update(r.Context(), wsID, principal.UserID, pathParam(r, "field_id"), body, ifMatch, reqMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDeleteField soft-deletes a field definition while keeping existing snapshots.
func (s *Server) handleDeleteField(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Fields != nil, v1.PermFieldDefine)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Fields.Delete(r.Context(), wsID, principal.UserID, pathParam(r, "field_id"), reqMeta(r)))
}
