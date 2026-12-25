package toolchain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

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
	if session.thinkingLevel != "" && a.tool != tools.Grok && a.tool != tools.MistralVibe {
		if a.tool == tools.Crush && hasACPModelConfigCall(configCalls) {
			// Crush reports reasoning_effort options only for the active model, so defer
			// validation and dispatch until the model switch response returns the new options.
			session.pendingCrushThinking = session.thinkingLevel
		} else if a.tool == tools.Crush {
			configID, allowed := inspectACPThinkingConfigOption(payload.ConfigOptions)
			if configID == "" || (len(allowed) > 0 && !containsACPChoice(allowed, session.thinkingLevel)) {
				wanted := session.thinkingLevel
				session.mu.Unlock()
				return a.failACP(session, run, fmt.Sprintf("acp unsupported thinking level %q for current crush model", wanted), true, now)
			}
			configCalls = append(configCalls, acpConfigCall{
				method: "session/set_config_option",
				kind:   acpConfigKindThinking,
				params: map[string]any{
					"sessionId": session.sessionID,
					"configId":  configID,
					"value":     session.thinkingLevel,
				},
			})
		} else {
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
	}
	// Antigravity, Command Code, and Mistral Vibe serialize config updates so mode/config changes
	// settle before the first prompt, and any session with a model selection call must finish
	// model setup before sending session/prompt so a rejected model cannot execute the prompt
	// or cause duplicate side effects on retry.
	if (a.tool == tools.Antigravity || a.tool == tools.CommandCode || a.tool == tools.MistralVibe || a.tool == tools.Crush || hasACPModelConfigCall(configCalls)) && len(configCalls) > 0 {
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

// inspectACPThinkingConfigOption extracts the thinking config option ID and allowed choice values.
func inspectACPThinkingConfigOption(options []struct {
	ID           string          `json:"id"`
	Category     string          `json:"category"`
	CurrentValue string          `json:"currentValue"`
	Options      json.RawMessage `json:"options"`
}) (string, []string) {
	for _, opt := range options {
		id := strings.ToLower(strings.TrimSpace(opt.ID))
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		if id != "effort" && id != "thinking" && id != "thought_level" && id != "thinking_effort" && id != "reasoning_effort" &&
			cat != "thought_level" && cat != "effort" && cat != "thinking" {
			continue
		}
		var choices []struct {
			Value   string `json:"value"`
			ID      string `json:"id"`
			Options []struct {
				Value string `json:"value"`
				ID    string `json:"id"`
			} `json:"options"`
		}
		var values []string
		if err := json.Unmarshal(opt.Options, &choices); err == nil {
			for _, choice := range choices {
				if len(choice.Options) > 0 {
					for _, nested := range choice.Options {
						if val := strings.TrimSpace(nested.Value); val != "" {
							values = append(values, val)
						} else if val := strings.TrimSpace(nested.ID); val != "" {
							values = append(values, val)
						}
					}
					continue
				}
				if val := strings.TrimSpace(choice.Value); val != "" {
					values = append(values, val)
				} else if val := strings.TrimSpace(choice.ID); val != "" {
					values = append(values, val)
				}
			}
		}
		return strings.TrimSpace(opt.ID), values
	}
	return "", nil
}

func containsACPChoice(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

// afterConfigStep advances serialized ACP configuration calls and sends queued prompts once done.
func (a acpAdapter) afterConfigStep(session *acpSession, completedKind acpConfigKind, result json.RawMessage, run *Run, now time.Time) []Event {
	if session == nil {
		return nil
	}
	session.mu.Lock()
	if session.finished || !session.awaitingConfig {
		session.mu.Unlock()
		return nil
	}
	if a.tool == tools.Crush && completedKind == acpConfigKindModel && session.pendingCrushThinking != "" {
		wanted := session.pendingCrushThinking
		session.pendingCrushThinking = ""
		var updated acpSessionResult
		_ = json.Unmarshal(result, &updated)
		configID, allowed := inspectACPThinkingConfigOption(updated.ConfigOptions)
		if configID == "" || (len(allowed) > 0 && !containsACPChoice(allowed, wanted)) {
			model := session.model
			session.mu.Unlock()
			return a.failACP(session, run, fmt.Sprintf("acp unsupported thinking level %q for model %q", wanted, model), true, now)
		}
		session.pendingConfigs = append([]acpConfigCall{{
			method: "session/set_config_option",
			kind:   acpConfigKindThinking,
			params: map[string]any{
				"sessionId": session.sessionID,
				"configId":  configID,
				"value":     wanted,
			},
		}}, session.pendingConfigs...)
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
	case tools.QwenPaw, tools.MiniMaxCode, tools.ZeroClaw, tools.MistralVibe:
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
	stopReason := strings.TrimSpace(stopPayload.StopReason)
	switch strings.ToLower(stopReason) {
	case "cancelled", "canceled", "refusal", "error":
		msg := "acp prompt stopped with reason: " + stopReason
		return a.failACP(session, run, msg, false, now)
	case "max_tokens", "max_turn_requests":
		if a.tool == tools.Crush {
			msg := "acp prompt stopped with reason: " + stopReason
			return a.failACP(session, run, msg, false, now)
		}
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
