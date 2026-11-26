package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
)

// ResolvedSkill is a skill's content and pinned version injected for this execution.
type ResolvedSkill struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Content string `json:"content"`
}

// McpInjection is an MCP connection injected for this execution; Secret appears only here and must never be serialized.
type McpInjection struct {
	ConnectionID string         `json:"connection_id"`
	Name         string         `json:"name"`
	Endpoint     string         `json:"endpoint"`
	Config       map[string]any `json:"config"`
	Secret       string         `json:"-"`
}

// Execution is the full configuration used by a run, including decrypted sensitive values.
//
// Only the execution path may call PrepareExecution and hand the result to the Daemon;
// apart from execution injection, Variables and McpServers[].Secret must not be serialized, logged, or echoed.
type Execution struct {
	WorkspaceID     string   `json:"workspace_id"`
	AgentID         string   `json:"agent_id"`
	SlotID          string   `json:"slot_id,omitempty"`
	ConfigVersion   int      `json:"config_version"`
	SkillSetVersion string   `json:"skill_set_version"`
	Name            string   `json:"name"`
	Visibility      string   `json:"visibility"`
	Tool            string   `json:"tool"`
	ToolVersion     string   `json:"tool_version,omitempty"`
	Model           string   `json:"model"`
	ThinkingLevel   string   `json:"thinking_level"`
	FastMode        bool     `json:"fast_mode"`
	ServiceTier     string   `json:"service_tier"`
	LaunchArgs      []string `json:"launch_args"`
	RolePrompt      string   `json:"role_prompt"`
	WorkDir         string   `json:"work_dir"`
	MachineID       string   `json:"machine_id"`
	// PermissionPoints is a snapshot of the run initiator's personal grants for this Agent:
	// used only to describe the prompt; each tool request is re-checked against current grants (ADR-0010).
	PermissionPoints []string        `json:"permission_points"`
	Skills           []ResolvedSkill `json:"skills"`
	// RuntimeSkills holds the toggles for the tool's built-in skills (current tool only).
	RuntimeSkills []RuntimeSkillToggle `json:"runtime_skills"`
	McpServers    []McpInjection       `json:"mcp_servers"`
	// Variables holds all variable values injected for execution, including secrets. Execution only; never logged, emitted, or returned.
	Variables    map[string]string    `json:"-"`
	VariableMeta []VariableRef        `json:"variable_meta"`
	Capabilities []machine.Capability `json:"capabilities"`
	// ModelService is the workspace model endpoint for an official-runtime run; the API key stays
	// out of every serialized form and is only handed to the runner in the run lease.
	ModelService *v1.RunModelService `json:"-"`
}

// String implements fmt.Stringer: even if the execution config is logged by mistake, only counts are exposed, never secrets.
func (e Execution) String() string {
	return fmt.Sprintf("Execution{agent=%s config_version=%d tool=%s skills=%d mcp=%d variables=%d}",
		e.AgentID, e.ConfigVersion, e.Tool, len(e.Skills), len(e.McpServers), len(e.Variables))
}

// PrepareExecution assembles the configuration a run actually needs: skills resolved at their bound versions, MCP and secret variables decrypted for use.
// Permissions come from the run initiator's personal grants for this Agent, not the creator's or configurer's (ADR-0010).
//
// Any unavailable dependency fails explicitly rather than silently dropping configuration:
//   - Agent disabled → conflict(agent_disabled); no further runs should be created.
//   - Bound skill version missing or deleted → conflict(skill_unavailable).
//   - MCP connection revoked → conflict(connection_unavailable).
//   - Secret cleared or ciphertext unavailable → secret_ref_unavailable.
//   - Current tool version no longer supports Skills/MCP/model selection → unsupported, with capability state.
func (s *Service) PrepareExecution(ctx context.Context, workspaceID, agentID, userID string) (Execution, error) {
	return s.PrepareExecutionForSlot(ctx, workspaceID, agentID, userID, "")
}

