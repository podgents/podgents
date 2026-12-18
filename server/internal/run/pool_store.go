package run

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type agentPoolEntry struct {
	Pool      agent.RuntimePool
	RRCursor  int
	CreatedBy string
}

type slotSelectionCache struct {
	Pools     map[string]agentPoolEntry
	Cooldowns map[string]map[string]*time.Time
}

func normalizeAgentPool(poolJSON []byte, runtimeKind string, machineID *string, tool string) agent.RuntimePool {
	var pool agent.RuntimePool
	if len(poolJSON) > 0 {
		_ = json.Unmarshal(poolJSON, &pool)
	}
	if len(pool.Slots) == 0 {
		mID := ""
		if machineID != nil {
			mID = *machineID
		}
		pool = agent.RuntimePool{
			SchedulingMode: v1.SchedulePriority,
			Failover:       agent.FailoverPolicy{Enabled: true, AllowCrossTool: true, MaxAttempts: 3, CooldownSeconds: 300},
			Slots: []agent.RuntimeSlot{{
				ID:          "slot-1",
				Enabled:     true,
				Priority:    1,
				Weight:      1,
				RuntimeKind: runtimeKind,
				MachineID:   mID,
				Tool:        tool,
			}},
		}
	}
	if pool.SchedulingMode == "" {
		pool.SchedulingMode = v1.SchedulePriority
	}
	return pool
}

func (s *Service) loadMachineSnapshotsTx(ctx context.Context, tx pgx.Tx, workspaceID string, now time.Time) (map[string]machineSnapshot, error) {
	offlineAfter := 90 * time.Second
	out, err := sqlkit.QueryMap(ctx, tx, `
		SELECT id::text, kind, coalesce(owner_user_id::text, ''), daemon_state, last_seen_at,
		       coalesce(nullif(capacity, 0), 1), coalesce(daemon_version, ''), tools, bundled_tools, revoked_at
		FROM machines
		WHERE workspace_id = $1`,
		func(sc sqlkit.Scanner) (string, machineSnapshot, error) {
			var snap machineSnapshot
			var daemonState, daemonVersion string
			var lastSeen, revokedAt *time.Time
			var toolsJSON, bundledJSON []byte
			if err := sc.Scan(&snap.ID, &snap.Kind, &snap.OwnerID, &daemonState, &lastSeen,
				&snap.Capacity, &daemonVersion, &toolsJSON, &bundledJSON, &revokedAt); err != nil {
				return "", machineSnapshot{}, err
			}
			snap.Tools = sqlkit.UnmarshalJSONOr(toolsJSON, ([]machine.Tool)(nil))
			snap.BundledTools = sqlkit.UnmarshalJSONOr(bundledJSON, ([]machine.Tool)(nil))
			snap.Quotas = make(map[string]v1.ToolQuota)
			online := revokedAt == nil && !BelowMinDaemonVersion(daemonVersion, s.opts.MinDaemonVersion)
			if online {
				if lastSeen != nil {
					online = now.Sub(*lastSeen) <= offlineAfter
				} else {
					online = daemonState == "online"
				}
			}
			snap.Online = online
			return snap.ID, snap, nil
		}, workspaceID)
	if err != nil {
		return nil, unavailable()
	}

	activeCounts, err := sqlkit.QueryMap(ctx, tx, `
		SELECT machine_id::text, count(*)::int
		FROM runs
		WHERE workspace_id = $1 AND machine_id IS NOT NULL AND state IN ('leased', 'running', 'waiting')
		GROUP BY machine_id`,
		func(sc sqlkit.Scanner) (string, int, error) {
			var machineID string
			var cnt int
			err := sc.Scan(&machineID, &cnt)
			return machineID, cnt, err
		}, workspaceID)
	if err != nil {
		return nil, unavailable()
	}
	for machineID, cnt := range activeCounts {
		if snap, ok := out[machineID]; ok {
			snap.Active = cnt
			out[machineID] = snap
		}
	}

	type quotaRow struct {
		MachineID string
		Quota     v1.ToolQuota
	}
	quotaRows, err := sqlkit.QueryAll(ctx, tx, `
		SELECT machine_id::text, tool, status, windows
		FROM machine_tool_quotas
		WHERE workspace_id = $1`,
		func(sc sqlkit.Scanner) (quotaRow, error) {
			var r quotaRow
			var windowsJSON []byte
			if err := sc.Scan(&r.MachineID, &r.Quota.Tool, &r.Quota.Status, &windowsJSON); err != nil {
				return quotaRow{}, err
			}
			r.Quota.Windows = sqlkit.UnmarshalJSONOr(windowsJSON, ([]v1.QuotaWindow)(nil))
			return r, nil
		}, workspaceID)
	if err != nil {
		return nil, unavailable()
	}
	for _, qr := range quotaRows {
		if snap, ok := out[qr.MachineID]; ok {
			snap.Quotas[qr.Quota.Tool] = qr.Quota
		}
	}

	return out, nil
}

