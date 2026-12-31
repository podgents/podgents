package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ResolvedSkill is a skill's content and pinned version injected for this execution.
type ResolvedSkill struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Content string `json:"content"`
}

// McpInjection is an MCP connection injected for this execution; Secret must never be serialized.
type McpInjection struct {
	ConnectionID string         `json:"connection_id"`
	Name         string         `json:"name"`
	Endpoint     string         `json:"endpoint"`
	Config       map[string]any `json:"config"`
	Secret       string         `json:"-"`
}

// Execution is the full configuration used by a run, including decrypted sensitive values.
// Apart from execution injection, Variables and McpServers[].Secret must never be serialized or logged.
type Execution struct {
	WorkspaceID      string               `json:"workspace_id"`
	AgentID          string               `json:"agent_id"`
	Kind             string               `json:"kind,omitempty"`
	SlotID           string               `json:"slot_id,omitempty"`
	ConfigVersion    int                  `json:"config_version"`
	SkillSetVersion  string               `json:"skill_set_version"`
	Name             string               `json:"name"`
	Visibility       string               `json:"visibility"`
	Tool             string               `json:"tool"`
	ToolVersion      string               `json:"tool_version,omitempty"`
	Model            string               `json:"model"`
	ThinkingLevel    string               `json:"thinking_level"`
	FastMode         bool                 `json:"fast_mode"`
	ServiceTier      string               `json:"service_tier"`
	LaunchArgs       []string             `json:"launch_args"`
	RolePrompt       string               `json:"role_prompt"`
	WorkDir          string               `json:"work_dir"`
	MachineID        string               `json:"machine_id"`
	PermissionPoints []string             `json:"permission_points"`
	Skills           []ResolvedSkill      `json:"skills"`
	RuntimeSkills    []RuntimeSkillToggle `json:"runtime_skills"`
	McpServers       []McpInjection       `json:"mcp_servers"`
	Variables        map[string]string    `json:"-"`
	VariableMeta     []VariableRef        `json:"variable_meta"`
	Capabilities     []machine.Capability `json:"capabilities"`
	ModelService     *v1.RunModelService  `json:"-"`
}

// String implements fmt.Stringer without exposing secrets.
func (e Execution) String() string {
	return fmt.Sprintf("Execution{agent=%s config_version=%d tool=%s skills=%d mcp=%d variables=%d}",
		e.AgentID, e.ConfigVersion, e.Tool, len(e.Skills), len(e.McpServers), len(e.Variables))
}

// PrepareExecution assembles the execution configuration for the agent's primary slot.
func (s *Service) PrepareExecution(ctx context.Context, workspaceID, agentID, userID string) (Execution, error) {
	return s.PrepareExecutionForSlot(ctx, s.pool, workspaceID, agentID, userID, "")
}

