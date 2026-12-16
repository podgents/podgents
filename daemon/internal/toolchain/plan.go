package toolchain

import (
	"encoding/json"
	"strings"
)

const (
	maxPlanSteps        = 50
	maxPlanTitleRunes   = 240
	maxPlanExplainRunes = 240
)

// PlanStep status constants.
const (
	PlanStepPending    = "pending"
	PlanStepInProgress = "in_progress"
	PlanStepCompleted  = "completed"
	PlanStepSkipped    = "skipped"
	PlanStepFailed     = "failed"
)

// PlanStep is one entry in a runtime's live execution plan or todo checklist.
type PlanStep struct {
	Title      string `json:"title"`
	Status     string `json:"status"`
	ActiveForm string `json:"active_form,omitempty"`
}

// Plan is the ordered checklist snapshot emitted by a runtime.
// Each update replaces the previous snapshot.
type Plan struct {
	Explanation string     `json:"explanation,omitempty"`
	Steps       []PlanStep `json:"steps"`
}

// isPlanToolName reports whether a runtime tool call manages the agent's execution checklist.
func isPlanToolName(name string) bool {
	normalized := normalizePlanToolName(name)
	switch normalized {
	case "update_steps", "updatesteps",
		"todowrite", "todo_write", "write_todos", "writetodos",
		"update_plan", "updateplan", "set_plan", "write_plan",
		"update_todos", "updatetodos", "set_todo_list", "manage_todo_list":
		return true
	default:
		return false
	}
}

func normalizePlanToolName(name string) string {
	trimmed := strings.ToLower(strings.TrimSpace(name))
	if trimmed == "" {
		return ""
	}
	if idx := strings.LastIndexAny(trimmed, ".:/"); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	return trimmed
}

// normalizePlanStatus maps runtime-specific step statuses to the canonical set.
func normalizePlanStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "completed", "complete", "done", "finished", "succeeded":
		return PlanStepCompleted
	case "in_progress", "inprogress", "in-progress", "running", "active", "working", "doing", "started":
		return PlanStepInProgress
	case "skipped", "skip", "cancelled", "canceled":
		return PlanStepSkipped
	case "failed", "error", "errored", "blocked":
		return PlanStepFailed
	default:
		return PlanStepPending
	}
}

// extractPlanFromToolArgs extracts a normalized checklist from todo/plan tool arguments.
func extractPlanFromToolArgs(toolName string, input map[string]any) (*Plan, bool) {
	if !isPlanToolName(toolName) || len(input) == 0 {
		return nil, false
	}
	return extractPlanFromMap(input)
}

// extractPlanFromMap parses a checklist from a map holding steps/todos/plan/entries/items/tasks.
func extractPlanFromMap(input map[string]any) (*Plan, bool) {
	if len(input) == 0 {
		return nil, false
	}
	explanation := ""
	if rawExplain, ok := input["explanation"].(string); ok {
		explanation = truncateRunes(rawExplain, maxPlanExplainRunes)
	}
	for _, key := range []string{"steps", "todos", "plan", "entries", "items", "tasks"} {
		if rawList, exists := input[key]; exists {
			if steps := parsePlanSteps(rawList); len(steps) > 0 {
				return &Plan{Explanation: explanation, Steps: steps}, true
			}
		}
	}
	return nil, false
}

// extractPlanFromRaw decodes a JSON array (or object wrapping an array) into a normalized Plan.
func extractPlanFromRaw(raw json.RawMessage, explanation string) (*Plan, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, false
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, false
	}
	if m, ok := value.(map[string]any); ok {
		plan, ok := extractPlanFromMap(m)
		if !ok {
			return nil, false
		}
		if plan.Explanation == "" && strings.TrimSpace(explanation) != "" {
			plan.Explanation = truncateRunes(explanation, maxPlanExplainRunes)
		}
		return plan, true
	}
	steps := parsePlanSteps(value)
	if len(steps) == 0 {
		return nil, false
	}
	return &Plan{
		Explanation: truncateRunes(explanation, maxPlanExplainRunes),
		Steps:       steps,
	}, true
}

func parsePlanSteps(raw any) []PlanStep {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	steps := make([]PlanStep, 0, min(len(list), maxPlanSteps))
	for _, entry := range list {
		if len(steps) >= maxPlanSteps {
			break
		}
		item, ok := entry.(map[string]any)
		if !ok {
			if str, ok := entry.(string); ok {
				title := truncateRunes(str, maxPlanTitleRunes)
				if title != "" {
					steps = append(steps, PlanStep{Title: title, Status: PlanStepPending})
				}
			}
			continue
		}
		title := firstStringField(item, "title", "content", "step", "text", "subject", "description", "task", "name")
		title = truncateRunes(title, maxPlanTitleRunes)
		if title == "" {
			continue
		}
		status := ""
		if rawStatus, ok := item["status"].(string); ok {
			status = normalizePlanStatus(rawStatus)
		} else if done, ok := item["completed"].(bool); ok && done {
			status = PlanStepCompleted
		} else if done, ok := item["done"].(bool); ok && done {
			status = PlanStepCompleted
		} else {
			status = PlanStepPending
		}
		activeForm := truncateRunes(firstStringField(item, "activeForm", "active_form"), maxPlanTitleRunes)
		if activeForm == title {
			activeForm = ""
		}
		steps = append(steps, PlanStep{
			Title:      title,
			Status:     status,
			ActiveForm: activeForm,
		})
	}
	return steps
}

func firstStringField(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := m[key].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// truncateRunes trims whitespace and caps text by Unicode rune count without splitting UTF-8 characters.
func truncateRunes(text string, limit int) string {
	trimmed := strings.TrimSpace(text)
	if limit <= 0 || trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= limit {
		return trimmed
	}
	return string(runes[:limit]) + "…"
}

func planDigest(plan *Plan) string {
	if plan == nil || len(plan.Steps) == 0 {
		return ""
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return ""
	}
	return string(data)
}
