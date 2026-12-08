package toolchain

import (
	"strings"
	"testing"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// TestOpencodeFamilyEvents covers mapping opencode-family NDJSON events to platform events.
func TestOpencodeFamilyEvents(t *testing.T) {
	run := &Run{Tool: tools.OpenCode, state: &runState{}, queue: newEventQueue()}
	adapter := opencodeAdapter{tool: tools.OpenCode, args: []string{"run", "--format", "json"}}

	events := adapter.parse(`{"type":"text","sessionID":"s1","part":{"type":"text","text":"先看代码"}}`, run)
	if len(events) != 1 || events[0].Kind != EventAssistantMessage {
		t.Fatalf("text must become an assistant event: %+v", events)
	}
	if run.SessionID() != "s1" {
		t.Fatalf("session id must be captured: %q", run.SessionID())
	}
	events = adapter.parse(`{"type":"tool_use","part":{"type":"tool_use","tool":"bash","callID":"c1","state":{"status":"completed","input":{"cmd":"ls"}}}}`, run)
	if len(events) != 2 || events[0].Kind != EventToolStarted || events[1].Kind != EventToolFinished || events[1].ToolCall.Status != "succeeded" {
		t.Fatalf("completed tool_use without prior start must emit started+finished: %+v", events)
	}
	events = adapter.parse(`{"type":"step_finish","part":{"type":"step_finish","tokens":{"input":10,"output":4,"cache":{"read":6}}}}`, run)
	if len(events) != 1 || events[0].Kind != EventUsage {
		t.Fatalf("step_finish must carry usage: %+v", events)
	}
	if got := events[0].Usage.InputTokens; got != 16 {
		t.Fatalf("input tokens must include cache reads: %d", got)
	}
	events = adapter.parse(`{"type":"error","error":{"name":"boom","data":{"message":"provider failed"}}}`, run)
	if len(events) != 1 || events[0].Kind != EventError {
		t.Fatalf("error event must surface: %+v", events)
	}
	// OpenCode v2 emits part.id instead of part.callID and error.message instead of error.data.message.
	events = adapter.parse(`{"type":"tool_use","part":{"type":"tool_use","tool":"read","id":"p-v2","state":{"status":"completed","input":{"path":"go.mod"}}}}`, run)
	if len(events) != 2 || events[0].ToolCall.ID != "p-v2" || events[1].ToolCall.ID != "p-v2" {
		t.Fatalf("v2 tool_use part.id must map to tool_call_id: %+v", events)
	}
	events = adapter.parse(`{"type":"error","error":{"type":"APIError","message":"rate limited"}}`, run)
	if len(events) != 1 || events[0].Kind != EventError || events[0].Error != "rate limited" {
		t.Fatalf("v2 error.message must surface: %+v", events)
	}
}

// TestOpencodeFamilyCommand covers launch and resume arguments.
func TestOpencodeFamilyCommand(t *testing.T) {
	adapter := opencodeAdapter{tool: tools.CodeArts, args: []string{"run", "--format", "json", "--auto"}}
	args, err := adapter.command(Request{Prompt: "修一下", Model: "m1"}, "s-old", true, "codearts")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"run --format json --auto", "--session s-old", "--model m1", "修一下"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}
	if args[0] != "codearts" {
		t.Fatalf("binary = %q", args[0])
	}
}

