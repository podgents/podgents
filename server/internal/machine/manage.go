package machine

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
)

// List returns machine registrations in the workspace, newest first. Revoked machines are kept as history.
// Probed runtime skill inventories are omitted so the list response stays compact.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Machine, error) {
	type listRow struct {
		item           Machine
		poolCfgJSON    []byte
		poolStatusJSON []byte
	}
	now := s.now()
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT m.id, m.kind, coalesce(m.owner_user_id::text, ''), coalesce(nullif(u.display_name, ''), u.email, ''),
		       coalesce(m.revocation_reason, ''), m.name, coalesce(m.hostname, ''), m.os, m.arch,
		       coalesce(m.daemon_version, ''), m.daemon_state, m.last_seen_at,
		       m.tools, m.runtime_mcp_servers, m.runtime_skills_probed_at, m.tools_probed_at,
		       m.created_at, m.revoked_at, m.version,
		       coalesce(m.host_id, ''), m.update_capabilities, m.update_policy,
		       coalesce(m.desired_daemon_version, ''), m.update_state,
		       coalesce(m.update_target_version, ''), coalesce(m.update_error_code, ''),
		       m.update_attempts, m.update_deferred_seconds, m.update_requested_at, m.update_completed_at,
		       coalesce(m.update_operation_id::text, ''), coalesce(m.infra_version, ''),
		       m.virtual_desktop_status, m.virtual_desktop_pool_config, m.virtual_desktop_pool_status
		FROM machines m
		LEFT JOIN users u ON u.id = m.owner_user_id
		WHERE m.workspace_id = $1 AND m.kind IN ('user', 'desktop')
		ORDER BY m.created_at DESC`,
		func(sc sqlkit.Scanner) (listRow, error) {
			var r listRow
			var toolsJSON, runtimeMCPJSON, vdesktopJSON []byte
			var revokedAt *time.Time
			if err := sc.Scan(&r.item.ID, &r.item.Kind, &r.item.OwnerUserID, &r.item.OwnerName, &r.item.RevocationReason,
				&r.item.Name, &r.item.Hostname, &r.item.OS, &r.item.Arch, &r.item.DaemonVersion,
				&r.item.DaemonState, &r.item.LastSeenAt, &toolsJSON, &runtimeMCPJSON,
				&r.item.RuntimeSkillsProbedAt, &r.item.ToolsProbedAt, &r.item.CreatedAt, &revokedAt, &r.item.Version,
				&r.item.HostID, &r.item.UpdateCapabilities, &r.item.UpdatePolicy,
				&r.item.DesiredDaemonVersion, &r.item.UpdateState,
				&r.item.UpdateTargetVersion, &r.item.UpdateErrorCode,
				&r.item.UpdateAttempts, &r.item.UpdateDeferredSeconds, &r.item.UpdateRequestedAt, &r.item.UpdateCompletedAt,
				&r.item.UpdateOperationID, &r.item.InfraVersion, &vdesktopJSON, &r.poolCfgJSON, &r.poolStatusJSON); err != nil {
				return r, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if len(vdesktopJSON) > 0 {
				var vd v1.VirtualDesktopStatus
				if err := json.Unmarshal(vdesktopJSON, &vd); err == nil {
					r.item.VirtualDesktop = &vd
				}
			}
			r.item.Tools = []Tool{}
			if len(toolsJSON) > 0 {
				if err := json.Unmarshal(toolsJSON, &r.item.Tools); err != nil {
					return r, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
				}
				if r.item.Tools == nil {
					r.item.Tools = []Tool{}
				}
				normalizeStoredCapabilityStatuses(r.item.Tools)
			}
			r.item.RuntimeSkills = []RuntimeSkill{}
			r.item.RuntimeMCPServers = []RuntimeMCPServer{}
			if len(runtimeMCPJSON) > 0 {
				if err := json.Unmarshal(runtimeMCPJSON, &r.item.RuntimeMCPServers); err != nil {
					return r, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_mcp"})
				}
				if r.item.RuntimeMCPServers == nil {
					r.item.RuntimeMCPServers = []RuntimeMCPServer{}
				}
			}
			if r.item.RuntimeSkillsProbedAt != nil {
				utc := r.item.RuntimeSkillsProbedAt.UTC()
				r.item.RuntimeSkillsProbedAt = &utc
			}
			if r.item.ToolsProbedAt != nil {
				utc := r.item.ToolsProbedAt.UTC()
				r.item.ToolsProbedAt = &utc
			}
			r.item.CreatedAt = r.item.CreatedAt.UTC()
			if r.item.LastSeenAt != nil {
				utc := r.item.LastSeenAt.UTC()
				r.item.LastSeenAt = &utc
			}
			if revokedAt != nil {
				r.item.DaemonState = "offline"
				r.item.Registrations = []Registration{{WorkspaceID: workspaceID, State: "revoked"}}
			} else {
				r.item.DaemonState = deriveState(r.item.LastSeenAt, now, s.opts.OfflineAfter)
				r.item.Registrations = []Registration{{WorkspaceID: workspaceID, State: "active"}}
			}
			return r, nil
		}, workspaceID)
	if err != nil {
		return nil, wrapAPIError(err, v1.ErrUnavailable)
	}
	if len(rows) == 0 {
		return []Machine{}, nil
	}

	// Rows are already closed before auxiliary batch queries, avoiding holding two pool connections at once.
	poolCounts := vdesktoppool.MachinePoolCounts(ctx, s.pool, workspaceID)
	quotasByMachine, err := loadWorkspaceQuotas(ctx, s.pool, workspaceID)
	if err != nil {
		return nil, err
	}

	out := make([]Machine, len(rows))
	for i, r := range rows {
		item := r.item
		counts := poolCounts[item.ID]
		item.VirtualDesktopPool = vdesktoppool.BuildPoolSummary(r.poolCfgJSON, r.poolStatusJSON, counts[0], counts[1], s.opts.DefaultVDesktopImage)
		if quotas := quotasByMachine[item.ID]; len(quotas) > 0 {
			item.ToolQuotas = quotas
			byTool := make(map[string]v1.ToolQuota, len(quotas))
			for _, q := range quotas {
				byTool[q.Tool] = q
			}
			for j := range item.Tools {
				if q, ok := byTool[item.Tools[j].Tool]; ok {
					copyQ := q
					item.Tools[j].Quota = &copyQ
				}
			}
		}
		out[i] = item
	}
	return out, nil
}

// RequestToolProbe marks the machine as needing a tool catalog re-detection.
func (s *Service) RequestToolProbe(ctx context.Context, workspaceID, machineID string) error {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE machines
		SET tool_probe_requested_at = COALESCE(tool_probe_requested_at, now()), updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// RuntimeSkills returns runtime skill metadata for a machine (without content).
func (s *Service) RuntimeSkills(ctx context.Context, workspaceID, machineID string) ([]RuntimeSkill, error) {
	items, _, err := s.ProbeRuntimeSkills(ctx, workspaceID, machineID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Content = ""
	}
	return items, nil
}

// deriveState derives online state from last contact; client-claimed state is not used.
func deriveState(lastSeen *time.Time, now time.Time, offlineAfter time.Duration) string {
	if lastSeen == nil {
		return "unknown"
	}
	if now.Sub(*lastSeen) <= offlineAfter {
		return "online"
	}
	return "offline"
}

// Revoke removes the platform binding between a machine and a workspace without destroying the real machine.
func (s *Service) Revoke(ctx context.Context, workspaceID, machineID, actorID string, meta RequestMeta) (RevokeResult, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return RevokeResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		now := s.now()
		kind, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT kind FROM machines WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, machineID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if kind == "official" {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "official_runtime_managed"})
		}
		tag, err := tx.Exec(ctx, `
			UPDATE machines
			SET revocation_reason = CASE WHEN revoked_at IS NULL THEN 'admin_revoked' ELSE revocation_reason END,
			    revoked_at = coalesce(revoked_at, $3),
			    daemon_state = 'offline',
			    version = version + 1,
			    updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID, now)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, $3)
			WHERE workspace_id = $1 AND machine_id = $2`, workspaceID, machineID, now); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if s.opts.Repositories != nil {
			if err := s.opts.Repositories.RemoveMachine(ctx, tx, workspaceID, machineID); err != nil {
				return err
			}
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.revoke", TargetKind: "machine", TargetID: machineID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"kind": kind, "detail": "解除平台绑定，不销毁真实机器"},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return RevokeResult{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return RevokeResult{
		MachineID: machineID,
		State:     "revoked",
		Detail:    "已解除平台绑定；真实机器与同机其他空间登记不受影响",
	}, nil
}

// Restore lifts an administrative revocation block on a desktop machine so its owner can reconnect.
func (s *Service) Restore(ctx context.Context, workspaceID, machineID, actorID string, meta RequestMeta) (RestoreResult, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var kind, ownerUserID string
		var revokedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT kind, coalesce(owner_user_id::text, ''), revoked_at
			FROM machines WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, machineID).Scan(&kind, &ownerUserID, &revokedAt)
		if sqlkit.IsNotFound(err) {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if kind != "desktop" {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_not_restorable"})
		}
		if revokedAt == nil {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_already_active"})
		}
		now := s.now()
		if _, err := tx.Exec(ctx, `
			UPDATE machines
			SET revocation_reason = 'restored', version = version + 1, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, machineID, now); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.restore", TargetKind: "machine", TargetID: machineID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"kind": "desktop", "owner_user_id": ownerUserID},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return RestoreResult{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return RestoreResult{
		MachineID: machineID,
		State:     "restored",
		Detail:    "已允许重新接入；用户可在桌面端设置中重新连接或重启桌面端自动恢复",
	}, nil
}

// Rename changes a machine's display name while preserving its enrollment hostname.
func (s *Service) Rename(ctx context.Context, workspaceID, machineID, name, actorID string, meta RequestMeta) (RenameResult, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return RenameResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	normalized, err := normalizeMachineName(name)
	if err != nil {
		return RenameResult{}, err
	}

	version, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (int, error) {
		var previous, kind string
		var revokedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT name, revoked_at, kind FROM machines
			WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, machineID).Scan(&previous, &revokedAt, &kind)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return 0, v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if revokedAt != nil {
			return 0, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_revoked"})
		}
		if kind == "official" {
			return 0, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "official_runtime_managed"})
		}

		now := s.now()
		ver, err := sqlkit.QueryScalar[int](ctx, tx, `
			UPDATE machines SET name = $3, version = version + 1, updated_at = $4
			WHERE workspace_id = $1 AND id = $2
			RETURNING version`, workspaceID, machineID, normalized, now)
		if err != nil {
			return 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.rename", TargetKind: "machine", TargetID: machineID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"from": previous, "to": normalized},
		}); err != nil {
			return 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return ver, nil
	})
	if err != nil {
		return RenameResult{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return RenameResult{MachineID: machineID, Name: normalized, Version: version}, nil
}
