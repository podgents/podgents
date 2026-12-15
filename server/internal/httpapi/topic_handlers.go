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

// handleListTopics returns topics visible to the caller; lists root topics by default, use parent_topic_id to list subtopics.
func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	query := r.URL.Query()
	archived, err := queryOptionalBool("archived", query.Get("archived"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Topics.List(r.Context(), pathParam(r, "workspace_id"), principal.UserID, topic.ListOptions{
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
	// Attach executing agent IDs for listed topics and their visible subtopics in one batch query.
	if s.Runs != nil && len(result.Items) > 0 {
		ids := make([]string, 0, len(result.Items))
		for _, item := range result.Items {
			ids = append(ids, item.ID)
			for _, sub := range item.Subtopics {
				ids = append(ids, sub.ID)
			}
		}
		if running, runErr := s.Runs.RunningAgentsByTopic(r.Context(), pathParam(r, "workspace_id"), ids); runErr == nil {
			for index := range result.Items {
				result.Items[index].RunningAgents = running[result.Items[index].ID]
				for subIndex := range result.Items[index].Subtopics {
					subID := result.Items[index].Subtopics[subIndex].ID
					result.Items[index].Subtopics[subIndex].RunningAgents = running[subID]
				}
			}
		}
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleCreateTopic creates a topic; the first message is persisted in the same transaction and trigger evaluation runs.
func (s *Server) handleCreateTopic(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topic.CreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.CreateWithActor(r.Context(), pathParam(r, "workspace_id"),
		topicActor(principal), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleGetTopic returns topic details; private topics are treated as missing for non-participants.
func (s *Server) handleGetTopic(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Get(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "topic_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if s.Runs != nil && len(item.Subtopics) > 0 {
		subIDs := make([]string, 0, len(item.Subtopics))
		for _, sub := range item.Subtopics {
			subIDs = append(subIDs, sub.ID)
		}
		if running, runErr := s.Runs.RunningAgentsByTopic(r.Context(), pathParam(r, "workspace_id"), subIDs); runErr == nil {
			for subIndex := range item.Subtopics {
				item.Subtopics[subIndex].RunningAgents = running[item.Subtopics[subIndex].ID]
			}
		}
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleStartTopic activates a dormant subtopic and enqueues its first agent work.
func (s *Server) handleStartTopic(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Start(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "topic_id"),
		topicActor(principal), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleUpdateTopic updates status, people, mode, visibility and extension fields.
func (s *Server) handleUpdateTopic(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body topic.UpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.Update(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "topic_id"),
		topic.UserActor(principal.UserID), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleListMessages reads messages by sequence within a topic.
func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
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
	principal, _ := principalFrom(r.Context())
	result, err := s.Topics.ListMessagesFiltered(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), principal.UserID, topic.ListMessagesFilter{
			AfterSequence: after,
			ToSequence:    toSeq,
			Query:         strings.TrimSpace(query.Get("query")),
			Limit:         queryLimit(query.Get("limit")),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handlePostMessage posts a message and runs trigger evaluation; 200 means persisted.
func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topic.MessageInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID := pathParam(r, "workspace_id")
	topicID := pathParam(r, "topic_id")
	actor := topicActor(principal)
	// Run credentials speak for an agent: author is the agent, originator remains the run initiator,
	// and the message is stamped with the run so the run's result can refer to it.
	item, err := s.Topics.PostMessage(r.Context(), workspaceID,
		topicID, actor, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if strings.TrimSpace(body.DeliveryMode) == "interrupt" && actor.Kind == "user" && s.Runs != nil {
		if targets, tErr := s.Topics.PendingTargetAgentsForMessage(r.Context(), workspaceID, topicID, item.ID); tErr == nil && len(targets) > 0 {
			_ = s.Runs.InterruptActiveForMessage(r.Context(), workspaceID, topicID, principal.UserID, targets, item.Sequence)
		}
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleGetMessage returns a single message (with attachments, blocks, and interactions).
func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.GetMessage(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), pathParam(r, "message_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleWithdrawMessage cancels an unread user message before any agent reads it.
func (s *Server) handleWithdrawMessage(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.WithdrawMessage(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), pathParam(r, "message_id"), topicActor(principal), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleSubmitMessageInteraction persists a user's response to an interactive message block.
func (s *Server) handleSubmitMessageInteraction(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topic.SubmitInteractionInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	body.Delegated = principal.Credential != nil
	result, err := s.Topics.SubmitInteraction(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"),
		pathParam(r, "message_id"),
		pathParam(r, "block_id"),
		topicActor(principal),
		body,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleListTopicAttachments returns all message attachments in the topic for the detail pane.
func (s *Server) handleListTopicAttachments(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Topics.ListAttachments(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleListTopicResources returns the files and links of the topic for the detail pane.
func (s *Server) handleListTopicResources(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Topics.ListResources(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleEndRound ends the current auto-reply round; topic state and in-flight runs are unchanged.
func (s *Server) handleEndRound(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.EndRound(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), pathParam(r, "round_id"),
		topic.UserActor(principal.UserID), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, item)
}

// handleCreateSubtopic creates a subtopic: visibility follows the parent; assignee and participants must be explicit.
func (s *Server) handleCreateSubtopic(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topic.SubtopicInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.CreateSubtopic(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), topicActor(principal), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

type conclusionBody struct {
	Body string `json:"body"`
}

// handlePostConclusion posts a subtopic's conclusion and current state to its parent topic.
func (s *Server) handlePostConclusion(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body conclusionBody
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Topics.PostConclusion(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), topic.UserActor(principal.UserID),
		topic.ConclusionInput{TopicID: pathParam(r, "topic_id"), Body: body.Body}, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleListWorkItems returns the topic's trigger work items for pending/delivered display and reconciliation.
func (s *Server) handleListWorkItems(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Topics.ListWork(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

// handleHandoff evaluates the topic's group routing rules and creates the next work item.
// A run credential may omit from_agent_id and source_run_id; both come from the lease.
func (s *Server) handleHandoff(w http.ResponseWriter, r *http.Request) {
	if s.Topics == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body struct {
		FromAgentID string `json:"from_agent_id"`
		ToAgentID   string `json:"to_agent_id"`
		Outcome     string `json:"outcome"`
		Note        string `json:"note"`
		SourceRunID string `json:"source_run_id"`
		DedupeKey   string `json:"dedupe_key"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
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
	result, err := s.Topics.Handoff(r.Context(), pathParam(r, "workspace_id"), actor, topic.HandoffInput{
		TopicID: pathParam(r, "topic_id"), FromAgentID: body.FromAgentID, ToAgentID: body.ToAgentID,
		Outcome: body.Outcome, SourceRunID: body.SourceRunID, Note: body.Note,
		DedupeKey: body.DedupeKey, RequestedBy: principal.UserID,
	}, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, result)
}
