package toolchain

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// ---- Claude Code ----

type claudeAdapter struct{}

func (claudeAdapter) Tool() tools.Tool  { return tools.ClaudeCode }
func (claudeAdapter) stdinDriven() bool { return true }

// claudeFamilyAdapter is a CLI that reuses Claude Code's stream-json event shape
// (Claude Code, CodeBuddy Code, Qoder CLI, Qwen Code), adapting each CLI's specific launch flags.
type claudeFamilyAdapter struct{ tool tools.Tool }

func (a claudeFamilyAdapter) Tool() tools.Tool { return a.tool }

func (a claudeFamilyAdapter) stdinDriven() bool {
	// Qwen Code does not support --input-format stream-json; its prompt is piped via one-shot stdin + EOF.
	return a.tool != tools.Qwen
}

func (a claudeFamilyAdapter) oneShotStdin(req Request, sessionID string, resume bool) (string, bool, error) {
	if a.tool == tools.Qwen {
		return req.Prompt, true, nil
	}
	return "", false, nil
}

func (a claudeFamilyAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	switch a.tool {
	case tools.CodeBuddy:
		args := []string{
			"-p", "--output-format", "stream-json", "--verbose", "--input-format", "stream-json",
			"--permission-mode", "bypassPermissions",
			"--disallowedTools", "AskUserQuestion,EnterPlanMode,ExitPlanMode",
		}
		if resume && strings.TrimSpace(sessionID) != "" {
			args = append(args, "--resume", strings.TrimSpace(sessionID))
		} else if strings.TrimSpace(sessionID) != "" {
			args = append(args, "--session-id", strings.TrimSpace(sessionID))
		}
		if strings.TrimSpace(req.Model) != "" {
			args = append(args, "--model", strings.TrimSpace(req.Model))
		}
		if strings.TrimSpace(req.ThinkingLevel) != "" {
			args = append(args, "--effort", strings.TrimSpace(req.ThinkingLevel))
		}
		if len(req.Mcp) > 0 && strings.TrimSpace(req.mcpFile) != "" {
			args = append(args, "--mcp-config", req.mcpFile)
			for _, server := range req.Mcp {
				args = append(args, "--allowedTools", "mcp__"+server.Name)
			}
		}
		args = append(args, filterExtraArgs(req.ExtraArgs, claudeBlockedArgs)...)
		return append([]string{binary}, args...), nil
	case tools.Qoder, tools.QoderCN:
		args := []string{
			"-p", "--output-format", "stream-json", "--input-format", "stream-json",
			"--dangerously-skip-permissions",
		}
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
			args = append(args, "--mcp-config", req.mcpFile)
			for _, server := range req.Mcp {
				args = append(args, "--allowed-tools", "mcp__"+server.Name)
			}
		}
		args = append(args, filterExtraArgs(req.ExtraArgs, qoderBlockedArgs)...)
		return append([]string{binary}, args...), nil
	case tools.Qwen:
		args := []string{
			"--output-format", "stream-json", "--yolo",
		}
		if resume && strings.TrimSpace(sessionID) != "" {
			args = append(args, "--resume", strings.TrimSpace(sessionID))
		}
		if strings.TrimSpace(req.Model) != "" {
			args = append(args, "--model", strings.TrimSpace(req.Model))
		}
		if len(req.Mcp) > 0 && strings.TrimSpace(req.mcpFile) != "" {
			args = append(args, "--mcp-config", req.mcpFile)
		}
		args = append(args, filterExtraArgs(req.ExtraArgs, qwenBlockedArgs)...)
		return append([]string{binary}, args...), nil
	default:
		return claudeAdapter{}.command(req, sessionID, resume, binary)
	}
}

func (a claudeFamilyAdapter) writeInitial(w io.Writer, text string) error {
	if a.tool == tools.Qwen {
		return ErrAppendUnsupported
	}
	return claudeAdapter{}.writeInitial(w, text)
}

func (a claudeFamilyAdapter) writeAppend(w io.Writer, text string) error {
	if a.tool == tools.Qwen {
		return ErrAppendUnsupported
	}
	return claudeAdapter{}.writeAppend(w, text)
}

