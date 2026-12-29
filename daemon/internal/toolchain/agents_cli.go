// ---- Protocol adapters for the remaining CLIs (opencode family / OpenClaw / Copilot / DSH) ----
//
// Behavior follows the provider backends in this repository;
// each adapter implements its own protocol instead of copying that code.
package toolchain

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// ---- opencode family (opencode / deveco / codearts) ----
//
// Invocation: `<bin> run --format json <permission flags> [--session <id>] <prompt>`.
// stdout is NDJSON events: step_start / text / tool_use / step_finish / error.
// part.text is assistant text, part.tool+callID+state is a tool call, part.tokens is
// per-step usage, and sessionID resumes a session via `--session`.

type opencodeAdapter struct {
	tool tools.Tool
	args []string
}

func (a opencodeAdapter) Tool() tools.Tool  { return a.tool }
func (a opencodeAdapter) stdinDriven() bool { return false }

var opencodeBlockedArgs = map[string]int{
	"run": 0, "--format": 1,
	"--session": 1, "-s": 1,
	"--continue": 0, "-c": 0,
	"--dir":  1,
	"--auto": 0, "--dangerously-skip-permissions": 0,
}

func (a opencodeAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := append([]string{}, a.args...)
	if (a.tool == tools.OpenCode || a.tool == tools.DevEco) && strings.TrimSpace(req.Dir) != "" {
		args = append(args, "--dir", strings.TrimSpace(req.Dir))
	}
	if resume && strings.TrimSpace(sessionID) != "" {
		args = append(args, "--session", strings.TrimSpace(sessionID))
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", strings.TrimSpace(req.Model))
	}
	if strings.TrimSpace(req.ThinkingLevel) != "" && a.tool != tools.CodeArts {
		args = append(args, "--variant", strings.TrimSpace(req.ThinkingLevel))
	}
	args = append(args, filterExtraArgs(req.ExtraArgs, opencodeBlockedArgs)...)
	args = append(args, req.Prompt)
	return append([]string{binary}, args...), nil
}

func (opencodeAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }
func (opencodeAdapter) writeAppend(io.Writer, string) error  { return ErrAppendUnsupported }

