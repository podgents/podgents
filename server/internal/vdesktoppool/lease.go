package vdesktoppool

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ActiveLeaseForBot returns the Bot's currently leased remote pool desktop, if any.
func (s *Service) ActiveLeaseForBot(ctx context.Context, workspaceID, agentID string) (*v1.VirtualDesktopInstance, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return nil, nil
	}
	inst, err := sqlkit.QueryOne(ctx, s.pool,
		instanceSelectSQL+` WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.state <> 'removing' LIMIT 1`,
		s.scanInstance, workspaceID, agentID)
	if sqlkit.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return &inst, nil
}

// AcquireForBot reuses a Bot's existing pool desktop lease or dynamically allocates one on the
// least-loaded online pool-enabled machine with Docker available.
func (s *Service) AcquireForBot(ctx context.Context, workspaceID, agentID string, ensureRunning bool) (v1.VirtualDesktopInstance, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "agent"})
	}
	inst, created, err := s.allocateOrReuseLease(ctx, workspaceID, agentID, ensureRunning)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if !ensureRunning {
		return inst, nil
	}
	if inst.State == v1.VirtualDesktopStateRunning && inst.MachineOnline {
		return inst, nil
	}
	spec := specFromInstance(inst)
	res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdEnsureStarted,
		Spec:           &spec,
		TimeoutSeconds: 600,
	}, nil, s.claimTimeout)
	if dispErr != nil {
		if created {
			_, _ = s.pool.Exec(ctx, `DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID)
		} else {
			s.recordInstanceError(ctx, workspaceID, inst.ID, "daemon_unreachable", dispErr.Error())
		}
		return v1.VirtualDesktopInstance{}, dispErr
	}
	if !res.OK {
		code := firstNonEmpty(res.ErrorCode, "start_failed")
		if created {
			_, _ = s.pool.Exec(ctx, `DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID)
		} else {
			s.recordInstanceError(ctx, workspaceID, inst.ID, code, res.ErrorDetail)
		}
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": code,
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = $3, error_reason = '', error_detail = '', last_activity_at = $4, updated_at = $4
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
		inst.ID, workspaceID, v1.VirtualDesktopStateRunning, now)
	updated, err := s.getInstance(ctx, workspaceID, inst.ID)
	if err != nil {
		return inst, nil
	}
	return updated, nil
}

type leaseCandidate struct {
	id       string
	name     string
	cfg      v1.VirtualDesktopPoolConfig
	active   int
	lastSeen time.Time
}

type leaseAllocation struct {
	desktopID string
	created   bool
}

func (s *Service) allocateOrReuseLease(ctx context.Context, workspaceID, agentID string, ensureRunning bool) (v1.VirtualDesktopInstance, bool, error) {
	alloc, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (leaseAllocation, error) {
		var botEnabled bool
		var source, pinnedMachineID string
		err := tx.QueryRow(ctx, `
			SELECT b.enabled, coalesce(b.desktop_source, 'auto'), coalesce(b.desktop_machine_id::text, '')
			FROM agent_bots b
			JOIN agents a ON a.workspace_id = b.workspace_id AND a.id = b.agent_id
			WHERE b.workspace_id = $1 AND b.agent_id = $2 AND a.deleted_at IS NULL`, workspaceID, agentID).
			Scan(&botEnabled, &source, &pinnedMachineID)
		if sqlkit.IsNotFound(err) || !botEnabled {
			return leaseAllocation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bot_disabled"})
		}
		if err != nil {
			return leaseAllocation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if source == v1.DesktopSourceLocal {
			return leaseAllocation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "desktop_source_local_only"})
		}

		reusedID, err := s.reuseOrClearExistingLeaseTx(ctx, tx, workspaceID, agentID, pinnedMachineID, ensureRunning)
		if err != nil {
			return leaseAllocation{}, err
		}
		if reusedID != "" {
			return leaseAllocation{desktopID: reusedID, created: false}, nil
		}

		var chosen leaseCandidate
		if pinnedMachineID != "" {
			chosen, err = s.pickPinnedHostTx(ctx, tx, workspaceID, pinnedMachineID)
		} else {
			chosen, err = s.pickLeastLoadedHostTx(ctx, tx, workspaceID)
		}
		if err != nil {
			return leaseAllocation{}, err
		}

		desktopID := uuid.NewString()
		now := s.now().UTC()
		if _, err := tx.Exec(ctx, `
			INSERT INTO virtual_desktop_instances (
				id, workspace_id, machine_id, agent_id, backend, state,
				cpus, memory_mib, shm_size_mib, pids_limit, resolution, image, idle_sleep_minutes,
				leased_at, last_activity_at, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, 'docker', 'starting',
				$5, $6, $7, $8, $9, $10, $11,
				$12, $12, $12, $12
			)`,
			desktopID, workspaceID, chosen.id, agentID,
			chosen.cfg.CPUsPerDesktop, chosen.cfg.MemoryMiBPerDesktop, chosen.cfg.ShmSizeMiB, chosen.cfg.PidsLimit,
			chosen.cfg.Resolution, chosen.cfg.Image, chosen.cfg.IdleSleepMinutes,
			now); err != nil {
			return leaseAllocation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "vdesktop_lease_conflict"})
		}
		return leaseAllocation{desktopID: desktopID, created: true}, nil
	})
	if err != nil {
		return v1.VirtualDesktopInstance{}, false, wrapUnavailable(err)
	}
	inst, err := s.getInstance(ctx, workspaceID, alloc.desktopID)
	return inst, alloc.created, err
}

