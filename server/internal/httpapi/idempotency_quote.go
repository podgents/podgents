package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

type idempotentMessageRouteKind int

const (
	idempotentRouteOther idempotentMessageRouteKind = iota
	idempotentRoutePostMessage
	idempotentRouteSubmitInteraction
)

// detectIdempotentMessageRoute identifies mutating topic message routes whose responses contain
// viewer-scoped live quote previews that must not be persisted or replayed stale.
func detectIdempotentMessageRoute(r *http.Request) idempotentMessageRouteKind {
	if r.Method != http.MethodPost {
		return idempotentRouteOther
	}
	rc := chi.RouteContext(r.Context())
	if rc == nil {
		return idempotentRouteOther
	}
	pattern := rc.RoutePattern()
	switch {
	case strings.HasSuffix(pattern, "/topics/{topic_id}/messages"):
		return idempotentRoutePostMessage
	case strings.HasSuffix(pattern, "/topics/{topic_id}/messages/{message_id}/interactions/{block_id}/submit"):
		return idempotentRouteSubmitInteraction
	default:
		return idempotentRouteOther
	}
}

// sanitizeIdempotentPayload strips viewer-scoped quote previews before writing response payloads
// into idempotency_keys so withdrawn or restricted content is never persisted in the replay cache.
func sanitizeIdempotentPayload(kind idempotentMessageRouteKind, payload []byte) []byte {
	if kind == idempotentRouteOther || len(payload) == 0 {
		return payload
	}
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil {
		return payload
	}
	changed := false
	switch kind {
	case idempotentRoutePostMessage:
		if _, exists := obj["quote"]; exists {
			delete(obj, "quote")
			changed = true
		}
	case idempotentRouteSubmitInteraction:
		if msgMap, ok := obj["message"].(map[string]any); ok {
			if _, exists := msgMap["quote"]; exists {
				delete(msgMap, "quote")
				changed = true
			}
		}
		if replyMap, ok := obj["reply_message"].(map[string]any); ok {
			if _, exists := replyMap["quote"]; exists {
				delete(replyMap, "quote")
				changed = true
			}
		}
	}
	if !changed {
		return payload
	}
	sanitized, err := json.Marshal(obj)
	if err != nil {
		return payload
	}
	return sanitized
}

// replayIdempotentMessage re-authorizes the caller and re-hydrates live message and quote state
// on idempotent replay without re-executing the underlying write.
func (s *Server) replayIdempotentMessage(w http.ResponseWriter, r *http.Request, kind idempotentMessageRouteKind, status int, cachedBody []byte) bool {
	if kind == idempotentRouteOther {
		return false
	}
	if !s.ready(w, r, s.Topics != nil) {
		return true
	}
	if err := s.authorize(r, v1.PermTopicMessage, ""); err != nil {
		s.failErr(w, r, err)
		return true
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return true
	}
	wsID := chi.URLParam(r, "workspace_id")
	topicID := chi.URLParam(r, "topic_id")

	switch kind {
	case idempotentRoutePostMessage:
		var cached struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(cachedBody, &cached); err != nil || strings.TrimSpace(cached.ID) == "" {
			s.fail(w, r, codeInternal, nil)
			return true
		}
		msg, err := s.Topics.GetMessage(r.Context(), wsID, topicID, cached.ID, principal.UserID)
		if err != nil {
			s.failErr(w, r, err)
			return true
		}
		w.Header().Set("Idempotent-Replay", "true")
		s.respondJSON(w, r, status, msg)
		return true

	case idempotentRouteSubmitInteraction:
		var cached topic.SubmitInteractionResult
		if err := json.Unmarshal(cachedBody, &cached); err != nil || strings.TrimSpace(cached.Message.ID) == "" {
			s.fail(w, r, codeInternal, nil)
			return true
		}
		msg, err := s.Topics.GetMessage(r.Context(), wsID, topicID, cached.Message.ID, principal.UserID)
		if err != nil {
			s.failErr(w, r, err)
			return true
		}
		cached.Message = msg
		if cached.ReplyMessage != nil && strings.TrimSpace(cached.ReplyMessage.ID) != "" {
			reply, err := s.Topics.GetMessage(r.Context(), wsID, topicID, cached.ReplyMessage.ID, principal.UserID)
			if err != nil {
				var apiErr v1.APIError
				if errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
					cached.ReplyMessage = nil
				} else {
					s.failErr(w, r, err)
					return true
				}
			} else {
				cached.ReplyMessage = &reply
			}
		}
		w.Header().Set("Idempotent-Replay", "true")
		s.respondJSON(w, r, status, cached)
		return true
	}
	return false
}
