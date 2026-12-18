package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/workflow"
)

// handleListWorkflows returns workspace automation recipes.
func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	q := r.URL.Query()
	items, err := s.Workflows.ListFiltered(r.Context(), wsID, principal.UserID,
		q.Get("work_group_id"), q.Get("bot_agent_id"), q.Get("archived") == "true")
	s.respondOK(w, r, items, err)
}

func (s *Server) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[workflow.Write](s, w, r)
	if !ok {
		return
	}
	item, err := s.Workflows.Create(r.Context(), wsID, principal.UserID, body)
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	item, err := s.Workflows.Get(r.Context(), wsID, pathParam(r, "workflow_id"), principal.UserID)
	s.respondOK(w, r, item, err)
}

func (s *Server) handleUpdateWorkflow(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[workflow.Write](s, w, r)
	if !ok {
		return
	}
	item, err := s.Workflows.Update(r.Context(), wsID, pathParam(r, "workflow_id"), principal.UserID, body, ifMatch)
	s.respondOK(w, r, item, err)
}

// handleArchiveWorkflow archives a recipe or restores it.
func (s *Server) handleArchiveWorkflow(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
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
	item, err := s.Workflows.SetArchived(r.Context(), wsID, pathParam(r, "workflow_id"), principal.UserID, *body.Archived)
	s.respondOK(w, r, item, err)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Workflows.Delete(r.Context(), wsID, pathParam(r, "workflow_id"), principal.UserID))
}

// handleRunWorkflow queues a manual execution and returns the run immediately.
func (s *Server) handleRunWorkflow(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	run, err := s.Workflows.RunNow(r.Context(), wsID, pathParam(r, "workflow_id"), principal.UserID)
	s.respondAccepted(w, r, run, err)
}

func (s *Server) handleListWorkflowRuns(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	items, err := s.Workflows.ListRuns(r.Context(), wsID, pathParam(r, "workflow_id"), principal.UserID, 20)
	s.respondOK(w, r, items, err)
}

func (s *Server) handleGetWorkflowRun(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	item, err := s.Workflows.GetRun(r.Context(), wsID, pathParam(r, "workflow_id"), pathParam(r, "run_id"), principal.UserID)
	s.respondOK(w, r, item, err)
}

func (s *Server) handleShadowRun(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[workflow.ShadowRequest](s, w, r)
	if !ok {
		return
	}
	result, err := s.Workflows.ShadowRun(r.Context(), wsID, pathParam(r, "workflow_id"), pathParam(r, "run_id"), principal.UserID, body)
	s.respondOK(w, r, result, err)
}

// handleDuplicateWorkflow copies a recipe into a new disabled recipe owned by the caller.
func (s *Server) handleDuplicateWorkflow(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Workflows != nil, "")
	if !ok {
		return
	}
	item, err := s.Workflows.Duplicate(r.Context(), wsID, pathParam(r, "workflow_id"), principal.UserID)
	s.respondCreated(w, r, item, err)
}