func (s *Service) reuseOrClearExistingLeaseTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, pinnedMachineID string, ensureRunning bool) (string, error) {
	var existingID, existingMachineID, existingMachineName, existingState string
	var existingLastSeen, existingRevoked *time.Time
	var existingStatusRaw []byte
	err := tx.QueryRow(ctx, `
		SELECT i.id::text, i.machine_id::text, coalesce(m.name, ''), i.state, m.last_seen_at, m.revoked_at, m.virtual_desktop_pool_status
		FROM virtual_desktop_instances i
		JOIN machines m ON m.workspace_id = i.workspace_id AND m.id = i.machine_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.state <> 'removing'
		FOR UPDATE OF i`, workspaceID, agentID).
		Scan(&existingID, &existingMachineID, &existingMachineName, &existingState, &existingLastSeen, &existingRevoked, &existingStatusRaw)
	if sqlkit.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if existingRevoked != nil {
		// Previous host was revoked: remove stale DB lease so the Bot can acquire on a healthy host.
		if _, dErr := tx.Exec(ctx, `DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, existingID, workspaceID); dErr != nil {
			return "", v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return "", nil
	}
	if pinnedMachineID != "" && existingMachineID != pinnedMachineID {
		// Do not silently destroy or drift from an existing lease when the pinned host changed.
		return "", v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":            "vdesktop_pinned_machine_mismatch",
			"machine_id":        existingMachineID,
			"machine_name":      existingMachineName,
			"pinned_machine_id": pinnedMachineID,
			"desktop_id":        existingID,
		})
	}
	st := decodePoolStatus(existingStatusRaw)
	if !s.isOnline(existingLastSeen, existingRevoked) || st == nil || !st.DockerAvailable {
		return "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason":     "vdesktop_host_offline",
			"machine_id": existingMachineID,
			"desktop_id": existingID,
		})
	}
	if ensureRunning {
		now := s.now().UTC()
		if existingState == v1.VirtualDesktopStateRunning {
			if _, uErr := tx.Exec(ctx, `
				UPDATE virtual_desktop_instances SET last_activity_at = $3, updated_at = $3
				WHERE id = $1 AND workspace_id = $2`, existingID, workspaceID, now); uErr != nil {
				return "", v1.NewAPIError(v1.ErrUnavailable, nil)
			}
		} else {
			if _, uErr := tx.Exec(ctx, `
				UPDATE virtual_desktop_instances
				SET state = $3, error_reason = '', error_detail = '', last_activity_at = $4, updated_at = $4
				WHERE id = $1 AND workspace_id = $2`,
				existingID, workspaceID, v1.VirtualDesktopStateStarting, now); uErr != nil {
				return "", v1.NewAPIError(v1.ErrUnavailable, nil)
			}
		}
	}
	return existingID, nil
}

func (s *Service) pickPinnedHostTx(ctx context.Context, tx pgx.Tx, workspaceID, pinnedMachineID string) (leaseCandidate, error) {
	var id, name, kind string
	var cfgRaw, statusRaw []byte
	var lastSeen, revokedAt *time.Time
	err := tx.QueryRow(ctx, `
		SELECT m.id::text, m.name, m.kind, m.virtual_desktop_pool_config, m.virtual_desktop_pool_status, m.last_seen_at, m.revoked_at
		FROM machines m
		WHERE m.workspace_id = $1 AND m.id = $2
		FOR UPDATE`, workspaceID, pinnedMachineID).
		Scan(&id, &name, &kind, &cfgRaw, &statusRaw, &lastSeen, &revokedAt)
	if sqlkit.IsNotFound(err) {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason":     "vdesktop_pinned_machine_not_found",
			"machine_id": pinnedMachineID,
		})
	}
	if err != nil {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "vdesktop_pinned_machine_revoked", "machine_id": id, "machine_name": name,
		})
	}
	if kind == "official" {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "official_runtime_host", "machine_id": id,
		})
	}
	cfg := s.decodePoolConfig(cfgRaw)
	if !cfg.Enabled {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "vdesktop_pinned_pool_disabled", "machine_id": id, "machine_name": name,
		})
	}
	if !s.isOnline(lastSeen, revokedAt) {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "vdesktop_pinned_machine_offline", "machine_id": id, "machine_name": name,
		})
	}
	st := decodePoolStatus(statusRaw)
	if st == nil || !st.DockerAvailable {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "vdesktop_pinned_docker_unavailable", "machine_id": id, "machine_name": name,
		})
	}
	active, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*) FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND machine_id = $2 AND state <> 'removing'`, workspaceID, id)
	if err != nil {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if active >= cfg.MaxInstances {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "vdesktop_pinned_machine_full", "machine_id": id, "machine_name": name,
			"active": active, "max_instances": cfg.MaxInstances,
		})
	}
	return leaseCandidate{id: id, name: name, cfg: cfg, active: active, lastSeen: *lastSeen}, nil
}

