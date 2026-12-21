package toolchain

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

func newTestRun() *Run {
	return &Run{state: newRunState()}
}

func TestClaudeParserEmitsToolEventsAndUsage(t *testing.T) {
	adapter := claudeAdapter{}
	run := newTestRun()
	run.setSession("11111111-2222-4333-8444-555555555555")

	events := adapter.parse(`{"type":"assistant","session_id":"11111111-2222-4333-8444-555555555555","message":{"role":"assistant","content":[{"type":"tool_use","id":"tool-1","name":"Bash","input":{"command":"echo OK","description":"run"}}]}}`, run)
	if len(events) != 1 || events[0].Kind != EventToolStarted || events[0].ToolCall.Name != "Bash" {
		t.Fatalf("unexpected tool_use events: %+v", events)
	}
	if events[0].ToolCall.Summary != "echo OK" {
		t.Fatalf("tool summary = %q, want echo OK", events[0].ToolCall.Summary)
	}

	events = adapter.parse(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-1","content":"OK","is_error":false}]}}`, run)
	if len(events) != 1 || events[0].Kind != EventToolFinished || events[0].ToolCall.Name != "Bash" {
		t.Fatalf("unexpected tool_result events: %+v", events)
	}
	if events[0].ToolCall.ResultDigest == "" {
		t.Fatal("tool result must carry a digest, not raw output")
	}

	events = adapter.parse(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"DONE"},{"type":"thinking","thinking":"hidden chain"}]}}`, run)
	if len(events) != 2 {
		t.Fatalf("expected text + progress, got %+v", events)
	}
	for _, event := range events {
		if strings.Contains(event.Text, "hidden chain") {
			t.Fatal("hidden reasoning must never be emitted as text")
		}
	}

	events = adapter.parse(`{"type":"result","subtype":"success","result":"DONE","usage":{"input_tokens":244,"output_tokens":25,"cache_read_input_tokens":29952,"cache_creation_input_tokens":0}}`, run)
	if len(events) != 1 || events[0].Kind != EventTurnCompleted {
		t.Fatalf("unexpected result events: %+v", events)
	}
	usage := run.Usage()
	if usage.InputTokens != 30196 {
		t.Fatalf("claude input tokens should include cache read (244+29952), got %d", usage.InputTokens)
	}
	if usage.OutputTokens != 25 || usage.Completeness != CompletenessComplete {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	if usage.TotalTokens != usage.InputTokens+usage.OutputTokens {
		t.Fatalf("total must be input+output, got %d", usage.TotalTokens)
	}
}

func TestClaudeUsagePartialWhenFieldsMissing(t *testing.T) {
	usage, ok := normalizeClaudeUsage([]byte(`{"input_tokens":10}`))
	if !ok || usage.Completeness != CompletenessPartial {
		t.Fatalf("partial usage should stay partial: %+v ok=%v", usage, ok)
	}
	if _, ok := normalizeClaudeUsage(nil); ok {
		t.Fatal("missing usage must not be reported as complete")
	}
}

func TestPiParserIgnoresNonAssistantMessagesAndSupportsSteer(t *testing.T) {
	adapter := piAdapter{}
	run := newTestRun()

	if events := adapter.parse(`{"type":"message_end","message":{"role":"system","content":[{"type":"text","text":"huge prompt"}]}}`, run); len(events) != 0 {
		t.Fatalf("system message must not become an event: %+v", events)
	}
	if events := adapter.parse(`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`, run); len(events) != 0 {
		t.Fatalf("user message must not become an assistant event: %+v", events)
	}
	events := adapter.parse(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hidden"},{"type":"text","text":"DONE"}],"usage":{"input":1719,"output":2,"cacheRead":7424,"cacheWrite":0,"totalTokens":9145}}}`, run)
	if len(events) != 2 {
		t.Fatalf("expected assistant text + usage, got %+v", events)
	}
	for _, event := range events {
		if strings.Contains(event.Text, "hidden") {
			t.Fatal("hidden thinking must not leak")
		}
	}
	usage := run.Usage()
	if usage.InputTokens != 1719+7424 || usage.OutputTokens != 2 || usage.TotalTokens != 9145 {
		t.Fatalf("unexpected pi usage: %+v", usage)
	}

	events = adapter.parse(`{"type":"tool_execution_start","toolCallId":"call-1","toolName":"bash","args":{"command":"echo OK"}}`, run)
	if len(events) != 1 || events[0].ToolCall.Name != "bash" {
		t.Fatalf("unexpected tool start: %+v", events)
	}
	events = adapter.parse(`{"type":"tool_execution_end","toolCallId":"call-1","toolName":"bash","result":{"content":[{"type":"text","text":"OK"}]},"isError":false,"durationMs":12}`, run)
	if len(events) != 1 || events[0].ToolCall.DurationMS != 12 {
		t.Fatalf("unexpected tool end: %+v", events)
	}
}

