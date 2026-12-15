package httpapi

import (
	"net/http"
	"strings"

	"github.com/podgents/podgents/server/internal/topic"
)

// handleListTopicDecisions returns the recorded decisions of a topic, newest first.
func (s *Server) handleListTopicDecisions(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Topics.ListDecisions(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"),
		topicActor(principal),
		topic.ListDecisionsOptions{
			Status: strings.TrimSpace(r.URL.Query().Get("status")),
		},
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleCreateTopicDecision records a new decision entry in a topic.
func (s *Server) handleCreateTopicDecision(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topic.CreateDecisionInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.CreateDecision(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"),
		topicActor(principal),
		body,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleGetTopicDecision returns one decision entry in a topic.
func (s *Server) handleGetTopicDecision(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.GetDecision(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"),
		pathParam(r, "decision_id"),
		topicActor(principal),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleUpdateTopicDecision updates fields of an existing decision entry.
func (s *Server) handleUpdateTopicDecision(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topic.UpdateDecisionInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.UpdateDecision(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"),
		pathParam(r, "decision_id"),
		topicActor(principal),
		body,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDeleteTopicDecision removes a decision entry from a topic.
func (s *Server) handleDeleteTopicDecision(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	err := s.Topics.DeleteDecision(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"),
		pathParam(r, "decision_id"),
		topicActor(principal),
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}