// PrepareExecutionForSlot assembles the execution configuration for a specific runtime pool slot.
// When slotID is empty, the primary slot is used.
func (s *Service) PrepareExecutionForSlot(ctx context.Context, workspaceID, agentID, userID, slotID string) (Execution, error) {
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return Execution{}, err
	}
	if !row.Enabled {
		return Execution{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_disabled"})
	}
	cfg, err := s.loadConfig(ctx, row.ID, row.ConfigVersion)
	if err != nil {
		return Execution{}, err
	}
	pool := cfg.effectivePool()
	slot, ok := pool.findSlot(slotID)
	if !ok {
		return Execution{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "runtime_slot_unavailable", "slot_id": slotID})
	}
	slotCfg := cfg
	slotCfg.RuntimeKind = slot.RuntimeKind
	slotCfg.Tool = slot.Tool
	slotCfg.Model = slot.Model
	slotCfg.ThinkingLevel = slot.ThinkingLevel
	slotCfg.FastMode = slot.FastMode
	slotCfg.LaunchArgs = slot.LaunchArgs
	machineID := slot.MachineID
	runtimeKind := slot.RuntimeKind
	if runtimeKind == "" {
		runtimeKind = RuntimeKindMachine
	}
	var (
		tool          machine.Tool
		thinkingLevel string
		serviceTier   string
		modelService  *v1.RunModelService
		model         = slotCfg.Model
	)
	if runtimeKind == RuntimeKindOfficial {
		tool, err = s.officialExecutionTool(ctx, workspaceID)
		if err != nil {
			return Execution{}, err
		}
		var reasoning bool
		modelService, model, reasoning, err = s.officialExecutionModel(ctx, workspaceID, slotCfg)
		if err != nil {
			return Execution{}, err
		}
		// A level the current model no longer declares falls back to the tool default instead of
		// claiming the setting took effect.
		if slotCfg.ThinkingLevel == "off" || reasoning {
			thinkingLevel = slotCfg.ThinkingLevel
		}
	} else if runtimeKind == RuntimeKindLocal {
		// The local runtime runs on its creator's computer: resolve the slot's bound desktop device
		// (or fall back to the owner's active desktop device for legacy unbound slots).
		machineID, err = s.localRuntimeMachine(ctx, workspaceID, row.CreatedBy, slot.MachineID)
		if err != nil {
			return Execution{}, err
		}
		tool, err = s.bundledRuntimeTool(ctx, workspaceID, machineID, slotCfg.Tool)
		if err != nil {
			return Execution{}, err
		}
		var reasoning bool
		modelService, model, reasoning, err = s.officialExecutionModel(ctx, workspaceID, slotCfg)
		if err != nil {
			return Execution{}, err
		}
		if slotCfg.ThinkingLevel == "off" || reasoning {
			thinkingLevel = slotCfg.ThinkingLevel
		}
	} else {
		tool, err = s.executionTool(ctx, workspaceID, machineID, slotCfg.Tool)
		if err != nil {
			return Execution{}, err
		}
		legacyBundled, err := s.legacyDesktopPiRun(ctx, s.pool, workspaceID, machineID, slotCfg.Tool)
		if err != nil {
			return Execution{}, err
		}
		if legacyBundled {
			var reasoning bool
			modelService, model, reasoning, err = s.officialExecutionModel(ctx, workspaceID, slotCfg)
			if err != nil {
				return Execution{}, err
			}
			if slotCfg.ThinkingLevel == "off" || reasoning {
				thinkingLevel = slotCfg.ThinkingLevel
			}
		} else {
			// Thinking level and fast mode are re-checked against the tool catalog fetched for this run:
			// options that no longer hold fall back to tool defaults without blocking the run or claiming they took effect.
			thinkingLevel, serviceTier = resolveModelOptions(tool, slotCfg)
		}
	}
	if err := ensureExecutionCapabilities(tool, slotCfg); err != nil {
		return Execution{}, err
	}

	points, err := s.grantPoints(ctx, workspaceID, row.ID, userID)
	if err != nil {
		return Execution{}, err
	}
	execution := Execution{
		WorkspaceID: workspaceID, AgentID: row.ID, SlotID: slot.ID, ConfigVersion: cfg.Version,
		Name: row.Name, Visibility: row.Visibility, Tool: slotCfg.Tool, ToolVersion: tool.Version,
		Model: model, ThinkingLevel: thinkingLevel, FastMode: serviceTier != "",
		ServiceTier: serviceTier, LaunchArgs: slotCfg.LaunchArgs,
		RolePrompt: cfg.RolePrompt, WorkDir: cfg.WorkDir, MachineID: machineID,
		PermissionPoints: points, Skills: make([]ResolvedSkill, 0, len(cfg.Skills)),
		McpServers: make([]McpInjection, 0, len(cfg.McpServers)),
		Variables:  map[string]string{}, VariableMeta: make([]VariableRef, 0, len(cfg.Variables)),
		Capabilities: tool.Capabilities, ModelService: modelService,
	}
	if execution.Capabilities == nil {
		execution.Capabilities = []machine.Capability{}
	}

	skillIDs := make([]string, 0, len(cfg.Skills))
	for _, binding := range cfg.Skills {
		if binding.FollowLatest {
			skillIDs = append(skillIDs, binding.ID)
		}
	}
	latestRefs, err := s.skills.Refs(ctx, workspaceID, skillIDs)
	if err != nil {
		return Execution{}, err
	}

	skillVersions := make([]string, 0, len(cfg.Skills))
	for _, binding := range cfg.Skills {
		targetVersion := binding.Version
		if binding.FollowLatest {
			ref, ok := latestRefs[binding.ID]
			if !ok || ref.Deleted {
				return Execution{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "skill_unavailable", "skill_id": binding.ID, "version": binding.Version,
				})
			}
			targetVersion = ref.Version
		}
		content, missing, err := s.skills.ResolveContent(ctx, workspaceID, binding.ID, targetVersion)
		if err != nil {
			return Execution{}, err
		}
		if missing {
			return Execution{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "skill_unavailable", "skill_id": binding.ID, "version": targetVersion,
			})
		}
		name, err := s.skillName(ctx, workspaceID, binding.ID)
		if err != nil {
			return Execution{}, err
		}
		execution.Skills = append(execution.Skills, ResolvedSkill{
			ID: binding.ID, Name: name, Version: targetVersion, Content: content,
		})
		skillVersions = append(skillVersions, binding.ID[:8]+"@"+strconv.Itoa(targetVersion))
	}
	sort.Strings(skillVersions)
	execution.SkillSetVersion = strings.Join(skillVersions, ",")

	runtimeSkills, err := s.executionRuntimeSkills(ctx, workspaceID, machineID, slotCfg.Tool, cfg.RuntimeSkills)
	if err != nil {
		return Execution{}, err
	}
	execution.RuntimeSkills = runtimeSkills

	for _, binding := range cfg.McpServers {
		injection, err := s.resolveMcp(ctx, workspaceID, binding.ConnectionID)
		if err != nil {
			return Execution{}, err
		}
		execution.McpServers = append(execution.McpServers, injection)
	}

	for _, entry := range cfg.Variables {
		meta := VariableRef{Key: entry.Key, Secret: entry.Secret, Configured: entry.HasValue, Version: entry.Version}
		execution.VariableMeta = append(execution.VariableMeta, meta)
		if !entry.HasValue {
			continue
		}
		if entry.Secret {
			value, err := s.decryptSecret(ctx, workspaceID, entry.SecretID)
			if err != nil {
				return Execution{}, err
			}
			execution.Variables[entry.Key] = value
			continue
		}
		execution.Variables[entry.Key] = entry.Value
	}
	return execution, nil
}

