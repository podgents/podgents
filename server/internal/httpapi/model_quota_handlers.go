package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelquota"
)

// handleGetModelUsage returns official model usage for the current rolling window and its policy.
func (s *Server) handleGetModelUsage(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.ModelQuotas != nil, v1.PermWorkspaceSettings)
	if !ok {
		return
	}
	view, err := s.ModelQuotas.Usage(r.Context(), wsID)
	s.respondOK(w, r, view, err)
}

// handleSaveModelQuota replaces the policy and per-member limits, then returns the updated usage view.
func (s *Server) handleSaveModelQuota(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.ModelQuotas != nil, v1.PermWorkspaceSettings)
	if !ok {
		return
	}
	body, ok := decodeJSON[modelquota.Write](s, w, r)
	if !ok {
		return
	}
	if _, err := s.ModelQuotas.Save(r.Context(), wsID, principal.UserID, body, reqMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	view, err := s.ModelQuotas.Usage(r.Context(), wsID)
	s.respondOK(w, r, view, err)
}