// TestAdapterPassesReportedModelOptions verifies thinking level and fast tier are passed to CLI/protocol args only when configured.
func TestAdapterPassesReportedModelOptions(t *testing.T) {
	claude := claudeAdapter{}
	args, err := claude.command(Request{Dir: "/tmp", Model: "m1", ThinkingLevel: "high"}, "sid-1", false, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(args, " "), "--effort high") {
		t.Fatalf("claude must pass the selected thinking level: %v", args)
	}

	pi := piAdapter{}
	args, _ = pi.command(Request{Dir: "/tmp", Model: "p/m", ThinkingLevel: "xhigh"}, "sid-2", false, "pi")
	if !strings.Contains(strings.Join(args, " "), "--thinking xhigh") {
		t.Fatalf("pi must pass the selected thinking level: %v", args)
	}

	codex := codexAdapter{}
	run := newTestRun()
	codex.prepareSession(Request{Model: "gpt-5", ThinkingLevel: "medium", ServiceTier: "priority"},
		"", false, run)
	session, ok := run.protocolState().(*codexSession)
	if !ok {
		t.Fatal("codex session state missing")
	}
	if session.reasoningLevel != "medium" || session.serviceTier != "priority" {
		t.Fatalf("codex session options = %q/%q", session.reasoningLevel, session.serviceTier)
	}
	if session.threadParams()["serviceTier"] != "priority" {
		t.Fatalf("codex thread params must carry the fast tier: %v", session.threadParams())
	}
	// The turn/start frame must carry both thinking level and tier; this is where app-server applies them.
	var frame strings.Builder
	session.w = &frame
	session.threadID = "thread-1"
	if _, err := session.startTurn("hello"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(frame.String(), `"effort":"medium"`) || !strings.Contains(frame.String(), `"serviceTier":"priority"`) {
		t.Fatalf("turn/start frame = %s", frame.String())
	}
}

func TestAdapterCommandsAndAppendCapability(t *testing.T) {
	claude := claudeAdapter{}
	args, err := claude.command(Request{Dir: "/tmp", Model: "m1"}, "sid-1", false, "claude")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--input-format stream-json", "--session-id sid-1", "--model m1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("claude args missing %q: %s", want, joined)
		}
	}
	if !claude.stdinDriven() {
		t.Fatal("claude must be stdin driven to support append")
	}
	if err := claude.writeAppend(&strings.Builder{}, "more"); err != nil {
		t.Fatalf("claude append should be supported: %v", err)
	}

	codex := codexAdapter{}
	args, _ = codex.command(Request{Dir: "/tmp", Prompt: "hello"}, "", false, "codex")
	if strings.Join(args, " ") != "codex app-server" {
		t.Fatalf("codex must run the app-server protocol: %v", args)
	}
	if !codex.stdinDriven() {
		t.Fatal("codex app-server is stdin driven; append uses turn/steer")
	}

	pi := piAdapter{}
	args, _ = pi.command(Request{Dir: "/tmp"}, "sid-2", false, "pi")
	if !strings.Contains(strings.Join(args, " "), "--mode rpc --session-id sid-2") {
		t.Fatalf("pi args = %v", args)
	}
	if !pi.stdinDriven() {
		t.Fatal("pi rpc mode is stdin driven")
	}
	var buffer strings.Builder
	if err := pi.writeAppend(&buffer, "more"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buffer.String(), `"type":"steer"`) {
		t.Fatalf("pi append must use steer: %s", buffer.String())
	}
}

// TestAdapterAppendsLaunchArgs verifies Agent-configured extra args append in order to all three tools' command lines and stay intact as single items (spaces are not split).
func TestAdapterAppendsLaunchArgs(t *testing.T) {
	extra := []string{"--max-turns", "12", "--append-system-prompt=keep it short"}
	want := []string{"--max-turns", "12", "--append-system-prompt=keep it short"}

	claudeArgs, err := claudeAdapter{}.command(Request{Dir: "/tmp", ExtraArgs: extra}, "sid-1", false, "claude")
	if err != nil {
		t.Fatal(err)
	}
	codexArgs, err := codexAdapter{}.command(Request{Dir: "/tmp", ExtraArgs: extra}, "", false, "codex")
	if err != nil {
		t.Fatal(err)
	}
	piArgs, err := piAdapter{}.command(Request{Dir: "/tmp", ExtraArgs: extra}, "sid-2", false, "pi")
	if err != nil {
		t.Fatal(err)
	}

	for name, args := range map[string][]string{"claude": claudeArgs, "codex": codexArgs, "pi": piArgs} {
		if len(args) < len(want) {
			t.Fatalf("%s args = %v", name, args)
		}
		tail := args[len(args)-len(want):]
		if strings.Join(tail, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("%s must append launch args verbatim at the end: %v", name, args)
		}
	}
	// The command line must stay unchanged when nothing is configured.
	plain, _ := claudeAdapter{}.command(Request{Dir: "/tmp"}, "sid-1", false, "claude")
	if len(plain) != len(claudeArgs)-len(want) {
		t.Fatalf("empty launch args must not change the command: %v vs %v", plain, claudeArgs)
	}
}

