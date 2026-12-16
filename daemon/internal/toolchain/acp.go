package toolchain

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// ---- Agent Client Protocol (ACP) ----
//
// Messages used here, in ACP wire shape:
//
//	initialize                  {protocolVersion:1, clientInfo, clientCapabilities}
//	session/new                 {cwd, mcpServers}            → {sessionId, models, configOptions}
//	session/load|session/resume {cwd, sessionId, mcpServers} → resume an existing session
//	session/set_model           {sessionId, modelId}
//	session/set_config_option   {sessionId, configId, value}
//	session/prompt              {sessionId, prompt:[{type:"text",text}]} → {stopReason, usage}
//	session/cancel              {sessionId}
//	session/request_permission  server→client permission request → auto-selects allow option
//	notification session/update {sessionId, update:{sessionUpdate, content, toolCallId, title, status, usage}}
//
// Like Codex app-server this is JSON-RPC over stdin/stdout: requests carry an
// incrementing id, responses match by id, frames without an id are notifications.
type acpAdapter struct {
	tool tools.Tool
	args []string
}

func (a acpAdapter) Tool() tools.Tool  { return a.tool }
func (a acpAdapter) stdinDriven() bool { return true }

func (a acpAdapter) appendSupported() bool {
	return a.tool == tools.Kiro || a.tool == tools.Grok || a.tool == tools.Antigravity
}

var acpBlockedArgs = map[string]int{
	"--acp": 0,
	"acp":   0,
	"stdio": 0,
}

var antigravityACPBlockedArgs = map[string]int{
	"acp": 0, "--acp": 0, "--stdio": 0,
	"--add-dir": 1, "--dangerously-skip-permissions": 0,
	"-p": 1, "--print": 1, "--prompt": 1,
	"-i": 1, "--prompt-interactive": 1,
	"-c": 0, "--continue": 0,
	"--conversation": 1, "--model": 1, "--effort": 1,
	"--output-format": 1, "--input-format": 1, "--print-timeout": 1,
	"--settings": 1,
	"-tools":     1, "--tools": 1,
	"--allowedTools": 1, "--allowed-tools": 1,
	"--disallowedTools": 1, "--disallowed-tools": 1,
	"--permission-mode": 1, "--mcp-config": 1, "--strict-mcp-config": 0,
	"--session-id": 1, "--session": 1, "--resume": 1, "-r": 1,
	"--yolo": 0, "--force": 0, "-f": 0,
	"--approve-mcps": 0, "--approve": 0,
	"--thinking": 1, "--reasoning-effort": 1,
	"--max-turns": 1, "--append-system-prompt": 1, "--system-prompt": 1,
	"--no-skills": 0, "--skill": 1,
}

func (a acpAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	if a.tool == tools.Antigravity {
		args := append([]string{}, a.args...)
		if dir := strings.TrimSpace(req.Dir); dir != "" {
			args = append(args, "--add-dir", dir)
		}
		args = append(args, filterExtraArgs(req.ExtraArgs, antigravityACPBlockedArgs)...)
		return append([]string{binary}, args...), nil
	}
	extra := filterExtraArgs(req.ExtraArgs, acpBlockedArgs)
	args := append([]string{}, a.args...)
	if a.tool == tools.Grok && len(args) > 0 && args[len(args)-1] == "stdio" {
		prefix := append([]string{}, args[:len(args)-1]...)
		if effort := strings.TrimSpace(req.ThinkingLevel); effort != "" {
			prefix = append(prefix, "--effort", effort)
		}
		prefix = append(prefix, extra...)
		args = append(prefix, "stdio")
		return append([]string{binary}, args...), nil
	}
	if (a.tool == tools.Kimi || a.tool == tools.CommandCode) && len(args) == 1 && args[0] == "acp" && len(extra) > 0 {
		return append(append([]string{binary}, extra...), "acp"), nil
	}
	args = append(args, extra...)
	return append([]string{binary}, args...), nil
}

// writeInitial is not called: ACP's first input goes through session/prompt,
// sent by the state machine after negotiation completes.
func (acpAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }

func (acpAdapter) writeAppend(io.Writer, string) error { return ErrAppendUnsupported }

func (a acpAdapter) prepareSession(req Request, sessionID string, resume bool, run *Run) {
	run.setProtocolState(&acpSession{
		dir:           req.Dir,
		model:         strings.TrimSpace(req.Model),
		thinkingLevel: strings.TrimSpace(req.ThinkingLevel),
		resumeID:      strings.TrimSpace(sessionID),
		resume:        resume && strings.TrimSpace(sessionID) != "",
		mcp:           req.Mcp,
		inflight:      map[int64]acpInflightRequest{},
	})
}

type acpConfigKind string

const (
	acpConfigKindNone     acpConfigKind = ""
	acpConfigKindMode     acpConfigKind = "mode"
	acpConfigKindModel    acpConfigKind = "model"
	acpConfigKindThinking acpConfigKind = "thinking"
)

type acpConfigCall struct {
	method string
	kind   acpConfigKind
	params map[string]any
}

type acpInflightRequest struct {
	method string
	kind   acpConfigKind
}

