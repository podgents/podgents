package vdesktoppool

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const instanceSelectSQL = `
	SELECT i.id::text, i.workspace_id::text, i.machine_id::text, coalesce(m.name, ''), m.last_seen_at, m.revoked_at,
	       coalesce(i.agent_id::text, ''), coalesce(a.name, ''),
	       i.backend, i.state, i.cpus, i.memory_mib, i.shm_size_mib, i.pids_limit,
	       i.resolution, i.image, i.idle_sleep_minutes, i.error_reason, i.error_detail,
	       i.leased_at, i.last_activity_at, i.created_at, i.updated_at
	FROM virtual_desktop_instances i
	LEFT JOIN machines m ON m.workspace_id = i.workspace_id AND m.id = i.machine_id
	LEFT JOIN agents a ON a.workspace_id = i.workspace_id AND a.id = i.agent_id`

// claimIdleForRemoval re-validates idle eligibility under a row lock and atomically transitions the
// instance to 'removing' so concurrent wakeups or active runs/takeovers cannot be evicted mid-flight.
func (s *Service) claimIdleForRemoval(ctx context.Context, workspaceID, desktopID string) (v1.VirtualDesktopInstance, bool, error) {
	type claimResult struct {
		inst    v1.VirtualDesktopInstance
		claimed bool
	}
	res, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (claimResult, error) {
		now := s.now().UTC()
		lockedID, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT i.id::text
			FROM virtual_desktop_instances i
			WHERE i.workspace_id = $1
			  AND i.id = $2
			  AND i.idle_sleep_minutes > 0
			  AND i.state IN ('running', 'sleeping', 'error')
			  AND i.last_activity_at + (i.idle_sleep_minutes * interval '1 minute') <= $3
			  AND (i.agent_id IS NULL OR NOT EXISTS (
			      SELECT 1 FROM runs r
			      WHERE r.workspace_id = i.workspace_id
			        AND r.agent_id = i.agent_id
			        AND r.state IN ('queued', 'leased', 'running', 'waiting')
			  ))
			  AND (i.agent_id IS NULL OR NOT EXISTS (
			      SELECT 1 FROM agent_bot_takeovers t
			      WHERE t.workspace_id = i.workspace_id
			        AND t.agent_id = i.agent_id
			        AND t.status IN ('pending', 'in_control')
			        AND t.expires_at > $3
			  ))
			FOR UPDATE OF i`, workspaceID, desktopID, now)
		if sqlkit.IsNotFound(err) {
			return claimResult{}, nil
		}
		if err != nil {
			return claimResult{}, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE virtual_desktop_instances SET state = 'removing', updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, lockedID, now); err != nil {
			return claimResult{}, err
		}
		inst, err := sqlkit.QueryOne(ctx, tx,
			instanceSelectSQL+` WHERE i.workspace_id = $1 AND i.id = $2`,
			s.scanInstance, workspaceID, lockedID)
		if err != nil {
			return claimResult{}, err
		}
		return claimResult{inst: inst, claimed: true}, nil
	})
	return res.inst, res.claimed, err
}

// ReapIdle releases pooled desktop instances past idle_sleep_minutes that have no active run,
// no open human takeover, and no connected stage viewer.
func (s *Service) ReapIdle(ctx context.Context) int {
	s.relay.SweepExpired()
	if s.pool == nil {
		return 0
	}
	now := s.now().UTC()
	type idleCandidate struct{ id, ws, agentID string }
	due, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT i.id::text, i.workspace_id::text, coalesce(i.agent_id::text, '')
		FROM virtual_desktop_instances i
		WHERE i.idle_sleep_minutes > 0
		  AND i.state IN ('running', 'sleeping', 'error')
		  AND i.last_activity_at + (i.idle_sleep_minutes * interval '1 minute') <= $1
		  AND (i.agent_id IS NULL OR NOT EXISTS (
		      SELECT 1 FROM runs r
		      WHERE r.workspace_id = i.workspace_id
		        AND r.agent_id = i.agent_id
		        AND r.state IN ('queued', 'leased', 'running', 'waiting')
		  ))
		  AND (i.agent_id IS NULL OR NOT EXISTS (
		      SELECT 1 FROM agent_bot_takeovers t
		      WHERE t.workspace_id = i.workspace_id
		        AND t.agent_id = i.agent_id
		        AND t.status IN ('pending', 'in_control')
		        AND t.expires_at > $1
		  ))
		LIMIT 32`,
		func(sc sqlkit.Scanner) (idleCandidate, error) {
			var c idleCandidate
			return c, sc.Scan(&c.id, &c.ws, &c.agentID)
		}, now)
	if err != nil {
		s.logger.Debug("vdesktop_pool_reap_query_failed", "error", err.Error())
		return 0
	}

	touchBatch := &pgx.Batch{}
	var toRemove []idleCandidate
	for _, c := range due {
		sessionName := v1.VirtualDesktopInstanceStageSession(c.id)
		if s.hasActiveViewers != nil && c.agentID != "" && s.hasActiveViewers(c.ws, c.agentID, sessionName) {
			touchNow := s.now().UTC()
			touchBatch.Queue(`
				UPDATE virtual_desktop_instances SET last_activity_at = $3, updated_at = $3
				WHERE id = $1 AND workspace_id = $2`, c.id, c.ws, touchNow)
			continue
		}
		toRemove = append(toRemove, c)
	}
	if touchBatch.Len() > 0 {
		if err := sqlkit.ExecBatchBestEffort(ctx, s.pool, touchBatch); err != nil {
			s.logger.Warn("vdesktop_pool_reap_touch_failed", "error", err.Error())
		}
	}

	reaped := 0
	for _, c := range toRemove {
		if ctx.Err() != nil {
			break
		}
		inst, claimed, err := s.claimIdleForRemoval(ctx, c.ws, c.id)
		if err != nil || !claimed {
			continue
		}
		if err := s.finalizeInstanceRemoval(ctx, inst, "system", "vdesktop-reaper", "idle_expired", RequestMeta{}); err == nil {
			reaped++
		}
	}
	return reaped
}