type opencodeEvent struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionID"`
	Part      struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		Tool   string `json:"tool"`
		CallID string `json:"callID"`
		ID     string `json:"id"`
		Reason string `json:"reason"`
		State  *struct {
			Status string          `json:"status"`
			Input  json.RawMessage `json:"input"`
			Output string          `json:"output"`
			Error  string          `json:"error"`
			Time   *struct {
				Start int64 `json:"start"`
				End   int64 `json:"end"`
			} `json:"time"`
		} `json:"state"`
		Tokens *struct {
			Input     int64 `json:"input"`
			Output    int64 `json:"output"`
			Reasoning int64 `json:"reasoning"`
			Cache     *struct {
				Read  int64 `json:"read"`
				Write int64 `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
	} `json:"part"`
	Error *struct {
		Name    string `json:"name"`
		Message string `json:"message"`
		Data    struct {
			Message string `json:"message"`
		} `json:"data"`
	} `json:"error"`
}

func (a opencodeAdapter) parse(line string, run *Run) []Event {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var event opencodeEvent
	if err := json.Unmarshal([]byte(trimmed), &event); err != nil {
		return nil
	}
	now := time.Now().UTC()
	if event.SessionID != "" && run.SessionID() == "" {
		run.setSession(event.SessionID)
	}
	switch event.Type {
	case "text":
		text := event.Part.Text
		if strings.TrimSpace(text) == "" {
			return nil
		}
		run.setResult(text)
		return []Event{{At: now, Kind: EventAssistantMessage, RawType: "opencode.text", Text: text}}
	case "tool_use":
		callID := event.Part.CallID
		if callID == "" {
			callID = event.Part.ID
		}
		if isPlanToolName(event.Part.Tool) {
			run.markPlanToolCall(callID)
			if event.Part.State != nil {
				if plan, ok := extractPlanFromToolArgs(event.Part.Tool, anyMap(rawToAny(event.Part.State.Input))); ok && run.recordPlan(plan) {
					return []Event{{At: now, Kind: EventPlanUpdated, RawType: "opencode.plan", Plan: plan}}
				}
			}
			return nil
		}
		status := "started"
		if event.Part.State != nil {
			switch event.Part.State.Status {
			case "completed", "success":
				status = "succeeded"
			case "error", "failed":
				status = "failed"
			}
		}
		var argsDigest, summary, resultDigest, resultStr string
		var durationMS int64
		if event.Part.State != nil {
			argsDigest = digestValues(event.Part.State.Input)
			summary = summarizeArgs(anyMap(rawToAny(event.Part.State.Input)))
			if event.Part.State.Error != "" {
				resultDigest = digestValues(event.Part.State.Error)
				resultStr = truncate(event.Part.State.Error, resultLogLimit)
			} else if event.Part.State.Output != "" {
				resultDigest = digestValues(event.Part.State.Output)
				resultStr = truncate(event.Part.State.Output, resultLogLimit)
			}
			if event.Part.State.Time != nil && event.Part.State.Time.End >= event.Part.State.Time.Start && event.Part.State.Time.Start > 0 {
				durationMS = event.Part.State.Time.End - event.Part.State.Time.Start
			}
		}
		if status == "started" {
			run.markToolStarted(callID)
			return []Event{{
				At: now, Kind: EventToolStarted, RawType: "opencode.tool_use",
				ToolCall: &ToolCall{
					ID: callID, Name: event.Part.Tool, Status: "started",
					ArgsDigest: argsDigest, Summary: summary,
				},
			}}
		}
		events := make([]Event, 0, 2)
		if run.markToolStarted(callID) {
			events = append(events, Event{
				At: now, Kind: EventToolStarted, RawType: "opencode.tool_use",
				ToolCall: &ToolCall{
					ID: callID, Name: event.Part.Tool, Status: "started",
					ArgsDigest: argsDigest, Summary: summary,
				},
			})
		}
		events = append(events, Event{
			At: now, Kind: EventToolFinished, RawType: "opencode.tool_use",
			ToolCall: &ToolCall{
				ID: callID, Name: event.Part.Tool, Status: status,
				ArgsDigest: argsDigest, Summary: summary,
				ResultDigest: resultDigest, Result: resultStr, DurationMS: durationMS,
			},
		})
		return events
	case "step_finish":
		if event.Part.Tokens == nil {
			return []Event{{At: now, Kind: EventProgress, RawType: "opencode.step_finish"}}
		}
		tokens := event.Part.Tokens
		delta := Usage{
			InputTokens:  tokens.Input + tokens.Reasoning,
			OutputTokens: tokens.Output,
			Completeness: CompletenessPartial,
		}
		if tokens.Cache != nil {
			delta.CacheReadInputTokens = tokens.Cache.Read
			delta.CacheWriteInputTokens = tokens.Cache.Write
			delta.InputTokens += tokens.Cache.Read + tokens.Cache.Write
		}
		if tokens.Input > 0 || tokens.Output > 0 {
			delta.Completeness = CompletenessComplete
		}
		delta.TotalTokens = delta.InputTokens + delta.OutputTokens
		run.observeStepUsage(delta)
		total := run.addUsage(delta)
		return []Event{{At: now, Kind: EventUsage, RawType: "opencode.step_finish", Usage: usagePointer(total)}}
	case "error":
		message := "opencode reported an error"
		if event.Error != nil {
			if event.Error.Data.Message != "" {
				message = event.Error.Data.Message
			} else if event.Error.Message != "" {
				message = event.Error.Message
			}
		}
		run.markFailed(message)
		return []Event{{At: now, Kind: EventError, RawType: "opencode.error", Error: truncate(message, 400)}}
	}
	return nil
}

// ---- OpenClaw ----
//
// Invocation: `openclaw agent --local --json --session-id <id> [--agent <model>] [--thinking <level>] --message <prompt>`.
// stdout may be a single-line JSON result, a multi-line pretty-printed JSON result
// (`{payloads:[{text}], meta:{agentMeta:{sessionId, usage:{input,output,cacheRead,cacheWrite}}}}`),
// or NDJSON stream events.

type openclawAdapter struct{}

func (openclawAdapter) Tool() tools.Tool  { return tools.OpenClaw }
func (openclawAdapter) stdinDriven() bool { return false }

var openclawBlockedArgs = map[string]int{
	"agent": 0, "--local": 0, "--json": 0,
	"--session-id": 1, "-m": 1, "--message": 1,
	"--agent": 1, "--thinking": 1,
}

func (openclawAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = "podgents-" + time.Now().UTC().Format("20060102150405.000000000")
	}
	args := []string{"agent", "--local", "--json", "--session-id", strings.TrimSpace(sessionID)}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--agent", strings.TrimSpace(req.Model))
	}
	if strings.TrimSpace(req.ThinkingLevel) != "" {
		args = append(args, "--thinking", strings.TrimSpace(req.ThinkingLevel))
	}
	args = append(args, filterExtraArgs(req.ExtraArgs, openclawBlockedArgs)...)
	args = append(args, "--message", req.Prompt)
	return append([]string{binary}, args...), nil
}

func (openclawAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }
func (openclawAdapter) writeAppend(io.Writer, string) error  { return ErrAppendUnsupported }

// parse handles single-line JSON, multi-line pretty-printed JSON, and NDJSON events from `openclaw agent --local --json`.
func (openclawAdapter) parse(line string, run *Run) []Event {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	now := time.Now().UTC()

	run.mu.Lock()
	buffering := run.state.jsonBuf.Len() > 0
	if buffering {
		run.state.jsonBuf.WriteString("\n")
		run.state.jsonBuf.WriteString(trimmed)
		candidate := run.state.jsonBuf.String()
		if json.Valid([]byte(candidate)) {
			run.state.jsonBuf.Reset()
			run.mu.Unlock()
			return parseOpenClawJSON(candidate, run, now)
		}
		if run.state.jsonBuf.Len() > 2*1024*1024 {
			run.state.jsonBuf.Reset()
		}
		run.mu.Unlock()
		return nil
	}
	if strings.HasPrefix(trimmed, "{") {
		if json.Valid([]byte(trimmed)) {
			run.mu.Unlock()
			return parseOpenClawJSON(trimmed, run, now)
		}
		run.state.jsonBuf.WriteString(trimmed)
		run.mu.Unlock()
		return nil
	}
	run.mu.Unlock()

	run.setResult(trimmed)
	return []Event{{At: now, Kind: EventAssistantMessage, RawType: "openclaw.text", Text: trimmed}}
}

func parseOpenClawJSON(raw string, run *Run, now time.Time) []Event {
	var payload struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
		Reply     string `json:"reply"`
		Name      string `json:"name"`
		ToolUseID string `json:"tool_use_id"`
		Input     any    `json:"input"`
		Content   any    `json:"content"`
		IsError   bool   `json:"is_error"`
		Payloads  []struct {
			Text string `json:"text"`
		} `json:"payloads"`
		Meta *struct {
			AgentMeta *struct {
				SessionID string `json:"sessionId"`
				Usage     *struct {
					Input      int64 `json:"input"`
					Output     int64 `json:"output"`
					CacheRead  int64 `json:"cacheRead"`
					CacheWrite int64 `json:"cacheWrite"`
				} `json:"usage"`
			} `json:"agentMeta"`
		} `json:"meta"`
		Usage *struct {
			InputTokens  int64 `json:"inputTokens"`
			OutputTokens int64 `json:"outputTokens"`
			Input        int64 `json:"input"`
			Output       int64 `json:"output"`
			CacheRead    int64 `json:"cacheRead"`
			CacheWrite   int64 `json:"cacheWrite"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil
	}
	if payload.SessionID != "" {
		run.setSession(payload.SessionID)
	}
	if payload.Meta != nil && payload.Meta.AgentMeta != nil && payload.Meta.AgentMeta.SessionID != "" {
		run.setSession(payload.Meta.AgentMeta.SessionID)
	}

	switch payload.Type {
	case "tool_use":
		if isPlanToolName(payload.Name) {
			run.markPlanToolCall(payload.ToolUseID)
			if plan, ok := extractPlanFromToolArgs(payload.Name, anyMap(payload.Input)); ok && run.recordPlan(plan) {
				return []Event{{At: now, Kind: EventPlanUpdated, RawType: "openclaw.plan", Plan: plan}}
			}
			return nil
		}
		run.noteToolName(payload.ToolUseID, payload.Name)
		return []Event{{
			At: now, Kind: EventToolStarted, RawType: "openclaw.tool_use",
			ToolCall: &ToolCall{
				ID:         payload.ToolUseID,
				Name:       payload.Name,
				Status:     "started",
				ArgsDigest: digestValues(payload.Input),
				Summary:    summarizeArgs(anyMap(payload.Input)),
			},
		}}
	case "tool_result":
		if run.isPlanToolCall(payload.ToolUseID) {
			return nil
		}
		status := "succeeded"
		if payload.IsError {
			status = "failed"
		}
		out := resultText(payload.Content)
		return []Event{{
			At: now, Kind: EventToolFinished, RawType: "openclaw.tool_result",
			ToolCall: &ToolCall{
				ID:           payload.ToolUseID,
				Name:         run.toolName(payload.ToolUseID),
				Status:       status,
				ResultDigest: digestValues(out),
				Result:       truncate(out, resultLogLimit),
			},
		}}
	case "error":
		msg := "openclaw reported an error"
		if payload.Error != nil && payload.Error.Message != "" {
			msg = payload.Error.Message
		}
		run.markFailed(msg)
		return []Event{{At: now, Kind: EventError, RawType: "openclaw.error", Error: truncate(msg, 400)}}
	}

	text := payload.Text
	if strings.TrimSpace(text) == "" {
		text = payload.Reply
	}
	if strings.TrimSpace(text) == "" && len(payload.Payloads) > 0 {
		parts := make([]string, 0, len(payload.Payloads))
		for _, p := range payload.Payloads {
			if strings.TrimSpace(p.Text) != "" {
				parts = append(parts, p.Text)
			}
		}
		text = strings.Join(parts, "\n")
	}

	events := make([]Event, 0, 2)
	if strings.TrimSpace(text) != "" {
		run.setResult(text)
		events = append(events, Event{At: now, Kind: EventAssistantMessage, RawType: "openclaw.result", Text: text})
	}

	var inTok, outTok, cacheRead, cacheWrite int64
	if payload.Usage != nil {
		inTok = payload.Usage.InputTokens
		if inTok == 0 {
			inTok = payload.Usage.Input
		}
		outTok = payload.Usage.OutputTokens
		if outTok == 0 {
			outTok = payload.Usage.Output
		}
		cacheRead = payload.Usage.CacheRead
		cacheWrite = payload.Usage.CacheWrite
	} else if payload.Meta != nil && payload.Meta.AgentMeta != nil && payload.Meta.AgentMeta.Usage != nil {
		u := payload.Meta.AgentMeta.Usage
		inTok = u.Input
		outTok = u.Output
		cacheRead = u.CacheRead
		cacheWrite = u.CacheWrite
	}
	if inTok > 0 || outTok > 0 || cacheRead > 0 || cacheWrite > 0 {
		usage := Usage{
			InputTokens:           inTok + cacheRead + cacheWrite,
			OutputTokens:          outTok,
			CacheReadInputTokens:  cacheRead,
			CacheWriteInputTokens: cacheWrite,
			Completeness:          CompletenessComplete,
		}
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
		run.observeAggregateUsage(usage)
		run.setUsage(usage)
		observed := run.Usage()
		events = append(events, Event{At: now, Kind: EventUsage, RawType: "openclaw.result", Usage: usagePointer(observed)})
	}
	return events
}

