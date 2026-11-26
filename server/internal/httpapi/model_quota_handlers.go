package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/modelquota"
)

// handleGetModelUsage returns official model usage for the current rolling window together with
// the policy that caps it.
func (s *Server) handleGetModelUsage(w http.ResponseWriter, r *http.Request) {
	if s.ModelQuotas == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermWorkspaceSettings, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	view, err := s.ModelQuotas.Usage(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

// handleSaveModelQuota replaces the policy and its per-member limits, then returns the usage view
// so the caller sees the limits that now apply.
func (s *Server) handleSaveModelQuota(w http.ResponseWriter, r *http.Request) {
	if s.ModelQuotas == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermWorkspaceSettings, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body modelquota.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID := pathParam(r, "workspace_id")
	if _, err := s.ModelQuotas.Save(r.Context(), workspaceID, principal.UserID, body,
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}); err != nil {
		s.failErr(w, r, err)
		return
	}
	view, err := s.ModelQuotas.Usage(r.Context(), workspaceID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}
