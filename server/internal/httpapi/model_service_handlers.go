package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
)

// handleGetModelService returns the workspace model endpoint used by the official runtime.
func (s *Server) handleGetModelService(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.ModelServices != nil, "")
	if !ok {
		return
	}
	view, err := s.ModelServices.Get(r.Context(), wsID)
	s.respondOK(w, r, view, err)
}

// handleSaveModelService stores the endpoint, catalog, and optional API key.
func (s *Server) handleSaveModelService(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.ModelServices != nil, v1.PermWorkspaceSettings)
	if !ok {
		return
	}
	body, ok := decodeJSON[modelcfg.Write](s, w, r)
	if !ok {
		return
	}
	view, err := s.ModelServices.Save(r.Context(), wsID, principal.UserID, body, reqMeta(r))
	s.respondOK(w, r, view, err)
}

// handleTestModelService probes the model endpoint and returns discovered models.
func (s *Server) handleTestModelService(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.ModelServices != nil, v1.PermWorkspaceSettings)
	if !ok {
		return
	}
	body, ok := decodeJSON[modelcfg.Write](s, w, r)
	if !ok {
		return
	}
	models, err := s.ModelServices.Probe(r.Context(), wsID, body)
	s.respondOK(w, r, map[string]any{"ok": true, "models": models}, err)
}
