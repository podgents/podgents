package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/release"
)

// This file is the HTTP entry point for releases, rollbacks, failed-target retries,
// and basic operations.
//
// Rules:
//   - Authorization uses unified permission points (app.release.*, app.instance.*,
//     app.logs.read, app.metrics.read), decided server-side; clients add no rules.
//   - A run credential fixes attribution. User-declared attribution must belong to that user.
//   - Results in records come only from real execution evidence; a request body
//     cannot claim success.

func (s *Server) releaseReady(w http.ResponseWriter, r *http.Request) bool {
	if s.Release == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return false
	}
	return true
}

// Resolve before any side effect, including queuing a build or saving configuration.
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

// handleCreateRelease starts a release or rollback. A failed precheck returns 422 precheck_failed
// (listing all missing items); unavailable rollback secrets or targets return their stable error codes.
func (s *Server) handleCreateRelease(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	// The permission point for a rollback depends on the intent in the body, and the run
	// credential digest reads the same bytes: read the body once (same limit as JSON body),
	// then pass it to both decoding and hashing.
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody))
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "request_body_unreadable"}))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var body release.CreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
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
	created, err := s.Release.Create(r.Context(), pathParam(r, "workspace_id"), appID, body,
		actor, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	s.filterHealth(r, &created)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleListReleases(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]release.ReleaseSummary, error) {
		return s.Release.List(r.Context(), pathParam(r, "workspace_id"), appID,
			r.URL.Query().Get("environment_id"), fetch)
	})
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetRelease(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Release.Get(r.Context(), pathParam(r, "workspace_id"), appID, pathParam(r, "release_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	s.filterHealth(r, &item)
	writeJSON(w, http.StatusOK, item)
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
	if !s.releaseReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	registry, err := s.Release.ListEnvironmentServices(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, registry)
}

func (s *Server) handleRetryFailedTargets(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRetryFailed, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	item, err := s.Release.RetryFailed(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "release_id"), actor, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	s.filterHealth(r, &item)
	writeJSON(w, http.StatusAccepted, item)
}

func (s *Server) handleRestartAppInstances(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRestart, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body release.RestartInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	change, err := s.Release.Restart(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), body, actor, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, change)
}

func (s *Server) handleScaleAppReplicas(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppScale, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body release.ScaleInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	change, err := s.Release.Scale(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), body, actor, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, change)
}

func (s *Server) handleListAppChanges(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]release.Change, error) {
		return s.Release.ListChanges(r.Context(), pathParam(r, "workspace_id"), appID, release.ChangeFilter{
			EnvironmentID: r.URL.Query().Get("environment_id"), Limit: fetch,
		})
	})
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleAppInstances returns instance states and resource samples. Missing samples and read failures are marked as such, not filled with zeros.
func (s *Server) handleAppInstances(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	report, err := s.Release.Instances(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), release.InstanceFilter{
			ClusterID: r.URL.Query().Get("cluster_id"),
			State:     r.URL.Query().Get("state"),
			Query:     r.URL.Query().Get("q"),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	// Instance state and resource samples are separate permission points: reading instances
	// does not imply reading metrics (app.metrics.read). Without the metrics permission, keep
	// states, omit values, and do not report "no permission" as "cluster unreadable".
	if !s.can(r, v1.PermAppMetrics, appID) {
		release.StripMetrics(&report)
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, report)
}

// handleAppPodLogs reads instance logs; with follow=true it streams lines over SSE and supports reconnection.
func (s *Server) handleAppPodLogs(w http.ResponseWriter, r *http.Request) {
	if !s.releaseReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppLogs, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	query, err := logQueryFrom(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !query.Follow {
		page, err := s.Release.Logs(r.Context(), pathParam(r, "workspace_id"), appID,
			pathParam(r, "environment_id"), query)
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, page)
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
		// Reconnection: the client sends Last-Event-ID (the previous line's timestamp) to resume.
		query.Since = strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	}
	if query.Since != "" {
		if _, err := time.Parse(time.RFC3339, query.Since); err != nil {
			return release.LogQuery{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "since"})
		}
	}
	return query, nil
}

// streamPodLogs emits instance logs over SSE: each line carries its timestamp as the event ID for resumption.
func (s *Server) streamPodLogs(w http.ResponseWriter, r *http.Request, appID string, query release.LogQuery) {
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
	streamCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	lines := make(chan release.LogLine, 64)
	streamErr := make(chan error, 1)
	go func() {
		streamErr <- s.Release.StreamLogs(streamCtx, pathParam(r, "workspace_id"), appID,
			pathParam(r, "environment_id"), query, func(line release.LogLine) error {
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
						"detail":         err.Error(),
						"retention_note": s.Release.RetentionNote(),
					})
					_ = frame("error", "", string(payload))
					return
				}
				payload, _ := json.Marshal(map[string]any{
					"retention_note": s.Release.RetentionNote(),
					"next_since":     lastSince,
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

// Log stream error classification lives in the release package, where error codes and reason codes are defined together.
