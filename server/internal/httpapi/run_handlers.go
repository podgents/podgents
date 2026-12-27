package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/topic"
)

type runDetail struct {
	run.Run
	Artifacts     []app.Build    `json:"artifacts"`
	ResultMessage *topic.Message `json:"result_message,omitempty"`
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Runs != nil) {
		return
	}
	principal, _ := principalFrom(r.Context())
	wsID := pathParam(r, "workspace_id")
	item, err := s.Runs.Get(r.Context(), wsID, pathParam(r, "run_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	artifacts, err := s.runArtifacts(r, wsID, item.ID, principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	detail := runDetail{Run: item, Artifacts: artifacts}
	if s.Topics != nil && item.ResultMessageID != "" {
		if reply, err := s.Topics.GetMessage(r.Context(), wsID, item.TopicID, item.ResultMessageID, principal.UserID); err == nil {
			detail.ResultMessage = &reply
		}
	}
	s.respondJSON(w, r, http.StatusOK, detail)
}

func (s *Server) runArtifacts(r *http.Request, wsID, runID, viewerID string) ([]app.Build, error) {
	if s.App == nil {
		return []app.Build{}, nil
	}
	apps, err := s.App.List(r.Context(), wsID, viewerID)
	if err != nil {
		return nil, err
	}
	visible := make([]string, 0, len(apps))
	for _, item := range apps {
		visible = append(visible, item.ID)
	}
	return s.App.ListBuildsByOriginRun(r.Context(), wsID, runID, visible, 50)
}

func (s *Server) handleListTopicRuns(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Runs != nil) {
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Runs.ListTopicRuns(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), principal.UserID, queryLimit(r.URL.Query().Get("limit")), r.URL.Query().Get("before_id"))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Runs != nil, v1.PermTopicMessage)
	if !ok {
		return
	}
	runID := pathParam(r, "run_id")
	_, settled, err := s.Runs.Cancel(r.Context(), wsID, runID, principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	detail, err := s.Runs.Get(r.Context(), wsID, runID, principal.UserID)
	s.respondOK(w, r, map[string]any{"run": detail, "settled": settled}, err)
}

func (s *Server) handleRetryRun(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Runs != nil, v1.PermTopicMessage)
	if !ok {
		return
	}
	runID := pathParam(r, "run_id")
	if _, err := s.Runs.Retry(r.Context(), wsID, runID, principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	}
	detail, err := s.Runs.Get(r.Context(), wsID, runID, principal.UserID)
	s.respondOK(w, r, map[string]any{"run": detail}, err)
}

func (s *Server) handleCancelTopic(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Runs != nil, v1.PermTopicMessage)
	if !ok {
		return
	}
	err := s.Runs.CancelTopic(r.Context(), wsID, pathParam(r, "topic_id"), principal.UserID)
	s.respondOK(w, r, map[string]any{"cancel_requested": true}, err)
}

func (s *Server) handleRunLogs(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Runs != nil, v1.PermTopicMessage)
	if !ok {
		return
	}
	query := r.URL.Query()
	after, _ := strconv.ParseInt(query.Get("after"), 10, 64)
	tail := query.Get("tail") == "1" || query.Get("tail") == "true"
	limit, _ := strconv.Atoi(query.Get("limit"))
	page, err := s.Runs.Logs(r.Context(), wsID, pathParam(r, "run_id"), principal.UserID, after, tail, limit)
	s.respondOK(w, r, page, err)
}

const logStreamReplayMax = 2000

func (s *Server) handleStreamRunLogs(w http.ResponseWriter, r *http.Request) {
	r, finish := s.streamRequest(w, r)
	defer finish()

	wsID, principal, ok := s.guard(w, r, s.Runs != nil, v1.PermTopicMessage)
	if !ok {
		return
	}
	runID := pathParam(r, "run_id")
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if after < 0 {
		after = 0
	}
	if !supportsStreaming(w) {
		s.fail(w, r, codeUnsupported, map[string]any{
			"reason": v1.DetailsReasonStreamingUnsupported, "operation_id": operationID(r),
		})
		return
	}
	if err := s.Runs.CanViewLogs(r.Context(), wsID, runID, principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	}
	stream := s.Runs.LogStreams()
	if stream == nil {
		s.fail(w, r, codeInternal, map[string]any{"reason": "log_stream_unavailable"})
		return
	}
	controller := http.NewResponseController(w)
	subscription := stream.Subscribe(runID)
	defer stream.Unsubscribe(subscription)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	if err := controller.Flush(); err != nil {
		return
	}

	writeChunk := func(chunk v1.RunLogChunk) error {
		data, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: chunk\nid: %d\ndata: %s\n\n", chunk.ID, data); err != nil {
			return err
		}
		return controller.Flush()
	}
	writeFrame := func(frame string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame, data); err != nil {
			return err
		}
		return controller.Flush()
	}

	lastSent := after
	if after > 0 {
		for {
			page, err := s.Runs.Logs(r.Context(), wsID, runID, principal.UserID, lastSent, false, 500)
			if err != nil {
				s.failErr(w, r, err)
				return
			}
			for _, chunk := range page.Items {
				if chunk.ID <= lastSent {
					continue
				}
				if err := writeChunk(chunk); err != nil {
					return
				}
				lastSent = chunk.ID
			}
			if !page.HasMore || len(page.Items) == 0 {
				break
			}
			if lastSent-after >= logStreamReplayMax {
				_ = writeFrame("stream.reset", map[string]any{"reason": "cursor_expired"})
				return
			}
		}
	}

	heartbeat := s.Config.EffectiveEventStreamHeartbeat()
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case chunk, open := <-subscription.Chunks:
			if !open {
				return
			}
			if chunk.ID <= lastSent {
				continue
			}
			if err := writeChunk(chunk); err != nil {
				return
			}
			lastSent = chunk.ID
			if subscription.Overflowed() {
				_ = writeFrame("stream.reset", map[string]any{"reason": "subscriber_overflow"})
				return
			}
		case <-ticker.C:
			if err := writeFrame("heartbeat", map[string]any{"last_id": lastSent}); err != nil {
				return
			}
		}
	}
}
