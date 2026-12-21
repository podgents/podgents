// Package workflow implements user-facing automation recipes: agent tasks, natural-language
// conditions, loops with an explicit break, and manual or scheduled triggers.
package workflow

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

const (
	StepAgent     = "agent"
	StepCondition = "condition"
	StepLoop      = "loop"
	StepBreak     = "break"
	StepHandoff   = "handoff"
	StepHumanGate = "human_gate"

	TargetFirst = "first"
	TargetFixed = "fixed"
	TargetRule  = "rule"

	StatusWaiting   = "waiting"
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"

	maxNameRunes       = 80
	maxDescription     = 500
	maxInstruction     = 8000
	maxCondition       = 2000
	maxOutcome         = 40
	maxHandoffNote     = 2000
	maxSteps           = 64
	maxStepDepth       = 4
	maxLoopIterations  = 50
	defaultLoopRepeats = 5
)

var stepKinds = map[string]bool{
	StepAgent: true, StepCondition: true, StepLoop: true, StepBreak: true, StepHandoff: true, StepHumanGate: true,
}

var iconNames = map[string]bool{
	"sparkles": true, "bot": true, "cloud": true, "leaf": true, "sun": true, "moon": true,
	"zap": true, "globe": true, "palette": true, "code": true, "chart": true, "mail": true,
	"bell": true, "compass": true, "hammer": true, "rocket": true,
}

var colorNames = map[string]bool{
	"terra": true, "jade": true, "sky": true, "amber": true, "plum": true, "sage": true,
}

const (
	TriggerManual   = "manual"
	TriggerSchedule = "schedule"
	TriggerEvent    = "event"

	EventTopicCreated   = "topic.created"
	EventMessagePosted  = "message.posted"
	EventHandoffCreated = "handoff.created"
)

var eventKinds = map[string]bool{
	EventTopicCreated: true, EventMessagePosted: true, EventHandoffCreated: true,
}

// Trigger is a manual start, one of the three schedule shapes, or a collaboration
// event. Normalization clears unused fields so the stored JSON is stable.
type Trigger struct {
	Kind            string `json:"kind"`
	Mode            string `json:"mode,omitempty"`
	Cron            string `json:"cron,omitempty"`
	At              string `json:"at,omitempty"`
	IntervalMinutes int    `json:"interval_minutes,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	Event           string `json:"event,omitempty"`
}

// Step is one node in the recipe tree. Condition branches and loop bodies nest their own steps.
// Target selects how an agent step picks its executor; handoff steps always use the
// work group's routing rules.
type Step struct {
	ID            string             `json:"id"`
	Kind          string             `json:"kind"`
	AgentID       string             `json:"agent_id,omitempty"`
	Target        string             `json:"target,omitempty"`
	Instruction   string             `json:"instruction,omitempty"`
	Gate          topic.MessageBlock `json:"gate,omitempty"`
	Condition     string             `json:"condition,omitempty"`
	Outcome       string             `json:"outcome,omitempty"`
	Note          string             `json:"note,omitempty"`
	MaxIterations int                `json:"max_iterations,omitempty"`
	TrueSteps     []Step             `json:"true_steps,omitempty"`
	FalseSteps    []Step             `json:"false_steps,omitempty"`
	Body          []Step             `json:"body,omitempty"`
}

// Workflow is the stored recipe. LastRun fields provide denormalized summaries for list views.
type Workflow struct {
	ID              string     `json:"id"`
	WorkspaceID     string     `json:"workspace_id"`
	WorkGroupID     string     `json:"work_group_id,omitempty"`
	WorkGroupName   string     `json:"work_group_name,omitempty"`
	BotAgentID      string     `json:"bot_agent_id,omitempty"`
	TargetTopicID   string     `json:"target_topic_id,omitempty"`
	SilentOnNoReply bool       `json:"silent_on_no_reply"`
	SlotID          string     `json:"slot_id,omitempty"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	Icon            string     `json:"icon"`
	Color           string     `json:"color"`
	Enabled         bool       `json:"enabled"`
	HideTopic       bool       `json:"hide_topic"`
	Trigger         Trigger    `json:"trigger"`
	Steps           []Step     `json:"steps"`
	NextRunAt       *time.Time `json:"next_run_at,omitempty"`
	ArchivedAt      *time.Time `json:"archived_at,omitempty"`
	LastRunAt       *time.Time `json:"last_run_at,omitempty"`
	LastRunStatus   string     `json:"last_run_status,omitempty"`
	RunCount        int        `json:"run_count"`
	CreatedBy       string     `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Version         int        `json:"version"`
}

// Write is the full replacement payload for creating or updating a recipe.
type Write struct {
	WorkGroupID     string  `json:"work_group_id"`
	BotAgentID      string  `json:"bot_agent_id,omitempty"`
	TargetTopicID   string  `json:"target_topic_id,omitempty"`
	SilentOnNoReply *bool   `json:"silent_on_no_reply,omitempty"`
	SlotID          string  `json:"slot_id,omitempty"`
	Name            string  `json:"name"`
	Description     string  `json:"description"`
	Icon            string  `json:"icon"`
	Color           string  `json:"color"`
	Enabled         bool    `json:"enabled"`
	HideTopic       bool    `json:"hide_topic"`
	Trigger         Trigger `json:"trigger"`
	Steps           []Step  `json:"steps"`
}

// Run is one execution of a recipe.
type Run struct {
	ID                string          `json:"id"`
	WorkspaceID       string          `json:"workspace_id"`
	WorkflowID        string          `json:"workflow_id"`
	Status            string          `json:"status"`
	Trigger           string          `json:"trigger"`
	Input             string          `json:"input"`
	Output            string          `json:"output"`
	Error             string          `json:"error"`
	TopicID           string          `json:"topic_id,omitempty"`
	DefinitionVersion int             `json:"definition_version,omitempty"`
	Definition        json.RawMessage `json:"-"`
	CreatedBy         string          `json:"created_by,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	StartedAt         *time.Time      `json:"started_at,omitempty"`
	FinishedAt        *time.Time      `json:"finished_at,omitempty"`
	Steps             []RunStep       `json:"steps,omitempty"`
}

