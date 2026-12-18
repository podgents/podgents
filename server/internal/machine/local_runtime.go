package machine

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// LocalRuntimeStatus returns the caller's desktop local runtime state in this workspace.
func (s *Service) LocalRuntimeStatus(ctx context.Context, workspaceID, actorID string) (LocalRuntimeStatus, error) {
	return s.LocalRuntimeStatusFor(ctx, workspaceID, actorID, LocalRuntimeTarget{})
}

// LocalRuntimeStatusFor returns the caller's desktop local runtime state, scoped to target when specified.
func (s *Service) LocalRuntimeStatusFor(ctx context.Context, workspaceID, actorID string, target LocalRuntimeTarget) (LocalRuntimeStatus, error) {
	type desktopRow struct {
		device   LocalRuntimeDevice
		deviceID string
		reason   string
	}
	now := s.now()
	all, err := sqlkit.QueryAllCap(ctx, s.pool, 2, `
		SELECT id::text, name, coalesce(hostname, ''), os, arch, coalesce(device_id, ''),
		       last_seen_at, coalesce(revocation_reason, ''), revoked_at
		FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2
		ORDER BY (revoked_at IS NULL) DESC, last_seen_at DESC NULLS LAST, created_at DESC`,
		func(sc sqlkit.Scanner) (desktopRow, error) {
			var r desktopRow
			var lastSeen, revokedAt *time.Time
			if err := sc.Scan(&r.device.ID, &r.device.Name, &r.device.Hostname, &r.device.OS, &r.device.Arch,
				&r.deviceID, &lastSeen, &r.reason, &revokedAt); err != nil {
				return r, err
			}
			if lastSeen != nil {
				utc := lastSeen.UTC()
				r.device.LastSeenAt = &utc
			}
			if revokedAt != nil {
				utc := revokedAt.UTC()
				r.device.RevokedAt = &utc
				r.device.DaemonState = "offline"
			} else {
				r.device.DaemonState = deriveState(r.device.LastSeenAt, now, s.opts.OfflineAfter)
			}
			r.device.RevocationReason = r.reason
			return r, nil
		}, workspaceID, actorID)
	if err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	devices := make([]LocalRuntimeDevice, len(all))
	for i := range all {
		devices[i] = all[i].device
	}

	var matched *desktopRow
	machineID := strings.TrimSpace(target.MachineID)
	deviceID := strings.TrimSpace(target.DeviceID)
	normalizedDeviceID := ""
	if deviceID != "" {
		if normalized, err := normalizeDeviceID(deviceID); err == nil {
			normalizedDeviceID = normalized
		}
	}
	if machineID != "" {
		if _, err := uuid.Parse(machineID); err == nil {
			for i := range all {
				if all[i].device.ID == machineID {
					matched = &all[i]
					break
				}
			}
		}
	} else if normalizedDeviceID != "" {
		for i := range all {
			if all[i].deviceID == normalizedDeviceID {
				matched = &all[i]
				break
			}
		}
	} else if len(all) > 0 {
		matched = &all[0]
	}

	var standalone *StandaloneMachine
	if normalizedDeviceID != "" {
		standalone, err = s.activeStandaloneMachine(ctx, workspaceID, normalizedDeviceID, now)
		if err != nil {
			return LocalRuntimeStatus{}, err
		}
	}

	if matched == nil {
		return LocalRuntimeStatus{State: "none", Devices: devices, StandaloneMachine: standalone}, nil
	}
	if matched.device.RevokedAt == nil {
		return LocalRuntimeStatus{State: "active", MachineID: matched.device.ID, Devices: devices, StandaloneMachine: standalone}, nil
	}
	state := "none"
	switch matched.reason {
	case "admin_revoked":
		state = "admin_revoked"
	case "user_disconnected":
		state = "disconnected"
	case "restored":
		state = "restored"
	}
	return LocalRuntimeStatus{
		State:             state,
		MachineID:         matched.device.ID,
		RevokedAt:         matched.device.RevokedAt,
		Devices:           devices,
		StandaloneMachine: standalone,
	}, nil
}

