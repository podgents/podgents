package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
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

func (s *Server) topicVisibility() TopicVisibility {
	if s.TopicVisibility != nil {
		return s.TopicVisibility
	}
	if s.Topics != nil {
		return s.Topics
	}
	return nil
}

// eventAppID extracts the app identifier associated with an event envelope.
func eventAppID(envelope v1.EventEnvelope) string {
	if envelope.Subject.AppID != "" {
		return envelope.Subject.AppID
	}
	if envelope.Type == v1.EventReleaseCreated && len(envelope.Payload) > 0 {
		var payload struct {
			AppID string `json:"app_id"`
		}
		if json.Unmarshal(envelope.Payload, &payload) == nil {
			return payload.AppID
		}
	}
	return ""
}

// isAppScopedEvent reports whether an event type belongs to an app or release resource.
func isAppScopedEvent(eventType v1.EventType) bool {
	name := string(eventType)
	return strings.HasPrefix(name, "app.") || strings.HasPrefix(name, "release.")
}

// canViewEvent checks whether the caller is authorized to receive an event based on
// app permissions and private topic membership. When topicCache is non-nil, topic visibility
// lookups are memoized for one replay or one queued live batch.
func (s *Server) canViewEvent(ctx context.Context, r *http.Request, workspaceID, viewerID string,
	envelope v1.EventEnvelope, topicCache map[string]bool) bool {
	if appID := eventAppID(envelope); appID != "" {
		if !s.can(r, v1.PermAppRead, appID) {
			return false
		}
	} else if isAppScopedEvent(envelope.Type) {
		return false
	}

	vis := s.topicVisibility()
	if vis == nil {
		return true
	}
	topicID := envelope.Subject.TopicID
	if topicID == "" && envelope.Subject.RunID != "" && s.Runs != nil {
		resolved, ok, err := s.Runs.TopicForRun(ctx, workspaceID, envelope.Subject.RunID)
		if err != nil || !ok {
			return false
		}
		topicID = resolved
	}
	if topicID == "" {
		return true
	}
	if topicCache != nil {
		if cached, ok := topicCache[topicID]; ok {
			return cached
		}
	}
	visible, err := vis.CanViewTopic(ctx, workspaceID, topicID, viewerID)
	if err != nil {
		visible = false
	}
	if topicCache != nil {
		topicCache[topicID] = visible
	}
	return visible
}

// handleListEvents replays events by cursor. It uses the same cursor semantics
// as the live stream so clients can realign after reconnecting.
func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	if err := s.authorize(r, v1.PermEventRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID := chi.URLParam(r, "workspace_id")
	after, ok := parseCursor(r)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "after_sequence"})
		return
	}
	replayMax := s.Config.Limits.EventReplayMax
	if replayMax <= 0 {
		replayMax = 2000
	}
	limit, ok := parseLimit(r, replayMax)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "limit"})
		return
	}
	if s.Journal == nil {
		s.fail(w, r, codeInternal, map[string]any{"reason": "journal_unavailable"})
		return
	}
	latest, err := s.Journal.LatestSequence(r.Context(), workspaceID)
	if err != nil {
		s.Logger.Error("list_events_latest_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}

	items := make([]v1.EventEnvelope, 0, limit)
	lastScanned := after
	totalScanned := 0
	scanBudget := replayMax
	if scanBudget < limit {
		scanBudget = limit
	}
	topicCache := map[string]bool{}
	for len(items) < limit && lastScanned < latest && totalScanned < scanBudget {
		batchSize := limit - len(items)
		if batchSize < 50 {
			batchSize = 50
		}
		if remaining := scanBudget - totalScanned; batchSize > remaining {
			batchSize = remaining
		}
		raw, err := s.Journal.EventsAfter(r.Context(), workspaceID, lastScanned, batchSize)
		if err != nil {
			s.Logger.Error("list_events_failed", "request_id", requestID(r.Context()), "workspace_id", workspaceID)
			s.fail(w, r, codeInternal, nil)
			return
		}
		if len(raw) == 0 {
			break
		}
		for _, envelope := range raw {
			lastScanned = envelope.Sequence
			totalScanned++
			if s.canViewEvent(r.Context(), r, workspaceID, principal.UserID, envelope, topicCache) {
				items = append(items, envelope)
				if len(items) >= limit {
					break
				}
			}
		}
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"cursor": map[string]any{
			"after_sequence": lastScanned,
			"has_more":       lastScanned < latest,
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
	if err := s.authorize(r, v1.PermEventRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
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

	// Events committed while the journal snapshot is taken are now queued, even
	// when the snapshot itself is empty and there is nothing to replay.
	subscription := s.Hub.Subscribe(workspaceID)
	defer s.Hub.Unsubscribe(subscription)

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

	lastScanned := after
	topicCache := map[string]bool{}
	send := func(envelope v1.EventEnvelope) error {
		if envelope.Sequence <= lastScanned {
			return nil
		}
		// Hidden events also advance the cursor, but never reach the client.
		lastScanned = envelope.Sequence
		if !s.canViewEvent(r.Context(), r, workspaceID, principal.UserID, envelope, topicCache) {
			return nil
		}
		return writeFrame("event", strconv.FormatInt(envelope.Sequence, 10), envelope)
	}

	// The store may cap a page below the configured replay limit. Stop at the
	// snapshot rather than chasing new writes that are already on the hub.
	catchUp := func(through int64) bool {
		for lastScanned < through {
			batch, err := s.Journal.EventsAfter(r.Context(), workspaceID, lastScanned, int(through-lastScanned))
			if err != nil || len(batch) == 0 {
				s.Logger.Error("stream_replay_failed", "request_id", requestID(r.Context()))
				_ = reset("replay_failed")
				return false
			}
			for _, envelope := range batch {
				if envelope.Sequence != lastScanned+1 {
					_ = reset("replay_failed")
					return false
				}
				if err := send(envelope); err != nil {
					return false
				}
			}
		}
		return true
	}
	if !catchUp(latest) {
		return
	}

	// Shares the same effective interval as event_stream_heartbeat_seconds in
	// /api/v1/meta.
	heartbeat := s.Config.EffectiveEventStreamHeartbeat()
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()

	queued := 0
	for {
		if subscription.Overflowed() {
			_ = reset("subscriber_overflow")
			return
		}
		select {
		case <-r.Context().Done():
			return
		case envelope, open := <-subscription.Events:
			if !open {
				return
			}
			// Only this consumer drains the channel. Share visibility checks with
			// the already queued burst, never with events published afterwards.
			if queued == 0 {
				clear(topicCache)
				queued = 1 + len(subscription.Events)
			}
			queued--
			latest = max(latest, envelope.Sequence)
			// Concurrent publishers may broadcast in a different order than they
			// committed. Fill the gap before advancing past an unseen event.
			if envelope.Sequence-lastScanned > 1 {
				if envelope.Sequence-lastScanned > int64(replayMax) {
					_ = reset("cursor_expired")
					return
				}
				if !catchUp(envelope.Sequence - 1) {
					return
				}
			}
			if err := send(envelope); err != nil {
				return
			}
		case <-ticker.C:
			if err := writeFrame("heartbeat", "", map[string]any{"latest_sequence": lastScanned}); err != nil {
				return
			}
		}
	}
}
