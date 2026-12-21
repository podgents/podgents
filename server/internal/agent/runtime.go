package agent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// officialThinkingLevels are the levels the bundled Pi accepts; non-reasoning models only allow "off".
var officialThinkingLevels = map[string]bool{
	"off": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

type machineRef struct {
	State        string
	OwnerID      string
	Tools        []machine.Tool
	BundledTools []machine.Tool
}

// legacyDesktopPi reports whether a desktop daemon without a separate bundled catalog still exposes
// the app's Pi as a plain machine tool.
func legacyDesktopPi(kind string, hasBundledCatalog bool, tool string) bool {
	return kind == "desktop" && !hasBundledCatalog && tool == "pi"
}

// officialMachine returns the platform host machine ID for a workspace.
func (s *Service) officialMachine(ctx context.Context, q sqlkit.Querier, workspaceID string) (string, error) {
	var machineID string
	var revokedAt *time.Time
	err := q.QueryRow(ctx, `
		SELECT id::text, revoked_at FROM machines WHERE workspace_id = $1 AND kind = 'official'`,
		workspaceID).Scan(&machineID, &revokedAt)
	if sqlkit.IsNotFound(err) {
		return "", unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时未就绪", nil)
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return "", unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时已解绑", nil)
	}
	return machineID, nil
}

// reportedTool reads the tool state last reported by a machine.
func reportedTool(ctx context.Context, q sqlkit.Querier, workspaceID, machineID, name string) (machine.Tool, bool, error) {
	toolsJSON, err := sqlkit.QueryScalar[[]byte](ctx, q, `
		SELECT tools FROM machines WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID)
	if err != nil {
		return machine.Tool{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	var items []machine.Tool
	if len(toolsJSON) > 0 {
		if err := json.Unmarshal(toolsJSON, &items); err != nil {
			return machine.Tool{}, false, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
		}
	}
	item, ok := findTool(items, name)
	return item, ok && item.Installed, nil
}

func (s *Service) machineTools(ctx context.Context, q sqlkit.Querier, workspaceID, machineID string) ([]machine.Tool, error) {
	var toolsJSON []byte
	var revokedAt *time.Time
	err := q.QueryRow(ctx, `
		SELECT tools, revoked_at FROM machines WHERE workspace_id = $1 AND id = $2 AND kind <> 'official'`,
		workspaceID, machineID).Scan(&toolsJSON, &revokedAt)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "machine_not_registered",
			})
		}
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "machine_id", "reason": "machine_revoked",
		})
	}
	var tools []machine.Tool
	if len(toolsJSON) > 0 {
		if err := json.Unmarshal(toolsJSON, &tools); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
		}
	}
	return tools, nil
}

func findTool(tools []machine.Tool, name string) (machine.Tool, bool) {
	for _, tool := range tools {
		if tool.Tool == name {
			return tool, true
		}
	}
	return machine.Tool{}, false
}

func findModel(models []modelcfg.Model, id string) (modelcfg.Model, bool) {
	for _, item := range models {
		if item.ID == id {
			return item, true
		}
	}
	return modelcfg.Model{}, false
}

// adoptOfficialModel resolves the model and thinking level for a bundled-Pi agent from the
// workspace model service so saved configs reference an offered model.
func (s *Service) adoptOfficialModel(ctx context.Context, workspaceID string, cfg *storedConfig, fastMode bool) error {
	if s.models == nil {
		return unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时未就绪", nil)
	}
	service, err := s.models.Get(ctx, workspaceID)
	if err != nil {
		return err
	}
	if !service.APIKeyConfigured || len(service.Models) == 0 {
		return unsupportedConfig("model", "model_service_unconfigured", "model",
			"工作空间还没有配置模型服务", nil)
	}
	model := cfg.Model
	if model == "" {
		model = service.DefaultModel
	}
	selected, ok := findModel(service.Models, model)
	if !ok || model == "" {
		return unsupportedConfig("model", "model_not_in_service", "model",
			"该模型不在工作空间模型服务中", map[string]any{"model": model})
	}
	if fastMode {
		return unsupportedConfig("fast_mode", "official_runtime_no_fast_mode", "model",
			"官方运行时不支持快速模式", nil)
	}
	level := strings.TrimSpace(cfg.ThinkingLevel)
	if level != "" {
		allowed := officialThinkingLevels
		if len(selected.ThinkingLevels) > 0 {
			allowed = make(map[string]bool, len(selected.ThinkingLevels)+1)
			allowed["off"] = true
			for _, item := range selected.ThinkingLevels {
				allowed[item] = true
			}
		}
		if !allowed[level] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "thinking_level"})
		}
		if level != "off" && !selected.Reasoning {
			return unsupportedConfig("thinking_level", "model_not_reasoning", "model",
				"该模型未声明支持思考等级", map[string]any{"model": selected.ID})
		}
	}
	cfg.Model = model
	cfg.ThinkingLevel = level
	cfg.FastMode = false
	return nil
}

// validateModelOptions validates thinking level and fast mode against the machine-reported catalog.
func validateModelOptions(tool machine.Tool, model, thinkingLevel string, fastMode bool) error {
	if thinkingLevel == "" && !fastMode {
		return nil
	}
	if model == "" {
		return unsupportedConfig("thinking_level", "model_required", "model_select",
			"先选择具体模型，再设置思考等级或快速模式", map[string]any{"tool": tool.Tool})
	}
	var option *machine.ModelOption
	for index := range tool.Models {
		if tool.Models[index].ID == model {
			option = &tool.Models[index]
			break
		}
	}
	if option == nil {
		return unsupportedConfig("thinking_level", "model_not_reported", "model_select",
			"机器没有上报该模型的思考等级，不能确认支持", map[string]any{"model": model, "tool": tool.Tool})
	}
	if thinkingLevel != "" {
		supported := false
		for _, level := range option.ThinkingLevels {
			if level == thinkingLevel {
				supported = true
				break
			}
		}
		if !supported {
			return unsupportedConfig("thinking_level", "thinking_level_unsupported", "model_select",
				"该模型不支持所选思考等级", map[string]any{
					"model": model, "thinking_level": thinkingLevel,
					"supported": option.ThinkingLevels,
				})
		}
	}
	if fastMode && option.FastTier == "" {
		return unsupportedConfig("fast_mode", "fast_mode_unsupported", "model_select",
			"该模型没有更快的档位", map[string]any{"model": model})
	}
	return nil
}

// resolveModelOptions re-checks thinking level and fast mode against the current tool catalog,
// falling back to empty tool defaults if options are no longer listed.
func resolveModelOptions(tool machine.Tool, cfg storedConfig) (string, string) {
	if (cfg.ThinkingLevel == "" && !cfg.FastMode) || cfg.Model == "" {
		return "", ""
	}
	var option *machine.ModelOption
	for index := range tool.Models {
		if tool.Models[index].ID == cfg.Model {
			option = &tool.Models[index]
			break
		}
	}
	if option == nil {
		return "", ""
	}
	thinkingLevel := cfg.ThinkingLevel
	if thinkingLevel != "" {
		supported := false
		for _, level := range option.ThinkingLevels {
			if level == thinkingLevel {
				supported = true
				break
			}
		}
		if !supported {
			thinkingLevel = ""
		}
	}
	serviceTier := ""
	if cfg.FastMode {
		serviceTier = option.FastTier
	}
	return thinkingLevel, serviceTier
}

// requireCapability rejects configurations the tool does not explicitly support.
func requireCapability(tool machine.Tool, capability, field string) error {
	for _, item := range tool.Capabilities {
		if item.Name != capability {
			continue
		}
		if item.Status == "supported" {
			return nil
		}
		return unsupportedConfig(field, "tool_capability_unsupported", capability,
			firstNonEmpty(item.Note, "所选工具不支持该配置"), map[string]any{
				"capability": capability, "status": item.Status, "tool": tool.Tool,
			})
	}
	return unsupportedConfig(field, "tool_capability_unsupported", capability,
		"该工具未上报此能力支持信息", map[string]any{"capability": capability, "status": "missing", "tool": tool.Tool})
}

func unsupportedConfig(field, reason, capability, detail string, extra map[string]any) error {
	details := make(map[string]any, 4+len(extra))
	details["field"] = field
	details["reason"] = reason
	details["capability"] = capability
	details["detail"] = detail
	for key, value := range extra {
		details[key] = value
	}
	return v1.NewAPIError(v1.ErrUnsupported, details)
}
