package toolchain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// TestACPSessionHandshake covers the ACP handshake order: initialize → session/new → session/prompt,
// carrying the session id and model selection into the frames.
func TestACPSessionHandshake(t *testing.T) {
	var out bytes.Buffer
	run := &Run{Tool: tools.Kimi, state: &runState{}, queue: newEventQueue()}
	adapter := acpAdapter{tool: tools.Kimi, args: []string{"acp"}}
	adapter.prepareSession(Request{Dir: "/work", Model: "kimi-k2"}, "", false, run)
	if err := adapter.writeSessionInitial(run, &out, "看一下这个仓库"); err != nil {
		t.Fatalf("initial: %v", err)
	}

	frames := parseACPOutput(t, out.String())
	if frames[0]["method"] != "initialize" {
		t.Fatalf("first frame must be initialize: %v", frames[0])
	}
	// initialize response → send session/new
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`, run)
	frames = parseACPOutput(t, out.String())
	if frames[1]["method"] != "session/new" {
		t.Fatalf("second frame must be session/new: %v", frames[1])
	}
	params, _ := frames[1]["params"].(map[string]any)
	if params["cwd"] != "/work" {
		t.Fatalf("session/new must carry cwd: %v", params)
	}

	// session/new response → send set_model and prompt
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-1"}}`, run)
	frames = parseACPOutput(t, out.String())
	if frames[2]["method"] != "session/set_model" {
		t.Fatalf("third frame must be session/set_model: %v", frames[2])
	}
	if frames[3]["method"] != "session/prompt" {
		t.Fatalf("fourth frame must be session/prompt: %v", frames[3])
	}
	if run.SessionID() != "s-1" {
		t.Fatalf("session id = %q", run.SessionID())
	}

	// prompt response → completion event
	events := adapter.parse(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`, run)
	if len(events) != 1 || events[0].Kind != EventTurnCompleted {
		t.Fatalf("prompt response must complete the turn: %+v", events)
	}
	// completion is emitted only once
	if again := adapter.parse(`{"jsonrpc":"2.0","id":5,"result":{}}`, run); len(again) != 0 {
		t.Fatalf("duplicate completion: %+v", again)
	}
}

// TestACPResumeUsesSessionLoad covers resume using session/load instead of a new session.
func TestACPResumeUsesSessionLoad(t *testing.T) {
	var out bytes.Buffer
	run := &Run{Tool: tools.Kiro, state: &runState{}, queue: newEventQueue()}
	adapter := acpAdapter{tool: tools.Kiro, args: []string{"acp", "--trust-all-tools"}}
	adapter.prepareSession(Request{Dir: "/work"}, "s-old", true, run)
	if err := adapter.writeSessionInitial(run, &out, "继续"); err != nil {
		t.Fatalf("initial: %v", err)
	}
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	frames := parseACPOutput(t, out.String())
	if frames[1]["method"] != "session/load" {
		t.Fatalf("resume must use session/load: %v", frames[1])
	}
	params, _ := frames[1]["params"].(map[string]any)
	if params["sessionId"] != "s-old" {
		t.Fatalf("session/load must carry the session id: %v", params)
	}
}

// TestACPUpdatesBecomeEvents covers mapping session/update notifications to platform events.
func TestACPUpdatesBecomeEvents(t *testing.T) {
	run := &Run{Tool: tools.Kimi, state: &runState{}, queue: newEventQueue()}
	adapter := acpAdapter{tool: tools.Kimi}
	adapter.prepareSession(Request{Dir: "/work"}, "", false, run)

	events := adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"我在看"}}}}`, run)
	if len(events) != 1 || events[0].Kind != EventAssistantMessage {
		t.Fatalf("message chunk must become an assistant event: %+v", events)
	}
	events = adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t1","title":"bash: ls"}}}`, run)
	if len(events) != 1 || events[0].Kind != EventToolStarted || events[0].ToolCall.ID != "t1" {
		t.Fatalf("tool_call must become a tool event: %+v", events)
	}
	events = adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed"}}}`, run)
	if len(events) != 1 || events[0].Kind != EventToolFinished || events[0].ToolCall.Status != "succeeded" {
		t.Fatalf("tool_call_update must finish the tool: %+v", events)
	}
	events = adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"usage_update","usage":{"inputTokens":10,"outputTokens":5}}}}`, run)
	if len(events) != 1 || events[0].Kind != EventUsage || events[0].Usage.TotalTokens != 15 {
		t.Fatalf("usage update must carry tokens: %+v", events)
	}
	// An error response must fail the whole turn.
	events = adapter.parse(`{"jsonrpc":"2.0","id":9,"error":{"code":-32603,"message":"boom"}}`, run)
	if len(events) != 1 || events[0].Kind != EventError {
		t.Fatalf("error response must surface: %+v", events)
	}
}

// TestACPCommandUsesLaunchArgs covers ACP launch args coming from the tool descriptor table.
func TestACPCommandUsesLaunchArgs(t *testing.T) {
	adapter := acpAdapter{tool: tools.TraeCLI, args: []string{"acp", "serve", "--yolo"}}
	args, err := adapter.command(Request{Prompt: "hi"}, "", false, "traecli")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "acp serve --yolo") {
		t.Fatalf("launch args missing: %v", args)
	}
	if args[0] != "traecli" {
		t.Fatalf("binary = %q", args[0])
	}
}

func TestACPRequestPermissionAndHistoryReplayAndHeaders(t *testing.T) {
	var out bytes.Buffer
	run := &Run{Tool: tools.Kimi, state: newRunState(), queue: newEventQueue()}
	adapter := acpAdapter{tool: tools.Kimi, args: []string{"acp"}}
	servers := []McpServer{{Name: "podgents_docs", Endpoint: "http://127.0.0.1:9000/mcp", Secret: "tok-123"}}
	adapter.prepareSession(Request{Dir: "/work", Mcp: servers, ThinkingLevel: "high"}, "s-prev", true, run)
	if err := adapter.writeSessionInitial(run, &out, "继续"); err != nil {
		t.Fatalf("initial: %v", err)
	}

	// initialize response -> Kimi uses session/resume
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`, run)
	frames := parseACPOutput(t, out.String())
	if frames[1]["method"] != "session/resume" {
		t.Fatalf("kimi resume must use session/resume, got %v", frames[1])
	}
	// Verify ACP v1 headers format: array of {name, value} objects.
	params, _ := frames[1]["params"].(map[string]any)
	mcpServers, _ := params["mcpServers"].([]any)
	if len(mcpServers) != 1 {
		t.Fatalf("expected 1 mcpServer, got %v", mcpServers)
	}
	srv0, _ := mcpServers[0].(map[string]any)
	headers, _ := srv0["headers"].([]any)
	if len(headers) != 1 {
		t.Fatalf("expected 1 header entry in array, got %v", srv0["headers"])
	}
	hdr0, _ := headers[0].(map[string]any)
	if hdr0["name"] != "Authorization" || hdr0["value"] != "Bearer tok-123" {
		t.Fatalf("unexpected ACP header object: %v", hdr0)
	}

	// History replay during session/resume (before session/resume response arrives) must be ignored.
	replayed := adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-prev","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OLD_HISTORY"}}}}`, run)
	if len(replayed) != 0 || run.Result() != "" {
		t.Fatalf("replayed history before session/resume completes must be ignored: events=%+v result=%q", replayed, run.Result())
	}

	// session/resume response with configOptions -> sends session/set_config_option + session/prompt
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-prev","configOptions":[{"id":"thinking","category":"thought_level"}]}}`, run)
	frames = parseACPOutput(t, out.String())
	if frames[2]["method"] != "session/set_config_option" {
		t.Fatalf("expected session/set_config_option, got %v", frames[2])
	}
	if frames[3]["method"] != "session/prompt" {
		t.Fatalf("expected session/prompt, got %v", frames[3])
	}

	// Server-initiated session/request_permission with a string ID must be auto-approved.
	adapter.parse(`{"jsonrpc":"2.0","id":"perm-req-1","method":"session/request_permission","params":{"options":[{"optionId":"reject-1","kind":"reject_once"},{"optionId":"allow-sess","kind":"allow_session"}]}}`, run)
	frames = parseACPOutput(t, out.String())
	permResp := frames[len(frames)-1]
	if permResp["id"] != "perm-req-1" {
		t.Fatalf("permission response id = %v, want perm-req-1", permResp["id"])
	}
	resMap, _ := permResp["result"].(map[string]any)
	outcome, _ := resMap["outcome"].(map[string]any)
	if outcome["outcome"] != "selected" || outcome["optionId"] != "allow-sess" {
		t.Fatalf("unexpected permission outcome: %v", permResp)
	}

	// Streaming message chunks must preserve inter-word whitespace.
	adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-prev","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello "}}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-prev","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"world"}}}}`, run)
	if run.Result() != "Hello world" {
		t.Fatalf("whitespace between chunks must be preserved, got %q", run.Result())
	}
}

