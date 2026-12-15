// Package topic implements topics, subtopics, messages, discussion rounds, trigger
// decisions, work groups, and projects (TP, GR, PJ).
//
// Three boundaries must stay separate:
//   - Topic business status (todo/in_progress/awaiting_feedback/done/cancelled) can be
//     changed freely; it does not control execution and does not change automatically
//     when a run ends (TP-05).
//   - A discussion round only has open/ended; ending the round only cuts off free replies
//     that have not started. In-flight runs, explicit work, and group handoffs are kept,
//     and late replies from an old round must not reopen it (TP-10).
//   - A work item is the only output of trigger decisions in this package and is claimed
//     and executed by T05; one event and one Agent keep only one item, merging trigger
//     sources (TP-07).
//
// Visibility:
//   - Public topic: workspace members can view and speak; a successful first message adds
//     the author to participants (TP-02).
//   - Private topic: only participants can see content, attachments, and runs (TP-03).
//   - A subtopic's visibility always equals its parent's; changing the parent's visibility
//     updates the whole subtree in the same transaction (TP-13). Parent participation does
//     not automatically grant read access to a private subtopic (TP-12).
package topic

import (
	"encoding/json"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/routing"
)

// RequestMeta carries the request identity used for auditing (shared with the identity module).
type RequestMeta = identity.RequestMeta

// Actor is the subject of a write operation. The HTTP entry point is always a user; when
// T05 creates a subtopic or changes status as an Agent, it passes Kind=agent and the
// originating user's UserID, and the server still verifies Agent permissions and topic
// participants.
type Actor struct {
	Kind   string
	ID     string
	UserID string
	// RunID is set when a run credential speaks for the agent: the message then belongs to that
	// run, and the run's result can refer to it instead of appending a second message.
	RunID string
}

// UserActor builds a user actor.
func UserActor(id string) Actor { return Actor{Kind: "user", ID: id, UserID: id} }

// AgentActor builds an Agent actor; userID is the originating user that triggered the Agent.
func AgentActor(agentID, userID string) Actor {
	return Actor{Kind: "agent", ID: agentID, UserID: userID}
}

// AgentRunActor builds an Agent actor acting with a run credential for that run.
func AgentRunActor(agentID, userID, runID string) Actor {
	return Actor{Kind: "agent", ID: agentID, UserID: userID, RunID: runID}
}

// Participant is a topic participant (user or Agent).
type Participant struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	Role   string `json:"role"`
	IsBot  bool   `json:"is_bot,omitempty"`
}

// Owner is the topic owner; may be a user or an Agent (TP-04).
type Owner struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// GroupSnapshot is the work group rule snapshot captured when a topic is created; later group edits do not silently rewrite existing topics (GR-03).
type GroupSnapshot struct {
	GroupID             string         `json:"group_id"`
	Name                string         `json:"name"`
	Prompt              string         `json:"prompt"`
	FirstHandlerAgentID string         `json:"first_handler_agent_id,omitempty"`
	RoutingRules        []routing.Rule `json:"routing_rules"`
	Roster              []string       `json:"roster"`
}

// SubtopicProgress counts subtopic statuses; it includes subtopics invisible to the caller, giving counts only, no titles (TP-13).
type SubtopicProgress struct {
	Total            int `json:"total"`
	Todo             int `json:"todo"`
	InProgress       int `json:"in_progress"`
	AwaitingFeedback int `json:"awaiting_feedback"`
	Done             int `json:"done"`
	Cancelled        int `json:"cancelled"`
}