func TestRunAppendRejectsUnsupportedAndClosed(t *testing.T) {
	run := &Run{state: newRunState(), events: make(chan Event), done: make(chan struct{})}
	if err := run.Append("x"); err != ErrAppendUnsupported {
		t.Fatalf("append without support = %v", err)
	}
	run.AppendSupported = true
	run.writeAppend = func(w io.Writer, text string) error { return nil }
	run.mu.Lock()
	run.closed = true
	run.mu.Unlock()
	if err := run.Append("x"); err != ErrInputClosed {
		t.Fatalf("append after close = %v", err)
	}
}

func TestClassifyExitIncludesStderrWithoutDeadlock(t *testing.T) {
	err := classifyExit(errors.New("exit status 2"), "permission denied", nil)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("stderr should be included: %v", err)
	}
	if classifyExit(nil, "", nil) != nil {
		t.Fatal("successful exit must not be an error")
	}
}

// TestClassifyExitAttributesDeadlineToTimeout verifies a timeout kill is attributed to the context: exec.CommandContext leaves only an ExitError (signal: killed), so the context is the evidence.
func TestClassifyExitAttributesDeadlineToTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	err := classifyExit(errors.New("signal: killed"), "", ctx.Err())
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("deadline must be reported as timeout, got %v", err)
	}
	if reason := classifyReason(err); reason != "tool_timeout" {
		t.Fatalf("reason = %q, want tool_timeout", reason)
	}
}

// TestClassifyExitKeepsSuccessWhenDeadlineLandsLate verifies a successful exit stays successful when the deadline lands during cleanup; Wait returning nil means success and must not become a retryable tool_timeout.
func TestClassifyExitKeepsSuccessWhenDeadlineLandsLate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	if err := classifyExit(nil, "", ctx.Err()); err != nil {
		t.Fatalf("successful exit must stay success, got %v", err)
	}
}

// classifyReason mirrors the executor's attribution rules: only timeout and unexecutable are deterministic causes.
func classifyReason(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(message, "timed out") {
		return "tool_timeout"
	}
	return "tool_exited"
}

func TestRegistryRejectsUnknownTool(t *testing.T) {
	registry := NewRegistry(nil)
	if _, err := registry.Binary(tools.Tool("unknown")); err == nil {
		t.Fatal("unknown tool must be rejected")
	}
}

func TestNativeSystemPromptSupportAndFlags(t *testing.T) {
	if !SupportsNativeSystemPrompt(tools.ClaudeCode, "stable prefix") {
		t.Fatal("claude-code must support native system prompt within size limit")
	}
	if SupportsNativeSystemPrompt(tools.ClaudeCode, strings.Repeat("a", MaxInlineSystemPromptBytes+1)) {
		t.Fatal("oversized claude-code system prompt must fall back to user prompt")
	}
	if !SupportsNativeSystemPrompt(tools.Pi, strings.Repeat("a", MaxInlineSystemPromptBytes+1024)) {
		t.Fatal("pi uses file-backed system prompt and must support large prompts")
	}
	if SupportsNativeSystemPrompt(tools.Codex, "stable prefix") || SupportsNativeSystemPrompt(tools.Antigravity, "stable prefix") {
		t.Fatal("tools without verified system prompt channel must return false")
	}
	if SupportsNativeSystemPrompt(tools.ClaudeCode, "   ") {
		t.Fatal("blank system prompt must return false")
	}

	claudeArgs, err := claudeAdapter{}.command(Request{
		Dir: "/tmp", SystemPrompt: "SYSTEM_PREFIX", ExtraArgs: []string{"--max-turns", "4"},
	}, "sid-1", true, "claude")
	if err != nil {
		t.Fatal(err)
	}
	joinedClaude := strings.Join(claudeArgs, " ")
	if !strings.Contains(joinedClaude, "--resume sid-1") || !strings.Contains(joinedClaude, "--append-system-prompt SYSTEM_PREFIX --max-turns 4") {
		t.Fatalf("unexpected claude args: %v", claudeArgs)
	}

	piInlineArgs, err := piAdapter{}.command(Request{Dir: "/tmp", SystemPrompt: "PI_PREFIX"}, "sid-2", false, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(piInlineArgs, " "), "--append-system-prompt PI_PREFIX") {
		t.Fatalf("unexpected pi inline args: %v", piInlineArgs)
	}

	piFileArgs, err := piAdapter{}.command(Request{
		Dir: "/tmp", SystemPrompt: "PI_PREFIX", systemPromptFile: "/tmp/pi-sys.md",
	}, "sid-2", true, "pi")
	if err != nil {
		t.Fatal(err)
	}
	joinedPi := strings.Join(piFileArgs, " ")
	if !strings.Contains(joinedPi, "--session sid-2") || !strings.Contains(joinedPi, "--append-system-prompt /tmp/pi-sys.md") {
		t.Fatalf("unexpected pi file args: %v", piFileArgs)
	}
}