// executionRuntimeSkills expands the Agent's toggles into the full runnable set on the current machine.
//
// Returns nil when no toggles are configured, keeping tool defaults. Otherwise it completes the set from the machine-reported runtime skills:
// skills not explicitly disabled default to enabled, so the tool receives the full list, not just disabled entries.
func (s *Service) executionRuntimeSkills(ctx context.Context, workspaceID, machineID, tool string,
	configured []RuntimeSkillToggle) ([]RuntimeSkillToggle, error) {

	explicit := make(map[string]bool, len(configured))
	disabledNames := make(map[string]bool, len(configured))
	for _, item := range configured {
		if item.Tool != tool {
			continue
		}
		explicit[item.Path] = item.Enabled
		if !item.Enabled {
			disabledNames[item.Name] = true
		}
	}
	if len(explicit) == 0 {
		return nil, nil
	}
	var raw []byte
	if err := s.pool.QueryRow(ctx, `
		SELECT runtime_skills FROM machines WHERE workspace_id = $1 AND id = $2`,
		workspaceID, machineID).Scan(&raw); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	var discovered []RuntimeSkillToggle
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &discovered); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_skills"})
		}
	}
	out := make([]RuntimeSkillToggle, 0, len(discovered)+len(configured))
	seen := make(map[string]bool, len(discovered))
	toolSkills := 0
	for _, item := range discovered {
		if item.Tool != tool {
			continue
		}
		toolSkills++
		if seen[item.Path] {
			continue
		}
		seen[item.Path] = true
		enabled := true
		if value, ok := explicit[item.Path]; ok {
			enabled = value
		} else if disabledNames[item.Name] {
			// A disable follows the skill by name when its path changes, such as a move into
			// the shared Agent Skills library, so the operator's choice survives the move.
			enabled = false
		}
		out = append(out, RuntimeSkillToggle{Tool: tool, Name: item.Name, Path: item.Path, Enabled: enabled})
	}
	// Without machine-reported runtime skills for this tool the list cannot be completed: keep tool defaults
	// so "disable one" is not mistaken for "disable all".
	if toolSkills == 0 {
		return nil, nil
	}
	// Explicit entries removed from the tool are kept so the disable intent still applies if the skill returns.
	for _, item := range configured {
		if item.Tool != tool || seen[item.Path] {
			continue
		}
		seen[item.Path] = true
		out = append(out, item)
	}
	return out, nil
}