// SubtopicSummary is a subtopic entry in topic lists and details; parent and child statuses are independent.
type SubtopicSummary struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Visibility    string     `json:"visibility"`
	Status        string     `json:"status"`
	Mode          string     `json:"mode"`
	Owner         Owner      `json:"owner"`
	RunningAgents []string   `json:"running_agents,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

// LastMessage is the newest message of a topic, shown as a one-line preview on list rows.
type LastMessage struct {
	Kind       string `json:"kind"`
	AuthorID   string `json:"author_id"`
	AuthorName string `json:"author_name,omitempty"`
	BodyFormat string `json:"body_format"`
	// Excerpt is the message body with runs of whitespace collapsed; long bodies are cut server-side.
	Excerpt     string    `json:"excerpt"`
	Attachments int       `json:"attachments"`
	Sequence    int64     `json:"sequence"`
	CreatedAt   time.Time `json:"created_at"`
}

// Topic represents a topic resource. List responses populate basic fields, participants, last message, running agents, and batch-loaded subtopic summaries and progress.
type Topic struct {
	ID               string            `json:"id"`
	WorkspaceID      string            `json:"workspace_id"`
	ParentTopicID    string            `json:"parent_topic_id,omitempty"`
	Kind             string            `json:"kind"`
	Title            string            `json:"title"`
	Visibility       string            `json:"visibility"`
	Mode             string            `json:"mode"`
	Status           string            `json:"status"`
	Owner            Owner             `json:"owner"`
	Participants     []Participant     `json:"participants"`
	ProjectID        string            `json:"project_id,omitempty"`
	Group            *GroupSnapshot    `json:"group,omitempty"`
	Background       string            `json:"background,omitempty"`
	Subtopics        []SubtopicSummary `json:"subtopics"`
	SubtopicProgress *SubtopicProgress `json:"subtopic_progress,omitempty"`
	Fields           []fieldValue      `json:"fields,omitempty"`
	Round            *Round            `json:"round,omitempty"`
	Watermark        int64             `json:"watermark"`
	PendingWork      int               `json:"pending_work"`
	// LastMessage previews the newest message; list responses only.
	LastMessage *LastMessage `json:"last_message,omitempty"`
	// RunningAgents lists agents executing in this topic right now; list responses only.
	RunningAgents []string   `json:"running_agents,omitempty"`
	Creator       Owner      `json:"creator"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	StartedBy     string     `json:"started_by,omitempty"`
	CreatedBy     string     `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	// PinnedAt / ArchivedAt are the two list-operation switches; non-nil means active. They do not change topic status or visibility.
	PinnedAt   *time.Time `json:"pinned_at,omitempty"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	Version    int        `json:"version"`
}

// fieldValue is an extension field value; it aliases field.Value to keep the external JSON shape from drifting.
type fieldValue = field.Value

