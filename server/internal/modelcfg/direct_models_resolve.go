package modelcfg

import (
	"strings"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ResolveDirectModel merges workspace defaults, an optional preset, and per-topic overrides.
func ResolveDirectModel(cfg DirectModelConfig, sel DirectModelSelection) (ResolvedDirectModel, error) {
	presetID := strings.TrimSpace(sel.PresetID)
	selRuntime := strings.TrimSpace(sel.RuntimeKind)
	selMachine := strings.TrimSpace(sel.MachineID)
	selTool := strings.TrimSpace(sel.Tool)
	selModel := strings.TrimSpace(sel.Model)
	selLabel := strings.TrimSpace(sel.Label)

	if presetID == "" && selModel == "" && selTool == "" && selRuntime == "" && selMachine == "" && cfg.DefaultModelID != "" {
		presetID = cfg.DefaultModelID
	}

	var preset *DirectModelPreset
	if presetID != "" {
		for i := range cfg.Models {
			if cfg.Models[i].ID == presetID {
				p := cfg.Models[i]
				preset = &p
				break
			}
		}
		if preset == nil {
			return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "direct_model.preset_id", "reason": "preset_not_found",
			})
		}
	}

	defaultKind := strings.TrimSpace(cfg.DefaultRuntimeKind)
	if defaultKind == "" {
		defaultKind = "machine"
	}
	presetKind := defaultKind
	if preset != nil && preset.RuntimeKind != "" {
		presetKind = preset.RuntimeKind
	}
	runtimeKind := presetKind
	if selRuntime != "" {
		runtimeKind = selRuntime
	}
	if !allowedDirectRuntimeSet[runtimeKind] {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.runtime_kind",
		})
	}

	var machineID string
	switch runtimeKind {
	case "official":
		machineID = ""
	case "local":
		// Shared local presets always resolve to the initiating user's own desktop device
		// unless the caller explicitly specifies a desktop device for this topic.
		machineID = selMachine
	default:
		if selMachine != "" {
			machineID = selMachine
		} else if preset != nil && preset.MachineID != "" && presetKind == runtimeKind {
			machineID = preset.MachineID
		} else if defaultKind == runtimeKind {
			machineID = cfg.DefaultMachineID
		}
	}

	var tool string
	if runtimeKind == "official" || runtimeKind == "local" {
		if selTool != "" && selTool != "pi" {
			tool = selTool
		} else {
			tool = "pi"
		}
	} else {
		if selTool != "" {
			tool = selTool
		} else if preset != nil && preset.Tool != "" && presetKind == runtimeKind {
			tool = preset.Tool
		} else if defaultKind == runtimeKind {
			tool = cfg.DefaultTool
		}
	}

	model := selModel
	if model == "" && preset != nil {
		model = preset.Model
	}
	if model != "" && !directModelIDPattern.MatchString(model) {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.model",
		})
	}

	thinking := cfg.DefaultThinkingLevel
	thinkingInherited := thinking != ""
	if preset != nil && preset.ThinkingLevel != "" {
		thinking = preset.ThinkingLevel
		thinkingInherited = false
	}
	if sel.ThinkingLevel != nil {
		thinking = strings.TrimSpace(*sel.ThinkingLevel)
		thinkingInherited = false
	}
	if utf8.RuneCountInString(thinking) > 32 || hasControlChar(thinking) {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.thinking_level",
		})
	}

	fastMode := cfg.DefaultFastMode
	fastInherited := fastMode
	if preset != nil && preset.FastMode != nil {
		fastMode = *preset.FastMode
		fastInherited = false
	}
	if sel.FastMode != nil {
		fastMode = *sel.FastMode
		fastInherited = false
	}
	if runtimeKind == "official" || runtimeKind == "local" {
		fastMode = false
		fastInherited = false
	}

	label := selLabel
	if label == "" {
		if preset != nil && (selModel == "" || selModel == preset.Model) && preset.Label != "" {
			label = preset.Label
		} else if model != "" {
			label = model
		} else if tool != "" {
			label = tool
		} else {
			label = "Model"
		}
	}
	if utf8.RuneCountInString(label) > 80 {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.label",
		})
	}

	return ResolvedDirectModel{
		PresetID:               presetID,
		Label:                  label,
		RuntimeKind:            runtimeKind,
		MachineID:              machineID,
		Tool:                   tool,
		Model:                  model,
		ThinkingLevel:          thinking,
		FastMode:               fastMode,
		ThinkingLevelInherited: thinkingInherited,
		FastModeInherited:      fastInherited,
	}, nil
}

