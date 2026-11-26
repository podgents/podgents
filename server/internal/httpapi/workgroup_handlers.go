package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// handleListWorkGroups returns the workspace work groups; member availability is computed per viewer.
func (s *Server) handleListWorkGroups(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	// The archived list is a separate view; the default list only carries groups in use.
	archived := r.URL.Query().Get("archived") == "true"
	items, err := s.Topics.Groups().List(r.Context(), pathParam(r, "workspace_id"), principal.UserID, archived)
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

// handleCreateWorkGroup creates a work group; roster members must be agents in the same workspace currently usable by the creator.
func (s *Server) handleCreateWorkGroup(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topic.GroupWrite
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Groups().Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleGetWorkGroup returns the work group configuration.
func (s *Server) handleGetWorkGroup(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Groups().Get(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "group_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleUpdateWorkGroup fully replaces the work group configuration; existing topics keep their creation-time snapshot.
func (s *Server) handleUpdateWorkGroup(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body topic.GroupWrite
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Groups().Update(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "group_id"), principal.UserID, body, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDeleteWorkGroup soft-deletes the work group; existing topics are not modified.
func (s *Server) handleDeleteWorkGroup(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Topics.Groups().Delete(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "group_id"), principal.UserID, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleArchiveWorkGroup archives a work group or restores it.
//
// Who may archive follows the edit rule: the group creator or an administrator.
func (s *Server) handleArchiveWorkGroup(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body struct {
		Archived *bool `json:"archived"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if body.Archived == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "archived"}))
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Groups().SetArchived(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "group_id"), principal.UserID, *body.Archived, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDuplicateWorkGroup copies a work group into a new group owned by the caller.
func (s *Server) handleDuplicateWorkGroup(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Groups().Duplicate(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "group_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}