// Attachment is message attachment metadata; file content is downloaded via the file endpoint subject to topic visibility.
type Attachment struct {
	FileID      string    `json:"file_id"`
	Name        string    `json:"name"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	Checksum    string    `json:"checksum"`
	Status      string    `json:"status"`
	UploadedBy  string    `json:"uploaded_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// Message is a topic message. state is delivery/processing state, not topic completion.
type Message struct {
	ID           string               `json:"id"`
	TopicID      string               `json:"topic_id"`
	RoundID      string               `json:"round_id,omitempty"`
	Sequence     int64                `json:"sequence"`
	AuthorKind   string               `json:"author_kind"`
	AuthorID     string               `json:"author_id"`
	CausedBy     string               `json:"caused_by,omitempty"`
	BodyFormat   string               `json:"body_format"`
	Body         string               `json:"body"`
	Mentions     []string             `json:"mentions"`
	State        string               `json:"state"`
	Meta         map[string]any       `json:"meta,omitempty"`
	Blocks       []MessageBlock       `json:"blocks,omitempty"`
	Interactions []MessageInteraction `json:"interactions,omitempty"`
	Attachments  []Attachment         `json:"attachments"`
	WithdrawnAt  *time.Time           `json:"withdrawn_at,omitempty"`
	WithdrawnBy  string               `json:"withdrawn_by,omitempty"`
	CreatedAt    time.Time            `json:"created_at"`
}

// Round is a discussion round. silent is a derived value, not a state (see docs/ARCHITECTURE.md#5-state-machines).
type Round struct {
	ID        string     `json:"id"`
	TopicID   string     `json:"topic_id"`
	State     string     `json:"state"`
	Mode      string     `json:"mode"`
	OpenedAt  time.Time  `json:"opened_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	EndedBy   string     `json:"ended_by,omitempty"`
	InFlight  int        `json:"in_flight"`
	Cancelled int        `json:"cancelled_free_replies"`
	Watermark int64      `json:"watermark"`
	Silent    bool       `json:"silent"`
}

// WorkItem is logical work produced by one trigger decision and claimed by T05 for execution.
type WorkItem struct {
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspace_id"`
	TopicID          string     `json:"topic_id"`
	RoundID          string     `json:"round_id"`
	AgentID          string     `json:"agent_id"`
	SourceEventKey   string     `json:"source_event_key"`
	Triggers         []string   `json:"triggers"`
	TriggerMessageID string     `json:"trigger_message_id,omitempty"`
	TriggerHandoffID string     `json:"trigger_handoff_id,omitempty"`
	InputWatermark   int64      `json:"input_watermark"`
	OriginUserID     string     `json:"origin_user_id"`
	State            string     `json:"state"`
	Outcome          string     `json:"outcome,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	ClaimedAt        *time.Time `json:"claimed_at,omitempty"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

// MessageInput is the write representation of a message.
type MessageInput struct {
	BodyFormat    string         `json:"body_format"`
	Body          string         `json:"body"`
	Blocks        []MessageBlock `json:"blocks,omitempty"`
	Mentions      []string       `json:"mentions"`
	AttachmentIDs []string       `json:"attachment_ids"`
	// ClientMessageID is a client-generated message identifier; it prevents duplicate messages across idempotency-key retries (EX-05, TP-06).
	ClientMessageID string `json:"client_message_id"`
	// DeliveryMode controls handling when targeted agents are currently executing:
	// "" / "queue" uses the runtime's default (append or queue next); "interrupt" cancels active runs so this message runs immediately.
	DeliveryMode string `json:"delivery_mode,omitempty"`
	// BodyRefs are files referenced in the body (`attachment:<id>`), parsed by
	// normalizeMessageInput. They attach to the message like explicit attachment_ids, but an
	// unavailable file drops only that reference instead of failing the whole message (a body
	// reference may be a typo or a deleted historical file).
	BodyRefs []string `json:"-"`
	// ParkGate persists a workflow wait in the same transaction as its card.
	ParkGate GateCheckpoint `json:"-"`
	// Meta is server-only provenance for messages posted by an automation. It is not accepted
	// from the public message endpoint.
	Meta           map[string]any `json:"-"`
	LinkAutomation AutomationLink `json:"-"`
}

// ParticipantInput is the write representation of a participant.
type ParticipantInput struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// CreateInput creates a topic; the first message is persisted in the same transaction.
type CreateInput struct {
	// Title is generated by the control plane from the first message when omitted; an explicit title is kept as given.
	Title        string             `json:"title"`
	Visibility   string             `json:"visibility"`
	Mode         string             `json:"mode"`
	Owner        *ParticipantInput  `json:"owner"`
	Participants []ParticipantInput `json:"participants"`
	ProjectID    string             `json:"project_id"`
	GroupID      string             `json:"group_id"`
	FirstMessage MessageInput       `json:"first_message"`
	// SuppressWorkflowEvents keeps a workflow's private run topic from firing
	// topic.created recipes again.
	SuppressWorkflowEvents bool `json:"-"`
	// Hidden keeps an automation run topic out of topic lists; it stays reachable by id.
	Hidden bool                       `json:"-"`
	Fields map[string]json.RawMessage `json:"fields"`
}

// UpdateInput updates a topic. Only present fields are changed; participants is a full replacement.
type UpdateInput struct {
	Title        *string                    `json:"title"`
	Status       *string                    `json:"status"`
	Mode         *string                    `json:"mode"`
	Visibility   *string                    `json:"visibility"`
	Owner        *ParticipantInput          `json:"owner"`
	Participants *[]ParticipantInput        `json:"participants"`
	ProjectID    *string                    `json:"project_id"`
	Fields       map[string]json.RawMessage `json:"fields"`
	// Pinned / Archived are list operations: true pins/archives, false clears. Both require manage permission.
	Pinned   *bool `json:"pinned"`
	Archived *bool `json:"archived"`
	IfMatch  *int  `json:"-"`
}

// SubtopicInput creates a subtopic: the creator must specify owner and participants, which are not inherited from the parent; visibility follows the parent (TP-11).
type SubtopicInput struct {
	// Title is generated by the control plane from the background and first message when omitted; an explicit title is kept as given.
	Title        string                     `json:"title"`
	Mode         string                     `json:"mode"`
	Owner        ParticipantInput           `json:"owner"`
	Participants []ParticipantInput         `json:"participants"`
	Background   string                     `json:"background"`
	FirstMessage MessageInput               `json:"first_message"`
	Fields       map[string]json.RawMessage `json:"fields"`
}

// AgentMessageInput is T05's visible reply reporting a claimed work item.
type AgentMessageInput struct {
	TopicID       string         `json:"topic_id"`
	AgentID       string         `json:"agent_id"`
	WorkID        string         `json:"work_id"`
	RunID         string         `json:"run_id"`
	BodyFormat    string         `json:"body_format"`
	Body          string         `json:"body"`
	Blocks        []MessageBlock `json:"blocks,omitempty"`
	Mentions      []string       `json:"mentions"`
	AttachmentIDs []string       `json:"attachment_ids"`
	DedupeKey     string         `json:"dedupe_key"`
	RequestedBy   string         `json:"requested_by"`
}

// NoReplyInput is T05 reporting "judged but no visible reply"; it enters no chat and triggers no other Agent (TP-08).
type NoReplyInput struct {
	TopicID string `json:"topic_id"`
	AgentID string `json:"agent_id"`
	WorkID  string `json:"work_id"`
	RunID   string `json:"run_id"`
}

// ConsumeWorkInput is T05 consuming a work item after appending input to an in-flight run.
type ConsumeWorkInput struct {
	TopicID string `json:"topic_id"`
	AgentID string `json:"agent_id"`
	WorkID  string `json:"work_id"`
	RunID   string `json:"run_id"`
}

// CompleteRunReplyInput is T05 confirming that the run's own posted message is its visible reply.
type CompleteRunReplyInput struct {
	TopicID string `json:"topic_id"`
	AgentID string `json:"agent_id"`
	WorkID  string `json:"work_id"`
	RunID   string `json:"run_id"`
}

// FailWorkInput is T05 reporting a work failure; Retry=true returns the item to pending for another claim.
type FailWorkInput struct {
	TopicID string `json:"topic_id"`
	WorkID  string `json:"work_id"`
	Retry   bool   `json:"retry"`
}

// HandoffInput is a work group handoff request. ToAgentID is only used when
// the matched rule lets the current agent choose; Outcome selects a fixed rule.
type HandoffInput struct {
	TopicID         string         `json:"topic_id"`
	FromAgentID     string         `json:"from_agent_id"`
	ToAgentID       string         `json:"to_agent_id"`
	Outcome         string         `json:"outcome"`
	SourceRunID     string         `json:"source_run_id"`
	Note            string         `json:"note"`
	DedupeKey       string         `json:"dedupe_key"`
	RequestedBy     string         `json:"requested_by"`
	AutomationRunID string         `json:"-"`
	LinkAutomation  AutomationLink `json:"-"`
}

// RoutingDecision is the public record of one rule evaluation.
type RoutingDecision struct {
	ID             string    `json:"id"`
	TopicID        string    `json:"topic_id"`
	RoundID        string    `json:"round_id,omitempty"`
	SourceRunID    string    `json:"source_run_id,omitempty"`
	FromAgentID    string    `json:"from_agent_id"`
	RuleID         string    `json:"rule_id"`
	Outcome        string    `json:"outcome"`
	Action         string    `json:"action"`
	TargetAgentIDs []string  `json:"target_agent_ids"`
	AutomationID   string    `json:"automation_id,omitempty"`
	WorkflowRunID  string    `json:"workflow_run_id,omitempty"`
	DecidedBy      string    `json:"decided_by"`
	InputDigest    string    `json:"input_digest,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// HandoffResult is the effect of a handoff request. End decisions have no
// handoff, message or work item.
type HandoffResult struct {
	Decision  RoutingDecision `json:"decision"`
	HandoffID string          `json:"handoff_id,omitempty"`
	MessageID string          `json:"message_id,omitempty"`
	WorkItem  *WorkItem       `json:"work_item,omitempty"`
}

// ConclusionInput is an explicit conclusion a subtopic sends back to its parent.
type ConclusionInput struct {
	TopicID string `json:"topic_id"`
	Body    string `json:"body"`
}

// TopicList is a paged topic response.
type TopicList struct {
	Items      []Topic `json:"items"`
	NextCursor string  `json:"next_cursor,omitempty"`
	HasMore    bool    `json:"has_more"`
}

// MessageList is a catch-up message response.
type MessageList struct {
	Items   []Message `json:"items"`
	After   int64     `json:"after_sequence"`
	HasMore bool      `json:"has_more"`
}

// Topic kind identifiers distinguish standard collaboration topics from dedicated bot home topics.
const (
	KindStandard = "standard"
	KindBotHome  = "bot_home"
)

// Trigger sources; consistent with the Run.trigger enum.
const (
	TriggerMention      = "mention"
	TriggerDirect       = "direct"
	TriggerGroupFirst   = "group_first"
	TriggerGroupHandoff = "group_handoff"
	TriggerAutomation   = "automation"
	TriggerSchedule     = "schedule"
	TriggerFree         = "free"
	TriggerStart        = "start"

	// maxHandoffsPerRound bounds a forwarding loop while still allowing a
	// review to bounce between agents several times.
	maxHandoffsPerRound = 32
)

// explicitTriggers is "explicit work": ending the round does not cancel them, and an old round ending does not affect execution.
var explicitTriggers = []string{TriggerMention, TriggerDirect, TriggerGroupFirst, TriggerGroupHandoff, TriggerAutomation, TriggerSchedule, TriggerStart}

// visibilityValues / modeValues / statusValues are the stable enum values.
var (
	visibilityValues = map[string]bool{"public": true, "private": true}
	modeValues       = map[string]bool{"directed": true, "free": true}
	statusValues     = map[string]bool{
		"todo": true, "in_progress": true, "awaiting_feedback": true, "done": true, "cancelled": true,
	}
	participantKinds = map[string]bool{"user": true, "agent": true}
	bodyFormats      = map[string]bool{"markdown": true, "code": true, "attachment_only": true}
)

func invalid(field, reason string) error {
	return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": reason})
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func dedupeStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

// hasExplicitTrigger reports whether a work item contains explicit work; ending the round cancels only pure free replies.
func hasExplicitTrigger(triggers []string) bool {
	for _, trigger := range triggers {
		if containsString(explicitTriggers, trigger) {
			return true
		}
	}
	return false
}
