package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/release"
)

func (s *Server) releaseReady(w http.ResponseWriter, r *http.Request) bool {
	return s.ready(w, r, s.Release != nil)
}

func (s *Server) releaseActor(w http.ResponseWriter, r *http.Request) (release.Actor, bool) {
	principal, _ := principalFrom(r.Context())
	actor := release.Actor{Kind: "user", ID: principal.UserID, UserID: principal.UserID}
	agentID := strings.TrimSpace(r.Header.Get("X-PodGents-Agent-Id"))
	runID := strings.TrimSpace(r.Header.Get("X-PodGents-Run-Id"))
	if run := principal.Run; run != nil {
		if (agentID != "" && agentID != run.AgentID) || (runID != "" && runID != run.RunID) {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "run_attribution_mismatch"}))
			return release.Actor{}, false
		}
		return release.Actor{Kind: "agent", ID: run.AgentID, RunID: run.RunID, UserID: run.OriginUserID}, true
	}
	if agentID != "" || runID != "" {
		if !s.releaseReady(w, r) {
			return release.Actor{}, false
		}
		actor.Kind, actor.ID, actor.RunID = "agent", agentID, runID
		validated, err := s.Release.ResolveActor(r.Context(), pathParam(r, "workspace_id"), actor)
		if err != nil {
			s.failErr(w, r, err)
			return release.Actor{}, false
		}
		return validated, true
	}
	return actor, true
}

// handleCreateRelease starts a release or rollback after checking intent-specific authorization.
func (s *Server) handleCreateRelease(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody))
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "request_body_unreadable"}))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	body, ok := decodeJSON[release.CreateInput](s, w, r)
	if !ok {
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	point := v1.PermAppRelease
	if strings.TrimSpace(body.Intent) == "rollback" {
		point = v1.PermAppRollback
	}
	if err := s.authorize(r, point, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	created, err := s.Release.Create(r.Context(), pathParam(r, "workspace_id"), appID, body, actor, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.filterHealth(r, &created)
	s.respondJSON(w, r, http.StatusCreated, created)
}

func (s *Server) handleListReleases(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]release.ReleaseSummary, error) {
		return s.Release.List(r.Context(), wsID, appID, r.URL.Query().Get("environment_id"), fetch)
	})
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, items)
}

func (s *Server) handleGetRelease(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	item, err := s.Release.Get(r.Context(), wsID, appID, pathParam(r, "release_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.filterHealth(r, &item)
	s.respondJSON(w, r, http.StatusOK, item)
}

func (s *Server) filterHealth(r *http.Request, item *release.Release) {
	if h := item.HealthReceipt; h != nil {
		if !s.can(r, v1.PermAppMetrics, item.AppID) {
			h.Metrics = nil
		}
		if !s.can(r, v1.PermAppLogs, item.AppID) {
			h.Logs = nil
		}
		if !s.can(r, v1.PermAppRollback, item.AppID) {
			h.RollbackID = ""
		}
	}
}

func (s *Server) handleListEnvironmentServices(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Release != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	registry, err := s.Release.ListEnvironmentServices(r.Context(), wsID, pathParam(r, "environment_id"))
	s.respondOK(w, r, registry, err)
}

func (s *Server) handleRetryFailedTargets(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppRetryFailed, appID)
	if !ok {
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	item, err := s.Release.RetryFailed(r.Context(), wsID, appID, pathParam(r, "release_id"), actor, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.filterHealth(r, &item)
	s.respondJSON(w, r, http.StatusAccepted, item)
}

func (s *Server) handleRestartAppInstances(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppRestart, appID)
	if !ok {
		return
	}
	body, ok := decodeJSON[release.RestartInput](s, w, r)
	if !ok {
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	change, err := s.Release.Restart(r.Context(), wsID, appID, pathParam(r, "environment_id"), body, actor, requestMeta(r))
	s.respondOK(w, r, change, err)
}

func (s *Server) handleScaleAppReplicas(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppScale, appID)
	if !ok {
		return
	}
	body, ok := decodeJSON[release.ScaleInput](s, w, r)
	if !ok {
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	change, err := s.Release.Scale(r.Context(), wsID, appID, pathParam(r, "environment_id"), body, actor, requestMeta(r))
	s.respondOK(w, r, change, err)
}

func (s *Server) handleListAppChanges(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]release.Change, error) {
		return s.Release.ListChanges(r.Context(), wsID, appID, release.ChangeFilter{
			EnvironmentID: r.URL.Query().Get("environment_id"), Limit: fetch,
		})
	})
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, items)
}