// ResolveDirectModelUpdate merges partial mid-topic overrides onto the topic's current direct-model
// configuration when no new preset_id is selected, preventing unintended fallback to workspace defaults.
func ResolveDirectModelUpdate(cfg DirectModelConfig, current DirectModelInfo, sel DirectModelSelection) (ResolvedDirectModel, error) {
	if strings.TrimSpace(sel.PresetID) != "" {
		return ResolveDirectModel(cfg, sel)
	}

	selRuntime := strings.TrimSpace(sel.RuntimeKind)
	selMachine := strings.TrimSpace(sel.MachineID)
	selTool := strings.TrimSpace(sel.Tool)
	selModel := strings.TrimSpace(sel.Model)
	selLabel := strings.TrimSpace(sel.Label)

	runtimeKind := strings.TrimSpace(current.RuntimeKind)
	if runtimeKind == "" {
		runtimeKind = "machine"
	}
	if selRuntime != "" {
		runtimeKind = selRuntime
	}
	if !allowedDirectRuntimeSet[runtimeKind] {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.runtime_kind",
		})
	}

	machineID := strings.TrimSpace(current.MachineID)
	switch runtimeKind {
	case "official":
		machineID = ""
	case "local":
		if selMachine != "" {
			machineID = selMachine
		} else if current.RuntimeKind != "local" {
			machineID = ""
		}
	default:
		if selMachine != "" {
			machineID = selMachine
		} else if current.RuntimeKind != "machine" {
			if strings.TrimSpace(cfg.DefaultRuntimeKind) == "" || cfg.DefaultRuntimeKind == "machine" {
				machineID = cfg.DefaultMachineID
			} else {
				machineID = ""
			}
		}
	}

	tool := strings.TrimSpace(current.Tool)
	if runtimeKind == "official" || runtimeKind == "local" {
		if selTool != "" && selTool != "pi" {
			tool = selTool
		} else {
			tool = "pi"
		}
	} else {
		if selTool != "" {
			tool = selTool
		} else if current.RuntimeKind != "machine" {
			if strings.TrimSpace(cfg.DefaultRuntimeKind) == "" || cfg.DefaultRuntimeKind == "machine" {
				tool = cfg.DefaultTool
			} else {
				tool = ""
			}
		}
	}

	model := strings.TrimSpace(current.Model)
	if selModel != "" {
		model = selModel
	}
	if model != "" && !directModelIDPattern.MatchString(model) {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.model",
		})
	}

	targetChanged := runtimeKind != strings.TrimSpace(current.RuntimeKind) ||
		machineID != strings.TrimSpace(current.MachineID) ||
		tool != strings.TrimSpace(current.Tool) ||
		model != strings.TrimSpace(current.Model)

	thinking := strings.TrimSpace(current.ThinkingLevel)
	thinkingInherited := targetChanged && thinking != ""
	if sel.ThinkingLevel != nil {
		thinking = strings.TrimSpace(*sel.ThinkingLevel)
		thinkingInherited = false
	}
	if utf8.RuneCountInString(thinking) > 32 || hasControlChar(thinking) {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.thinking_level",
		})
	}

	fastMode := current.FastMode
	fastInherited := targetChanged && fastMode
	if sel.FastMode != nil {
		fastMode = *sel.FastMode
		fastInherited = false
	}
	if runtimeKind == "official" || runtimeKind == "local" {
		fastMode = false
		fastInherited = false
	}

	label := selLabel
	if label == "" {
		if selModel != "" && selModel != current.Model {
			label = selModel
		} else if current.Label != "" {
			label = current.Label
		} else if model != "" {
			label = model
		} else if tool != "" {
			label = tool
		} else {
			label = "Model"
		}
	}
	if utf8.RuneCountInString(label) > 80 {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.label",
		})
	}

	return ResolvedDirectModel{
		PresetID:               current.PresetID,
		Label:                  label,
		RuntimeKind:            runtimeKind,
		MachineID:              machineID,
		Tool:                   tool,
		Model:                  model,
		ThinkingLevel:          thinking,
		FastMode:               fastMode,
		ThinkingLevelInherited: thinkingInherited,
		FastModeInherited:      fastInherited,
	}, nil
}
