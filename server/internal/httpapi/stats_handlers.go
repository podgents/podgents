package httpapi

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelquota"
	"github.com/podgents/podgents/server/internal/stats"
)

// HTTP entry points for stats, localization, and export.
//
// Rules:
//   - Time windows accept only absolute UTC ranges [from, to); changing language or timezone
//     does not change the filter scope, only bucketing and display.
//   - Visibility follows existing rules: private topics count participants only; members
//     filter delivery and resource stats by direct app grants.
//   - Missing data returns null with a stable reason code, never 0; zero denominators return
//     null rather than 0%.
//   - CSV column names are always machine keys; language and timezone are declared per row,
//     and values and times keep their standard formats.

func (s *Server) statsReady(w http.ResponseWriter, r *http.Request) bool {
	if s.Stats == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return false
	}
	return true
}

// statsScope authorizes stats reads and returns the workspace ID and visibility scope.
func (s *Server) statsScope(r *http.Request) (string, stats.Viewer, error) {
	if err := s.authorize(r, v1.PermStatsRead, ""); err != nil {
		return "", stats.Viewer{}, err
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		return "", stats.Viewer{}, v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return "", stats.Viewer{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	viewer := stats.Viewer{
		UserID:  principal.UserID,
		AllApps: membership.Role == v1.RoleSuperAdmin || membership.Role == v1.RoleAdmin,
		AppIDs:  append([]string(nil), membership.AppIDs...),
	}
	return membership.WorkspaceID, viewer, nil
}

// parseStatsFilter parses the absolute time window and dimension filters, returning invalid_argument on bad input.
func parseStatsFilter(r *http.Request) (stats.Filter, error) {
	query := r.URL.Query()
	from, err := parseAbsoluteTime(query.Get("from"), "from")
	if err != nil {
		return stats.Filter{}, err
	}
	to, err := parseAbsoluteTime(query.Get("to"), "to")
	if err != nil {
		return stats.Filter{}, err
	}
	filter := stats.Filter{From: from, To: to}
	if value, err := optionalUUID(query.Get("project_id"), "project_id"); err != nil {
		return stats.Filter{}, err
	} else {
		filter.ProjectID = value
	}
	if value, err := optionalUUID(query.Get("topic_id"), "topic_id"); err != nil {
		return stats.Filter{}, err
	} else {
		filter.TopicID = value
	}
	if value, err := optionalUUID(query.Get("agent_id"), "agent_id"); err != nil {
		return stats.Filter{}, err
	} else {
		filter.AgentID = value
	}
	if value, err := optionalUUID(query.Get("app_id"), "app_id"); err != nil {
		return stats.Filter{}, err
	} else {
		filter.AppID = value
	}
	if value, err := optionalUUID(query.Get("environment_id"), "environment_id"); err != nil {
		return stats.Filter{}, err
	} else {
		filter.EnvironmentID = value
	}
	tool := strings.TrimSpace(query.Get("tool"))
	if !stats.IsKnownTool(tool) {
		return stats.Filter{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tool", "reason": "unsupported"})
	}
	filter.Tool = tool
	return filter, nil
}

// parseAbsoluteTime accepts only absolute times with a timezone; local-time strings are
// rejected to avoid filter drift between what looks like the same instant.
func parseAbsoluteTime(raw, field string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": "required"})
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": "invalid_time"})
	}
	return parsed.UTC(), nil
}

func optionalUUID(raw, field string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if _, err := uuid.Parse(value); err != nil {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": "invalid_uuid"})
	}
	return value, nil
}

// parseDisplayTimezone parses the display timezone; nil means the caller uses the user's personal timezone.
func parseDisplayTimezone(raw string) (*time.Location, error) {
	value := strings.TrimSpace(raw)
	if value == "" || strings.EqualFold(value, "local") {
		return nil, nil
	}
	loc, err := time.LoadLocation(value)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tz", "reason": "unknown_timezone"})
	}
	return loc, nil
}

func (s *Server) handleStatsOverview(w http.ResponseWriter, r *http.Request) {
	if !s.statsReady(w, r) {
		return
	}
	workspaceID, viewer, err := s.statsScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	filter, err := parseStatsFilter(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	overview, err := s.Stats.Overview(r.Context(), workspaceID, viewer, filter)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleStatsTimeSeries(w http.ResponseWriter, r *http.Request) {
	if !s.statsReady(w, r) {
		return
	}
	workspaceID, viewer, err := s.statsScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	filter, err := parseStatsFilter(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	unit, err := stats.ParseBucketUnit(r.URL.Query().Get("bucket"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	loc, err := parseDisplayTimezone(r.URL.Query().Get("tz"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if loc == nil {
		loc = s.Stats.DefaultTimezone(r.Context(), viewer.UserID)
	}
	series, err := s.Stats.TimeSeries(r.Context(), workspaceID, viewer, filter, unit, loc)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, series)
}

func (s *Server) handleStatsBreakdown(w http.ResponseWriter, r *http.Request) {
	if !s.statsReady(w, r) {
		return
	}
	workspaceID, viewer, err := s.statsScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	filter, err := parseStatsFilter(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	dimension, err := stats.ParseBreakdownDimension(r.URL.Query().Get("dimension"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	breakdown, err := s.Stats.Breakdown(r.Context(), workspaceID, viewer, filter, dimension)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, breakdown)
}

func (s *Server) handleStatsRuns(w http.ResponseWriter, r *http.Request) {
	if !s.statsReady(w, r) {
		return
	}
	workspaceID, viewer, err := s.statsScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	filter, err := parseStatsFilter(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	limit, err := parseStatsLimit(r, 50)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	page, err := s.Stats.Runs(r.Context(), workspaceID, viewer, filter, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleStatsReleases(w http.ResponseWriter, r *http.Request) {
	if !s.statsReady(w, r) {
		return
	}
	workspaceID, viewer, err := s.statsScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	filter, err := parseStatsFilter(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	limit, err := parseStatsLimit(r, 50)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	page, err := s.Stats.Releases(r.Context(), workspaceID, viewer, filter, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, page)
}

// handleStatsExport exports CSV; language and timezone affect display columns only, not values or filtering.
func (s *Server) handleStatsExport(w http.ResponseWriter, r *http.Request) {
	if !s.statsReady(w, r) {
		return
	}
	workspaceID, viewer, err := s.statsScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	query := r.URL.Query()
	// Export supports CSV only; reject other formats explicitly instead of returning mismatched content.
	if format := strings.TrimSpace(query.Get("format")); format != "" && format != "csv" {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument,
			map[string]any{"field": "format", "reason": "unsupported"}))
		return
	}
	dataset, err := stats.ParseExportDataset(query.Get("dataset"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	filter, err := parseStatsFilter(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	loc, err := parseDisplayTimezone(query.Get("tz"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if loc == nil {
		loc = s.Stats.DefaultTimezone(r.Context(), viewer.UserID)
	}
	dimension := stats.DimensionAgent
	if raw := query.Get("dimension"); raw != "" {
		if dimension, err = stats.ParseBreakdownDimension(raw); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	unit, err := stats.ParseBucketUnit(query.Get("bucket"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	// Unsupported explicit languages fall back to English and are reported via X-PodGents-I18n-Missing.
	requestedLanguage := strings.TrimSpace(query.Get("lang"))
	language := stats.ResolveLanguage(requestedLanguage, r.Header.Get("Accept-Language"))
	missingLabels := []string{}
	if requestedLanguage != "" && stats.NormalizeLanguage(requestedLanguage) != language {
		missingLabels = append(missingLabels, "language@"+requestedLanguage)
	}

	// Buffer before sending: the CSV row limit is 5000, and buffering yields reliable headers,
	// a correct error status, and all-or-nothing output rather than a truncated success.
	buffer := &bytes.Buffer{}
	result, err := s.Stats.Export(r.Context(), buffer, workspaceID, viewer, stats.ExportRequest{
		Filter: filter, Dataset: dataset, Dimension: dimension, Unit: unit,
		Timezone: loc, Language: language,
	})
	if err != nil {
		s.Logger.Error("stats_export_failed", "error", err, "dataset", string(dataset),
			"request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
		s.failErr(w, r, err)
		return
	}
	missingLabels = append(missingLabels, result.Labels.MissingKeys()...)
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\"podgents-stats-"+
		string(dataset)+"-"+filter.From.Format("20060102T150405Z")+"-"+filter.To.Format("20060102T150405Z")+".csv\"")
	w.Header().Set("X-PodGents-Display-Language", language)
	w.Header().Set("X-PodGents-Display-Timezone", loc.String())
	w.Header().Set("X-PodGents-Export-Rows", strconv.Itoa(result.Rows))
	if result.Truncated {
		// Declare truncation explicitly so a truncated file is not mistaken for a complete export.
		w.Header().Set("X-PodGents-Export-Truncated", "true")
	}
	if len(missingLabels) > 0 {
		missing := dedupeStrings(missingLabels)
		w.Header().Set("X-PodGents-I18n-Missing", strings.Join(missing, ","))
		s.Logger.Warn("stats_label_missing", "keys", missing, "language", result.Labels.Language(),
			"request_id", requestID(r.Context()))
	}
	w.Header().Set("Content-Length", strconv.Itoa(buffer.Len()))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(buffer.Bytes()); err != nil {
		s.Logger.Warn("stats_export_write_failed", "error", err, "request_id", requestID(r.Context()))
	}
}

// dedupeStrings removes duplicates while preserving order for the missing-translation header.
func dedupeStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func parseStatsLimit(r *http.Request, fallback int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 || parsed > 200 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "limit"})
	}
	return parsed, nil
}

func (s *Server) handleStatsQuotas(w http.ResponseWriter, r *http.Request) {
	if !s.statsReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermStatsRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	var modelUsage *modelquota.UsageView
	if s.ModelQuotas != nil && s.can(r, v1.PermWorkspaceSettings, "") {
		if view, err := s.ModelQuotas.Usage(r.Context(), workspaceID); err == nil {
			modelUsage = &view
		}
	}
	overview, err := s.Stats.Quotas(r.Context(), workspaceID, modelUsage)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, overview)
}
