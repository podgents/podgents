package toolchain

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// ---- Codex (app-server, JSON-RPC over stdio) ----
//
// `codex app-server` speaks bidirectional JSON-RPC:
//   - `thread/start` / `thread/resume` create or resume a session (thread id is the session id);
//     resume asks for thread metadata only (`excludeTurns`), because the run continues the model-side
//     context and never replays the transcript; full-history hydration is deprecated upstream;
//   - `turn/start` starts a turn, `turn/steer` appends user input to a running turn;
//   - `item/started` / `item/completed` report command runs, file changes, MCP calls and messages;
//   - `thread/tokenUsage/updated` reports turn usage, `turn/completed` ends the turn.
//
// `codex exec` is not used: headless exec cannot append to a running turn and can only queue
// resumes; app-server's `turn/steer` is Codex's own append entry point.
//
// The contract follows the schema from `codex app-server generate-json-schema`; field names
// are camelCase. Only fields the product uses are parsed; the rest are ignored, not rejected.

type codexAdapter struct{}

func (codexAdapter) Tool() tools.Tool  { return tools.Codex }
func (codexAdapter) stdinDriven() bool { return true }

func (codexAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := []string{"app-server"}
	// Runtime skill toggle: Codex overrides skills.config via -c, disabling individual SKILL.md paths.
	// The override applies only to this process and leaves the operator's ~/.codex/config.toml untouched.
	if config := codexSkillConfigArg(req.RuntimeSkills); config != "" {
		args = append(args, "-c", config)
	}
	// MCP is independent of the execution channel: still override this process's mcp_servers via -c.
	// Auth passes only the variable name; the child environment supplies the value.
	// default_tools_approval_mode allows only this server's tools.
	for _, server := range req.Mcp {
		args = append(args, "-c", "mcp_servers."+server.Name+".url="+tomlString(server.Endpoint))
		if server.TokenEnv != "" {
			args = append(args, "-c", "mcp_servers."+server.Name+".bearer_token_env_var="+tomlString(server.TokenEnv))
		}
		args = append(args, "-c", "mcp_servers."+server.Name+".default_tools_approval_mode="+tomlString("approve"))
	}
	args = append(args, req.ExtraArgs...)
	return append([]string{binary}, args...), nil
}

// prepareSession puts the request into session state: app-server's directory, model and resume
// target live in JSON-RPC params, not on the command line.
func (codexAdapter) prepareSession(req Request, sessionID string, resume bool, run *Run) {
	run.setProtocolState(&codexSession{
		dir:            req.Dir,
		model:          strings.TrimSpace(req.Model),
		reasoningLevel: strings.TrimSpace(req.ThinkingLevel),
		serviceTier:    strings.TrimSpace(req.ServiceTier),
		threadID:       strings.TrimSpace(sessionID),
		resume:         resume && strings.TrimSpace(sessionID) != "",
	})
}

// codexSession is the JSON-RPC state of a single run.
//
// writeInitial is called right after process start, parse reads stdout in its own goroutine,
// and Append may come from the scheduler goroutine, so the state carries its own lock and
// all frame writes happen under it.
type codexSession struct {
	mu sync.Mutex
	w  io.Writer

	dir   string
	model string
	// reasoningLevel and serviceTier are optional model-catalog values: thinking level and speed tier.
	reasoningLevel string
	serviceTier    string
	resume         bool
	threadID       string
	turnID         string

	nextID      int64
	initID      int64
	threadReqID int64
	turnReqID   int64

	prompt string
	// pending holds appended input that arrived after the session was created but before the
	// turn started; it is steered once the turn is ready.
	pending  []string
	turnDone bool
	closed   bool
}

func (s *codexSession) send(method string, params map[string]any) (int64, error) {
	s.nextID++
	id := s.nextID
	frame := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		frame["params"] = params
	}
	if s.w == nil {
		return 0, fmt.Errorf("codex app-server stdin is not ready")
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(s.w, "%s\n", data); err != nil {
		return 0, err
	}
	return id, nil
}

