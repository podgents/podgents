package topic

import (
	"encoding/json"

	"github.com/podgents/podgents/server/internal/modelcfg"
)

// DirectModelInput specifies a direct-model preset and optional per-topic overrides.
type DirectModelInput = modelcfg.DirectModelSelection

// MessageInput is the write representation of a message.
type MessageInput struct {
	BodyFormat    string         `json:"body_format"`
	Body          string         `json:"body"`
	Blocks        []MessageBlock `json:"blocks,omitempty"`
	Mentions      []string       `json:"mentions"`
	AttachmentIDs []string       `json:"attachment_ids"`
	// ClientMessageID prevents duplicate messages across idempotency-key retries.
	ClientMessageID string `json:"client_message_id"`
	// ReplyToMessageID optionally references an earlier message in the same topic.
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
	// DeliveryMode controls handling when targeted agents are currently executing ("" / "queue" / "interrupt").
	DeliveryMode string `json:"delivery_mode,omitempty"`
	// BodyRefs are files referenced in the body (attachment:<id>), parsed by normalizeMessageInput.
	BodyRefs []string `json:"-"`
	// ParkGate persists a workflow wait in the same transaction as its card.
	ParkGate GateCheckpoint `json:"-"`
	// Meta is server-only provenance for messages posted by an automation.
	Meta           map[string]any `json:"-"`
	LinkAutomation AutomationLink `json:"-"`
}

// ParticipantInput is the write representation of a participant.
type ParticipantInput struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// CreateInput creates a topic with its first message persisted in the same transaction.
type CreateInput struct {
	Title        string             `json:"title"`
	Visibility   string             `json:"visibility"`
	Mode         string             `json:"mode"`
	Owner        *ParticipantInput  `json:"owner"`
	Participants []ParticipantInput `json:"participants"`
	ProjectID    string             `json:"project_id"`
	GroupID      string             `json:"group_id"`
	DirectModel  *DirectModelInput  `json:"direct_model,omitempty"`
	FirstMessage MessageInput       `json:"first_message"`
	// SuppressWorkflowEvents keeps a workflow's private run topic from firing topic.created recipes again.
	SuppressWorkflowEvents bool `json:"-"`
	// Hidden keeps an automation run topic out of topic lists while remaining reachable by ID.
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
	DirectModel  *DirectModelInput          `json:"direct_model,omitempty"`
	Fields       map[string]json.RawMessage `json:"fields"`
	Pinned       *bool                      `json:"pinned"`
	Archived     *bool                      `json:"archived"`
	IfMatch      *int                       `json:"-"`
}

// SubtopicInput creates a subtopic; owner and participants are explicit and visibility follows the parent.
type SubtopicInput struct {
	Title        string                     `json:"title"`
	Mode         string                     `json:"mode"`
	Owner        ParticipantInput           `json:"owner"`
	Participants []ParticipantInput         `json:"participants"`
	Background   string                     `json:"background"`
	FirstMessage MessageInput               `json:"first_message"`
	Fields       map[string]json.RawMessage `json:"fields"`
}

// AgentMessageInput is the executor's visible reply reporting a claimed work item.
type AgentMessageInput struct {
	TopicID          string         `json:"topic_id"`
	AgentID          string         `json:"agent_id"`
	WorkID           string         `json:"work_id"`
	RunID            string         `json:"run_id"`
	BodyFormat       string         `json:"body_format"`
	Body             string         `json:"body"`
	Blocks           []MessageBlock `json:"blocks,omitempty"`
	Mentions         []string       `json:"mentions"`
	AttachmentIDs    []string       `json:"attachment_ids"`
	ReplyToMessageID string         `json:"reply_to_message_id,omitempty"`
	DedupeKey        string         `json:"dedupe_key"`
	RequestedBy      string         `json:"requested_by"`
}

// NoReplyInput reports that an agent judged a work item without posting a visible reply.
type NoReplyInput struct {
	TopicID string `json:"topic_id"`
	AgentID string `json:"agent_id"`
	WorkID  string `json:"work_id"`
	RunID   string `json:"run_id"`
}

// ConsumeWorkInput consumes a work item after appending input to an in-flight run.
type ConsumeWorkInput struct {
	TopicID string `json:"topic_id"`
	AgentID string `json:"agent_id"`
	WorkID  string `json:"work_id"`
	RunID   string `json:"run_id"`
}

// CompleteRunReplyInput confirms that a run's own posted message is its visible reply.
type CompleteRunReplyInput struct {
	TopicID string `json:"topic_id"`
	AgentID string `json:"agent_id"`
	WorkID  string `json:"work_id"`
	RunID   string `json:"run_id"`
}

// FailWorkInput reports a work failure; Retry=true returns the item to pending for another claim.
type FailWorkInput struct {
	TopicID string `json:"topic_id"`
	WorkID  string `json:"work_id"`
	Retry   bool   `json:"retry"`
}

// HandoffInput is a work group handoff request.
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

// ConclusionInput is an explicit conclusion a subtopic posts back to its parent.
type ConclusionInput struct {
	TopicID string `json:"topic_id"`
	Body    string `json:"body"`
}
