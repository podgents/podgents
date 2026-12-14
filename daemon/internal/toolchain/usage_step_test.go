package toolchain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/daemon/internal/tools"
)

func newUsageStepTestRun(tool tools.Tool) *Run {
	return &Run{
		Tool:  tool,
		queue: newEventQueue(),
		state: newRunState(),
	}
}

func TestClaudeMultiStepUsagePreservesInitialAndLiveContextAndTTL(t *testing.T) {
	run := newUsageStepTestRun(tools.ClaudeCode)
	defer run.queue.close()
	adapter := claudeAdapter{}

	// Step 1: cold cache miss writing to 5m bucket with a tool call.
	step1 := `{"type":"assistant","session_id":"s-1","message":{"role":"assistant","content":[{"type":"tool_use","id":"tc-1","name":"Bash","input":{"command":"ls"}}],"usage":{"input_tokens":500,"output_tokens":100,"cache_read_input_tokens":0,"cache_creation_input_tokens":50000,"cache_creation":{"ephemeral_5m_input_tokens":50000,"ephemeral_1h_input_tokens":0}}}}`
	adapter.parse(step1, run)

	// Step 2: warm cache hit inside the same run.
	step2 := `{"type":"assistant","session_id":"s-1","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":200,"output_tokens":150,"cache_read_input_tokens":50500,"cache_creation_input_tokens":4300}}}`
	adapter.parse(step2, run)

	// Terminal result carries cumulative sums across both steps.
	res := `{"type":"result","session_id":"s-1","result":"done","usage":{"input_tokens":700,"output_tokens":250,"cache_read_input_tokens":50500,"cache_creation_input_tokens":54300}}`
	adapter.parse(res, run)

	got := run.Usage()
	if got.InputTokens != 105500 {
		t.Fatalf("cumulative InputTokens = %d, want 105500", got.InputTokens)
	}
	if !got.HasInitialSample || got.InitialInputTokens != 50500 || got.InitialCacheReadTokens != 0 {
		t.Fatalf("initial sample = (has=%v in=%d read=%d), want (true, 50500, 0)",
			got.HasInitialSample, got.InitialInputTokens, got.InitialCacheReadTokens)
	}
	if got.ContextTokens != 55000 {
		t.Fatalf("live ContextTokens = %d, want 55000", got.ContextTokens)
	}
	if got.CacheTTLSeconds != 300 {
		t.Fatalf("CacheTTLSeconds = %d, want 300", got.CacheTTLSeconds)
	}
}

func TestClaudeCacheTTLTierSelection(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int64
	}{
		{
			name: "1h only",
			raw:  `{"input_tokens":100,"output_tokens":20,"cache_creation_input_tokens":12000,"cache_creation":{"ephemeral_1h_input_tokens":12000}}`,
			want: 3600,
		},
		{
			name: "mixed dominated by 1h",
			raw:  `{"input_tokens":100,"output_tokens":20,"cache_creation_input_tokens":15000,"cache_creation":{"ephemeral_1h_input_tokens":12000,"ephemeral_5m_input_tokens":3000}}`,
			want: 3600,
		},
		{
			name: "mixed dominated by 5m",
			raw:  `{"input_tokens":100,"output_tokens":20,"cache_creation_input_tokens":15000,"cache_creation":{"ephemeral_1h_input_tokens":5000,"ephemeral_5m_input_tokens":10000}}`,
			want: 300,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, ok := normalizeClaudeUsage([]byte(tc.raw))
			if !ok {
				t.Fatal("expected usage to parse")
			}
			if u.CacheTTLSeconds != tc.want {
				t.Fatalf("CacheTTLSeconds = %d, want %d", u.CacheTTLSeconds, tc.want)
			}
		})
	}
}

func TestCodexTokenUsageCapturesWindowAndStepBounds(t *testing.T) {
	run := newUsageStepTestRun(tools.Codex)
	defer run.queue.close()
	adapter := codexAdapter{}

	adapter.parse(`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":40000,"outputTokens":200,"cachedInputTokens":38000},"modelContextWindow":400000}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":46000,"outputTokens":300,"cachedInputTokens":40000},"modelContextWindow":400000}}}`, run)

	got := run.Usage()
	if got.ContextWindow != 400000 {
		t.Fatalf("ContextWindow = %d, want 400000", got.ContextWindow)
	}
	if !got.HasInitialSample || got.InitialInputTokens != 40000 || got.InitialCacheReadTokens != 38000 {
		t.Fatalf("initial sample = (has=%v in=%d read=%d), want (true, 40000, 38000)",
			got.HasInitialSample, got.InitialInputTokens, got.InitialCacheReadTokens)
	}
	if got.ContextTokens != 46000 {
		t.Fatalf("ContextTokens = %d, want 46000", got.ContextTokens)
	}
}

