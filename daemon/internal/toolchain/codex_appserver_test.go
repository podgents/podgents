package toolchain

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

/**
 * Codex uses the app-server JSON-RPC protocol: handshake -> create thread -> start turn ->
 * item/usage events -> turn completion; appends during a running turn use turn/steer.
 * Frame format follows `codex app-server generate-json-schema` (camelCase).
 */

// codexTestRun prepares an app-server session: applies the request to state and sends the handshake frame.
func codexTestRun(t *testing.T, req Request, sessionID string, resume bool) (codexAdapter, *Run, *bytes.Buffer) {
	t.Helper()
	adapter := codexAdapter{}
	run := newTestRun()
	adapter.prepareSession(req, sessionID, resume, run)
	buffer := &bytes.Buffer{}
	if err := adapter.writeSessionInitial(run, buffer, req.Prompt); err != nil {
		t.Fatal(err)
	}
	return adapter, run, buffer
}

// lastCodexFrame returns the last frame in the buffer for asserting client output.
func lastCodexFrame(t *testing.T, buffer *bytes.Buffer) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(buffer.String()), "\n")
	frame := map[string]any{}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &frame); err != nil {
		t.Fatalf("frame is not JSON: %s", lines[len(lines)-1])
	}
	return frame
}

// TestCodexAppServerHandshakeAndTurn covers the main protocol flow:
// initialize -> thread/start -> turn/start -> item/usage events -> turn/completed.
func TestCodexAppServerHandshakeAndTurn(t *testing.T) {
	adapter, run, buffer := codexTestRun(t, Request{Prompt: "do it", Dir: "/tmp/work", Model: "gpt-5"}, "", false)

	init := lastCodexFrame(t, buffer)
	if init["method"] != "initialize" {
		t.Fatalf("first frame must be initialize, got %v", init)
	}
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{"codexHome":"/tmp/codex"}}`, run)

	thread := lastCodexFrame(t, buffer)
	if thread["method"] != "thread/start" {
		t.Fatalf("initialize response must open a thread, got %v", thread)
	}
	params, _ := thread["params"].(map[string]any)
	if params["cwd"] != "/tmp/work" || params["model"] != "gpt-5" {
		t.Fatalf("thread params = %v", params)
	}
	if params["approvalPolicy"] != "never" || params["sandbox"] != "danger-full-access" {
		t.Fatalf("thread must run non-interactive with danger-full-access sandbox: %v", params)
	}

	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thread-1"}}}`, run)
	turn := lastCodexFrame(t, buffer)
	if turn["method"] != "turn/start" {
		t.Fatalf("thread response must start a turn, got %v", turn)
	}
	turnParams, _ := turn["params"].(map[string]any)
	if turnParams["threadId"] != "thread-1" {
		t.Fatalf("turn params = %v", turnParams)
	}
	if run.SessionID() != "thread-1" {
		t.Fatalf("session = %q, want the codex thread id", run.SessionID())
	}

	adapter.parse(`{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"inProgress"}}}`, run)
	started := adapter.parse(`{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thread-1","turnId":"turn-1","startedAtMs":1,"item":{"id":"c1","type":"commandExecution","command":"echo OK","cwd":"/tmp/work","status":"inProgress","commandActions":[]}}}`, run)
	if len(started) != 1 || started[0].Kind != EventToolStarted || started[0].ToolCall.Name != "command_execution" {
		t.Fatalf("command start events = %+v", started)
	}
	finished := adapter.parse(`{"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","completedAtMs":2,"item":{"id":"c1","type":"commandExecution","command":"echo OK","aggregatedOutput":"OK\n","exitCode":0,"status":"completed","commandActions":[],"durationMs":12}}}`, run)
	if len(finished) != 1 || finished[0].Kind != EventToolFinished || finished[0].ToolCall.Status != "succeeded" {
		t.Fatalf("command finish events = %+v", finished)
	}
	if finished[0].ToolCall.DurationMS != 12 {
		t.Fatalf("duration = %d", finished[0].ToolCall.DurationMS)
	}
	message := adapter.parse(`{"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","completedAtMs":3,"item":{"id":"m1","type":"agentMessage","text":"DONE"}}}`, run)
	if len(message) != 1 || message[0].Kind != EventAssistantMessage || message[0].Text != "DONE" {
		t.Fatalf("assistant message = %+v", message)
	}
	if run.Result() != "DONE" {
		t.Fatalf("result = %q", run.Result())
	}

	adapter.parse(`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"threadId":"thread-1","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":35773,"cachedInputTokens":17664,"outputTokens":10,"totalTokens":35783},"total":{"inputTokens":35773,"cachedInputTokens":17664,"outputTokens":10,"totalTokens":35783}}}}`, run)
	usage := run.Usage()
	if usage.InputTokens != 35773 || usage.CacheReadInputTokens != 17664 || usage.OutputTokens != 10 {
		t.Fatalf("codex inputTokens already includes cached input: %+v", usage)
	}
	if usage.TotalTokens != usage.InputTokens+usage.OutputTokens || usage.Completeness != CompletenessComplete {
		t.Fatalf("unexpected usage: %+v", usage)
	}

	completed := adapter.parse(`{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}`, run)
	if len(completed) != 1 || completed[0].Kind != EventTurnCompleted {
		t.Fatalf("turn completion = %+v", completed)
	}
	if completed[0].Usage == nil || completed[0].Usage.InputTokens != 35773 {
		t.Fatalf("turn completion must carry usage: %+v", completed[0].Usage)
	}
}

