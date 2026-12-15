package tools

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestParseCodexModelCatalog verifies Codex catalog maps thinking levels and fast tier from reported values.
func TestParseCodexModelCatalog(t *testing.T) {
	output := `{"models":[
		{"slug":"gpt-5.6-sol","display_name":"GPT-5.6 Sol",
		 "default_reasoning_level":"xhigh",
		 "supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"xhigh"}],
		 "service_tiers":[{"id":"priority","name":"Fast"}],
		 "visibility":"list"},
		{"slug":"plain-model","display_name":"plain-model",
		 "supported_reasoning_levels":[],"service_tiers":[],"visibility":"list"},
		{"slug":"hidden-model","display_name":"hidden","visibility":"hidden"}
	]}`
	models := parseCodexModelCatalog(output)
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}
	first := models[0]
	if first.ID != "gpt-5.6-sol" || first.Label != "GPT-5.6 Sol" {
		t.Fatalf("first model = %+v", first)
	}
	if strings.Join(first.ThinkingLevels, ",") != "low,medium,xhigh" {
		t.Fatalf("thinking levels = %v", first.ThinkingLevels)
	}
	if first.DefaultThinkingLevel != "xhigh" {
		t.Fatalf("default thinking level = %q", first.DefaultThinkingLevel)
	}
	if first.FastTier != "priority" {
		t.Fatalf("fast tier = %q, want priority", first.FastTier)
	}
	if models[1].Label != "" || len(models[1].ThinkingLevels) != 0 || models[1].FastTier != "" {
		t.Fatalf("model without options must stay bare: %+v", models[1])
	}
}

func TestParseCodexModelCatalogRejectsGarbage(t *testing.T) {
	if models := parseCodexModelCatalog("models: not json"); models != nil {
		t.Fatalf("unexpected models: %+v", models)
	}
}

// TestParsePiModelList verifies Pi table: IDs are provider/model; the table has no levels, so none are reported.
func TestParsePiModelList(t *testing.T) {
	output := "provider       model        context  max-out  thinking  images\n" +
		"openai         gpt-5         400K     128K     yes       yes\n" +
		"kimi           kimi-k2       131K     98.3K    no        yes\n"
	models := parsePiModelList(output)
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}
	if models[0].ID != "openai/gpt-5" || models[0].Label != "" {
		t.Fatalf("first model = %+v", models[0])
	}
	if models[1].ID != "kimi/kimi-k2" {
		t.Fatalf("second model = %+v", models[1])
	}
	for _, model := range models {
		if len(model.ThinkingLevels) != 0 {
			t.Fatalf("table cannot prove per-model levels: %+v", model)
		}
	}
}

// TestParsePiRPCModelCatalog verifies RPC catalog maps levels via thinkingLevelMap to supported levels.
func TestParsePiRPCModelCatalog(t *testing.T) {
	output := `{"type":"session","thinkingLevel":"high"}
` +
		`{"id":"podgents-models","type":"response","command":"get_available_models","success":true,"data":{"models":[` +
		`{"id":"group/pro-free","provider":"magpie","reasoning":true,"thinkingLevelMap":{"high":"high","low":null,"max":null,"medium":null,"minimal":null,"off":null,"xhigh":null}},` +
		`{"id":"sub-deepseek/deepseek-flash","provider":"magpie","reasoning":true,"thinkingLevelMap":{"high":"high","low":"low","max":"max","medium":null,"minimal":null,"off":null,"xhigh":null}},` +
		`{"id":"gpt-5.6-sol","provider":"codex-custom","reasoning":true},` +
		`{"id":"kimi-k2","provider":"sub-kimi","reasoning":false}` +
		`]}}`
	models, ok := parsePiRPCModelCatalog(output)
	if !ok {
		t.Fatal("response must be recognized")
	}
	if len(models) != 4 {
		t.Fatalf("models = %+v", models)
	}
	levels := map[string]string{}
	for _, model := range models {
		levels[model.ID] = strings.Join(model.ThinkingLevels, ",")
	}
	// Only high is mapped: lower levels and max must not appear.
	if got := levels["magpie/group/pro-free"]; got != "high" {
		t.Fatalf("group/pro-free levels = %q", got)
	}
	// max is explicitly mapped: it must be available, while null-mapped levels must not appear.
	if got := levels["magpie/sub-deepseek/deepseek-flash"]; got != "low,high,max" {
		t.Fatalf("deepseek-flash levels = %q", got)
	}
	// Reasoning models without a map stop at high and do not gain xhigh/max.
	if got := levels["codex-custom/gpt-5.6-sol"]; got != "off,minimal,low,medium,high" {
		t.Fatalf("gpt-5.6-sol levels = %q", got)
	}
	if got := levels["sub-kimi/kimi-k2"]; got != "" {
		t.Fatalf("non-reasoning model must have no levels: %q", got)
	}
}

