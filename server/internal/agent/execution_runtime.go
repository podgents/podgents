package agent

import (
	"context"
	"encoding/json"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type slotExecutionRuntime struct {
	machineID         string
	tool              machine.Tool
	model             string
	thinkingLevel     string
	serviceTier       string
	modelService      *v1.RunModelService
	runtimeSkillsJSON []byte
	hasRuntimeSkills  bool
}

type executionMachineRow struct {
	id                string
	kind              string
	toolsJSON         []byte
	bundledJSON       []byte
	hasBundledCatalog bool
	revokedAt         *time.Time
	runtimeSkillsJSON []byte
}

func scanExecutionMachine(sc sqlkit.Scanner) (executionMachineRow, error) {
	var r executionMachineRow
	err := sc.Scan(&r.id, &r.kind, &r.toolsJSON, &r.bundledJSON, &r.hasBundledCatalog, &r.revokedAt, &r.runtimeSkillsJSON)
	return r, err
}

const executionMachineColumns = `
	id::text, kind, tools, bundled_tools,
	jsonb_array_length(coalesce(bundled_tools, '[]'::jsonb)) > 0,
	revoked_at, runtime_skills`

// resolveSlotExecution loads the execution machine once and resolves tool, model, and options.
func (s *Service) resolveSlotExecution(ctx context.Context, q sqlkit.Querier, workspaceID, ownerID string,
	slot RuntimeSlot, slotCfg storedConfig) (slotExecutionRuntime, error) {

	runtimeKind := slot.RuntimeKind
	if runtimeKind == "" {
		runtimeKind = RuntimeKindMachine
	}
	res := slotExecutionRuntime{
		machineID: slot.MachineID,
		model:     slotCfg.Model,
	}

	switch runtimeKind {
	case RuntimeKindOfficial:
		m, err := sqlkit.QueryOne(ctx, q, `
			SELECT `+executionMachineColumns+` FROM machines
			WHERE workspace_id = $1 AND kind = 'official' AND revoked_at IS NULL`,
			scanExecutionMachine, workspaceID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return slotExecutionRuntime{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "official_runtime_unavailable"})
			}
			return slotExecutionRuntime{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		tool, err := resolveMachineTool(m, "pi", false)
		if err != nil {
			return slotExecutionRuntime{}, err
		}
		modelService, model, reasoning, err := s.officialExecutionModel(ctx, q, workspaceID, slotCfg)
		if err != nil {
			return slotExecutionRuntime{}, err
		}
		res.tool = tool
		res.model = model
		res.modelService = modelService
		if slotCfg.ThinkingLevel == "off" || reasoning {
			res.thinkingLevel = slotCfg.ThinkingLevel
		}
		if res.machineID == m.id {
			res.runtimeSkillsJSON = m.runtimeSkillsJSON
			res.hasRuntimeSkills = true
		}
		return res, nil

	case RuntimeKindLocal:
		m, err := s.loadLocalExecutionMachine(ctx, q, workspaceID, ownerID, slot.MachineID)
		if err != nil {
			return slotExecutionRuntime{}, err
		}
		tool, err := resolveMachineTool(m, slotCfg.Tool, true)
		if err != nil {
			return slotExecutionRuntime{}, err
		}
		modelService, model, reasoning, err := s.officialExecutionModel(ctx, q, workspaceID, slotCfg)
		if err != nil {
			return slotExecutionRuntime{}, err
		}
		res.machineID = m.id
		res.tool = tool
		res.model = model
		res.modelService = modelService
		res.runtimeSkillsJSON = m.runtimeSkillsJSON
		res.hasRuntimeSkills = true
		if slotCfg.ThinkingLevel == "off" || reasoning {
			res.thinkingLevel = slotCfg.ThinkingLevel
		}
		return res, nil

	default:
		m, err := sqlkit.QueryOne(ctx, q, `
			SELECT `+executionMachineColumns+` FROM machines
			WHERE workspace_id = $1 AND id = $2`,
			scanExecutionMachine, workspaceID, slot.MachineID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return slotExecutionRuntime{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "machine_unavailable", "machine_id": slot.MachineID,
				})
			}
			return slotExecutionRuntime{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		tool, err := resolveMachineTool(m, slotCfg.Tool, false)
		if err != nil {
			return slotExecutionRuntime{}, err
		}
		res.tool = tool
		res.runtimeSkillsJSON = m.runtimeSkillsJSON
		res.hasRuntimeSkills = true
		if legacyDesktopPi(m.kind, m.hasBundledCatalog, slotCfg.Tool) {
			modelService, model, reasoning, err := s.officialExecutionModel(ctx, q, workspaceID, slotCfg)
			if err != nil {
				return slotExecutionRuntime{}, err
			}
			res.model = model
			res.modelService = modelService
			if slotCfg.ThinkingLevel == "off" || reasoning {
				res.thinkingLevel = slotCfg.ThinkingLevel
			}
		} else {
			res.thinkingLevel, res.serviceTier = resolveModelOptions(tool, slotCfg)
		}
		return res, nil
	}
}

func (s *Service) loadLocalExecutionMachine(ctx context.Context, q sqlkit.Querier, workspaceID, userID, targetMachineID string) (executionMachineRow, error) {
	var (
		m   executionMachineRow
		err error
	)
	if targetMachineID != "" {
		m, err = sqlkit.QueryOne(ctx, q, `
			SELECT `+executionMachineColumns+` FROM machines
			WHERE workspace_id = $1 AND id = $2 AND kind = 'desktop' AND owner_user_id = $3 AND revoked_at IS NULL`,
			scanExecutionMachine, workspaceID, targetMachineID, userID)
	} else {
		m, err = sqlkit.QueryOne(ctx, q, `
			SELECT `+executionMachineColumns+` FROM machines
			WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL
			ORDER BY (daemon_state = 'online') DESC, last_seen_at DESC NULLS LAST, created_at DESC
			LIMIT 1`,
			scanExecutionMachine, workspaceID, userID)
	}
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return executionMachineRow{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "local_runtime_unavailable"})
		}
		return executionMachineRow{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return m, nil
}