// activeStandaloneMachine returns an active standalone Daemon registered for the same hardware
// identity in this workspace, or nil when none exists.
func (s *Service) activeStandaloneMachine(ctx context.Context, workspaceID, deviceID string, now time.Time) (*StandaloneMachine, error) {
	var item StandaloneMachine
	var lastSeen *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, coalesce(hostname, ''), coalesce(daemon_version, ''), last_seen_at
		FROM machines
		WHERE workspace_id = $1 AND kind = 'user' AND device_id = $2 AND revoked_at IS NULL
		ORDER BY last_seen_at DESC NULLS LAST, created_at DESC
		LIMIT 1`, workspaceID, deviceID,
	).Scan(&item.ID, &item.Name, &item.Hostname, &item.DaemonVersion, &lastSeen)
	if sqlkit.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if lastSeen != nil {
		utc := lastSeen.UTC()
		item.LastSeenAt = &utc
	}
	item.DaemonState = deriveState(item.LastSeenAt, now, s.opts.OfflineAfter)
	return &item, nil
}

// desktopRuntimeAdminRevoked reports whether the targeted desktop device (or the user's latest
// desktop device when no target is supplied) is blocked by an administrative revocation.
func desktopRuntimeAdminRevoked(ctx context.Context, tx pgx.Tx, workspaceID, ownerUserID string, target LocalRuntimeTarget) (bool, error) {
	machineID := strings.TrimSpace(target.MachineID)
	if machineID != "" {
		if _, err := uuid.Parse(machineID); err != nil {
			return false, nil
		}
		var reason string
		var revokedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT coalesce(revocation_reason, ''), revoked_at FROM machines
			WHERE workspace_id = $1 AND id = $2 AND kind = 'desktop' AND owner_user_id = $3`,
			workspaceID, machineID, ownerUserID).Scan(&reason, &revokedAt)
		if sqlkit.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return revokedAt != nil && reason == "admin_revoked", nil
	}

	deviceID := strings.TrimSpace(target.DeviceID)
	if deviceID != "" {
		normalized, err := normalizeDeviceID(deviceID)
		if err != nil {
			return false, err
		}
		if normalized != "" {
			var reason string
			var revokedAt *time.Time
			err := tx.QueryRow(ctx, `
				SELECT coalesce(revocation_reason, ''), revoked_at FROM machines
				WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND device_id = $3
				ORDER BY (revoked_at IS NULL) DESC, revoked_at DESC NULLS LAST, created_at DESC
				LIMIT 1`,
				workspaceID, ownerUserID, normalized).Scan(&reason, &revokedAt)
			if sqlkit.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			return revokedAt != nil && reason == "admin_revoked", nil
		}
	}

	activeCount, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*) FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL`,
		workspaceID, ownerUserID)
	if err != nil {
		return false, err
	}
	if activeCount > 0 {
		return false, nil
	}
	reason, err := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT coalesce(revocation_reason, '') FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NOT NULL
		ORDER BY revoked_at DESC, created_at DESC LIMIT 1`,
		workspaceID, ownerUserID)
	if sqlkit.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return reason == "admin_revoked", nil
}

// CreateLocalRuntimeToken issues a one-time token that enrolls the Daemon shipped with the
// desktop app as the caller's own local runtime.
func (s *Service) CreateLocalRuntimeToken(ctx context.Context, workspaceID, actorID string, meta RequestMeta) (ConnectToken, error) {
	return s.CreateLocalRuntimeTokenFor(ctx, workspaceID, actorID, LocalRuntimeTarget{}, meta)
}