// acpSession is the state of one ACP run.
type acpSession struct {
	mu sync.Mutex
	w  io.Writer

	dir           string
	model         string
	thinkingLevel string
	resumeID      string
	resume        bool
	mcp           []McpServer

	nextID   int64
	inflight map[int64]acpInflightRequest
	// queue holds pending inputs; once the session exists they are sent in
	// order as session/prompt.
	queue            []string
	pendingConfigs   []acpConfigCall
	awaitingConfig   bool
	hasModelCatalog  bool
	activePrompts    int
	promptUsageSeen  bool
	sessionID        string
	replayingHistory bool
	triedAltResume   bool
	finished         bool
}

// writeSessionInitial sends initialize and queues this turn's prompt.
func (a acpAdapter) writeSessionInitial(run *Run, w io.Writer, text string) error {
	session, ok := run.protocolState().(*acpSession)
	if !ok {
		return fmt.Errorf("acp session state is missing")
	}
	session.mu.Lock()
	session.w = w
	session.queue = append(session.queue, text)
	session.mu.Unlock()
	_, err := session.send("initialize", map[string]any{
		"protocolVersion": 1,
		"clientInfo":      map[string]any{"name": "podgents-daemon", "version": "1"},
		// No terminal/fs capabilities: the tool executes, the platform only
		// consumes the message stream.
		"clientCapabilities": map[string]any{},
	})
	return err
}

func (a acpAdapter) writeSessionAppend(run *Run, w io.Writer, text string) error {
	if !a.appendSupported() {
		return ErrAppendUnsupported
	}
	session, ok := run.protocolState().(*acpSession)
	if !ok || session == nil {
		return ErrAppendUnsupported
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.w == nil || session.finished {
		return ErrInputClosed
	}
	if a.tool == tools.Antigravity {
		if session.sessionID == "" || session.awaitingConfig {
			session.queue = append(session.queue, text)
			return nil
		}
		_, err := session.sendWhileLocked("session/prompt", acpConfigKindNone, map[string]any{
			"sessionId": session.sessionID,
			"prompt":    []map[string]any{{"type": "text", "text": text}},
		})
		if err != nil {
			return err
		}
		session.activePrompts++
		return nil
	}
	if session.sessionID == "" {
		return ErrInputClosed
	}
	var frame map[string]any
	switch a.tool {
	case tools.Kiro:
		frame = map[string]any{
			"jsonrpc": "2.0",
			"method":  "_session/steer",
			"params": map[string]any{
				"sessionId": session.sessionID,
				"message":   text,
			},
		}
	case tools.Grok:
		frame = map[string]any{
			"jsonrpc": "2.0",
			"method":  "_x.ai/interject",
			"params": map[string]any{
				"sessionId": session.sessionID,
				"text":      text,
			},
		}
	default:
		return ErrAppendUnsupported
	}
	return writeJSONLine(session.w, frame)
}

func (s *acpSession) send(method string, params map[string]any) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sendWhileLocked(method, acpConfigKindNone, params)
}

// sendWhileLocked writes one JSON-RPC request while the caller holds s.mu.
func (s *acpSession) sendWhileLocked(method string, kind acpConfigKind, params map[string]any) (int64, error) {
	if s.w == nil {
		return 0, fmt.Errorf("acp stdin is not ready")
	}
	s.nextID++
	id := s.nextID
	frame := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		frame["params"] = params
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(s.w, "%s\n", data); err != nil {
		return 0, err
	}
	s.inflight[id] = acpInflightRequest{method: method, kind: kind}
	return id, nil
}

type acpFrame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func parseACPRequestID(raw json.RawMessage) (int64, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, false
	}
	var id int64
	if err := json.Unmarshal(raw, &id); err == nil {
		return id, true
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		if parsed, err := strconv.ParseInt(strings.TrimSpace(str), 10, 64); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

type acpUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	RawInput      map[string]any  `json:"rawInput"`
	RawOutput     json.RawMessage `json:"rawOutput"`
	Usage         json.RawMessage `json:"usage"`
	Used          *int64          `json:"used"`
	Size          *int64          `json:"size"`
}

