package agent

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// DirectModelBasePermissions are the basic collaboration points granted to direct-model runs
// within the originating user's own role permissions.
var DirectModelBasePermissions = []v1.PermissionPoint{
	v1.PermTopicMessage,
	v1.PermTopicManage,
	v1.PermFileUpload,
	v1.PermFileDownload,
}

func directModelGrantPoints(userPermissions []v1.PermissionPoint) []string {
	out := make([]string, 0, len(DirectModelBasePermissions))
	for _, point := range DirectModelBasePermissions {
		if v1.HasPermission(userPermissions, point) {
			out = append(out, string(point))
		}
	}
	return out
}

// PrepareDirectModel provisions workspace runtime prerequisites before opening a transaction.
func (s *Service) PrepareDirectModel(ctx context.Context, workspaceID string, spec modelcfg.ResolvedDirectModel) error {
	if strings.TrimSpace(spec.RuntimeKind) != RuntimeKindOfficial {
		return nil
	}
	return s.provisionOfficialForWorkspace(ctx, workspaceID, Write{RuntimeKind: RuntimeKindOfficial})
}

// CreateDirectModelTx validates and creates a hidden direct-model entity inside the caller's tx.
func (s *Service) CreateDirectModelTx(ctx context.Context, tx pgx.Tx, workspaceID, actorID, visibility string,
	spec modelcfg.ResolvedDirectModel) (modelcfg.DirectModelInfo, error) {

	label := strings.TrimSpace(spec.Label)
	if label == "" {
		label = strings.TrimSpace(spec.Model)
	}
	if label == "" {
		label = strings.TrimSpace(spec.Tool)
	}
	if label == "" || utf8.RuneCountInString(label) > 80 {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "direct_model.label"})
	}
	slot, pool, err := s.validateDirectModelSlotTx(ctx, tx, workspaceID, actorID, visibility, spec, nil)
	if err != nil {
		return modelcfg.DirectModelInfo{}, err
	}
	runtimePoolJSON, _ := json.Marshal(pool)
	var machineID any
	if slot.MachineID != "" {
		machineID = slot.MachineID
	}

	var agentID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO agents (
			workspace_id, kind, name, description, visibility, runtime_kind,
			machine_id, tool, enabled, avatar, runtime_pool, config_version, created_by
		) VALUES ($1, $2, $3, '', $4, $5, $6, $7, true, '', $8, 1, $9)
		RETURNING id::text`,
		workspaceID, KindDirectModel, label, visibility, slot.RuntimeKind, machineID, slot.Tool, runtimePoolJSON, actorID,
	).Scan(&agentID); err != nil {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_config_versions (
			workspace_id, agent_id, version, name, runtime_kind, visibility, machine_id, tool, model,
			thinking_level, fast_mode, launch_args, runtime_pool, role_prompt, work_dir, enabled,
			skills, runtime_skills, mcp_servers, variables, created_by
		) VALUES ($1,$2,1,$3,$4,$5,$6,$7,$8,$9,$10,'[]'::jsonb,$11,'','',true,
			'[]'::jsonb,'[]'::jsonb,'[]'::jsonb,'[]'::jsonb,$12)`,
		workspaceID, agentID, label, slot.RuntimeKind, visibility, machineID, slot.Tool, slot.Model,
		slot.ThinkingLevel, slot.FastMode, runtimePoolJSON, actorID); err != nil {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	return modelcfg.DirectModelInfo{
		AgentID:       agentID,
		PresetID:      spec.PresetID,
		Label:         label,
		RuntimeKind:   slot.RuntimeKind,
		MachineID:     slot.MachineID,
		Tool:          slot.Tool,
		Model:         slot.Model,
		ThinkingLevel: slot.ThinkingLevel,
		FastMode:      slot.FastMode,
	}, nil
}

