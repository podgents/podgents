package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	maxPoolSlots      = 16
	defaultMaxRetry   = 3
	defaultCooldown   = 300
	maxCooldownSecond = 86400
)

// FailoverPolicy controls how failed or exhausted runtime slots are skipped and cooled down.
type FailoverPolicy struct {
	Enabled         bool `json:"enabled"`
	AllowCrossTool  bool `json:"allow_cross_tool"`
	MaxAttempts     int  `json:"max_attempts"`
	CooldownSeconds int  `json:"cooldown_seconds"`
}

// RuntimeSlot represents one selectable execution target inside an agent's runtime pool.
type RuntimeSlot struct {
	ID            string   `json:"id"`
	Enabled       bool     `json:"enabled"`
	Priority      int      `json:"priority"`
	Weight        int      `json:"weight"`
	RuntimeKind   string   `json:"runtime_kind"`
	MachineID     string   `json:"machine_id"`
	Tool          string   `json:"tool"`
	Model         string   `json:"model"`
	ThinkingLevel string   `json:"thinking_level"`
	FastMode      bool     `json:"fast_mode"`
	LaunchArgs    []string `json:"launch_args"`

	// Live operational fields hydrated on read; never persisted in config snapshots.
	Runtime        *RuntimeSummary      `json:"runtime,omitempty"`
	ModelService   *ModelServiceSummary `json:"model_service,omitempty"`
	Quota          *v1.ToolQuota        `json:"quota,omitempty"`
	CooldownUntil  *time.Time           `json:"cooldown_until,omitempty"`
	CooldownReason string               `json:"cooldown_reason,omitempty"`
	FailureCount   int                  `json:"failure_count,omitempty"`
}

// RuntimePool defines the ordered execution targets, scheduling mode, and failover policy for an agent.
type RuntimePool struct {
	SchedulingMode string         `json:"scheduling_mode"`
	Failover       FailoverPolicy `json:"failover"`
	Slots          []RuntimeSlot  `json:"slots"`
}

type slotHealth struct {
	CooldownUntil  *time.Time
	CooldownReason string
	FailureCount   int
}

func defaultFailoverPolicy() FailoverPolicy {
	return FailoverPolicy{
		Enabled:         true,
		AllowCrossTool:  true,
		MaxAttempts:     defaultMaxRetry,
		CooldownSeconds: defaultCooldown,
	}
}

func defaultPoolFromConfig(cfg storedConfig) RuntimePool {
	machineID := ""
	if cfg.MachineID != nil {
		machineID = *cfg.MachineID
	}
	launchArgs := cfg.LaunchArgs
	if launchArgs == nil {
		launchArgs = []string{}
	}
	kind := cfg.RuntimeKind
	if kind == "" {
		kind = RuntimeKindMachine
	}
	tool := cfg.Tool
	if tool == "" {
		tool = "pi"
	}
	return RuntimePool{
		SchedulingMode: v1.SchedulePriority,
		Failover:       defaultFailoverPolicy(),
		Slots: []RuntimeSlot{{
			ID:            "slot-1",
			Enabled:       true,
			Priority:      1,
			Weight:        1,
			RuntimeKind:   kind,
			MachineID:     machineID,
			Tool:          tool,
			Model:         cfg.Model,
			ThinkingLevel: cfg.ThinkingLevel,
			FastMode:      cfg.FastMode,
			LaunchArgs:    append([]string{}, launchArgs...),
		}},
	}
}

// effectivePool returns a normalized pool, falling back to a single-slot pool for legacy rows.
func (cfg storedConfig) effectivePool() RuntimePool {
	if len(cfg.RuntimePool.Slots) == 0 {
		return defaultPoolFromConfig(cfg)
	}
	pool := cfg.RuntimePool
	if pool.SchedulingMode == "" {
		pool.SchedulingMode = v1.SchedulePriority
	}
	if pool.Failover.MaxAttempts <= 0 {
		pool.Failover.MaxAttempts = defaultMaxRetry
	}
	if pool.Failover.CooldownSeconds < 0 {
		pool.Failover.CooldownSeconds = defaultCooldown
	}
	slots := make([]RuntimeSlot, 0, len(pool.Slots))
	for i, s := range pool.Slots {
		if s.ID == "" {
			s.ID = fmt.Sprintf("slot-%d", i+1)
		}
		if s.Priority <= 0 {
			s.Priority = i + 1
		}
		if s.Weight <= 0 {
			s.Weight = 1
		}
		if s.LaunchArgs == nil {
			s.LaunchArgs = []string{}
		}
		slots = append(slots, s)
	}
	pool.Slots = slots
	return pool
}

