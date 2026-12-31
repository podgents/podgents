package modelcfg

import (
	"encoding/json"
	"strings"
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

	t.Run("local workspace defaults and presets clear personal machine id", func(t *testing.T) {
		got, err := normalizeDirectModelConfig(DirectModelConfigWrite{
			DefaultRuntimeKind: "local",
			DefaultMachineID:   "11111111-1111-1111-1111-111111111111",
			Models: []DirectModelPreset{
				{ID: "loc", Model: "qwen3", MachineID: "11111111-1111-1111-1111-111111111111"},
			},
		})
		if err != nil {
			t.Fatalf("normalize failed: %v", err)
		}
		if got.DefaultMachineID != "" || got.Models[0].MachineID != "" {
			t.Fatalf("local runtime should not retain workspace machine id: %+v", got)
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

	t.Run("local preset ignores workspace machine id unless caller specifies one", func(t *testing.T) {
		localCfg := DirectModelConfig{
			DefaultRuntimeKind: "local",
			DefaultMachineID:   "11111111-1111-1111-1111-111111111111",
			DefaultModelID:     "loc",
			Models: []DirectModelPreset{
				{ID: "loc", Label: "Local Pi", Model: "qwen3", MachineID: "11111111-1111-1111-1111-111111111111"},
			},
		}
		got, err := ResolveDirectModel(localCfg, DirectModelSelection{PresetID: "loc"})
		if err != nil {
			t.Fatalf("resolve failed: %v", err)
		}
		if got.MachineID != "" || got.RuntimeKind != "local" || got.Tool != "pi" {
			t.Fatalf("shared local preset must not inherit user machine id: %+v", got)
		}
		explicit, err := ResolveDirectModel(localCfg, DirectModelSelection{
			PresetID:  "loc",
			MachineID: "33333333-3333-3333-3333-333333333333",
		})
		if err != nil {
			t.Fatalf("resolve explicit failed: %v", err)
		}
		if explicit.MachineID != "33333333-3333-3333-3333-333333333333" {
			t.Fatalf("explicit MachineID = %q, want caller device", explicit.MachineID)
		}
	})

	t.Run("unknown preset fails", func(t *testing.T) {
		if _, err := ResolveDirectModel(cfg, DirectModelSelection{PresetID: "nope"}); err == nil {
			t.Fatal("expected error for unknown preset")
		}
	})
}

func TestResolveDirectModelUpdate(t *testing.T) {
	cfg := DirectModelConfig{
		DefaultRuntimeKind:   "machine",
		DefaultMachineID:     "11111111-1111-1111-1111-111111111111",
		DefaultTool:          "claude-code",
		DefaultThinkingLevel: "high",
		DefaultFastMode:      true,
		DefaultModelID:       "opus",
		Models: []DirectModelPreset{
			{ID: "opus", Label: "Claude Opus 4.6", Model: "claude-opus-4-6"},
			{ID: "gpt", Label: "GPT 5.4", Model: "gpt-5.4", Tool: "codex", MachineID: "22222222-2222-2222-2222-222222222222", ThinkingLevel: "xhigh", FastMode: boolPtr(false)},
		},
	}
	current := DirectModelInfo{
		AgentID:       "a-1",
		PresetID:      "gpt",
		Label:         "GPT 5.4",
		RuntimeKind:   "machine",
		MachineID:     "22222222-2222-2222-2222-222222222222",
		Tool:          "codex",
		Model:         "gpt-5.4",
		ThinkingLevel: "xhigh",
		FastMode:      false,
	}

	t.Run("partial thinking update keeps current model, tool and machine", func(t *testing.T) {
		got, err := ResolveDirectModelUpdate(cfg, current, DirectModelSelection{
			ThinkingLevel: strPtr("medium"),
		})
		if err != nil {
			t.Fatalf("update resolve failed: %v", err)
		}
		if got.PresetID != "gpt" || got.Model != "gpt-5.4" || got.Tool != "codex" ||
			got.MachineID != "22222222-2222-2222-2222-222222222222" || got.ThinkingLevel != "medium" || got.FastMode {
			t.Fatalf("partial update drifted to wrong config: %+v", got)
		}
	})

	t.Run("explicit preset switch replaces config cleanly", func(t *testing.T) {
		got, err := ResolveDirectModelUpdate(cfg, current, DirectModelSelection{PresetID: "opus"})
		if err != nil {
			t.Fatalf("switch resolve failed: %v", err)
		}
		if got.PresetID != "opus" || got.Model != "claude-opus-4-6" || got.Tool != "claude-code" || !got.FastMode {
			t.Fatalf("preset switch mismatch: %+v", got)
		}
	})

	t.Run("DirectModelInfo always marshals explicit fast_mode boolean", func(t *testing.T) {
		raw, err := json.Marshal(current)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"fast_mode":false`) {
			t.Fatalf("expected explicit fast_mode:false in JSON, got %s", raw)
		}
	})

	t.Run("DirectModelConfig marshals service_models only when populated", func(t *testing.T) {
		emptyRaw, err := json.Marshal(DirectModelConfig{DefaultRuntimeKind: "machine", Models: []DirectModelPreset{}})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(emptyRaw), `"service_models"`) {
			t.Fatalf("empty service_models should be omitted: %s", emptyRaw)
		}
		populatedRaw, err := json.Marshal(DirectModelConfig{
			DefaultRuntimeKind: "official",
			Models:             []DirectModelPreset{},
			ServiceModels:      []Model{{ID: "deepseek-r1", Name: "DeepSeek R1", Reasoning: true, ThinkingLevels: []string{"low", "high"}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(populatedRaw), `"service_models"`) || !strings.Contains(string(populatedRaw), `"deepseek-r1"`) {
			t.Fatalf("expected service_models in JSON: %s", populatedRaw)
		}
	})

	t.Run("tracks inherited vs explicit thinking and fast_mode flags", func(t *testing.T) {
		inherited, err := ResolveDirectModel(cfg, DirectModelSelection{PresetID: "opus"})
		if err != nil {
			t.Fatal(err)
		}
		if !inherited.ThinkingLevelInherited || !inherited.FastModeInherited {
			t.Fatalf("expected inherited flags true for workspace defaults, got %+v", inherited)
		}

		explicitPreset, err := ResolveDirectModel(cfg, DirectModelSelection{PresetID: "gpt"})
		if err != nil {
			t.Fatal(err)
		}
		if explicitPreset.ThinkingLevelInherited || explicitPreset.FastModeInherited {
			t.Fatalf("expected explicit preset overrides not inherited, got %+v", explicitPreset)
		}

		targetChange, err := ResolveDirectModelUpdate(cfg, DirectModelInfo{
			AgentID: "a-1", PresetID: "opus", Label: "Claude Opus 4.6",
			RuntimeKind: "machine", MachineID: cfg.DefaultMachineID, Tool: "claude-code",
			Model: "claude-opus-4-6", ThinkingLevel: "high", FastMode: true,
		}, DirectModelSelection{Tool: "codex", Model: "gpt-5.4"})
		if err != nil {
			t.Fatal(err)
		}
		if !targetChange.ThinkingLevelInherited || !targetChange.FastModeInherited {
			t.Fatalf("expected carried-over options marked inherited on target switch, got %+v", targetChange)
		}

		explicitUpdate, err := ResolveDirectModelUpdate(cfg, current, DirectModelSelection{
			Tool: "codex", Model: "gpt-5.4", FastMode: boolPtr(true), ThinkingLevel: strPtr("xhigh"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if explicitUpdate.ThinkingLevelInherited || explicitUpdate.FastModeInherited {
			t.Fatalf("expected explicit update overrides not inherited, got %+v", explicitUpdate)
		}
	})
}
