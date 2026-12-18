package agent

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

var (
	variableKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	modelPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)
)

const (
	maxRolePromptRunes     = 20000
	maxDescriptionRunes    = 200
	maxVariables           = 64
	maxVariableValue       = 4096
	maxLaunchArgs          = 32
	maxLaunchArgRunes      = 200
	maxLaunchArgsRunes     = 2000
	maxRuntimeSkillToggles = 100
)

// validateConfig validates and normalizes a full agent configuration without persisting the agent row.
func (s *Service) validateConfig(ctx context.Context, tx pgx.Tx, workspaceID, actorID, ownerID, agentID string,
	in Write, previous *storedConfig) (storedConfig, error) {

	var cfg storedConfig
	cfg.Name = strings.TrimSpace(in.Name)
	if cfg.Name == "" || utf8.RuneCountInString(cfg.Name) > 80 {
		return storedConfig{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	switch in.Visibility {
	case "private", "public":
		cfg.Visibility = in.Visibility
	default:
		return storedConfig{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "visibility"})
	}
	if agentID != "" && cfg.Visibility != "private" {
		botEnabled, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS (
				SELECT 1 FROM agent_bots
				WHERE workspace_id = $1 AND agent_id = $2 AND enabled = true
			)`, workspaceID, agentID)
		if err != nil {
			return storedConfig{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if botEnabled {
			return storedConfig{}, unsupportedConfig("visibility", "bot_private_only", "visibility",
				"Bot 仅支持私有可见性", nil)
		}
	}
	cfg.RolePrompt = in.RolePrompt
	if utf8.RuneCountInString(cfg.RolePrompt) > maxRolePromptRunes {
		return storedConfig{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "role_prompt"})
	}
	if err := validateWorkDir(in.WorkDir); err != nil {
		return storedConfig{}, err
	}
	cfg.WorkDir = strings.TrimSpace(in.WorkDir)
	cfg.Enabled = true
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}

	pool, tool, err := s.validatePool(ctx, tx, workspaceID, ownerID, cfg.Visibility, in, previous)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.RuntimePool = pool
	primary := pool.primarySlot()
	cfg.RuntimeKind = primary.RuntimeKind
	cfg.Tool = primary.Tool
	cfg.Model = primary.Model
	cfg.ThinkingLevel = primary.ThinkingLevel
	cfg.FastMode = primary.FastMode
	cfg.LaunchArgs = append([]string{}, primary.LaunchArgs...)
	if primary.MachineID != "" {
		mID := primary.MachineID
		cfg.MachineID = &mID
	}

	checkCapability := func(capability, field string) error {
		if (cfg.RuntimeKind == RuntimeKindOfficial || cfg.RuntimeKind == RuntimeKindLocal) && tool.Tool == "" {
			return nil
		}
		return requireCapability(tool, capability, field)
	}

	skillIDs := in.Skills
	if previous == nil && skillIDs == nil && s.skills != nil {
		isDesktopPi, err := s.isDesktopPiPool(ctx, tx, workspaceID, pool)
		if err != nil {
			return storedConfig{}, err
		}
		if isDesktopPi && (tool.Tool == "" || toolHasCapability(tool, "skills")) {
			defaults, err := s.skills.BuiltinSkillIDs(ctx, workspaceID)
			if err != nil {
				return storedConfig{}, err
			}
			skillIDs = defaults
		}
	}
	skills, err := s.normalizeSkills(ctx, workspaceID, skillIDs, in.FollowLatestSkills)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.Skills = skills
	if len(skills) > 0 {
		if err := checkCapability("skills", "skills"); err != nil {
			return storedConfig{}, err
		}
	}
	if cfg.Model != "" {
		if err := checkCapability("model_select", "model"); err != nil {
			return storedConfig{}, err
		}
	}
	runtimeSkills, err := normalizeRuntimeSkills(in.RuntimeSkills, cfg.Tool)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.RuntimeSkills = runtimeSkills
	if len(runtimeSkills) > 0 {
		if err := checkCapability("skills", "runtime_skills"); err != nil {
			return storedConfig{}, err
		}
	}
	mcpServers, err := s.normalizeMcpServers(ctx, tx, workspaceID, in.McpServers)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.McpServers = mcpServers
	if len(mcpServers) > 0 {
		if err := checkCapability("mcp", "mcp_servers"); err != nil {
			return storedConfig{}, err
		}
	}

	var previousVariables []variableEntry
	if previous != nil {
		previousVariables = previous.Variables
	}
	variables, err := s.normalizeVariables(ctx, tx, workspaceID, agentID, in.Variables, previousVariables)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.Variables = variables
	cfg.CreatedBy = actorID
	cfg.CreatedAt = s.now()
	return cfg, nil
}

// normalizeDescription collapses the responsibility blurb to one line and enforces the length cap.
func normalizeDescription(raw string) (string, error) {
	description := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(description) > maxDescriptionRunes {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "description"})
	}
	return description, nil
}

func validateWorkDir(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if utf8.RuneCountInString(value) > 512 || strings.HasPrefix(value, "/") || strings.ContainsRune(value, 0) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "work_dir"})
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "work_dir", "reason": "path_traversal",
			})
		}
	}
	return nil
}

// normalizeRuntimeSkills validates and deduplicates runtime skill toggles for the configured tool.
func normalizeRuntimeSkills(items []RuntimeSkillToggle, tool string) ([]RuntimeSkillToggle, error) {
	if len(items) > maxRuntimeSkillToggles {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]RuntimeSkillToggle, 0, len(items))
	for _, item := range items {
		entryTool := strings.TrimSpace(item.Tool)
		if entryTool != tool {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.tool"})
		}
		name := strings.TrimSpace(item.Name)
		if name == "" || utf8.RuneCountInString(name) > 80 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.name"})
		}
		skillPath := strings.TrimSpace(item.Path)
		if skillPath == "" || utf8.RuneCountInString(skillPath) > 512 || strings.ContainsRune(skillPath, 0) {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.path"})
		}
		if _, ok := seen[skillPath]; ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
		}
		seen[skillPath] = struct{}{}
		out = append(out, RuntimeSkillToggle{Tool: entryTool, Name: name, Path: skillPath, Enabled: item.Enabled})
	}
	return out, nil
}

// normalizeLaunchArgs validates custom launch args without re-tokenizing or trimming inner whitespace.
func normalizeLaunchArgs(items []string) ([]string, error) {
	if len(items) > maxLaunchArgs {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "launch_args", "reason": "too_many", "max": maxLaunchArgs,
		})
	}
	out := make([]string, 0, len(items))
	total := 0
	for _, item := range items {
		if item == "" {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "empty_argument",
			})
		}
		n := utf8.RuneCountInString(item)
		if n > maxLaunchArgRunes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "argument_too_long", "max": maxLaunchArgRunes,
			})
		}
		if strings.ContainsAny(item, "\x00\r\n") {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "invalid_character",
			})
		}
		total += n
		if total > maxLaunchArgsRunes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "too_long", "max": maxLaunchArgsRunes,
			})
		}
		out = append(out, item)
	}
	return out, nil
}

func normalizePermissionPoints(points []string) ([]string, error) {
	seen := make(map[string]struct{}, len(points))
	out := make([]string, 0, len(points))
	for _, raw := range points {
		point := v1.PermissionPoint(strings.TrimSpace(raw))
		if point == "" {
			continue
		}
		if _, ok := v1.PermissionSpecFor(point); !ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "permission_points", "reason": "unknown_permission_point", "point": string(point),
			})
		}
		if _, ok := seen[string(point)]; ok {
			continue
		}
		seen[string(point)] = struct{}{}
		out = append(out, string(point))
	}
	return out, nil
}

func (s *Service) isDesktopPiPool(ctx context.Context, q sqlkit.Querier, workspaceID string, pool RuntimePool) (bool, error) {
	var machineIDs []string
	for _, slot := range pool.Slots {
		if !slot.Enabled {
			continue
		}
		if slot.RuntimeKind == RuntimeKindLocal {
			return true, nil
		}
		if slot.RuntimeKind == RuntimeKindMachine && slot.Tool == "pi" && slot.MachineID != "" {
			machineIDs = append(machineIDs, slot.MachineID)
		}
	}
	if len(machineIDs) == 0 {
		return false, nil
	}
	count, err := sqlkit.QueryScalar[int](ctx, q, `
		SELECT count(*) FROM machines
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND kind = 'desktop' AND revoked_at IS NULL`,
		workspaceID, machineIDs)
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return count > 0, nil
}

func toolHasCapability(tool machine.Tool, capability string) bool {
	for _, item := range tool.Capabilities {
		if item.Name == capability {
			return item.Status == "supported"
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func isMaskedValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r != '•' && r != '*' && r != '·' && r != '.' {
			return false
		}
	}
	return true
}