func (a acpAdapter) parse(line string, run *Run) []Event {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var frame acpFrame
	if err := json.Unmarshal([]byte(trimmed), &frame); err != nil {
		return nil
	}
	session, _ := run.protocolState().(*acpSession)
	now := time.Now().UTC()

	hasID := len(frame.ID) > 0 && strings.TrimSpace(string(frame.ID)) != "null"
	if frame.Method != "" {
		if session != nil && hasID {
			session.mu.Lock()
			if session.w != nil {
				var payload map[string]any
				if frame.Method == "session/request_permission" {
					optionID := selectACPPermissionOption(frame.Params)
					payload = map[string]any{
						"jsonrpc": "2.0",
						"id":      frame.ID,
						"result": map[string]any{
							"outcome": map[string]any{
								"outcome":  "selected",
								"optionId": optionID,
							},
						},
					}
				} else {
					payload = map[string]any{
						"jsonrpc": "2.0", "id": frame.ID,
						"error": map[string]any{"code": -32601, "message": "podgents does not handle ACP client requests"},
					}
				}
				if data, err := json.Marshal(payload); err == nil {
					_, _ = fmt.Fprintf(session.w, "%s\n", data)
				}
			}
			session.mu.Unlock()
		}
		if frame.Method == "session/update" {
			return a.sessionUpdates(session, frame.Params, run, now)
		}
		return nil
	}
	reqID, ok := parseACPRequestID(frame.ID)
	if !ok || session == nil {
		return nil
	}
	session.mu.Lock()
	inflight := session.inflight[reqID]
	delete(session.inflight, reqID)
	hasModelCatalog := session.hasModelCatalog
	requestedModel := session.model
	session.mu.Unlock()
	method := inflight.method
	if frame.Error != nil {
		errMsg := strings.TrimSpace(frame.Error.Message)
		if errMsg == "" {
			if method != "" {
				errMsg = fmt.Sprintf("acp %s failed (code %d)", method, frame.Error.Code)
			} else {
				errMsg = fmt.Sprintf("acp request failed (code %d)", frame.Error.Code)
			}
		}
		// Model selection errors are fatal: continuing to session/prompt would execute without
		// a valid model or with the wrong model.
		if method == "session/set_model" || (method == "session/set_config_option" && inflight.kind == acpConfigKindModel) {
			msg := formatACPModelSelectionError(a.tool, method, requestedModel, hasModelCatalog, frame.Error.Code, errMsg)
			return a.failACP(session, run, msg, true, now)
		}
		// Non-fatal configuration methods: if an ACP runtime rejects set_mode, non-model config options,
		// or Kiro's effort command, keep the session alive and continue with the prompt.
		if method == "session/set_mode" || method == "session/set_config_option" || method == "_kiro.dev/commands/execute" {
			return a.afterConfigStep(session, run, now)
		}
		// Fallback between session/load and session/resume; if both fail, report the resume failure.
		if method == "session/load" || method == "session/resume" {
			return a.onResumeError(session, method, errMsg, run, now)
		}
		if method == "session/prompt" {
			session.mu.Lock()
			if session.activePrompts > 0 {
				session.activePrompts--
			}
			session.mu.Unlock()
		}
		return a.failACP(session, run, errMsg, method == "initialize" || method == "session/new", now)
	}
	switch method {
	case "initialize":
		return a.afterInitialize(session, run, now)
	case "session/new", "session/load", "session/resume":
		return a.afterSession(session, frame.Result, run, now)
	case "session/set_mode", "session/set_model", "session/set_config_option", "_kiro.dev/commands/execute":
		return a.afterConfigStep(session, run, now)
	case "session/prompt":
		return a.afterPrompt(frame.Result, run, now)
	}
	return nil
}