func TestPiStartWritesAndCleansSystemPromptFile(t *testing.T) {
	dir := t.TempDir()
	mcpDir := filepath.Join(dir, "mcp")
	logDir := filepath.Join(dir, "logs")
	workDir := filepath.Join(dir, "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	capturedPath := filepath.Join(dir, "captured-prompt.txt")
	capturedArgFile := filepath.Join(dir, "captured-arg.txt")
	fakePi := filepath.Join(dir, "fake-pi.sh")
	script := `#!/bin/sh
sysfile=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--append-system-prompt" ]; then
    shift
    sysfile="$1"
  fi
  shift
done
printf "%s" "$sysfile" > "` + capturedArgFile + `"
if [ -f "$sysfile" ]; then
  cat "$sysfile" > "` + capturedPath + `"
fi
printf '{"type":"agent_settled"}\n'
`
	if err := os.WriteFile(fakePi, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry(nil)
	run, err := reg.Start(context.Background(), tools.Pi, Request{
		Binary:       fakePi,
		Dir:          workDir,
		McpDir:       mcpDir,
		SystemPrompt: "PI_NATIVE_SYSTEM_PROMPT",
		Prompt:       "turn input",
	}, logDir)
	if err != nil {
		t.Fatalf("start fake pi: %v", err)
	}
	if err := run.Wait(); err != nil {
		t.Fatalf("wait fake pi: %v", err)
	}
	gotBody, err := os.ReadFile(capturedPath)
	if err != nil {
		t.Fatalf("read captured system prompt: %v", err)
	}
	if string(gotBody) != "PI_NATIVE_SYSTEM_PROMPT" {
		t.Fatalf("captured system prompt = %q, want PI_NATIVE_SYSTEM_PROMPT", string(gotBody))
	}
	argPathBytes, err := os.ReadFile(capturedArgFile)
	if err != nil {
		t.Fatalf("read captured arg path: %v", err)
	}
	if _, err := os.Stat(strings.TrimSpace(string(argPathBytes))); !os.IsNotExist(err) {
		t.Fatalf("temporary system prompt file %q should be cleaned up on exit", string(argPathBytes))
	}
}

// TestPiPreflightRejectsTooLongWorkdir verifies a deep data dir is rejected before launch with a deterministic reason; otherwise Pi encodes the absolute cwd into an overlong session directory name and hits ENAMETOOLONG.
func TestPiPreflightRejectsTooLongWorkdir(t *testing.T) {
	adapter := piAdapter{}
	short := Request{Dir: "/Users/tester/.t22/workspaces/ws/topics/t/agents/a"}
	if err := adapter.preflight(short); err != nil {
		t.Fatalf("short workdir must pass preflight: %v", err)
	}
	long := Request{Dir: "/Users/developer/podgents-runtime-workspaces/organization-alpha/project-83f6b19ac85f/task-571284aaffa8/" +
		"workdir/runtime-pool/daemon-host-01/workspaces/ec99c751-7729-420c-9479-335457a3f4d5/" +
		"topics/59878e4f-2962-412d-b23f-06193ae668f0/agents/56ccacbf-68bd-4ff1-9130-0c34b202a0d6"}
	err := adapter.preflight(long)
	if !errors.Is(err, ErrWorkdirTooLong) {
		t.Fatalf("deep workdir must report ErrWorkdirTooLong, got %v", err)
	}
	if !strings.Contains(err.Error(), "255") || !strings.Contains(err.Error(), "shorten") {
		t.Fatalf("error must be actionable, got %q", err.Error())
	}
}

func TestPiSessionDirNameMatchesObservedLayout(t *testing.T) {
	cwd := "/Users/developer/.podgents/workspaces/ec99c751-7729-420c-9479-335457a3f4d5"
	want := "--Users-developer-.podgents-workspaces-ec99c751-7729-420c-9479-335457a3f4d5--"
	if got := piSessionDirName(cwd); got != want {
		t.Fatalf("piSessionDirName = %q, want %q", got, want)
	}
}

// TestAdaptersRenderMcpInjection verifies real injection flags for all three tools:
// only this run's servers appear, and secrets appear only as variable names/placeholders, never in argv.
func TestAdaptersRenderMcpInjection(t *testing.T) {
	servers, err := ResolveMcp(mcpBindings())
	if err != nil {
		t.Fatal(err)
	}
	secret := "first-secret"
	req := Request{
		Prompt: "hi", Dir: "/tmp/work", Model: "m", Mcp: servers,
		mcpFile: "/tmp/work/.podgents-mcp.json",
	}

	claudeArgs, err := claudeAdapter{}.command(req, "session-1", false, "claude")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(claudeArgs, " ")
	for _, want := range []string{
		"--mcp-config /tmp/work/.podgents-mcp.json", "--strict-mcp-config",
		"--allowedTools mcp__podgents_docs_11111111", "--allowedTools mcp__podgents_mcp_22222222",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("claude args missing %q: %s", want, joined)
		}
	}

	codexArgs, err := codexAdapter{}.command(req, "", false, "codex")
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(codexArgs, " ")
	for _, want := range []string{
		`mcp_servers.podgents_mcp_22222222.url='http://127.0.0.1:18911/mcp'`,
		`mcp_servers.podgents_mcp_22222222.bearer_token_env_var='PODGENTS_MCP_2_TOKEN'`,
		`mcp_servers.podgents_mcp_22222222.default_tools_approval_mode='approve'`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("codex args missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, " hi") {
		t.Fatalf("codex prompt must travel over JSON-RPC, not argv: %s", joined)
	}
	if strings.Contains(joined, "mcp_servers.podgents_docs_11111111.bearer_token_env_var") {
		t.Fatal("server without secret must not declare a bearer token variable")
	}

	piArgs, err := piAdapter{}.command(req, "session-1", false, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(piArgs, " "), "--approve") {
		t.Fatalf("pi args must trust the project for this run: %v", piArgs)
	}

	for _, args := range [][]string{claudeArgs, codexArgs, piArgs} {
		if strings.Contains(strings.Join(args, " "), secret) {
			t.Fatalf("secret must never appear in argv: %v", args)
		}
	}

	// No MCP bindings must add no flags (no-binding regression).
	plain := Request{Prompt: "hi", Dir: "/tmp/work", Model: "m"}
	claudePlain, err := claudeAdapter{}.command(plain, "s", false, "claude")
	if err != nil {
		t.Fatal(err)
	}
	codexPlain, err := codexAdapter{}.command(plain, "", false, "codex")
	if err != nil {
		t.Fatal(err)
	}
	piPlain, err := piAdapter{}.command(plain, "s", false, "pi")
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{"claude": claudePlain, "codex": codexPlain, "pi": piPlain} {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "--mcp-config") || strings.Contains(joined, "mcp_servers.") ||
			strings.Contains(joined, "--approve") {
			t.Fatalf("%s must not add MCP flags without bindings: %s", name, joined)
		}
	}
}

func TestPiIntermediateTurnDoesNotCompleteRun(t *testing.T) {
	adapter := piAdapter{}
	run := newTestRun()
	// These snippets are taken from real pi --mode rpc output (tool-call turn -> follow-up answer turn).
	lines := []string{
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":""},{"type":"toolCall","id":"call-1","name":"bash","arguments":{"command":"echo N9-BASH-OK"}}],"usage":{"input":100,"output":10,"cacheRead":5,"cacheWrite":0,"totalTokens":115}}}`,
		`{"type":"tool_execution_start","toolCallId":"call-1","toolName":"bash","args":{"command":"echo N9-BASH-OK"}}`,
		`{"type":"tool_execution_end","toolCallId":"call-1","toolName":"bash","result":{"content":[{"type":"text","text":"N9-BASH-OK"}]},"isError":false,"durationMs":9}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"call-1","name":"bash"}],"usage":{"input":100,"output":10,"cacheRead":5,"cacheWrite":0,"totalTokens":115}}}`,
		`{"type":"turn_start"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"N9-BASH-OK"}],"usage":{"input":200,"output":3,"cacheRead":50,"cacheWrite":0,"totalTokens":203}}}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"N9-BASH-OK"}],"usage":{"input":200,"output":3,"cacheRead":50,"cacheWrite":0,"totalTokens":203}}}`,
		`{"type":"agent_end","messages":[{"role":"assistant"}],"willRetry":false}`,
		`{"type":"agent_settled","aborted":false}`,
	}
	completed := 0
	toolStarts := 0
	for _, line := range lines {
		for _, event := range adapter.parse(line, run) {
			switch event.Kind {
			case EventTurnCompleted:
				completed++
			case EventToolStarted:
				toolStarts++
			}
			if event.Kind == EventTurnCompleted && run.Result() == "" {
				t.Fatalf("run completed before the assistant could answer: %+v", event)
			}
		}
	}
	if completed != 1 {
		t.Fatalf("turn.completed = %d, want exactly 1 (intermediate turns must not complete the run)", completed)
	}
	if usage := run.Usage(); usage.OutputTokens != 3 {
		t.Fatalf("usage must keep the last turn's numbers, got %+v", usage)
	}
	if toolStarts != 1 {
		t.Fatalf("tool events = %d, want 1", toolStarts)
	}
	if run.Result() != "N9-BASH-OK" {
		t.Fatalf("result = %q, want the final answer", run.Result())
	}
}

// TestPiSettlementCompletesOnlyOnce verifies repeated completion signals (agent_end/agent_settled) complete the run only once.
func TestPiSettlementCompletesOnlyOnce(t *testing.T) {
	adapter := piAdapter{}
	run := newTestRun()
	sequence := []string{
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"OK"}]}}`,
		`{"type":"agent_end","willRetry":false}`,
		`{"type":"agent_settled","aborted":false}`,
		`{"type":"agent_settled","aborted":false}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"OK"}]}}`,
	}
	completed := 0
	for _, line := range sequence {
		for _, event := range adapter.parse(line, run) {
			if event.Kind == EventTurnCompleted {
				completed++
			}
		}
	}
	if completed != 1 {
		t.Fatalf("turn.completed = %d, want 1", completed)
	}
}

// TestPiReportsProviderErrorAsNotice verifies failures such as provider queue timeouts, which the tool retries automatically,
// are logged as notices rather than run errors; otherwise the UI stays on "thinking" with no clue.
func TestPiReportsProviderErrorAsNotice(t *testing.T) {
	adapter := piAdapter{}
	run := newTestRun()
	events := adapter.parse(`{"type":"message_end","message":{"role":"assistant","content":[],"provider":"magpie","model":"group/kimi","stopReason":"error","errorMessage":"Queue wait timed out","durationMs":642543}}`, run)
	if len(events) != 1 {
		t.Fatalf("expected a single notice, got %+v", events)
	}
	notice := events[0]
	if notice.Kind != EventNotice || notice.Error != "" {
		t.Fatalf("provider error must be a notice, not a run error: %+v", notice)
	}
	for _, want := range []string{"Queue wait timed out", "10m43s", "自动重试"} {
		if !strings.Contains(notice.Text, want) {
			t.Fatalf("notice %q missing %q", notice.Text, want)
		}
	}
	// Normal completion emits no notice, avoiding an extra line of noise on every run.
	if events := adapter.parse(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"OK"}],"stopReason":"stop"}}`, run); len(events) != 1 || events[0].Kind != EventAssistantMessage {
		t.Fatalf("normal message must only produce the assistant text: %+v", events)
	}
}

