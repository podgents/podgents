// Package topic implements topics, subtopics, messages, discussion rounds, trigger
// decisions, work groups, and projects.
package topic

import (
	"slices"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// RequestMeta carries the request identity used for auditing.
type RequestMeta = identity.RequestMeta

// Actor is the subject of a write operation (user or agent acting for an originating user).
type Actor struct {
	Kind   string
	ID     string
	UserID string
	// RunID links a message posted with a run credential to that run.
	RunID string
}

// UserActor builds a user actor.
func UserActor(id string) Actor { return Actor{Kind: "user", ID: id, UserID: id} }

// AgentActor builds an agent actor with its originating user.
func AgentActor(agentID, userID string) Actor {
	return Actor{Kind: "agent", ID: agentID, UserID: userID}
}

// AgentRunActor builds an agent actor acting with a run credential.
func AgentRunActor(agentID, userID, runID string) Actor {
	return Actor{Kind: "agent", ID: agentID, UserID: userID, RunID: runID}
}

// Participant is a topic participant (user or agent).
type Participant struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	Avatar        string `json:"avatar,omitempty"`
	Role          string `json:"role"`
	IsBot         bool   `json:"is_bot,omitempty"`
	IsDirectModel bool   `json:"is_direct_model,omitempty"`
}

// DirectModelConfig describes the active model runtime attached to a direct-model topic.
type DirectModelConfig = modelcfg.DirectModelInfo

// Owner is the topic owner (user or agent).
type Owner struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// GroupSnapshot is the work group rule snapshot captured at topic creation.
type GroupSnapshot struct {
	GroupID             string         `json:"group_id"`
	Name                string         `json:"name"`
	Prompt              string         `json:"prompt"`
	FirstHandlerAgentID string         `json:"first_handler_agent_id,omitempty"`
	RoutingRules        []routing.Rule `json:"routing_rules"`
	Roster              []string       `json:"roster"`
}

// SubtopicProgress counts subtopic statuses across all children (counts only, no private titles).
type SubtopicProgress struct {
	Total            int `json:"total"`
	Todo             int `json:"todo"`
	InProgress       int `json:"in_progress"`
	AwaitingFeedback int `json:"awaiting_feedback"`
	Done             int `json:"done"`
	Cancelled        int `json:"cancelled"`
}

// SubtopicSummary is a subtopic entry in topic lists and details.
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

// LastMessage previews the newest message of a topic on list rows.
type LastMessage struct {
	Kind        string    `json:"kind"`
	AuthorID    string    `json:"author_id"`
	AuthorName  string    `json:"author_name,omitempty"`
	BodyFormat  string    `json:"body_format"`
	Excerpt     string    `json:"excerpt"`
	Attachments int       `json:"attachments"`
	Sequence    int64     `json:"sequence"`
	CreatedAt   time.Time `json:"created_at"`
}

// Topic represents a topic resource.
type Topic struct {
	ID               string             `json:"id"`
	WorkspaceID      string             `json:"workspace_id"`
	ParentTopicID    string             `json:"parent_topic_id,omitempty"`
	Kind             string             `json:"kind"`
	Title            string             `json:"title"`
	Visibility       string             `json:"visibility"`
	Mode             string             `json:"mode"`
	Status           string             `json:"status"`
	Owner            Owner              `json:"owner"`
	Participants     []Participant      `json:"participants"`
	ProjectID        string             `json:"project_id,omitempty"`
	Group            *GroupSnapshot     `json:"group,omitempty"`
	DirectModel      *DirectModelConfig `json:"direct_model,omitempty"`
	Background       string             `json:"background,omitempty"`
	Subtopics        []SubtopicSummary  `json:"subtopics"`
	SubtopicProgress *SubtopicProgress  `json:"subtopic_progress,omitempty"`
	Fields           []fieldValue       `json:"fields,omitempty"`
	Round            *Round             `json:"round,omitempty"`
	Watermark        int64              `json:"watermark"`
	PendingWork      int                `json:"pending_work"`
	LastMessage      *LastMessage       `json:"last_message,omitempty"`
	RunningAgents    []string           `json:"running_agents,omitempty"`
	Creator          Owner              `json:"creator"`
	StartedAt        *time.Time         `json:"started_at,omitempty"`
	StartedBy        string             `json:"started_by,omitempty"`
	CreatedBy        string             `json:"created_by"`
	CreatedAt        time.Time          `json:"created_at"`
	UpdatedAt        time.Time          `json:"updated_at"`
	PinnedAt         *time.Time         `json:"pinned_at,omitempty"`
	ArchivedAt       *time.Time         `json:"archived_at,omitempty"`
	Version          int                `json:"version"`
}