func TestACPGrokCommandAndSteerAppend(t *testing.T) {
	grok := acpAdapter{tool: tools.Grok, args: []string{"--no-auto-update", "agent", "--always-approve", "stdio"}}
	args, err := grok.command(Request{ThinkingLevel: "high", ExtraArgs: []string{"--custom-flag"}}, "", false, "grok")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if args[len(args)-1] != "stdio" {
		t.Fatalf("grok stdio subcommand must stay last: %v", args)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--effort high --custom-flag stdio") {
		t.Fatalf("grok effort and extra args must precede stdio: %v", args)
	}

	var out bytes.Buffer
	run := &Run{Tool: tools.Kiro, state: newRunState(), queue: newEventQueue()}
	kiro := acpAdapter{tool: tools.Kiro, args: []string{"acp", "--trust-all-tools"}}
	kiro.prepareSession(Request{Dir: "/work"}, "", false, run)
	_ = kiro.writeSessionInitial(run, &out, "first")
	kiro.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	kiro.parse(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"kiro-s1"}}`, run)
	if err := kiro.writeSessionAppend(run, &out, "steer message"); err != nil {
		t.Fatalf("kiro append: %v", err)
	}
	frames := parseACPOutput(t, out.String())
	last := frames[len(frames)-1]
	if last["method"] != "_session/steer" {
		t.Fatalf("expected _session/steer, got %v", last)
	}
}

// TestACPConfigOptionsModelAndThinking covers ACP v1 servers that configure model and effort via configOptions.
func TestACPConfigOptionsModelAndThinking(t *testing.T) {
	var out bytes.Buffer
	run := &Run{Tool: tools.Kimi, state: newRunState(), queue: newEventQueue()}
	adapter := acpAdapter{tool: tools.Kimi, args: []string{"acp"}}
	adapter.prepareSession(Request{Dir: "/work", Model: "anthropic/claude-sonnet-4", ThinkingLevel: "high"}, "", false, run)
	if err := adapter.writeSessionInitial(run, &out, "check config options"); err != nil {
		t.Fatalf("initial: %v", err)
	}
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-cfg","configOptions":[{"id":"model","category":"model"},{"id":"thinking_effort","category":"thought_level"}]}}`, run)

	frames := parseACPOutput(t, out.String())
	if len(frames) < 5 {
		t.Fatalf("expected 5 frames, got %d: %v", len(frames), frames)
	}
	modelFrame := frames[2]
	if modelFrame["method"] != "session/set_config_option" {
		t.Fatalf("expected session/set_config_option for model, got %v", modelFrame)
	}
	modelParams, _ := modelFrame["params"].(map[string]any)
	if modelParams["configId"] != "model" || modelParams["value"] != "anthropic/claude-sonnet-4" {
		t.Fatalf("unexpected model config params: %v", modelParams)
	}
	thinkFrame := frames[3]
	if thinkFrame["method"] != "session/set_config_option" {
		t.Fatalf("expected session/set_config_option for thinking, got %v", thinkFrame)
	}
	thinkParams, _ := thinkFrame["params"].(map[string]any)
	if thinkParams["configId"] != "thinking_effort" || thinkParams["value"] != "high" {
		t.Fatalf("unexpected thinking config params: %v", thinkParams)
	}
}

