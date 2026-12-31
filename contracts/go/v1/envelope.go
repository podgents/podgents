package v1

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// SchemaVersion is the current event and error contract version; it appears in every event and
// every error response so clients can pick decoding rules. Unknown major versions are rejected.
const SchemaVersion = "v1"

// EventSourceKind is the kind of source that produced an event. It is for tracing only, not authorization.
type EventSourceKind string

const (
	SourceKindUser   EventSourceKind = "user"
	SourceKindAgent  EventSourceKind = "agent"
	SourceKindDaemon EventSourceKind = "daemon"
	SourceKindSystem EventSourceKind = "system"
)

// EventSource identifies the actor that triggered the event. ID is the user, agent, machine or daemon instance identifier.
type EventSource struct {
	Kind EventSourceKind `json:"kind"`
	ID   string          `json:"id"`
}

// Subject holds the business object IDs the event concerns. Fields are filled as needed per event type,
// but in-topic execution events must carry topic_id / agent_id, and execution events must carry run_id.
type Subject struct {
	TopicID     string `json:"topic_id,omitempty"`
	RoundID     string `json:"round_id,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	MachineID   string `json:"machine_id,omitempty"`
	RunID       string `json:"run_id,omitempty"`
	AttemptID   string `json:"attempt_id,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
	ReleaseID   string `json:"release_id,omitempty"`
	TargetID    string `json:"target_id,omitempty"`
	// App delivery: versions and builds have distinct IDs so clients need not guess from titles.
	AppID        string `json:"app_id,omitempty"`
	AppVersionID string `json:"app_version_id,omitempty"`
	BuildID      string `json:"build_id,omitempty"`
	// Projects and project tasks.
	ProjectID string `json:"project_id,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
}

// Causality fixes the event causal chain: trace_id spans one external request, correlation_id groups
// one logical unit of work (e.g. an agent run triggered by one user message), and input_watermark is
// the input watermark processed in this step.
type Causality struct {
	TraceID         string `json:"trace_id"`
	CorrelationID   string `json:"correlation_id,omitempty"`
	CausedByEventID string `json:"caused_by_event_id,omitempty"`
	InputWatermark  int64  `json:"input_watermark,omitempty"`
}

// Versions records the versions in effect when the event was produced, so "which config was used" need not be guessed.
type Versions struct {
	AgentConfigVersion int64  `json:"agent_config_version,omitempty"`
	AppConfigVersion   int64  `json:"app_config_version,omitempty"`
	SkillSetVersion    string `json:"skill_set_version,omitempty"`
	SecretRefVersion   string `json:"secret_ref_version,omitempty"`
	Tool               string `json:"tool,omitempty"`
	ToolVersion        string `json:"tool_version,omitempty"`
}

// EventEnvelope is the common envelope for all realtime and persisted events.
//
// Ordering and cursor: Sequence is assigned monotonically per workspace by the control plane and is the
// only ordering and resume cursor for clients. On reconnect a client reports the last processed sequence;
// the server replays from sequence+1, then switches to live.
type EventEnvelope struct {
	EventID       string          `json:"event_id"`
	Type          EventType       `json:"type"`
	SchemaVersion string          `json:"schema_version"`
	WorkspaceID   string          `json:"workspace_id"`
	Sequence      int64           `json:"sequence"`
	OccurredAt    time.Time       `json:"occurred_at"`
	Source        EventSource     `json:"source"`
	Subject       Subject         `json:"subject"`
	Causality     Causality       `json:"causality"`
	Versions      Versions        `json:"versions"`
	Payload       json.RawMessage `json:"payload"`
}

// Event validation errors; callers can classify them with errors.Is.
var (
	ErrEnvelopeInvalid  = errors.New("event envelope invalid")
	ErrUnknownEventType = errors.New("unknown event type")
	ErrPayloadMismatch  = errors.New("event payload does not match its type")
)

// Validate checks the envelope's general constraints and the minimum subject requirements for its event type.
// Producers may leave Sequence as 0 when submitting to the control plane (it is assigned there);
// consumers should use ValidateAssigned.
func (e EventEnvelope) Validate() error {
	if e.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: schema_version %q", ErrEnvelopeInvalid, e.SchemaVersion)
	}
	if e.EventID == "" {
		return fmt.Errorf("%w: event_id required", ErrEnvelopeInvalid)
	}
	if e.WorkspaceID == "" {
		return fmt.Errorf("%w: workspace_id required", ErrEnvelopeInvalid)
	}
	if e.Sequence < 0 {
		return fmt.Errorf("%w: sequence must not be negative", ErrEnvelopeInvalid)
	}
	if e.OccurredAt.IsZero() {
		return fmt.Errorf("%w: occurred_at required", ErrEnvelopeInvalid)
	}
	if _, off := e.OccurredAt.Zone(); off != 0 {
		return fmt.Errorf("%w: occurred_at must be UTC", ErrEnvelopeInvalid)
	}
	if !e.Source.Kind.valid() || e.Source.ID == "" {
		return fmt.Errorf("%w: source kind/id required", ErrEnvelopeInvalid)
	}
	if e.Causality.TraceID == "" {
		return fmt.Errorf("%w: causality.trace_id required", ErrEnvelopeInvalid)
	}
	payload, ok := PayloadFor(e.Type)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownEventType, e.Type)
	}
	if len(e.Payload) == 0 {
		return fmt.Errorf("%w: %s requires payload", ErrPayloadMismatch, e.Type)
	}
	if err := json.Unmarshal(e.Payload, payload); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrPayloadMismatch, e.Type, err)
	}
	for _, field := range requiredSubject[e.Type] {
		if valueOfSubject(e.Subject, field) == "" {
			return fmt.Errorf("%w: %s requires subject.%s", ErrEnvelopeInvalid, e.Type, field)
		}
	}
	return nil
}

// ValidateAssigned checks a published event that already has a sequence; used by clients and the replay API.
func (e EventEnvelope) ValidateAssigned() error {
	if err := e.Validate(); err != nil {
		return err
	}
	if e.Sequence <= 0 {
		return fmt.Errorf("%w: published event requires a positive sequence", ErrEnvelopeInvalid)
	}
	return nil
}

func (k EventSourceKind) valid() bool {
	switch k {
	case SourceKindUser, SourceKindAgent, SourceKindDaemon, SourceKindSystem:
		return true
	}
	return false
}

func valueOfSubject(s Subject, field string) string {
	switch field {
	case "topic_id":
		return s.TopicID
	case "round_id":
		return s.RoundID
	case "message_id":
		return s.MessageID
	case "agent_id":
		return s.AgentID
	case "machine_id":
		return s.MachineID
	case "run_id":
		return s.RunID
	case "attempt_id":
		return s.AttemptID
	case "operation_id":
		return s.OperationID
	case "release_id":
		return s.ReleaseID
	case "target_id":
		return s.TargetID
	case "app_id":
		return s.AppID
	case "app_version_id":
		return s.AppVersionID
	case "build_id":
		return s.BuildID
	case "project_id":
		return s.ProjectID
	case "task_id":
		return s.TaskID
	}
	return ""
}
