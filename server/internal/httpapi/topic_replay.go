package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/podgents/podgents/server/internal/topic"
)

// Cached receipts can outlive the messages they quote. Recheck visibility without repeating writes.
func (s *Server) replayTopicReceipt(w http.ResponseWriter, r *http.Request, status int, body []byte) bool {
	topicID := pathParam(r, "topic_id")
	if topicID == "" || len(body) == 0 {
		return false
	}
	pattern := chi.RouteContext(r.Context()).RoutePattern()
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return true
	}
	switch {
	case strings.HasSuffix(pattern, "/topics/{topic_id}/messages/{message_id}/withdraw"):
		// Older withdrawal receipts included the original body and blocks.
		var item topic.Message
		if json.Unmarshal(body, &item) != nil {
			s.fail(w, r, codeInternal, nil)
			return true
		}
		actor := topicActor(principal)
		if actor.Kind != "user" {
			s.fail(w, r, codeForbidden, map[string]any{"reason": "human_only"})
			return true
		}
		if item.AuthorKind != "user" || actor.ID == "" || actor.ID != item.AuthorID {
			s.fail(w, r, codeForbidden, map[string]any{"reason": "not_message_author"})
			return true
		}
		item.Body, item.Blocks, item.Meta, item.Quote, item.Interactions = "", nil, nil, nil, nil
		item.Mentions, item.Attachments = []string{}, []topic.Attachment{}
		s.respondJSON(w, r, status, item)
	case strings.HasSuffix(pattern, "/topics/{topic_id}/messages"):
		var item topic.Message
		if json.Unmarshal(body, &item) != nil || item.ID == "" {
			s.fail(w, r, codeInternal, nil)
			return true
		}
		current, err := s.Topics.GetMessage(r.Context(), wsID, topicID, item.ID, principal.UserID)
		if err == nil && len(item.Interactions) == 0 {
			return false
		}
		s.respond(w, r, status, current, err)
	case strings.HasSuffix(pattern, "/messages/{message_id}/interactions/{block_id}/submit"):
		var result topic.SubmitInteractionResult
		if json.Unmarshal(body, &result) != nil {
			s.fail(w, r, codeInternal, nil)
			return true
		}
		source, err := s.Topics.GetMessage(r.Context(), wsID, topicID, pathParam(r, "message_id"), principal.UserID)
		if err == nil && result.ReplyMessage != nil {
			_, err = s.Topics.GetMessage(r.Context(), wsID, topicID, result.ReplyMessage.ID, principal.UserID)
		}
		result.Message = source
		s.respond(w, r, status, result, err)
	case strings.HasSuffix(pattern, "/topics/{topic_id}/decisions"), strings.HasSuffix(pattern, "/topics/{topic_id}/decisions/{decision_id}"):
		var item topic.Decision
		if json.Unmarshal(body, &item) != nil || item.ID == "" {
			s.fail(w, r, codeInternal, nil)
			return true
		}
		if item.SourceMessageID == "" {
			return false
		}
		current, err := s.Topics.GetDecision(r.Context(), wsID, topicID, item.ID, topicActor(principal))
		if err == nil && current.SourceMessageID == item.SourceMessageID {
			return false
		}
		s.respond(w, r, status, current, err)
	default:
		return false
	}
	return true
}