// primarySlot returns the first enabled slot, or the first slot if none are enabled.
func (p RuntimePool) primarySlot() RuntimeSlot {
	for _, s := range p.Slots {
		if s.Enabled {
			return s
		}
	}
	if len(p.Slots) > 0 {
		return p.Slots[0]
	}
	return RuntimeSlot{}
}

// findSlot looks up a slot by ID, falling back to the primary slot when slotID is empty.
func (p RuntimePool) findSlot(slotID string) (RuntimeSlot, bool) {
	if slotID == "" {
		s := p.primarySlot()
		return s, s.ID != ""
	}
	for _, s := range p.Slots {
		if s.ID == slotID {
			return s, true
		}
	}
	return RuntimeSlot{}, false
}

func (s *Service) loadSlotStates(ctx context.Context, workspaceID string) (map[string]map[string]slotHealth, error) {
	type row struct {
		agentID string
		slotID  string
		health  slotHealth
	}
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT agent_id::text, slot_id, cooldown_until, cooldown_reason, failure_count
		FROM agent_runtime_slot_states
		WHERE workspace_id = $1`,
		func(sc sqlkit.Scanner) (row, error) {
			var r row
			var cooldown *time.Time
			if err := sc.Scan(&r.agentID, &r.slotID, &cooldown, &r.health.CooldownReason, &r.health.FailureCount); err != nil {
				return row{}, err
			}
			if cooldown != nil {
				utc := cooldown.UTC()
				r.health.CooldownUntil = &utc
			}
			return r, nil
		}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := make(map[string]map[string]slotHealth)
	for _, r := range rows {
		if out[r.agentID] == nil {
			out[r.agentID] = make(map[string]slotHealth)
		}
		out[r.agentID][r.slotID] = r.health
	}
	return out, nil
}

func (s *Service) loadMachineToolQuotas(ctx context.Context, workspaceID string) (map[string]map[string]v1.ToolQuota, error) {
	type row struct {
		machineID string
		quota     v1.ToolQuota
	}
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT machine_id::text, tool, provider, quota_kind, plan, status,
		       windows, balance, source, detail, detected_at
		FROM machine_tool_quotas
		WHERE workspace_id = $1`,
		func(sc sqlkit.Scanner) (row, error) {
			var r row
			var windowsJSON, balanceJSON []byte
			if err := sc.Scan(&r.machineID, &r.quota.Tool, &r.quota.Provider, &r.quota.Kind, &r.quota.Plan, &r.quota.Status,
				&windowsJSON, &balanceJSON, &r.quota.Source, &r.quota.Detail, &r.quota.DetectedAt); err != nil {
				return row{}, err
			}
			r.quota.DetectedAt = r.quota.DetectedAt.UTC()
			r.quota.Windows = []v1.QuotaWindow{}
			if len(windowsJSON) > 0 {
				_ = json.Unmarshal(windowsJSON, &r.quota.Windows)
			}
			if len(balanceJSON) > 0 {
				var b v1.QuotaBalance
				if json.Unmarshal(balanceJSON, &b) == nil {
					r.quota.Balance = &b
				}
			}
			return r, nil
		}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := make(map[string]map[string]v1.ToolQuota)
	for _, r := range rows {
		if out[r.machineID] == nil {
			out[r.machineID] = make(map[string]v1.ToolQuota)
		}
		out[r.machineID][r.quota.Tool] = r.quota
	}
	return out, nil
}

func hydratePool(agentID, createdBy string, pool RuntimePool, machines map[string]machineRef,
	quotas map[string]map[string]v1.ToolQuota, slotStates map[string]map[string]slotHealth,
	service modelcfg.View, now time.Time) RuntimePool {
	return hydratePoolWithIndex(agentID, createdBy, pool, machines, nil, quotas, slotStates, service, now)
}