// TestAntigravityCommandAndParse covers agy 1.5.12 print arguments and native stream-json events.
func TestAntigravityCommandAndParse(t *testing.T) {
	args, err := antigravityAdapter{}.command(Request{Prompt: "跑测试", Model: "gemini-3.8-flash-low", ThinkingLevel: "high"}, "conv-1", true, "agy")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-p 跑测试", "--output-format stream-json", "--model gemini-3.8-flash-low", "--effort high", "--conversation conv-1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}
	run := &Run{Tool: tools.Antigravity, state: &runState{}, queue: newEventQueue()}
	adapter := antigravityAdapter{}

	// Native agy 1.5.12 init + tool start/finish + streaming text delta + result.
	if events := adapter.parse(`{"event":"init","conversation_id":"conv-real","init":{"model":"gemini-3.8-flash-low"}}`, run); len(events) != 0 {
		t.Fatalf("init should only record conversation id: %+v", events)
	}
	if run.SessionID() != "conv-real" {
		t.Fatalf("session id = %q, want conv-real", run.SessionID())
	}

	events := adapter.parse(`{"event":"step_update","step_update":{"conversation_id":"conv-real","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"VERSION"}}}}`, run)
	if len(events) != 1 || events[0].Kind != EventToolStarted || events[0].ToolCall.Name != "read_file" {
		t.Fatalf("tool ACTIVE must emit EventToolStarted: %+v", events)
	}

	events = adapter.parse(`{"event":"step_update","step_update":{"conversation_id":"conv-real","step_index":2,"state":"DONE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","output":"1 lines, 6 bytes"}}}`, run)
	if len(events) != 1 || events[0].Kind != EventToolFinished || events[0].ToolCall.Status != "succeeded" {
		t.Fatalf("tool DONE must emit EventToolFinished: %+v", events)
	}

	events = adapter.parse(`{"event":"step_update","step_update":{"conversation_id":"conv-real","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"0.1.1"}}`, run)
	if len(events) != 1 || events[0].Kind != EventAssistantMessage || events[0].Text != "0.1.1" {
		t.Fatalf("text_delta must emit EventAssistantMessage: %+v", events)
	}

	events = adapter.parse(`{"event":"result","result":{"conversation_id":"conv-real","status":"SUCCESS","response":"0.1.1\n","usage":{"input_tokens":100,"output_tokens":10,"cache_read_tokens":50,"total_tokens":110}}}`, run)
	if len(events) != 1 || events[0].Kind != EventTurnCompleted {
		t.Fatalf("result SUCCESS must complete the turn: %+v", events)
	}
	if events[0].Usage == nil || events[0].Usage.InputTokens != 150 || events[0].Usage.CacheReadInputTokens != 50 || events[0].Usage.OutputTokens != 10 {
		t.Fatalf("usage must include cache_read_tokens in InputTokens: %+v", events[0].Usage)
	}
	if run.Result() != "0.1.1\n" {
		t.Fatalf("result = %q", run.Result())
	}

	// Compatibility fallback for Claude-shaped stream-json lines.
	compatRun := &Run{Tool: tools.Antigravity, state: &runState{}, queue: newEventQueue()}
	events = adapter.parse(`{"type":"result","subtype":"success","result":"完成","usage":{"input_tokens":3,"output_tokens":2}}`, compatRun)
	if len(events) != 1 || events[0].Kind != EventTurnCompleted {
		t.Fatalf("claude-shaped fallback must still work: %+v", events)
	}
}

// TestOpenClawCommandAndParse covers the openclaw agent call and JSON result parsing.
func TestOpenClawCommandAndParse(t *testing.T) {
	args, err := openclawAdapter{}.command(Request{Prompt: "总结", Model: "agent-1"}, "sid-1", false, "openclaw")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"agent --local --json --session-id sid-1", "--agent agent-1", "--message 总结"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}
	run := &Run{Tool: tools.OpenClaw, state: &runState{}, queue: newEventQueue()}
	events := openclawAdapter{}.parse(`{"sessionId":"s9","text":"做好了","usage":{"inputTokens":5,"outputTokens":3}}`, run)
	if len(events) != 2 {
		t.Fatalf("result must yield text+usage: %+v", events)
	}
	if run.SessionID() != "s9" || run.Result() != "做好了" {
		t.Fatalf("session/result not captured: %q %q", run.SessionID(), run.Result())
	}
}