// ---- GitHub Copilot CLI (`copilot`) ----
//
// Invocation: `copilot --output-format json --allow-all --no-ask-user [--resume <id>] [--model <m>]`
// with the prompt piped via stdin (followed by EOF).

type copilotAdapter struct{}

func (copilotAdapter) Tool() tools.Tool  { return tools.Copilot }
func (copilotAdapter) stdinDriven() bool { return false }

func (copilotAdapter) oneShotStdin(req Request, sessionID string, resume bool) (string, bool, error) {
	return req.Prompt, true, nil
}

var copilotBlockedArgs = map[string]int{
	"-p": 1, "--prompt": 1,
	"--output-format": 1,
	"--allow-all":     0, "--yolo": 0,
	"--no-ask-user":    0,
	"--no-auto-update": 0,
	"--acp":            0,
	"--resume":         1, "-r": 1, "--continue": 0,
	"--reasoning-effort":      1,
	"--additional-mcp-config": 1,
}

func (copilotAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := []string{"--output-format", "json", "--allow-all", "--no-ask-user", "--no-auto-update"}
	if resume && strings.TrimSpace(sessionID) != "" {
		args = append(args, "--resume", strings.TrimSpace(sessionID))
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", strings.TrimSpace(req.Model))
	}
	if strings.TrimSpace(req.ThinkingLevel) != "" {
		args = append(args, "--reasoning-effort", strings.TrimSpace(req.ThinkingLevel))
	}
	if len(req.Mcp) > 0 && strings.TrimSpace(req.mcpFile) != "" {
		args = append(args, "--additional-mcp-config", "@"+strings.TrimSpace(req.mcpFile))
	}
	args = append(args, filterExtraArgs(req.ExtraArgs, copilotBlockedArgs)...)
	return append([]string{binary}, args...), nil
}