// StartReaper periodically sweeps expired relay commands and idle pooled desktop leases.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ReapIdle(ctx)
		}
	}
}

func (s *Service) recordInstanceError(ctx context.Context, workspaceID, desktopID, code, detail string) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = 'error', error_reason = $3, error_detail = $4, updated_at = $5
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
		desktopID, workspaceID, trimBounded(code, 64), trimBounded(detail, 240), s.now().UTC())
}

func (s *Service) getInstance(ctx context.Context, workspaceID, desktopID string) (v1.VirtualDesktopInstance, error) {
	if _, err := uuid.Parse(desktopID); err != nil {
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "virtual_desktop"})
	}
	inst, err := sqlkit.QueryOneOrNotFound(ctx, s.pool,
		v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "virtual_desktop"}),
		instanceSelectSQL+` WHERE i.workspace_id = $1 AND i.id = $2`,
		s.scanInstance, workspaceID, desktopID)
	if err != nil {
		return v1.VirtualDesktopInstance{}, wrapUnavailable(err)
	}
	return inst, nil
}

func (s *Service) listInstances(ctx context.Context, workspaceID, machineID string) ([]v1.VirtualDesktopInstance, error) {
	where := sqlkit.NewWhere().
		AndEq("i.workspace_id", workspaceID).
		And("i.state <> 'removing'").
		AndEqNonEmpty("i.machine_id", machineID)
	out, err := sqlkit.QueryAll(ctx, s.pool,
		instanceSelectSQL+" "+where.Clause()+" ORDER BY i.last_activity_at DESC, i.created_at DESC",
		s.scanInstance, where.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

func (s *Service) scanInstance(row sqlkit.Scanner) (v1.VirtualDesktopInstance, error) {
	var inst v1.VirtualDesktopInstance
	var lastSeen, revokedAt *time.Time
	if err := row.Scan(
		&inst.ID, &inst.WorkspaceID, &inst.MachineID, &inst.MachineName, &lastSeen, &revokedAt,
		&inst.AgentID, &inst.AgentName,
		&inst.Backend, &inst.State, &inst.CPUs, &inst.MemoryMiB, &inst.ShmSizeMiB, &inst.PidsLimit,
		&inst.Resolution, &inst.Image, &inst.IdleSleepMinutes, &inst.ErrorReason, &inst.ErrorDetail,
		&inst.LeasedAt, &inst.LastActivityAt, &inst.CreatedAt, &inst.UpdatedAt,
	); err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	inst.MachineOnline = s.isOnline(lastSeen, revokedAt)
	inst.StageSession = v1.VirtualDesktopInstanceStageSession(inst.ID)
	inst.LastActivityAt = inst.LastActivityAt.UTC()
	inst.CreatedAt = inst.CreatedAt.UTC()
	inst.UpdatedAt = inst.UpdatedAt.UTC()
	if inst.LeasedAt != nil {
		t := inst.LeasedAt.UTC()
		inst.LeasedAt = &t
	}
	return inst, nil
}