// CreateLocalRuntimeTokenFor issues a one-time desktop enrollment token after verifying target is not admin-revoked.
func (s *Service) CreateLocalRuntimeTokenFor(ctx context.Context, workspaceID, actorID string, target LocalRuntimeTarget, meta RequestMeta) (ConnectToken, error) {
	token := s.newID()
	expiresAt := s.now().Add(s.opts.ConnectTokenTTL)
	sessionID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		blocked, err := desktopRuntimeAdminRevoked(ctx, tx, workspaceID, actorID, target)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if blocked {
			return "", v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "desktop_runtime_revoked",
				"detail": "管理员已解除本机在该空间的纳管，需管理员在基础设施页面恢复后方可重新连接",
			})
		}
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO machine_connect_tokens (workspace_id, token_hash, created_by, expires_at, kind)
			VALUES ($1, $2, $3, $4, 'desktop') RETURNING id`,
			workspaceID, hashToken(token), actorID, expiresAt)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.connect_token.create", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"kind": "desktop", "expires_at": expiresAt, "ttl_seconds": int(s.opts.ConnectTokenTTL.Seconds())},
		}); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		return id, nil
	})
	if err != nil {
		return ConnectToken{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return ConnectToken{Token: token, ExpiresAt: expiresAt, SessionID: sessionID}, nil
}

// DisconnectLocalRuntime disconnects the caller's single active desktop local runtime from one workspace.
func (s *Service) DisconnectLocalRuntime(ctx context.Context, workspaceID, actorID string, meta RequestMeta) (LocalRuntimeStatus, error) {
	return s.DisconnectLocalRuntimeTarget(ctx, workspaceID, actorID, LocalRuntimeTarget{}, meta)
}

// DisconnectLocalRuntimeFor disconnects the specified desktop machine owned by the caller in one workspace.
func (s *Service) DisconnectLocalRuntimeFor(ctx context.Context, workspaceID, actorID, machineID string, meta RequestMeta) (LocalRuntimeStatus, error) {
	return s.DisconnectLocalRuntimeTarget(ctx, workspaceID, actorID, LocalRuntimeTarget{MachineID: machineID}, meta)
}

// DisconnectLocalRuntimeTarget disconnects the targeted desktop machine (by machine_id or device_id)
// owned by the caller in one workspace without affecting their other computers.
func (s *Service) DisconnectLocalRuntimeTarget(ctx context.Context, workspaceID, actorID string, target LocalRuntimeTarget, meta RequestMeta) (LocalRuntimeStatus, error) {
	trimmedID := strings.TrimSpace(target.MachineID)
	deviceID, err := normalizeDeviceID(target.DeviceID)
	if err != nil {
		return LocalRuntimeStatus{}, err
	}
	if trimmedID != "" {
		if _, err := uuid.Parse(trimmedID); err != nil {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
	}

	status, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (LocalRuntimeStatus, error) {
		where := sqlkit.NewWhere().
			AndEq("workspace_id", workspaceID).
			And("kind = 'desktop'").
			AndEq("owner_user_id", actorID).
			And("revoked_at IS NULL")
		orderBy := ""
		switch {
		case trimmedID != "":
			where.And("id = ?::uuid", trimmedID)
		case deviceID != "":
			where.AndEq("device_id", deviceID)
		default:
			orderBy = " ORDER BY last_seen_at DESC NULLS LAST, created_at DESC"
		}

		machineIDs, err := sqlkit.QueryScalars[string](ctx, tx,
			"SELECT id::text FROM machines "+where.Clause()+orderBy+" FOR UPDATE",
			where.Args()...)
		if err != nil {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if len(machineIDs) == 0 {
			return LocalRuntimeStatus{State: "disconnected", MachineID: trimmedID}, nil
		}
		if trimmedID == "" && deviceID == "" && len(machineIDs) > 1 {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "desktop_target_required",
			})
		}

		now := s.now()
		if _, err := tx.Exec(ctx, `
			UPDATE machines SET revoked_at = $3, revocation_reason = 'user_disconnected',
			       daemon_state = 'offline', version = version + 1, updated_at = $3
			WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, machineIDs, now); err != nil {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, $3)
			WHERE workspace_id = $1 AND machine_id = ANY($2::uuid[])`, workspaceID, machineIDs, now); err != nil {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if s.opts.Repositories != nil {
			for _, id := range machineIDs {
				if err := s.opts.Repositories.RemoveMachine(ctx, tx, workspaceID, id); err != nil {
					return LocalRuntimeStatus{}, err
				}
			}
		}
		for _, id := range machineIDs {
			if err := audit.Write(ctx, tx, audit.Entry{
				WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
				Action: "machine.disconnect", TargetKind: "machine", TargetID: id,
				RequestID: meta.RequestID, TraceID: meta.TraceID,
				Details: map[string]any{"kind": "desktop", "reason": "user_disconnected"},
			}); err != nil {
				return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		utc := now.UTC()
		return LocalRuntimeStatus{State: "disconnected", MachineID: machineIDs[0], RevokedAt: &utc}, nil
	})
	if err != nil {
		return LocalRuntimeStatus{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return status, nil
}