func TestParsePiRPCModelCatalogRejectsMissingResponse(t *testing.T) {
	if models, ok := parsePiRPCModelCatalog(`{"type":"error","error":"Unknown command"}`); ok || models != nil {
		t.Fatalf("unexpected catalog: %+v", models)
	}
}

// TestParseClaudeModelCatalog verifies Claude exposes only aliases and thinking levels listed in help.
func TestParseClaudeModelCatalog(t *testing.T) {
	help := "  --effort <level>                      Effort level for the current session\n" +
		"                                        (low, medium, high, xhigh, max)\n" +
		"  --model <model>                       Model for the current session. Provide\n" +
		"                                        an alias for the latest model (e.g.\n" +
		"                                        'fable', 'opus', or 'sonnet') or a\n" +
		"                                        model's full name (e.g.\n" +
		"                                        'claude-fable-5').\n" +
		"  --name <name>                         Set a display name\n"
	models := parseClaudeModelCatalog(help)
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	if strings.Join(ids, ",") != "fable,opus,sonnet,claude-fable-5" {
		t.Fatalf("ids = %v", ids)
	}
	if strings.Join(models[0].ThinkingLevels, ",") != "low,medium,high,xhigh,max" {
		t.Fatalf("thinking levels = %v", models[0].ThinkingLevels)
	}
	if models[0].FastTier != "" {
		t.Fatalf("claude help advertises no fast tier: %+v", models[0])
	}
}

// TestDiscoverModelsReadsToolOutput verifies discovery uses the tool's own command and stays empty on failure.
func TestDiscoverModelsReadsToolOutput(t *testing.T) {
	detector := New(nil, nil, time.Second)
	calls := make([]string, 0, 1)
	detector.Run = func(_ context.Context, binary string, args ...string) (string, error) {
		calls = append(calls, binary+" "+strings.Join(args, " "))
		if strings.Contains(strings.Join(args, " "), "debug models") {
			return `{"models":[{"slug":"m1","supported_reasoning_levels":[{"effort":"low"}]}]}`, nil
		}
		return "", exec.ErrNotFound
	}

	models := detector.discoverModels(context.Background(), Codex, "/opt/fake/codex", "")
	if len(models) != 1 || models[0].ID != "m1" {
		t.Fatalf("models = %+v", models)
	}
	if !strings.Contains(calls[0], "debug models") {
		t.Fatalf("codex catalog must come from `codex debug models`: %v", calls)
	}

	// Discovery failure leaves the catalog empty so the UI falls back to free-form input.
	failing := New(nil, nil, time.Second)
	failing.Run = func(_ context.Context, _ string, _ ...string) (string, error) { return "", exec.ErrNotFound }
	if models := failing.discoverModels(context.Background(), Codex, "/opt/fake/codex", ""); models != nil {
		t.Fatalf("failed discovery must stay empty: %+v", models)
	}
}

// TestDiscoverPiModelsUsesRPC verifies Pi discovery uses the tool's RPC catalog, not guessed levels from the table.
func TestDiscoverPiModelsUsesRPC(t *testing.T) {
	detector := New(nil, nil, time.Second)
	detector.Run = func(_ context.Context, _ string, _ ...string) (string, error) {
		t.Fatal("table must not be read when RPC answers")
		return "", nil
	}
	var gotArgs []string
	detector.RunRPC = func(_ context.Context, _ string, args, requests, waitFor []string) (string, error) {
		gotArgs = args
		if len(requests) != 1 || !strings.Contains(requests[0], "get_available_models") {
			t.Fatalf("requests = %v", requests)
		}
		if len(waitFor) != 1 {
			t.Fatalf("waitFor = %v", waitFor)
		}
		return `{"id":"podgents-models","type":"response","command":"get_available_models","success":true,"data":{"models":[{"id":"group/pro-free","provider":"magpie","reasoning":true,"thinkingLevelMap":{"high":"high","max":null}}]}}`, nil
	}
	models := detector.discoverModels(context.Background(), Pi, "/opt/fake/pi", "")
	if strings.Join(gotArgs, " ") != "--mode rpc" {
		t.Fatalf("rpc args = %v", gotArgs)
	}
	// Missing keys use pi's default availability; max mapped to null must not appear.
	if len(models) != 1 || models[0].ID != "magpie/group/pro-free" || strings.Join(models[0].ThinkingLevels, ",") != "off,minimal,low,medium,high" {
		t.Fatalf("models = %+v", models)
	}
}

