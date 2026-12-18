package toolchain

import (
	"encoding/json"
	"strings"
	"time"
)

// detectAntigravityNoModelOutput catches Antigravity's standalone executor construction banner
// (including repeated banners across queued prompts) when a prompt runs without a valid model
// and still returns end_turn.
func detectAntigravityNoModelOutput(output string, sawToolCalls bool) (string, bool) {
	if sawToolCalls {
		return "", false
	}
	firstBanner := ""
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		cleaned, ok := parseAntigravityNoModelLine(trimmed)
		if !ok {
			return "", false
		}
		if firstBanner == "" {
			firstBanner = cleaned
		}
	}
	if firstBanner == "" {
		return "", false
	}
	return firstBanner, true
}

func parseAntigravityNoModelLine(trimmed string) (string, bool) {
	if len(trimmed) > 300 {
		return "", false
	}
	cleaned := strings.TrimPrefix(trimmed, "⚠️")
	cleaned = strings.TrimPrefix(cleaned, "⚠")
	cleaned = strings.TrimSpace(cleaned)
	lower := strings.ToLower(cleaned)
	if !strings.HasPrefix(lower, "failed to construct executor:") {
		return "", false
	}
	if strings.Contains(lower, "plan model not specified") || strings.Contains(lower, "must specify a valid model") {
		return cleaned, true
	}
	return "", false
}

// sessionUpdates translates session/update notifications into platform events.
func (a acpAdapter) sessionUpdates(session *acpSession, params json.RawMessage, run *Run, now time.Time) []Event {
	if session != nil {
		session.mu.Lock()
		ignore := session.replayingHistory || session.finished
		session.mu.Unlock()
		if ignore {
			return nil
		}
	}
	var payload struct {
		SessionID string    `json:"sessionId"`
		Update    acpUpdate `json:"update"`
	}
	if err := json.Unmarshal(params, &payload); err != nil {
		return nil
	}
	update := payload.Update
	events := make([]Event, 0, 2)
	switch update.SessionUpdate {
	case "agent_message_chunk":
		text := extractACPContentText(update.Content)
		if text == "" {
			return nil
		}
		// ACP message chunks are incremental: preserve leading/trailing spaces between tokens.
		run.appendResult(text)
		events = append(events, Event{At: now, Kind: EventAssistantMessage, RawType: "acp.message", Text: text})
	case "agent_thought_chunk":
		events = append(events, Event{At: now, Kind: EventProgress, RawType: "acp.thought"})
	case "plan", "plan_update":
		plan, ok := extractPlanFromRaw(update.Entries, update.Explanation)
		if !ok {
			plan, ok = extractPlanFromRaw(update.Steps, update.Explanation)
		}
		if !ok {
			plan, ok = extractPlanFromRaw(update.Content, update.Explanation)
		}
		if ok && run.recordPlan(plan) {
			events = append(events, Event{
				At: now, Kind: EventPlanUpdated, RawType: "acp." + update.SessionUpdate,
				Plan: plan,
			})
		}
	case "tool_call":
		name := acpToolName(update, "")
		input := acpToolInput(update)
		if isPlanToolName(name) {
			run.markPlanToolCall(update.ToolCallID)
			if plan, ok := extractPlanFromToolArgs(name, input); ok && run.recordPlan(plan) {
				events = append(events, Event{
					At: now, Kind: EventPlanUpdated, RawType: "acp.plan_tool",
					Plan: plan,
				})
			}
			return events
		}
		run.noteToolName(update.ToolCallID, name)
		summary := truncate(update.Title, 200)
		if summary == "" {
			summary = summarizeArgs(input)
		}
		events = append(events, Event{
			At: now, Kind: EventToolStarted, RawType: "acp.tool_call",
			ToolCall: &ToolCall{
				ID: update.ToolCallID, Name: name, Status: "started",
				ArgsDigest: digestValues(input), Summary: summary,
			},
		})
	case "tool_call_update":
		name := acpToolName(update, run.toolName(update.ToolCallID))
		if run.isPlanToolCall(update.ToolCallID) || isPlanToolName(name) {
			run.markPlanToolCall(update.ToolCallID)
			if plan, ok := extractPlanFromMap(acpToolInput(update)); ok && run.recordPlan(plan) {
				events = append(events, Event{
					At: now, Kind: EventPlanUpdated, RawType: "acp.plan_tool",
					Plan: plan,
				})
			}
			return events
		}
		statusLower := strings.ToLower(strings.TrimSpace(update.Status))
		switch statusLower {
		case "in_progress", "pending", "running", "started":
			return nil
		}
		status := "succeeded"
		if statusLower == "failed" || statusLower == "error" || statusLower == "cancelled" || statusLower == "canceled" {
			status = "failed"
		}
		out := resultText(update.RawOutput)
		if out == "" {
			out = extractACPContentText(update.Content)
		}
		call := &ToolCall{ID: update.ToolCallID, Name: name, Status: status}
		if out != "" {
			call.ResultDigest = digestValues(out)
			call.Result = truncate(out, resultLogLimit)
		}
		events = append(events, Event{
			At: now, Kind: EventToolFinished, RawType: "acp.tool_call_update",
			ToolCall: call,
		})
	case "usage_update":
		var used, size int64
		if update.Used != nil && *update.Used > 0 {
			used = *update.Used
		}
		if update.Size != nil && *update.Size > 0 {
			size = *update.Size
		}
		if usage, ok := parseACPUsagePayload(update.Usage); ok {
			if used > 0 {
				usage.ContextTokens = used
			}
			if size > 0 {
				usage.ContextWindow = size
			}
			run.observeStepUsage(usage)
			run.setUsage(usage)
			observed := run.Usage()
			events = append(events, Event{At: now, Kind: EventUsage, RawType: "acp.usage", Usage: usagePointer(observed)})
		} else if used > 0 || size > 0 {
			run.observeContextOccupancy(used, size)
		}
	}
	return events
}

func extractACPContentText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var block struct {
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &block); err == nil {
		if block.Text != "" {
			return block.Text
		}
		if len(block.Content) > 0 {
			return resultText(block.Content)
		}
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err == nil {
		parts := make([]string, 0, len(list))
		for _, item := range list {
			if t := extractACPContentText(item); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}