// executionTool reads the machine-reported tool state; fails explicitly if the machine is unbound or unregistered.
func (s *Service) executionTool(ctx context.Context, workspaceID, machineID, toolName string) (machine.Tool, error) {
	return s.machineReportedTool(ctx, workspaceID, machineID, toolName, false)
}

// legacyDesktopPiRun reports whether a desktop Daemon still lists the app's Pi in its machine
// catalog. Those Daemons predate the separate bundled catalog, so their Pi runs keep taking the
// workspace model endpoint until the app updates.
func (s *Service) legacyDesktopPiRun(ctx context.Context, q rowQuerier, workspaceID, machineID, tool string) (bool, error) {
	if tool != "pi" {
		return false, nil
	}
	var kind string
	var hasBundledCatalog bool
	err := q.QueryRow(ctx, `
		SELECT kind, jsonb_array_length(bundled_tools) > 0 FROM machines
		WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID).Scan(&kind, &hasBundledCatalog)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return legacyDesktopPi(kind, hasBundledCatalog, tool), nil
}

// bundledRuntimeTool resolves the Pi shipped with the desktop app for a local runtime run. That
// copy has no account of its own, so the run takes its model endpoint from the workspace model service.
func (s *Service) bundledRuntimeTool(ctx context.Context, workspaceID, machineID, toolName string) (machine.Tool, error) {
	return s.machineReportedTool(ctx, workspaceID, machineID, toolName, true)
}

func (s *Service) machineReportedTool(ctx context.Context, workspaceID, machineID, toolName string, bundled bool) (machine.Tool, error) {
	var toolsJSON, bundledJSON []byte
	var revokedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT tools, bundled_tools, revoked_at FROM machines WHERE workspace_id = $1 AND id = $2`,
		workspaceID, machineID).Scan(&toolsJSON, &bundledJSON, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return machine.Tool{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "machine_unavailable", "machine_id": machineID,
			})
		}
		return machine.Tool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return machine.Tool{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "machine_revoked", "machine_id": machineID,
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
	raw := toolsJSON
	if bundled {
		raw = bundledJSON
	}
	tools, err := parse(raw)
	if err == nil && bundled && len(tools) == 0 {
		// A Daemon that predates the separate catalog reports the app's Pi as a machine tool.
		tools, err = parse(toolsJSON)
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

// resolveModelOptions re-checks thinking level and fast mode before execution.
//
// Values were validated against the catalog when saved; this handles catalog changes only:
// when the model, level, or tier is no longer listed, fall back to tool defaults (empty values) rather than faking an applied result.
func resolveModelOptions(tool machine.Tool, cfg storedConfig) (string, string) {
	if cfg.ThinkingLevel == "" && !cfg.FastMode {
		return "", ""
	}
	if cfg.Model == "" {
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

// localRuntimeMachine returns the bound desktop device (or the owner's active desktop device
// when targetMachineID is empty). Revoked or missing devices fail explicitly instead of falling back.
func (s *Service) localRuntimeMachine(ctx context.Context, workspaceID, userID, targetMachineID string) (string, error) {
	var machineID string
	var err error
	if targetMachineID != "" {
		err = s.pool.QueryRow(ctx, `
			SELECT id::text FROM machines
			WHERE workspace_id = $1 AND id = $2 AND kind = 'desktop' AND owner_user_id = $3 AND revoked_at IS NULL`,
			workspaceID, targetMachineID, userID).Scan(&machineID)
	} else {
		err = s.pool.QueryRow(ctx, `
			SELECT id::text FROM machines
			WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL
			ORDER BY (daemon_state = 'online') DESC, last_seen_at DESC NULLS LAST, created_at DESC
			LIMIT 1`,
			workspaceID, userID).Scan(&machineID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "local_runtime_unavailable"})
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return machineID, nil
}

// officialExecutionTool resolves the platform host and its reported Pi state for this run.
//
// The host reports its tool matrix like any machine; a missing host or an uninstalled Pi fails the
// run explicitly instead of falling back to a user machine.
func (s *Service) officialExecutionTool(ctx context.Context, workspaceID string) (machine.Tool, error) {
	var machineID string
	err := s.pool.QueryRow(ctx, `
		SELECT id::text FROM machines
		WHERE workspace_id = $1 AND kind = 'official' AND revoked_at IS NULL`, workspaceID).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return machine.Tool{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "official_runtime_unavailable"})
	}
	if err != nil {
		return machine.Tool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.executionTool(ctx, workspaceID, machineID, "pi")
}

// officialExecutionModel builds the model payload for a run on a bundled-Pi runtime (official or
// local) and resolves the model the run actually uses.
func (s *Service) officialExecutionModel(ctx context.Context, workspaceID string, cfg storedConfig) (*v1.RunModelService, string, bool, error) {
	if s.models == nil {
		return nil, "", false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "model_service_unconfigured"})
	}
	service, err := s.models.Resolve(ctx, workspaceID)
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

// ensureExecutionCapabilities re-checks tool capabilities before execution: reject when missing instead of silently dropping config.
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

func (s *Service) skillName(ctx context.Context, workspaceID, skillID string) (string, error) {
	refs, err := s.skills.Refs(ctx, workspaceID, []string{skillID})
	if err != nil {
		return "", err
	}
	if ref, ok := refs[skillID]; ok {
		return ref.Name, nil
	}
	return "", nil
}

func (s *Service) resolveMcp(ctx context.Context, workspaceID, connectionID string) (McpInjection, error) {
	var name, endpoint string
	var configJSON []byte
	var secretID *string
	var deleted bool
	err := s.pool.QueryRow(ctx, `
		SELECT name, endpoint, config, secret_id::text, deleted_at IS NOT NULL
		FROM connections WHERE workspace_id = $1 AND id = $2`, workspaceID, connectionID,
	).Scan(&name, &endpoint, &configJSON, &secretID, &deleted)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return McpInjection{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "connection_unavailable", "connection_id": connectionID,
			})
		}
		return McpInjection{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if deleted {
		return McpInjection{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "connection_unavailable", "connection_id": connectionID,
		})
	}
	injection := McpInjection{ConnectionID: connectionID, Name: name, Endpoint: endpoint}
	if len(configJSON) > 0 {
		if err := json.Unmarshal(configJSON, &injection.Config); err != nil {
			return McpInjection{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_connection_config"})
		}
	}
	if secretID != nil && *secretID != "" {
		secret, err := s.decryptSecret(ctx, workspaceID, *secretID)
		if err != nil {
			return McpInjection{}, err
		}
		injection.Secret = secret
	}
	return injection, nil
}

func (s *Service) decryptSecret(ctx context.Context, workspaceID, secretID string) (string, error) {
	if s.vault == nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	var ciphertext []byte
	err := s.pool.QueryRow(ctx, `
		SELECT ciphertext FROM secrets
		WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`, workspaceID, secretID).Scan(&ciphertext)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"secret_id": secretID})
		}
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	plaintext, err := s.vault.Open(ciphertext)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"secret_id": secretID})
	}
	return string(plaintext), nil
}
