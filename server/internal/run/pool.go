package run

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/machine"
)

type machineSnapshot struct {
	ID           string
	Kind         string
	OwnerID      string
	Online       bool
	Capacity     int
	Active       int
	Tools        []machine.Tool
	BundledTools []machine.Tool
	Quotas       map[string]v1.ToolQuota
}

type slotCandidate struct {
	Index             int
	Slot              agent.RuntimeSlot
	MachineID         string
	MachineOnline     bool
	MachineCapacity   int
	MachineActive     int
	ToolReady         bool
	QuotaRemainingPct float64
	CooldownUntil     *time.Time
}

func isFailoverReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "quota_exceeded", "rate_limited", "auth_expired",
		"tool_not_available", "tool_start_failed", "tool_timeout",
		"tool_exited", "mcp_unreachable", "mcp_unavailable":
		return true
	default:
		return false
	}
}

func (s *Service) isOfficialMachineTx(ctx context.Context, tx pgx.Tx, workspaceID, machineID string) (bool, error) {
	var kind string
	err := tx.QueryRow(ctx, `
		SELECT kind FROM machines WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID).Scan(&kind)
	if err != nil {
		return false, unavailable()
	}
	return kind == "official", nil
}

func (s *Service) loadMachineSnapshotsTx(ctx context.Context, tx pgx.Tx, workspaceID string, now time.Time) (map[string]machineSnapshot, error) {
	rows, err := tx.Query(ctx, `
		SELECT id::text, kind, coalesce(owner_user_id::text, ''), daemon_state, last_seen_at,
		       coalesce(nullif(capacity, 0), 1), coalesce(daemon_version, ''), tools, bundled_tools, revoked_at
		FROM machines
		WHERE workspace_id = $1`, workspaceID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	out := make(map[string]machineSnapshot)
	offlineAfter := 90 * time.Second
	for rows.Next() {
		var snap machineSnapshot
		var daemonState, daemonVersion string
		var lastSeen, revokedAt *time.Time
		var toolsJSON, bundledJSON []byte
		if err := rows.Scan(&snap.ID, &snap.Kind, &snap.OwnerID, &daemonState, &lastSeen,
			&snap.Capacity, &daemonVersion, &toolsJSON, &bundledJSON, &revokedAt); err != nil {
			return nil, unavailable()
		}
		if len(toolsJSON) > 0 {
			_ = json.Unmarshal(toolsJSON, &snap.Tools)
		}
		if len(bundledJSON) > 0 {
			_ = json.Unmarshal(bundledJSON, &snap.BundledTools)
		}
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
		out[snap.ID] = snap
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}

	activeRows, err := tx.Query(ctx, `
		SELECT machine_id::text, count(*)
		FROM runs
		WHERE workspace_id = $1 AND machine_id IS NOT NULL AND state IN ('leased', 'running', 'waiting')
		GROUP BY machine_id`, workspaceID)
	if err != nil {
		return nil, unavailable()
	}
	defer activeRows.Close()
	for activeRows.Next() {
		var machineID string
		var cnt int
		if err := activeRows.Scan(&machineID, &cnt); err != nil {
			return nil, unavailable()
		}
		if snap, ok := out[machineID]; ok {
			snap.Active = cnt
			out[machineID] = snap
		}
	}
	if err := activeRows.Err(); err != nil {
		return nil, unavailable()
	}

	quotaRows, err := tx.Query(ctx, `
		SELECT machine_id::text, tool, status, windows
		FROM machine_tool_quotas
		WHERE workspace_id = $1`, workspaceID)
	if err != nil {
		return nil, unavailable()
	}
	defer quotaRows.Close()
	for quotaRows.Next() {
		var machineID, tool, status string
		var windowsJSON []byte
		if err := quotaRows.Scan(&machineID, &tool, &status, &windowsJSON); err != nil {
			return nil, unavailable()
		}
		var windows []v1.QuotaWindow
		if len(windowsJSON) > 0 {
			_ = json.Unmarshal(windowsJSON, &windows)
		}
		if snap, ok := out[machineID]; ok {
			snap.Quotas[tool] = v1.ToolQuota{Tool: tool, Status: status, Windows: windows}
		}
	}
	if err := quotaRows.Err(); err != nil {
		return nil, unavailable()
	}

	return out, nil
}

func (s *Service) loadAgentPoolTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string) (agent.RuntimePool, int, string, error) {
	var poolJSON []byte
	var rrCursor int
	var createdBy string
	var runtimeKind, tool string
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
	return pool, rrCursor, createdBy, nil
}

func (s *Service) loadSlotCooldownsTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string) (map[string]*time.Time, error) {
	rows, err := tx.Query(ctx, `
		SELECT slot_id, cooldown_until
		FROM agent_runtime_slot_states
		WHERE workspace_id = $1 AND agent_id = $2 AND cooldown_until IS NOT NULL`,
		workspaceID, agentID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make(map[string]*time.Time)
	for rows.Next() {
		var slotID string
		var until *time.Time
		if err := rows.Scan(&slotID, &until); err != nil {
			return nil, unavailable()
		}
		if until != nil {
			utc := until.UTC()
			out[slotID] = &utc
		}
	}
	return out, rows.Err()
}

func resolveSlotCandidates(pool agent.RuntimePool, createdBy string, machines map[string]machineSnapshot,
	cooldowns map[string]*time.Time, currentMachineID string, currentLimit int, currentActive int) []slotCandidate {

	var officialID, localID string
	localCandidates := make([]string, 0, 2)
	for id, snap := range machines {
		if snap.Kind == "official" && snap.Online {
			officialID = id
		}
		if snap.Kind == "desktop" && snap.OwnerID == createdBy && snap.Online {
			localCandidates = append(localCandidates, id)
		}
	}
	if len(localCandidates) > 0 {
		sort.Strings(localCandidates)
		localID = localCandidates[0]
		for _, id := range localCandidates {
			if id == currentMachineID {
				localID = id
				break
			}
		}
	}

	candidates := make([]slotCandidate, 0, len(pool.Slots))
	for idx, slot := range pool.Slots {
		if slot.ID == "" {
			slot.ID = "slot-1"
		}
		targetID := slot.MachineID
		switch slot.RuntimeKind {
		case agent.RuntimeKindOfficial:
			targetID = officialID
		case agent.RuntimeKindLocal:
			if targetID == "" {
				targetID = localID
			} else if snap, ok := machines[targetID]; !ok || snap.Kind != "desktop" || snap.OwnerID != createdBy {
				targetID = ""
			}
		}

		cand := slotCandidate{
			Index:             idx,
			Slot:              slot,
			MachineID:         targetID,
			QuotaRemainingPct: 100.0,
			CooldownUntil:     cooldowns[slot.ID],
		}

		if snap, ok := machines[targetID]; ok {
			cand.MachineOnline = snap.Online
			cand.MachineCapacity = snap.Capacity
			cand.MachineActive = snap.Active
			if targetID == currentMachineID && currentLimit > 0 {
				cand.MachineCapacity = currentLimit
				cand.MachineActive = currentActive
			}
			cand.ToolReady = isSlotToolReady(slot, snap)
			if q, hasQ := snap.Quotas[slot.Tool]; hasQ {
				cand.QuotaRemainingPct = quotaRemainingPercent(q)
			}
		}
		candidates = append(candidates, cand)
	}
	return candidates
}

func isSlotToolReady(slot agent.RuntimeSlot, snap machineSnapshot) bool {
	local := slot.RuntimeKind == agent.RuntimeKindLocal
	tools := snap.Tools
	if local {
		tools = snap.BundledTools
		// A Daemon that predates the separate catalog reports the app's Pi as a machine tool.
		if len(tools) == 0 {
			tools = snap.Tools
		}
	}
	if len(tools) == 0 {
		return slot.RuntimeKind == agent.RuntimeKindOfficial || local
	}
	for _, t := range tools {
		if t.Tool != slot.Tool {
			continue
		}
		if !t.Installed {
			return false
		}
		if t.VersionSupported != nil && !*t.VersionSupported {
			return false
		}
		// The bundled Pi has no account; its local runtime takes the workspace model endpoint.
		if !local && t.Authenticated != nil && !*t.Authenticated {
			return false
		}
		return true
	}
	return false
}

func quotaRemainingPercent(q v1.ToolQuota) float64 {
	if q.Status == v1.QuotaStatusExhausted {
		return 0
	}
	if q.Balance != nil && !q.Balance.Unlimited && q.Balance.Amount <= 0 && (q.Balance.Limit == nil || *q.Balance.Limit > 0) {
		return 0
	}
	minRem := 100.0
	found := false
	for _, w := range q.Windows {
		if w.RemainingPercent != nil {
			found = true
			if *w.RemainingPercent < minRem {
				minRem = *w.RemainingPercent
			}
		} else if w.UsedPercent != nil {
			found = true
			rem := 100.0 - *w.UsedPercent
			if rem < 0 {
				rem = 0
			}
			if rem < minRem {
				minRem = rem
			}
		}
	}
	if !found {
		return 100.0
	}
	return minRem
}

// choosePoolSlot picks the next runnable slot according to scheduling_mode and exclusion rules.
func choosePoolSlot(pool agent.RuntimePool, rrCursor int, candidates []slotCandidate,
	excluded map[string]bool, initialTool string, now time.Time) (slotCandidate, bool) {

	eligible := make([]slotCandidate, 0, len(candidates))
	for _, c := range candidates {
		if !c.Slot.Enabled || c.MachineID == "" {
			continue
		}
		if excluded[c.Slot.ID] {
			continue
		}
		if c.CooldownUntil != nil && c.CooldownUntil.After(now) {
			continue
		}
		if !c.MachineOnline || !c.ToolReady {
			continue
		}
		if c.MachineActive >= c.MachineCapacity {
			continue
		}
		if !pool.Failover.AllowCrossTool && len(excluded) > 0 && initialTool != "" && c.Slot.Tool != initialTool {
			continue
		}
		eligible = append(eligible, c)
	}
	if len(eligible) == 0 {
		return slotCandidate{}, false
	}

	switch pool.SchedulingMode {
	case v1.ScheduleRoundRobin:
		if rrCursor < 0 {
			rrCursor = 0
		}
		return eligible[rrCursor%len(eligible)], true
	case v1.ScheduleWeighted:
		totalWeight := 0
		for _, c := range eligible {
			w := c.Slot.Weight
			if w <= 0 {
				w = 1
			}
			totalWeight += w
		}
		if totalWeight <= 0 {
			return eligible[0], true
		}
		if rrCursor < 0 {
			rrCursor = 0
		}
		pick := rrCursor % totalWeight
		acc := 0
		for _, c := range eligible {
			w := c.Slot.Weight
			if w <= 0 {
				w = 1
			}
			acc += w
			if pick < acc {
				return c, true
			}
		}
		return eligible[0], true
	case v1.ScheduleLeastLoaded:
		sort.SliceStable(eligible, func(i, j int) bool {
			li := float64(eligible[i].MachineActive) / math.Max(1, float64(eligible[i].MachineCapacity))
			lj := float64(eligible[j].MachineActive) / math.Max(1, float64(eligible[j].MachineCapacity))
			if li != lj {
				return li < lj
			}
			return slotPriorityLess(eligible[i], eligible[j])
		})
		return eligible[0], true
	case v1.ScheduleQuotaAware:
		sort.SliceStable(eligible, func(i, j int) bool {
			if eligible[i].QuotaRemainingPct != eligible[j].QuotaRemainingPct {
				return eligible[i].QuotaRemainingPct > eligible[j].QuotaRemainingPct
			}
			return slotPriorityLess(eligible[i], eligible[j])
		})
		return eligible[0], true
	default:
		// priority
		sort.SliceStable(eligible, func(i, j int) bool {
			return slotPriorityLess(eligible[i], eligible[j])
		})
		return eligible[0], true
	}
}

func slotPriorityLess(a, b slotCandidate) bool {
	pa := a.Slot.Priority
	if pa <= 0 {
		pa = a.Index + 1
	}
	pb := b.Slot.Priority
	if pb <= 0 {
		pb = b.Index + 1
	}
	if pa != pb {
		return pa < pb
	}
	return a.Index < b.Index
}

func (s *Service) selectSlotForMachineTx(ctx context.Context, tx pgx.Tx, m machine.Credential,
	machines map[string]machineSnapshot, agentID string, attemptedSlots []string, targetSlotID string,
	currentLimit, currentActive int, now time.Time) (string, bool, error) {

	pool, rrCursor, createdBy, err := s.loadAgentPoolTx(ctx, tx, m.WorkspaceID, agentID)
	if err != nil {
		return "", false, err
	}
	if machines == nil {
		machines, err = s.loadMachineSnapshotsTx(ctx, tx, m.WorkspaceID, now)
		if err != nil {
			return "", false, err
		}
	}
	cooldowns, err := s.loadSlotCooldownsTx(ctx, tx, m.WorkspaceID, agentID)
	if err != nil {
		return "", false, err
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

	excluded := make(map[string]bool, len(attemptedSlots))
	for _, id := range attemptedSlots {
		if id != "" {
			excluded[id] = true
		}
	}
	initialTool := ""
	if len(attemptedSlots) > 0 {
		for _, slot := range pool.Slots {
			if slot.ID == attemptedSlots[0] {
				initialTool = slot.Tool
				break
			}
		}
	}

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
	excluded := make(map[string]bool, len(attemptedSlots))
	for _, id := range attemptedSlots {
		if id != "" {
			excluded[id] = true
		}
	}
	initialTool := ""
	if len(attemptedSlots) > 0 {
		for _, slot := range pool.Slots {
			if slot.ID == attemptedSlots[0] {
				initialTool = slot.Tool
				break
			}
		}
	}
	_, ok := choosePoolSlot(pool, 0, candidates, excluded, initialTool, now)
	return ok, pool.Failover, nil
}