func (a claudeFamilyAdapter) parse(line string, run *Run) []Event {
	return claudeAdapter{}.parse(line, run)
}

var claudeBlockedArgs = map[string]int{
	"-p": 0, "--print": 0,
	"--output-format": 1, "--input-format": 1,
	"--resume": 1, "-r": 1, "--session-id": 1,
	"--continue": 0, "-c": 0,
	"--permission-mode": 1, "--dangerously-skip-permissions": 0, "--allow-dangerously-skip-permissions": 0,
}

var qoderBlockedArgs = map[string]int{
	"-p": 0, "--print": 0,
	"--output-format": 1, "--input-format": 1,
	"--resume": 1, "-r": 1, "--session-id": 1,
	"--continue": 0, "-c": 0,
	"--effort": 1, "--allowedTools": 1, "--strict-mcp-config": 0,
}

var qwenBlockedArgs = map[string]int{
	"-p": 1, "--prompt": 1,
	"-i": 1, "--prompt-interactive": 1,
	"--output-format": 1, "-o": 1,
	"--input-format": 1,
	"--resume":       1, "-r": 1, "--session-id": 1,
	"--continue": 0, "-c": 0,
	"--yolo": 0, "-y": 0, "--approval-mode": 1,
	"--effort": 1, "--allowedTools": 1, "--strict-mcp-config": 0,
}

// filterExtraArgs removes flags owned by the adapter or incompatible with the target CLI.
// blocked maps a flag to the number of following positional value arguments it consumes (0 or 1).
func filterExtraArgs(extra []string, blocked map[string]int) []string {
	if len(extra) == 0 || len(blocked) == 0 {
		return extra
	}
	out := make([]string, 0, len(extra))
	for i := 0; i < len(extra); i++ {
		arg := extra[i]
		if n, exists := blocked[arg]; exists {
			i += n
			continue
		}
		if eq := strings.IndexByte(arg, '='); eq > 0 {
			if _, exists := blocked[arg[:eq]]; exists {
				continue
			}
		}
		out = append(out, arg)
	}
	return out
}

func (claudeAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := []string{
		"-p", "--output-format", "stream-json", "--verbose", "--input-format", "stream-json",
		// -p mode has no TTY, so there is nobody to answer a permission prompt; the whole run
		// must be non-interactive or every Bash/Edit call is denied silently.
		"--permission-mode", "bypassPermissions",
	}
	if resume {
		args = append(args, "--resume", sessionID)
	} else {
		args = append(args, "--session-id", sessionID)
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", strings.TrimSpace(req.Model))
	}
	// Claude's thinking intensity is session-level --effort (levels come from the installed version's --help).
	if strings.TrimSpace(req.ThinkingLevel) != "" {
		args = append(args, "--effort", strings.TrimSpace(req.ThinkingLevel))
	}
	// Runtime skills: Claude has no per-skill command-line switch; a per-run private --settings
	// file hides disabled skills via skillOverrides (see prepareSkillPolicy).
	if strings.TrimSpace(req.skillSettingsFile) != "" {
		args = append(args, "--settings", req.skillSettingsFile)
	}
	// Claude only sees this run's MCP servers when --mcp-config is given; --strict-mcp-config
	// keeps the operator's user-level config out of this run, and --allowedTools allows only
	// the injected servers (-p mode has no TTY, so MCP tools are otherwise denied silently).
	if len(req.Mcp) > 0 {
		args = append(args, "--mcp-config", req.mcpFile, "--strict-mcp-config")
		for _, server := range req.Mcp {
			args = append(args, "--allowedTools", "mcp__"+server.Name)
		}
	}
	if strings.TrimSpace(req.SystemPrompt) != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	args = append(args, filterExtraArgs(req.ExtraArgs, claudeBlockedArgs)...)
	return append([]string{binary}, args...), nil
}

func (claudeAdapter) writeInitial(w io.Writer, text string) error {
	payload := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": []map[string]any{{"type": "text", "text": text}},
		},
	}
	return writeJSONLine(w, payload)
}

func (claudeAdapter) writeAppend(w io.Writer, text string) error {
	return claudeAdapter{}.writeInitial(w, text)
}