// TestDiscoverPiModelsFallsBackWithoutGuessing verifies RPC failure falls back to the model list without adding levels.
func TestDiscoverPiModelsFallsBackWithoutGuessing(t *testing.T) {
	detector := New(nil, nil, time.Second)
	detector.RunRPC = func(_ context.Context, _ string, _, _, _ []string) (string, error) {
		return "", errors.New("Unknown command: get_available_models")
	}
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		if strings.Join(args, " ") != "--list-models" {
			t.Fatalf("fallback args = %v", args)
		}
		return "provider       model        context  max-out  thinking  images\n" +
			"openai         gpt-5         400K     128K     yes       yes\n", nil
	}
	models := detector.discoverModels(context.Background(), Pi, "/opt/fake/pi", "")
	if len(models) != 1 || models[0].ID != "openai/gpt-5" {
		t.Fatalf("models = %+v", models)
	}
	if len(models[0].ThinkingLevels) != 0 {
		t.Fatalf("fallback must not fabricate levels: %+v", models[0])
	}
}

// TestParseGeminiModelList verifies Gemini's `--list-models` list yields IDs and display names,
// and drops the duplicate label when the tool prints the ID as the name.
func TestParseGeminiModelList(t *testing.T) {
	output := "Available Gemini Models:\n" +
		"\n" +
		"auto (Auto)\n" +
		"  Description:   Let Gemini CLI decide the best model for the task\n" +
		"  Context limit: 1,048,576 input tokens / 8,192 output tokens\n" +
		"\n" +
		"gemini-3.5-flash (gemini-3.5-flash)\n" +
		"  Context limit: 1,048,576 input tokens / 8,192 output tokens\n"
	models := parseGeminiModelList(output)
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}
	if models[0].ID != "auto" || models[0].Label != "Auto" {
		t.Fatalf("first model = %+v", models[0])
	}
	if models[1].ID != "gemini-3.5-flash" || models[1].Label != "" {
		t.Fatalf("label equal to the ID must be dropped: %+v", models[1])
	}
	if len(models[0].ThinkingLevels) != 0 {
		t.Fatalf("gemini list reports no thinking levels: %+v", models[0])
	}
}

// TestDiscoverGeminiModelsReadsListModels verifies Gemini discovery comes from its own list command.
func TestDiscoverGeminiModelsReadsListModels(t *testing.T) {
	detector := New(nil, nil, time.Second)
	var called string
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		called = strings.Join(args, " ")
		return "Available Gemini Models:\n\nauto (Auto)\n", nil
	}
	models := detector.discoverModels(context.Background(), Gemini, "/opt/fake/gemini", "")
	if called != "--list-models" {
		t.Fatalf("gemini catalog must come from `gemini --list-models`: %q", called)
	}
	if len(models) != 1 || models[0].ID != "auto" {
		t.Fatalf("models = %+v", models)
	}
}

func TestParseAntigravityModelList(t *testing.T) {
	// Real agy models output uses tab separation in pipes and carriage-return spinner + multi-space in TTYs.
	raw := "Fetching available models...\n" +
		"gemini-4-neon-high\tGemini 4 Neon (High)\n" +
		"\r⠋ Fetching available models...\r⠙ Fetching available models...\rclaude-opus-5-5-high            Claude Opus 5.5 (High)\n" +
		"gemini-4-neon-high\tGemini 4 Neon (High)\n" +
		"Failed to start: ignored error line\n"
	models := parseAntigravityModelList(raw)
	if len(models) != 2 {
		t.Fatalf("expected 2 deduplicated models, got %+v", models)
	}
	if models[0].ID != "gemini-4-neon-high" || models[0].Label != "Gemini 4 Neon (High)" {
		t.Fatalf("models[0] = %+v", models[0])
	}
	if models[1].ID != "claude-opus-5-5-high" || models[1].Label != "Claude Opus 5.5 (High)" {
		t.Fatalf("models[1] = %+v", models[1])
	}
}

