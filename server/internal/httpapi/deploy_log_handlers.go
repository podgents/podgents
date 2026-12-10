package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/release"
)

func (s *Server) handleListAppGitBranches(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.App.ListGitBranches(r.Context(), pathParam(r, "workspace_id"), appID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleListAppGitCommits(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 50 {
			limit = parsed
		}
	}
	result, err := s.App.ListGitCommits(r.Context(), pathParam(r, "workspace_id"), appID,
		r.URL.Query().Get("branch"), limit)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleCompareAppGitBranches(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.App.CompareGitBranches(r.Context(), pathParam(r, "workspace_id"), appID,
		r.URL.Query().Get("base"), r.URL.Query().Get("head"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleCreateAppDeploy(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRelease, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body app.CreateDeployInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	actor := actorFromRequest(r)
	created, err := s.App.CreateDeploy(r.Context(), pathParam(r, "workspace_id"), appID,
		actor.Kind, actor.ID, actor.RunID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, created)
}

func (s *Server) handleListAppDeploys(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]app.Deploy, error) {
		return s.App.ListDeploys(r.Context(), pathParam(r, "workspace_id"), appID,
			r.URL.Query().Get("environment_id"), fetch)
	})
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetAppDeploy(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.App.GetDeploy(r.Context(), pathParam(r, "workspace_id"), appID, pathParam(r, "deploy_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleResolveAppDeployConflict(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRelease, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body app.ResolveConflictInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	updated, err := s.App.ResolveDeployConflict(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "deploy_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) handleRetryAppDeploy(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRelease, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	created, err := s.App.RetryDeploy(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "deploy_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, created)
}

func (s *Server) handleCancelAppDeploy(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRelease, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	cancelled, err := s.App.CancelDeploy(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "deploy_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, cancelled)
}

// handleSaveAndRestartAppConfig saves the environment config and immediately rolls out
// the newly saved config with the currently running app version.
func (s *Server) handleSaveAndRestartAppConfig(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) || !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppConfigSave, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermAppRelease, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	// Run credentials pass PermAppRelease via agentRouteGuard; verify PermAppConfigSave as well.
	if principal, ok := principalFrom(r.Context()); ok && principal.Run != nil {
		if !s.agentHasPoint(r.Context(), principal.Run, v1.PermAppConfigSave, appID) {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"permission_point": string(v1.PermAppConfigSave),
			}))
			return
		}
	}
	var body struct {
		app.ConfigInput
		AcknowledgeScopeChange bool `json:"acknowledge_scope_change"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	envID := pathParam(r, "environment_id")
	principal, _ := principalFrom(r.Context())

	// Reject unacknowledged scope shrinks before mutating config so save-and-restart never leaves
	// a half-applied config version when scope reduction confirmation is missing.
	if !body.AcknowledgeScopeChange && body.ClusterIDs != nil {
		if shrinks, exiting, sErr := s.Release.WouldShrinkEffectiveScope(r.Context(), workspaceID, appID, envID, *body.ClusterIDs); sErr != nil {
			s.failErr(w, r, sErr)
			return
		} else if shrinks {
			s.failErr(w, r, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":         "scope_change_acknowledgement_required",
				"exited_targets": exiting,
			}))
			return
		}
	}

	saved, err := s.App.SaveConfig(r.Context(), workspaceID, appID, envID, principal.UserID, body.ConfigInput, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}

	versionID := saved.AppVersionID
	if versionID == "" {
		activeID, activeErr := s.Release.ActiveAppVersionID(r.Context(), workspaceID, appID, envID)
		if activeErr != nil {
			s.failErr(w, r, activeErr)
			return
		}
		versionID = activeID
	}
	if versionID == "" {
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, map[string]any{
			"config":  saved,
			"release": nil,
		})
		return
	}

	rel, err := s.Release.Create(r.Context(), workspaceID, appID, release.CreateInput{
		EnvironmentID:          envID,
		AppVersionID:           versionID,
		AppConfigVersion:       saved.ConfigVersion,
		Intent:                 "deploy",
		ReplicaChoice:          "config",
		AcknowledgeScopeChange: body.AcknowledgeScopeChange,
		OverrideAppVersion:     true,
	}, actorFromRequest(r), requestMeta(r))
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			details := make(map[string]any, len(apiErr.Details)+1)
			for k, v := range apiErr.Details {
				details[k] = v
			}
			details["config_version"] = saved.ConfigVersion
			err = v1.NewAPIError(apiErr.Code, details)
		}
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"config":  saved,
		"release": rel,
	})
}

func (s *Server) logStoreReady(w http.ResponseWriter, r *http.Request) bool {
	if s.LogStore == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return false
	}
	return true
}

func (s *Server) handleQueryWorkspaceLogs(w http.ResponseWriter, r *http.Request) {
	if !s.logStoreReady(w, r) {
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	if _, err := uuid.Parse(workspaceID); err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "workspace_id"}))
		return
	}
	values := r.URL.Query()
	source := strings.TrimSpace(values.Get("source"))
	resourceID := strings.TrimSpace(values.Get("resource_id"))
	if resourceID != "" {
		if _, err := uuid.Parse(resourceID); err != nil {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "resource_id"}))
			return
		}
	}
	// Enforce per-app authorization when querying app logs, and restrict unscoped cross-app queries to admins.
	if resourceID != "" && (source == "" || source == "app") {
		if err := s.authorize(r, v1.PermAppLogs, resourceID); err != nil {
			s.failErr(w, r, err)
			return
		}
	} else {
		if membership, ok := membershipFrom(r); ok && membership.Role == v1.RoleMember {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"permission_point": string(v1.PermAppLogs),
				"reason":           "resource_id_required_for_member",
			}))
			return
		}
		if err := s.authorize(r, v1.PermAppLogs, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	query, follow, err := parseUnifiedLogQuery(workspaceID, source,
		resourceID, values.Get("environment_id"), r)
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
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleQueryAppEnvironmentLogs(w http.ResponseWriter, r *http.Request) {
	if !s.logStoreReady(w, r) {
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	appID := pathParam(r, "app_id")
	envID := pathParam(r, "environment_id")
	if _, err := uuid.Parse(workspaceID); err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "workspace_id"}))
		return
	}
	if _, err := uuid.Parse(appID); err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "app_id"}))
		return
	}
	if _, err := uuid.Parse(envID); err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "environment_id"}))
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
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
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
	if _, err := uuid.Parse(strings.TrimSpace(workspaceID)); err != nil {
		return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "workspace_id"})
	}
	resID := strings.TrimSpace(resourceID)
	if resID != "" {
		if _, err := uuid.Parse(resID); err != nil {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "resource_id"})
		}
	}
	envID := strings.TrimSpace(environmentID)
	if envID != "" {
		if _, err := uuid.Parse(envID); err != nil {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "environment_id"})
		}
	}
	clusterID := strings.TrimSpace(values.Get("cluster_id"))
	if clusterID != "" {
		if _, err := uuid.Parse(clusterID); err != nil {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "cluster_id"})
		}
	}
	q := logstore.Query{
		WorkspaceID:   strings.TrimSpace(workspaceID),
		Source:        strings.TrimSpace(source),
		ResourceID:    resID,
		EnvironmentID: envID,
		ClusterID:     clusterID,
		Instance:      strings.TrimSpace(values.Get("instance")),
		Container:     strings.TrimSpace(values.Get("container")),
		Level:         strings.TrimSpace(values.Get("level")),
		Keyword:       strings.TrimSpace(values.Get("q")),
	}
	if q.Keyword == "" {
		q.Keyword = strings.TrimSpace(values.Get("keyword"))
	}
	if raw := strings.TrimSpace(values.Get("from")); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "from"})
		}
		utc := parsed.UTC()
		q.From = &utc
	}
	if raw := strings.TrimSpace(values.Get("to")); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "to"})
		}
		utc := parsed.UTC()
		q.To = &utc
	}
	if raw := strings.TrimSpace(values.Get("before_ts")); raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return logstore.Query{}, false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "before_ts"})
		}
		utc := parsed.UTC()
		q.BeforeTS = &utc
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
	follow := values.Get("follow") == "true"
	return q, follow, nil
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

	if hasResumeCursor {
		if !catchUp() {
			return
		}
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
			if !ok {
				return
			}
			if !writeEntry(entry) {
				return
			}
		}
	}
}
