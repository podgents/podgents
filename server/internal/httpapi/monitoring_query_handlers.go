package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/monitoring"
)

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
	if !s.ready(w, r, s.Monitoring != nil) {
		return
	}
	q := r.URL.Query()
	targetKind, targetID := strings.TrimSpace(q.Get("target_kind")), strings.TrimSpace(q.Get("target_id"))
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
	s.respondJSON(w, r, http.StatusOK, items)
}

func (s *Server) handleMonitoringLabelsList(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Monitoring != nil) {
		return
	}
	q := r.URL.Query()
	targetKind, targetID := strings.TrimSpace(q.Get("target_kind")), strings.TrimSpace(q.Get("target_id"))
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
	s.respondJSON(w, r, http.StatusOK, items)
}

func (s *Server) handleMonitoringQuery(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Monitoring != nil) {
		return
	}
	q := r.URL.Query()
	metric := strings.TrimSpace(q.Get("metric"))
	if metric == "" {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "metric"}))
		return
	}
	targetIDs := append(append([]string(nil), q["target_id"]...), q["target_ids"]...)
	clusterIDs := append(append([]string(nil), q["cluster_id"]...), q["cluster_ids"]...)
	targetKinds, err := s.authorizeMonitoringTargetRead(r, q["target_kind"], targetIDs, clusterIDs)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var labelIn map[string][]string
	for _, raw := range q["label"] {
		k, v, ok := strings.Cut(raw, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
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
	if secs, err := strconv.Atoi(strings.TrimSpace(q.Get("step"))); err == nil && secs > 0 {
		req.StepSeconds = secs
	}
	if rawLimit := firstNonEmpty(q.Get("limit"), q.Get("series_limit")); rawLimit != "" {
		if lim, err := strconv.Atoi(strings.TrimSpace(rawLimit)); err == nil && lim > 0 {
			req.Limit = min(lim, 500)
		}
	}
	out, err := s.Monitoring.Store().QueryRange(r.Context(), req)
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}
	s.respondJSON(w, r, http.StatusOK, out)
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
