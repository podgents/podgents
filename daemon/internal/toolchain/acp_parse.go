package toolchain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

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
		if a.tool == tools.Crush && method == "session/set_config_option" && inflight.kind == acpConfigKindThinking {
			return a.failACP(session, run, fmt.Sprintf("acp thinking level selection failed (%s): %s", method, errMsg), true, now)
		}
		// Non-fatal configuration methods: if an ACP runtime rejects set_mode, non-model config options,
		// or Kiro's effort command, keep the session alive and continue with the prompt.
		if method == "session/set_mode" || method == "session/set_config_option" || method == "_kiro.dev/commands/execute" {
			return a.afterConfigStep(session, inflight.kind, nil, run, now)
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
		return a.afterConfigStep(session, inflight.kind, frame.Result, run, now)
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
	case tools.Kimi, tools.Hermes, tools.Reasonix, tools.ZeroClaw, tools.Qoder, tools.QoderCN, tools.Antigravity, tools.CommandCode, tools.MistralVibe, tools.Crush:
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