type claudeEvent struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	SessionID string          `json:"session_id"`
	IsError   bool            `json:"is_error"`
	Result    string          `json:"result"`
	Error     string          `json:"error"`
	Errors    []string        `json:"errors"`
	Usage     json.RawMessage `json:"usage"`
	Message   struct {
		Role    string          `json:"role"`
		Usage   json.RawMessage `json:"usage"`
		Content []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Thinking  string          `json:"thinking"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     map[string]any  `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
		} `json:"content"`
	} `json:"message"`
}

func (claudeAdapter) parse(line string, run *Run) []Event {
	var event claudeEvent
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		return nil
	}
	now := time.Now().UTC()
	switch event.Type {
	case "system":
		if event.SessionID != "" {
			run.setSession(event.SessionID)
		}
		return nil
	case "assistant":
		if session := event.SessionID; session != "" {
			run.setSession(session)
		}
		events := make([]Event, 0, len(event.Message.Content))
		texts := make([]string, 0, 2)
		for _, block := range event.Message.Content {
			switch block.Type {
			case "text":
				if strings.TrimSpace(block.Text) != "" {
					texts = append(texts, block.Text)
				}
			case "tool_use":
				if isPlanToolName(block.Name) {
					run.markPlanToolCall(block.ID)
					if plan, ok := extractPlanFromToolArgs(block.Name, block.Input); ok && run.recordPlan(plan) {
						events = append(events, Event{
							At: now, Kind: EventPlanUpdated, RawType: "assistant.plan",
							Plan: plan,
						})
					}
					continue
				}
				summary := summarizeArgs(block.Input)
				run.noteToolName(block.ID, block.Name)
				events = append(events, Event{
					At: now, Kind: EventToolStarted, RawType: "assistant.tool_use",
					ToolCall: &ToolCall{
						ID:         block.ID,
						Name:       block.Name,
						Status:     "started",
						ArgsDigest: digestValues(block.Input),
						Summary:    summary,
					},
				})
			case "thinking":
				// Do not emit hidden reasoning text; only mark the thinking phase for UI status.
				events = append(events, Event{At: now, Kind: EventProgress, RawType: "assistant.thinking"})
			}
		}
		if len(texts) > 0 {
			text := strings.Join(texts, "\n")
			run.setResult(text)
			events = append(events, Event{At: now, Kind: EventAssistantMessage, RawType: "assistant.message", Text: text})
		}
		rawUsage := event.Message.Usage
		if len(rawUsage) == 0 || string(rawUsage) == "null" {
			rawUsage = event.Usage
		}
		if usage, ok := normalizeClaudeUsage(rawUsage); ok {
			run.observeStepUsage(usage)
			run.setUsage(usage)
			observed := run.Usage()
			events = append(events, Event{At: now, Kind: EventUsage, RawType: "assistant.usage", Usage: &observed})
		}
		return events
	case "user":
		events := make([]Event, 0, 1)
		for _, block := range event.Message.Content {
			if block.Type != "tool_result" {
				continue
			}
			if run.isPlanToolCall(block.ToolUseID) {
				continue
			}
			status := "succeeded"
			if block.IsError {
				status = "failed"
			}
			events = append(events, Event{
				At: now, Kind: EventToolFinished, RawType: "user.tool_result",
				ToolCall: &ToolCall{
					ID:           block.ToolUseID,
					Name:         run.toolName(block.ToolUseID),
					Status:       status,
					ResultDigest: digestValues(block.Content),
					Result:       truncate(resultText(block.Content), resultLogLimit),
				},
			})
		}
		return events
	case "result":
		if event.SessionID != "" {
			run.setSession(event.SessionID)
		}
		if event.IsError {
			errMsg := strings.TrimSpace(event.Result)
			if errMsg == "" && len(event.Errors) > 0 {
				errMsg = strings.TrimSpace(strings.Join(event.Errors, "; "))
			}
			if errMsg == "" {
				errMsg = strings.TrimSpace(event.Error)
			}
			if errMsg == "" {
				errMsg = strings.TrimSpace(event.Subtype)
			}
			if errMsg == "" {
				errMsg = "tool reported an error result"
			}
			run.markFailed(errMsg)
			return []Event{{At: now, Kind: EventError, RawType: "result.error", Error: truncate(errMsg, 400)}}
		}
		run.setResult(event.Result)
		usage, ok := normalizeClaudeUsage(event.Usage)
		if ok {
			run.observeAggregateUsage(usage)
		}
		if ok && (usage.TotalTokens > 0 || run.Usage().TotalTokens == 0) {
			run.setUsage(usage)
		}
		usage = run.Usage()
		return []Event{{
			At: now, Kind: EventTurnCompleted, RawType: "result.success",
			Text: event.Result, Usage: usagePointer(usage),
		}}
	default:
		return nil
	}
}

