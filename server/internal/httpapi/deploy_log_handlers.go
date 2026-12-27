package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/logstore"
)

func (s *Server) logStoreReady(w http.ResponseWriter, r *http.Request) bool {
	return s.ready(w, r, s.LogStore != nil)
}

func validateOptionalUUID(field, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if _, err := uuid.Parse(trimmed); err != nil {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field})
	}
	return trimmed, nil
}

func validateRequiredUUID(field, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if _, err := uuid.Parse(trimmed); err != nil {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field})
	}
	return trimmed, nil
}

func (s *Server) handleQueryWorkspaceLogs(w http.ResponseWriter, r *http.Request) {
	if !s.logStoreReady(w, r) {
		return
	}
	workspaceID, err := validateRequiredUUID("workspace_id", pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	values := r.URL.Query()
	source := strings.TrimSpace(values.Get("source"))
	resourceID, err := validateOptionalUUID("resource_id", values.Get("resource_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	appID := ""
	if source == "" || source == "app" {
		appID = resourceID
	}
	if err := s.authorize(r, v1.PermAppLogs, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	query, follow, err := parseUnifiedLogQuery(workspaceID, source, resourceID, values.Get("environment_id"), r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if follow {
		s.streamUnifiedLogs(w, r, query)
		return
	}
	page, err := s.LogStore.Query(r.Context(), query)
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}
	s.respondJSON(w, r, http.StatusOK, page)
}

func (s *Server) handleQueryAppEnvironmentLogs(w http.ResponseWriter, r *http.Request) {
	if !s.logStoreReady(w, r) {
		return
	}
	workspaceID, err := validateRequiredUUID("workspace_id", pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	appID, err := validateRequiredUUID("app_id", pathParam(r, "app_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	envID, err := validateRequiredUUID("environment_id", pathParam(r, "environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermAppLogs, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	query, follow, err := parseUnifiedLogQuery(workspaceID, "app", appID, envID, r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if follow {
		s.streamUnifiedLogs(w, r, query)
		return
	}
	page, err := s.LogStore.Query(r.Context(), query)
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}
	since := time.Now().UTC().AddDate(0, 0, -page.RetentionDays)
	instances, _ := s.LogStore.ListInstances(r.Context(), workspaceID, "app", appID, envID, since)
	if instances == nil {
		instances = []string{}
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{
		"items":          page.Items,
		"has_more":       page.HasMore,
		"next_before_ts": page.NextBeforeTS,
		"next_before_id": page.NextBeforeID,
		"retention_days": page.RetentionDays,
		"instances":      instances,
	})
}

func parseUnifiedLogQuery(workspaceID, source, resourceID, environmentID string, r *http.Request) (logstore.Query, bool, error) {
	values := r.URL.Query()
	wsID, err := validateRequiredUUID("workspace_id", workspaceID)
	if err != nil {
		return logstore.Query{}, false, err
	}
	resID, err := validateOptionalUUID("resource_id", resourceID)
	if err != nil {
		return logstore.Query{}, false, err
	}
	envID, err := validateOptionalUUID("environment_id", environmentID)
	if err != nil {
		return logstore.Query{}, false, err
	}
	clusterID, err := validateOptionalUUID("cluster_id", values.Get("cluster_id"))
	if err != nil {
		return logstore.Query{}, false, err
	}
	q := logstore.Query{
		WorkspaceID:   wsID,
		Source:        strings.TrimSpace(source),
		ResourceID:    resID,
		EnvironmentID: envID,
		ClusterID:     clusterID,
		Instance:      strings.TrimSpace(values.Get("instance")),
		Container:     strings.TrimSpace(values.Get("container")),
		Level:         strings.TrimSpace(values.Get("level")),
		Keyword:       firstNonEmpty(strings.TrimSpace(values.Get("q")), strings.TrimSpace(values.Get("keyword"))),
	}
	if q.From, err = parseOptionalQueryTime(values.Get("from"), time.RFC3339, "from"); err != nil {
		return logstore.Query{}, false, err
	}
	if q.To, err = parseOptionalQueryTime(values.Get("to"), time.RFC3339, "to"); err != nil {
		return logstore.Query{}, false, err
	}
	if q.BeforeTS, err = parseOptionalQueryTime(values.Get("before_ts"), time.RFC3339Nano, "before_ts"); err != nil {
		return logstore.Query{}, false, err
	}
	if raw := strings.TrimSpace(values.Get("before_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "before_id"})
		}
		q.BeforeID = &parsed
	}
	if raw := strings.TrimSpace(values.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 1000 {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "limit"})
		}
		q.Limit = parsed
	}
	return q, values.Get("follow") == "true", nil
}

func parseOptionalQueryTime(raw, layout, field string) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := time.Parse(layout, trimmed)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field})
	}
	utc := parsed.UTC()
	return &utc, nil
}

const unifiedLogPollInterval = 500 * time.Millisecond

func parseLogStreamCursor(raw string) (time.Time, int64, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, 0, false
	}
	if tsPart, idPart, ok := strings.Cut(trimmed, "|"); ok {
		ts, tsErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(tsPart))
		id, idErr := strconv.ParseInt(strings.TrimSpace(idPart), 10, 64)
		if tsErr == nil && idErr == nil && id >= 0 {
			return ts.UTC().Truncate(time.Microsecond), id, true
		}
	}
	if ts, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return ts.UTC().Truncate(time.Microsecond), 0, true
	}
	return time.Time{}, 0, false
}

