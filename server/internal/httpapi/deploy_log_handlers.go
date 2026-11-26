package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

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
	var body app.ConfigInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	envID := pathParam(r, "environment_id")
	principal, _ := principalFrom(r.Context())

	saved, err := s.App.SaveConfig(r.Context(), workspaceID, appID, envID, principal.UserID, body, requestMeta(r))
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
		EnvironmentID:      envID,
		AppVersionID:       versionID,
		AppConfigVersion:   saved.ConfigVersion,
		Intent:             "deploy",
		ReplicaChoice:      "config",
		OverrideAppVersion: true,
	}, actorFromRequest(r), requestMeta(r))
	if err != nil {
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
	values := r.URL.Query()
	source := strings.TrimSpace(values.Get("source"))
	resourceID := strings.TrimSpace(values.Get("resource_id"))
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
	q := logstore.Query{
		WorkspaceID:   workspaceID,
		Source:        strings.TrimSpace(source),
		ResourceID:    strings.TrimSpace(resourceID),
		EnvironmentID: strings.TrimSpace(environmentID),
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

	ch, unsubscribe := s.LogStore.Subscribe(logstore.StreamFilter{
		WorkspaceID:   q.WorkspaceID,
		Source:        q.Source,
		ResourceID:    q.ResourceID,
		EnvironmentID: q.EnvironmentID,
		Instance:      q.Instance,
		Container:     q.Container,
		Level:         q.Level,
		Keyword:       q.Keyword,
	})
	defer unsubscribe()

	heartbeat := time.NewTicker(s.Config.EffectiveEventStreamHeartbeat())
	defer heartbeat.Stop()

	_, _ = w.Write([]byte(": connected\n\n"))
	_ = controller.Flush()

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
		case entry, ok := <-ch:
			if !ok {
				return
			}
			payload, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			frame := "event: entry\nid: " + entry.TS.Format(time.RFC3339Nano) + "\ndata: " + string(payload) + "\n\n"
			if _, err := w.Write([]byte(frame)); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
		}
	}
}