func (s *Service) pickLeastLoadedHostTx(ctx context.Context, tx pgx.Tx, workspaceID string) (leaseCandidate, error) {
	type hostRow struct {
		id, name            string
		cfgRaw, statusRaw   []byte
		lastSeen, revokedAt *time.Time
	}
	// Lock non-revoked candidate host machines in deterministic ID order to avoid deadlocks.
	rows, err := sqlkit.QueryAll(ctx, tx, `
		SELECT m.id::text, m.name, m.virtual_desktop_pool_config, m.virtual_desktop_pool_status, m.last_seen_at, m.revoked_at
		FROM machines m
		WHERE m.workspace_id = $1
		  AND m.revoked_at IS NULL
		  AND m.kind <> 'official'
		  AND m.virtual_desktop_pool_config IS NOT NULL
		ORDER BY m.id ASC
		FOR UPDATE`,
		func(sc sqlkit.Scanner) (hostRow, error) {
			var h hostRow
			return h, sc.Scan(&h.id, &h.name, &h.cfgRaw, &h.statusRaw, &h.lastSeen, &h.revokedAt)
		}, workspaceID)
	if err != nil {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	candidates := make([]leaseCandidate, 0, len(rows))
	candidateIDs := make([]string, 0, len(rows))
	enabledHosts := 0
	for _, h := range rows {
		cfg := s.decodePoolConfig(h.cfgRaw)
		if !cfg.Enabled {
			continue
		}
		enabledHosts++
		st := decodePoolStatus(h.statusRaw)
		if !s.isOnline(h.lastSeen, h.revokedAt) || st == nil || !st.DockerAvailable {
			continue
		}
		candidates = append(candidates, leaseCandidate{id: h.id, name: h.name, cfg: cfg, lastSeen: *h.lastSeen})
		candidateIDs = append(candidateIDs, h.id)
	}
	if len(candidates) == 0 {
		reason := "vdesktop_pool_not_configured"
		if enabledHosts > 0 {
			reason = "vdesktop_pool_hosts_unavailable"
		}
		return leaseCandidate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": reason})
	}

	activeCounts, err := sqlkit.QueryMap(ctx, tx, `
		SELECT machine_id::text, count(*)::int
		FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND machine_id = ANY($2::uuid[]) AND state <> 'removing'
		GROUP BY machine_id`,
		func(sc sqlkit.Scanner) (string, int, error) {
			var id string
			var count int
			err := sc.Scan(&id, &count)
			return id, count, err
		}, workspaceID, candidateIDs)
	if err != nil {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	available := make([]leaseCandidate, 0, len(candidates))
	for _, c := range candidates {
		c.active = activeCounts[c.id]
		if c.active < c.cfg.MaxInstances {
			available = append(available, c)
		}
	}
	if len(available) == 0 {
		return leaseCandidate{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "vdesktop_pool_capacity_exhausted"})
	}

	sort.Slice(available, func(i, j int) bool {
		// Least-utilized host first (ratio active/max_instances), breaking ties by lower absolute count and freshest heartbeat.
		li := available[i].active * available[j].cfg.MaxInstances
		lj := available[j].active * available[i].cfg.MaxInstances
		if li != lj {
			return li < lj
		}
		if available[i].active != available[j].active {
			return available[i].active < available[j].active
		}
		return available[i].lastSeen.After(available[j].lastSeen)
	})
	return available[0], nil
}