// UpdateDirectModelTx updates a topic's managed direct-model entity and appends a new config version.
func (s *Service) UpdateDirectModelTx(ctx context.Context, tx pgx.Tx, workspaceID, actorID, agentID, visibility string,
	spec modelcfg.ResolvedDirectModel) (modelcfg.DirectModelInfo, error) {

	var createdBy string
	var currentVersion int
	err := tx.QueryRow(ctx, `
		SELECT created_by::text, config_version
		FROM agents
		WHERE workspace_id = $1 AND id = $2 AND kind = $3 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, agentID, KindDirectModel).Scan(&createdBy, &currentVersion)
	if sqlkit.IsNotFound(err) {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	previous, err := loadConfigTx(ctx, tx, agentID, currentVersion)
	if err != nil {
		return modelcfg.DirectModelInfo{}, err
	}

	label := strings.TrimSpace(spec.Label)
	if label == "" {
		label = strings.TrimSpace(spec.Model)
	}
	if label == "" {
		label = strings.TrimSpace(spec.Tool)
	}
	if label == "" || utf8.RuneCountInString(label) > 80 {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "direct_model.label"})
	}
	slot, pool, err := s.validateDirectModelSlotTx(ctx, tx, workspaceID, createdBy, visibility, spec, &previous)
	if err != nil {
		return modelcfg.DirectModelInfo{}, err
	}
	runtimePoolJSON, _ := json.Marshal(pool)
	var machineID any
	if slot.MachineID != "" {
		machineID = slot.MachineID
	}
	nextVersion := currentVersion + 1

	if _, err := tx.Exec(ctx, `
		UPDATE agents
		SET name = $3, visibility = $4, runtime_kind = $5, machine_id = $6, tool = $7,
		    runtime_pool = $8, config_version = $9, updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND kind = $10`,
		workspaceID, agentID, label, visibility, slot.RuntimeKind, machineID, slot.Tool,
		runtimePoolJSON, nextVersion, KindDirectModel); err != nil {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_config_versions (
			workspace_id, agent_id, version, name, runtime_kind, visibility, machine_id, tool, model,
			thinking_level, fast_mode, launch_args, runtime_pool, role_prompt, work_dir, enabled,
			skills, runtime_skills, mcp_servers, variables, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'[]'::jsonb,$12,'','',true,
			'[]'::jsonb,'[]'::jsonb,'[]'::jsonb,'[]'::jsonb,$13)`,
		workspaceID, agentID, nextVersion, label, slot.RuntimeKind, visibility, machineID, slot.Tool,
		slot.Model, slot.ThinkingLevel, slot.FastMode, runtimePoolJSON, actorID); err != nil {
		return modelcfg.DirectModelInfo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	return modelcfg.DirectModelInfo{
		AgentID:       agentID,
		PresetID:      spec.PresetID,
		Label:         label,
		RuntimeKind:   slot.RuntimeKind,
		MachineID:     slot.MachineID,
		Tool:          slot.Tool,
		Model:         slot.Model,
		ThinkingLevel: slot.ThinkingLevel,
		FastMode:      slot.FastMode,
	}, nil
}

// SyncDirectModelVisibilityTx aligns a managed direct-model entity's visibility with its owning topic.
func (s *Service) SyncDirectModelVisibilityTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, visibility string) error {
	var runtimeKind string
	var version int
	err := tx.QueryRow(ctx, `
		SELECT runtime_kind, config_version
		FROM agents
		WHERE workspace_id = $1 AND id = $2 AND kind = $3 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, agentID, KindDirectModel).Scan(&runtimeKind, &version)
	if sqlkit.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if runtimeKind == RuntimeKindLocal && visibility != "private" {
		return unsupportedConfig("visibility", "local_runtime_private", "visibility",
			"本地运行时只对本人生效", nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agents SET visibility = $3, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`, workspaceID, agentID, visibility); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agent_config_versions SET visibility = $3
		WHERE agent_id = $1 AND version = $2`, agentID, version, visibility); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// LoadDirectModels batch-loads current direct-model execution metadata for topic responses.
func (s *Service) LoadDirectModels(ctx context.Context, q sqlkit.Querier, workspaceID string, agentIDs []string) (map[string]modelcfg.DirectModelInfo, error) {
	unique := sqlkit.UniqueNonEmpty(agentIDs)
	if len(unique) == 0 {
		return map[string]modelcfg.DirectModelInfo{}, nil
	}
	if q == nil {
		q = s.pool
	}
	out, err := sqlkit.QueryMap(ctx, q, `
		SELECT a.id::text, a.name, c.runtime_kind, coalesce(c.machine_id::text, ''),
		       c.tool, c.model, c.thinking_level, c.fast_mode
		FROM agents a
		JOIN agent_config_versions c ON c.agent_id = a.id AND c.version = a.config_version
		WHERE a.workspace_id = $1 AND a.id = ANY($2::uuid[]) AND a.kind = $3 AND a.deleted_at IS NULL`,
		func(sc sqlkit.Scanner) (string, modelcfg.DirectModelInfo, error) {
			var info modelcfg.DirectModelInfo
			err := sc.Scan(&info.AgentID, &info.Label, &info.RuntimeKind, &info.MachineID,
				&info.Tool, &info.Model, &info.ThinkingLevel, &info.FastMode)
			return info.AgentID, info, err
		}, workspaceID, unique, KindDirectModel)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

func (s *Service) validateDirectModelSlotTx(ctx context.Context, tx pgx.Tx, workspaceID, ownerID, visibility string,
	spec modelcfg.ResolvedDirectModel, previous *storedConfig) (RuntimeSlot, RuntimePool, error) {

	slot := RuntimeSlot{
		ID:            "slot-1",
		Enabled:       true,
		Priority:      1,
		Weight:        1,
		RuntimeKind:   strings.TrimSpace(spec.RuntimeKind),
		MachineID:     strings.TrimSpace(spec.MachineID),
		Tool:          strings.TrimSpace(spec.Tool),
		Model:         strings.TrimSpace(spec.Model),
		ThinkingLevel: strings.TrimSpace(spec.ThinkingLevel),
		FastMode:      spec.FastMode,
		LaunchArgs:    []string{},
	}
	// Verify desktop ownership and registration when an explicit local machine ID is supplied.
	if slot.RuntimeKind == RuntimeKindLocal && slot.MachineID != "" {
		if _, _, err := s.validateLocalMachine(ctx, tx, workspaceID, ownerID, slot.MachineID); err != nil {
			return RuntimeSlot{}, RuntimePool{}, err
		}
	}
	seenIDs := map[string]bool{}
	normalized, _, err := s.validatePoolSlot(ctx, tx, workspaceID, ownerID, visibility, 0, slot, true, seenIDs, previous)
	if err != nil {
		return RuntimeSlot{}, RuntimePool{}, err
	}
	pool := RuntimePool{
		SchedulingMode: v1.SchedulePriority,
		Failover:       defaultFailoverPolicy(),
		Slots:          []RuntimeSlot{normalized},
	}
	return normalized, pool, nil
}
