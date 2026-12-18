package run

import (
	"math"
	"sort"
	"strings"
	"time"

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

func buildAttemptedSlotExclusion(pool agent.RuntimePool, attemptedSlots []string) (map[string]bool, string) {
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
	return excluded, initialTool
}