// PrepareExecutionForSlot assembles the execution configuration for a specific runtime pool slot.
// When slotID is empty, the primary slot is used.
func (s *Service) PrepareExecutionForSlot(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, userID, slotID string) (Execution, error) {
	row, err := loadAgent(ctx, q, workspaceID, agentID)
	if err != nil {
		return Execution{}, err
	}
	if !row.Enabled {
		return Execution{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_disabled"})
	}
	cfg, err := loadConfigTx(ctx, q, row.ID, row.ConfigVersion)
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

	resolved, err := s.resolveSlotExecution(ctx, q, workspaceID, row.CreatedBy, slot, slotCfg)
	if err != nil {
		return Execution{}, err
	}
	if err := ensureExecutionCapabilities(resolved.tool, slotCfg); err != nil {
		return Execution{}, err
	}

	points, err := s.grantPointsForRow(ctx, q, row, userID)
	if err != nil {
		return Execution{}, err
	}
	execution := Execution{
		WorkspaceID: workspaceID, AgentID: row.ID, Kind: row.Kind, SlotID: slot.ID, ConfigVersion: cfg.Version,
		Name: row.Name, Visibility: row.Visibility, Tool: slotCfg.Tool, ToolVersion: resolved.tool.Version,
		Model: resolved.model, ThinkingLevel: resolved.thinkingLevel, FastMode: resolved.serviceTier != "",
		ServiceTier: resolved.serviceTier, LaunchArgs: slotCfg.LaunchArgs,
		RolePrompt: cfg.RolePrompt, WorkDir: cfg.WorkDir, MachineID: resolved.machineID,
		PermissionPoints: points, Skills: make([]ResolvedSkill, 0, len(cfg.Skills)),
		McpServers: make([]McpInjection, 0, len(cfg.McpServers)),
		Variables:  map[string]string{}, VariableMeta: make([]VariableRef, 0, len(cfg.Variables)),
		Capabilities: resolved.tool.Capabilities, ModelService: resolved.modelService,
	}
	if execution.Capabilities == nil {
		execution.Capabilities = []machine.Capability{}
	}

	skills, skillSetVersion, err := s.resolveExecutionSkills(ctx, q, workspaceID, cfg.Skills)
	if err != nil {
		return Execution{}, err
	}
	execution.Skills = skills
	execution.SkillSetVersion = skillSetVersion

	runtimeSkills, err := s.executionRuntimeSkills(ctx, q, workspaceID, resolved.machineID, slotCfg.Tool,
		cfg.RuntimeSkills, resolved.runtimeSkillsJSON, resolved.hasRuntimeSkills)
	if err != nil {
		return Execution{}, err
	}
	execution.RuntimeSkills = runtimeSkills

	if err := s.resolveExecutionMcpAndVars(ctx, q, workspaceID, cfg.McpServers, cfg.Variables, &execution); err != nil {
		return Execution{}, err
	}
	return execution, nil
}

// resolveExecutionSkills batch-loads skill metadata once and resolves each bound skill's content.
func (s *Service) resolveExecutionSkills(ctx context.Context, q sqlkit.Querier, workspaceID string, bindings []skillBinding) ([]ResolvedSkill, string, error) {
	if len(bindings) == 0 {
		return []ResolvedSkill{}, "", nil
	}
	allIDs := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		allIDs = append(allIDs, binding.ID)
	}
	refs, err := s.skills.RefsWith(ctx, q, workspaceID, sqlkit.UniqueNonEmpty(allIDs))
	if err != nil {
		return nil, "", err
	}

	skills := make([]ResolvedSkill, 0, len(bindings))
	skillVersions := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		targetVersion := binding.Version
		ref, hasRef := refs[binding.ID]
		if binding.FollowLatest {
			if !hasRef || ref.Deleted {
				return nil, "", v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "skill_unavailable", "skill_id": binding.ID, "version": binding.Version,
				})
			}
			targetVersion = ref.Version
		}
		content, missing, err := s.skills.ResolveContentWith(ctx, q, workspaceID, binding.ID, targetVersion)
		if err != nil {
			return nil, "", err
		}
		if missing {
			return nil, "", v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "skill_unavailable", "skill_id": binding.ID, "version": targetVersion,
			})
		}
		skills = append(skills, ResolvedSkill{
			ID: binding.ID, Name: ref.Name, Version: targetVersion, Content: content,
		})
		skillVersions = append(skillVersions, binding.ID[:8]+"@"+strconv.Itoa(targetVersion))
	}
	sort.Strings(skillVersions)
	return skills, strings.Join(skillVersions, ","), nil
}