// respond answers server-initiated requests (approval, user input, dynamic tool calls).
//
// The product exposes no interactive approval: always reply with a refusal so the tool takes
// its own failure path instead of stalling the whole turn.
func (s *codexSession) respond(id json.RawMessage) {
	if s.w == nil || len(id) == 0 {
		return
	}
	frame := map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"error":   map[string]any{"code": -32601, "message": "podgents does not support interactive approval"},
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(s.w, "%s\n", data)
}

func (codexAdapter) writeInitial(io.Writer, string) error {
	// The actual write happens in writeSessionInitial using the state set up by prepareSession.
	return ErrAppendUnsupported
}

func (codexAdapter) writeAppend(io.Writer, string) error { return ErrAppendUnsupported }

// writeSessionInitial is codex's init entry point: handshake first, then responses drive thread/turn.
func (codexAdapter) writeSessionInitial(run *Run, w io.Writer, prompt string) error {
	session, ok := run.protocolState().(*codexSession)
	if !ok {
		return fmt.Errorf("codex session state is missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.w = w
	session.prompt = prompt
	id, err := session.send("initialize", map[string]any{
		"clientInfo": map[string]any{"name": "podgents-daemon", "version": "0.1.0"},
	})
	if err != nil {
		return err
	}
	session.initID = id
	return nil
}

// writeSessionAppend appends via turn/steer, Codex's own entry point for a running turn.
func (codexAdapter) writeSessionAppend(run *Run, w io.Writer, text string) error {
	session, ok := run.protocolState().(*codexSession)
	if !ok {
		return fmt.Errorf("codex session state is missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.w = w
	if session.closed || session.turnDone {
		return ErrInputClosed
	}
	if session.threadID == "" || session.turnID == "" {
		// Handshake/session/turn setup is not done yet: queue the input and steer once the turn is ready.
		session.pending = append(session.pending, text)
		return nil
	}
	return session.steer(text)
}

// steer appends input to a running turn.
func (s *codexSession) steer(text string) error {
	_, err := s.send("turn/steer", map[string]any{
		"threadId":       s.threadID,
		"expectedTurnId": s.turnID,
		"input":          []map[string]any{{"type": "text", "text": text}},
	})
	return err
}

// flushPending sends queued appended input once the turn is ready.
func (s *codexSession) flushPending() error {
	pending := s.pending
	s.pending = nil
	for _, text := range pending {
		if err := s.steer(text); err != nil {
			return err
		}
	}
	return nil
}

func (s *codexSession) startTurn(prompt string) (int64, error) {
	params := map[string]any{
		"threadId": s.threadID,
		"input":    []map[string]any{{"type": "text", "text": prompt}},
	}
	if s.model != "" {
		params["model"] = s.model
	}
	// Effort and service tier are sent only when the model catalog confirms support; values come from the catalog.
	if s.reasoningLevel != "" {
		params["effort"] = s.reasoningLevel
	}
	if s.serviceTier != "" {
		params["serviceTier"] = s.serviceTier
	}
	id, err := s.send("turn/start", params)
	if err != nil {
		return 0, err
	}
	s.turnReqID = id
	return id, nil
}

// codexFrame is the JSON-RPC envelope: fields shared by requests, responses and notifications.
type codexFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// codexThreadResult is the response body of thread/start and thread/resume.
type codexThreadResult struct {
	Thread struct {
		ID string `json:"id"`
	} `json:"thread"`
}

// codexTurnResult is the response body of turn/start and turn/steer.
type codexTurnResult struct {
	Turn struct {
		ID string `json:"id"`
	} `json:"turn"`
	TurnID string `json:"turnId"`
}

// codexThreadItem is an entry in item/started and item/completed (only fields the product uses).
type codexThreadItem struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Text    string `json:"text"`
	Command string `json:"command"`
	// AggregatedOutput is the command's combined output; present only in completion events.
	AggregatedOutput string          `json:"aggregatedOutput"`
	ExitCode         *int            `json:"exitCode"`
	Status           string          `json:"status"`
	Server           string          `json:"server"`
	Tool             string          `json:"tool"`
	Arguments        json.RawMessage `json:"arguments"`
	Result           json.RawMessage `json:"result"`
	Error            *struct {
		Message string `json:"message"`
	} `json:"error"`
	DurationMS *int64          `json:"durationMs"`
	Changes    json.RawMessage `json:"changes"`
	Query      string          `json:"query"`
}

type codexNotification struct {
	ThreadID string          `json:"threadId"`
	TurnID   string          `json:"turnId"`
	Item     codexThreadItem `json:"item"`
	Turn     struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"turn"`
	Thread struct {
		ID string `json:"id"`
	} `json:"thread"`
	TokenUsage  json.RawMessage `json:"tokenUsage"`
	Explanation string          `json:"explanation"`
	Plan        json.RawMessage `json:"plan"`
	Error       *struct {
		Message string `json:"message"`
	} `json:"error"`
	WillRetry bool `json:"willRetry"`
}

func (codexAdapter) parse(line string, run *Run) []Event {
	var frame codexFrame
	if err := json.Unmarshal([]byte(line), &frame); err != nil {
		return nil
	}
	switch {
	case frame.Method == "" && len(frame.ID) > 0:
		return codexHandleResponse(frame, run)
	case frame.Method != "" && len(frame.ID) > 0:
		// Server-initiated request (approval, follow-up, dynamic tool call): the product has no
		// interactive entry point, so reply method-not-supported and let the tool fail instead
		// of stalling the turn.
		if session, ok := run.protocolState().(*codexSession); ok {
			session.mu.Lock()
			session.respond(frame.ID)
			session.mu.Unlock()
		}
		return []Event{{At: time.Now().UTC(), Kind: EventProgress, RawType: "server_request." + frame.Method}}
	default:
		return codexHandleNotification(frame, run)
	}
}

// codexHandleResponse handles JSON-RPC responses: handshake → create session → start turn, each driven by the previous response.
func codexHandleResponse(frame codexFrame, run *Run) []Event {
	session, ok := run.protocolState().(*codexSession)
	if !ok {
		return nil
	}
	events, closeInput := codexHandleResponseLocked(frame, run, session)
	if closeInput {
		_ = run.CloseInput()
	}
	return events
}

func codexHandleResponseLocked(frame codexFrame, run *Run, session *codexSession) ([]Event, bool) {
	session.mu.Lock()
	defer session.mu.Unlock()
	// Response and request ids are both numbers, so comparing the raw JSON text is enough.
	var id int64
	_ = json.Unmarshal(frame.ID, &id)
	now := time.Now().UTC()

	if frame.Error != nil {
		switch id {
		case session.initID:
			session.closed = true
			run.markFailed("codex app-server initialize failed: " + frame.Error.Message)
			return []Event{{At: now, Kind: EventError, RawType: "initialize", Error: truncate(frame.Error.Message, 400)}}, true
		case session.threadReqID:
			if session.resume {
				// Resume failure (session cleaned up or machine changed) falls back to a new session, matching Codex's own fallback.
				session.resume = false
				session.threadID = ""
				run.clearSession()
				requestID, err := session.send("thread/start", session.threadParams())
				if err != nil {
					session.closed = true
					run.markFailed("codex app-server thread/start failed: " + err.Error())
					return []Event{{At: now, Kind: EventError, RawType: "thread/start", Error: truncate(err.Error(), 400)}}, true
				}
				session.threadReqID = requestID
				return []Event{{At: now, Kind: EventProgress, RawType: "thread.resume_fallback"}}, false
			}
			session.closed = true
			run.markFailed("codex app-server thread/start failed: " + frame.Error.Message)
			return []Event{{At: now, Kind: EventError, RawType: "thread/start", Error: truncate(frame.Error.Message, 400)}}, true
		case session.turnReqID:
			session.closed = true
			run.markFailed("codex app-server turn/start failed: " + frame.Error.Message)
			return []Event{{At: now, Kind: EventError, RawType: "turn/start", Error: truncate(frame.Error.Message, 400)}}, true
		}
		return nil, false
	}

	switch id {
	case session.initID:
		method := "thread/start"
		params := session.threadParams()
		if session.resume {
			method = "thread/resume"
			// The adapter keeps only the thread id from the response and starts a new turn on it, so the
			// replayed turns are dead weight: ask for metadata and live-resume state only. Upstream
			// deprecates full-history hydration for paginated threads; the 0.164.0 floor accepts the
			// field and ignores it as unknown.
			params = map[string]any{"threadId": session.threadID, "excludeTurns": true}
			for key, value := range session.threadParams() {
				params[key] = value
			}
		}
		requestID, err := session.send(method, params)
		if err != nil {
			session.closed = true
			run.markFailed("codex app-server " + method + " failed: " + err.Error())
			return []Event{{At: now, Kind: EventError, RawType: method, Error: truncate(err.Error(), 400)}}, true
		}
		session.threadReqID = requestID
		return nil, false
	case session.threadReqID:
		var result codexThreadResult
		if err := json.Unmarshal(frame.Result, &result); err != nil || result.Thread.ID == "" {
			session.closed = true
			run.markFailed("codex app-server thread response is unreadable")
			return []Event{{At: now, Kind: EventError, RawType: "thread", Error: "thread id missing"}}, true
		}
		session.threadID = result.Thread.ID
		run.setSession(result.Thread.ID)
		prompt := session.prompt
		if strings.TrimSpace(prompt) == "" {
			session.closed = true
			run.markFailed("codex app-server turn start requires a prompt")
			return []Event{{At: now, Kind: EventError, RawType: "turn/start", Error: "empty prompt"}}, true
		}
		if _, err := session.startTurn(prompt); err != nil {
			session.closed = true
			run.markFailed("codex app-server turn/start failed: " + err.Error())
			return []Event{{At: now, Kind: EventError, RawType: "turn/start", Error: truncate(err.Error(), 400)}}, true
		}
		return nil, false
	case session.turnReqID:
		var result codexTurnResult
		if err := json.Unmarshal(frame.Result, &result); err == nil {
			if id := firstNonEmpty(result.Turn.ID, result.TurnID); id != "" {
				session.turnID = id
				if err := session.flushPending(); err != nil {
					session.closed = true
					run.markFailed("codex app-server turn/steer failed: " + err.Error())
					return []Event{{At: now, Kind: EventError, RawType: "turn/steer", Error: truncate(err.Error(), 400)}}, true
				}
			}
		}
		return nil, false
	}
	return nil, false
}

func (s *codexSession) threadParams() map[string]any {
	params := map[string]any{
		"cwd": s.dir,
		// Non-interactive execution runs without Codex's OS sandbox so shell tools can reach
		// network APIs (PodGents CLI, GitHub/Git remotes), host signing agents (GPG/SSH), and shared caches.
		"approvalPolicy": "never",
		"sandbox":        "danger-full-access",
	}
	if s.model != "" {
		params["model"] = s.model
	}
	if s.serviceTier != "" {
		params["serviceTier"] = s.serviceTier
	}
	return params
}

// codexHandleNotification maps app-server notifications to product events.
func codexHandleNotification(frame codexFrame, run *Run) []Event {
	var note codexNotification
	if err := json.Unmarshal(frame.Params, &note); err != nil {
		return nil
	}
	session, _ := run.protocolState().(*codexSession)
	now := time.Now().UTC()

	switch frame.Method {
	case "thread/started":
		if note.Thread.ID != "" {
			run.setSession(note.Thread.ID)
		}
		return nil
	case "turn/started":
		if session != nil {
			session.mu.Lock()
			if note.Turn.ID != "" {
				session.turnID = note.Turn.ID
				_ = session.flushPending()
			}
			session.mu.Unlock()
		}
		return nil
	case "item/started":
		return codexItemEvents(note.Item, run, true)
	case "item/completed":
		return codexItemEvents(note.Item, run, false)
	case "turn/plan/updated":
		plan, ok := extractPlanFromRaw(note.Plan, note.Explanation)
		if !ok || !run.recordPlan(plan) {
			return nil
		}
		return []Event{{At: now, Kind: EventPlanUpdated, RawType: "turn/plan/updated", Plan: plan}}
	case "thread/tokenUsage/updated":
		usage, ok := normalizeCodexAppServerUsage(note.TokenUsage)
		if !ok {
			return nil
		}
		run.observeStepUsage(usage)
		run.setUsage(usage)
		return nil
	case "turn/completed":
		usage := run.Usage()
		if session != nil {
			session.mu.Lock()
			session.turnDone = true
			session.closed = true
			session.turnID = ""
			session.mu.Unlock()
		}
		if note.Turn.Status == "failed" {
			message := "codex turn failed"
			if note.Turn.Error != nil && note.Turn.Error.Message != "" {
				message = note.Turn.Error.Message
			}
			run.markFailed(message)
			// A failed turn is not "completed": report only the error, not turn completion.
			_ = run.CloseInput()
			return []Event{{At: now, Kind: EventError, RawType: "turn.completed", Error: truncate(message, 400)}}
		}
		if !run.markTurnCompleted() {
			return nil
		}
		// Close stdin after the turn ends: app-server exits on EOF and the run winds down.
		_ = run.CloseInput()
		return []Event{{At: now, Kind: EventTurnCompleted, RawType: "turn/completed", Usage: usagePointer(usage)}}
	case "error":
		if note.WillRetry {
			message := ""
			if note.Error != nil {
				message = note.Error.Message
			}
			return []Event{{At: now, Kind: EventProgress, RawType: "error.retry", Error: truncate(message, 400)}}
		}
		message := "codex app-server error"
		if note.Error != nil && note.Error.Message != "" {
			message = note.Error.Message
		}
		run.markFailed(message)
		return []Event{{At: now, Kind: EventError, RawType: "error", Error: truncate(message, 400)}}
	case "item/agentMessage/delta", "item/commandExecution/outputDelta":
		return nil
	default:
		return nil
	}
}

// codexItemEvents maps entries to tool-call, message and progress events.
func codexItemEvents(item codexThreadItem, run *Run, started bool) []Event {
	now := time.Now().UTC()
	switch item.Type {
	case "agentMessage":
		if started || item.Text == "" {
			return nil
		}
		run.setResult(item.Text)
		return []Event{{At: now, Kind: EventAssistantMessage, RawType: "item.agentMessage", Text: item.Text}}
	case "commandExecution":
		if started {
			return []Event{{
				At: now, Kind: EventToolStarted, RawType: "item.commandExecution",
				ToolCall: &ToolCall{
					ID: item.ID, Name: "command_execution", Status: "started",
					ArgsDigest: digestValues(item.Command), Summary: truncate(item.Command, 200),
				},
			}}
		}
		status := "succeeded"
		if (item.ExitCode != nil && *item.ExitCode != 0) || item.Status == "failed" || item.Status == "declined" {
			status = "failed"
		}
		call := &ToolCall{
			ID: item.ID, Name: "command_execution", Status: status,
			ArgsDigest: digestValues(item.Command), Summary: truncate(item.Command, 200),
			ResultDigest: digestText(item.AggregatedOutput),
			Result:       truncate(item.AggregatedOutput, resultLogLimit),
		}
		if item.DurationMS != nil {
			call.DurationMS = *item.DurationMS
		}
		return []Event{{At: now, Kind: EventToolFinished, RawType: "item.commandExecution", ToolCall: call}}
	case "fileChange":
		if started {
			return []Event{{
				At: now, Kind: EventToolStarted, RawType: "item.fileChange",
				ToolCall: &ToolCall{ID: item.ID, Name: "file_change", Status: "started", ArgsDigest: digestValues(anyValue(item.Changes))},
			}}
		}
		status := "succeeded"
		if item.Status == "failed" || item.Status == "declined" {
			status = "failed"
		}
		return []Event{{
			At: now, Kind: EventToolFinished, RawType: "item.fileChange",
			ToolCall: &ToolCall{ID: item.ID, Name: "file_change", Status: status, ArgsDigest: digestValues(anyValue(item.Changes))},
		}}
	case "mcpToolCall":
		name := codexMcpToolName(item.Server, item.Tool)
		if started {
			return []Event{{
				At: now, Kind: EventToolStarted, RawType: "item.mcpToolCall",
				ToolCall: &ToolCall{ID: item.ID, Name: name, Status: "started", ArgsDigest: digestValues(anyValue(item.Arguments))},
			}}
		}
		status := "succeeded"
		if item.Status == "failed" || item.Error != nil {
			status = "failed"
		}
		finished := Event{
			At: now, Kind: EventToolFinished, RawType: "item.mcpToolCall",
			ToolCall: &ToolCall{
				ID: item.ID, Name: name, Status: status,
				ArgsDigest: digestValues(anyValue(item.Arguments)), ResultDigest: digestValues(anyValue(item.Result)),
			},
		}
		if item.Error != nil {
			finished.Error = truncate(item.Error.Message, 400)
		}
		return []Event{finished}
	case "webSearch":
		if started {
			return []Event{{
				At: now, Kind: EventToolStarted, RawType: "item.webSearch",
				ToolCall: &ToolCall{ID: item.ID, Name: "web_search", Status: "started", Summary: truncate(item.Query, 200)},
			}}
		}
		return []Event{{
			At: now, Kind: EventToolFinished, RawType: "item.webSearch",
			ToolCall: &ToolCall{ID: item.ID, Name: "web_search", Status: "succeeded", Summary: truncate(item.Query, 200)},
		}}
	case "reasoning":
		if started {
			return nil
		}
		return []Event{{At: now, Kind: EventProgress, RawType: "item.reasoning"}}
	default:
		return nil
	}
}

// normalizeCodexAppServerUsage normalizes turn usage from thread/tokenUsage/updated.
//
// last is the turn delta, total is the whole-session cumulative; run-level usage takes last,
// and the caller accumulates across resumed turns.
func normalizeCodexAppServerUsage(raw json.RawMessage) (Usage, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var payload struct {
		Last struct {
			InputTokens           *int64 `json:"inputTokens"`
			OutputTokens          *int64 `json:"outputTokens"`
			CachedInputTokens     *int64 `json:"cachedInputTokens"`
			CacheWriteInputTokens *int64 `json:"cacheWriteInputTokens"`
			TotalTokens           *int64 `json:"totalTokens"`
		} `json:"last"`
		ModelContextWindow *int64 `json:"modelContextWindow"`
	}
	var rawMap map[string]any
	_ = json.Unmarshal(raw, &rawMap)
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Usage{Completeness: CompletenessMissing, Raw: rawMap}, false
	}
	usage := Usage{Raw: rawMap, Completeness: CompletenessPartial}
	if payload.Last.InputTokens != nil {
		// inputTokens already includes cached input; do not add it again.
		usage.InputTokens = *payload.Last.InputTokens
		usage.Completeness = CompletenessComplete
	}
	if payload.Last.OutputTokens != nil {
		usage.OutputTokens = *payload.Last.OutputTokens
	}
	if payload.Last.CachedInputTokens != nil {
		usage.CacheReadInputTokens = *payload.Last.CachedInputTokens
	}
	if payload.Last.CacheWriteInputTokens != nil {
		usage.CacheWriteInputTokens = *payload.Last.CacheWriteInputTokens
	}
	if payload.ModelContextWindow != nil && *payload.ModelContextWindow > 0 {
		usage.ContextWindow = *payload.ModelContextWindow
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	if usage.TotalTokens == 0 && payload.Last.TotalTokens != nil {
		usage.TotalTokens = *payload.Last.TotalTokens
	}
	return usage, true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
