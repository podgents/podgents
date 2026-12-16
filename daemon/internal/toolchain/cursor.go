package toolchain

import (
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// ---- Cursor Agent ----
//
// cursor-agent `-p/--print --force --output-format stream-json` emits JSONL.
// `--resume [chatId]` continues the same conversation; the prompt is a command-line
// argument (no --input-format, so it cannot be appended mid-run).

type cursorAdapter struct{}

func (cursorAdapter) Tool() tools.Tool  { return tools.Cursor }
func (cursorAdapter) stdinDriven() bool { return false }

var cursorBlockedArgs = map[string]int{
	"-p": 0, "--print": 0,
	"-f": 0, "--force": 0, "--yolo": 0,
	"--output-format": 1,
	"--resume":        1, "--continue": 0,
	"--workspace": 1,
	"--effort":    1, "--allowedTools": 1, "--strict-mcp-config": 0, "--mcp-config": 1,
}

func (cursorAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := []string{"-p", "--force", "--output-format", "stream-json"}
	if strings.TrimSpace(req.Dir) != "" {
		args = append(args, "--workspace", strings.TrimSpace(req.Dir))
	}
	if resume && strings.TrimSpace(sessionID) != "" {
		args = append(args, "--resume", strings.TrimSpace(sessionID))
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", strings.TrimSpace(req.Model))
	}
	// Cursor MCP servers can only be approved interactively; non-interactive runs must explicitly trust the injected config.
	if len(req.Mcp) > 0 {
		args = append(args, "--approve-mcps")
	}
	args = append(args, filterExtraArgs(req.ExtraArgs, cursorBlockedArgs)...)
	// The prompt is a positional argument and must come after the options.
	args = append(args, req.Prompt)
	return append([]string{binary}, args...), nil
}

// writeInitial is never called (stdinDriven is false); kept to make explicit that the prompt is passed as an argument.
func (cursorAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }

func (cursorAdapter) writeAppend(io.Writer, string) error { return ErrAppendUnsupported }

type cursorStreamEvent struct {
	Type      string                     `json:"type"`
	Subtype   string                     `json:"subtype"`
	SessionID string                     `json:"session_id"`
	ChatID    string                     `json:"chatId"`
	CallID    string                     `json:"call_id"`
	ID        string                     `json:"id"`
	ToolUseID string                     `json:"tool_use_id"`
	Name      string                     `json:"name"`
	Input     map[string]any             `json:"input"`
	Content   json.RawMessage            `json:"content"`
	Output    string                     `json:"output"`
	Error     string                     `json:"error"`
	IsError   bool                       `json:"is_error"`
	ToolCall  map[string]json.RawMessage `json:"tool_call"`
}

// parse handles both Cursor-native stream-json frames (tool_call, thinking, tool_use, tool_result, step_finish)
// and Claude-shaped frames (system, assistant, user, result).
func (cursorAdapter) parse(line string, run *Run) []Event {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var ev cursorStreamEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		return nil
	}
	now := time.Now().UTC()
	if ev.SessionID != "" {
		run.setSession(ev.SessionID)
	} else if ev.ChatID != "" {
		run.setSession(ev.ChatID)
	}

	switch ev.Type {
	case "system":
		if ev.Subtype == "error" {
			msg := strings.TrimSpace(ev.Error)
			if msg == "" {
				msg = strings.TrimSpace(resultText(ev.Content))
			}
			if msg == "" {
				msg = "cursor reported a system error"
			}
			run.markFailed(msg)
			return []Event{{At: now, Kind: EventError, RawType: "cursor.error", Error: truncate(msg, 400)}}
		}
		return nil
	case "thinking":
		return []Event{{At: now, Kind: EventProgress, RawType: "cursor.thinking"}}
	case "tool_call":
		callID := ev.CallID
		if callID == "" {
			callID = ev.ID
		}
		switch ev.Subtype {
		case "started":
			toolName, input := extractCursorToolCallStart(ev)
			if isPlanToolName(toolName) {
				run.markPlanToolCall(callID)
				if plan, ok := extractPlanFromToolArgs(toolName, input); ok && run.recordPlan(plan) {
					return []Event{{At: now, Kind: EventPlanUpdated, RawType: "cursor.plan", Plan: plan}}
				}
				return nil
			}
			if callID != "" && toolName != "" {
				run.noteToolName(callID, toolName)
			}
			return []Event{{
				At: now, Kind: EventToolStarted, RawType: "cursor.tool_call",
				ToolCall: &ToolCall{
					ID:         callID,
					Name:       toolName,
					Status:     "started",
					ArgsDigest: digestValues(input),
					Summary:    summarizeArgs(input),
				},
			}}
		case "completed":
			if run.isPlanToolCall(callID) {
				return nil
			}
			toolName, output, isErr := extractCursorToolCallEnd(ev, run.toolName(callID))
			if isPlanToolName(toolName) {
				run.markPlanToolCall(callID)
				return nil
			}
			status := "succeeded"
			if isErr {
				status = "failed"
			}
			return []Event{{
				At: now, Kind: EventToolFinished, RawType: "cursor.tool_call",
				ToolCall: &ToolCall{
					ID:           callID,
					Name:         toolName,
					Status:       status,
					ResultDigest: digestValues(output),
					Result:       truncate(output, resultLogLimit),
				},
			}}
		}
		return nil
	case "tool_use":
		callID := ev.ID
		if callID == "" {
			callID = ev.ToolUseID
		}
		name := ev.Name
		if name == "" {
			name = "tool"
		}
		if isPlanToolName(name) {
			run.markPlanToolCall(callID)
			if plan, ok := extractPlanFromToolArgs(name, ev.Input); ok && run.recordPlan(plan) {
				return []Event{{At: now, Kind: EventPlanUpdated, RawType: "cursor.plan", Plan: plan}}
			}
			return nil
		}
		run.noteToolName(callID, name)
		return []Event{{
			At: now, Kind: EventToolStarted, RawType: "cursor.tool_use",
			ToolCall: &ToolCall{
				ID:         callID,
				Name:       name,
				Status:     "started",
				ArgsDigest: digestValues(ev.Input),
				Summary:    summarizeArgs(ev.Input),
			},
		}}
	case "tool_result":
		callID := ev.ToolUseID
		if callID == "" {
			callID = ev.ID
		}
		if run.isPlanToolCall(callID) {
			return nil
		}
		status := "succeeded"
		if ev.IsError || ev.Error != "" {
			status = "failed"
		}
		output := ev.Output
		if output == "" {
			output = resultText(ev.Content)
		}
		if ev.Error != "" && output == "" {
			output = ev.Error
		}
		name := run.toolName(callID)
		if name == "" {
			name = ev.Name
		}
		return []Event{{
			At: now, Kind: EventToolFinished, RawType: "cursor.tool_result",
			ToolCall: &ToolCall{
				ID:           callID,
				Name:         name,
				Status:       status,
				ResultDigest: digestValues(output),
				Result:       truncate(output, resultLogLimit),
			},
		}}
	case "step_finish":
		return opencodeAdapter{tool: tools.Cursor}.parse(line, run)
	default:
		events := claudeAdapter{}.parse(line, run)
		for _, event := range events {
			if event.Kind == EventTurnCompleted {
				run.markTurnCompleted()
			}
		}
		return events
	}
}

