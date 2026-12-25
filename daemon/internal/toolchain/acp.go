package toolchain

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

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

var crushACPBlockedArgs = map[string]int{
	"--acp":      0,
	"acp":        0,
	"stdio":      0,
	"--yolo":     0,
	"-y":         0,
	"--sysadmin": 0,
	"--normal":   0,
}

var crushValueLongFlags = map[string]bool{
	"--cwd":      true,
	"--data-dir": true,
	"--host":     true,
	"--channels": true,
	"--prompt":   true,
	"--session":  true,
}

var crushValueShortFlags = map[byte]bool{
	'c': true,
	'D': true,
	'H': true,
	's': true,
}

// filterCrushExtraArgs strips ACP subcommand args and Crush permission flags (including short-flag
// clusters containing -y such as -yy or -dy) so user launch_args cannot escalate --yolo to sysadmin
// mode or conflict with mutually exclusive permission flags, while preserving flag values verbatim
// whether attached (-D/tmp/mydata, -Hhttp://myhost:8080) or passed as the next argument
// (--data-dir acp, -D --).
func filterCrushExtraArgs(extra []string) []string {
	if len(extra) == 0 {
		return extra
	}
	out := make([]string, 0, len(extra))
	afterTerminator := false
	expectValue := false
	for _, arg := range extra {
		if expectValue {
			expectValue = false
			out = append(out, arg)
			continue
		}
		if afterTerminator {
			out = append(out, arg)
			continue
		}
		if arg == "--" {
			afterTerminator = true
			out = append(out, arg)
			continue
		}
		if _, blocked := crushACPBlockedArgs[arg]; blocked {
			continue
		}
		if strings.HasPrefix(arg, "--") {
			if eq := strings.IndexByte(arg, '='); eq > 0 {
				if _, blocked := crushACPBlockedArgs[arg[:eq]]; blocked {
					continue
				}
			} else if crushValueLongFlags[arg] {
				expectValue = true
			}
			out = append(out, arg)
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			var kept strings.Builder
			for i := 1; i < len(arg); i++ {
				ch := arg[i]
				switch ch {
				case 'y':
					// Drop -y from short-flag position; stop if an attached =value follows.
					if i+1 < len(arg) && arg[i+1] == '=' {
						i = len(arg)
					}
				case 'd', 'h', 'v':
					// Known boolean short flags in Crush; keep and continue scanning cluster.
					kept.WriteByte(ch)
				default:
					// Value-taking short flag: if it ends the token, the next argument is its value;
					// otherwise the remainder of this token is its inline value.
					if crushValueShortFlags[ch] && i == len(arg)-1 {
						expectValue = true
					}
					kept.WriteString(arg[i:])
					i = len(arg)
				}
			}
			if kept.Len() == 0 {
				continue
			}
			out = append(out, "-"+kept.String())
			continue
		}
		out = append(out, arg)
	}
	return out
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
	if a.tool == tools.Crush {
		args := append([]string{}, a.args...)
		args = append(args, filterCrushExtraArgs(req.ExtraArgs)...)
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
	queue                []string
	pendingConfigs       []acpConfigCall
	pendingCrushThinking string
	awaitingConfig       bool
	hasModelCatalog      bool
	activePrompts        int
	promptUsageSeen      bool
	sessionID            string
	replayingHistory     bool
	triedAltResume       bool
	finished             bool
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
	Entries       json.RawMessage `json:"entries"`
	Steps         json.RawMessage `json:"steps"`
	Explanation   string          `json:"explanation"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	Args          map[string]any  `json:"args"`
	RawInput      map[string]any  `json:"rawInput"`
	RawOutput     json.RawMessage `json:"rawOutput"`
	Usage         json.RawMessage `json:"usage"`
	Used          *int64          `json:"used"`
	Size          *int64          `json:"size"`
}
