package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func (s *Server) handleMachineCollector(w http.ResponseWriter, r *http.Request) {
	permission := v1.PermInfraRead
	if r.Method == http.MethodPut {
		permission = v1.PermMachineCollector
	}
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, permission)
	if !ok {
		return
	}
	id := pathParam(r, "machine_id")
	if r.Method == http.MethodGet {
		out, err := s.Machines.Collector(r.Context(), wsID, id)
		s.respondOK(w, r, out, err)
		return
	}
	type collectorBody struct {
		Enabled         *bool  `json:"enabled"`
		Engine          string `json:"engine"`
		IntervalSeconds int    `json:"interval_seconds"`
		Revision        *int64 `json:"revision"`
	}
	body, ok := decodeJSON[collectorBody](s, w, r)
	if !ok {
		return
	}
	if body.Enabled == nil || body.Revision == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "collector_config"}))
		return
	}
	if body.Engine == "" {
		body.Engine = "categraf"
	}
	cfg := v1.CollectorConfig{
		CollectorSettings: v1.CollectorSettings{Enabled: *body.Enabled, Engine: body.Engine, IntervalSeconds: body.IntervalSeconds},
		Revision:          *body.Revision,
	}
	kind, actor := vdesktopActor(principal)
	out, err := s.Machines.SaveCollector(r.Context(), wsID, id, kind, actor, cfg, requestMeta(r))
	s.respondOK(w, r, out, err)
}
