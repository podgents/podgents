// Package workflow implements user-facing automation recipes: agent tasks, natural-language
// conditions, loops with an explicit break, and manual or scheduled triggers.
package workflow

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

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
// event. Exactly the fields for the selected mode are meaningful; normalization
// clears the rest so the stored JSON is stable.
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

// Workflow is the stored recipe. LastRun is a denormalized summary for list views.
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

// normalizeWrite validates and canonicalizes a recipe. hasGroup decides whether agent steps
// target the group roster (empty agent_id) or must name a single agent.
func normalizeWrite(in *Write, now time.Time, hasGroup bool) (*time.Time, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, invalid("name", "name_required")
	}
	if utf8.RuneCountInString(in.Name) > maxNameRunes {
		return nil, invalid("name", "name_too_long")
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > maxDescription {
		return nil, invalid("description", "description_too_long")
	}
	in.Icon = strings.TrimSpace(in.Icon)
	if in.Icon == "" {
		in.Icon = "sparkles"
	}
	if !iconNames[in.Icon] {
		return nil, invalid("icon", "unknown_icon")
	}
	in.Color = strings.TrimSpace(in.Color)
	if in.Color == "" {
		in.Color = "terra"
	}
	if !colorNames[in.Color] {
		return nil, invalid("color", "unknown_color")
	}
	if err := normalizeTrigger(&in.Trigger, now); err != nil {
		return nil, err
	}
	if in.Steps == nil {
		in.Steps = []Step{}
	}
	if (in.Trigger.Kind == TriggerSchedule || in.Trigger.Kind == TriggerEvent) && len(in.Steps) == 0 {
		return nil, invalid("steps", "steps_required")
	}
	if err := normalizeRecipe(in.Steps, hasGroup); err != nil {
		return nil, err
	}
	if !in.Enabled || in.Trigger.Kind != TriggerSchedule {
		return nil, nil
	}
	return NextRun(in.Trigger, now)
}

func normalizeRecipe(steps []Step, hasGroup bool) error {
	seen := map[string]bool{}
	count := 0
	if err := normalizeSteps(steps, hasGroup, 0, false, seen, &count); err != nil {
		return err
	}
	if len(steps) > 0 {
		switch steps[0].Kind {
		case StepHandoff:
			return invalid("steps", "handoff_first_step")
		case StepAgent:
			if steps[0].Target == TargetRule {
				return invalid("steps", "rule_first_step")
			}
		}
	}
	return nil
}

