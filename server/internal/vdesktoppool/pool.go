package vdesktoppool

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// GetMachinePool returns desired config, observed Docker status, and instances for one machine.
func (s *Service) GetMachinePool(ctx context.Context, workspaceID, machineID string) (v1.MachineVirtualDesktopPool, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"})
	}
	type machinePoolRow struct {
		cfgRaw, statusRaw   []byte
		lastSeen, revokedAt *time.Time
	}
	row, err := sqlkit.QueryOneOrNotFound(ctx, s.pool,
		v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"}),
		`SELECT virtual_desktop_pool_config, virtual_desktop_pool_status, last_seen_at, revoked_at
		 FROM machines
		 WHERE workspace_id = $1 AND id = $2`,
		func(sc sqlkit.Scanner) (machinePoolRow, error) {
			var r machinePoolRow
			return r, sc.Scan(&r.cfgRaw, &r.statusRaw, &r.lastSeen, &r.revokedAt)
		}, workspaceID, machineID)
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, wrapUnavailable(err)
	}
	instances, err := s.listInstances(ctx, workspaceID, machineID)
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, err
	}
	cfg := s.decodePoolConfig(row.cfgRaw)
	activeIDs := make([]string, 0, len(instances))
	for _, inst := range instances {
		if inst.State != v1.VirtualDesktopStateRemoving {
			activeIDs = append(activeIDs, inst.ID)
		}
	}
	cfg.ActiveInstanceIDs = activeIDs
	return v1.MachineVirtualDesktopPool{
		MachineID: machineID,
		Connected: s.isOnline(row.lastSeen, row.revokedAt),
		Config:    cfg,
		Observed:  decodePoolStatus(row.statusRaw),
		Instances: instances,
	}, nil
}

// SaveMachinePool updates a machine's desired virtual desktop pool settings with optimistic revision check.
func (s *Service) SaveMachinePool(
	ctx context.Context,
	workspaceID, machineID, actorKind, actorID string,
	settings v1.VirtualDesktopPoolSettings,
	expectedRevision int64,
	meta RequestMeta,
) (v1.MachineVirtualDesktopPool, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"})
	}
	if strings.TrimSpace(settings.Image) == "" {
		settings.Image = s.effectiveDefaultImage()
	}
	normalized, err := settings.Normalize()
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field":  "virtual_desktop_pool",
			"detail": err.Error(),
		})
	}
	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var kind string
		var cfgRaw []byte
		var revokedAt *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT kind, virtual_desktop_pool_config, revoked_at
			FROM machines
			WHERE workspace_id = $1 AND id = $2
			FOR UPDATE`, workspaceID, machineID).Scan(&kind, &cfgRaw, &revokedAt); err != nil {
			if sqlkit.IsNotFound(err) {
				return v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"})
			}
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if kind == "official" {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "official_runtime_host"})
		}
		if revokedAt != nil {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_revoked"})
		}
		current := s.decodePoolConfig(cfgRaw)
		if current.Revision != expectedRevision {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason":           "revision_mismatch",
				"current_revision": current.Revision,
			})
		}
		next := v1.VirtualDesktopPoolConfig{
			VirtualDesktopPoolSettings: normalized,
			Revision:                   current.Revision + 1,
		}
		encoded, err := json.Marshal(next)
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE machines
			SET virtual_desktop_pool_config = $3
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, machineID, encoded); err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID,
			ActorKind:   actorKind,
			ActorID:     actorID,
			Action:      "machine.vdesktop_pool.save",
			TargetKind:  "machine",
			TargetID:    machineID,
			RequestID:   meta.RequestID,
			TraceID:     meta.TraceID,
			Details: map[string]any{
				"revision":               next.Revision,
				"enabled":                next.Enabled,
				"max_instances":          next.MaxInstances,
				"cpus_per_desktop":       next.CPUsPerDesktop,
				"memory_mib_per_desktop": next.MemoryMiBPerDesktop,
				"shm_size_mib":           next.ShmSizeMiB,
				"pids_limit":             next.PidsLimit,
				"resolution":             next.Resolution,
				"image":                  next.Image,
				"idle_sleep_minutes":     next.IdleSleepMinutes,
			},
		}); err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return nil
	})
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, wrapUnavailable(err)
	}
	return s.GetMachinePool(ctx, workspaceID, machineID)
}

// ApplyHeartbeat persists daemon-reported pool health, reconciles instance states, and returns
// the desired pool config with current active instance IDs for orphan cleanup.
func (s *Service) ApplyHeartbeat(ctx context.Context, workspaceID, machineID string, reported *v1.VirtualDesktopPoolStatus) (*v1.VirtualDesktopPoolConfig, error) {
	now := s.now().UTC()
	sanitized := SanitizePoolStatus(reported)
	if sanitized != nil {
		raw, _ := json.Marshal(sanitized)
		if _, err := s.pool.Exec(ctx, `
			UPDATE machines
			SET virtual_desktop_pool_status = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID, raw); err != nil {
			return nil, err
		}
		s.reconcileReportedInstances(ctx, workspaceID, machineID, sanitized.Instances, now)
	}

	cfgRaw, err := sqlkit.QueryScalar[[]byte](ctx, s.pool, `
		SELECT virtual_desktop_pool_config
		FROM machines
		WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	hasReportedInstances := sanitized != nil && len(sanitized.Instances) > 0
	if len(cfgRaw) == 0 && !hasReportedInstances {
		return nil, nil
	}
	cfg := s.decodePoolConfig(cfgRaw)
	activeIDs, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT id::text
		FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND machine_id = $2 AND state <> 'removing'
		ORDER BY created_at ASC`, workspaceID, machineID)
	if err != nil {
		activeIDs = []string{}
	}
	cfg.ActiveInstanceIDs = activeIDs
	return &cfg, nil
}