func (s *Service) loadAgentPoolTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string) (agent.RuntimePool, int, string, error) {
	var poolJSON []byte
	var rrCursor int
	var createdBy, runtimeKind, tool string
	var machineID *string
	err := tx.QueryRow(ctx, `
		SELECT a.runtime_pool, a.runtime_rr_cursor, a.created_by::text,
		       a.runtime_kind, a.machine_id::text, a.tool
		FROM agents a
		WHERE a.workspace_id = $1 AND a.id = $2`, workspaceID, agentID,
	).Scan(&poolJSON, &rrCursor, &createdBy, &runtimeKind, &machineID, &tool)
	if err != nil {
		return agent.RuntimePool{}, 0, "", unavailable()
	}
	return normalizeAgentPool(poolJSON, runtimeKind, machineID, tool), rrCursor, createdBy, nil
}

// loadSlotSelectionCacheTx batch-loads runtime pools and slot cooldowns for a set of candidate agents
// so candidate loops avoid per-candidate N+1 queries.
func (s *Service) loadSlotSelectionCacheTx(ctx context.Context, tx pgx.Tx, workspaceID string, agentIDs []string) (*slotSelectionCache, error) {
	unique := sqlkit.UniqueNonEmpty(agentIDs)
	if len(unique) == 0 {
		return &slotSelectionCache{}, nil
	}
	pools, err := sqlkit.QueryMap(ctx, tx, `
		SELECT a.id::text, a.runtime_pool, a.runtime_rr_cursor, a.created_by::text,
		       a.runtime_kind, a.machine_id::text, a.tool
		FROM agents a
		WHERE a.workspace_id = $1 AND a.id = ANY($2::uuid[])`,
		func(sc sqlkit.Scanner) (string, agentPoolEntry, error) {
			var id, createdBy, runtimeKind, tool string
			var poolJSON []byte
			var rrCursor int
			var machineID *string
			if err := sc.Scan(&id, &poolJSON, &rrCursor, &createdBy, &runtimeKind, &machineID, &tool); err != nil {
				return "", agentPoolEntry{}, err
			}
			return id, agentPoolEntry{
				Pool:      normalizeAgentPool(poolJSON, runtimeKind, machineID, tool),
				RRCursor:  rrCursor,
				CreatedBy: createdBy,
			}, nil
		}, workspaceID, unique)
	if err != nil {
		return nil, unavailable()
	}

	type cooldownRow struct {
		AgentID string
		SlotID  string
		Until   *time.Time
	}
	cdRows, err := sqlkit.QueryAll(ctx, tx, `
		SELECT agent_id::text, slot_id, cooldown_until
		FROM agent_runtime_slot_states
		WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[]) AND cooldown_until IS NOT NULL`,
		func(sc sqlkit.Scanner) (cooldownRow, error) {
			var r cooldownRow
			err := sc.Scan(&r.AgentID, &r.SlotID, &r.Until)
			return r, err
		}, workspaceID, unique)
	if err != nil {
		return nil, unavailable()
	}
	cooldowns := make(map[string]map[string]*time.Time, len(unique))
	for _, r := range cdRows {
		if r.Until == nil {
			continue
		}
		utc := r.Until.UTC()
		if cooldowns[r.AgentID] == nil {
			cooldowns[r.AgentID] = make(map[string]*time.Time)
		}
		cooldowns[r.AgentID][r.SlotID] = &utc
	}
	return &slotSelectionCache{Pools: pools, Cooldowns: cooldowns}, nil
}

func (s *Service) loadSlotCooldownsTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string) (map[string]*time.Time, error) {
	out, err := sqlkit.QueryMap(ctx, tx, `
		SELECT slot_id, cooldown_until
		FROM agent_runtime_slot_states
		WHERE workspace_id = $1 AND agent_id = $2 AND cooldown_until IS NOT NULL`,
		func(sc sqlkit.Scanner) (string, *time.Time, error) {
			var slotID string
			var until *time.Time
			if err := sc.Scan(&slotID, &until); err != nil {
				return "", nil, err
			}
			if until != nil {
				utc := until.UTC()
				until = &utc
			}
			return slotID, until, nil
		}, workspaceID, agentID)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) selectSlotForMachineTx(ctx context.Context, tx pgx.Tx, m machine.Credential,
	machines map[string]machineSnapshot, agentID string, attemptedSlots []string, targetSlotID string,
	currentLimit, currentActive int, now time.Time) (string, bool, error) {
	return s.selectSlotForMachineCachedTx(ctx, tx, m, machines, nil, agentID, attemptedSlots, targetSlotID, currentLimit, currentActive, now)
}

