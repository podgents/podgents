package modelcfg

import (
	"testing"
)

func boolPtr(v bool) *bool    { return &v }
func strPtr(v string) *string { return &v }

func TestNormalizeDirectModelConfig(t *testing.T) {
	t.Run("defaults and per-model overrides normalize cleanly", func(t *testing.T) {
		in := DirectModelConfigWrite{
			DefaultRuntimeKind:   "machine",
			DefaultMachineID:     "11111111-1111-1111-1111-111111111111",
			DefaultTool:          "claude-code",
			DefaultThinkingLevel: "high",
			DefaultFastMode:      true,
			Models: []DirectModelPreset{
				{ID: "opus", Label: "Claude Opus 4.6", Model: "claude-opus-4-6"},
				{
					ID:            "gpt",
					Model:         "gpt-5.4",
					Tool:          "codex",
					ThinkingLevel: "xhigh",
					FastMode:      boolPtr(false),
				},
				{
					ID:          "pi-model",
					Label:       "DeepSeek R1",
					Model:       "deepseek-r1",
					RuntimeKind: "official",
					MachineID:   "11111111-1111-1111-1111-111111111111",
					FastMode:    boolPtr(true),
				},
			},
		}
		got, err := normalizeDirectModelConfig(in)
		if err != nil {
			t.Fatalf("normalize failed: %v", err)
		}
		if got.DefaultModelID != "opus" {
			t.Fatalf("DefaultModelID = %q, want opus", got.DefaultModelID)
		}
		if got.Models[1].Label != "gpt-5.4" {
			t.Fatalf("fallback Label = %q, want gpt-5.4", got.Models[1].Label)
		}
		if got.Models[2].MachineID != "" || got.Models[2].Tool != "pi" || (got.Models[2].FastMode != nil && *got.Models[2].FastMode) {
			t.Fatalf("official preset not normalized: %+v", got.Models[2])
		}
	})

	t.Run("rejects unknown default model id", func(t *testing.T) {
		_, err := normalizeDirectModelConfig(DirectModelConfigWrite{
			DefaultRuntimeKind: "official",
			DefaultModelID:     "missing",
			Models:             []DirectModelPreset{{ID: "a", Model: "gpt-5"}},
		})
		if err == nil {
			t.Fatal("expected error for unknown default_model_id")
		}
	})
}

func TestResolveDirectModel(t *testing.T) {
	cfg := DirectModelConfig{
		DefaultRuntimeKind:   "machine",
		DefaultMachineID:     "11111111-1111-1111-1111-111111111111",
		DefaultTool:          "claude-code",
		DefaultThinkingLevel: "high",
		DefaultFastMode:      true,
		DefaultModelID:       "opus",
		Models: []DirectModelPreset{
			{ID: "opus", Label: "Claude Opus 4.6", Model: "claude-opus-4-6"},
			{ID: "gpt", Label: "GPT 5.4", Model: "gpt-5.4", Tool: "codex", ThinkingLevel: "xhigh", FastMode: boolPtr(false)},
			{ID: "official-r1", Label: "DeepSeek R1", Model: "deepseek-r1", RuntimeKind: "official"},
		},
	}

	t.Run("inherits workspace defaults from preset", func(t *testing.T) {
		got, err := ResolveDirectModel(cfg, DirectModelSelection{PresetID: "opus"})
		if err != nil {
			t.Fatalf("resolve failed: %v", err)
		}
		if got.RuntimeKind != "machine" || got.MachineID != cfg.DefaultMachineID || got.Tool != "claude-code" ||
			got.Model != "claude-opus-4-6" || got.ThinkingLevel != "high" || !got.FastMode || got.Label != "Claude Opus 4.6" {
			t.Fatalf("unexpected resolved model: %+v", got)
		}
	})

	t.Run("applies preset and topic overrides cleanly", func(t *testing.T) {
		got, err := ResolveDirectModel(cfg, DirectModelSelection{
			PresetID:      "gpt",
			MachineID:     "22222222-2222-2222-2222-222222222222",
			ThinkingLevel: strPtr(""),
			FastMode:      boolPtr(true),
		})
		if err != nil {
			t.Fatalf("resolve failed: %v", err)
		}
		if got.MachineID != "22222222-2222-2222-2222-222222222222" || got.Tool != "codex" ||
			got.Model != "gpt-5.4" || got.ThinkingLevel != "" || !got.FastMode {
			t.Fatalf("unexpected resolved model: %+v", got)
		}
	})

	t.Run("official preset does not inherit machine default", func(t *testing.T) {
		got, err := ResolveDirectModel(cfg, DirectModelSelection{PresetID: "official-r1"})
		if err != nil {
			t.Fatalf("resolve failed: %v", err)
		}
		if got.RuntimeKind != "official" || got.MachineID != "" || got.Tool != "pi" || got.FastMode {
			t.Fatalf("unexpected official resolved model: %+v", got)
		}
	})

	t.Run("overriding model without label updates label to new model", func(t *testing.T) {
		got, err := ResolveDirectModel(cfg, DirectModelSelection{PresetID: "opus", Model: "claude-sonnet-4-6"})
		if err != nil {
			t.Fatalf("resolve failed: %v", err)
		}
		if got.Label != "claude-sonnet-4-6" {
			t.Fatalf("Label = %q, want claude-sonnet-4-6", got.Label)
		}
	})

	t.Run("unknown preset fails", func(t *testing.T) {
		if _, err := ResolveDirectModel(cfg, DirectModelSelection{PresetID: "nope"}); err == nil {
			t.Fatal("expected error for unknown preset")
		}
	})
}
