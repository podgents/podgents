package machine

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Heartbeat validates the machine credential and updates last contact, tool status, and update convergence state.
func (s *Service) Heartbeat(ctx context.Context, machineToken string, in HeartbeatInput, meta RequestMeta) (HeartbeatResult, error) {
	token := strings.TrimSpace(machineToken)
	if token == "" {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_missing"})
	}
	tools, err := normalizeTools(in.Tools)
	if err != nil {
		return HeartbeatResult{}, err
	}
	bundledTools, err := normalizeTools(in.BundledTools)
	if err != nil {
		return HeartbeatResult{}, err
	}
	daemonVersion, err := normalizeVersion(in.DaemonVersion)
	if err != nil {
		return HeartbeatResult{}, err
	}
	capacity := in.Capacity
	if capacity < 0 || capacity > 1024 {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "capacity"})
	}
	state := strings.TrimSpace(in.DaemonState)
	if state == "" {
		state = "online"
	}
	if state != "online" && state != "offline" && state != "unknown" {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "daemon_state"})
	}
	updateCapabilities, err := normalizeUpdateCapabilities(in.UpdateCapabilities)
	if err != nil {
		return HeartbeatResult{}, err
	}
	updatePolicy, err := normalizeUpdatePolicy(in.UpdatePolicy)
	if err != nil {
		return HeartbeatResult{}, err
	}
	updateReported, err := normalizeUpdateState(in.UpdateState)
	if err != nil {
		return HeartbeatResult{}, err
	}
	hostID := strings.TrimSpace(in.HostID)
	if len(hostID) > 64 {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "host_id", "reason": "too_long"})
	}
	deviceID, err := normalizeDeviceID(in.DeviceID)
	if err != nil {
		return HeartbeatResult{}, err
	}
	infraVersion, err := normalizeVersion(in.InfraVersion)
	if err != nil {
		return HeartbeatResult{}, err
	}
	repositories, err := normalizeRepositories(in.Repositories)
	if err != nil {
		return HeartbeatResult{}, err
	}

	now := s.now()
	type heartbeatCommit struct {
		machineID          string
		workspaceID        string
		previousState      string
		toolProbeRequested bool
		desired            *DesiredUpdate
		collector          *v1.CollectorConfig
	}
	committed, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (heartbeatCommit, error) {
		var credentialID, machineID, workspaceID, previousState, reportedErrorCode string
		var machineRevokedAt, workspaceDeletedAt, credentialExpiresAt, credentialRevokedAt *time.Time
		var toolProbeRequested bool
		snapshot := machineRow{}
		err := tx.QueryRow(ctx, `
			SELECT c.id, c.machine_id, c.workspace_id, c.revoked_at, c.expires_at, m.revoked_at, w.deleted_at,
			       m.os, m.arch, coalesce(m.daemon_version, ''), m.daemon_state, coalesce(m.desired_daemon_version, ''),
			       m.update_state, coalesce(m.update_target_version, ''), coalesce(m.update_error_code, ''),
			       m.update_policy, m.update_capabilities, coalesce(m.update_operation_id::text, ''), coalesce(uo.forced, false),
			       m.tool_probe_requested_at IS NOT NULL
			FROM machine_credentials c
			JOIN machines m ON m.id = c.machine_id
			JOIN workspaces w ON w.id = c.workspace_id
			LEFT JOIN machine_update_operations uo ON uo.id = m.update_operation_id
			WHERE c.token_hash = $1`, hashToken(token),
		).Scan(&credentialID, &machineID, &workspaceID, &credentialRevokedAt, &credentialExpiresAt,
			&machineRevokedAt, &workspaceDeletedAt, &snapshot.OS, &snapshot.Arch, &snapshot.DaemonVersion, &previousState,
			&snapshot.DesiredDaemonVersion, &snapshot.UpdateState, &snapshot.UpdateTarget,
			&reportedErrorCode, &snapshot.UpdatePolicy, &snapshot.Capabilities,
			&snapshot.OperationID, &snapshot.ForcedOperation, &toolProbeRequested)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return heartbeatCommit{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_invalid"})
			}
			return heartbeatCommit{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if credentialRevokedAt != nil || machineRevokedAt != nil || workspaceDeletedAt != nil {
			return heartbeatCommit{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_revoked"})
		}
		if credentialExpiresAt != nil && !credentialExpiresAt.After(now) {
			return heartbeatCommit{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{
				"reason": "machine_credential_expired", "expires_at": credentialExpiresAt,
			})
		}

		toolsJSON, err := json.Marshal(tools)
		if err != nil {
			return heartbeatCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		bundledToolsJSON, err := json.Marshal(bundledTools)
		if err != nil {
			return heartbeatCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		var vdesktopJSON []byte
		if sanitizedVD := sanitizeVirtualDesktopStatus(in.VirtualDesktop); sanitizedVD != nil {
			vdesktopJSON, _ = json.Marshal(sanitizedVD)
		}

		snapshot.ID, snapshot.DaemonVersion = machineID, daemonVersion
		snapshot.Reported = updateReported
		desired, patch := s.planUpdate(ctx, snapshot)

		upd := sqlkit.NewUpdate("machines").
			Set("daemon_version", daemonVersion).
			Set("daemon_state", state).
			Set("last_seen_at", now).
			Set("tools", toolsJSON).
			Set("capacity", capacity).
			Set("updated_at", now).
			SetExpr("host_id = coalesce(nullif(?, ''), host_id)", hostID).
			Set("update_capabilities", updateCapabilities).
			Set("update_policy", updatePolicy).
			Set("infra_version", infraVersion).
			SetExpr("tool_probe_requested_at = CASE WHEN ? THEN NULL ELSE tool_probe_requested_at END", in.ToolProbeServed).
			SetExpr("tools_probed_at = CASE WHEN ? THEN ? ELSE tools_probed_at END", in.ToolProbeServed, now).
			SetExpr("device_id = coalesce(nullif(?, ''), device_id)", deviceID).
			Set("bundled_tools", bundledToolsJSON).
			SetExpr("virtual_desktop_status = COALESCE(?, virtual_desktop_status)", vdesktopJSON)

		if patch.clearDesired {
			upd.SetExpr("desired_daemon_version = NULL")
		}
		if patch.completed && snapshot.UpdateState != UpdateStateIdle {
			upd.Set("update_state", UpdateStateIdle).
				SetExpr("update_error_code = NULL").
				Set("update_attempts", 0).
				Set("update_deferred_seconds", 0).
				Set("update_completed_at", now)
		} else if !patch.completed {
			nextState, nextError := resolveUpdatePersistence(snapshot, updateReported, reportedErrorCode, desired != nil, patch)
			upd.Set("update_state", nextState).
				SetExpr("update_error_code = nullif(?, '')", nextError).
				Set("update_attempts", updateReported.Attempts).
				Set("update_deferred_seconds", updateReported.DeferredSeconds).
				SetExpr("update_target_version = coalesce(nullif(?, ''), update_target_version)", updateReported.TargetVersion)
		}

		updSQL, updArgs := upd.WhereEq("id", machineID).WhereEq("workspace_id", workspaceID).Build()
		if _, err := tx.Exec(ctx, updSQL, updArgs...); err != nil {
			return heartbeatCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.adoptOrphanBindings(ctx, tx, workspaceID, machineID, now); err != nil {
			return heartbeatCommit{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE machine_credentials SET last_used_at = $2 WHERE id = $1`, credentialID, now); err != nil {
			return heartbeatCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		collector, err := collectorHeartbeat(ctx, tx, workspaceID, machineID, in.CollectorStatus, now)
		if err != nil {
			return heartbeatCommit{}, err
		}
		if s.opts.Repositories != nil && repositories != nil {
			if err := s.opts.Repositories.ReportCaches(ctx, tx, workspaceID, machineID, repositories, now); err != nil {
				return heartbeatCommit{}, err
			}
		}
		if toolQuotas := normalizeToolQuotas(in.ToolQuotas, now); len(toolQuotas) > 0 {
			if err := upsertToolQuotasTx(ctx, tx, workspaceID, machineID, toolQuotas, now); err != nil {
				return heartbeatCommit{}, err
			}
		}
		return heartbeatCommit{
			machineID:          machineID,
			workspaceID:        workspaceID,
			previousState:      previousState,
			toolProbeRequested: toolProbeRequested,
			desired:            desired,
			collector:          collector,
		}, nil
	})
	if err != nil {
		return HeartbeatResult{}, wrapAPIError(err, v1.ErrUnavailable)
	}

	collector := committed.collector
	if s.collectorResolver != nil && in.CollectorStatus != nil {
		if resolved, resolveErr := s.collectorResolver(ctx, committed.workspaceID, committed.machineID, collector); resolveErr == nil && resolved != nil {
			collector = resolved
		}
	}
	if s.notifier != nil && committed.previousState == "online" && state != "online" {
		s.notifier.MachineDisconnected(ctx, committed.workspaceID, committed.machineID)
	}
	return HeartbeatResult{
		MachineID:                committed.machineID,
		WorkspaceID:              committed.workspaceID,
		State:                    "active",
		HeartbeatIntervalSeconds: int(s.opts.HeartbeatInterval.Seconds()),
		ServerTime:               now,
		Update:                   committed.desired,
		Collector:                collector,
		ToolProbe:                committed.toolProbeRequested && !in.ToolProbeServed,
	}, nil
}
