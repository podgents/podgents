package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// handleListProjects returns workspace projects with linked apps, members, task counts, and visible topics.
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

// handleCreateProject creates a project and optionally provisions its Lead Room.
func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.ProjectWrite](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().CreateWithActor(r.Context(), wsID, topicActor(principal), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleGetProject returns project details: brief, lead configuration, team roster, task counts, apps, and topics.
func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectRead)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().Get(r.Context(), wsID, pathParam(r, "project_id"), principal.UserID)
	s.respondOK(w, r, item, err)
}

// handleUpdateProject updates project properties, lead settings, team roster, and apps atomically.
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
	item, err := s.Topics.Projects().UpdateWithActor(r.Context(), wsID, pathParam(r, "project_id"), topicActor(principal), body, ifMatch, requestMeta(r))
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

// handleDeleteProject deletes the project link without removing linked apps or standard topics.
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

// handleListProjectTasks returns project tasks with dependency readiness and active run indicators.
func (s *Server) handleListProjectTasks(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectRead)
	if !ok {
		return
	}
	q := r.URL.Query()
	opts := topic.ProjectTaskListOptions{
		Status:     q.Get("status"),
		Priority:   q.Get("priority"),
		AssigneeID: q.Get("assignee_id"),
	}
	if raw := q.Get("ready"); raw == "true" || raw == "false" {
		val := raw == "true"
		opts.Ready = &val
	}
	items, err := s.Topics.Projects().ListTasks(r.Context(), wsID, pathParam(r, "project_id"), principal.UserID, opts)
	respondPaged(s, w, r, items, err)
}

// handleCreateProjectTask creates a new project task with optional dependencies.
func (s *Server) handleCreateProjectTask(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.ProjectTaskWrite](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().CreateTask(r.Context(), wsID, pathParam(r, "project_id"), topicActor(principal), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleGetProjectTask returns one project task.
func (s *Server) handleGetProjectTask(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectRead)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().GetTask(r.Context(), wsID, pathParam(r, "project_id"), pathParam(r, "task_id"), principal.UserID)
	s.respondOK(w, r, item, err)
}

// handleUpdateProjectTask modifies a project task's attributes, status, or dependencies.
func (s *Server) handleUpdateProjectTask(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.ProjectTaskPatch](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().UpdateTask(r.Context(), wsID, pathParam(r, "project_id"), pathParam(r, "task_id"), topicActor(principal), body, ifMatch, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDeleteProjectTask soft-deletes a project task.
func (s *Server) handleDeleteProjectTask(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Topics.Projects().DeleteTask(r.Context(), wsID, pathParam(r, "project_id"), pathParam(r, "task_id"), topicActor(principal), requestMeta(r)))
}

// handleDispatchProjectTask dispatches a task to its isolated project_task execution topic.
func (s *Server) handleDispatchProjectTask(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	body, ok := decodeOptionalJSON[topic.ProjectTaskDispatch](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().DispatchTask(r.Context(), wsID, pathParam(r, "project_id"), pathParam(r, "task_id"), topicActor(principal), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDispatchReadyProjectTasks dispatches ready todo tasks up to the project's concurrency limit.
func (s *Server) handleDispatchReadyProjectTasks(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermProjectManage)
	if !ok {
		return
	}
	res, err := s.Topics.Projects().DispatchReadyTasks(r.Context(), wsID, pathParam(r, "project_id"), topicActor(principal), requestMeta(r))
	s.respondOK(w, r, res, err)
}

// handleReportProjectTask records progress, deliverables, or blockers from an assigned agent or reviewer.
func (s *Server) handleReportProjectTask(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, v1.PermTopicMessage)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.ProjectTaskReport](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.Projects().ReportTask(r.Context(), wsID, pathParam(r, "project_id"), pathParam(r, "task_id"), topicActor(principal), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}