func (s *Server) streamUnifiedLogs(w http.ResponseWriter, r *http.Request, q logstore.Query) {
	r, finish := s.streamRequest(w, r)
	defer finish()

	if !supportsStreaming(w) {
		s.fail(w, r, codeUnsupported, map[string]any{
			"reason":       v1.DetailsReasonStreamingUnsupported,
			"operation_id": operationID(r),
		})
		return
	}
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusOK)

	// Subscribe before reading the initial cursor so local writes are never missed.
	ch, unsubscribe := s.LogStore.Subscribe(logstore.StreamFilter{
		WorkspaceID:   q.WorkspaceID,
		Source:        q.Source,
		ResourceID:    q.ResourceID,
		EnvironmentID: q.EnvironmentID,
		ClusterID:     q.ClusterID,
		Instance:      q.Instance,
		Container:     q.Container,
		Level:         q.Level,
		Keyword:       q.Keyword,
	})
	defer unsubscribe()

	lastTS, lastID, hasResumeCursor := parseLogStreamCursor(r.Header.Get("Last-Event-ID"))
	if !hasResumeCursor {
		seedQ := q
		seedQ.BeforeTS = nil
		seedQ.BeforeID = nil
		seedQ.Limit = 1
		if page, err := s.LogStore.Query(r.Context(), seedQ); err == nil {
			if len(page.Items) > 0 {
				latest := page.Items[len(page.Items)-1]
				lastTS = latest.TS.UTC().Truncate(time.Microsecond)
				lastID = latest.ID
			}
		} else {
			lastTS = time.Now().UTC().Truncate(time.Microsecond)
			lastID = 0
		}
	}

	writeEntry := func(entry logstore.Entry) bool {
		entryTS := entry.TS.UTC().Truncate(time.Microsecond)
		if entryTS.Before(lastTS) || (entryTS.Equal(lastTS) && entry.ID <= lastID) {
			return true
		}
		payload, err := json.Marshal(entry)
		if err != nil {
			return true
		}
		eventID := entryTS.Format(time.RFC3339Nano) + "|" + strconv.FormatInt(entry.ID, 10)
		frame := "event: entry\nid: " + eventID + "\ndata: " + string(payload) + "\n\n"
		if _, err := w.Write([]byte(frame)); err != nil {
			return false
		}
		if err := controller.Flush(); err != nil {
			return false
		}
		lastTS = entryTS
		lastID = entry.ID
		return true
	}

	pollQuery := q
	pollQuery.BeforeTS = nil
	pollQuery.BeforeID = nil
	pollQuery.Limit = 200
	catchUp := func() bool {
		entries, err := s.LogStore.QueryAfter(r.Context(), pollQuery, lastTS, lastID)
		if err != nil {
			return true
		}
		for _, entry := range entries {
			if !writeEntry(entry) {
				return false
			}
		}
		return true
	}

	heartbeat := time.NewTicker(s.Config.EffectiveEventStreamHeartbeat())
	defer heartbeat.Stop()

	pollTicker := time.NewTicker(unifiedLogPollInterval)
	defer pollTicker.Stop()

	_, _ = w.Write([]byte(": connected\n\n"))
	_ = controller.Flush()

	if hasResumeCursor && !catchUp() {
		return
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := w.Write([]byte(": keep-alive\n\n")); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
		case <-pollTicker.C:
			if !catchUp() {
				return
			}
		case entry, ok := <-ch:
			if !ok || !writeEntry(entry) {
				return
			}
		}
	}
}
