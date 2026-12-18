package machine

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Enroll exchanges a one-time connect instruction for a machine credential.
// Connect instructions are single-use and voided as soon as the exchange succeeds.
func (s *Service) Enroll(ctx context.Context, in EnrollInput, meta RequestMeta) (EnrollResult, error) {
	token := strings.TrimSpace(in.Token)
	if token == "" {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "token"})
	}
	name, err := normalizeName(in.Name)
	if err != nil {
		return EnrollResult{}, err
	}
	// Hostname falls back to the enrollment name for older Daemons that omit it.
	hostname := truncateRunes(strings.TrimSpace(in.Hostname), maxHostnameLength)
	if hostname == "" {
		hostname = name
	}
	osName, err := normalizePlatform(in.OS, "unknown")
	if err != nil {
		return EnrollResult{}, err
	}
	arch, err := normalizePlatform(in.Arch, "unknown")
	if err != nil {
		return EnrollResult{}, err
	}
	daemonVersion, err := normalizeVersion(in.DaemonVersion)
	if err != nil {
		return EnrollResult{}, err
	}
	capacity := in.Capacity
	if capacity < 0 || capacity > 1024 {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "capacity"})
	}
	deviceID, err := normalizeDeviceID(in.DeviceID)
	if err != nil {
		return EnrollResult{}, err
	}

	now := s.now()
	type enrollCommit struct {
		result       EnrollResult
		tokenKind    string
		tokenCreator string
	}
	committed, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (enrollCommit, error) {
		var tokenID, workspaceID, tokenKind, tokenCreator string
		var expiresAt time.Time
		var usedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT id, workspace_id, expires_at, used_at, kind, created_by::text
			FROM machine_connect_tokens WHERE token_hash = $1 FOR UPDATE`, hashToken(token),
		).Scan(&tokenID, &workspaceID, &expiresAt, &usedAt, &tokenKind, &tokenCreator)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return enrollCommit{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "connect_token_invalid"})
			}
			return enrollCommit{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if usedAt != nil {
			s.notifyConnectFailure(ctx, workspaceID, tokenCreator, name, "used")
			return enrollCommit{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "connect_token_used", "detail": "接入指令已使用；请重新生成，不能在原指令上重试",
			})
		}
		if !expiresAt.After(now) {
			s.notifyConnectFailure(ctx, workspaceID, tokenCreator, name, "expired")
			return enrollCommit{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "connect_token_expired", "expires_at": expiresAt,
			})
		}

		deletedAt, err := sqlkit.QueryScalar[*time.Time](ctx, tx, `SELECT deleted_at FROM workspaces WHERE id = $1`, workspaceID)
		if err != nil {
			return enrollCommit{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if deletedAt != nil {
			s.notifyConnectFailure(ctx, workspaceID, tokenCreator, name, "workspace_deleted")
			return enrollCommit{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "workspace_deleted"})
		}

		owner := ""
		if tokenKind == "desktop" {
			owner = tokenCreator
		}
		// Serialize concurrent enrollments of the same hardware identity in this workspace.
		if deviceID != "" {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':' || $2))`, workspaceID, deviceID); err != nil {
				return enrollCommit{}, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
		}
		reusedID, err := s.reusableMachine(ctx, tx, workspaceID, deviceID, tokenCreator)
		if err != nil {
			return enrollCommit{}, err
		}
		if tokenKind == "desktop" {
			blocked, err := desktopRuntimeAdminRevoked(ctx, tx, workspaceID, tokenCreator, LocalRuntimeTarget{DeviceID: deviceID})
			if err != nil {
				return enrollCommit{}, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			if blocked {
				return enrollCommit{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "desktop_runtime_revoked",
					"detail": "管理员已解除本机在该空间的纳管，需管理员在基础设施页面恢复后方可重新连接",
				})
			}
		}

		var machineID string
		if reusedID != "" {
			// Preserve the user's stored display name across re-enrollments.
			if _, err := tx.Exec(ctx, `
				UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, $3)
				WHERE workspace_id = $1 AND machine_id = $2`, workspaceID, reusedID, now); err != nil {
				return enrollCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE machines
				SET hostname = $3, os = $4, arch = $5, daemon_version = $6, capacity = $7,
				    host_id = coalesce(nullif($8, ''), host_id), kind = $9,
				    owner_user_id = nullif($10, '')::uuid, device_id = nullif($11, ''),
				    revoked_at = NULL, revocation_reason = NULL, daemon_state = 'unknown',
				    version = version + 1, updated_at = $12
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, reusedID, hostname, osName, arch, daemonVersion, capacity,
				strings.TrimSpace(in.HostID), tokenKind, owner, deviceID, now); err != nil {
				return enrollCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			machineID = reusedID
		} else {
			machineID, err = sqlkit.QueryScalar[string](ctx, tx, `
				INSERT INTO machines (workspace_id, name, hostname, os, arch, daemon_version, daemon_state, capacity, host_id, kind, owner_user_id, device_id)
				VALUES ($1, $2, $3, $4, $5, $6, 'unknown', $7, nullif($8, ''), $9, nullif($10, '')::uuid, nullif($11, ''))
				RETURNING id`, workspaceID, name, hostname, osName, arch, daemonVersion, capacity,
				strings.TrimSpace(in.HostID), tokenKind, owner, deviceID)
			if err != nil {
				return enrollCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if err := s.adoptOrphanBindings(ctx, tx, workspaceID, machineID, now); err != nil {
			return enrollCommit{}, err
		}

		machineToken := s.newID()
		var credentialExpiresAt *time.Time
		if s.opts.CredentialTTL > 0 {
			expires := now.Add(s.opts.CredentialTTL)
			credentialExpiresAt = &expires
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO machine_credentials (workspace_id, machine_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4)`, workspaceID, machineID, hashToken(machineToken), credentialExpiresAt); err != nil {
			return enrollCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE machine_connect_tokens SET used_at = $2, machine_id = $3 WHERE id = $1`,
			tokenID, now, machineID); err != nil {
			return enrollCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "machine", ActorID: machineID,
			Action: "machine.enroll", TargetKind: "machine", TargetID: machineID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": name, "hostname": hostname, "os": osName, "arch": arch, "daemon_version": daemonVersion, "kind": tokenKind},
		}); err != nil {
			return enrollCommit{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return enrollCommit{
			result: EnrollResult{
				MachineID:                machineID,
				WorkspaceID:              workspaceID,
				MachineToken:             machineToken,
				HeartbeatIntervalSeconds: int(s.opts.HeartbeatInterval.Seconds()),
			},
			tokenKind:    tokenKind,
			tokenCreator: tokenCreator,
		}, nil
	})
	if err != nil {
		return EnrollResult{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	if s.notifier != nil && committed.tokenCreator != "" {
		s.notifier.MachineConnected(ctx, committed.result.WorkspaceID, committed.result.MachineID, committed.tokenCreator)
	}
	if s.alertProvisioner != nil && committed.tokenKind != "official" && committed.tokenKind != "desktop" {
		_ = s.alertProvisioner(ctx, committed.result.WorkspaceID, "machine", committed.result.MachineID, name, committed.tokenCreator)
	}
	return committed.result, nil
}

// reusableMachine returns the machine record this hardware already owns in the workspace.
func (s *Service) reusableMachine(ctx context.Context, tx pgx.Tx, workspaceID, deviceID, enroller string) (string, error) {
	if deviceID == "" {
		return "", nil
	}
	machineID, err := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT id::text FROM machines
		WHERE workspace_id = $1 AND device_id = $2 AND kind IN ('user', 'desktop')
		  AND coalesce(revocation_reason, '') <> 'admin_revoked'
		  AND (kind <> 'desktop' OR coalesce(owner_user_id::text, '') IN ('', $3))
		ORDER BY (revoked_at IS NULL) DESC, created_at DESC
		LIMIT 1
		FOR UPDATE`, workspaceID, deviceID, enroller)
	if sqlkit.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return machineID, nil
}

// adoptOrphanBindings moves Agent bindings from unbound duplicate records of the same computer onto the live record.
func (s *Service) adoptOrphanBindings(ctx context.Context, tx pgx.Tx, workspaceID, machineID string, now time.Time) error {
	orphans, err := sqlkit.QueryScalars[string](ctx, tx, `
		WITH cur AS (
			SELECT coalesce(nullif(trim(hostname), ''), name) AS host,
			       os, arch, coalesce(owner_user_id::text, '') AS owner,
			       coalesce(device_id, '') AS device_id
			FROM machines
			WHERE workspace_id = $1 AND id = $2
		)
		SELECT m.id::text
		FROM machines m
		JOIN cur ON coalesce(nullif(trim(m.hostname), ''), m.name) = cur.host
		        AND m.os = cur.os
		        AND m.arch = cur.arch
		WHERE m.workspace_id = $1
		  AND m.revoked_at IS NOT NULL
		  AND m.id <> $2
		  AND btrim(cur.host, E' \t\n\r') <> ''
		  AND coalesce(m.revocation_reason, '') NOT IN ('admin_revoked', 'user_disconnected')
		  AND (m.device_id IS NULL OR m.device_id = cur.device_id)
		  AND (m.kind <> 'desktop' OR coalesce(m.owner_user_id::text, '') = cur.owner)
		  AND EXISTS (SELECT 1 FROM agents a WHERE a.workspace_id = $1 AND a.machine_id = m.id)`,
		workspaceID, machineID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(orphans) == 0 {
		return nil
	}
	return moveBindings(ctx, tx, workspaceID, orphans, machineID, now)
}

// moveBindings rebinds Agents, and their current configuration version, from the given machines to one target.
func moveBindings(ctx context.Context, tx pgx.Tx, workspaceID string, from []string, target string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE agent_config_versions v SET machine_id = $3
		FROM agents a
		WHERE a.id = v.agent_id AND a.workspace_id = $1 AND v.version = a.config_version
		  AND a.machine_id = ANY($2::uuid[])`, workspaceID, from, target); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agents SET machine_id = $3, updated_at = $4
		WHERE workspace_id = $1 AND machine_id = ANY($2::uuid[])`,
		workspaceID, from, target, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}