func TestOpenCodeAndCopilotMultiStepUsage(t *testing.T) {
	ocRun := newUsageStepTestRun(tools.OpenCode)
	defer ocRun.queue.close()
	oc := opencodeAdapter{tool: tools.OpenCode}
	oc.parse(`{"type":"step_finish","sessionID":"oc-1","part":{"type":"step-finish","tokens":{"input":1000,"output":50,"cache":{"read":0,"write":39000}}}}`, ocRun)
	oc.parse(`{"type":"step_finish","sessionID":"oc-1","part":{"type":"step-finish","tokens":{"input":500,"output":80,"cache":{"read":40000,"write":2500}}}}`, ocRun)
	ocGot := ocRun.Usage()
	if ocGot.InputTokens != 83000 || ocGot.ContextTokens != 43000 || ocGot.InitialInputTokens != 40000 || ocGot.InitialCacheReadTokens != 0 || !ocGot.HasInitialSample {
		t.Fatalf("opencode usage = %+v", ocGot)
	}

	cpRun := newUsageStepTestRun(tools.Copilot)
	defer cpRun.queue.close()
	cp := copilotAdapter{}
	cp.parse(`{"type":"assistant.usage","data":{"inputTokens":2000,"outputTokens":100,"cacheReadTokens":30000,"cacheWriteTokens":0}}`, cpRun)
	cp.parse(`{"type":"assistant.usage","data":{"inputTokens":1500,"outputTokens":120,"cacheReadTokens":32000,"cacheWriteTokens":0}}`, cpRun)
	cpGot := cpRun.Usage()
	if cpGot.InputTokens != 65500 || cpGot.ContextTokens != 33500 || cpGot.InitialInputTokens != 32000 || cpGot.InitialCacheReadTokens != 30000 || !cpGot.HasInitialSample {
		t.Fatalf("copilot usage = %+v", cpGot)
	}
}

func TestACPOccupancyUpdateAndMultiStepAggregateGuard(t *testing.T) {
	// Used/size update records occupancy without fabricating a zero cache-read probe.
	run := newUsageStepTestRun(tools.Gemini)
	defer run.queue.close()
	sess := &acpSession{inflight: map[int64]acpInflightRequest{9: {method: "session/prompt"}}, activePrompts: 1}
	run.setProtocolState(sess)
	adapter := acpAdapter{tool: tools.Gemini}

	adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-1","update":{"sessionUpdate":"tool_call","toolCallId":"t1","name":"shell"}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-1","update":{"sessionUpdate":"usage_update","used":42000,"size":1000000}}}`, run)
	adapter.parse(`{"jsonrpc":"2.0","id":9,"result":{"stopReason":"end_turn","usage":{"inputTokens":120000,"outputTokens":400,"cachedReadTokens":80000}}}`, run)

	got := run.Usage()
	if got.ContextTokens != 42000 || got.ContextWindow != 1000000 {
		t.Fatalf("occupancy = (%d, %d), want (42000, 1000000)", got.ContextTokens, got.ContextWindow)
	}
	if got.HasInitialSample {
		t.Fatalf("expected HasInitialSample=false for multi-step aggregate without per-step usage, got %+v", got)
	}

	// Single-step run without tool calls promotes result.usage to initial/last observation.
	single := newUsageStepTestRun(tools.Gemini)
	defer single.queue.close()
	single.setProtocolState(&acpSession{inflight: map[int64]acpInflightRequest{2: {method: "session/prompt"}}, activePrompts: 1})
	adapter.parse(`{"jsonrpc":"2.0","id":2,"result":{"stopReason":"end_turn","usage":{"inputTokens":2000,"outputTokens":100,"cachedReadTokens":36000}}}`, single)
	sg := single.Usage()
	if !sg.HasInitialSample || sg.InitialInputTokens != 38000 || sg.InitialCacheReadTokens != 36000 || sg.ContextTokens != 38000 {
		t.Fatalf("single-step usage = %+v", sg)
	}
}

func TestParseKimiWireLogUsageCapturesFirstAndLastSteps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wire.jsonl")
	content := `{"message":{"type":"TurnBegin","payload":{}}}
{"message":{"type":"StatusUpdate","payload":{"message_id":"m1","token_usage":{"input_other":1000,"output":50,"input_cache_read":0,"input_cache_creation":40000}}}}
{"message":{"type":"StatusUpdate","payload":{"message_id":"m2","token_usage":{"input_other":800,"output":90,"input_cache_read":41000,"input_cache_creation":2200}}}}
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	u, ok := parseKimiWireLogUsage(path)
	if !ok {
		t.Fatal("expected kimi wire usage")
	}
	if u.InputTokens != 85000 || u.ContextTokens != 44000 || !u.HasInitialSample || u.InitialInputTokens != 41000 || u.InitialCacheReadTokens != 0 {
		t.Fatalf("kimi usage = %+v", u)
	}
}