// TestPiReportsClampedThinkingLevel verifies a notice is logged when the tool clamps the requested thinking level to one the model actually supports;
// otherwise users see only that max was configured while high ran, with no clue.
func TestPiReportsClampedThinkingLevel(t *testing.T) {
	adapter := piAdapter{}
	state := strings.Builder{}
	run := newTestRun()
	if err := adapter.probeStartup(Request{ThinkingLevel: "max"}, run, &state); err != nil {
		t.Fatalf("probeStartup: %v", err)
	}
	if strings.TrimSpace(state.String()) != `{"id":"podgents-state","type":"get_state"}` {
		t.Fatalf("startup probe = %q", strings.TrimSpace(state.String()))
	}

	events := adapter.parse(`{"id":"podgents-state","type":"response","command":"get_state","success":true,"data":{"model":{"id":"group/pro-free"},"thinkingLevel":"high"}}`, run)
	if len(events) != 1 || events[0].Kind != EventNotice {
		t.Fatalf("clamped level must be a notice: %+v", events)
	}
	for _, want := range []string{"max", "high"} {
		if !strings.Contains(events[0].Text, want) {
			t.Fatalf("notice %q missing %q", events[0].Text, want)
		}
	}

	// No notice when the effective level matches the request.
	same := newTestRun()
	if err := adapter.probeStartup(Request{ThinkingLevel: "max"}, same, &state); err != nil {
		t.Fatalf("probeStartup: %v", err)
	}
	if events := adapter.parse(`{"id":"podgents-state","type":"response","command":"get_state","success":true,"data":{"thinkingLevel":"max"}}`, same); len(events) != 0 {
		t.Fatalf("matching level must stay silent: %+v", events)
	}

	// No probe or notice when no thinking level is configured.
	plain := newTestRun()
	quiet := strings.Builder{}
	if err := adapter.probeStartup(Request{}, plain, &quiet); err != nil || quiet.Len() != 0 {
		t.Fatalf("unconfigured level must not probe: %q %v", quiet.String(), err)
	}
}