// TestACPAntigravityCommandSerializedConfigMCPAndMidTurnAppend covers Antigravity's ACP flow:
// filtered launch args, serialized model+thought_level config updates, HTTP MCP injection,
// mid-turn concurrent session/prompt append with accumulated usage, and tool name extraction.
func TestACPAntigravityCommandSerializedConfigMCPAndMidTurnAppend(t *testing.T) {
	adapter := acpAdapter{tool: tools.Antigravity, args: []string{"acp", "--dangerously-skip-permissions"}}
	if !adapter.appendSupported() {
		t.Fatal("antigravity ACP must report appendSupported=true")
	}
	args, err := adapter.command(Request{
		Dir:       "/tmp/work",
		ExtraArgs: []string{"-tools", "Bash", "--allowedTools", "mcp__x", "--sandbox"},
	}, "", false, "agy")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, forbidden := range []string{"-tools", "Bash", "--allowedTools"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("incompatible flag %q must be stripped: %v", forbidden, args)
		}
	}
	for _, want := range []string{"acp --dangerously-skip-permissions", "--add-dir /tmp/work", "--sandbox"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}

	var out bytes.Buffer
	run := &Run{Tool: tools.Antigravity, state: newRunState(), queue: newEventQueue()}
	servers := []McpServer{{Name: "podgents_api_12345678", Endpoint: "http://127.0.0.1:9001/mcp", Secret: "tok-agy"}}
	adapter.prepareSession(Request{Dir: "/tmp/work", Model: "gemini-4-hydrogen-low", ThinkingLevel: "medium", Mcp: servers}, "conv-1", true, run)
	if err := adapter.writeSessionInitial(run, &out, "initial prompt"); err != nil {
		t.Fatalf("initial: %v", err)
	}

	// initialize -> session/resume with HTTP MCP servers
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`, run)
	frames := parseACPOutput(t, out.String())
	if frames[1]["method"] != "session/resume" {
		t.Fatalf("antigravity resume must use session/resume, got %v", frames[1])
	}
	resumeParams, _ := frames[1]["params"].(map[string]any)
	mcpList, _ := resumeParams["mcpServers"].([]any)
	if len(mcpList) != 1 {
		t.Fatalf("expected 1 mcpServer in session/resume, got %v", mcpList)
	}

	// session/resume response -> only the first config option (model) is sent before waiting
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"conv-1","configOptions":[{"id":"model","category":"model"},{"id":"thought_level","category":"thought_level"}]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 3 || frames[2]["method"] != "session/set_config_option" {
		t.Fatalf("expected serialized first config option only, got %v", frames)
	}
	// Model config response -> sends thought_level next
	adapter.parse(`{"jsonrpc":"2.0","id":3,"result":{"configOptions":[]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 4 || frames[3]["method"] != "session/set_config_option" {
		t.Fatalf("expected serialized second config option, got %v", frames)
	}
	// Thought level response -> sends initial session/prompt (id=5)
	adapter.parse(`{"jsonrpc":"2.0","id":4,"result":{"configOptions":[]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 5 || frames[4]["method"] != "session/prompt" {
		t.Fatalf("expected session/prompt after config options, got %v", frames)
	}

	// Tool call with explicit name and title preserves both name and summary.
	toolEvents := adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"conv-1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","title":"sleep 2","kind":"execute"}}}`, run)
	if len(toolEvents) != 1 || toolEvents[0].ToolCall.Name != "run_command" || toolEvents[0].ToolCall.Summary != "sleep 2" {
		t.Fatalf("unexpected tool_call mapping: %+v", toolEvents)
	}

	// Mid-turn append sends concurrent session/prompt (id=6).
	if err := adapter.writeSessionAppend(run, &out, "steered update"); err != nil {
		t.Fatalf("append: %v", err)
	}
	frames = parseACPOutput(t, out.String())
	if len(frames) != 6 || frames[5]["method"] != "session/prompt" {
		t.Fatalf("expected concurrent session/prompt for append, got %v", frames)
	}

	// First prompt (id=5) settles early when steered: must NOT emit EventTurnCompleted while id=6 is active.
	midEvents := adapter.parse(`{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn","usage":{"inputTokens":100,"outputTokens":20,"cachedReadTokens":50}}}`, run)
	for _, ev := range midEvents {
		if ev.Kind == EventTurnCompleted {
			t.Fatalf("must not complete turn while appended prompt is still active: %+v", midEvents)
		}
	}

	// Final steered prompt (id=6) completes the turn and sums usage across both segments.
	adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"conv-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"DONE"}}}}`, run)
	finalEvents := adapter.parse(`{"jsonrpc":"2.0","id":6,"result":{"stopReason":"end_turn","usage":{"inputTokens":40,"outputTokens":10,"cachedReadTokens":100}}}`, run)
	if len(finalEvents) != 1 || finalEvents[0].Kind != EventTurnCompleted {
		t.Fatalf("final prompt response must complete the turn: %+v", finalEvents)
	}
	if finalEvents[0].Usage == nil || finalEvents[0].Usage.InputTokens != 290 || finalEvents[0].Usage.OutputTokens != 30 || finalEvents[0].Usage.CacheReadInputTokens != 150 {
		t.Fatalf("unexpected summed usage across steered turn: %+v", finalEvents[0].Usage)
	}
}

// TestACPCommandCodeSerializedModeModelEffortResumeAndUsage covers Command Code's ACP flow:
// extra flags placed before `acp`, binary candidate fallback to `cmdc`, session/resume with HTTP MCP,
// serialized session/set_mode(bypass) -> model -> effort -> session/prompt, and non-double-counted usage.
func TestACPCommandCodeSerializedModeModelEffortResumeAndUsage(t *testing.T) {
	reg := NewRegistry(nil)
	reg.SetLookPath(func(name string) (string, error) {
		if name == "cmdc" {
			return "/usr/local/bin/cmdc", nil
		}
		return "", tools.ErrNotInstalled
	})
	bin, err := reg.Binary(tools.CommandCode)
	if err != nil || bin != "/usr/local/bin/cmdc" {
		t.Fatalf("Binary(command-code) = (%q, %v), want (/usr/local/bin/cmdc, nil)", bin, err)
	}

	adapter := acpAdapter{tool: tools.CommandCode, args: []string{"acp"}}
	args, err := adapter.command(Request{ExtraArgs: []string{"--safe-mode", "acp"}}, "", false, bin)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if strings.Join(args, " ") != "/usr/local/bin/cmdc --safe-mode acp" {
		t.Fatalf("command args = %v", args)
	}

	var out bytes.Buffer
	run := &Run{Tool: tools.CommandCode, state: newRunState(), queue: newEventQueue()}
	servers := []McpServer{{Name: "podgents_docs", Endpoint: "http://127.0.0.1:9002/mcp", Secret: "tok-cc"}}
	adapter.prepareSession(Request{Dir: "/tmp/work", Model: "claude-sonnet-5-5", ThinkingLevel: "high", Mcp: servers}, "cc-sess-1", true, run)
	if err := adapter.writeSessionInitial(run, &out, "run tests"); err != nil {
		t.Fatalf("initial: %v", err)
	}

	// initialize -> session/resume with HTTP MCP
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`, run)
	frames := parseACPOutput(t, out.String())
	if frames[1]["method"] != "session/resume" {
		t.Fatalf("command-code resume must use session/resume, got %v", frames[1])
	}
	resumeParams, _ := frames[1]["params"].(map[string]any)
	if mcpList, _ := resumeParams["mcpServers"].([]any); len(mcpList) != 1 {
		t.Fatalf("expected 1 mcpServer in session/resume, got %v", mcpList)
	}

	// session/resume response (initial model lacks effort option) -> first sends session/set_mode("bypass")
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"cc-sess-1","configOptions":[{"id":"model","category":"model"}]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 3 || frames[2]["method"] != "session/set_mode" {
		t.Fatalf("expected serialized session/set_mode first, got %v", frames)
	}
	modeParams, _ := frames[2]["params"].(map[string]any)
	if modeParams["modeId"] != "bypass" {
		t.Fatalf("modeId = %v, want bypass", modeParams["modeId"])
	}

	// set_mode response -> sends model config option next
	adapter.parse(`{"jsonrpc":"2.0","id":3,"result":{}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 4 || frames[3]["method"] != "session/set_config_option" {
		t.Fatalf("expected serialized model config option, got %v", frames)
	}
	modelParams, _ := frames[3]["params"].(map[string]any)
	if modelParams["configId"] != "model" || modelParams["value"] != "claude-sonnet-5-5" {
		t.Fatalf("unexpected model params: %v", modelParams)
	}

	// model response -> sends effort config option next (fallback configId="effort")
	adapter.parse(`{"jsonrpc":"2.0","id":4,"result":{"configOptions":[]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 5 || frames[4]["method"] != "session/set_config_option" {
		t.Fatalf("expected serialized effort config option, got %v", frames)
	}
	effortParams, _ := frames[4]["params"].(map[string]any)
	if effortParams["configId"] != "effort" || effortParams["value"] != "high" {
		t.Fatalf("unexpected effort params: %v", effortParams)
	}

	// effort response -> dispatches session/prompt (id=6)
	adapter.parse(`{"jsonrpc":"2.0","id":5,"result":{"configOptions":[]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 6 || frames[5]["method"] != "session/prompt" {
		t.Fatalf("expected session/prompt after config steps, got %v", frames)
	}

	// Prompt response with totalTokens == inputTokens + outputTokens must not double-count cached tokens.
	adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"cc-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"All tests passed."}}}}`, run)
	doneEvents := adapter.parse(`{"jsonrpc":"2.0","id":6,"result":{"stopReason":"end_turn","usage":{"totalTokens":1200,"inputTokens":1000,"outputTokens":200,"cachedReadTokens":800,"cachedWriteTokens":100}}}`, run)
	if len(doneEvents) != 1 || doneEvents[0].Kind != EventTurnCompleted {
		t.Fatalf("expected turn completed, got %+v", doneEvents)
	}
	u := doneEvents[0].Usage
	if u == nil || u.InputTokens != 1000 || u.OutputTokens != 200 || u.CacheReadInputTokens != 800 || u.CacheWriteInputTokens != 100 || u.TotalTokens != 1200 {
		t.Fatalf("unexpected usage (must not double-count cache): %+v", u)
	}
}

func TestMistralVibeACPAdapter(t *testing.T) {
	adapter := acpAdapter{tool: tools.MistralVibe}
	args, err := adapter.command(Request{}, "", false, "/usr/local/bin/vibe-acp")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if strings.Join(args, " ") != "/usr/local/bin/vibe-acp" {
		t.Fatalf("command args = %v", args)
	}

	var out bytes.Buffer
	run := &Run{Tool: tools.MistralVibe, state: newRunState(), queue: newEventQueue()}
	servers := []McpServer{{Name: "podgents_docs", Endpoint: "http://127.0.0.1:9002/mcp", Secret: "tok-vibe"}}
	adapter.prepareSession(Request{Dir: "/tmp/work", Model: "devstral-2", ThinkingLevel: "high", Mcp: servers}, "vibe-sess-1", true, run)
	if err := adapter.writeSessionInitial(run, &out, "inspect repo"); err != nil {
		t.Fatalf("initial: %v", err)
	}

	// initialize -> session/resume with HTTP MCP
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`, run)
	frames := parseACPOutput(t, out.String())
	if frames[1]["method"] != "session/resume" {
		t.Fatalf("mistral-vibe resume must use session/resume, got %v", frames[1])
	}
	resumeParams, _ := frames[1]["params"].(map[string]any)
	if mcpList, _ := resumeParams["mcpServers"].([]any); len(mcpList) != 1 {
		t.Fatalf("expected 1 mcpServer in session/resume, got %v", mcpList)
	}

	// session/resume response -> first sends session/set_mode("auto-approve")
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"vibe-sess-1","configOptions":[{"id":"model","category":"model"},{"id":"thinking","category":"thought_level"}]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 3 || frames[2]["method"] != "session/set_mode" {
		t.Fatalf("expected serialized session/set_mode first, got %v", frames)
	}
	modeParams, _ := frames[2]["params"].(map[string]any)
	if modeParams["modeId"] != "auto-approve" {
		t.Fatalf("modeId = %v, want auto-approve", modeParams["modeId"])
	}

	// set_mode response -> sends model config option next
	adapter.parse(`{"jsonrpc":"2.0","id":3,"result":{}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 4 || frames[3]["method"] != "session/set_config_option" {
		t.Fatalf("expected serialized model config option, got %v", frames)
	}
	modelParams, _ := frames[3]["params"].(map[string]any)
	if modelParams["configId"] != "model" || modelParams["value"] != "devstral-2" {
		t.Fatalf("unexpected model params: %v", modelParams)
	}

	// model response -> sends thinking config option next
	adapter.parse(`{"jsonrpc":"2.0","id":4,"result":{"configOptions":[]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 5 || frames[4]["method"] != "session/set_config_option" {
		t.Fatalf("expected serialized thinking config option, got %v", frames)
	}
	thinkingParams, _ := frames[4]["params"].(map[string]any)
	if thinkingParams["configId"] != "thinking" || thinkingParams["value"] != "high" {
		t.Fatalf("unexpected thinking params: %v", thinkingParams)
	}

	// thinking response -> dispatches session/prompt (id=6)
	adapter.parse(`{"jsonrpc":"2.0","id":5,"result":{"configOptions":[]}}`, run)
	frames = parseACPOutput(t, out.String())
	if len(frames) != 6 || frames[5]["method"] != "session/prompt" {
		t.Fatalf("expected session/prompt after config steps, got %v", frames)
	}

	adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"vibe-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done."}}}}`, run)
	doneEvents := adapter.parse(`{"jsonrpc":"2.0","id":6,"result":{"stopReason":"end_turn","usage":{"totalTokens":500,"inputTokens":400,"outputTokens":100,"cachedReadTokens":200}}}`, run)
	if len(doneEvents) != 1 || doneEvents[0].Kind != EventTurnCompleted {
		t.Fatalf("expected turn completed, got %+v", doneEvents)
	}
	u := doneEvents[0].Usage
	if u == nil || u.InputTokens != 400 || u.OutputTokens != 100 || u.CacheReadInputTokens != 200 || u.TotalTokens != 500 {
		t.Fatalf("unexpected usage: %+v", u)
	}
}

func parseACPOutput(t *testing.T, raw string) []map[string]any {
	t.Helper()
	frames := make([]map[string]any, 0, 4)
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("bad frame %q: %v", line, err)
		}
		frames = append(frames, frame)
	}
	return frames
}