func normalizeClaudeUsage(raw json.RawMessage) (Usage, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var fields struct {
		InputTokens              *int64 `json:"input_tokens"`
		OutputTokens             *int64 `json:"output_tokens"`
		CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
		InputTokensCamel         *int64 `json:"inputTokens"`
		OutputTokensCamel        *int64 `json:"outputTokens"`
		CacheReadCamel           *int64 `json:"cacheReadTokens"`
		CacheReadInputCamel      *int64 `json:"cacheReadInputTokens"`
		CacheWriteCamel          *int64 `json:"cacheWriteTokens"`
		CacheCreationInputCamel  *int64 `json:"cacheCreationInputTokens"`
		CacheCreation            *struct {
			Ephemeral5mInputTokens *int64 `json:"ephemeral_5m_input_tokens"`
			Ephemeral1hInputTokens *int64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
	}
	var rawMap map[string]any
	_ = json.Unmarshal(raw, &rawMap)
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Usage{Completeness: CompletenessMissing, Raw: rawMap}, false
	}
	inTok := fields.InputTokens
	if inTok == nil {
		inTok = fields.InputTokensCamel
	}
	outTok := fields.OutputTokens
	if outTok == nil {
		outTok = fields.OutputTokensCamel
	}
	cacheRead := fields.CacheReadInputTokens
	if cacheRead == nil {
		cacheRead = fields.CacheReadCamel
	}
	if cacheRead == nil {
		cacheRead = fields.CacheReadInputCamel
	}
	cacheWrite := fields.CacheCreationInputTokens
	if cacheWrite == nil {
		cacheWrite = fields.CacheWriteCamel
	}
	if cacheWrite == nil {
		cacheWrite = fields.CacheCreationInputCamel
	}
	if inTok == nil && outTok == nil && cacheRead == nil && cacheWrite == nil {
		return Usage{Completeness: CompletenessMissing, Raw: rawMap}, false
	}
	usage := Usage{Raw: rawMap, Completeness: CompletenessPartial}
	if inTok != nil {
		usage.InputTokens = *inTok
		usage.Completeness = CompletenessComplete
	}
	if outTok != nil {
		usage.OutputTokens = *outTok
	}
	if cacheRead != nil {
		usage.CacheReadInputTokens = *cacheRead
		usage.InputTokens += *cacheRead
	}
	if cacheWrite != nil {
		usage.CacheWriteInputTokens = *cacheWrite
		usage.InputTokens += *cacheWrite
	}
	if fields.CacheCreation != nil {
		var tok5m, tok1h int64
		if fields.CacheCreation.Ephemeral5mInputTokens != nil {
			tok5m = *fields.CacheCreation.Ephemeral5mInputTokens
		}
		if fields.CacheCreation.Ephemeral1hInputTokens != nil {
			tok1h = *fields.CacheCreation.Ephemeral1hInputTokens
		}
		switch {
		case tok1h > 0 && tok1h > tok5m:
			usage.CacheTTLSeconds = 3600
		case tok5m > 0:
			usage.CacheTTLSeconds = 300
		}
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	if usage.Completeness == CompletenessComplete && outTok == nil {
		usage.Completeness = CompletenessPartial
	}
	return usage, true
}

// ---- Pi ----

type piAdapter struct{}

func (piAdapter) Tool() tools.Tool  { return tools.Pi }
func (piAdapter) stdinDriven() bool { return true }

// Pi encodes the absolute working directory as one directory name under ~/.pi/agent/sessions:
// "--" + cwd with "/" replaced by "-" + "--". A single file-name component is capped at 255
// bytes, so a deep data directory raises ENAMETOOLONG on mkdir.
// Compute it before startup instead of relying on the tool to report it.
const (
	maxFileNameBytes  = 255
	piSessionDirStart = "--"
	piSessionDirEnd   = "--"
)

func piSessionDirName(cwd string) string {
	cleaned := strings.TrimPrefix(filepath.Clean(cwd), "/")
	return piSessionDirStart + strings.ReplaceAll(cleaned, "/", "-") + piSessionDirEnd
}

func (piAdapter) preflight(req Request) error {
	cwd := filepath.Clean(strings.TrimSpace(req.Dir))
	name := piSessionDirName(cwd)
	if len(name) <= maxFileNameBytes {
		return nil
	}
	return fmt.Errorf("%w: Pi session directory name would be %d bytes (limit %d bytes); "+
		"shorten --data-dir/workspace_root so the absolute path stays under %d bytes, then retry. working directory: %s",
		ErrWorkdirTooLong, len(name), maxFileNameBytes,
		maxFileNameBytes-len(piSessionDirStart)-len(piSessionDirEnd), cwd)
}

func (piAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := []string{"--mode", "rpc"}
	if resume {
		args = append(args, "--session", sessionID)
	} else {
		args = append(args, "--session-id", sessionID)
	}
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", strings.TrimSpace(req.Model))
	}
	if strings.TrimSpace(req.ThinkingLevel) != "" {
		args = append(args, "--thinking", strings.TrimSpace(req.ThinkingLevel))
	}
	// Runtime skills: Pi supports --no-skills + --skill <path> to pick exactly which skills load.
	// Paths that no longer exist are skipped (the tool may have removed them), but --no-skills
	// is kept to honor disabled entries.
	args = append(args, piSkillArgs(req.RuntimeSkills, req.SkillsDir, req.NoUserSkills)...)
	// Pi only reads user- and project-level MCP config; this run writes .pi/mcp.json in the
	// working directory. --approve trusts project files for this run only and persists nothing.
	if len(req.Mcp) > 0 {
		args = append(args, "--approve")
	}
	if strings.TrimSpace(req.systemPromptFile) != "" {
		args = append(args, "--append-system-prompt", req.systemPromptFile)
	} else if strings.TrimSpace(req.SystemPrompt) != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	args = append(args, req.ExtraArgs...)
	return append([]string{binary}, args...), nil
}

