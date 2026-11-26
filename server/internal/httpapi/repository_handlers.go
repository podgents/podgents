package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// handleListRepositories returns the workspace-level repository catalog and per-machine cache summaries.
// Repositories are registered automatically when an Agent clones; this endpoint is read-only and does not modify the local cache.
func (s *Server) handleListRepositories(w http.ResponseWriter, r *http.Request) {
	if s.Repositories == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermRepoRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Repositories.List(r.Context(), pathParam(r, "workspace_id"))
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
