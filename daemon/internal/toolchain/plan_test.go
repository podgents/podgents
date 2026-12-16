package toolchain

import (
	"testing"

	"github.com/podgents/podgents/daemon/internal/tools"
)

func TestACPAntigravityUpdateStepsEmitsPlanAndSuppressesToolNoise(t *testing.T) {
	adapter := acpAdapter{tool: tools.Antigravity, args: []string{"acp", "--dangerously-skip-permissions"}}
	run := &Run{Tool: tools.Antigravity, state: newRunState(), queue: newEventQueue()}

	callFrame := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"call_1","name":"update_steps","args":{"steps":[{"status":"done","title":"Inspect codebase"},{"status":"in_progress","title":"Implement plan parser"},{"status":"pending","title":"Verify tests"},{"status":"skipped","title":"Unused step"},{"status":"failed","title":"Broken step"}]},"status":"in_progress","kind":"other","title":"Run update_steps","rawInput":{"steps":[{"status":"done","title":"Inspect codebase"},{"status":"in_progress","title":"Implement plan parser"},{"status":"pending","title":"Verify tests"},{"status":"skipped","title":"Unused step"},{"status":"failed","title":"Broken step"}]}}}}`
	events := adapter.parse(callFrame, run)
	if len(events) != 1 {
		t.Fatalf("expected 1 plan event, got %d: %+v", len(events), events)
	}
	if events[0].Kind != EventPlanUpdated || events[0].Plan == nil {
		t.Fatalf("expected EventPlanUpdated with plan, got %+v", events[0])
	}
	wantStatuses := []string{PlanStepCompleted, PlanStepInProgress, PlanStepPending, PlanStepSkipped, PlanStepFailed}
	if len(events[0].Plan.Steps) != len(wantStatuses) {
		t.Fatalf("expected %d steps, got %d", len(wantStatuses), len(events[0].Plan.Steps))
	}
	for i, want := range wantStatuses {
		if events[0].Plan.Steps[i].Status != want {
			t.Fatalf("step %d status = %q, want %q", i, events[0].Plan.Steps[i].Status, want)
		}
	}

	// Completion frame with identical payload must not emit a duplicate plan or a tool finished event.
	updateFrame := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_1","name":"update_steps","status":"completed","kind":"other","title":"Run update_steps","rawInput":{"steps":[{"status":"done","title":"Inspect codebase"},{"status":"in_progress","title":"Implement plan parser"},{"status":"pending","title":"Verify tests"},{"status":"skipped","title":"Unused step"},{"status":"failed","title":"Broken step"}]}}}}`
	if dup := adapter.parse(updateFrame, run); len(dup) != 0 {
		t.Fatalf("expected no duplicate events for completed update_steps, got %+v", dup)
	}

	// Next update with changed progress emits a fresh EventPlanUpdated.
	nextFrame := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"call_2","name":"update_steps","status":"in_progress","rawInput":{"steps":[{"status":"done","title":"Inspect codebase"},{"status":"done","title":"Implement plan parser"},{"status":"in_progress","title":"Verify tests"}]}}}}`
	next := adapter.parse(nextFrame, run)
	if len(next) != 1 || next[0].Kind != EventPlanUpdated || len(next[0].Plan.Steps) != 3 {
		t.Fatalf("expected updated plan event, got %+v", next)
	}
	if next[0].Plan.Steps[2].Status != PlanStepInProgress {
		t.Fatalf("step 2 status = %q, want in_progress", next[0].Plan.Steps[2].Status)
	}
}

func TestACPStandardPlanNotificationAndDedup(t *testing.T) {
	adapter := acpAdapter{tool: tools.Gemini, args: []string{"--acp"}}
	run := &Run{Tool: tools.Gemini, state: newRunState(), queue: newEventQueue()}

	planFrame := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"plan","entries":[{"content":"Analyze existing files","priority":"high","status":"completed"},{"content":"Write tests","priority":"medium","status":"in_progress"}]}}}`
	events := adapter.parse(planFrame, run)
	if len(events) != 1 || events[0].Kind != EventPlanUpdated || events[0].Plan == nil {
		t.Fatalf("expected ACP plan event, got %+v", events)
	}
	if events[0].Plan.Steps[0].Title != "Analyze existing files" || events[0].Plan.Steps[0].Status != PlanStepCompleted {
		t.Fatalf("unexpected first step: %+v", events[0].Plan.Steps[0])
	}
	if events[0].Plan.Steps[1].Status != PlanStepInProgress {
		t.Fatalf("unexpected second step: %+v", events[0].Plan.Steps[1])
	}

	// Identical plan_update is deduplicated.
	dupFrame := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"plan_update","entries":[{"content":"Analyze existing files","status":"completed"},{"content":"Write tests","status":"in_progress"}]}}}`
	if dup := adapter.parse(dupFrame, run); len(dup) != 0 {
		t.Fatalf("expected duplicate ACP plan_update to be skipped, got %+v", dup)
	}
}

func TestCodexTurnPlanUpdatedNotification(t *testing.T) {
	adapter := codexAdapter{}
	run := &Run{Tool: tools.Codex, state: newRunState(), queue: newEventQueue()}

	line := `{"jsonrpc":"2.0","method":"turn/plan/updated","params":{"threadId":"t1","turnId":"turn1","explanation":"Starting implementation","plan":[{"step":"Read parser","status":"completed"},{"step":"Add plan handler","status":"inProgress"},{"step":"Run tests","status":"pending"}]}}`
	events := adapter.parse(line, run)
	if len(events) != 1 || events[0].Kind != EventPlanUpdated || events[0].Plan == nil {
		t.Fatalf("expected EventPlanUpdated from codex, got %+v", events)
	}
	if events[0].Plan.Explanation != "Starting implementation" {
		t.Fatalf("explanation = %q, want Starting implementation", events[0].Plan.Explanation)
	}
	if events[0].Plan.Steps[1].Status != PlanStepInProgress {
		t.Fatalf("inProgress status = %q, want in_progress", events[0].Plan.Steps[1].Status)
	}
}

func TestClaudeTodoWriteEmitsPlanAndSuppressesResult(t *testing.T) {
	adapter := claudeAdapter{}
	run := &Run{Tool: tools.ClaudeCode, state: newRunState(), queue: newEventQueue()}

	useLine := `{"type":"assistant","session_id":"c1","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu_1","name":"TodoWrite","input":{"todos":[{"content":"Audit adapters","status":"completed","activeForm":"Auditing adapters"},{"content":"Add UI renderer","status":"in_progress","activeForm":"Adding UI renderer"}]}}]}}`
	events := adapter.parse(useLine, run)
	if len(events) != 1 || events[0].Kind != EventPlanUpdated || events[0].Plan == nil {
		t.Fatalf("expected EventPlanUpdated from Claude TodoWrite, got %+v", events)
	}
	if events[0].Plan.Steps[1].ActiveForm != "Adding UI renderer" {
		t.Fatalf("active_form = %q, want Adding UI renderer", events[0].Plan.Steps[1].ActiveForm)
	}

	resultLine := `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"Todos updated"}]}}`
	if res := adapter.parse(resultLine, run); len(res) != 0 {
		t.Fatalf("expected TodoWrite tool_result to be suppressed, got %+v", res)
	}

	// Regular tools still emit normally.
	bashLine := `{"type":"assistant","session_id":"c1","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu_2","name":"Bash","input":{"command":"go test ./..."}}]}}`
	bashEvents := adapter.parse(bashLine, run)
	if len(bashEvents) != 1 || bashEvents[0].Kind != EventToolStarted || bashEvents[0].ToolCall.Name != "Bash" {
		t.Fatalf("expected normal Bash tool event, got %+v", bashEvents)
	}
}

func TestOpenCodeCursorCopilotAndPiPlanExtraction(t *testing.T) {
	t.Run("opencode todowrite", func(t *testing.T) {
		adapter := opencodeAdapter{tool: tools.OpenCode}
		run := &Run{Tool: tools.OpenCode, state: newRunState(), queue: newEventQueue()}
		line := `{"type":"tool_use","sessionID":"oc1","part":{"tool":"todowrite","callID":"c1","state":{"status":"completed","input":{"todos":[{"id":"1","content":"Build parser","status":"in_progress"},{"id":"2","content":"Test parser","status":"pending"}]}}}}`
		events := adapter.parse(line, run)
		if len(events) != 1 || events[0].Kind != EventPlanUpdated || len(events[0].Plan.Steps) != 2 {
			t.Fatalf("unexpected opencode events: %+v", events)
		}
	})

	t.Run("cursor update_todos", func(t *testing.T) {
		adapter := cursorAdapter{}
		run := &Run{Tool: tools.Cursor, state: newRunState(), queue: newEventQueue()}
		startLine := `{"type":"tool_call","subtype":"started","call_id":"cur1","name":"update_todos","input":{"todos":[{"content":"Check layout","status":"in_progress"}]}}`
		events := adapter.parse(startLine, run)
		if len(events) != 1 || events[0].Kind != EventPlanUpdated {
			t.Fatalf("unexpected cursor events: %+v", events)
		}
		endLine := `{"type":"tool_call","subtype":"completed","call_id":"cur1","name":"update_todos","output":"ok"}`
		if end := adapter.parse(endLine, run); len(end) != 0 {
			t.Fatalf("expected cursor update_todos completion suppressed, got %+v", end)
		}
	})

	t.Run("copilot session.todos_changed", func(t *testing.T) {
		adapter := copilotAdapter{}
		run := &Run{Tool: tools.Copilot, state: newRunState(), queue: newEventQueue()}
		line := `{"type":"session.todos_changed","data":{"todos":[{"content":"Ship feature","status":"completed"}]}}`
		events := adapter.parse(line, run)
		if len(events) != 1 || events[0].Kind != EventPlanUpdated || events[0].Plan.Steps[0].Status != PlanStepCompleted {
			t.Fatalf("unexpected copilot events: %+v", events)
		}
	})

	t.Run("pi update_steps", func(t *testing.T) {
		adapter := piAdapter{}
		run := &Run{Tool: tools.Pi, state: newRunState(), queue: newEventQueue()}
		start := `{"type":"tool_execution_start","toolName":"update_steps","toolCallId":"pi1","args":{"steps":[{"title":"Verify UI","status":"pending"}]}}`
		events := adapter.parse(start, run)
		if len(events) != 1 || events[0].Kind != EventPlanUpdated {
			t.Fatalf("unexpected pi events: %+v", events)
		}
		end := `{"type":"tool_execution_end","toolName":"update_steps","toolCallId":"pi1","args":{"steps":[{"title":"Verify UI","status":"pending"}]}}`
		if res := adapter.parse(end, run); len(res) != 0 {
			t.Fatalf("expected pi update_steps end suppressed, got %+v", res)
		}
	})
}
