package httpapi

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/monitoring"
)

const maxMetricsWriteBodyBytes = 8 << 20

func monitoringMeta(r *http.Request) monitoring.RequestMeta {
	return monitoring.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}
}

func (s *Server) handleMachineMetricsWrite(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Monitoring != nil && s.Machines != nil) {
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}

	var reader io.Reader = io.LimitReader(r.Body, maxMetricsWriteBodyBytes+1)
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, gzErr := gzip.NewReader(reader)
		if gzErr != nil {
			s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "invalid_gzip_body"})
			return
		}
		defer func() { _ = gz.Close() }()
		reader = io.LimitReader(gz, maxMetricsWriteBodyBytes+1)
	}
	raw, readErr := io.ReadAll(reader)
	if readErr != nil || len(raw) > maxMetricsWriteBodyBytes {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "metrics_body_too_large"})
		return
	}
	var payload struct {
		Samples []monitoring.IngestSample `json:"samples"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "invalid_metrics_payload"})
		return
	}
	authorizedSamples, err := s.Monitoring.AuthorizeMachineSamples(r.Context(), cred.WorkspaceID, cred.MachineID, payload.Samples)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	accepted, err := s.Monitoring.Store().Ingest(r.Context(), cred.WorkspaceID, authorizedSamples)
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}
	s.respondJSON(w, r, http.StatusAccepted, map[string]any{"accepted": accepted})
}

func (s *Server) handleMonitoringOverview(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	out, err := s.Monitoring.Overview(r.Context(), wsID)
	s.respondOK(w, r, out, err)
}

func (s *Server) handleMonitoringPlugins(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead); !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"engine": "categraf", "plugins": monitoring.ListPlugins()})
}

func (s *Server) handleMonitoringSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead)
		if !ok {
			return
		}
		out, err := s.Monitoring.GetSettings(r.Context(), wsID)
		s.respondOK(w, r, out, err)
		return
	}
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermMachineCollector)
	if !ok {
		return
	}
	body, ok := decodeJSON[monitoring.Settings](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	out, err := s.Monitoring.UpdateSettings(r.Context(), wsID, kind, actor, body, monitoringMeta(r))
	s.respondOK(w, r, out, err)
}

func (s *Server) handleMonitoringConfigsList(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	q := r.URL.Query()
	items, err := s.Monitoring.ListConfigs(r.Context(), wsID, q.Get("scope_kind"), q.Get("scope_id"), q.Get("plugin"))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleMonitoringConfigGet(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	item, err := s.Monitoring.GetConfig(r.Context(), wsID, pathParam(r, "config_id"))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleMonitoringConfigCreate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermMachineCollector)
	if !ok {
		return
	}
	body, ok := decodeJSON[monitoring.ConfigInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	created, err := s.Monitoring.CreateConfig(r.Context(), wsID, kind, actor, body, monitoringMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleMonitoringConfigUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermMachineCollector)
	if !ok {
		return
	}
	body, ok := decodeJSON[monitoring.ConfigInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	updated, err := s.Monitoring.UpdateConfig(r.Context(), wsID, pathParam(r, "config_id"), kind, actor, body, monitoringMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleMonitoringConfigDelete(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermMachineCollector)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	err := s.Monitoring.DeleteConfig(r.Context(), wsID, pathParam(r, "config_id"), kind, actor, monitoringMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleMonitoringConfigValidate(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead); !ok {
		return
	}
	body, ok := decodeJSON[monitoring.ConfigInput](s, w, r)
	if !ok {
		return
	}
	interval := body.IntervalSeconds
	if interval == 0 {
		interval = 15
	}
	rendered, err := monitoring.ValidateConfig(body.Plugin, body.Mode, interval, body.Labels, body.FormValues, body.RawTOML)
	if err != nil {
		s.respondJSON(w, r, http.StatusOK, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"valid": true, "rendered_toml": rendered})
}

func (s *Server) handleMonitoringDashboardsList(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Monitoring.ListDashboards(r.Context(), wsID)
	s.respondOK(w, r, items, err)
}

func (s *Server) handleMonitoringDashboardGet(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	item, err := s.Monitoring.GetDashboard(r.Context(), wsID, pathParam(r, "dashboard_id"))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleMonitoringDashboardCreate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermMachineCollector)
	if !ok {
		return
	}
	body, ok := decodeJSON[monitoring.DashboardInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	created, err := s.Monitoring.CreateDashboard(r.Context(), wsID, kind, actor, body, monitoringMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleMonitoringDashboardUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermMachineCollector)
	if !ok {
		return
	}
	body, ok := decodeJSON[monitoring.DashboardInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	updated, err := s.Monitoring.UpdateDashboard(r.Context(), wsID, pathParam(r, "dashboard_id"), kind, actor, body, monitoringMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleMonitoringDashboardDelete(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Monitoring != nil, v1.PermMachineCollector)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	err := s.Monitoring.DeleteDashboard(r.Context(), wsID, pathParam(r, "dashboard_id"), kind, actor, monitoringMeta(r))
	s.respondNoContent(w, r, err)
}