// TestCodexAppServerSteersRunningTurn appends to a running turn via turn/steer instead of queueing for the next turn.
func TestCodexAppServerSteersRunningTurn(t *testing.T) {
	adapter, run, buffer := codexTestRun(t, Request{Prompt: "start", Dir: "/tmp/work"}, "", false)
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thread-1"}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"inProgress"}}}`, run)

	if err := adapter.writeSessionAppend(run, buffer, "also do X"); err != nil {
		t.Fatalf("append must steer a running turn: %v", err)
	}
	frame := lastCodexFrame(t, buffer)
	if frame["method"] != "turn/steer" {
		t.Fatalf("append frame = %v", frame)
	}
	params, _ := frame["params"].(map[string]any)
	if params["expectedTurnId"] != "turn-1" || params["threadId"] != "thread-1" {
		t.Fatalf("steer params = %v", params)
	}
}

// TestCodexAppServerQueuesAppendBeforeTurn queues input until the turn is ready, then steers automatically.
func TestCodexAppServerQueuesAppendBeforeTurn(t *testing.T) {
	adapter, run, buffer := codexTestRun(t, Request{Prompt: "start", Dir: "/tmp/work"}, "", false)
	if err := adapter.writeSessionAppend(run, buffer, "early"); err != nil {
		t.Fatalf("early append must be queued, not rejected: %v", err)
	}
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thread-1"}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"inProgress"}}}`, run)

	frame := lastCodexFrame(t, buffer)
	if frame["method"] != "turn/steer" {
		t.Fatalf("queued input must be steered once the turn exists, got %v", frame)
	}
}

// TestCodexAppServerRejectsAppendAfterTurn rejects appends after the turn ends to avoid writing to a closed pipe.
func TestCodexAppServerRejectsAppendAfterTurn(t *testing.T) {
	adapter, run, buffer := codexTestRun(t, Request{Prompt: "start", Dir: "/tmp/work"}, "", false)
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thread-1"}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"inProgress"}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}`, run)

	if err := adapter.writeSessionAppend(run, buffer, "late"); err != ErrInputClosed {
		t.Fatalf("append after completion = %v, want ErrInputClosed", err)
	}
}

// TestCodexAppServerResumeFailureReportsErrorWithoutNewThread fails the run and closes stdin
// when thread/resume returns an error, so a delta resume prompt is never executed on a blank thread.
func TestCodexAppServerResumeFailureReportsErrorWithoutNewThread(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{name: "missing rollout", message: "no rollout found for thread id thread-old"},
		{name: "other resume error", message: "backend temporarily unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adapter, run, buffer := codexTestRun(t, Request{Prompt: "continue", Dir: "/tmp/work"}, "thread-old", true)
			run.setSession("thread-old")
			closed := false
			run.stdin = &nopWriteCloser{}
			run.closer = func(w io.WriteCloser) error {
				closed = true
				return w.Close()
			}
			adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)

			resume := lastCodexFrame(t, buffer)
			if resume["method"] != "thread/resume" {
				t.Fatalf("resume must reuse the thread id, got %v", resume)
			}
			params, _ := resume["params"].(map[string]any)
			if params["threadId"] != "thread-old" {
				t.Fatalf("resume params = %v", params)
			}
			if params["approvalPolicy"] != "never" || params["sandbox"] != "danger-full-access" {
				t.Fatalf("resume must apply danger-full-access sandbox: %v", params)
			}
			// The adapter only needs the thread id; replaying the transcript is deprecated upstream.
			if params["excludeTurns"] != true {
				t.Fatalf("resume must ask for thread metadata only, got %v", params)
			}

			sentBeforeErr := buffer.Len()
			events := adapter.parse(`{"jsonrpc":"2.0","id":2,"error":{"code":-32600,"message":"`+tc.message+`"}}`, run)
			if len(events) != 1 || events[0].Kind != EventError || events[0].RawType != "thread/resume" {
				t.Fatalf("resume error events = %+v, want single thread/resume EventError", events)
			}
			if events[0].Error != tc.message {
				t.Fatalf("event error = %q, want %q", events[0].Error, tc.message)
			}
			if buffer.Len() != sentBeforeErr {
				t.Fatalf("failed resume must not send thread/start or turn/start, wrote extra frames: %s", buffer.String()[sentBeforeErr:])
			}
			if !closed {
				t.Fatal("failed resume must close app-server stdin")
			}
			if !strings.Contains(run.state.failure, "thread/resume failed: "+tc.message) {
				t.Fatalf("run failure = %q, want thread/resume error detail", run.state.failure)
			}
			if run.SessionID() != "thread-old" {
				t.Fatalf("adapter must leave session clearing to executor classification, got %q", run.SessionID())
			}
		})
	}
}

