package agent

import (
	"errors"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
)

func catalogTool() machine.Tool {
	return machine.Tool{
		Tool: "codex", Installed: true,
		Models: []machine.ModelOption{
			{
				ID: "gpt-5.6-sol", ThinkingLevels: []string{"low", "medium", "xhigh"},
				DefaultThinkingLevel: "xhigh", FastTier: "priority",
			},
			{ID: "plain-model"},
		},
	}
}

// TestValidateModelOptions verifies thinking level and fast mode are selected only from the reported catalog.
func TestValidateModelOptions(t *testing.T) {
	tool := catalogTool()
	cases := []struct {
		name     string
		model    string
		thinking string
		fast     bool
		reason   string
	}{
		{name: "未设置时不校验", model: "", thinking: "", fast: false},
		{name: "目录内等级通过", model: "gpt-5.6-sol", thinking: "medium", fast: true},
		{name: "目录内快速模式通过", model: "gpt-5.6-sol", fast: true},
		{name: "默认模型不接受思考等级", model: "", thinking: "medium", reason: "model_required"},
		{name: "默认模型不接受快速模式", model: "", fast: true, reason: "model_required"},
		{name: "未上报的模型不能确认支持", model: "custom-model", thinking: "high", reason: "model_not_reported"},
		{name: "未上报的模型不能开快速模式", model: "custom-model", fast: true, reason: "model_not_reported"},
		{name: "目录外的等级被拒", model: "gpt-5.6-sol", thinking: "max", reason: "thinking_level_unsupported"},
		{name: "没有快速档位的模型不能开", model: "plain-model", fast: true, reason: "fast_mode_unsupported"},
	}
	for _, item := range cases {
		err := validateModelOptions(tool, item.model, item.thinking, item.fast)
		if item.reason == "" {
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", item.name, err)
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s: expected rejection", item.name)
		}
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("%s: error must be an APIError: %T", item.name, err)
		}
		if got := apiErr.Details["reason"]; got != item.reason {
			t.Fatalf("%s: reason = %v, want %s", item.name, got, item.reason)
		}
	}
}

// TestResolveModelOptionsFollowsCurrentCatalog verifies options are rechecked against the current catalog before execution and invalid options fall back to defaults.
func TestResolveModelOptionsFollowsCurrentCatalog(t *testing.T) {
	tool := catalogTool()

	level, tier := resolveModelOptions(tool, storedConfig{
		Model: "gpt-5.6-sol", ThinkingLevel: "medium", FastMode: true,
	})
	if level != "medium" || tier != "priority" {
		t.Fatalf("resolve = %q/%q", level, tier)
	}

	// Narrowed catalog: the level is no longer listed and the tier is gone, so fall back to tool defaults.
	level, tier = resolveModelOptions(tool, storedConfig{
		Model: "plain-model", ThinkingLevel: "medium", FastMode: true,
	})
	if level != "" || tier != "" {
		t.Fatalf("narrowed catalog must fall back: %q/%q", level, tier)
	}

	// Also fall back when the model disappears entirely, e.g. after a tool upgrade changes its identifier.
	level, tier = resolveModelOptions(tool, storedConfig{
		Model: "gone-model", ThinkingLevel: "medium", FastMode: true,
	})
	if level != "" || tier != "" {
		t.Fatalf("missing model must fall back: %q/%q", level, tier)
	}
}

// TestClampInheritedDirectModelOptions verifies inherited workspace defaults clear unsupported
// thinking levels and fast mode while preserving supported or explicit options.
func TestClampInheritedDirectModelOptions(t *testing.T) {
	tool := catalogTool()

	// Inherited options unsupported by plain-model are cleared.
	plainSlot := RuntimeSlot{Model: "plain-model", ThinkingLevel: "high", FastMode: true}
	clampInheritedMachineModelOptions(tool, &plainSlot, true, true)
	if plainSlot.ThinkingLevel != "" || plainSlot.FastMode {
		t.Fatalf("unsupported inherited options must be cleared: %+v", plainSlot)
	}

	// Supported inherited options on gpt-5.6-sol are kept intact.
	richSlot := RuntimeSlot{Model: "gpt-5.6-sol", ThinkingLevel: "medium", FastMode: true}
	clampInheritedMachineModelOptions(tool, &richSlot, true, true)
	if richSlot.ThinkingLevel != "medium" || !richSlot.FastMode {
		t.Fatalf("supported inherited options must be kept: %+v", richSlot)
	}

	// Explicit (non-inherited) options are left untouched so validateModelOptions rejects them.
	explicitSlot := RuntimeSlot{Model: "plain-model", ThinkingLevel: "high", FastMode: true}
	clampInheritedMachineModelOptions(tool, &explicitSlot, false, false)
	if explicitSlot.ThinkingLevel != "high" || !explicitSlot.FastMode {
		t.Fatalf("explicit options must not be silently clamped: %+v", explicitSlot)
	}

	// Official model thinking support respects reasoning flag and declared levels.
	nonReasoning := modelcfg.Model{ID: "gpt-4o-mini", Reasoning: false}
	if officialModelSupportsThinking(nonReasoning, "high") {
		t.Fatal("non-reasoning model should not support high thinking")
	}
	if !officialModelSupportsThinking(nonReasoning, "off") {
		t.Fatal("non-reasoning model should allow off thinking")
	}
	reasoning := modelcfg.Model{ID: "deepseek-r1", Reasoning: true, ThinkingLevels: []string{"low", "high"}}
	if !officialModelSupportsThinking(reasoning, "high") || officialModelSupportsThinking(reasoning, "xhigh") {
		t.Fatal("declared thinking_levels mismatch for reasoning model")
	}
}