func hydratePoolWithIndex(agentID, createdBy string, pool RuntimePool, machines map[string]machineRef,
	ownerMachines map[string]string, quotas map[string]map[string]v1.ToolQuota,
	slotStates map[string]map[string]slotHealth, service modelcfg.View, now time.Time) RuntimePool {

	hydrated := RuntimePool{
		SchedulingMode: pool.SchedulingMode,
		Failover:       pool.Failover,
		Slots:          make([]RuntimeSlot, 0, len(pool.Slots)),
	}
	agentStates := slotStates[agentID]
	for _, slot := range pool.Slots {
		item := slot
		if len(slot.LaunchArgs) > 0 {
			item.LaunchArgs = append([]string(nil), slot.LaunchArgs...)
		} else {
			item.LaunchArgs = []string{}
		}
		targetMachineID := slot.MachineID
		switch slot.RuntimeKind {
		case RuntimeKindOfficial:
			if targetMachineID != "" {
				item.Runtime, item.ModelService = officialRuntimeSummary(targetMachineID, slot.Model, machines, service)
			}
		case RuntimeKindLocal:
			localID, found := resolveLocalMachineWithIndex(machines, ownerMachines, createdBy, slot.MachineID)
			targetMachineID = localID
			item.Runtime, item.ModelService = localRuntimeSummary(localID, found, slot.Model, machines, service)
		default:
			if targetMachineID != "" {
				item.Runtime = runtimeSummary(targetMachineID, slot.Tool, machines)
			}
		}
		if targetMachineID != "" && quotas != nil {
			if byTool := quotas[targetMachineID]; byTool != nil {
				if q, ok := byTool[slot.Tool]; ok {
					copyQ := q
					item.Quota = &copyQ
				}
			}
		}
		if agentStates != nil {
			if st, ok := agentStates[slot.ID]; ok {
				item.FailureCount = st.FailureCount
				if st.CooldownUntil != nil && st.CooldownUntil.After(now) {
					item.CooldownUntil = st.CooldownUntil
					item.CooldownReason = st.CooldownReason
				}
			}
		}
		hydrated.Slots = append(hydrated.Slots, item)
	}
	return hydrated
}

// sameRuntimePool compares persisted runtime pool configurations structurally without allocating.
func sameRuntimePool(a, b RuntimePool) bool {
	if len(a.Slots) == 0 && len(b.Slots) == 0 {
		return true
	}
	if len(a.Slots) == 0 {
		a = defaultPoolFromConfig(storedConfig{})
	}
	if len(b.Slots) == 0 {
		b = defaultPoolFromConfig(storedConfig{})
	}
	if normalizeSchedulingMode(a.SchedulingMode) != normalizeSchedulingMode(b.SchedulingMode) ||
		normalizeFailover(a.Failover) != normalizeFailover(b.Failover) ||
		len(a.Slots) != len(b.Slots) {
		return false
	}
	for i := range a.Slots {
		sa, sb := a.Slots[i], b.Slots[i]
		idA, idB := sa.ID, sb.ID
		if idA == "" {
			idA = fmt.Sprintf("slot-%d", i+1)
		}
		if idB == "" {
			idB = fmt.Sprintf("slot-%d", i+1)
		}
		prioA, prioB := sa.Priority, sb.Priority
		if prioA <= 0 {
			prioA = i + 1
		}
		if prioB <= 0 {
			prioB = i + 1
		}
		wA, wB := sa.Weight, sb.Weight
		if wA <= 0 {
			wA = 1
		}
		if wB <= 0 {
			wB = 1
		}
		if idA != idB ||
			sa.Enabled != sb.Enabled ||
			prioA != prioB ||
			wA != wB ||
			sa.RuntimeKind != sb.RuntimeKind ||
			sa.MachineID != sb.MachineID ||
			sa.Tool != sb.Tool ||
			sa.Model != sb.Model ||
			sa.ThinkingLevel != sb.ThinkingLevel ||
			sa.FastMode != sb.FastMode ||
			!slices.Equal(sa.LaunchArgs, sb.LaunchArgs) {
			return false
		}
	}
	return true
}

func normalizeSchedulingMode(mode string) string {
	if mode == "" {
		return v1.SchedulePriority
	}
	return mode
}

func normalizeFailover(f FailoverPolicy) FailoverPolicy {
	if f.MaxAttempts <= 0 {
		f.MaxAttempts = defaultMaxRetry
	}
	if f.CooldownSeconds < 0 {
		f.CooldownSeconds = defaultCooldown
	}
	return f
}