// TestCodexAppServerFatalResponseClosesInput closes stdin when handshake or start requests fail so app-server exits cleanly.
func TestCodexAppServerFatalResponseClosesInput(t *testing.T) {
	adapter, run, _ := codexTestRun(t, Request{Prompt: "start", Dir: "/tmp/work"}, "", false)
	closed := false
	run.stdin = &nopWriteCloser{}
	run.closer = func(w io.WriteCloser) error {
		closed = true
		return w.Close()
	}

	events := adapter.parse(`{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"bad handshake"}}`, run)
	if len(events) != 1 || events[0].Kind != EventError {
		t.Fatalf("initialize error events = %+v", events)
	}
	if !closed {
		t.Fatal("fatal initialize error must close app-server stdin")
	}
}

type nopWriteCloser struct{}

func (*nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (*nopWriteCloser) Close() error                { return nil }

// TestCodexAppServerTurnFailure marks a failed turn as failed, not completed.
func TestCodexAppServerTurnFailure(t *testing.T) {
	adapter, run, _ := codexTestRun(t, Request{Prompt: "start", Dir: "/tmp/work"}, "", false)
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thread-1"}}}`, run)

	events := adapter.parse(`{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"failed","error":{"message":"boom"}}}}`, run)
	hasError, hasCompletion := false, false
	for _, event := range events {
		switch event.Kind {
		case EventError:
			hasError = true
		case EventTurnCompleted:
			hasCompletion = true
		}
	}
	if !hasError {
		t.Fatalf("failed turn must emit an error event: %+v", events)
	}
	if hasCompletion {
		t.Fatalf("failed turn must not be reported as completed: %+v", events)
	}
}

// TestCodexAppServerMapsMcpToolCall ensures MCP calls appear as tool events instead of disappearing.
func TestCodexAppServerMapsMcpToolCall(t *testing.T) {
	adapter, run, _ := codexTestRun(t, Request{Prompt: "hi", Dir: "/tmp/work"}, "", false)
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thread-1"}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"inProgress"}}}`, run)

	started := adapter.parse(`{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thread-1","turnId":"turn-1","startedAtMs":1,"item":{"id":"item_4","type":"mcpToolCall","server":"podgents_docs_11111111","tool":"search","status":"inProgress","arguments":{"q":"x"}}}}`, run)
	if len(started) != 1 || started[0].Kind != EventToolStarted {
		t.Fatalf("mcp start events = %+v", started)
	}
	if started[0].ToolCall.Name != "mcp:podgents_docs_11111111/search" {
		t.Fatalf("tool name = %q", started[0].ToolCall.Name)
	}
	done := adapter.parse(`{"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","completedAtMs":2,"item":{"id":"item_4","type":"mcpToolCall","server":"podgents_docs_11111111","tool":"search","status":"completed","arguments":{"q":"x"},"result":{"content":[{"type":"text","text":"ok"}]}}}}`, run)
	if len(done) != 1 || done[0].Kind != EventToolFinished || done[0].ToolCall.Status != "succeeded" {
		t.Fatalf("mcp finish events = %+v", done)
	}
	if done[0].ToolCall.ResultDigest == "" {
		t.Fatal("mcp result must be summarized as a digest, not raw output")
	}
	failed := adapter.parse(`{"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","completedAtMs":3,"item":{"id":"item_5","type":"mcpToolCall","server":"s","tool":"t","status":"failed","arguments":{},"error":{"message":"boom"}}}}`, run)
	if len(failed) != 1 || failed[0].ToolCall.Status != "failed" || failed[0].Error == "" {
		t.Fatalf("failed mcp call = %+v", failed)
	}
}

// TestCodexAppServerDeniesServerRequests denies all server requests because the product has no interactive approval,
// so a turn cannot hang waiting for a reply that never comes.
func TestCodexAppServerDeniesServerRequests(t *testing.T) {
	adapter, run, buffer := codexTestRun(t, Request{Prompt: "hi", Dir: "/tmp/work"}, "", false)
	adapter.parse(`{"jsonrpc":"2.0","id":1,"result":{}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thread-1"}}}`, run)

	adapter.parse(`{"jsonrpc":"2.0","id":"srv-1","method":"item/commandExecution/requestApproval","params":{"threadId":"thread-1","turnId":"turn-1","itemId":"c1","command":"rm -rf /"}}`, run)
	frame := lastCodexFrame(t, buffer)
	if frame["id"] != "srv-1" {
		t.Fatalf("server request must be answered in place, got %v", frame)
	}
	if _, ok := frame["error"]; !ok {
		t.Fatalf("approval request must be denied with an error response: %v", frame)
	}
}
