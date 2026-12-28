package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/topic"
)

// topicActor maps a request principal to a topic actor, preserving agent identity for run tokens.
func topicActor(principal auth.Principal) topic.Actor {
	if principal.Run != nil {
		return topic.AgentRunActor(principal.Run.AgentID, principal.UserID, principal.Run.RunID)
	}
	return topic.UserActor(principal.UserID)
}

func queryLimit(value string) int {
	if value == "" {
		return 0
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return parsed
}

func queryOptionalBool(field, raw string) (*bool, error) {
	value := strings.TrimSpace(strings.ToLower(raw))
	if value == "" {
		return nil, nil
	}
	switch value {
	case "true", "1":
		b := true
		return &b, nil
	case "false", "0":
		b := false
		return &b, nil
	default:
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": "invalid_boolean"})
	}
}

// handleListTopics returns topics visible to the caller.
func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	query := r.URL.Query()
	archived, err := queryOptionalBool("archived", query.Get("archived"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Topics.List(r.Context(), wsID, principal.UserID, topic.ListOptions{
		Query:         strings.TrimSpace(query.Get("q")),
		Kind:          strings.TrimSpace(query.Get("kind")),
		Status:        strings.TrimSpace(query.Get("status")),
		Visibility:    strings.TrimSpace(query.Get("visibility")),
		Archived:      archived,
		ProjectID:     strings.TrimSpace(query.Get("project_id")),
		ParticipantID: strings.TrimSpace(query.Get("participant_id")),
		Running:       query.Get("running") == "true" || query.Get("running") == "1",
		ParentTopicID: strings.TrimSpace(query.Get("parent_topic_id")),
		Limit:         queryLimit(query.Get("limit")),
		Cursor:        strings.TrimSpace(query.Get("cursor")),
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if s.Runs != nil && len(result.Items) > 0 {
		ids := make([]string, 0, len(result.Items))
		for _, item := range result.Items {
			ids = append(ids, item.ID)
			for _, sub := range item.Subtopics {
				ids = append(ids, sub.ID)
			}
		}
		if running, runErr := s.Runs.RunningAgentsByTopic(r.Context(), wsID, ids); runErr == nil {
			for index := range result.Items {
				result.Items[index].RunningAgents = running[result.Items[index].ID]
				for subIndex := range result.Items[index].Subtopics {
					subID := result.Items[index].Subtopics[subIndex].ID
					result.Items[index].Subtopics[subIndex].RunningAgents = running[subID]
				}
			}
		}
	}
	s.respondJSON(w, r, http.StatusOK, result)
}

// handleCreateTopic creates a topic and persists its initial message in the same transaction.
func (s *Server) handleCreateTopic(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.CreateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.CreateWithActor(r.Context(), wsID, topicActor(principal), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleGetTopic returns topic details; private topics are hidden from non-participants.
func (s *Server) handleGetTopic(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.Get(r.Context(), wsID, pathParam(r, "topic_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if s.Runs != nil && len(item.Subtopics) > 0 {
		subIDs := make([]string, 0, len(item.Subtopics))
		for _, sub := range item.Subtopics {
			subIDs = append(subIDs, sub.ID)
		}
		if running, runErr := s.Runs.RunningAgentsByTopic(r.Context(), wsID, subIDs); runErr == nil {
			for subIndex := range item.Subtopics {
				item.Subtopics[subIndex].RunningAgents = running[item.Subtopics[subIndex].ID]
			}
		}
	}
	s.respondJSON(w, r, http.StatusOK, item)
}

// handleStartTopic activates a dormant subtopic and enqueues its first agent work.
func (s *Server) handleStartTopic(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.Start(r.Context(), wsID, pathParam(r, "topic_id"), topicActor(principal), requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleUpdateTopic updates status, people, mode, visibility, and extension fields.
func (s *Server) handleUpdateTopic(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.UpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Topics.Update(r.Context(), wsID, pathParam(r, "topic_id"),
		topic.UserActor(principal.UserID), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleListMessages reads messages by sequence within a topic.
func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	query := r.URL.Query()
	after, _ := strconv.ParseInt(strings.TrimSpace(query.Get("after_sequence")), 10, 64)
	var toSeq int64
	if rawTo := strings.TrimSpace(query.Get("to_sequence")); rawTo != "" {
		parsed, err := strconv.ParseInt(rawTo, 10, 64)
		if err != nil || parsed < 0 {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "to_sequence", "reason": "invalid_value"}))
			return
		}
		toSeq = parsed
	}
	filter := topic.ListMessagesFilter{
		AfterSequence: after,
		ToSequence:    toSeq,
		Query:         strings.TrimSpace(query.Get("query")),
		Limit:         queryLimit(query.Get("limit")),
	}
	topicID := pathParam(r, "topic_id")
	if query.Get("view") == "locations" {
		result, err := s.Topics.ListMessageLocations(r.Context(), wsID, topicID, principal.UserID, filter)
		s.respondOK(w, r, result, err)
		return
	}
	result, err := s.Topics.ListMessagesFiltered(r.Context(), wsID, topicID, principal.UserID, filter)
	s.respondOK(w, r, result, err)
}

// handlePostMessage posts a message and runs trigger evaluation.
func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.MessageInput](s, w, r)
	if !ok {
		return
	}
	topicID := pathParam(r, "topic_id")
	actor := topicActor(principal)
	item, err := s.Topics.PostMessage(r.Context(), wsID, topicID, actor, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if strings.TrimSpace(body.DeliveryMode) == "interrupt" && actor.Kind == "user" && s.Runs != nil {
		if targets, tErr := s.Topics.PendingTargetAgentsForMessage(r.Context(), wsID, topicID, item.ID); tErr == nil && len(targets) > 0 {
			_ = s.Runs.InterruptActiveForMessage(r.Context(), wsID, topicID, principal.UserID, targets, item.Sequence)
		}
	}
	s.respondJSON(w, r, http.StatusOK, item)
}

// handleGetMessage returns a single message with attachments, blocks, and interactions.
func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.GetMessage(r.Context(), wsID, pathParam(r, "topic_id"), pathParam(r, "message_id"), principal.UserID)
	s.respondOK(w, r, item, err)
}

// handleWithdrawMessage cancels an unread user message before any agent reads it.
func (s *Server) handleWithdrawMessage(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.WithdrawMessage(r.Context(), wsID, pathParam(r, "topic_id"), pathParam(r, "message_id"),
		topicActor(principal), requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleSubmitMessageInteraction persists a user's response to an interactive message block.
func (s *Server) handleSubmitMessageInteraction(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.SubmitInteractionInput](s, w, r)
	if !ok {
		return
	}
	body.Delegated = principal.Credential != nil
	result, err := s.Topics.SubmitInteraction(r.Context(), wsID, pathParam(r, "topic_id"),
		pathParam(r, "message_id"), pathParam(r, "block_id"), topicActor(principal), body, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleListTopicAttachments returns all message attachments in the topic.
func (s *Server) handleListTopicAttachments(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	items, err := s.Topics.ListAttachments(r.Context(), wsID, pathParam(r, "topic_id"), principal.UserID)
	s.respondOK(w, r, items, err)
}

// handleListTopicResources returns the files and links of the topic.
func (s *Server) handleListTopicResources(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	items, err := s.Topics.ListResources(r.Context(), wsID, pathParam(r, "topic_id"), principal.UserID)
	s.respondOK(w, r, items, err)
}

// handleEndRound ends the current auto-reply round without altering topic state or in-flight runs.
func (s *Server) handleEndRound(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	item, err := s.Topics.EndRound(r.Context(), wsID, pathParam(r, "topic_id"), pathParam(r, "round_id"),
		topic.UserActor(principal.UserID), requestMeta(r))
	s.respondAccepted(w, r, item, err)
}

// handleCreateSubtopic creates a subtopic whose visibility follows the parent.
func (s *Server) handleCreateSubtopic(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[topic.SubtopicInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Topics.CreateSubtopic(r.Context(), wsID, pathParam(r, "topic_id"),
		topicActor(principal), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

type conclusionBody struct {
	Body string `json:"body"`
}

// handlePostConclusion posts a subtopic's conclusion and current state to its parent topic.
func (s *Server) handlePostConclusion(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[conclusionBody](s, w, r)
	if !ok {
		return
	}
	topicID := pathParam(r, "topic_id")
	item, err := s.Topics.PostConclusion(r.Context(), wsID, topicID, topic.UserActor(principal.UserID),
		topic.ConclusionInput{TopicID: topicID, Body: body.Body}, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleListWorkItems returns the topic's trigger work items.
func (s *Server) handleListWorkItems(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	items, err := s.Topics.ListWork(r.Context(), wsID, pathParam(r, "topic_id"), principal.UserID)
	respondPaged(s, w, r, items, err)
}

// handleHandoff evaluates group routing rules and creates the next work item.
func (s *Server) handleHandoff(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Topics != nil, "")
	if !ok {
		return
	}
	type handoffBody struct {
		FromAgentID string `json:"from_agent_id"`
		ToAgentID   string `json:"to_agent_id"`
		Outcome     string `json:"outcome"`
		Note        string `json:"note"`
		SourceRunID string `json:"source_run_id"`
		DedupeKey   string `json:"dedupe_key"`
	}
	body, ok := decodeJSON[handoffBody](s, w, r)
	if !ok {
		return
	}
	actor := topic.UserActor(principal.UserID)
	if principal.Run != nil {
		actor = topic.AgentRunActor(principal.Run.AgentID, principal.UserID, principal.Run.RunID)
		if body.FromAgentID == "" {
			body.FromAgentID = principal.Run.AgentID
		}
		if body.SourceRunID == "" {
			body.SourceRunID = principal.Run.RunID
		}
	}
	result, err := s.Topics.Handoff(r.Context(), wsID, actor, topic.HandoffInput{
		TopicID: pathParam(r, "topic_id"), FromAgentID: body.FromAgentID, ToAgentID: body.ToAgentID,
		Outcome: body.Outcome, SourceRunID: body.SourceRunID, Note: body.Note,
		DedupeKey: body.DedupeKey, RequestedBy: principal.UserID,
	}, requestMeta(r))
	s.respondCreated(w, r, result, err)
}