func TestDiscoverACPModelsViaSessionNew(t *testing.T) {
	detector := New(nil, nil, time.Second)
	var calledArgs []string
	detector.RunRPC = func(_ context.Context, _ string, args, requests, waitFor []string) (string, error) {
		calledArgs = args
		if len(requests) != 2 || len(waitFor) != 2 {
			t.Fatalf("unexpected RPC handshake: req=%d wait=%d", len(requests), len(waitFor))
		}
		return strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s1","models":{"availableModels":[{"modelId":"kimi-k2","name":"Kimi K2"},{"modelId":"kimi-k2-fast","name":"kimi-k2-fast"}]}}}`,
		}, "\n"), nil
	}
	models := detector.discoverModels(context.Background(), Kimi, "/opt/fake/kimi", "")
	if strings.Join(calledArgs, " ") != "acp" {
		t.Fatalf("expected kimi launch args [acp], got %v", calledArgs)
	}
	if len(models) != 2 || models[0].ID != "kimi-k2" || models[0].Label != "Kimi K2" || models[1].Label != "" {
		t.Fatalf("models = %+v", models)
	}
}

func TestDiscoverACPModelsViaConfigOptions(t *testing.T) {
	detector := New(nil, nil, time.Second)
	detector.RunRPC = func(_ context.Context, _ string, _, _, _ []string) (string, error) {
		return strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s1","configOptions":[{"id":"provider","type":"select","currentValue":"openrouter","options":[{"value":"openrouter","name":"OpenRouter"}]},{"id":"model","category":"model","type":"select","currentValue":"anthropic/claude-sonnet-4","options":[{"group":"Anthropic","name":"Anthropic","options":[{"value":"anthropic/claude-sonnet-4","name":"Claude Sonnet 4"}]}]},{"id":"thinking_effort","category":"thought_level","type":"select","currentValue":"medium","options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"},{"value":"high","name":"High"}]}]}}`,
		}, "\n"), nil
	}
	models := detector.discoverModels(context.Background(), Kimi, "/opt/fake/kimi", "")
	if len(models) != 1 || models[0].ID != "anthropic/claude-sonnet-4" || models[0].Label != "Claude Sonnet 4" {
		t.Fatalf("models = %+v", models)
	}
	if strings.Join(models[0].ThinkingLevels, ",") != "low,medium,high" || models[0].DefaultThinkingLevel != "medium" {
		t.Fatalf("thinking levels not attached from configOptions: %+v", models[0])
	}
}

func TestDiscoverCommandCodeModelsFallsBackToListModels(t *testing.T) {
	detector := New(nil, nil, time.Second)
	detector.RunRPC = func(_ context.Context, _ string, _, _, _ []string) (string, error) {
		return strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,
			`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"Not authenticated"}}`,
		}, "\n"), nil
	}
	var called string
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		called = strings.Join(args, " ")
		return strings.Join([]string{
			"Available models  ·  3 models",
			"",
			"Open Source",
			"",
			"deepseek/deepseek-v4-pro                hybrid-attention long-context reasoning",
			"recursive/flint-v1.1:free               FREE open-weight MoE coding model, 2.5B active",
			"",
			"Anthropic",
			"",
			"claude-sonnet-5-5                       best combo of speed & intelligence (default)",
			"",
			`Pass the full id, or just the short name after the last "/":`,
			"cmd --model moonshotai/kimi-k2.5",
			"",
			"Docs:  https://commandcode.ai/docs/reference/cli/models",
			"",
			"Decision models (headless only)",
			"typesafe/jev  typed questions in, probabilities out",
		}, "\n"), nil
	}
	models := detector.discoverModels(context.Background(), CommandCode, "/opt/fake/command-code", "")
	if called != "--no-auto-update --list-models" {
		t.Fatalf("command-code fallback args = %q", called)
	}
	if len(models) != 3 {
		t.Fatalf("expected 3 chat models, got %+v", models)
	}
	wantIDs := []string{"deepseek/deepseek-v4-pro", "recursive/flint-v1.1:free", "claude-sonnet-5-5"}
	for i, id := range wantIDs {
		if models[i].ID != id {
			t.Fatalf("models[%d].ID = %q, want %q", i, models[i].ID, id)
		}
	}
}