type fieldValue = field.Value

// Attachment is message attachment metadata.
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

// MessageQuote is the live viewer-scoped preview of a quoted message.
type MessageQuote struct {
	MessageID       string `json:"message_id,omitempty"`
	Sequence        int64  `json:"sequence,omitempty"`
	AuthorKind      string `json:"author_kind,omitempty"`
	AuthorID        string `json:"author_id,omitempty"`
	AuthorName      string `json:"author_name,omitempty"`
	Excerpt         string `json:"excerpt,omitempty"`
	AttachmentCount int    `json:"attachment_count,omitempty"`
	Withdrawn       bool   `json:"withdrawn,omitempty"`
	Restricted      bool   `json:"restricted,omitempty"`
}

// Message is a topic message.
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
	Quote        *MessageQuote        `json:"quote,omitempty"`
	Blocks       []MessageBlock       `json:"blocks,omitempty"`
	Interactions []MessageInteraction `json:"interactions,omitempty"`
	Attachments  []Attachment         `json:"attachments"`
	WithdrawnAt  *time.Time           `json:"withdrawn_at,omitempty"`
	WithdrawnBy  string               `json:"withdrawn_by,omitempty"`
	CreatedAt    time.Time            `json:"created_at"`

	// ClientMessageID identifies the original send on the author's withdrawal receipt.
	ClientMessageID string `json:"client_message_id,omitempty"`
}

// Round is a discussion round with derived silence status.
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

// WorkItem is logical work produced by one trigger decision for an agent.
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

// RoutingDecision is the public record of one routing rule evaluation.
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

// HandoffResult is the effect of a handoff request.
type HandoffResult struct {
	Decision  RoutingDecision `json:"decision"`
	HandoffID string          `json:"handoff_id,omitempty"`
	MessageID string          `json:"message_id,omitempty"`
	WorkItem  *WorkItem       `json:"work_item,omitempty"`
}

// TopicList is a paged topic response.
type TopicList struct {
	Items      []Topic `json:"items"`
	NextCursor string  `json:"next_cursor,omitempty"`
	HasMore    bool    `json:"has_more"`
}

// MessageLocation identifies a matching message within a topic.
type MessageLocation struct {
	ID       string `json:"id"`
	Sequence int64  `json:"sequence"`
}

type MessageList = MessagePage[Message]

// MessagePage advances by topic sequence for both search and catch-up reads.
type MessagePage[T any] struct {
	Items   []T   `json:"items"`
	After   int64 `json:"after_sequence"`
	HasMore bool  `json:"has_more"`
}

// Topic kind identifiers distinguish standard topics from bot home and project topics.
const (
	KindStandard    = "standard"
	KindBotHome     = "bot_home"
	KindProjectLead = "project_lead"
	KindProjectTask = "project_task"
)

// Trigger sources matching the Run.trigger enum.
const (
	TriggerMention      = "mention"
	TriggerDirect       = "direct"
	TriggerGroupFirst   = "group_first"
	TriggerGroupHandoff = "group_handoff"
	TriggerAutomation   = "automation"
	TriggerSchedule     = "schedule"
	TriggerFree         = "free"
	TriggerStart        = "start"

	maxHandoffsPerRound = 32
)

// explicitTriggers are preserved when a discussion round ends; only pure free replies are cancelled.
var explicitTriggers = []string{
	TriggerMention, TriggerDirect, TriggerGroupFirst, TriggerGroupHandoff,
	TriggerAutomation, TriggerSchedule, TriggerStart,
}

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
	return slices.Contains(values, want)
}

func dedupeStrings(values []string) []string {
	out := sqlkit.UniqueNonEmpty(values)
	if out == nil {
		return []string{}
	}
	return out
}

// hasExplicitTrigger reports whether triggers contain any explicit work source.
func hasExplicitTrigger(triggers []string) bool {
	for _, trigger := range triggers {
		if containsString(explicitTriggers, trigger) {
			return true
		}
	}
	return false
}