// pi re-reads the effective thinking level once at startup.
//
// pi clamps --thinking to the levels in the model's thinkingLevelMap and emits no output
// when it does: users only see "configured max, actually ran at high". Ask get_state at
// startup and log a notice when the two differ.
const piStateRequestID = "podgents-state"

type piStartup struct {
	requestedLevel string
}

func (piAdapter) probeStartup(req Request, run *Run, w io.Writer) error {
	level := strings.TrimSpace(req.ThinkingLevel)
	if level == "" {
		return nil
	}
	run.setProtocolState(piStartup{requestedLevel: level})
	return writeJSONLine(w, map[string]any{"id": piStateRequestID, "type": "get_state"})
}

// piStateEvents logs a notice when the requested level differs from the effective one.
func piStateEvents(run *Run, payload json.RawMessage, now time.Time) []Event {
	startup, ok := run.protocolState().(piStartup)
	if !ok || startup.requestedLevel == "" {
		return nil
	}
	var state struct {
		ThinkingLevel string `json:"thinkingLevel"`
	}
	if err := json.Unmarshal(payload, &state); err != nil {
		return nil
	}
	resolved := strings.TrimSpace(state.ThinkingLevel)
	if resolved == "" || resolved == startup.requestedLevel {
		return nil
	}
	return []Event{{
		At: now, Kind: EventNotice, RawType: "thinking_level.clamped",
		Text: "思考等级 " + startup.requestedLevel + " 未被当前模型支持，实际按 " + resolved + " 运行",
	}}
}

func (piAdapter) writeInitial(w io.Writer, text string) error {
	return writeJSONLine(w, map[string]any{"type": "prompt", "message": text})
}

func (piAdapter) writeAppend(w io.Writer, text string) error {
	return writeJSONLine(w, map[string]any{"type": "steer", "message": text})
}

