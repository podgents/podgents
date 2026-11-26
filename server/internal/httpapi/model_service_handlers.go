package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/modelcfg"
)

// handleGetModelService returns the workspace model endpoint used by the official runtime.
// The API key is never returned, only whether it is configured.
func (s *Server) handleGetModelService(w http.ResponseWriter, r *http.Request) {
	if s.ModelServices == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	view, err := s.ModelServices.Get(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

// handleSaveModelService stores the endpoint, catalog and (optionally) a new key.
func (s *Server) handleSaveModelService(w http.ResponseWriter, r *http.Request) {
	if s.ModelServices == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermWorkspaceSettings, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body modelcfg.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	view, err := s.ModelServices.Save(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body,
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

// handleTestModelService checks the endpoint and returns the models it reports, using the values
// from the form (and the stored key when the form leaves it empty).
func (s *Server) handleTestModelService(w http.ResponseWriter, r *http.Request) {
	if s.ModelServices == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermWorkspaceSettings, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body modelcfg.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	models, err := s.ModelServices.Probe(r.Context(), pathParam(r, "workspace_id"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "models": models})
}