func normalizeTrigger(trigger *Trigger, now time.Time) error {
	trigger.Kind = strings.TrimSpace(trigger.Kind)
	if trigger.Kind == "" {
		trigger.Kind = "manual"
	}
	switch trigger.Kind {
	case TriggerManual:
		*trigger = Trigger{Kind: TriggerManual}
		return nil
	case TriggerEvent:
		trigger.Event = strings.TrimSpace(trigger.Event)
		if !eventKinds[trigger.Event] {
			return invalid("trigger", "unknown_event")
		}
		*trigger = Trigger{Kind: TriggerEvent, Event: trigger.Event}
		return nil
	case TriggerSchedule:
	default:
		return invalid("trigger", "unknown_trigger")
	}
	trigger.Event = ""
	trigger.Mode = strings.TrimSpace(trigger.Mode)
	trigger.Timezone = strings.TrimSpace(trigger.Timezone)
	if trigger.Timezone == "" {
		trigger.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(trigger.Timezone); err != nil {
		return invalid("trigger", "invalid_timezone")
	}
	switch trigger.Mode {
	case "cron":
		trigger.Cron = strings.TrimSpace(trigger.Cron)
		if trigger.Cron == "" {
			return invalid("trigger", "cron_required")
		}
		if _, err := parseCron(trigger.Cron); err != nil {
			return invalid("trigger", "invalid_cron")
		}
		trigger.At = ""
		trigger.IntervalMinutes = 0
	case "at":
		trigger.At = strings.TrimSpace(trigger.At)
		at, err := time.Parse(time.RFC3339, trigger.At)
		if err != nil {
			return invalid("trigger", "invalid_time")
		}
		if !at.After(now) {
			return invalid("trigger", "time_must_be_future")
		}
		trigger.Cron = ""
		trigger.IntervalMinutes = 0
	case "interval":
		if trigger.IntervalMinutes < 1 || trigger.IntervalMinutes > 525600 {
			return invalid("trigger", "invalid_interval")
		}
		trigger.Cron = ""
		trigger.At = ""
	default:
		return invalid("trigger", "unknown_schedule_mode")
	}
	return nil
}

func normalizeSteps(steps []Step, hasGroup bool, depth int, inLoop bool, seen map[string]bool, count *int) error {
	if depth > maxStepDepth {
		return invalid("steps", "too_deep")
	}
	for index := range steps {
		step := &steps[index]
		step.ID = strings.TrimSpace(step.ID)
		if step.ID == "" {
			step.ID = uuid.NewString()
		}
		if seen[step.ID] {
			return invalid("steps", "duplicate_step_id")
		}
		seen[step.ID] = true
		*count++
		if *count > maxSteps {
			return invalid("steps", "too_many_steps")
		}
		step.Kind = strings.TrimSpace(step.Kind)
		if !stepKinds[step.Kind] {
			return invalid("steps", "unknown_step_kind")
		}
		switch step.Kind {
		case StepAgent:
			step.AgentID = strings.TrimSpace(step.AgentID)
			step.Target = strings.TrimSpace(step.Target)
			step.Outcome = strings.TrimSpace(step.Outcome)
			step.Note = strings.TrimSpace(step.Note)
			step.Instruction = strings.TrimSpace(step.Instruction)
			if step.Instruction == "" {
				return invalid("steps", "instruction_required")
			}
			if utf8.RuneCountInString(step.Instruction) > maxInstruction {
				return invalid("steps", "instruction_too_long")
			}
			if err := normalizeAgentTarget(step, hasGroup); err != nil {
				return err
			}
		case StepHumanGate:
			if err := normalizeGate(step); err != nil {
				return err
			}
		case StepHandoff:
			if !hasGroup {
				return invalid("steps", "handoff_requires_group")
			}
			step.AgentID = strings.TrimSpace(step.AgentID)
			step.Outcome = strings.TrimSpace(step.Outcome)
			step.Note = strings.TrimSpace(step.Note)
			step.Target = ""
			step.Instruction = ""
			if step.AgentID != "" {
				if _, err := uuid.Parse(step.AgentID); err != nil {
					return invalid("steps", "invalid_agent_id")
				}
			}
			if utf8.RuneCountInString(step.Outcome) > maxOutcome || hasControl(step.Outcome) {
				return invalid("steps", "invalid_outcome")
			}
			if utf8.RuneCountInString(step.Note) > maxHandoffNote {
				return invalid("steps", "note_too_long")
			}
		case StepCondition:
			step.Condition = strings.TrimSpace(step.Condition)
			if step.Condition == "" {
				return invalid("steps", "condition_required")
			}
			if utf8.RuneCountInString(step.Condition) > maxCondition {
				return invalid("steps", "condition_too_long")
			}
			if err := normalizeSteps(step.TrueSteps, hasGroup, depth+1, inLoop, seen, count); err != nil {
				return err
			}
			if err := normalizeSteps(step.FalseSteps, hasGroup, depth+1, inLoop, seen, count); err != nil {
				return err
			}
		case StepLoop:
			step.Condition = strings.TrimSpace(step.Condition)
			if utf8.RuneCountInString(step.Condition) > maxCondition {
				return invalid("steps", "condition_too_long")
			}
			if step.MaxIterations == 0 {
				step.MaxIterations = defaultLoopRepeats
			}
			if step.MaxIterations < 1 || step.MaxIterations > maxLoopIterations {
				return invalid("steps", "invalid_iterations")
			}
			if len(step.Body) == 0 {
				return invalid("steps", "loop_body_required")
			}
			if err := normalizeSteps(step.Body, hasGroup, depth+1, true, seen, count); err != nil {
				return err
			}
		case StepBreak:
			if !inLoop {
				return invalid("steps", "break_outside_loop")
			}
		}
	}
	return nil
}

// normalizeAgentTarget validates how an agent step chooses its executor.
//
// Group recipes may use the first handler, a fixed roster member, or the
// group's routing rules. Workspace recipes always name one agent.
func normalizeAgentTarget(step *Step, hasGroup bool) error {
	if !hasGroup {
		if step.Target != "" && step.Target != TargetFixed {
			return invalid("steps", "unknown_target")
		}
		step.Target = TargetFixed
		step.Outcome = ""
		step.Note = ""
		if step.AgentID == "" {
			return invalid("steps", "agent_required")
		}
		if _, err := uuid.Parse(step.AgentID); err != nil {
			return invalid("steps", "invalid_agent_id")
		}
		return nil
	}
	switch step.Target {
	case "", TargetFirst:
		step.AgentID = ""
	case TargetRule:
		if step.AgentID != "" {
			if _, err := uuid.Parse(step.AgentID); err != nil {
				return invalid("steps", "invalid_agent_id")
			}
		}
	case TargetFixed:
		if step.AgentID == "" {
			return invalid("steps", "agent_required")
		}
		if _, err := uuid.Parse(step.AgentID); err != nil {
			return invalid("steps", "invalid_agent_id")
		}
	default:
		return invalid("steps", "unknown_target")
	}
	if step.Target != TargetRule {
		step.Outcome = ""
		step.Note = ""
	}
	step.Note = ""
	if utf8.RuneCountInString(step.Outcome) > maxOutcome || hasControl(step.Outcome) {
		return invalid("steps", "invalid_outcome")
	}
	return nil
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
