package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// handleListWorkGroups returns the workspace work groups.
func (s *Server) handleListWorkGroups(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	items, err := s.Topics.Groups().List(r.Context(), wsID, principal.UserID, r.URL.Query().Get("archived") == "true")
	respondPaged(s, w, r, items, err)
}

// handleCreateWorkGroup creates a work group.
func (s *Server) handleCreateWorkGroup(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.GroupWrite](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Groups().Create(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleGetWorkGroup returns the work group configuration.
func (s *Server) handleGetWorkGroup(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.Groups().Get(r.Context(), wsID, pathParam(r, "group_id"), principal.UserID)
	s.respondOK(w, r, item, err)
}

// handleUpdateWorkGroup replaces the work group configuration.
func (s *Server) handleUpdateWorkGroup(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.GroupWrite](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Groups().Update(r.Context(), wsID, pathParam(r, "group_id"), principal.UserID, body, ifMatch, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDeleteWorkGroup soft-deletes the work group.
func (s *Server) handleDeleteWorkGroup(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Topics.Groups().Delete(r.Context(), wsID, pathParam(r, "group_id"), principal.UserID, requestMeta(r)))
}

// handleArchiveWorkGroup archives a work group or restores it.
func (s *Server) handleArchiveWorkGroup(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	type archiveBody struct {
		Archived *bool `json:"archived"`
	}
	body, ok := decodeJSON[archiveBody](s, w, r)
	if !ok {
		return
	}
	if body.Archived == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "archived"}))
		return
	}
	item, err := s.Topics.Groups().SetArchived(r.Context(), wsID, pathParam(r, "group_id"), principal.UserID, *body.Archived, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDuplicateWorkGroup copies a work group into a new group owned by the caller.
func (s *Server) handleDuplicateWorkGroup(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.Groups().Duplicate(r.Context(), wsID, pathParam(r, "group_id"), principal.UserID, requestMeta(r))
	s.respondCreated(w, r, item, err)
}