func TestAntigravityFiltersBlockedArgsAndDeduplicatesStepUsageAndToolErrors(t *testing.T) {
	// Cross-tool flags like -tools / --allowedTools that previously crashed agy with exit code 2 must be filtered.
	args, err := antigravityAdapter{}.command(Request{
		Prompt:    "check",
		Dir:       "/tmp/work",
		Model:     "gemini-3.8-flash-low",
		ExtraArgs: []string{"-tools", "Bash,Read", "--allowedTools", "mcp__x", "--permission-mode", "bypassPermissions", "--verbose"},
	}, "", false, "agy")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, forbidden := range []string{"-tools", "Bash,Read", "--allowedTools", "--permission-mode"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("antigravity must filter incompatible flag %q, got %v", forbidden, args)
		}
	}
	if !strings.Contains(joined, "--add-dir /tmp/work") || !strings.Contains(joined, "--print-timeout") || !strings.Contains(joined, "--verbose") {
		t.Fatalf("expected --add-dir, --print-timeout, and valid extra flag --verbose in %v", args)
	}

	run := &Run{Tool: tools.Antigravity, state: newRunState(), queue: newEventQueue()}
	adapter := antigravityAdapter{}

	// Duplicate ACTIVE snapshots for the same step_index must emit EventToolStarted only once,
	// and CommandLine must normalize to command for Summary.
	ev1 := adapter.parse(`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":5,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"sleep 2"}}}}`, run)
	ev2 := adapter.parse(`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":5,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"sleep 2"}}}}`, run)
	if len(ev1) != 1 || ev1[0].Kind != EventToolStarted || ev1[0].ToolCall.Summary != "sleep 2" {
		t.Fatalf("first ACTIVE must emit EventToolStarted with normalized CommandLine summary: %+v", ev1)
	}
	if len(ev2) != 0 {
		t.Fatalf("duplicate ACTIVE for same step_index must not re-emit EventToolStarted: %+v", ev2)
	}

	// Object-shaped tool_info.error (real agy wire format) must unmarshal and mark the tool call failed.
	ev3 := adapter.parse(`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":5,"state":"ERROR","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","output":{"exit_code":1},"error":{"type":"EXEC_ERR","message":"command failed"}}}}`, run)
	if len(ev3) != 1 || ev3[0].Kind != EventToolFinished || ev3[0].ToolCall.Status != "failed" || ev3[0].ToolCall.Result != "command failed" {
		t.Fatalf("object tool_info.error must be parsed into failed EventToolFinished: %+v", ev3)
	}

	// Resumed conversation usage: step_update DONE reports current turn step usage (input=2000, cache_read=255, output=8),
	// while result.usage reports cumulative conversation usage across all turns (input=13233, output=36).
	// The turn must report only the current turn's step usage (2255 input, 8 output), never the cumulative total.
	adapter.parse(`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":6,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":2000,"output_tokens":8,"cache_read_tokens":255,"total_tokens":2263}}}`, run)
	doneEv := adapter.parse(`{"event":"result","result":{"conversation_id":"c1","status":"DONE","response":"PODGENTS_OK","usage":{"input_tokens":12978,"output_tokens":36,"cache_read_tokens":255,"total_tokens":13269}}}`, run)
	if len(doneEv) != 1 || doneEv[0].Kind != EventTurnCompleted || doneEv[0].Usage == nil {
		t.Fatalf("expected EventTurnCompleted with usage: %+v", doneEv)
	}
	if doneEv[0].Usage.InputTokens != 2255 || doneEv[0].Usage.OutputTokens != 8 {
		t.Fatalf("resumed turn usage must come from step_update (2255/8), not cumulative result.usage: %+v", doneEv[0].Usage)
	}
}

