package workflow

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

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
// Group recipes may use the first handler, a fixed roster member, or routing rules.
// Workspace recipes always name one fixed agent.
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
