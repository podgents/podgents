package agent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// configColumns lists the columns required to scan a config snapshot row in scanConfig order.
const configColumns = `version, name, runtime_kind, visibility, machine_id::text, tool, model, thinking_level,
	fast_mode, launch_args, runtime_pool, role_prompt, work_dir, enabled, skills, runtime_skills,
	mcp_servers, variables, created_by, created_at`

func (s *Service) loadAgent(ctx context.Context, workspaceID, agentID string) (agentRow, error) {
	return loadAgent(ctx, s.pool, workspaceID, agentID)
}

func loadAgent(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string) (agentRow, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return agentRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	row, err := sqlkit.QueryOne(ctx, q, `
		SELECT id, workspace_id, kind, name, description, runtime_kind, visibility, machine_id::text, tool, enabled, avatar,
		       config_version, created_by, created_at, updated_at, archived_at
		FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		func(sc sqlkit.Scanner) (agentRow, error) {
			var r agentRow
			if err := sc.Scan(&r.ID, &r.WorkspaceID, &r.Kind, &r.Name, &r.Description, &r.RuntimeKind, &r.Visibility,
				&r.MachineID, &r.Tool, &r.Enabled, &r.Avatar, &r.ConfigVersion, &r.CreatedBy,
				&r.CreatedAt, &r.UpdatedAt, &r.ArchivedAt); err != nil {
				return agentRow{}, err
			}
			if r.Kind == "" {
				r.Kind = KindStandard
			}
			r.CreatedAt = r.CreatedAt.UTC()
			r.UpdatedAt = r.UpdatedAt.UTC()
			return r, nil
		}, workspaceID, agentID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return agentRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return agentRow{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return row, nil
}

func (s *Service) loadStandardAgent(ctx context.Context, workspaceID, agentID string) (agentRow, error) {
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return agentRow{}, err
	}
	if row.Kind != KindStandard {
		return agentRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return row, nil
}

func (s *Service) loadConfig(ctx context.Context, agentID string, version int) (storedConfig, error) {
	cfg, found, err := s.loadConfigVersion(ctx, agentID, version)
	if err != nil {
		return storedConfig{}, err
	}
	if !found {
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "config_version_missing"})
	}
	return cfg, nil
}

// loadConfigVersion reads a full snapshot row; found=false means the version does not exist.
func (s *Service) loadConfigVersion(ctx context.Context, agentID string, version int) (storedConfig, bool, error) {
	cfg, err := scanConfig(s.pool.QueryRow(ctx, `
		SELECT `+configColumns+`
		FROM agent_config_versions WHERE agent_id = $1 AND version = $2`, agentID, version))
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return storedConfig{}, false, nil
		}
		return storedConfig{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return cfg, true, nil
}

func loadConfigTx(ctx context.Context, q sqlkit.Querier, agentID string, version int) (storedConfig, error) {
	cfg, err := scanConfig(q.QueryRow(ctx, `
		SELECT `+configColumns+`
		FROM agent_config_versions WHERE agent_id = $1 AND version = $2`, agentID, version))
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "config_version_missing"})
		}
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return cfg, nil
}

// scanConfig decodes a config snapshot row into storedConfig and fills nil slices with empty slices.
func scanConfig(row sqlkit.Scanner, extra ...any) (storedConfig, error) {
	var cfg storedConfig
	var skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, launchArgsJSON, runtimePoolJSON []byte
	dest := make([]any, 0, 20+len(extra))
	dest = append(dest, &cfg.Version, &cfg.Name, &cfg.RuntimeKind, &cfg.Visibility, &cfg.MachineID, &cfg.Tool, &cfg.Model,
		&cfg.ThinkingLevel, &cfg.FastMode, &launchArgsJSON, &runtimePoolJSON, &cfg.RolePrompt, &cfg.WorkDir, &cfg.Enabled,
		&skillsJSON, &runtimeSkillsJSON, &mcpJSON, &variablesJSON,
		&cfg.CreatedBy, &cfg.CreatedAt)
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return storedConfig{}, err
	}
	if err := decodeConfigJSON(&cfg, skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, launchArgsJSON, runtimePoolJSON); err != nil {
		return storedConfig{}, err
	}
	cfg.CreatedAt = cfg.CreatedAt.UTC()
	return cfg, nil
}

func decodeConfigJSON(cfg *storedConfig, skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, launchArgsJSON, runtimePoolJSON []byte) error {
	if err := json.Unmarshal(skillsJSON, &cfg.Skills); err != nil {
		return v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_skills"})
	}
	if err := json.Unmarshal(runtimeSkillsJSON, &cfg.RuntimeSkills); err != nil {
		return v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_skills"})
	}
	if err := json.Unmarshal(mcpJSON, &cfg.McpServers); err != nil {
		return v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_mcp"})
	}
	if err := json.Unmarshal(variablesJSON, &cfg.Variables); err != nil {
		return v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_variables"})
	}
	if err := json.Unmarshal(launchArgsJSON, &cfg.LaunchArgs); err != nil {
		return v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_launch_args"})
	}
	if len(runtimePoolJSON) > 0 {
		if err := json.Unmarshal(runtimePoolJSON, &cfg.RuntimePool); err != nil {
			return v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_pool"})
		}
	}
	if cfg.Skills == nil {
		cfg.Skills = []skillBinding{}
	}
	if cfg.RuntimeSkills == nil {
		cfg.RuntimeSkills = []RuntimeSkillToggle{}
	}
	if cfg.McpServers == nil {
		cfg.McpServers = []mcpBinding{}
	}
	if cfg.Variables == nil {
		cfg.Variables = []variableEntry{}
	}
	if cfg.LaunchArgs == nil {
		cfg.LaunchArgs = []string{}
	}
	return nil
}

// List returns agents visible to the caller: public ones, ones they created, or all if they can
// manage every agent. Archived agents are returned only when archived is true.
func (s *Service) List(ctx context.Context, workspaceID, viewerID string, managesAny, archived bool) ([]Agent, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT a.id, a.workspace_id, a.name, a.description, a.visibility, a.machine_id::text, a.tool,
		       a.enabled, a.avatar, a.config_version, a.created_by, a.created_at, a.updated_at, a.archived_at,
		       c.runtime_kind, c.model, c.thinking_level, c.fast_mode, c.launch_args, c.runtime_pool, c.role_prompt, c.work_dir,
		       c.skills, c.runtime_skills, c.mcp_servers, c.variables
		FROM agents a
		JOIN agent_config_versions c ON c.agent_id = a.id AND c.version = a.config_version
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL AND a.kind = 'standard'
		  AND (a.visibility = 'public' OR a.created_by = $2 OR $3)
		  AND (a.archived_at IS NOT NULL) = $4
		ORDER BY a.updated_at DESC, a.id`,
		func(sc sqlkit.Scanner) (pendingAgent, error) {
			var p pendingAgent
			var skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, launchArgsJSON, runtimePoolJSON []byte
			if err := sc.Scan(&p.row.ID, &p.row.WorkspaceID, &p.row.Name, &p.row.Description, &p.row.Visibility,
				&p.row.MachineID, &p.row.Tool, &p.row.Enabled, &p.row.Avatar, &p.row.ConfigVersion, &p.row.CreatedBy,
				&p.row.CreatedAt, &p.row.UpdatedAt, &p.row.ArchivedAt, &p.cfg.RuntimeKind, &p.cfg.Model, &p.cfg.ThinkingLevel, &p.cfg.FastMode,
				&launchArgsJSON, &runtimePoolJSON, &p.cfg.RolePrompt, &p.cfg.WorkDir, &skillsJSON,
				&runtimeSkillsJSON, &mcpJSON, &variablesJSON); err != nil {
				return pendingAgent{}, err
			}
			p.cfg.Tool = p.row.Tool
			p.cfg.Name = p.row.Name
			p.cfg.Visibility = p.row.Visibility
			p.cfg.Enabled = p.row.Enabled
			p.cfg.MachineID = p.row.MachineID
			if err := decodeConfigJSON(&p.cfg, skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, launchArgsJSON, runtimePoolJSON); err != nil {
				return pendingAgent{}, err
			}
			p.row.CreatedAt = p.row.CreatedAt.UTC()
			p.row.UpdatedAt = p.row.UpdatedAt.UTC()
			return p, nil
		}, workspaceID, viewerID, managesAny, archived)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(items) == 0 {
		return []Agent{}, nil
	}

	skillIDs := make([]string, 0)
	connectionIDs := make([]string, 0)
	for _, p := range items {
		for _, binding := range p.cfg.Skills {
			skillIDs = append(skillIDs, binding.ID)
		}
		for _, binding := range p.cfg.McpServers {
			connectionIDs = append(connectionIDs, binding.ConnectionID)
		}
	}
	deps, err := s.loadRenderDeps(ctx, workspaceID, viewerID, skillIDs, connectionIDs)
	if err != nil {
		return nil, err
	}
	out := make([]Agent, 0, len(items))
	for _, p := range items {
		out = append(out, s.render(p.row, p.cfg, deps, deps.access.forAgent(p.row.ID, p.row.CreatedBy, p.row.Visibility)))
	}
	s.attachBotSummaries(ctx, workspaceID, out)
	s.attachIntegrationSummaries(ctx, workspaceID, out)
	return out, nil
}