func TestOpenClawMultilinePrettyJSONAndQwenCopilotDSHAdapters(t *testing.T) {
	// OpenClaw pretty-printed multiline JSON output
	ocRun := &Run{Tool: tools.OpenClaw, state: newRunState(), queue: newEventQueue()}
	oc := openclawAdapter{}
	multiline := []string{
		"{",
		`  "payloads": [`,
		`    { "text": "PODGENTS_OK" }`,
		`  ],`,
		`  "meta": {`,
		`    "agentMeta": {`,
		`      "sessionId": "oc-sess-1",`,
		`      "usage": { "input": 100, "output": 12, "cacheRead": 40 }`,
		`    }`,
		`  }`,
		"}",
	}
	var gotEvents []Event
	for _, line := range multiline {
		gotEvents = append(gotEvents, oc.parse(line, ocRun)...)
	}
	if ocRun.SessionID() != "oc-sess-1" || ocRun.Result() != "PODGENTS_OK" {
		t.Fatalf("openclaw multiline JSON failed: session=%q result=%q", ocRun.SessionID(), ocRun.Result())
	}
	if ocRun.Usage().InputTokens != 140 || ocRun.Usage().OutputTokens != 12 || len(gotEvents) != 2 {
		t.Fatalf("openclaw usage/events mismatch: usage=%+v events=%+v", ocRun.Usage(), gotEvents)
	}

	// Qwen command and one-shot stdin
	qwen := claudeFamilyAdapter{tool: tools.Qwen}
	if qwen.stdinDriven() {
		t.Fatal("qwen must not be stdinDriven (no --input-format stream-json)")
	}
	qwenArgs, err := qwen.command(Request{Prompt: "hello", Model: "deepseek-flash"}, "s1", true, "qwen")
	if err != nil {
		t.Fatalf("qwen command: %v", err)
	}
	qwenJoined := strings.Join(qwenArgs, " ")
	if strings.Contains(qwenJoined, "--input-format") || strings.Contains(qwenJoined, "--session-id") {
		t.Fatalf("qwen must not pass unsupported flags: %v", qwenArgs)
	}
	if !strings.Contains(qwenJoined, "--output-format stream-json --yolo --resume s1 --model deepseek-flash") {
		t.Fatalf("unexpected qwen args: %v", qwenArgs)
	}

	// Copilot JSONL events
	cpRun := &Run{Tool: tools.Copilot, state: newRunState(), queue: newEventQueue()}
	cp := copilotAdapter{}
	cp.parse(`{"type":"session.start","data":{"sessionId":"cp-1"}}`, cpRun)
	cp.parse(`{"type":"assistant.message","data":{"content":"PODGENTS_OK","toolRequests":[{"toolCallId":"tc-1","name":"bash","arguments":{"command":"sleep 2"}}]}}`, cpRun)
	cp.parse(`{"type":"tool.execution_complete","data":{"toolCallId":"tc-1","success":true,"result":{"content":"done"}}}`, cpRun)
	cp.parse(`{"type":"assistant.usage","data":{"inputTokens":50,"outputTokens":10,"cacheReadTokens":20}}`, cpRun)
	done := cp.parse(`{"type":"result","sessionId":"cp-1","exitCode":0}`, cpRun)
	if cpRun.SessionID() != "cp-1" || cpRun.Result() != "PODGENTS_OK" || cpRun.Usage().InputTokens != 70 || len(done) != 1 || done[0].Kind != EventTurnCompleted {
		t.Fatalf("copilot parse mismatch: session=%q result=%q usage=%+v done=%+v", cpRun.SessionID(), cpRun.Result(), cpRun.Usage(), done)
	}

	// DSH v2 JSONL events
	dshRun := &Run{Tool: tools.DSH, state: newRunState(), queue: newEventQueue()}
	dsh := dshAdapter{}
	dsh.parse(`{"v":2,"type":"session_started","session_id":"dsh-1"}`, dshRun)
	dsh.parse(`{"v":2,"type":"text_delta","delta":"PODGENTS_OK"}`, dshRun)
	dshDone := dsh.parse(`{"v":2,"type":"turn_completed","session_id":"dsh-1","output":"PODGENTS_OK","usage":{"input_tokens":30,"output_tokens":5,"cache_read_tokens":10}}`, dshRun)
	if dshRun.SessionID() != "dsh-1" || dshRun.Result() != "PODGENTS_OK" || dshRun.Usage().InputTokens != 40 || len(dshDone) != 1 || dshDone[0].Kind != EventTurnCompleted {
		t.Fatalf("dsh parse mismatch: session=%q result=%q usage=%+v done=%+v", dshRun.SessionID(), dshRun.Result(), dshRun.Usage(), dshDone)
	}
}

// TestAntigravityStderrIdleSignal verifies only the explicit idle marker emits EventToolIdle
// while periodic diagnostic stderr lines remain silent in the event stream.
func TestAntigravityStderrIdleSignal(t *testing.T) {
	queue := newEventQueue()
	run := &Run{
		Tool:   tools.Antigravity,
		state:  newRunState(),
		queue:  queue,
		events: queue.out,
	}
	stderr := strings.Join([]string{
		"CVDisplayLinkCreateWithCGDisplay failed",
		"periodic background task poll status=running",
		"root agent idle; waiting up to 24h0m0s for 1 background task(s)",
		"another diagnostic stderr line",
	}, "\n") + "\n"
	run.consumeStderr(strings.NewReader(stderr), antigravityAdapter{})
	run.queue.close()

	var events []Event
	for item := range run.events {
		events = append(events, item)
	}
	if len(events) != 1 {
		t.Fatalf("expected exactly 1 idle event from stderr, got %+v", events)
	}
	if events[0].Kind != EventToolIdle || events[0].Text != "24h0m0s" || events[0].RawType != "antigravity.root_agent_idle" {
		t.Fatalf("unexpected idle event: %+v", events[0])
	}
	if !strings.Contains(run.state.stderr.String(), "periodic background task poll") {
		t.Fatalf("diagnostic stderr must still be buffered: %q", run.state.stderr.String())
	}
}