type piEvent struct {
	Type    string `json:"type"`
	Success *bool  `json:"success"`
	Error   string `json:"error"`
	Aborted bool   `json:"aborted"`
	// WillRetry records the real agent_end payload and does not decide completion: even when
	// false, compaction recovery and queued appends may follow, so only agent_settled completes.
	WillRetry bool            `json:"willRetry"`
	ToolName  string          `json:"toolName"`
	ToolID    string          `json:"toolCallId"`
	Args      any             `json:"args"`
	Result    any             `json:"result"`
	IsError   bool            `json:"isError"`
	Duration  int64           `json:"durationMs"`
	Usage     json.RawMessage `json:"usage"`
	// Command and Data are only meaningful in a response to a command we sent.
	Command string          `json:"command"`
	Data    json.RawMessage `json:"data"`
	Message struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"content"`
		Usage json.RawMessage `json:"usage"`
		// When the tool marks a turn as an error (e.g. provider queue timeout), the explanation
		// is only in these fields; without them the user just sees unexplained silence.
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
		DurationMS   int64  `json:"durationMs"`
	} `json:"message"`
}

func (piAdapter) parse(line string, run *Run) []Event {
	var event piEvent
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		return nil
	}
	now := time.Now().UTC()
	switch event.Type {
	case "response":
		if event.Success != nil && !*event.Success {
			run.markFailed(event.Error)
			return []Event{{At: now, Kind: EventError, RawType: "response.error", Error: truncate(event.Error, 400)}}
		}
		if event.Command == "get_state" {
			return piStateEvents(run, event.Data, now)
		}
		return nil
	case "message_end":
		if event.Message.Role != "assistant" {
			return nil
		}
		events := make([]Event, 0, 3)
		// Provider-side failures (queue timeout, rate limit, disconnect) are auto-retried and
		// are not run failures, but they explain the silence; log them without faking error.
		if event.Message.StopReason == "error" && strings.TrimSpace(event.Message.ErrorMessage) != "" {
			line := "模型调用失败：" + truncate(event.Message.ErrorMessage, 200)
			if wait := time.Duration(event.Message.DurationMS) * time.Millisecond; wait >= time.Second {
				line += "（等待 " + wait.Round(time.Second).String() + "）"
			}
			events = append(events, Event{At: now, Kind: EventNotice, RawType: "message_end.error",
				Text: line + "；工具会自动重试"})
		}
		texts := make([]string, 0, 2)
		for _, block := range event.Message.Content {
			if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
				texts = append(texts, block.Text)
			}
		}
		if len(texts) > 0 {
			text := strings.Join(texts, "\n")
			run.setResult(text)
			events = append(events, Event{At: now, Kind: EventAssistantMessage, RawType: "message_end", Text: text})
		}
		if usage, ok := normalizePiUsage(event.Message.Usage); ok {
			run.observeStepUsage(usage)
			run.setUsage(usage)
			observed := run.Usage()
			events = append(events, Event{At: now, Kind: EventUsage, RawType: "message_end.usage", Usage: &observed})
		}
		return events
	case "turn_end":
		// turn_end only ends one assistant reply (including its tool calls), not the whole run:
		// the sequence is turn_end(with toolUse) → turn_start → … → turn_end(stop). Treating it
		// as completion would close input mid-run and lose the tool's later answers.
		usage, ok := normalizePiUsage(event.Message.Usage)
		if ok {
			run.observeStepUsage(usage)
			run.setUsage(usage)
			usage = run.Usage()
		}
		return []Event{{At: now, Kind: EventProgress, RawType: "turn_end", Usage: usagePointer(usage)}}
	case "agent_end":
		// One underlying run ended, but retries, overflow recovery, compaction and queued appends may continue.
		return []Event{{At: now, Kind: EventProgress, RawType: "agent_end"}}
	case "agent_settled":
		// agent_settled means Pi will not continue automatically (retries, compaction and queued
		// messages are done); only this completes the turn. Emit once so input is closed and the
		// UI finishes exactly once.
		events := make([]Event, 0, 2)
		if event.Aborted {
			run.markFailed("pi aborted the run")
			events = append(events, Event{At: now, Kind: EventError, RawType: "agent_settled.aborted", Error: "pi aborted the run"})
		}
		if !run.markTurnCompleted() {
			return events
		}
		// Usage comes from earlier turn_end events; attach it to the completion so callers that
		// read usage per event (e.g. `tools --verify`) still get the same result.
		return append(events, Event{
			At: now, Kind: EventTurnCompleted, RawType: "agent_settled",
			Usage: usagePointer(run.Usage()),
		})
	case "tool_execution_start":
		if isPlanToolName(event.ToolName) {
			run.markPlanToolCall(event.ToolID)
			if plan, ok := extractPlanFromToolArgs(event.ToolName, anyMap(event.Args)); ok && run.recordPlan(plan) {
				return []Event{{At: now, Kind: EventPlanUpdated, RawType: "pi.plan", Plan: plan}}
			}
			return nil
		}
		return []Event{{
			At: now, Kind: EventToolStarted, RawType: "tool_execution_start",
			ToolCall: &ToolCall{
				ID: event.ToolID, Name: event.ToolName, Status: "started",
				ArgsDigest: digestValues(event.Args), Summary: summarizeArgs(anyMap(event.Args)),
			},
		}}
	case "tool_execution_end":
		if run.isPlanToolCall(event.ToolID) || isPlanToolName(event.ToolName) {
			run.markPlanToolCall(event.ToolID)
			if plan, ok := extractPlanFromMap(anyMap(event.Args)); ok && run.recordPlan(plan) {
				return []Event{{At: now, Kind: EventPlanUpdated, RawType: "pi.plan", Plan: plan}}
			}
			return nil
		}
		status := "succeeded"
		if event.IsError {
			status = "failed"
		}
		return []Event{{
			At: now, Kind: EventToolFinished, RawType: "tool_execution_end",
			ToolCall: &ToolCall{
				ID: event.ToolID, Name: event.ToolName, Status: status,
				ArgsDigest: digestValues(event.Args), ResultDigest: digestValues(event.Result),
				Result: truncate(resultText(event.Result), resultLogLimit), DurationMS: event.Duration,
			},
		}}
	case "error":
		run.markFailed(event.Error)
		return []Event{{At: now, Kind: EventError, RawType: "error", Error: truncate(event.Error, 400)}}
	default:
		return nil
	}
}

func normalizePiUsage(raw json.RawMessage) (Usage, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var fields struct {
		Input      *int64 `json:"input"`
		Output     *int64 `json:"output"`
		CacheRead  *int64 `json:"cacheRead"`
		CacheWrite *int64 `json:"cacheWrite"`
		Total      *int64 `json:"totalTokens"`
	}
	var rawMap map[string]any
	_ = json.Unmarshal(raw, &rawMap)
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Usage{Completeness: CompletenessMissing, Raw: rawMap}, false
	}
	usage := Usage{Raw: rawMap, Completeness: CompletenessPartial}
	if fields.Input != nil {
		usage.InputTokens = *fields.Input
		usage.Completeness = CompletenessComplete
	}
	if fields.Output != nil {
		usage.OutputTokens = *fields.Output
	}
	if fields.CacheRead != nil {
		usage.CacheReadInputTokens = *fields.CacheRead
		usage.InputTokens += *fields.CacheRead
	}
	if fields.CacheWrite != nil {
		usage.CacheWriteInputTokens = *fields.CacheWrite
		usage.InputTokens += *fields.CacheWrite
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	if usage.TotalTokens == 0 && fields.Total != nil {
		usage.TotalTokens = *fields.Total
	}
	return usage, true
}

func writeJSONLine(w io.Writer, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "%s\n", data); err != nil {
		return err
	}
	return nil
}

func anyMap(value any) map[string]any {
	if value == nil {
		return nil
	}
	if typed, ok := value.(map[string]any); ok {
		return typed
	}
	return nil
}

// anyValue decodes raw JSON from tool events into a summarizable value; on failure it keeps the raw text.
func anyValue(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	return value
}

// codexMcpToolName marks MCP calls with a stable prefix to distinguish them from built-in tools.
func codexMcpToolName(server, tool string) string {
	server, tool = strings.TrimSpace(server), strings.TrimSpace(tool)
	if server == "" {
		return "mcp:" + tool
	}
	return "mcp:" + server + "/" + tool
}