func resolveMachineTool(m executionMachineRow, toolName string, bundled bool) (machine.Tool, error) {
	if m.revokedAt != nil {
		return machine.Tool{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "machine_revoked", "machine_id": m.id,
		})
	}
	parse := func(raw []byte) ([]machine.Tool, error) {
		if len(raw) == 0 {
			return nil, nil
		}
		var tools []machine.Tool
		if err := json.Unmarshal(raw, &tools); err != nil {
			return nil, err
		}
		return tools, nil
	}
	raw := m.toolsJSON
	if bundled {
		raw = m.bundledJSON
	}
	tools, err := parse(raw)
	if err == nil && bundled && len(tools) == 0 {
		tools, err = parse(m.toolsJSON)
	}
	if err != nil {
		return machine.Tool{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
	}
	tool, ok := findTool(tools, toolName)
	if !ok || !tool.Installed {
		if bundled {
			return machine.Tool{}, unsupportedConfig("runtime_kind", "local_runtime_unavailable", toolName,
				"本机没有可用的内置 Pi", map[string]any{"tool": toolName})
		}
		return machine.Tool{}, unsupportedConfig("tool", "tool_not_installed", toolName,
			"机器未安装配置所选的工具", map[string]any{"tool": toolName})
	}
	if tool.VersionSupported != nil && !*tool.VersionSupported {
		return machine.Tool{}, unsupportedConfig("tool", "tool_version_unsupported", toolName,
			firstNonEmpty(tool.Reason, "工具版本低于支持下限"), map[string]any{"tool": toolName, "version": tool.Version})
	}
	return tool, nil
}

// legacyDesktopPiRun reports whether a desktop daemon still lists the app's Pi in its machine catalog.
func (s *Service) legacyDesktopPiRun(ctx context.Context, q sqlkit.Querier, workspaceID, machineID, tool string) (bool, error) {
	if tool != "pi" {
		return false, nil
	}
	var kind string
	var hasBundledCatalog bool
	err := q.QueryRow(ctx, `
		SELECT kind, jsonb_array_length(bundled_tools) > 0 FROM machines
		WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID).Scan(&kind, &hasBundledCatalog)
	if sqlkit.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return legacyDesktopPi(kind, hasBundledCatalog, tool), nil
}

// officialExecutionModel builds the model payload for a bundled-Pi run and resolves the active model.
func (s *Service) officialExecutionModel(ctx context.Context, q sqlkit.Querier, workspaceID string, cfg storedConfig) (*v1.RunModelService, string, bool, error) {
	if s.models == nil {
		return nil, "", false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "model_service_unconfigured"})
	}
	service, err := s.models.Resolve(ctx, q, workspaceID)
	if err != nil {
		return nil, "", false, err
	}
	model := cfg.Model
	if model == "" {
		model = service.DefaultModel
	}
	selected, ok := findModel(service.Models, model)
	if !ok || model == "" {
		return nil, "", false, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "model_unavailable", "model": model,
		})
	}
	payload := &v1.RunModelService{
		BaseURL: service.BaseURL, API: service.API, APIKey: service.APIKey,
		DefaultModel: service.DefaultModel, Models: make([]v1.RunModel, 0, len(service.Models)),
	}
	for _, item := range service.Models {
		payload.Models = append(payload.Models, v1.RunModel{
			ID: item.ID, Name: item.Name, Reasoning: item.Reasoning, Vision: item.Vision,
			ContextWindow: item.ContextWindow, MaxTokens: item.MaxTokens,
			ThinkingLevels: item.ThinkingLevels,
		})
	}
	return payload, model, selected.Reasoning, nil
}

// ensureExecutionCapabilities re-checks tool capabilities before execution so missing support fails closed.
func ensureExecutionCapabilities(tool machine.Tool, cfg storedConfig) error {
	if len(cfg.Skills) > 0 {
		if err := requireCapability(tool, "skills", "skills"); err != nil {
			return err
		}
	}
	if len(cfg.McpServers) > 0 {
		if err := requireCapability(tool, "mcp", "mcp_servers"); err != nil {
			return err
		}
	}
	if cfg.Model != "" {
		if err := requireCapability(tool, "model_select", "model"); err != nil {
			return err
		}
	}
	return nil
}