// RunStep is the persisted trace of one node, including each loop iteration.
type RunStep struct {
	ID           string      `json:"id"`
	StepID       string      `json:"step_id"`
	ParentStepID string      `json:"parent_step_id,omitempty"`
	Kind         string      `json:"kind"`
	Status       string      `json:"status"`
	Iteration    int         `json:"iteration,omitempty"`
	Input        string      `json:"input,omitempty"`
	Output       string      `json:"output,omitempty"`
	Error        string      `json:"error,omitempty"`
	DecisionID   string      `json:"decision_id,omitempty"`
	MessageID    string      `json:"message_id,omitempty"`
	BlockID      string      `json:"block_id,omitempty"`
	Result       *GateResult `json:"result,omitempty"`
	CreatedAt    time.Time   `json:"created_at"`
	StartedAt    *time.Time  `json:"started_at,omitempty"`
	FinishedAt   *time.Time  `json:"finished_at,omitempty"`
}

func invalid(field, reason string) error {
	return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": reason})
}

func notFound() error { return v1.NewAPIError(v1.ErrNotFound, nil) }

func unavailable() error { return v1.NewAPIError(v1.ErrUnavailable, nil) }

func conflict(reason string) error {
	return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": reason})
}

func forbidden(reason string) error {
	return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": reason})
}

// mapUnavailable preserves API errors and converts infrastructure errors to unavailable.
func mapUnavailable(err error) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return unavailable()
}

func fillBotStepAgents(steps []Step, botAgentID string) {
	if botAgentID == "" {
		return
	}
	for i := range steps {
		if steps[i].Kind == StepAgent && strings.TrimSpace(steps[i].AgentID) == "" {
			steps[i].AgentID = botAgentID
		}
		fillBotStepAgents(steps[i].TrueSteps, botAgentID)
		fillBotStepAgents(steps[i].FalseSteps, botAgentID)
		fillBotStepAgents(steps[i].Body, botAgentID)
	}
}

func firstStepInstruction(steps []Step) string {
	for _, step := range steps {
		if step.Kind == StepAgent && strings.TrimSpace(step.Instruction) != "" {
			return strings.TrimSpace(step.Instruction)
		}
		if s := firstStepInstruction(step.TrueSteps); s != "" {
			return s
		}
		if s := firstStepInstruction(step.FalseSteps); s != "" {
			return s
		}
		if s := firstStepInstruction(step.Body); s != "" {
			return s
		}
	}
	return ""
}

func hasControl(value string) bool {
	for _, r := range value {
		if r < 0x20 && r != '\n' && r != '\t' {
			return true
		}
	}
	return false
}

func decodeSteps(raw []byte) ([]Step, error) {
	if len(raw) == 0 {
		return []Step{}, nil
	}
	var steps []Step
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, err
	}
	if steps == nil {
		steps = []Step{}
	}
	return steps, nil
}

// truncateRunes keeps prompt context bounded without splitting a UTF-8 rune.
func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "…"
}

func utcPtr(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}