// handleAppInstances returns instance states and optional resource samples gated by PermAppMetrics.
func (s *Server) handleAppInstances(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	report, err := s.Release.Instances(r.Context(), wsID, appID, pathParam(r, "environment_id"), release.InstanceFilter{
		ClusterID: r.URL.Query().Get("cluster_id"),
		State:     r.URL.Query().Get("state"),
		Query:     r.URL.Query().Get("q"),
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.can(r, v1.PermAppMetrics, appID) {
		release.StripMetrics(&report)
	}
	s.respondJSON(w, r, http.StatusOK, report)
}

// handleAppPodLogs reads instance logs or streams them over SSE when follow=true.
func (s *Server) handleAppPodLogs(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Release != nil, v1.PermAppLogs, appID)
	if !ok {
		return
	}
	query, err := logQueryFrom(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !query.Follow {
		page, err := s.Release.Logs(r.Context(), wsID, appID, pathParam(r, "environment_id"), query)
		s.respondOK(w, r, page, err)
		return
	}
	s.streamPodLogs(w, r, appID, query)
}

func logQueryFrom(r *http.Request) (release.LogQuery, error) {
	values := r.URL.Query()
	query := release.LogQuery{
		ClusterID: values.Get("cluster_id"),
		Pod:       pathParam(r, "pod"),
		Container: values.Get("container"),
		Keyword:   values.Get("keyword"),
		Since:     values.Get("since"),
		Follow:    values.Get("follow") == "true",
	}
	if tail := values.Get("tail"); tail != "" {
		parsed, err := strconv.Atoi(tail)
		if err != nil || parsed < 0 || parsed > 5000 {
			return release.LogQuery{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tail"})
		}
		query.Tail = parsed
	}
	if query.Since == "" {
		query.Since = strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	}
	if query.Since != "" {
		if _, err := time.Parse(time.RFC3339, query.Since); err != nil {
			return release.LogQuery{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "since"})
		}
	}
	return query, nil
}

// streamPodLogs emits instance logs over SSE using timestamps as event IDs for resumption.
func (s *Server) streamPodLogs(w http.ResponseWriter, r *http.Request, appID string, query release.LogQuery) {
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
	frame := func(event, id, payload string) error {
		var builder strings.Builder
		if event != "" {
			builder.WriteString("event: " + event + "\n")
		}
		if id != "" {
			builder.WriteString("id: " + id + "\n")
		}
		builder.WriteString("data: " + payload + "\n\n")
		if _, err := w.Write([]byte(builder.String())); err != nil {
			return err
		}
		return controller.Flush()
	}
	streamCtx := r.Context()
	workspaceID, environmentID := pathParam(r, "workspace_id"), pathParam(r, "environment_id")
	lines := make(chan release.LogLine, 64)
	streamErr := make(chan error, 1)
	go func() {
		streamErr <- s.Release.StreamLogs(streamCtx, workspaceID, appID, environmentID, query, func(line release.LogLine) error {
			select {
			case lines <- line:
				return nil
			case <-streamCtx.Done():
				return streamCtx.Err()
			}
		})
		close(lines)
	}()
	heartbeat := time.NewTicker(s.Config.EffectiveEventStreamHeartbeat())
	defer heartbeat.Stop()
	lastSince := query.Since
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
		case line, open := <-lines:
			if !open {
				if err := <-streamErr; err != nil {
					reason, code, retryable := release.ClassifyLogStreamError(err)
					payload, _ := json.Marshal(map[string]any{
						"reason": reason, "code": string(code), "retryable": retryable,
						"detail": err.Error(), "retention_note": s.Release.RetentionNote(),
					})
					_ = frame("error", "", string(payload))
					return
				}
				payload, _ := json.Marshal(map[string]any{
					"retention_note": s.Release.RetentionNote(), "next_since": lastSince,
				})
				_ = frame("eof", "", string(payload))
				return
			}
			if line.Timestamp != "" {
				lastSince = line.Timestamp
			}
			payload, err := json.Marshal(line)
			if err != nil {
				continue
			}
			if err := frame("line", line.Timestamp, string(payload)); err != nil {
				return
			}
		}
	}
}