func extractCursorToolCallStart(ev cursorStreamEvent) (string, map[string]any) {
	if ev.Name != "" {
		return ev.Name, ev.Input
	}
	for key, raw := range ev.ToolCall {
		name := strings.TrimSuffix(key, "ToolCall")
		var inner struct {
			Args map[string]any `json:"args"`
		}
		_ = json.Unmarshal(raw, &inner)
		if name != "" {
			return name, inner.Args
		}
	}
	return "tool", ev.Input
}

func extractCursorToolCallEnd(ev cursorStreamEvent, fallbackName string) (string, string, bool) {
	name := ev.Name
	if name == "" {
		name = fallbackName
	}
	for key, raw := range ev.ToolCall {
		if name == "" {
			name = strings.TrimSuffix(key, "ToolCall")
		}
		var inner struct {
			Result struct {
				Success json.RawMessage `json:"success"`
				Error   json.RawMessage `json:"error"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &inner); err == nil {
			if len(inner.Result.Error) > 0 && string(inner.Result.Error) != "null" {
				return name, resultText(inner.Result.Error), true
			}
			if len(inner.Result.Success) > 0 && string(inner.Result.Success) != "null" {
				return name, resultText(inner.Result.Success), false
			}
		}
	}
	if name == "" {
		name = "tool"
	}
	if ev.IsError || ev.Error != "" {
		out := ev.Error
		if out == "" {
			out = ev.Output
		}
		return name, out, true
	}
	out := ev.Output
	if out == "" {
		out = resultText(ev.Content)
	}
	return name, out, false
}