func (copilotAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }
func (copilotAdapter) writeAppend(io.Writer, string) error  { return ErrAppendUnsupported }

type copilotEvent struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId"`
	ExitCode  *int            `json:"exitCode"`
	Data      json.RawMessage `json:"data"`
}

func (copilotAdapter) parse(line string, run *Run) []Event {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var ev copilotEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		return nil
	}
	now := time.Now().UTC()
	if ev.SessionID != "" {
		run.setSession(ev.SessionID)
	}
	switch ev.Type {
	case "session.start":
		var d struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.SessionID != "" {
			run.setSession(d.SessionID)
		}
		return nil
	case "session.error":
		var d struct {
			ErrorType string `json:"errorType"`
			Message   string `json:"message"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		msg := strings.TrimSpace(d.Message)
		if msg == "" {
			msg = strings.TrimSpace(d.ErrorType)
		}
		if msg == "" {
			msg = "copilot reported a session error"
		}
		run.markFailed(msg)
		return []Event{{At: now, Kind: EventError, RawType: "copilot.error", Error: truncate(msg, 400)}}
	case "assistant.reasoning":
		return []Event{{At: now, Kind: EventProgress, RawType: "copilot.reasoning"}}
	case "session.todos_changed":
		if plan, ok := extractPlanFromRaw(ev.Data, ""); ok && run.recordPlan(plan) {
			return []Event{{At: now, Kind: EventPlanUpdated, RawType: "copilot.todos_changed", Plan: plan}}
		}
		return nil
	case "tool.execution_start":
		var d struct {
			ToolCallID string `json:"toolCallId"`
			ToolName   string `json:"toolName"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.ToolCallID != "" && d.ToolName != "" {
			if isPlanToolName(d.ToolName) {
				run.markPlanToolCall(d.ToolCallID)
			} else {
				run.noteToolName(d.ToolCallID, d.ToolName)
			}
		}
		return nil
	case "assistant.message_delta":
		var d struct {
			DeltaContent string `json:"deltaContent"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.DeltaContent != "" {
			run.appendResult(d.DeltaContent)
			return []Event{{At: now, Kind: EventAssistantMessage, RawType: "copilot.message_delta", Text: d.DeltaContent}}
		}
		return nil
	case "assistant.message":
		var d struct {
			Content      string `json:"content"`
			ToolRequests []struct {
				ToolCallID string          `json:"toolCallId"`
				Name       string          `json:"name"`
				Arguments  json.RawMessage `json:"arguments"`
			} `json:"toolRequests"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return nil
		}
		events := make([]Event, 0, len(d.ToolRequests)+1)
		if d.Content != "" && run.Result() == "" {
			run.setResult(d.Content)
			events = append(events, Event{At: now, Kind: EventAssistantMessage, RawType: "copilot.message", Text: d.Content})
		}
		for _, tr := range d.ToolRequests {
			argsMap := anyMap(rawToAny(tr.Arguments))
			if isPlanToolName(tr.Name) {
				run.markPlanToolCall(tr.ToolCallID)
				if plan, ok := extractPlanFromToolArgs(tr.Name, argsMap); ok && run.recordPlan(plan) {
					events = append(events, Event{
						At: now, Kind: EventPlanUpdated, RawType: "copilot.plan",
						Plan: plan,
					})
				}
				continue
			}
			run.noteToolName(tr.ToolCallID, tr.Name)
			events = append(events, Event{
				At: now, Kind: EventToolStarted, RawType: "copilot.tool_request",
				ToolCall: &ToolCall{
					ID:         tr.ToolCallID,
					Name:       tr.Name,
					Status:     "started",
					ArgsDigest: digestValues(tr.Arguments),
					Summary:    summarizeArgs(argsMap),
				},
			})
		}
		return events
	case "tool.execution_complete":
		var d struct {
			ToolCallID string `json:"toolCallId"`
			Success    bool   `json:"success"`
			Result     struct {
				Content         string `json:"content"`
				DetailedContent string `json:"detailedContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return nil
		}
		if run.isPlanToolCall(d.ToolCallID) {
			return nil
		}
		status := "succeeded"
		if !d.Success {
			status = "failed"
		}
		output := d.Result.Content
		if output == "" {
			output = d.Result.DetailedContent
		}
		name := run.toolName(d.ToolCallID)
		if name == "" {
			name = "tool"
		}
		return []Event{{
			At: now, Kind: EventToolFinished, RawType: "copilot.tool_complete",
			ToolCall: &ToolCall{
				ID:           d.ToolCallID,
				Name:         name,
				Status:       status,
				ResultDigest: digestValues(output),
				Result:       truncate(output, resultLogLimit),
			},
		}}
	case "assistant.usage":
		var d struct {
			InputTokens      int64 `json:"inputTokens"`
			OutputTokens     int64 `json:"outputTokens"`
			CacheReadTokens  int64 `json:"cacheReadTokens"`
			CacheWriteTokens int64 `json:"cacheWriteTokens"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return nil
		}
		delta := Usage{
			InputTokens:           d.InputTokens + d.CacheReadTokens + d.CacheWriteTokens,
			OutputTokens:          d.OutputTokens,
			CacheReadInputTokens:  d.CacheReadTokens,
			CacheWriteInputTokens: d.CacheWriteTokens,
			Completeness:          CompletenessComplete,
		}
		delta.TotalTokens = delta.InputTokens + delta.OutputTokens
		run.observeStepUsage(delta)
		total := run.addUsage(delta)
		return []Event{{At: now, Kind: EventUsage, RawType: "copilot.usage", Usage: usagePointer(total)}}
	case "result":
		if ev.ExitCode != nil && *ev.ExitCode != 0 {
			msg := fmt.Sprintf("copilot exited with code %d", *ev.ExitCode)
			run.markFailed(msg)
			return []Event{{At: now, Kind: EventError, RawType: "copilot.result", Error: msg}}
		}
		if !run.markTurnCompleted() {
			return nil
		}
		return []Event{{
			At: now, Kind: EventTurnCompleted, RawType: "copilot.result",
			Text: run.Result(), Usage: usagePointer(run.Usage()),
		}}
	}
	return nil
}

// ---- DSH (`dsh --profile podgents --stdio`) ----

type dshAdapter struct {
	args []string
}

func (dshAdapter) Tool() tools.Tool  { return tools.DSH }
func (dshAdapter) stdinDriven() bool { return false }

var dshBlockedArgs = map[string]int{
	"--stdio": 0, "--probe": 0, "--profile": 1,
}

func (a dshAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := append([]string{}, a.args...)
	if len(args) == 0 {
		args = []string{"--profile", "podgents", "--stdio"}
	}
	args = append(args, filterExtraArgs(req.ExtraArgs, dshBlockedArgs)...)
	return append([]string{binary}, args...), nil
}

func (dshAdapter) oneShotStdin(req Request, sessionID string, resume bool) (string, bool, error) {
	payload := map[string]any{
		"v":          2,
		"type":       "execute",
		"request_id": "podgents-" + newUUID(),
		"cwd":        req.Dir,
		"prompt":     req.Prompt,
	}
	if resume && strings.TrimSpace(sessionID) != "" {
		payload["resume_session_id"] = strings.TrimSpace(sessionID)
	}
	if m := strings.TrimSpace(req.Model); m != "" {
		modelSpec := map[string]string{"id": m}
		if provider, id, ok := strings.Cut(m, "/"); ok && provider != "" && id != "" {
			modelSpec["provider"] = provider
			modelSpec["id"] = id
		}
		payload["model"] = modelSpec
	}
	if effort := strings.TrimSpace(req.ThinkingLevel); effort != "" {
		payload["reasoning_effort"] = effort
	}
	if len(req.Mcp) > 0 {
		mcpList := make([]map[string]any, 0, len(req.Mcp))
		for _, srv := range req.Mcp {
			entry := map[string]any{
				"name":      srv.Name,
				"transport": "streamable-http",
				"url":       srv.Endpoint,
			}
			if srv.Secret != "" {
				entry["headers"] = map[string]string{
					"Authorization": "Bearer " + srv.Secret,
				}
			}
			mcpList = append(mcpList, entry)
		}
		payload["mcp_servers"] = mcpList
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", false, err
	}
	return string(data) + "\n", true, nil
}

func (dshAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }
func (dshAdapter) writeAppend(io.Writer, string) error  { return ErrAppendUnsupported }

type dshEvent struct {
	V                int             `json:"v"`
	Type             string          `json:"type"`
	SessionID        string          `json:"session_id"`
	Status           string          `json:"status"`
	Delta            string          `json:"delta"`
	Output           string          `json:"output"`
	Error            string          `json:"error"`
	CallID           string          `json:"call_id"`
	ToolUseID        string          `json:"tool_use_id"`
	Name             string          `json:"name"`
	Arguments        string          `json:"arguments"`
	Input            map[string]any  `json:"input"`
	Content          json.RawMessage `json:"content"`
	IsError          bool            `json:"is_error"`
	Message          string          `json:"message"`
	InputTokens      int64           `json:"input_tokens"`
	OutputTokens     int64           `json:"output_tokens"`
	CacheReadTokens  int64           `json:"cache_read_tokens"`
	CacheWriteTokens int64           `json:"cache_write_tokens"`
	Usage            *struct {
		InputTokens      int64 `json:"input_tokens"`
		OutputTokens     int64 `json:"output_tokens"`
		CacheReadTokens  int64 `json:"cache_read_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens"`
	} `json:"usage"`
}

func (dshAdapter) parse(line string, run *Run) []Event {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var ev dshEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		return nil
	}
	now := time.Now().UTC()
	if ev.SessionID != "" {
		run.setSession(ev.SessionID)
	}
	switch ev.Type {
	case "ready", "session", "session_started":
		return nil
	case "thinking", "thinking_delta":
		return []Event{{At: now, Kind: EventProgress, RawType: "dsh.thinking"}}
	case "text", "text_delta":
		text := ev.Delta
		if text == "" {
			text = resultText(ev.Content)
		}
		if text == "" {
			return nil
		}
		run.appendResult(text)
		return []Event{{At: now, Kind: EventAssistantMessage, RawType: "dsh.text_delta", Text: text}}
	case "tool_call", "tool_use":
		callID := ev.CallID
		if callID == "" {
			callID = ev.ToolUseID
		}
		input := ev.Input
		if len(input) == 0 && strings.TrimSpace(ev.Arguments) != "" {
			_ = json.Unmarshal([]byte(ev.Arguments), &input)
		}
		if isPlanToolName(ev.Name) {
			run.markPlanToolCall(callID)
			if plan, ok := extractPlanFromToolArgs(ev.Name, input); ok && run.recordPlan(plan) {
				return []Event{{At: now, Kind: EventPlanUpdated, RawType: "dsh.plan", Plan: plan}}
			}
			return nil
		}
		run.noteToolName(callID, ev.Name)
		return []Event{{
			At: now, Kind: EventToolStarted, RawType: "dsh.tool_use",
			ToolCall: &ToolCall{
				ID:         callID,
				Name:       ev.Name,
				Status:     "started",
				ArgsDigest: digestValues(input),
				Summary:    summarizeArgs(input),
			},
		}}
	case "tool_result":
		callID := ev.CallID
		if callID == "" {
			callID = ev.ToolUseID
		}
		if run.isPlanToolCall(callID) {
			return nil
		}
		status := "succeeded"
		if ev.IsError || ev.Error != "" {
			status = "failed"
		}
		out := ev.Output
		if out == "" {
			out = resultText(ev.Content)
		}
		if out == "" && ev.Error != "" {
			out = ev.Error
		}
		name := run.toolName(callID)
		if name == "" {
			name = ev.Name
		}
		return []Event{{
			At: now, Kind: EventToolFinished, RawType: "dsh.tool_result",
			ToolCall: &ToolCall{
				ID:           callID,
				Name:         name,
				Status:       status,
				ResultDigest: digestValues(out),
				Result:       truncate(out, resultLogLimit),
			},
		}}
	case "usage":
		inTok, outTok, cacheRead, cacheWrite := ev.InputTokens, ev.OutputTokens, ev.CacheReadTokens, ev.CacheWriteTokens
		if ev.Usage != nil {
			inTok = ev.Usage.InputTokens
			outTok = ev.Usage.OutputTokens
			cacheRead = ev.Usage.CacheReadTokens
			cacheWrite = ev.Usage.CacheWriteTokens
		}
		if inTok == 0 && outTok == 0 && cacheRead == 0 && cacheWrite == 0 {
			return nil
		}
		u := Usage{
			InputTokens:           inTok + cacheRead + cacheWrite,
			OutputTokens:          outTok,
			CacheReadInputTokens:  cacheRead,
			CacheWriteInputTokens: cacheWrite,
			Completeness:          CompletenessComplete,
		}
		u.TotalTokens = u.InputTokens + u.OutputTokens
		run.observeStepUsage(u)
		run.setUsage(u)
		observed := run.Usage()
		return []Event{{At: now, Kind: EventUsage, RawType: "dsh.usage", Usage: usagePointer(observed)}}
	case "result", "turn_completed":
		status := strings.ToLower(strings.TrimSpace(ev.Status))
		if ev.IsError || ev.Error != "" || status == "error" || status == "failed" || status == "cancelled" || status == "canceled" {
			msg := strings.TrimSpace(ev.Error)
			if msg == "" {
				msg = strings.TrimSpace(ev.Message)
			}
			if msg == "" {
				msg = "dsh run failed"
			}
			run.markFailed(msg)
			return []Event{{At: now, Kind: EventError, RawType: "dsh.error", Error: truncate(msg, 400)}}
		}
		if ev.Output != "" {
			run.setResult(ev.Output)
		}
		if ev.Usage != nil {
			u := Usage{
				InputTokens:           ev.Usage.InputTokens + ev.Usage.CacheReadTokens + ev.Usage.CacheWriteTokens,
				OutputTokens:          ev.Usage.OutputTokens,
				CacheReadInputTokens:  ev.Usage.CacheReadTokens,
				CacheWriteInputTokens: ev.Usage.CacheWriteTokens,
				Completeness:          CompletenessComplete,
			}
			u.TotalTokens = u.InputTokens + u.OutputTokens
			run.observeAggregateUsage(u)
			run.setUsage(u)
		}
		if !run.markTurnCompleted() {
			return nil
		}
		return []Event{{
			At: now, Kind: EventTurnCompleted, RawType: "dsh.turn_completed",
			Text: run.Result(), Usage: usagePointer(run.Usage()),
		}}
	case "error", "protocol_error":
		msg := strings.TrimSpace(ev.Message)
		if msg == "" {
			msg = strings.TrimSpace(ev.Error)
		}
		if msg == "" {
			msg = "dsh reported an error"
		}
		run.markFailed(msg)
		return []Event{{At: now, Kind: EventError, RawType: "dsh.error", Error: truncate(msg, 400)}}
	}
	return nil
}
