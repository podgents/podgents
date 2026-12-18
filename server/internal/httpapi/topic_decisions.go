package httpapi

import (
	"net/http"
	"strings"

	"github.com/podgents/podgents/server/internal/topic"
)

// handleListTopicDecisions returns the recorded decisions of a topic, newest first.
func (s *Server) handleListTopicDecisions(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	items, err := s.Topics.ListDecisions(r.Context(), wsID, pathParam(r, "topic_id"), topicActor(principal),
		topic.ListDecisionsOptions{Status: strings.TrimSpace(r.URL.Query().Get("status"))})
	s.respondOK(w, r, items, err)
}

// handleCreateTopicDecision records a new decision entry in a topic.
func (s *Server) handleCreateTopicDecision(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.CreateDecisionInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.CreateDecision(r.Context(), wsID, pathParam(r, "topic_id"), topicActor(principal), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleGetTopicDecision returns one decision entry in a topic.
func (s *Server) handleGetTopicDecision(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.GetDecision(r.Context(), wsID, pathParam(r, "topic_id"), pathParam(r, "decision_id"), topicActor(principal))
	s.respondOK(w, r, item, err)
}

// handleUpdateTopicDecision updates fields of an existing decision entry.
func (s *Server) handleUpdateTopicDecision(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.UpdateDecisionInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.UpdateDecision(r.Context(), wsID, pathParam(r, "topic_id"), pathParam(r, "decision_id"), topicActor(principal), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDeleteTopicDecision removes a decision entry from a topic.
func (s *Server) handleDeleteTopicDecision(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Topics.DeleteDecision(r.Context(), wsID, pathParam(r, "topic_id"), pathParam(r, "decision_id"), topicActor(principal), requestMeta(r)))
}
