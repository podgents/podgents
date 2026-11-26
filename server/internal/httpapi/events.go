package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// supportsStreaming walks the Unwrap chain to determine whether the underlying
// ResponseWriter supports per-frame flushing. Middleware wrappers do not
// implement http.Flusher (otherwise every transport would appear to support
// streaming), so the real underlying implementation must be inspected.
func supportsStreaming(w http.ResponseWriter) bool {
	for {
		if _, ok := w.(http.Flusher); ok {
			return true
		}
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		next := unwrapper.Unwrap()
		if next == nil || next == w {
			return false
		}
		w = next
	}
}

// parseCursor parses the after_sequence query parameter or the SSE
// Last-Event-ID, defaulting to 0 (replay from the start).
func parseCursor(r *http.Request) (int64, bool) {
	raw := r.URL.Query().Get("after_sequence")
	if raw == "" {
		raw = r.Header.Get("Last-Event-ID")
	}
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, false
	}
	return value, true
}

func parseLimit(r *http.Request, max int) (int, bool) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 50, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 || value > max {
		return 0, false
	}
	return value, true
}

// handleListEvents replays events by cursor. It uses the same cursor semantics
// as the live stream so clients can realign after reconnecting.
func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	workspaceID := chi.URLParam(r, "workspace_id")
	after, ok := parseCursor(r)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "after_sequence"})
		return
	}
	limit, ok := parseLimit(r, s.Config.Limits.EventReplayMax)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "limit"})
		return
	}
	if s.Journal == nil {
		s.fail(w, r, codeInternal, map[string]any{"reason": "journal_unavailable"})
		return
	}
	items, err := s.Journal.EventsAfter(r.Context(), workspaceID, after, limit)
	if err != nil {
		s.Logger.Error("list_events_failed", "request_id", requestID(r.Context()), "workspace_id", workspaceID)
		s.fail(w, r, codeInternal, nil)
		return
	}
	latest, err := s.Journal.LatestSequence(r.Context(), workspaceID)
	if err != nil {
		s.Logger.Error("list_events_latest_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}
	cursor := after
	if len(items) > 0 {
		cursor = items[len(items)-1].Sequence
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"cursor": map[string]any{
			"after_sequence": cursor,
			"has_more":       cursor < latest,
		},
	})
}

// handleStreamEvents serves SSE: subscribe first, then replay by cursor, then
// switch to live.
//
// Subscribing before replaying leaves no gap between replay and live;
// duplicate events are deduplicated by sequence. When the cursor is invalid or
// the subscription overflows, stream.reset is sent and the client must rebuild
// the whole page rather than append.
func (s *Server) handleStreamEvents(w http.ResponseWriter, r *http.Request) {
	workspaceID := chi.URLParam(r, "workspace_id")
	after, ok := parseCursor(r)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "after_sequence"})
		return
	}
	if s.Journal == nil || s.Hub == nil {
		s.fail(w, r, codeInternal, map[string]any{"reason": "event_pipeline_unavailable"})
		return
	}
	if !supportsStreaming(w) {
		// A transport/proxy that does not support streaming is an environment
		// capability issue: the contract only requires operation_id, so no fake
		// "not implemented" phase is emitted.
		s.fail(w, r, codeUnsupported, map[string]any{
			"reason":       v1.DetailsReasonStreamingUnsupported,
			"operation_id": operationID(r),
		})
		return
	}
	controller := http.NewResponseController(w)

	latest, err := s.Journal.LatestSequence(r.Context(), workspaceID)
	if err != nil {
		s.Logger.Error("stream_latest_failed", "request_id", requestID(r.Context()), "workspace_id", workspaceID)
		s.fail(w, r, codeInternal, nil)
		return
	}

	replayMax := s.Config.Limits.EventReplayMax
	if replayMax <= 0 {
		replayMax = 2000
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusOK)

	writeFrame := func(frame, id string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if id != "" {
			if _, err := fmt.Fprintf(w, "event: %s\nid: %s\ndata: %s\n\n", frame, id, data); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame, data); err != nil {
				return err
			}
		}
		if err := controller.Flush(); err != nil {
			return err
		}
		return nil
	}

	reset := func(reason string) error {
		return writeFrame("stream.reset", "", map[string]any{
			"reason":          reason,
			"latest_sequence": latest,
		})
	}

	// When the cursor is out of range (e.g. server data was purged) or too far
	// behind, require the client to rebuild before going live.
	if after > latest {
		if err := reset("cursor_ahead"); err != nil {
			return
		}
		after = latest
	} else if latest-after > int64(replayMax) {
		if err := reset("cursor_expired"); err != nil {
			return
		}
		after = latest
	}

	subscription := s.Hub.Subscribe(workspaceID)
	defer s.Hub.Unsubscribe(subscription)

	lastSent := after
	if after < latest {
		replayed, err := s.Journal.EventsAfter(r.Context(), workspaceID, after, replayMax)
		if err != nil {
			s.Logger.Error("stream_replay_failed", "request_id", requestID(r.Context()))
			_ = reset("replay_failed")
			return
		}
		for _, envelope := range replayed {
			if envelope.Sequence <= lastSent {
				continue
			}
			if err := writeFrame("event", strconv.FormatInt(envelope.Sequence, 10), envelope); err != nil {
				return
			}
			lastSent = envelope.Sequence
		}
	}

	// Shares the same effective interval as event_stream_heartbeat_seconds in
	// /api/v1/meta.
	heartbeat := s.Config.EffectiveEventStreamHeartbeat()
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case envelope, open := <-subscription.Events:
			if !open {
				return
			}
			if envelope.Sequence <= lastSent {
				continue
			}
			if err := writeFrame("event", strconv.FormatInt(envelope.Sequence, 10), envelope); err != nil {
				return
			}
			lastSent = envelope.Sequence
			if subscription.Overflowed() {
				_ = reset("subscriber_overflow")
				return
			}
		case <-ticker.C:
			if err := writeFrame("heartbeat", "", map[string]any{"latest_sequence": lastSent}); err != nil {
				return
			}
		}
	}
}
