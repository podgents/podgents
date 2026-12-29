package agent

import (
	"context"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/naming"
)

// Duplicate copies an agent's current configuration into a new agent owned by the actor.
// Sensitive variable values are not carried over; their keys remain unset in the copy.
func (s *Service) Duplicate(ctx context.Context, workspaceID, actorID, agentID string, managesAny bool, meta RequestMeta) (Agent, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	row, err := s.loadStandardAgent(ctx, workspaceID, agentID)
	if err != nil {
		return Agent{}, err
	}
	if row.Visibility != "public" && row.CreatedBy != actorID && !managesAny {
		return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	cfg, err := s.loadConfig(ctx, row.ID, row.ConfigVersion)
	if err != nil {
		return Agent{}, err
	}
	name, err := s.copyName(ctx, workspaceID, row.Name)
	if err != nil {
		return Agent{}, err
	}

	pool := cfg.effectivePool()
	in := Write{
		Name:          name,
		Description:   row.Description,
		RuntimeKind:   cfg.RuntimeKind,
		Visibility:    cfg.Visibility,
		Tool:          cfg.Tool,
		Model:         cfg.Model,
		ThinkingLevel: cfg.ThinkingLevel,
		FastMode:      cfg.FastMode,
		LaunchArgs:    append([]string{}, cfg.LaunchArgs...),
		RuntimePool:   &pool,
		RolePrompt:    cfg.RolePrompt,
		WorkDir:       cfg.WorkDir,
		RuntimeSkills: append([]RuntimeSkillToggle{}, cfg.RuntimeSkills...),
		Enabled:       &cfg.Enabled,
		Avatar:        row.Avatar,
	}
	if cfg.MachineID != nil {
		in.MachineID = *cfg.MachineID
	}
	for _, binding := range cfg.Skills {
		in.Skills = append(in.Skills, binding.ID)
		if binding.FollowLatest {
			in.FollowLatestSkills = append(in.FollowLatestSkills, binding.ID)
		}
	}
	for _, binding := range cfg.McpServers {
		in.McpServers = append(in.McpServers, binding.ConnectionID)
	}
	for _, variable := range cfg.Variables {
		item := VariableWrite{Key: variable.Key, Secret: variable.Secret, Operation: "clear"}
		if !variable.Secret && variable.HasValue {
			item.Operation = "set"
			item.Value = variable.Value
		}
		in.Variables = append(in.Variables, item)
	}
	return s.Create(ctx, workspaceID, actorID, in, meta)
}

// copyName picks the first unused "<name> (n)" among live agents in the workspace.
func (s *Service) copyName(ctx context.Context, workspaceID, base string) (string, error) {
	taken, err := s.liveNameTaken(ctx, s.pool, workspaceID, "")
	if err != nil {
		return "", err
	}
	name, ok := naming.Copy(base, 80, taken)
	if !ok {
		return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
	}
	return name, nil
}