func (s *Service) selectSlotForMachineCachedTx(ctx context.Context, tx pgx.Tx, m machine.Credential,
	machines map[string]machineSnapshot, cache *slotSelectionCache, agentID string, attemptedSlots []string, targetSlotID string,
	currentLimit, currentActive int, now time.Time) (string, bool, error) {

	var pool agent.RuntimePool
	var rrCursor int
	var createdBy string
	var cooldowns map[string]*time.Time
	var err error

	if cache != nil {
		if entry, ok := cache.Pools[agentID]; ok {
			pool, rrCursor, createdBy = entry.Pool, entry.RRCursor, entry.CreatedBy
			cooldowns = cache.Cooldowns[agentID]
		}
	}
	if len(pool.Slots) == 0 {
		pool, rrCursor, createdBy, err = s.loadAgentPoolTx(ctx, tx, m.WorkspaceID, agentID)
		if err != nil {
			return "", false, err
		}
		cooldowns, err = s.loadSlotCooldownsTx(ctx, tx, m.WorkspaceID, agentID)
		if err != nil {
			return "", false, err
		}
	}
	if machines == nil {
		machines, err = s.loadMachineSnapshotsTx(ctx, tx, m.WorkspaceID, now)
		if err != nil {
			return "", false, err
		}
	}

	candidates := resolveSlotCandidates(pool, createdBy, machines, cooldowns, m.MachineID, currentLimit, currentActive)
	if targetSlotID != "" {
		targetExistsAndEnabled := false
		for _, c := range candidates {
			if c.Slot.ID != targetSlotID || !c.Slot.Enabled {
				continue
			}
			targetExistsAndEnabled = true
			if c.MachineID == m.MachineID &&
				c.MachineOnline && c.ToolReady && c.MachineActive < c.MachineCapacity &&
				(c.CooldownUntil == nil || !c.CooldownUntil.After(now)) {
				return c.Slot.ID, true, nil
			}
		}
		if targetExistsAndEnabled {
			return "", false, nil
		}
		// Requested slot was removed or disabled; fall back to normal pool selection instead of stalling queued work.
	}

	excluded, initialTool := buildAttemptedSlotExclusion(pool, attemptedSlots)
	chosen, ok := choosePoolSlot(pool, rrCursor, candidates, excluded, initialTool, now)
	if !ok || chosen.MachineID != m.MachineID {
		return "", false, nil
	}
	if pool.SchedulingMode == v1.ScheduleRoundRobin || pool.SchedulingMode == v1.ScheduleWeighted {
		if _, err := tx.Exec(ctx, `
			UPDATE agents SET runtime_rr_cursor = runtime_rr_cursor + 1
			WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, agentID); err != nil {
			return "", false, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if cache != nil {
			if entry, ok := cache.Pools[agentID]; ok {
				entry.RRCursor++
				cache.Pools[agentID] = entry
			}
		}
	}
	return chosen.Slot.ID, true, nil
}

func (s *Service) recordSlotSuccessTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, slotID string, now time.Time) error {
	if slotID == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_runtime_slot_states (workspace_id, agent_id, slot_id, cooldown_until, cooldown_reason, failure_count, last_success_at, updated_at)
		VALUES ($1,$2,$3,NULL,'',0,$4,$4)
		ON CONFLICT (agent_id, slot_id) DO UPDATE
		SET cooldown_until = NULL, cooldown_reason = '', failure_count = 0, last_success_at = EXCLUDED.last_success_at, updated_at = EXCLUDED.updated_at`,
		workspaceID, agentID, slotID, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *Service) recordSlotFailureTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, slotID, reason string, cooldownSeconds int, now time.Time) error {
	if slotID == "" {
		return nil
	}
	if cooldownSeconds <= 0 {
		cooldownSeconds = 300
	}
	until := now.Add(time.Duration(cooldownSeconds) * time.Second)
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_runtime_slot_states (workspace_id, agent_id, slot_id, cooldown_until, cooldown_reason, failure_count, last_failure_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,1,$6,$6)
		ON CONFLICT (agent_id, slot_id) DO UPDATE
		SET cooldown_until = EXCLUDED.cooldown_until,
		    cooldown_reason = EXCLUDED.cooldown_reason,
		    failure_count = agent_runtime_slot_states.failure_count + 1,
		    last_failure_at = EXCLUDED.last_failure_at,
		    updated_at = EXCLUDED.updated_at`,
		workspaceID, agentID, slotID, until, reason, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *Service) hasFailoverCandidateTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string, attemptedSlots []string, now time.Time) (bool, agent.FailoverPolicy, error) {
	pool, _, createdBy, err := s.loadAgentPoolTx(ctx, tx, workspaceID, agentID)
	if err != nil {
		return false, agent.FailoverPolicy{}, err
	}
	if !pool.Failover.Enabled {
		return false, pool.Failover, nil
	}
	machines, err := s.loadMachineSnapshotsTx(ctx, tx, workspaceID, now)
	if err != nil {
		return false, pool.Failover, err
	}
	cooldowns, err := s.loadSlotCooldownsTx(ctx, tx, workspaceID, agentID)
	if err != nil {
		return false, pool.Failover, err
	}
	candidates := resolveSlotCandidates(pool, createdBy, machines, cooldowns, "", 0, 0)
	excluded, initialTool := buildAttemptedSlotExclusion(pool, attemptedSlots)
	_, ok := choosePoolSlot(pool, 0, candidates, excluded, initialTool, now)
	return ok, pool.Failover, nil
}