// CountArchived counts the archived agents the caller can see.
func (s *Service) CountArchived(ctx context.Context, workspaceID, viewerID string, managesAny bool) (int, error) {
	total, err := sqlkit.QueryScalar[int](ctx, s.pool, `
		SELECT count(*) FROM agents a
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL AND a.kind = 'standard' AND a.archived_at IS NOT NULL
		  AND (a.visibility = 'public' OR a.created_by = $2 OR $3)`, workspaceID, viewerID, managesAny)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total, nil
}

// Get returns a single agent; invisible agents are treated as not found so private configs do not leak.
func (s *Service) Get(ctx context.Context, workspaceID, agentID, viewerID string, managesAny bool) (Agent, error) {
	row, err := s.loadStandardAgent(ctx, workspaceID, agentID)
	if err != nil {
		return Agent{}, err
	}
	if row.Visibility != "public" && row.CreatedBy != viewerID && !managesAny {
		return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	cfg, err := s.loadConfig(ctx, row.ID, row.ConfigVersion)
	if err != nil {
		return Agent{}, err
	}
	skillIDs := make([]string, 0, len(cfg.Skills))
	for _, binding := range cfg.Skills {
		skillIDs = append(skillIDs, binding.ID)
	}
	connectionIDs := make([]string, 0, len(cfg.McpServers))
	for _, binding := range cfg.McpServers {
		connectionIDs = append(connectionIDs, binding.ConnectionID)
	}
	deps, err := s.loadRenderDeps(ctx, workspaceID, viewerID, skillIDs, connectionIDs)
	if err != nil {
		return Agent{}, err
	}
	rendered := s.render(row, cfg, deps, deps.access.forAgent(row.ID, row.CreatedBy, row.Visibility))
	slice := []Agent{rendered}
	s.attachBotSummaries(ctx, workspaceID, slice)
	s.attachIntegrationSummaries(ctx, workspaceID, slice)
	return slice[0], nil
}

func (s *Service) connectionRefs(ctx context.Context, workspaceID string, ids []string) (map[string]McpRef, error) {
	if len(ids) == 0 {
		return map[string]McpRef{}, nil
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT id, name, endpoint, deleted_at IS NULL FROM connections
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		func(sc sqlkit.Scanner) (string, McpRef, error) {
			var ref McpRef
			var active bool
			if err := sc.Scan(&ref.ConnectionID, &ref.Name, &ref.Endpoint, &active); err != nil {
				return "", McpRef{}, err
			}
			ref.Available = active
			return ref.ConnectionID, ref, nil
		}, workspaceID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

func (s *Service) machineRefs(ctx context.Context, workspaceID string) (map[string]machineRef, error) {
	now := s.now()
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT id, last_seen_at, coalesce(owner_user_id::text, ''), tools, bundled_tools, revoked_at
		FROM machines WHERE workspace_id = $1`,
		func(sc sqlkit.Scanner) (string, machineRef, error) {
			var id, ownerID string
			var lastSeen *time.Time
			var toolsJSON, bundledJSON []byte
			var revokedAt *time.Time
			if err := sc.Scan(&id, &lastSeen, &ownerID, &toolsJSON, &bundledJSON, &revokedAt); err != nil {
				return "", machineRef{}, err
			}
			ref := machineRef{State: machineOnlineState(lastSeen, now, s.opts.OfflineAfter), OwnerID: ownerID}
			if revokedAt != nil {
				ref.State = "revoked"
			}
			if len(toolsJSON) > 0 {
				if err := json.Unmarshal(toolsJSON, &ref.Tools); err != nil {
					return "", machineRef{}, err
				}
			}
			if len(bundledJSON) > 0 {
				if err := json.Unmarshal(bundledJSON, &ref.BundledTools); err != nil {
					return "", machineRef{}, err
				}
			}
			return id, ref, nil
		}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// liveNameTaken returns a case-insensitive predicate for names currently used by live agents.
func (s *Service) liveNameTaken(ctx context.Context, q sqlkit.Querier, workspaceID, excludeAgentID string) (func(string) bool, error) {
	w := sqlkit.NewWhere().
		AndEq("workspace_id", workspaceID).
		And("deleted_at IS NULL").
		And("archived_at IS NULL").
		AndEq("kind", KindStandard)
	if excludeAgentID != "" {
		w.And("id <> ?", excludeAgentID)
	}
	names, err := sqlkit.QueryScalars[string](ctx, q,
		"SELECT lower(name) FROM agents "+w.Clause(), w.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	used := make(map[string]struct{}, len(names))
	for _, n := range names {
		used[n] = struct{}{}
	}
	return func(candidate string) bool {
		_, ok := used[strings.ToLower(candidate)]
		return ok
	}, nil
}