// resolveExecutionMcpAndVars batch-loads MCP connections and secret ciphertexts in at most two
// queries while preserving per-item validation order and error codes.
func (s *Service) resolveExecutionMcpAndVars(ctx context.Context, q sqlkit.Querier, workspaceID string,
	mcpBindings []mcpBinding, variables []variableEntry, execution *Execution) error {

	type storedConnection struct {
		name       string
		endpoint   string
		configJSON []byte
		secretID   *string
		deleted    bool
	}
	conns := map[string]storedConnection{}
	if len(mcpBindings) > 0 {
		connIDs := make([]string, 0, len(mcpBindings))
		for _, b := range mcpBindings {
			connIDs = append(connIDs, b.ConnectionID)
		}
		loaded, err := sqlkit.QueryMap(ctx, q, `
			SELECT id::text, name, endpoint, config, secret_id::text, deleted_at IS NOT NULL
			FROM connections WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
			func(sc sqlkit.Scanner) (string, storedConnection, error) {
				var id string
				var c storedConnection
				err := sc.Scan(&id, &c.name, &c.endpoint, &c.configJSON, &c.secretID, &c.deleted)
				return id, c, err
			}, workspaceID, sqlkit.UniqueNonEmpty(connIDs))
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		conns = loaded
	}

	secretIDs := make([]string, 0, len(mcpBindings)+len(variables))
	for _, b := range mcpBindings {
		if c, ok := conns[b.ConnectionID]; ok && !c.deleted && c.secretID != nil && *c.secretID != "" {
			secretIDs = append(secretIDs, *c.secretID)
		}
	}
	for _, entry := range variables {
		if entry.HasValue && entry.Secret && entry.SecretID != "" {
			secretIDs = append(secretIDs, entry.SecretID)
		}
	}
	ciphertexts := map[string][]byte{}
	if uniqueSecrets := sqlkit.UniqueNonEmpty(secretIDs); len(uniqueSecrets) > 0 && s.vault != nil {
		loaded, err := sqlkit.QueryMap(ctx, q, `
			SELECT id::text, ciphertext FROM secrets
			WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND cleared_at IS NULL`,
			func(sc sqlkit.Scanner) (string, []byte, error) {
				var id string
				var ct []byte
				err := sc.Scan(&id, &ct)
				return id, ct, err
			}, workspaceID, uniqueSecrets)
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		ciphertexts = loaded
	}

	for _, b := range mcpBindings {
		c, ok := conns[b.ConnectionID]
		if !ok || c.deleted {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "connection_unavailable", "connection_id": b.ConnectionID,
			})
		}
		injection := McpInjection{ConnectionID: b.ConnectionID, Name: c.name, Endpoint: c.endpoint}
		if len(c.configJSON) > 0 {
			if err := json.Unmarshal(c.configJSON, &injection.Config); err != nil {
				return v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_connection_config"})
			}
		}
		if c.secretID != nil && *c.secretID != "" {
			secret, err := s.decryptLoadedSecret(*c.secretID, ciphertexts)
			if err != nil {
				return err
			}
			injection.Secret = secret
		}
		execution.McpServers = append(execution.McpServers, injection)
	}

	for _, entry := range variables {
		execution.VariableMeta = append(execution.VariableMeta, VariableRef{
			Key: entry.Key, Secret: entry.Secret, Configured: entry.HasValue, Version: entry.Version,
		})
		if !entry.HasValue {
			continue
		}
		if entry.Secret {
			value, err := s.decryptLoadedSecret(entry.SecretID, ciphertexts)
			if err != nil {
				return err
			}
			execution.Variables[entry.Key] = value
			continue
		}
		execution.Variables[entry.Key] = entry.Value
	}
	return nil
}

func (s *Service) decryptLoadedSecret(secretID string, ciphertexts map[string][]byte) (string, error) {
	if s.vault == nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	ciphertext, ok := ciphertexts[secretID]
	if !ok {
		return "", v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"secret_id": secretID})
	}
	plaintext, err := s.vault.Open(ciphertext)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"secret_id": secretID})
	}
	return string(plaintext), nil
}

// executionRuntimeSkills expands the agent's toggles into the full runnable set on the current machine.
func (s *Service) executionRuntimeSkills(ctx context.Context, q sqlkit.Querier, workspaceID, machineID, tool string,
	configured []RuntimeSkillToggle, preloaded []byte, hasPreloaded bool) ([]RuntimeSkillToggle, error) {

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
	raw := preloaded
	if !hasPreloaded {
		var err error
		raw, err = sqlkit.QueryScalar[[]byte](ctx, q, `
			SELECT runtime_skills FROM machines WHERE workspace_id = $1 AND id = $2`,
			workspaceID, machineID)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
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
			enabled = false
		}
		out = append(out, RuntimeSkillToggle{Tool: tool, Name: item.Name, Path: item.Path, Enabled: enabled})
	}
	if toolSkills == 0 {
		return nil, nil
	}
	for _, item := range configured {
		if item.Tool != tool || seen[item.Path] {
			continue
		}
		seen[item.Path] = true
		out = append(out, item)
	}
	return out, nil
}
