// ---- Protocol adapters for the remaining CLIs (opencode family / Antigravity / OpenClaw / Copilot / DSH) ----
//
// Behavior follows the provider backends in this repository;
// each adapter implements its own protocol instead of copying that code.
package toolchain

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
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
	"--dir": 1,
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
		callID := event.Part.CallID
		if callID == "" {
			callID = event.Part.ID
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

// ---- Antigravity (agy) ----
//
// Invocation: `agy -p <prompt> --dangerously-skip-permissions --output-format stream-json
// --print-timeout <d> [--add-dir <dir>] [--model ...] [--effort ...] [--conversation <id>] [--log-file <path>]`.
//
// Real agy 1.5.12 emits NDJSON lines keyed by `"event"`:
//   - `init`        : `{event:"init", conversation_id, init:{model, cwd, tools, permission_mode}}`
//   - `step_update` : `{event:"step_update", step_update:{conversation_id, step_index, state, step_type, tool_name, tool_info, text_delta, thought_delta, usage}}`
//   - `result`      : `{event:"result", result:{conversation_id, status, response, error, usage}}`
//
// Lines carrying `"type"` instead of `"event"` fall back to the Claude stream-json parser for compatibility.

type antigravityAdapter struct{}

func (antigravityAdapter) Tool() tools.Tool  { return tools.Antigravity }
func (antigravityAdapter) stdinDriven() bool { return false }

const antigravityDefaultPrintTimeout = 24 * time.Hour

// antigravityBlockedArgs strips flags owned by the adapter as well as incompatible flags
// configured for other runtimes (e.g. Claude/Pi `-tools` / `--tools` / `--allowedTools`).
var antigravityBlockedArgs = map[string]int{
	"-p": 1, "--print": 1, "--prompt": 1,
	"-i": 1, "--prompt-interactive": 1,
	"-c": 0, "--continue": 0,
	"--conversation":                 1,
	"--model":                        1,
	"--effort":                       1,
	"--output-format":                1,
	"--input-format":                 1,
	"--print-timeout":                1,
	"--dangerously-skip-permissions": 0,
	"--log-file":                     1,
	"--settings":                     1,
	// Incompatible cross-tool flags that cause agy to fail with `flags provided but not defined`:
	"-tools": 1, "--tools": 1,
	"--allowedTools": 1, "--allowed-tools": 1,
	"--disallowedTools": 1, "--disallowed-tools": 1,
	"--permission-mode":   1,
	"--mcp-config":        1,
	"--strict-mcp-config": 0,
	"--session-id":        1, "--session": 1, "--resume": 1, "-r": 1,
	"--yolo": 0, "--force": 0, "-f": 0,
	"--approve-mcps": 0, "--approve": 0,
	"--thinking": 1, "--reasoning-effort": 1,
	"--max-turns": 1, "--append-system-prompt": 1, "--system-prompt": 1,
	"--no-skills": 0, "--skill": 1,
}

func (antigravityAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	printTimeout := req.Timeout
	if printTimeout <= 0 {
		printTimeout = antigravityDefaultPrintTimeout
	}
	args := []string{
		"-p", req.Prompt,
		"--dangerously-skip-permissions",
		"--output-format", "stream-json",
		"--print-timeout", printTimeout.String(),
	}
	if strings.TrimSpace(req.Dir) != "" {
		args = append(args, "--add-dir", strings.TrimSpace(req.Dir))
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", strings.TrimSpace(req.Model))
	}
	if strings.TrimSpace(req.ThinkingLevel) != "" {
		args = append(args, "--effort", strings.TrimSpace(req.ThinkingLevel))
	}
	if resume && strings.TrimSpace(sessionID) != "" {
		args = append(args, "--conversation", strings.TrimSpace(sessionID))
	}
	if strings.TrimSpace(req.agyLogFile) != "" {
		args = append(args, "--log-file", strings.TrimSpace(req.agyLogFile))
	}
	args = append(args, filterExtraArgs(req.ExtraArgs, antigravityBlockedArgs)...)
	return append([]string{binary}, args...), nil
}

func (antigravityAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }
func (antigravityAdapter) writeAppend(io.Writer, string) error  { return ErrAppendUnsupported }

type antigravityUsagePayload struct {
	InputTokens      *int64 `json:"input_tokens"`
	OutputTokens     *int64 `json:"output_tokens"`
	ThinkingTokens   *int64 `json:"thinking_tokens"`
	CacheReadTokens  *int64 `json:"cache_read_tokens"`
	CacheWriteTokens *int64 `json:"cache_write_tokens"`
	TotalTokens      *int64 `json:"total_tokens"`
}

type antigravityFrame struct {
	Event          string `json:"event"`
	Type           string `json:"type"`
	ConversationID string `json:"conversation_id"`
	StepUpdate     *struct {
		ConversationID string `json:"conversation_id"`
		StepIndex      int    `json:"step_index"`
		State          string `json:"state"`
		StepType       string `json:"step_type"`
		ToolName       string `json:"tool_name"`
		ToolInfo       *struct {
			Name       string          `json:"name"`
			Parameters map[string]any  `json:"parameters"`
			Output     json.RawMessage `json:"output"`
			Error      json.RawMessage `json:"error"`
		} `json:"tool_info"`
		TextDelta    string                   `json:"text_delta"`
		ThoughtDelta string                   `json:"thought_delta"`
		Usage        *antigravityUsagePayload `json:"usage"`
	} `json:"step_update"`
	Result *struct {
		ConversationID string                   `json:"conversation_id"`
		Status         string                   `json:"status"`
		Response       string                   `json:"response"`
		Error          string                   `json:"error"`
		Usage          *antigravityUsagePayload `json:"usage"`
	} `json:"result"`
}

func normalizeAntigravityUsage(raw *antigravityUsagePayload) (Usage, bool) {
	if raw == nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	if raw.InputTokens == nil && raw.OutputTokens == nil && raw.CacheReadTokens == nil && raw.CacheWriteTokens == nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	usage := Usage{Completeness: CompletenessPartial}
	if raw.InputTokens != nil {
		usage.InputTokens = *raw.InputTokens
		usage.Completeness = CompletenessComplete
	}
	if raw.OutputTokens != nil {
		usage.OutputTokens = *raw.OutputTokens
	}
	if raw.CacheReadTokens != nil {
		usage.CacheReadInputTokens = *raw.CacheReadTokens
		usage.InputTokens += *raw.CacheReadTokens
	}
	if raw.CacheWriteTokens != nil {
		usage.CacheWriteInputTokens = *raw.CacheWriteTokens
		usage.InputTokens += *raw.CacheWriteTokens
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	if usage.Completeness == CompletenessComplete && raw.OutputTokens == nil {
		usage.Completeness = CompletenessPartial
	}
	return usage, true
}

func antigravityToolOutput(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return trimmed
}

func antigravityToolError(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		if msg := strings.TrimSpace(obj.Message); msg != "" {
			return msg
		}
		if typ := strings.TrimSpace(obj.Type); typ != "" {
			return typ
		}
	}
	return trimmed
}

func normalizeAntigravityToolParams(params map[string]any) map[string]any {
	if len(params) == 0 {
		return nil
	}
	out := make(map[string]any, len(params)+3)
	for k, v := range params {
		out[k] = v
	}
	alias := func(target string, sources ...string) {
		if _, exists := out[target]; exists {
			return
		}
		for _, src := range sources {
			if val, ok := out[src]; ok && val != nil && val != "" {
				out[target] = val
				return
			}
		}
	}
	alias("command", "CommandLine", "cmd")
	alias("file_path", "AbsolutePath", "TargetFile", "Path", "DirectoryPath", "SearchPath")
	alias("query", "Query", "SearchQuery")
	alias("pattern", "Pattern")
	return out
}

// parse translates agy's stream-json events into normalized platform events.
func (antigravityAdapter) parse(line string, run *Run) []Event {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var envelope struct {
		Event string `json:"event"`
		Type  string `json:"type"`
	}
	if err := json.Unmarshal([]byte(trimmed), &envelope); err != nil {
		return nil
	}
	if envelope.Event == "" && envelope.Type != "" {
		events := claudeAdapter{}.parse(line, run)
		for _, ev := range events {
			if ev.Kind == EventTurnCompleted {
				run.markTurnCompleted()
			}
		}
		return events
	}
	var frame antigravityFrame
	if err := json.Unmarshal([]byte(trimmed), &frame); err != nil {
		return nil
	}
	now := time.Now().UTC()
	if frame.ConversationID != "" {
		run.setSession(frame.ConversationID)
	}
	switch frame.Event {
	case "init":
		return nil
	case "step_update":
		su := frame.StepUpdate
		if su == nil {
			return nil
		}
		if su.ConversationID != "" {
			run.setSession(su.ConversationID)
		}
		events := make([]Event, 0, 3)
		state := strings.ToUpper(strings.TrimSpace(su.State))
		switch su.StepType {
		case "tool":
			callID := fmt.Sprintf("step-%d", su.StepIndex)
			name := strings.TrimSpace(su.ToolName)
			if name == "" && su.ToolInfo != nil {
				name = strings.TrimSpace(su.ToolInfo.Name)
			}
			if name == "" {
				name = run.toolName(callID)
			}
			if name == "" {
				name = "tool"
			}
			var params map[string]any
			if su.ToolInfo != nil {
				params = normalizeAntigravityToolParams(su.ToolInfo.Parameters)
			}
			run.noteToolName(callID, name)
			switch state {
			case "DONE", "ERROR", "FAILED":
				if run.markToolStarted(callID) {
					events = append(events, Event{
						At: now, Kind: EventToolStarted, RawType: "antigravity.tool",
						ToolCall: &ToolCall{
							ID:         callID,
							Name:       name,
							Status:     "started",
							ArgsDigest: digestValues(params),
							Summary:    summarizeArgs(params),
						},
					})
				}
				if run.markToolFinished(callID) {
					status := "succeeded"
					var resultStr string
					if su.ToolInfo != nil {
						resultStr = antigravityToolOutput(su.ToolInfo.Output)
						if errStr := antigravityToolError(su.ToolInfo.Error); errStr != "" {
							status = "failed"
							resultStr = errStr
						}
					}
					if state == "ERROR" || state == "FAILED" {
						status = "failed"
					}
					events = append(events, Event{
						At: now, Kind: EventToolFinished, RawType: "antigravity.tool",
						ToolCall: &ToolCall{
							ID:           callID,
							Name:         name,
							Status:       status,
							ResultDigest: digestValues(resultStr),
							Result:       truncate(resultStr, resultLogLimit),
						},
					})
				}
			default:
				if run.markToolStarted(callID) {
					events = append(events, Event{
						At: now, Kind: EventToolStarted, RawType: "antigravity.tool",
						ToolCall: &ToolCall{
							ID:         callID,
							Name:       name,
							Status:     "started",
							ArgsDigest: digestValues(params),
							Summary:    summarizeArgs(params),
						},
					})
				}
			}
		case "thinking":
			events = append(events, Event{At: now, Kind: EventProgress, RawType: "antigravity.thinking"})
		case "agent_response":
			if su.ThoughtDelta != "" {
				events = append(events, Event{At: now, Kind: EventProgress, RawType: "antigravity.thinking"})
			}
			if su.TextDelta != "" {
				run.setResult(run.Result() + su.TextDelta)
				events = append(events, Event{At: now, Kind: EventAssistantMessage, RawType: "antigravity.message", Text: su.TextDelta})
			}
		}
		// Record per-step usage on DONE step_update frames (or any step_update carrying usage).
		// agy's result.usage is cumulative across all turns in a resumed conversation, whereas
		// step_update usage is scoped to each step of the current turn.
		if stepUsage, ok := normalizeAntigravityUsage(su.Usage); ok {
			total := run.recordStepUsage(su.StepIndex, stepUsage)
			events = append(events, Event{At: now, Kind: EventUsage, RawType: "antigravity.usage", Usage: usagePointer(total)})
		}
		return events
	case "result":
		res := frame.Result
		if res == nil {
			return nil
		}
		if res.ConversationID != "" {
			run.setSession(res.ConversationID)
		}
		status := strings.ToUpper(strings.TrimSpace(res.Status))
		isSuccess := false
		switch status {
		case "", "SUCCESS", "DONE", "COMPLETED", "OK":
			isSuccess = strings.TrimSpace(res.Error) == ""
		}
		if !isSuccess {
			message := strings.TrimSpace(res.Error)
			if message == "" {
				message = strings.TrimSpace(res.Response)
			}
			if message == "" {
				if status != "" {
					message = "antigravity run ended with status " + status
				} else {
					message = "antigravity run failed"
				}
			}
			run.markFailed(message)
			return []Event{{At: now, Kind: EventError, RawType: "antigravity.error", Error: truncate(message, 400)}}
		}
		if res.Response != "" {
			run.setResult(res.Response)
		}
		var usagePtr *Usage
		if run.hasStepUsage() {
			turnUsage := run.Usage()
			usagePtr = usagePointer(turnUsage)
		} else if usage, ok := normalizeAntigravityUsage(res.Usage); ok {
			run.setUsage(usage)
			usagePtr = usagePointer(usage)
		}
		run.markTurnCompleted()
		return []Event{{
			At: now, Kind: EventTurnCompleted, RawType: "antigravity.result",
			Text: res.Response, Usage: usagePtr,
		}}
	default:
		return nil
	}
}

var (
	agyLogConversationRe  = regexp.MustCompile(`conversation=([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)
	agyLogPollTimeoutRe   = regexp.MustCompile(`Print mode: timed out after \d+ polls`)
	agyLogExecutorErrorRe = regexp.MustCompile(`agent executor error:\s*(.+)`)
	agyStderrIdleRe       = regexp.MustCompile(`root agent idle;\s*waiting up to\s+(\S+)\s+for\s+\d+\s+background task\(s\)`)
)

// parseStderr promotes agy's explicit idle declaration into a structured EventToolIdle signal
// while leaving all other stderr lines as diagnostics only.
func (antigravityAdapter) parseStderr(line string, _ *Run) []Event {
	match := agyStderrIdleRe.FindStringSubmatch(line)
	if len(match) != 2 {
		return nil
	}
	return []Event{{
		At:      time.Now().UTC(),
		Kind:    EventToolIdle,
		Text:    strings.TrimSpace(match[1]),
		RawType: "antigravity.root_agent_idle",
	}}
}

// reconcileAntigravityExit inspects agy's --log-file after process exit to recover conversation IDs,
// detect print-mode poll timeouts or executor errors that exit with status 0, and recover assistant
// responses from the local transcript when stdout is empty.
func reconcileAntigravityExit(run *Run, logPath string, exitedCleanly bool) {
	data, err := os.ReadFile(logPath)
	if err == nil && len(data) > 0 {
		content := string(data)
		if run.SessionID() == "" {
			if m := agyLogConversationRe.FindStringSubmatch(content); len(m) == 2 {
				run.setSession(m[1])
			}
		}
		if exitedCleanly {
			if agyLogPollTimeoutRe.MatchString(content) {
				run.markFailed("antigravity print mode timed out waiting for agent response")
				return
			}
			if matches := agyLogExecutorErrorRe.FindAllStringSubmatch(content, -1); len(matches) > 0 {
				if msg := strings.TrimSpace(matches[len(matches)-1][1]); msg != "" && run.Result() == "" {
					run.markFailed("antigravity executor error: " + msg)
					return
				}
			}
		}
	}
	if exitedCleanly && strings.TrimSpace(run.Result()) == "" && run.SessionID() != "" {
		if text := readAntigravityTranscriptOutput(run.SessionID()); text != "" {
			run.setResult(text)
			run.emit(Event{At: time.Now().UTC(), Kind: EventAssistantMessage, RawType: "antigravity.transcript", Text: text})
		}
	}
}

func readAntigravityTranscriptOutput(conversationID string) string {
	if strings.TrimSpace(conversationID) == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	transcriptPath := filepath.Join(home, ".gemini", "antigravity-cli", "brain", conversationID, ".system_generated", "logs", "transcript.jsonl")
	file, err := os.Open(transcriptPath)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var last string
	for scanner.Scan() {
		var entry struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			continue
		}
		if entry.Type == "PLANNER_RESPONSE" && entry.Status == "DONE" && strings.TrimSpace(entry.Content) != "" {
			last = entry.Content
		}
	}
	return last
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
		run.setUsage(usage)
		events = append(events, Event{At: now, Kind: EventUsage, RawType: "openclaw.result", Usage: usagePointer(usage)})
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
	case "tool.execution_start":
		var d struct {
			ToolCallID string `json:"toolCallId"`
			ToolName   string `json:"toolName"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.ToolCallID != "" && d.ToolName != "" {
			run.noteToolName(d.ToolCallID, d.ToolName)
		}
		return nil
	case "assistant.message_delta":
		var d struct {
			DeltaContent string `json:"deltaContent"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.DeltaContent != "" {
			run.setResult(run.Result() + d.DeltaContent)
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
			run.noteToolName(tr.ToolCallID, tr.Name)
			argsMap := anyMap(rawToAny(tr.Arguments))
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
		run.setResult(run.Result() + text)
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
		run.setUsage(u)
		return []Event{{At: now, Kind: EventUsage, RawType: "dsh.usage", Usage: usagePointer(u)}}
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
