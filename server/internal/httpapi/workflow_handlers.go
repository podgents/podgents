package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/workflow"
)

// handleListWorkflows returns workspace automation recipes; `work_group_id` narrows the list
// for the work-group automation panel.
func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	// The archived list is a separate view; the default list only carries recipes in use.
	archived := r.URL.Query().Get("archived") == "true"
	items, err := s.Workflows.ListFiltered(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		r.URL.Query().Get("work_group_id"), r.URL.Query().Get("bot_agent_id"), archived)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body workflow.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Workflows.Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Workflows.Get(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleUpdateWorkflow(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body workflow.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Workflows.Update(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), principal.UserID, body, ifMatch)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleArchiveWorkflow archives a recipe or restores it.
//
// Who may archive follows the edit rule: the recipe creator or an administrator.
func (s *Server) handleArchiveWorkflow(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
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
	item, err := s.Workflows.SetArchived(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), principal.UserID, *body.Archived)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Workflows.Delete(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleRunWorkflow queues a manual execution and returns the run immediately.
func (s *Server) handleRunWorkflow(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	run, err := s.Workflows.RunNow(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) handleListWorkflowRuns(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Workflows.ListRuns(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), principal.UserID, 20)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetWorkflowRun(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Workflows.GetRun(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), pathParam(r, "run_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleShadowRun(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body workflow.ShadowRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Workflows.ShadowRun(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), pathParam(r, "run_id"), principal.UserID, body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleDuplicateWorkflow copies a recipe into a new disabled recipe owned by the caller.
func (s *Server) handleDuplicateWorkflow(w http.ResponseWriter, r *http.Request) {
	if s.Workflows == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Workflows.Duplicate(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "workflow_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}
