package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/identity"
)

// handleListFields returns workspace custom field definitions (readable by members).
func (s *Server) handleListFields(w http.ResponseWriter, r *http.Request) {
	if s.Fields == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Fields.List(r.Context(), pathParam(r, "workspace_id"))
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

// handleCreateField creates a field definition; superadmin/admin only.
func (s *Server) handleCreateField(w http.ResponseWriter, r *http.Request) {
	if s.Fields == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermFieldDefine, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body field.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Fields.Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body,
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleUpdateField updates a definition; existing values stay as snapshots and are not rewritten.
func (s *Server) handleUpdateField(w http.ResponseWriter, r *http.Request) {
	if s.Fields == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermFieldDefine, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body field.Update
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Fields.Update(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "field_id"), body, ifMatch,
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDeleteField soft-deletes a definition; existing values and snapshots are kept.
func (s *Server) handleDeleteField(w http.ResponseWriter, r *http.Request) {
	if s.Fields == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermFieldDefine, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Fields.Delete(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "field_id"),
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}