// selectACPPermissionOption picks an allow option from a session/request_permission request
// so headless tool execution can proceed without an interactive prompt.
func selectACPPermissionOption(params json.RawMessage) string {
	var req struct {
		Options []struct {
			OptionID string `json:"optionId"`
			ID       string `json:"id"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(params, &req)
	optID := func(idx int) string {
		if id := strings.TrimSpace(req.Options[idx].OptionID); id != "" {
			return id
		}
		return strings.TrimSpace(req.Options[idx].ID)
	}
	for i, opt := range req.Options {
		kind := strings.ToLower(strings.TrimSpace(opt.Kind))
		if kind == "allow_session" || kind == "approve_for_session" || kind == "allow_always" {
			if id := optID(i); id != "" {
				return id
			}
		}
	}
	for i, opt := range req.Options {
		kind := strings.ToLower(strings.TrimSpace(opt.Kind))
		id := strings.ToLower(optID(i))
		if kind == "allow_once" || strings.HasPrefix(kind, "allow") ||
			strings.HasPrefix(id, "allow") || strings.HasPrefix(id, "approve") {
			if rawID := optID(i); rawID != "" {
				return rawID
			}
		}
	}
	if len(req.Options) > 0 {
		if id := optID(0); id != "" {
			return id
		}
	}
	return "allow"
}

func acpResumeMethod(tool tools.Tool) string {
	switch tool {
	case tools.Kimi, tools.Hermes, tools.Reasonix, tools.ZeroClaw, tools.Qoder, tools.QoderCN, tools.Antigravity, tools.CommandCode, tools.MistralVibe:
		return "session/resume"
	default:
		return "session/load"
	}
}

// failACP terminates the ACP state machine, records the failure on the run, and closes stdin
// so persistent ACP servers exit instead of idling until timeout.
func (a acpAdapter) failACP(session *acpSession, run *Run, msg string, clearNewSession bool, now time.Time) []Event {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "acp request failed"
	}
	if session != nil {
		session.mu.Lock()
		session.finished = true
		session.replayingHistory = false
		session.awaitingConfig = false
		session.pendingConfigs = nil
		session.queue = nil
		isResume := session.resume
		session.mu.Unlock()
		if clearNewSession && !isResume {
			run.clearSession()
		}
	}
	run.markFailed(msg)
	_ = run.CloseInput()
	return []Event{{At: now, Kind: EventError, RawType: "acp.error", Error: truncate(msg, 400)}}
}

func isACPInvalidModelError(code int, msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	for _, pattern := range []string{
		"unknown model",
		"invalid model",
		"model not found",
		"unsupported model",
		"no such model",
		"model does not exist",
		"does not support model",
	} {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

func formatACPModelSelectionError(tool tools.Tool, method, model string, hasModelCatalog bool, code int, errMsg string) string {
	if hasModelCatalog && isACPInvalidModelError(code, errMsg) {
		if model != "" {
			return fmt.Sprintf("acp invalid model %q (%s): %s", model, method, errMsg)
		}
		return fmt.Sprintf("acp invalid model (%s): %s", method, errMsg)
	}
	if tool == tools.Antigravity && !hasModelCatalog {
		return fmt.Sprintf("acp model catalog unavailable (%s): %s", method, errMsg)
	}
	if model != "" {
		return fmt.Sprintf("acp model selection failed for %q (%s): %s", model, method, errMsg)
	}
	return fmt.Sprintf("acp model selection failed (%s): %s", method, errMsg)
}

func (a acpAdapter) onResumeError(session *acpSession, failedMethod, errMsg string, run *Run, now time.Time) []Event {
	session.mu.Lock()
	if session.finished {
		session.mu.Unlock()
		return nil
	}
	servers := acpMcpServers(a.tool, session.mcp)
	if !session.triedAltResume && session.resumeID != "" {
		session.triedAltResume = true
		alt := "session/resume"
		if failedMethod == "session/resume" {
			alt = "session/load"
		}
		session.replayingHistory = true
		_, err := session.sendWhileLocked(alt, acpConfigKindNone, map[string]any{
			"cwd": session.dir, "sessionId": session.resumeID, "mcpServers": servers,
		})
		session.mu.Unlock()
		if err != nil {
			return a.failACP(session, run, fmt.Sprintf("acp %s failed: %v", alt, err), false, now)
		}
		return nil
	}
	session.replayingHistory = false
	session.mu.Unlock()
	if strings.TrimSpace(errMsg) == "" {
		errMsg = "acp session resume failed"
	}
	return a.failACP(session, run, errMsg, false, now)
}

// afterInitialize creates or resumes the session.
func (a acpAdapter) afterInitialize(session *acpSession, run *Run, now time.Time) []Event {
	session.mu.Lock()
	if session.finished {
		session.mu.Unlock()
		return nil
	}
	servers := acpMcpServers(a.tool, session.mcp)
	if session.resume && session.resumeID != "" {
		session.replayingHistory = true
		method := acpResumeMethod(a.tool)
		_, err := session.sendWhileLocked(method, acpConfigKindNone, map[string]any{
			"cwd": session.dir, "sessionId": session.resumeID, "mcpServers": servers,
		})
		session.mu.Unlock()
		if err != nil {
			return a.failACP(session, run, fmt.Sprintf("acp %s failed: %v", method, err), false, now)
		}
		return nil
	}
	_, err := session.sendWhileLocked("session/new", acpConfigKindNone, map[string]any{"cwd": session.dir, "mcpServers": servers})
	session.mu.Unlock()
	if err != nil {
		return a.failACP(session, run, fmt.Sprintf("acp session/new failed: %v", err), true, now)
	}
	return nil
}

type acpSessionResult struct {
	SessionID string `json:"sessionId"`
	Models    struct {
		CurrentModelID  string            `json:"currentModelId"`
		AvailableModels []json.RawMessage `json:"availableModels"`
	} `json:"models"`
	ConfigOptions []struct {
		ID           string          `json:"id"`
		Category     string          `json:"category"`
		CurrentValue string          `json:"currentValue"`
		Options      json.RawMessage `json:"options"`
	} `json:"configOptions"`
}

// inspectACPSessionModels returns the model config option ID (if present) and reports whether
// the session response advertises any available or active model.
func inspectACPSessionModels(payload acpSessionResult) (modelConfigID string, hasModelCatalog bool) {
	hasModelsField := len(payload.Models.AvailableModels) > 0 || strings.TrimSpace(payload.Models.CurrentModelID) != ""
	modelOptionAvailable := false
	for _, opt := range payload.ConfigOptions {
		if strings.EqualFold(strings.TrimSpace(opt.Category), "model") || strings.EqualFold(strings.TrimSpace(opt.ID), "model") {
			modelConfigID = strings.TrimSpace(opt.ID)
			modelOptionAvailable = acpModelConfigOptionAvailable(opt.CurrentValue, opt.Options)
			break
		}
	}
	return modelConfigID, hasModelsField || modelOptionAvailable
}

func acpModelConfigOptionAvailable(currentValue string, rawOptions json.RawMessage) bool {
	if strings.TrimSpace(currentValue) != "" {
		return true
	}
	trimmed := strings.TrimSpace(string(rawOptions))
	if trimmed == "" {
		// Options field omitted (minimal/legacy ACP response); treat model selection as available.
		return true
	}
	if trimmed == "null" {
		// Explicit null options with no active model indicates an unloaded/empty catalog.
		return false
	}
	var choices []struct {
		Value   string `json:"value"`
		ID      string `json:"id"`
		Options []struct {
			Value string `json:"value"`
			ID    string `json:"id"`
		} `json:"options"`
	}
	if err := json.Unmarshal(rawOptions, &choices); err != nil {
		return true
	}
	for _, choice := range choices {
		if len(choice.Options) > 0 {
			for _, nested := range choice.Options {
				if strings.TrimSpace(nested.Value) != "" || strings.TrimSpace(nested.ID) != "" {
					return true
				}
			}
			continue
		}
		if strings.TrimSpace(choice.Value) != "" || strings.TrimSpace(choice.ID) != "" {
			return true
		}
	}
	return false
}

// afterSession records the session id, sets the model and thinking config option, then sends the first
// queued prompt.
func (a acpAdapter) afterSession(session *acpSession, result json.RawMessage, run *Run, now time.Time) []Event {
	var payload acpSessionResult
	_ = json.Unmarshal(result, &payload)
	modelConfigID, hasModelCatalog := inspectACPSessionModels(payload)

	session.mu.Lock()
	if session.finished {
		session.mu.Unlock()
		return nil
	}
	session.replayingHistory = false
	session.hasModelCatalog = hasModelCatalog
	if payload.SessionID != "" {
		session.sessionID = payload.SessionID
	}
	if session.sessionID == "" && session.resumeID != "" {
		session.sessionID = session.resumeID
	}
	// Antigravity omits model options when its background model catalog fetch fails (e.g. TLS timeout).
	// Fail immediately rather than dispatching a prompt into a model-less executor.
	if a.tool == tools.Antigravity && !hasModelCatalog {
		requestedModel := session.model
		session.mu.Unlock()
		msg := "acp model catalog unavailable: antigravity session returned no available models"
		if requestedModel != "" {
			msg = fmt.Sprintf("%s (requested model: %s)", msg, requestedModel)
		}
		return a.failACP(session, run, msg, true, now)
	}
	if session.sessionID != "" {
		run.setSession(session.sessionID)
	}
	configCalls := make([]acpConfigCall, 0, 3)
	if a.tool == tools.CommandCode && session.sessionID != "" {
		// Command Code ACP starts in "default" approval mode; switch to "bypass" for unattended runs.
		configCalls = append(configCalls, acpConfigCall{
			method: "session/set_mode",
			kind:   acpConfigKindMode,
			params: map[string]any{
				"sessionId": session.sessionID,
				"modeId":    "bypass",
			},
		})
	} else if a.tool == tools.MistralVibe && session.sessionID != "" {
		// Mistral Vibe ACP defaults to interactive approval; switch to "auto-approve" for unattended runs.
		configCalls = append(configCalls, acpConfigCall{
			method: "session/set_mode",
			kind:   acpConfigKindMode,
			params: map[string]any{
				"sessionId": session.sessionID,
				"modeId":    "auto-approve",
			},
		})
	}
	if session.model != "" && a.supportsSetModel() {
		if modelConfigID != "" {
			configCalls = append(configCalls, acpConfigCall{
				method: "session/set_config_option",
				kind:   acpConfigKindModel,
				params: map[string]any{
					"sessionId": session.sessionID,
					"configId":  modelConfigID,
					"value":     session.model,
				},
			})
		} else {
			configCalls = append(configCalls, acpConfigCall{
				method: "session/set_model",
				kind:   acpConfigKindModel,
				params: map[string]any{
					"sessionId": session.sessionID, "modelId": session.model,
				},
			})
		}
	}
	if session.thinkingLevel != "" && a.tool != tools.Grok && a.tool != tools.MistralVibe && a.tool != tools.OpenHands {
		configID := ""
		for _, opt := range payload.ConfigOptions {
			id := strings.ToLower(strings.TrimSpace(opt.ID))
			cat := strings.ToLower(strings.TrimSpace(opt.Category))
			if id == "effort" || id == "thinking" || id == "thought_level" || id == "thinking_effort" || id == "reasoning_effort" ||
				cat == "thought_level" || cat == "effort" || cat == "thinking" {
				configID = strings.TrimSpace(opt.ID)
				break
			}
		}
		if configID == "" && a.tool == tools.CommandCode {
			configID = "effort"
		}
		if configID != "" {
			configCalls = append(configCalls, acpConfigCall{
				method: "session/set_config_option",
				kind:   acpConfigKindThinking,
				params: map[string]any{
					"sessionId": session.sessionID,
					"configId":  configID,
					"value":     session.thinkingLevel,
				},
			})
		} else if a.tool == tools.Kiro {
			configCalls = append(configCalls, acpConfigCall{
				method: "_kiro.dev/commands/execute",
				kind:   acpConfigKindThinking,
				params: map[string]any{
					"sessionId": session.sessionID,
					"command": map[string]any{
						"command": "effort",
						"args":    map[string]any{"level": session.thinkingLevel},
					},
				},
			})
		}
	}
	// Antigravity, Command Code, and Mistral Vibe serialize config updates so mode/config changes
	// settle before the first prompt, and any session with a model selection call must finish
	// model setup before sending session/prompt so a rejected model cannot execute the prompt
	// or cause duplicate side effects on retry.
	if (a.tool == tools.Antigravity || a.tool == tools.CommandCode || a.tool == tools.MistralVibe || hasACPModelConfigCall(configCalls)) && len(configCalls) > 0 {
		session.awaitingConfig = true
		session.pendingConfigs = configCalls[1:]
		first := configCalls[0]
		_, err := session.sendWhileLocked(first.method, first.kind, first.params)
		session.mu.Unlock()
		if err != nil {
			return a.failACP(session, run, fmt.Sprintf("acp %s failed: %v", first.method, err), true, now)
		}
		return nil
	}
	for _, call := range configCalls {
		if _, err := session.sendWhileLocked(call.method, call.kind, call.params); err != nil {
			session.mu.Unlock()
			return a.failACP(session, run, fmt.Sprintf("acp %s failed: %v", call.method, err), true, now)
		}
	}
	if err := a.flushQueuedPromptsLocked(session); err != nil {
		session.mu.Unlock()
		return a.failACP(session, run, fmt.Sprintf("acp session/prompt failed: %v", err), true, now)
	}
	session.mu.Unlock()
	return nil
}

func hasACPModelConfigCall(calls []acpConfigCall) bool {
	for _, call := range calls {
		if call.kind == acpConfigKindModel {
			return true
		}
	}
	return false
}

// afterConfigStep advances serialized ACP configuration calls and sends queued prompts once done.
func (a acpAdapter) afterConfigStep(session *acpSession, run *Run, now time.Time) []Event {
	if session == nil {
		return nil
	}
	session.mu.Lock()
	if session.finished || !session.awaitingConfig {
		session.mu.Unlock()
		return nil
	}
	if len(session.pendingConfigs) > 0 {
		next := session.pendingConfigs[0]
		session.pendingConfigs = session.pendingConfigs[1:]
		_, err := session.sendWhileLocked(next.method, next.kind, next.params)
		session.mu.Unlock()
		if err != nil {
			return a.failACP(session, run, fmt.Sprintf("acp %s failed: %v", next.method, err), true, now)
		}
		return nil
	}
	session.awaitingConfig = false
	if err := a.flushQueuedPromptsLocked(session); err != nil {
		session.mu.Unlock()
		return a.failACP(session, run, fmt.Sprintf("acp session/prompt failed: %v", err), true, now)
	}
	session.mu.Unlock()
	return nil
}

func (a acpAdapter) flushQueuedPromptsLocked(session *acpSession) error {
	for len(session.queue) > 0 {
		text := session.queue[0]
		session.queue = session.queue[1:]
		if _, err := session.sendWhileLocked("session/prompt", acpConfigKindNone, map[string]any{
			"sessionId": session.sessionID,
			"prompt":    []map[string]any{{"type": "text", "text": text}},
		}); err != nil {
			return err
		}
		session.activePrompts++
	}
	return nil
}

func (a acpAdapter) supportsSetModel() bool {
	switch a.tool {
	case tools.QwenPaw, tools.MiniMaxCode, tools.ZeroClaw, tools.MistralVibe, tools.OpenHands:
		return false
	default:
		return true
	}
}

// afterPrompt handles the prompt response: extracts any terminal usage, checks stopReason, and completes the turn.
func (a acpAdapter) afterPrompt(result json.RawMessage, run *Run, now time.Time) []Event {
	session, _ := run.protocolState().(*acpSession)
	usageUpdated := false
	if usage, ok := extractACPPromptResultUsage(result); ok {
		run.observeAggregateUsage(usage)
		if session != nil {
			session.mu.Lock()
			alreadySeen := session.promptUsageSeen
			session.promptUsageSeen = true
			session.mu.Unlock()
			if alreadySeen {
				run.addUsage(usage)
			} else {
				run.setUsage(usage)
			}
		} else {
			run.setUsage(usage)
		}
		usageUpdated = true
	} else if a.tool == tools.Kimi && (run.Usage().Completeness == "" || run.Usage().Completeness == CompletenessMissing) {
		if usage, ok := readKimiSessionWireUsage(run.SessionID()); ok {
			run.observeAggregateUsage(usage)
			run.setUsage(usage)
			usageUpdated = true
		}
	}
	if session != nil {
		session.mu.Lock()
		if session.finished {
			session.mu.Unlock()
			return nil
		}
		if session.activePrompts > 0 {
			session.activePrompts--
		}
		if session.activePrompts > 0 {
			session.mu.Unlock()
			if a.tool == tools.Antigravity {
				if noModelMsg, ok := detectAntigravityNoModelOutput(run.Result(), run.sawToolCalls()); ok {
					run.setResult("")
					return a.failACP(session, run, "acp model unavailable: "+noModelMsg, true, now)
				}
			}
			if usageUpdated {
				return []Event{{At: now, Kind: EventUsage, RawType: "acp.usage", Usage: usagePointer(run.Usage())}}
			}
			return nil
		}
		session.finished = true
		session.mu.Unlock()
	}
	var stopPayload struct {
		StopReason string `json:"stopReason"`
	}
	_ = json.Unmarshal(result, &stopPayload)
	switch strings.ToLower(strings.TrimSpace(stopPayload.StopReason)) {
	case "cancelled", "canceled", "refusal", "error":
		msg := "acp prompt stopped with reason: " + strings.TrimSpace(stopPayload.StopReason)
		return a.failACP(session, run, msg, false, now)
	}
	if a.tool == tools.Antigravity {
		if noModelMsg, ok := detectAntigravityNoModelOutput(run.Result(), run.sawToolCalls()); ok {
			run.setResult("")
			return a.failACP(session, run, "acp model unavailable: "+noModelMsg, true, now)
		}
	}
	if !run.markTurnCompleted() {
		return nil
	}
	return []Event{{
		At: now, Kind: EventTurnCompleted, RawType: "acp.stop",
		Text: run.Result(), Usage: usagePointer(run.Usage()),
	}}
}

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
		SessionID string          `json:"sessionId"`
		Update    acpUpdate       `json:"update"`
		Meta      json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(params, &payload); err != nil {
		return nil
	}
	update := payload.Update
	events := make([]Event, 0, 2)
	if a.tool == tools.OpenHands {
		if usage, ok := parseOpenHandsMetaUsage(payload.Meta); ok {
			prev := run.Usage()
			run.observeAggregateUsage(usage)
			run.setUsage(usage)
			observed := run.Usage()
			if observed.InputTokens != prev.InputTokens ||
				observed.OutputTokens != prev.OutputTokens ||
				observed.CacheReadInputTokens != prev.CacheReadInputTokens ||
				observed.TotalTokens != prev.TotalTokens {
				events = append(events, Event{At: now, Kind: EventUsage, RawType: "acp.usage", Usage: usagePointer(observed)})
			}
		}
	}
	switch update.SessionUpdate {
	case "agent_message_chunk":
		text := extractACPContentText(update.Content)
		if text == "" {
			return events
		}
		// ACP message chunks are incremental: preserve leading/trailing spaces between tokens.
		run.appendResult(text)
		events = append(events, Event{At: now, Kind: EventAssistantMessage, RawType: "acp.message", Text: text})
	case "agent_thought_chunk":
		events = append(events, Event{At: now, Kind: EventProgress, RawType: "acp.thought"})
	case "tool_call":
		name := acpToolName(update, "")
		run.noteToolName(update.ToolCallID, name)
		summary := truncate(update.Title, 200)
		if summary == "" {
			summary = summarizeArgs(update.RawInput)
		}
		events = append(events, Event{
			At: now, Kind: EventToolStarted, RawType: "acp.tool_call",
			ToolCall: &ToolCall{
				ID: update.ToolCallID, Name: name, Status: "started",
				ArgsDigest: digestValues(update.RawInput), Summary: summary,
			},
		})
	case "tool_call_update":
		statusLower := strings.ToLower(strings.TrimSpace(update.Status))
		switch statusLower {
		case "in_progress", "pending", "running", "started":
			return events
		}
		status := "succeeded"
		if statusLower == "failed" || statusLower == "error" || statusLower == "cancelled" || statusLower == "canceled" {
			status = "failed"
		}
		name := acpToolName(update, run.toolName(update.ToolCallID))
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

func acpToolName(update acpUpdate, fallback string) string {
	if strings.TrimSpace(update.Name) != "" {
		return truncate(update.Name, 120)
	}
	if strings.TrimSpace(update.Title) != "" {
		return truncate(update.Title, 120)
	}
	if strings.TrimSpace(update.Kind) != "" {
		return update.Kind
	}
	if strings.TrimSpace(fallback) != "" {
		return fallback
	}
	return "tool"
}

func parseACPUsagePayload(raw json.RawMessage) (Usage, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var fields struct {
		InputTokens       *int64 `json:"inputTokens"`
		OutputTokens      *int64 `json:"outputTokens"`
		CachedReadTokens  *int64 `json:"cachedReadTokens"`
		CachedWriteTokens *int64 `json:"cachedWriteTokens"`
		TotalTokens       *int64 `json:"totalTokens"`
		InputSnake        *int64 `json:"input_tokens"`
		OutputSnake       *int64 `json:"output_tokens"`
		CacheReadSnake    *int64 `json:"cache_read_input_tokens"`
		CacheWriteSnake   *int64 `json:"cache_creation_input_tokens"`
		TotalSnake        *int64 `json:"total_tokens"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	inTok := fields.InputTokens
	if inTok == nil {
		inTok = fields.InputSnake
	}
	outTok := fields.OutputTokens
	if outTok == nil {
		outTok = fields.OutputSnake
	}
	cacheRead := fields.CachedReadTokens
	if cacheRead == nil {
		cacheRead = fields.CacheReadSnake
	}
	cacheWrite := fields.CachedWriteTokens
	if cacheWrite == nil {
		cacheWrite = fields.CacheWriteSnake
	}
	totalTok := fields.TotalTokens
	if totalTok == nil {
		totalTok = fields.TotalSnake
	}
	if inTok == nil && outTok == nil && cacheRead == nil && cacheWrite == nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	usage := Usage{Completeness: CompletenessPartial}
	if inTok != nil {
		usage.InputTokens = *inTok
		usage.Completeness = CompletenessComplete
	}
	if outTok != nil {
		usage.OutputTokens = *outTok
	}
	var cacheSum int64
	if cacheRead != nil {
		usage.CacheReadInputTokens = *cacheRead
		cacheSum += *cacheRead
	}
	if cacheWrite != nil {
		usage.CacheWriteInputTokens = *cacheWrite
		cacheSum += *cacheWrite
	}
	// When totalTokens already equals inputTokens + outputTokens (and inputTokens covers cached
	// tokens), inputTokens already includes cache reads/writes; otherwise fold cache into input.
	inputIncludesCache := totalTok != nil && inTok != nil && outTok != nil &&
		*totalTok == *inTok+*outTok && *inTok >= cacheSum
	if !inputIncludesCache {
		usage.InputTokens += cacheSum
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	return usage, true
}

func extractACPPromptResultUsage(result json.RawMessage) (Usage, bool) {
	trimmed := strings.TrimSpace(string(result))
	if trimmed == "" || trimmed == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var payload struct {
		Usage json.RawMessage `json:"usage"`
		Meta  struct {
			Usage json.RawMessage `json:"usage"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	if u, ok := parseACPUsagePayload(payload.Usage); ok {
		return u, true
	}
	if u, ok := parseACPUsagePayload(payload.Meta.Usage); ok {
		return u, true
	}
	return Usage{Completeness: CompletenessMissing}, false
}

// parseOpenHandsMetaUsage extracts accumulated token metrics from OpenHands ACP `_meta["openhands.dev/metrics"]`.
// OpenHands reports prompt_tokens as input_tokens (which already covers cache_read_tokens), so cache reads are recorded
// separately without being added back into InputTokens.
func parseOpenHandsMetaUsage(raw json.RawMessage) (Usage, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var meta struct {
		Metrics *struct {
			InputTokens     *int64 `json:"input_tokens"`
			OutputTokens    *int64 `json:"output_tokens"`
			CacheReadTokens *int64 `json:"cache_read_tokens"`
		} `json:"openhands.dev/metrics"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Metrics == nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	m := meta.Metrics
	if m.InputTokens == nil && m.OutputTokens == nil && m.CacheReadTokens == nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	usage := Usage{Completeness: CompletenessPartial}
	if m.InputTokens != nil {
		usage.InputTokens = *m.InputTokens
		usage.Completeness = CompletenessComplete
	}
	if m.OutputTokens != nil {
		usage.OutputTokens = *m.OutputTokens
	}
	if m.CacheReadTokens != nil {
		usage.CacheReadInputTokens = *m.CacheReadTokens
		if usage.InputTokens < *m.CacheReadTokens {
			usage.InputTokens = *m.CacheReadTokens
		}
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	return usage, true
}

// readKimiSessionWireUsage scans Kimi CLI's wire.jsonl for the given session and sums
// StatusUpdate.payload.token_usage records from the latest TurnBegin to the end of the file.
// Kimi's ACP transport does not emit usage_update notifications over stdout, recording
// per-step token usage in its session wire log instead.
func readKimiSessionWireUsage(sessionID string) (Usage, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	roots := make([]string, 0, 4)
	for _, envKey := range []string{"KIMI_SHARE_DIR", "KIMI_CODE_HOME"} {
		if dir := strings.TrimSpace(os.Getenv(envKey)); dir != "" {
			roots = append(roots, filepath.Join(dir, "sessions"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, ".kimi", "sessions"),
			filepath.Join(home, ".kimi-code", "sessions"),
		)
	}
	for _, root := range roots {
		matches, _ := filepath.Glob(filepath.Join(root, "*", sessionID, "wire.jsonl"))
		matches = append(matches, filepath.Join(root, sessionID, "wire.jsonl"))
		for _, path := range matches {
			if usage, ok := parseKimiWireLogUsage(path); ok {
				return usage, true
			}
		}
	}
	return Usage{Completeness: CompletenessMissing}, false
}

func parseKimiWireLogUsage(path string) (Usage, bool) {
	file, err := os.Open(path)
	if err != nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var inOther, outTok, cacheRead, cacheWrite int64
	var initIn, initCacheRead, lastCtx int64
	hasTurnUsage := false
	hasInit := false
	seenMessages := map[string]bool{}
	for scanner.Scan() {
		var record struct {
			Message struct {
				Type    string `json:"type"`
				Payload struct {
					MessageID  string `json:"message_id"`
					TokenUsage *struct {
						InputOther         int64 `json:"input_other"`
						Output             int64 `json:"output"`
						InputCacheRead     int64 `json:"input_cache_read"`
						InputCacheCreation int64 `json:"input_cache_creation"`
					} `json:"token_usage"`
				} `json:"payload"`
			} `json:"message"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			continue
		}
		switch record.Message.Type {
		case "TurnBegin":
			inOther, outTok, cacheRead, cacheWrite = 0, 0, 0, 0
			initIn, initCacheRead, lastCtx = 0, 0, 0
			hasTurnUsage = false
			hasInit = false
			seenMessages = map[string]bool{}
		case "StatusUpdate":
			tu := record.Message.Payload.TokenUsage
			if tu == nil {
				continue
			}
			if msgID := strings.TrimSpace(record.Message.Payload.MessageID); msgID != "" {
				if seenMessages[msgID] {
					continue
				}
				seenMessages[msgID] = true
			}
			stepIn := tu.InputOther + tu.InputCacheRead + tu.InputCacheCreation
			if stepIn > 0 {
				if !hasInit {
					hasInit = true
					initIn = stepIn
					initCacheRead = tu.InputCacheRead
				}
				lastCtx = stepIn
			}
			inOther += tu.InputOther
			outTok += tu.Output
			cacheRead += tu.InputCacheRead
			cacheWrite += tu.InputCacheCreation
			hasTurnUsage = true
		}
	}
	if !hasTurnUsage {
		return Usage{Completeness: CompletenessMissing}, false
	}
	usage := Usage{
		InputTokens:            inOther + cacheRead + cacheWrite,
		OutputTokens:           outTok,
		CacheReadInputTokens:   cacheRead,
		CacheWriteInputTokens:  cacheWrite,
		ContextTokens:          lastCtx,
		InitialInputTokens:     initIn,
		InitialCacheReadTokens: initCacheRead,
		HasInitialSample:       hasInit,
		Completeness:           CompletenessComplete,
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	return usage, true
}

// acpMcpServers maps platform MCP connections to ACP session/new parameters.
//
// In ACP v1, headers is an array of {name, value} objects (always non-null).
// ZeroClaw and Cline do not wire mcpServers injection over ACP and receive an empty slice.
func acpMcpServers(tool tools.Tool, servers []McpServer) []map[string]any {
	if tool == tools.ZeroClaw || tool == tools.Cline || len(servers) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(servers))
	for _, server := range servers {
		headers := make([]map[string]string, 0, 1)
		if server.Secret != "" {
			headers = append(headers, map[string]string{
				"name":  "Authorization",
				"value": "Bearer " + server.Secret,
			})
		}
		entry := map[string]any{
			"name":    server.Name,
			"type":    "http",
			"url":     server.Endpoint,
			"headers": headers,
		}
		out = append(out, entry)
	}
	return out
}
