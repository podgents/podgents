package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// handleListProjects returns workspace projects with their linked app IDs and visible topics.
func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectRead)
	if !ok {
		return
	}
	items, err := s.Topics.Projects().List(r.Context(), wsID, principal.UserID, r.URL.Query().Get("archived") == "true")
	respondPaged(s, w, r, items, err)
}

// handleListWorkspaceLinks returns the public link candidates recorded for the workspace.
func (s *Server) handleListWorkspaceLinks(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectRead)
	if !ok {
		return
	}
	items, err := s.Topics.Projects().ListLinks(r.Context(), wsID, principal.UserID)
	s.respondOK(w, r, items, err)
}

// handleCreateProject creates a project.
func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.ProjectWrite](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().Create(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleGetProject returns project details: description, linked apps, and visible topics.
func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectRead)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().Get(r.Context(), wsID, pathParam(r, "project_id"), principal.UserID)
	s.respondOK(w, r, item, err)
}

// handleUpdateProject updates project properties and optionally replaces linked apps atomically.
func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.ProjectWrite](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().Update(r.Context(), wsID, pathParam(r, "project_id"), principal.UserID, body, ifMatch, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleArchiveProject archives a project or restores it.
func (s *Server) handleArchiveProject(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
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
	item, err := s.Topics.Projects().SetArchived(r.Context(), wsID, pathParam(r, "project_id"), principal.UserID, *body.Archived, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDeleteProject deletes the project link without removing linked apps or topics.
func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Topics.Projects().Delete(r.Context(), wsID, pathParam(r, "project_id"), principal.UserID, requestMeta(r)))
}

// handleLinkProjectApp links an app to a project.
func (s *Server) handleLinkProjectApp(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().LinkApp(r.Context(), wsID, pathParam(r, "project_id"), pathParam(r, "app_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleUnlinkProjectApp unlinks an app from a project.
func (s *Server) handleUnlinkProjectApp(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().UnlinkApp(r.Context(), wsID, pathParam(r, "project_id"), pathParam(r, "app_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, item, err)
}