func (s *Service) reconcileReportedInstances(ctx context.Context, workspaceID, machineID string, reported []v1.VirtualDesktopPoolInstanceReport, now time.Time) {
	type dbInst struct {
		id        string
		state     string
		updatedAt time.Time
	}
	existing, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, state, updated_at
		FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND machine_id = $2 AND state <> 'removing'`,
		func(sc sqlkit.Scanner) (dbInst, error) {
			var d dbInst
			return d, sc.Scan(&d.id, &d.state, &d.updatedAt)
		}, workspaceID, machineID)
	if err != nil || len(existing) == 0 {
		return
	}

	byID := make(map[string]v1.VirtualDesktopPoolInstanceReport, len(reported))
	for _, item := range reported {
		byID[item.ID] = item
	}

	batch := &pgx.Batch{}
	var staleRunningIDs []string
	for _, d := range existing {
		rep, seen := byID[d.id]
		if seen {
			// Keep active starting state if heartbeat raced with an in-flight start.
			if d.state == v1.VirtualDesktopStateStarting && now.Sub(d.updatedAt) < 30*time.Second && rep.State != v1.VirtualDesktopStateRunning {
				continue
			}
			if rep.Viewers > 0 {
				batch.Queue(`
					UPDATE virtual_desktop_instances
					SET state = $3, error_reason = $4, last_activity_at = GREATEST(last_activity_at, $5), updated_at = $5
					WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
					d.id, workspaceID, rep.State, rep.ErrorReason, now)
			} else if rep.State != d.state {
				batch.Queue(`
					UPDATE virtual_desktop_instances
					SET state = $3, error_reason = $4, updated_at = $5
					WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
					d.id, workspaceID, rep.State, rep.ErrorReason, now)
			}
		} else if d.state == v1.VirtualDesktopStateRunning && now.Sub(d.updatedAt) > 45*time.Second {
			staleRunningIDs = append(staleRunningIDs, d.id)
		}
	}
	if len(staleRunningIDs) > 0 {
		batch.Queue(`
			UPDATE virtual_desktop_instances
			SET state = $3, updated_at = $4
			WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND state = 'running'`,
			workspaceID, staleRunningIDs, v1.VirtualDesktopStateSleeping, now)
	}
	if err := sqlkit.ExecBatchBestEffort(ctx, s.pool, batch); err != nil {
		s.logger.Warn("vdesktop_pool_reconcile_batch_failed", "workspace_id", workspaceID, "machine_id", machineID, "error", err.Error())
	}
}
