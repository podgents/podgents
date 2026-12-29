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

	desc, ok := tools.Describe(tools.OpenCode)
	if !ok {
		t.Fatal("opencode descriptor missing")
	}
	ocAdapter := opencodeAdapter{tool: tools.OpenCode, args: desc.LaunchArgs}
	ocArgs, err := ocAdapter.command(Request{
		Prompt:    "check",
		Dir:       "/tmp/work",
		ExtraArgs: []string{"--auto", "--dangerously-skip-permissions", "--thinking"},
	}, "", false, "opencode")
	if err != nil {
		t.Fatalf("opencode command: %v", err)
	}
	ocJoined := strings.Join(ocArgs, " ")
	for _, want := range []string{"run --format json --auto", "--dir /tmp/work", "--thinking", "check"} {
		if !strings.Contains(ocJoined, want) {
			t.Fatalf("missing %q in %v", want, ocArgs)
		}
	}
	if strings.Contains(ocJoined, "--dangerously-skip-permissions") {
		t.Fatalf("opencode must not pass --dangerously-skip-permissions: %v", ocArgs)
	}
	if strings.Count(ocJoined, "--auto") != 1 {
		t.Fatalf("opencode must not duplicate --auto: %v", ocArgs)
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
