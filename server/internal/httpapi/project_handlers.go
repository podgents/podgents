package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// handleListProjects returns workspace projects with their linked app IDs and visible topics.
func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	// The archived list is a separate view; the default list only carries projects in use.
	archived := r.URL.Query().Get("archived") == "true"
	items, err := s.Topics.Projects().List(r.Context(), pathParam(r, "workspace_id"), principal.UserID, archived)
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

// handleListWorkspaceLinks returns the public link candidates recorded for the workspace.
func (s *Server) handleListWorkspaceLinks(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Topics.Projects().ListLinks(r.Context(), pathParam(r, "workspace_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleCreateProject creates a project.
func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body topic.ProjectWrite
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Projects().Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleGetProject returns project details: description, linked apps, and visible topics.
func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Projects().Get(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "project_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleUpdateProject updates project properties and optionally replaces linked apps atomically.
func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body topic.ProjectWrite
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Projects().Update(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "project_id"), principal.UserID, body, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleArchiveProject archives a project or restores it; linked apps and topics are untouched.
func (s *Server) handleArchiveProject(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		s.failErr(w, r, err)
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
	item, err := s.Topics.Projects().SetArchived(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "project_id"), principal.UserID, *body.Archived, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDeleteProject deletes the project link; the actual apps and topics are kept.
func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Topics.Projects().Delete(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "project_id"), principal.UserID, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleLinkProjectApp links an app; the app catalog checks existence and authorization.
func (s *Server) handleLinkProjectApp(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Projects().LinkApp(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "project_id"), pathParam(r, "app_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleUnlinkProjectApp removes the link; the app itself is not deleted or reset.
func (s *Server) handleUnlinkProjectApp(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Projects().UnlinkApp(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "project_id"), pathParam(r, "app_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}