// TestPiNoToolSingleTurnStillCompletes verifies a run without tool calls still completes once.
func TestPiNoToolSingleTurnStillCompletes(t *testing.T) {
	adapter := piAdapter{}
	run := newTestRun()
	completed := 0
	for _, line := range []string{
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"OK"}]}}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"OK"}]}}`,
		`{"type":"agent_end","willRetry":false}`,
		`{"type":"agent_settled","aborted":false}`,
	} {
		for _, event := range adapter.parse(line, run) {
			if event.Kind == EventTurnCompleted {
				completed++
			}
		}
	}
	if completed != 1 {
		t.Fatalf("turn.completed = %d, want 1", completed)
	}
	if run.Result() != "OK" {
		t.Fatalf("result = %q", run.Result())
	}
}

// TestPiAbortedSettlementReportsFailure verifies a tool-side abort is not reported as success.
func TestPiAbortedSettlementReportsFailure(t *testing.T) {
	adapter := piAdapter{}
	run := newTestRun()
	events := adapter.parse(`{"type":"agent_settled","aborted":true}`, run)
	var sawError, sawCompleted bool
	for _, event := range events {
		if event.Kind == EventError {
			sawError = true
		}
		if event.Kind == EventTurnCompleted {
			sawCompleted = true
		}
	}
	if !sawError || !sawCompleted {
		t.Fatalf("aborted settlement must report error and finish the run: %+v", events)
	}
	run.mu.Lock()
	failure := run.state.failure
	run.mu.Unlock()
	if !strings.Contains(failure, "aborted") {
		t.Fatalf("aborted run must keep a failure, got %q", failure)
	}
}

// TestRegistryUsesToolDiscovery verifies execution and probing share the same discovery logic:
// tools installed in ~/.local/bin are not reported as missing.
func TestRegistryUsesToolDiscovery(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(binDir, "pi")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")

	registry := NewRegistry(nil)
	registry.lookPath = (&tools.PathResolver{Home: home, Shell: "/usr/bin/false", LookPathDirect: exec.LookPath}).LookPath
	got, err := registry.Binary(tools.Pi)
	if err != nil {
		t.Fatalf("registry must resolve a tool outside the process PATH: %v", err)
	}
	if got != binary {
		t.Fatalf("Binary = %q, want %q", got, binary)
	}
}

func TestRuntimeSkillFlags(t *testing.T) {
	dir := t.TempDir()
	enabled := filepath.Join(dir, "review")
	workspaceSkills := filepath.Join(dir, "workspace-skills")
	for _, skill := range []string{enabled, filepath.Join(workspaceSkills, "release")} {
		if err := os.MkdirAll(skill, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: test\n---\n"), 0o600); err != nil {
			t.Fatalf("write skill: %v", err)
		}
	}
	missing := filepath.Join(dir, "gone")

	t.Run("pi uses no-skills and explicit paths", func(t *testing.T) {
		args, err := piAdapter{}.command(Request{
			Dir:       "/tmp",
			SkillsDir: workspaceSkills,
			RuntimeSkills: []RuntimeSkillToggle{
				{Name: "review", Path: enabled, Enabled: true},
				{Name: "missing", Path: missing, Enabled: true},
				{Name: "off", Path: filepath.Join(dir, "off"), Enabled: false},
			},
		}, "sid", false, "pi")
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "--no-skills") {
			t.Fatalf("missing --no-skills: %s", joined)
		}
		if strings.Count(joined, "--skill") != 2 || !strings.Contains(joined, enabled) ||
			!strings.Contains(joined, filepath.Join(workspaceSkills, "release")) {
			t.Fatalf("enabled runtime skills and workspace skills must load: %s", joined)
		}
		if strings.Contains(joined, "missing") || strings.Contains(joined, "off") {
			t.Fatalf("disabled or missing path leaked: %s", joined)
		}
	})

	t.Run("pi keeps defaults without toggles", func(t *testing.T) {
		args, err := piAdapter{}.command(Request{Dir: "/tmp"}, "sid", false, "pi")
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if strings.Contains(strings.Join(args, " "), "no-skills") {
			t.Fatalf("defaults must not disable discovery: %v", args)
		}
	})

	t.Run("pi skips user directories when the run is isolated", func(t *testing.T) {
		args, err := piAdapter{}.command(Request{
			Dir:          "/tmp",
			SkillsDir:    workspaceSkills,
			NoUserSkills: true,
		}, "sid", false, "pi")
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "--no-skills") {
			t.Fatalf("isolated run must disable discovery: %s", joined)
		}
		if !strings.Contains(joined, filepath.Join(workspaceSkills, "release")) {
			t.Fatalf("workspace skills must still load: %s", joined)
		}
	})

	t.Run("claude passes a per-run settings file only when something is off", func(t *testing.T) {
		args, _ := claudeAdapter{}.command(Request{
			Dir:               "/tmp",
			RuntimeSkills:     []RuntimeSkillToggle{{Name: "a", Path: "/a", Enabled: false}},
			skillSettingsFile: "/run/claude-skills.json",
		}, "sid", false, "claude")
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "--settings /run/claude-skills.json") {
			t.Fatalf("off skills must be disabled through --settings: %v", args)
		}
		if strings.Contains(joined, "--disable-slash-commands") {
			t.Fatalf("coarse flag disables workspace skills too: %v", args)
		}
		args, _ = claudeAdapter{}.command(Request{Dir: "/tmp"}, "sid", false, "claude")
		if strings.Contains(strings.Join(args, " "), "--settings") {
			t.Fatalf("no toggles must not add a settings file: %v", args)
		}
	})

	t.Run("codex passes skills.config only for disabled skills", func(t *testing.T) {
		args, err := codexAdapter{}.command(Request{
			Dir: "/tmp",
			RuntimeSkills: []RuntimeSkillToggle{
				{Name: "on", Path: enabled, Enabled: true},
				{Name: "off", Path: filepath.Join(dir, "off"), Enabled: false},
			},
		}, "sid", false, "codex")
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "skills.config=[{path=") || !strings.Contains(joined, "enabled=false") {
			t.Fatalf("disabled skill must be turned off through skills.config: %v", args)
		}
		if strings.Contains(joined, enabled) {
			t.Fatalf("enabled skill must not appear in the override: %v", args)
		}
		if !strings.Contains(joined, filepath.Join(dir, "off")+string(filepath.Separator)+"SKILL.md") {
			t.Fatalf("config selector must point at SKILL.md: %v", args)
		}
		args, _ = codexAdapter{}.command(Request{Dir: "/tmp"}, "sid", false, "codex")
		if strings.Contains(strings.Join(args, " "), "skills.config") {
			t.Fatalf("no toggles must not add an override: %v", args)
		}
	})
}

func TestRunnerInheritsUserShellPathUnderMinimalGUIEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX login shell test")
	}
	home := t.TempDir()
	workDir := t.TempDir()
	logDir := t.TempDir()
	shimDir := filepath.Join(home, "data", "bin")
	cliDir := filepath.Join(home, "app", "runtime", "bin")
	shellBinDir := filepath.Join(home, "fake-homebrew", "bin")
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli", "bin")
	for _, dir := range []string{shimDir, cliDir, shellBinDir, agyDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	fakeNode := filepath.Join(shellBinDir, "node")
	if err := os.WriteFile(fakeNode, []byte("#!/bin/sh\necho 'v24.7.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeShell := filepath.Join(home, "fake-shell")
	shellScript := "#!/bin/sh\nprintf '\\n__PODGENTS_PATH_BEGIN__%s__PODGENTS_PATH_END__\\n' '" + shellBinDir + ":/usr/bin:/bin'\n"
	if err := os.WriteFile(fakeShell, []byte(shellScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Fake executor script simulating a tool (e.g. agy) that needs `node` from the user's shell PATH.
	capturedPathFile := filepath.Join(home, "captured-path.txt")
	capturedNodeFile := filepath.Join(home, "captured-node.txt")
	fakeTool := filepath.Join(agyDir, "fake-tool")
	toolScript := "#!/bin/sh\n" +
		"printf '%s' \"$PATH\" > '" + capturedPathFile + "'\n" +
		"node -v > '" + capturedNodeFile + "'\n" +
		"echo 'ok'\n"
	if err := os.WriteFile(fakeTool, []byte(toolScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate a minimal macOS/Linux GUI process environment with duplicated runtime/bin.
	t.Setenv("PATH", cliDir+":/usr/bin:/bin:/usr/sbin:/sbin")
	resolver := &tools.PathResolver{Home: home, Shell: fakeShell, Timeout: 2 * time.Second, LookPathDirect: exec.LookPath}
	registry := NewRegistry(map[tools.Tool]string{tools.TraeCLI: fakeTool})
	registry.SetLookPath(resolver.LookPath)
	registry.SetPathResolver(resolver)

	run, err := registry.Start(context.Background(), tools.TraeCLI, Request{
		Dir:     workDir,
		Prompt:  "check path",
		ShimDir: shimDir,
		CLIDir:  cliDir,
	}, logDir)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	for range run.Events() {
	}
	if err := run.Wait(); err != nil {
		t.Fatalf("tool run failed (node likely not found on PATH): %v", err)
	}

	gotNode, err := os.ReadFile(capturedNodeFile)
	if err != nil {
		t.Fatalf("read captured node output: %v", err)
	}
	if strings.TrimSpace(string(gotNode)) != "v24.7.0" {
		t.Fatalf("node -v = %q, want v24.7.0", strings.TrimSpace(string(gotNode)))
	}

	gotPathRaw, err := os.ReadFile(capturedPathFile)
	if err != nil {
		t.Fatalf("read captured PATH: %v", err)
	}
	parts := filepath.SplitList(string(gotPathRaw))
	if len(parts) < 4 || parts[0] != shimDir || parts[1] != cliDir || parts[2] != agyDir || parts[3] != shellBinDir {
		t.Fatalf("child PATH ordering mismatch: %v", parts)
	}
	if runtime.GOOS == "darwin" && !slices.Contains(parts, "/opt/homebrew/bin") {
		t.Fatalf("child PATH missing /opt/homebrew/bin fallback on darwin: %v", parts)
	}
	if !slices.Contains(parts, "/usr/local/bin") {
		t.Fatalf("child PATH missing /usr/local/bin fallback: %v", parts)
	}
	seen := map[string]bool{}
	for _, entry := range parts {
		if seen[entry] {
			t.Fatalf("child PATH contains duplicate entry %q: %v", entry, parts)
		}
		seen[entry] = true
	}
}

func TestScanLinesDrainedContinuesAfterOversizedLine(t *testing.T) {
	oversized := strings.Repeat("x", 128*1024)
	input := "before\n" + oversized + "\n" + `{"type":"agent_settled","aborted":false}` + "\r\ntrailing"
	type item struct {
		line      string
		truncated bool
	}
	var got []item
	scanLinesDrained(strings.NewReader(input), 1024, func(line string, truncated bool) {
		got = append(got, item{line: line, truncated: truncated})
	})
	if len(got) != 4 {
		t.Fatalf("got %d lines, want 4: %+v", len(got), got)
	}
	if got[0].truncated || got[0].line != "before" {
		t.Fatalf("line 0 = %+v", got[0])
	}
	if !got[1].truncated || len(got[1].line) != 1024 {
		t.Fatalf("line 1 expected truncated len 1024, got truncated=%v len=%d", got[1].truncated, len(got[1].line))
	}
	if got[2].truncated || got[2].line != `{"type":"agent_settled","aborted":false}` {
		t.Fatalf("line 2 = %+v", got[2])
	}
	if got[3].truncated || got[3].line != "trailing" {
		t.Fatalf("line 3 = %+v", got[3])
	}

	// Verify Run.consume continues past an >16 MiB stdout line and still emits agent_settled completion.
	bigAgentEnd := `{"type":"agent_end","messages":"` + strings.Repeat("a", maxStdoutLineBytes+1024) + `"}`
	stream := bigAgentEnd + "\n" + `{"type":"agent_settled","aborted":false}` + "\n"
	run := newTestRun()
	run.queue = newEventQueue()
	run.consume(strings.NewReader(stream), piAdapter{})
	run.queue.close()
	var sawCompleted bool
	for ev := range run.queue.out {
		if ev.Kind == EventTurnCompleted && ev.RawType == "agent_settled" {
			sawCompleted = true
		}
	}
	if !sawCompleted {
		t.Fatal("expected EventTurnCompleted from agent_settled after draining oversized agent_end line")
	}
}
