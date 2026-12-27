package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/events"
)

// handleListEvents replays events by cursor with the same semantics as the live SSE stream.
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
	scanBudget := max(replayMax, limit)
	visCache := newStreamVisibilityCache(0)
	for len(items) < limit && lastScanned < latest && totalScanned < scanBudget {
		batchSize := max(limit-len(items), 50)
		batchSize = min(batchSize, scanBudget-totalScanned)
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
			if s.canViewEvent(r.Context(), r, workspaceID, principal.UserID, envelope, visCache) {
				items = append(items, envelope)
				if len(items) >= limit {
					break
				}
			}
		}
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{
		"items": items,
		"cursor": map[string]any{
			"after_sequence": lastScanned,
			"has_more":       lastScanned < latest,
		},
	})
}

// handleStreamEvents serves SSE: subscribe first, replay by cursor, then switch to live pre-encoded frames.
func (s *Server) handleStreamEvents(w http.ResponseWriter, r *http.Request) {
	r, finish := s.streamRequest(w, r)
	defer finish()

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
		s.fail(w, r, codeUnsupported, map[string]any{
			"reason":       v1.DetailsReasonStreamingUnsupported,
			"operation_id": operationID(r),
		})
		return
	}
	controller := http.NewResponseController(w)

	subscription := s.Hub.SubscribeFrames(workspaceID)
	defer s.Hub.UnsubscribeFrames(subscription)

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

	writeRawFrame := func(raw []byte) error {
		if _, err := w.Write(raw); err != nil {
			return err
		}
		return controller.Flush()
	}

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
		return controller.Flush()
	}

	reset := func(reason string) error {
		return writeFrame("stream.reset", "", map[string]any{
			"reason":          reason,
			"latest_sequence": latest,
		})
	}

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
	visCache := newStreamVisibilityCache(s.EventVisibilityCacheTTL)
	send := func(envelope v1.EventEnvelope, preEncoded []byte) error {
		if envelope.Sequence <= lastScanned {
			return nil
		}
		lastScanned = envelope.Sequence
		if !s.canViewEvent(r.Context(), r, workspaceID, principal.UserID, envelope, visCache) {
			return nil
		}
		if len(preEncoded) > 0 {
			return writeRawFrame(preEncoded)
		}
		encoded, err := events.EncodeSSEFrame(envelope)
		if err != nil {
			return err
		}
		return writeRawFrame(encoded)
	}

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
				if err := send(envelope, nil); err != nil {
					return false
				}
			}
		}
		return true
	}
	if !catchUp(latest) {
		return
	}

	ticker := time.NewTicker(s.Config.EffectiveEventStreamHeartbeat())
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
		case broadcast, open := <-subscription.Frames:
			if !open {
				return
			}
			envelope := broadcast.Envelope
			if queued == 0 {
				visCache.resetBurst()
				queued = 1 + len(subscription.Frames)
			}
			queued--
			latest = max(latest, envelope.Sequence)
			if envelope.Sequence-lastScanned > 1 {
				if envelope.Sequence-lastScanned > int64(replayMax) {
					_ = reset("cursor_expired")
					return
				}
				if !catchUp(envelope.Sequence - 1) {
					return
				}
			}
			if err := send(envelope, broadcast.SSE); err != nil {
				return
			}
		case <-ticker.C:
			if err := writeFrame("heartbeat", "", map[string]any{"latest_sequence": lastScanned}); err != nil {
				return
			}
		}
	}
}
