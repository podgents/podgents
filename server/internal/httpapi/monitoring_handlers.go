package httpapi

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/monitoring"
)

const maxMetricsWriteBodyBytes = 8 << 20

// handleMachineMetricsWrite accepts metric batches pushed by an enrolled daemon using its machine token.
func (s *Server) handleMachineMetricsWrite(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil || s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return
	}
	cred, err := s.Machines.Authenticate(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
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
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": accepted})
}

func (s *Server) handleMonitoringOverview(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.Monitoring.Overview(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMonitoringPlugins(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"engine":  "categraf",
		"plugins": monitoring.ListPlugins(),
	})
}

func (s *Server) handleMonitoringSettings(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ws := pathParam(r, "workspace_id")
	if r.Method == http.MethodGet {
		if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		out, err := s.Monitoring.GetSettings(r.Context(), ws)
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, out)
		return
	}
	if err := s.authorize(r, v1.PermMachineCollector, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body monitoring.Settings
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	out, err := s.Monitoring.UpdateSettings(r.Context(), ws, kind, actor, body, monitoring.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMonitoringConfigsList(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	items, err := s.Monitoring.ListConfigs(r.Context(), pathParam(r, "workspace_id"), q.Get("scope_kind"), q.Get("scope_id"), q.Get("plugin"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleMonitoringConfigGet(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Monitoring.GetConfig(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "config_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleMonitoringConfigCreate(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineCollector, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body monitoring.ConfigInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	created, err := s.Monitoring.CreateConfig(r.Context(), pathParam(r, "workspace_id"), kind, actor, body, monitoring.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleMonitoringConfigUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineCollector, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body monitoring.ConfigInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	updated, err := s.Monitoring.UpdateConfig(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "config_id"), kind, actor, body, monitoring.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleMonitoringConfigDelete(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineCollector, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	if err := s.Monitoring.DeleteConfig(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "config_id"), kind, actor, monitoring.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMonitoringConfigValidate(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body monitoring.ConfigInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	interval := body.IntervalSeconds
	if interval == 0 {
		interval = 15
	}
	rendered, err := monitoring.ValidateConfig(body.Plugin, body.Mode, interval, body.Labels, body.FormValues, body.RawTOML)
	if err != nil {
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"valid": true, "rendered_toml": rendered})
}

// authorizeMonitoringTargetRead allows callers with infra.read unconditionally, and allows
// callers with app.metrics.read or app.read to query only their authorized app/container targets.
func (s *Server) authorizeMonitoringTargetRead(r *http.Request, targetKinds, targetIDs, clusterIDs []string) ([]string, error) {
	if s.can(r, v1.PermInfraRead, "") {
		return targetKinds, nil
	}
	for _, cid := range clusterIDs {
		if strings.TrimSpace(cid) != "" {
			return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
		}
	}
	cleanKinds := make([]string, 0, len(targetKinds))
	for _, raw := range targetKinds {
		for _, part := range strings.Split(raw, ",") {
			if k := strings.ToLower(strings.TrimSpace(part)); k != "" {
				if k != "app" && k != "container" {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
				}
				cleanKinds = append(cleanKinds, k)
			}
		}
	}
	cleanIDs := make([]string, 0, len(targetIDs))
	for _, raw := range targetIDs {
		for _, part := range strings.Split(raw, ",") {
			if id := strings.TrimSpace(part); id != "" {
				cleanIDs = append(cleanIDs, id)
			}
		}
	}
	if len(cleanIDs) == 0 {
		return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
	}
	for _, appID := range cleanIDs {
		if !s.can(r, v1.PermAppMetrics, appID) && !s.can(r, v1.PermAppRead, appID) {
			return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermAppMetrics)})
		}
	}
	if len(cleanKinds) == 0 {
		cleanKinds = []string{"app"}
	}
	return cleanKinds, nil
}

func (s *Server) handleMonitoringMetricsList(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	targetKind := strings.TrimSpace(q.Get("target_kind"))
	targetID := strings.TrimSpace(q.Get("target_id"))
	allowedKinds, err := s.authorizeMonitoringTargetRead(r, []string{targetKind}, []string{targetID}, nil)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if targetKind == "" && len(allowedKinds) > 0 {
		targetKind = allowedKinds[0]
	}
	if targetKind == "container" {
		targetKind = "app"
	}
	items, err := s.Monitoring.Store().ListMetrics(r.Context(), pathParam(r, "workspace_id"), targetKind, targetID, q.Get("q"))
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleMonitoringLabelsList(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	targetKind := strings.TrimSpace(q.Get("target_kind"))
	targetID := strings.TrimSpace(q.Get("target_id"))
	allowedKinds, err := s.authorizeMonitoringTargetRead(r, []string{targetKind}, []string{targetID}, nil)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if targetKind == "" && len(allowedKinds) > 0 {
		targetKind = allowedKinds[0]
	}
	items, err := s.Monitoring.Store().ListLabels(r.Context(), pathParam(r, "workspace_id"), q.Get("metric"), targetKind, targetID)
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleMonitoringQuery(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	metric := strings.TrimSpace(q.Get("metric"))
	if metric == "" {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "metric"}))
		return
	}
	targetIDs := make([]string, 0, len(q["target_id"])+len(q["target_ids"]))
	targetIDs = append(targetIDs, q["target_id"]...)
	targetIDs = append(targetIDs, q["target_ids"]...)
	clusterIDs := make([]string, 0, len(q["cluster_id"])+len(q["cluster_ids"]))
	clusterIDs = append(clusterIDs, q["cluster_id"]...)
	clusterIDs = append(clusterIDs, q["cluster_ids"]...)
	targetKinds, err := s.authorizeMonitoringTargetRead(r, q["target_kind"], targetIDs, clusterIDs)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var labelIn map[string][]string
	for _, raw := range q["label"] {
		k, v, ok := strings.Cut(raw, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		if labelIn == nil {
			labelIn = make(map[string][]string)
		}
		labelIn[k] = append(labelIn[k], v)
	}
	req := monitoring.QueryRequest{
		WorkspaceID: pathParam(r, "workspace_id"),
		MetricName:  metric,
		TargetKinds: targetKinds,
		TargetIDs:   targetIDs,
		ClusterIDs:  clusterIDs,
		Plugin:      strings.TrimSpace(q.Get("plugin")),
		LabelIn:     labelIn,
		Aggregation: strings.TrimSpace(q.Get("agg")),
	}
	if rawFrom := strings.TrimSpace(q.Get("from")); rawFrom != "" {
		if parsed, err := parseQueryTime(rawFrom); err == nil {
			req.From = parsed
		}
	}
	if rawTo := strings.TrimSpace(q.Get("to")); rawTo != "" {
		if parsed, err := parseQueryTime(rawTo); err == nil {
			req.To = parsed
		}
	}
	if rawStep := strings.TrimSpace(q.Get("step")); rawStep != "" {
		if secs, err := strconv.Atoi(rawStep); err == nil && secs > 0 {
			req.StepSeconds = secs
		}
	}
	rawLimit := strings.TrimSpace(q.Get("limit"))
	if rawLimit == "" {
		rawLimit = strings.TrimSpace(q.Get("series_limit"))
	}
	if rawLimit != "" {
		if lim, err := strconv.Atoi(rawLimit); err == nil && lim > 0 {
			if lim > 500 {
				lim = 500
			}
			req.Limit = lim
		}
	}
	out, err := s.Monitoring.Store().QueryRange(r.Context(), req)
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMonitoringDashboardsList(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Monitoring.ListDashboards(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleMonitoringDashboardGet(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Monitoring.GetDashboard(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "dashboard_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleMonitoringDashboardCreate(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineCollector, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body monitoring.DashboardInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	created, err := s.Monitoring.CreateDashboard(r.Context(), pathParam(r, "workspace_id"), kind, actor, body, monitoring.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleMonitoringDashboardUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineCollector, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body monitoring.DashboardInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	updated, err := s.Monitoring.UpdateDashboard(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "dashboard_id"), kind, actor, body, monitoring.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleMonitoringDashboardDelete(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineCollector, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	if err := s.Monitoring.DeleteDashboard(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "dashboard_id"), kind, actor, monitoring.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func actorIdentity(r *http.Request) (string, string) {
	principal, _ := principalFrom(r.Context())
	if principal.Run != nil {
		return "agent", principal.Run.AgentID
	}
	return "user", principal.UserID
}

func parseQueryTime(raw string) (time.Time, error) {
	if ms, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if ms > 1e12 {
			return time.UnixMilli(ms).UTC(), nil
		}
		return time.Unix(ms, 0).UTC(), nil
	}
	return time.Parse(time.RFC3339, raw)
}
