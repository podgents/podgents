package agent

import (
	"context"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type pendingAgent struct {
	row agentRow
	cfg storedConfig
}

type renderDeps struct {
	skillRefs      map[string]skill.Ref
	connectionRefs map[string]McpRef
	machines       map[string]machineRef
	ownerMachines  map[string]string
	quotas         map[string]map[string]v1.ToolQuota
	slotStates     map[string]map[string]slotHealth
	access         viewerAccess
	service        modelcfg.View
}

func (s *Service) loadRenderDeps(ctx context.Context, workspaceID, viewerID string, skillIDs, connectionIDs []string) (renderDeps, error) {
	skillRefs, err := s.skills.Refs(ctx, workspaceID, sqlkit.UniqueNonEmpty(skillIDs))
	if err != nil {
		return renderDeps{}, err
	}
	connectionRefs, err := s.connectionRefs(ctx, workspaceID, sqlkit.UniqueNonEmpty(connectionIDs))
	if err != nil {
		return renderDeps{}, err
	}
	machines, err := s.machineRefs(ctx, workspaceID)
	if err != nil {
		return renderDeps{}, err
	}
	quotas, err := s.loadMachineToolQuotas(ctx, workspaceID)
	if err != nil {
		return renderDeps{}, err
	}
	slotStates, err := s.loadSlotStates(ctx, workspaceID)
	if err != nil {
		return renderDeps{}, err
	}
	access, err := s.viewerAccess(ctx, workspaceID, viewerID)
	if err != nil {
		return renderDeps{}, err
	}
	return renderDeps{
		skillRefs:      skillRefs,
		connectionRefs: connectionRefs,
		machines:       machines,
		ownerMachines:  localMachinesByOwner(machines),
		quotas:         quotas,
		slotStates:     slotStates,
		access:         access,
		service:        s.modelServiceView(ctx, workspaceID),
	}, nil
}

func (s *Service) attachBotSummaries(ctx context.Context, workspaceID string, items []Agent) {
	if s.bots == nil || len(items) == 0 {
		return
	}
	summaries, err := s.bots.LoadAgentSummaries(ctx, workspaceID, items)
	if err != nil {
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("bot_summary_load_failed", "workspace_id", workspaceID, "error", err)
		}
		return
	}
	for i := range items {
		if summary, ok := summaries[items[i].ID]; ok {
			copySummary := summary
			items[i].Bot = &copySummary
		}
	}
}

func (s *Service) attachIntegrationSummaries(ctx context.Context, workspaceID string, items []Agent) {
	if s.integrations == nil || len(items) == 0 {
		return
	}
	summaries, err := s.integrations.LoadAgentIntegrationSummaries(ctx, workspaceID, items)
	if err != nil {
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("integration_summary_load_failed", "workspace_id", workspaceID, "error", err)
		}
		return
	}
	for i := range items {
		if list, ok := summaries[items[i].ID]; ok && len(list) > 0 {
			items[i].Integrations = list
		}
	}
}

func (s *Service) render(row agentRow, cfg storedConfig, deps renderDeps, access agentAccess) Agent {
	pool := hydratePoolWithIndex(row.ID, row.CreatedBy, cfg.effectivePool(), deps.machines, deps.ownerMachines,
		deps.quotas, deps.slotStates, deps.service, s.now())
	primary := pool.primarySlot()
	item := Agent{
		ID:                        row.ID,
		Name:                      row.Name,
		Description:               row.Description,
		Visibility:                row.Visibility,
		Public:                    row.Visibility == "public",
		Enabled:                   row.Enabled,
		ConfigVersion:             row.ConfigVersion,
		RuntimeKind:               cfg.RuntimeKind,
		Tool:                      row.Tool,
		Model:                     cfg.Model,
		ThinkingLevel:             cfg.ThinkingLevel,
		FastMode:                  cfg.FastMode,
		LaunchArgs:                cfg.LaunchArgs,
		RuntimePool:               pool,
		RolePrompt:                cfg.RolePrompt,
		WorkDir:                   cfg.WorkDir,
		MyPermissionPoints:        access.points,
		GrantablePermissionPoints: access.grantable,
		CanUse:                    access.canUse,
		Skills:                    make([]SkillRef, 0, len(cfg.Skills)),
		RuntimeSkills:             make([]RuntimeSkillToggle, 0, len(cfg.RuntimeSkills)),
		McpServers:                make([]McpRef, 0, len(cfg.McpServers)),
		Variables:                 make([]VariableRef, 0, len(cfg.Variables)),
		Avatar:                    row.Avatar,
		CreatedBy:                 row.CreatedBy,
		CreatedAt:                 row.CreatedAt,
		UpdatedAt:                 row.UpdatedAt,
		ArchivedAt:                row.ArchivedAt,
	}
	if row.MachineID != nil {
		item.MachineID = *row.MachineID
	}
	if item.LaunchArgs == nil {
		item.LaunchArgs = []string{}
	}
	item.RuntimeSkills = append(item.RuntimeSkills, cfg.RuntimeSkills...)
	for _, binding := range cfg.Skills {
		ref := SkillRef{ID: binding.ID, Version: binding.Version, FollowLatest: binding.FollowLatest}
		if resolved, ok := deps.skillRefs[binding.ID]; ok {
			ref.Name = resolved.Name
			ref.LatestVersion = resolved.Version
			ref.Available = !resolved.Deleted
			if binding.FollowLatest && !resolved.Deleted {
				ref.Version = resolved.Version
			}
		}
		item.Skills = append(item.Skills, ref)
	}
	for _, binding := range cfg.McpServers {
		ref := McpRef{ConnectionID: binding.ConnectionID}
		if resolved, ok := deps.connectionRefs[binding.ConnectionID]; ok {
			ref.Name = resolved.Name
			ref.Endpoint = resolved.Endpoint
			ref.Available = resolved.Available
		}
		item.McpServers = append(item.McpServers, ref)
	}
	for _, entry := range cfg.Variables {
		item.Variables = append(item.Variables, VariableRef{
			Key: entry.Key, Secret: entry.Secret, Configured: entry.HasValue, Version: entry.Version,
		})
	}
	if primary.Runtime != nil {
		item.Runtime = primary.Runtime
	}
	if primary.ModelService != nil {
		item.ModelService = primary.ModelService
	}
	if item.Runtime == nil && cfg.RuntimeKind == RuntimeKindLocal {
		targetID := ""
		if row.MachineID != nil {
			targetID = *row.MachineID
		}
		machineID, found := resolveLocalMachineWithIndex(deps.machines, deps.ownerMachines, row.CreatedBy, targetID)
		item.Runtime, item.ModelService = localRuntimeSummary(machineID, found, cfg.Model, deps.machines, deps.service)
	} else if item.Runtime == nil && row.MachineID != nil {
		if cfg.RuntimeKind == RuntimeKindOfficial {
			item.Runtime, item.ModelService = officialRuntimeSummary(*row.MachineID, cfg.Model, deps.machines, deps.service)
		} else {
			item.Runtime = runtimeSummary(*row.MachineID, row.Tool, deps.machines)
		}
	}
	return item
}
