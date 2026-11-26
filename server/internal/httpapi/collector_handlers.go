package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func (s *Server) handleMachineCollector(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	permission := v1.PermInfraRead
	if r.Method == http.MethodPut {
		permission = v1.PermMachineCollector
	}
	if err := s.authorize(r, permission, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ws, id := pathParam(r, "workspace_id"), pathParam(r, "machine_id")
	if r.Method == http.MethodGet {
		out, err := s.Machines.Collector(r.Context(), ws, id)
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, out)
		return
	}
	var body struct {
		Enabled         *bool  `json:"enabled"`
		Engine          string `json:"engine"`
		IntervalSeconds int    `json:"interval_seconds"`
		Revision        *int64 `json:"revision"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if body.Enabled == nil || body.Revision == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "collector_config"}))
		return
	}
	if body.Engine == "" {
		body.Engine = "categraf"
	}
	cfg := v1.CollectorConfig{CollectorSettings: v1.CollectorSettings{Enabled: *body.Enabled, Engine: body.Engine, IntervalSeconds: body.IntervalSeconds}, Revision: *body.Revision}
	principal, _ := principalFrom(r.Context())
	kind, actor := "user", principal.UserID
	if principal.Run != nil {
		kind, actor = "agent", principal.Run.AgentID
	}
	out, err := s.Machines.SaveCollector(r.Context(), ws, id, kind, actor, cfg, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}
