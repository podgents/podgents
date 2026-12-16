package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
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

// primarySlot returns the first enabled slot (or the first slot if none are enabled).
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

func validSchedulingMode(mode string) bool {
	switch mode {
	case v1.SchedulePriority, v1.ScheduleRoundRobin, v1.ScheduleWeighted, v1.ScheduleLeastLoaded, v1.ScheduleQuotaAware:
		return true
	default:
		return false
	}
}

func validToolName(tool string) bool {
	switch tool {
	case "claude-code", "codex", "pi", "gemini", "qoder", "qoderclicn", "cursor", "codebuddy", "qwen",
		"kimi", "copilot", "opencode", "deveco", "codearts", "openclaw", "hermes", "reasonix", "kiro",
		"traecli", "grok", "antigravity", "qwenpaw", "mcode", "dsh", "dim", "zeroclaw", "cline", "kilo", "goose", "command-code", "mistral-vibe", "openhands":
		return true
	default:
		return false
	}
}

func (s *Service) validatePool(ctx context.Context, tx pgx.Tx, workspaceID, ownerID, visibility string, in Write, previous *storedConfig) (RuntimePool, machine.Tool, error) {
	var rawPool RuntimePool
	if in.RuntimePool != nil {
		rawPool = *in.RuntimePool
	} else {
		rawPool = RuntimePool{
			SchedulingMode: v1.SchedulePriority,
			Failover:       defaultFailoverPolicy(),
			Slots: []RuntimeSlot{{
				ID:            "slot-1",
				Enabled:       true,
				Priority:      1,
				Weight:        1,
				RuntimeKind:   in.RuntimeKind,
				MachineID:     in.MachineID,
				Tool:          in.Tool,
				Model:         in.Model,
				ThinkingLevel: in.ThinkingLevel,
				FastMode:      in.FastMode,
				LaunchArgs:    in.LaunchArgs,
			}},
		}
	}

	mode := strings.TrimSpace(rawPool.SchedulingMode)
	if mode == "" {
		mode = v1.SchedulePriority
	}
	if !validSchedulingMode(mode) {
		return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_pool.scheduling_mode"})
	}
	failover := rawPool.Failover
	if failover.MaxAttempts <= 0 {
		failover.MaxAttempts = defaultMaxRetry
	}
	if failover.MaxAttempts > 10 {
		return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_pool.failover.max_attempts"})
	}
	if failover.CooldownSeconds < 0 || failover.CooldownSeconds > maxCooldownSecond {
		return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_pool.failover.cooldown_seconds"})
	}

	if len(rawPool.Slots) == 0 || len(rawPool.Slots) > maxPoolSlots {
		return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_pool.slots"})
	}

	seenIDs := make(map[string]bool, len(rawPool.Slots))
	normalizedSlots := make([]RuntimeSlot, 0, len(rawPool.Slots))
	var primaryTool machine.Tool
	primarySelected := false
	hasEnabled := false

	for i, slot := range rawPool.Slots {
		slotID := strings.TrimSpace(slot.ID)
		if slotID == "" {
			slotID = fmt.Sprintf("slot-%d", i+1)
		}
		if len(slotID) > 64 || seenIDs[slotID] {
			return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_pool.slots.id"})
		}
		seenIDs[slotID] = true

		if in.RuntimePool == nil {
			slot.Enabled = true
		}
		if slot.Enabled {
			hasEnabled = true
		}
		priority := slot.Priority
		if priority <= 0 {
			priority = i + 1
		}
		weight := slot.Weight
		if weight <= 0 {
			weight = 1
		}
		if weight > 100 {
			weight = 100
		}

		kind := strings.TrimSpace(slot.RuntimeKind)
		switch kind {
		case "":
			kind = RuntimeKindMachine
		case RuntimeKindMachine, RuntimeKindOfficial, RuntimeKindLocal:
		default:
			return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_kind"})
		}
		if kind == RuntimeKindLocal && visibility != "private" {
			return RuntimePool{}, machine.Tool{}, unsupportedConfig("visibility", "local_runtime_private", "visibility",
				"本地运行时只对本人生效", nil)
		}

		model := strings.TrimSpace(slot.Model)
		if model != "" && !modelPattern.MatchString(model) {
			return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "model"})
		}
		launchArgs, err := normalizeLaunchArgs(slot.LaunchArgs)
		if err != nil {
			return RuntimePool{}, machine.Tool{}, err
		}

		normalized := RuntimeSlot{
			ID:            slotID,
			Enabled:       slot.Enabled,
			Priority:      priority,
			Weight:        weight,
			RuntimeKind:   kind,
			MachineID:     strings.TrimSpace(slot.MachineID),
			Tool:          strings.TrimSpace(slot.Tool),
			Model:         model,
			ThinkingLevel: strings.TrimSpace(slot.ThinkingLevel),
			FastMode:      slot.FastMode,
			LaunchArgs:    launchArgs,
		}

		var tool machine.Tool
		if kind == RuntimeKindOfficial {
			if normalized.Tool != "" && normalized.Tool != "pi" {
				return RuntimePool{}, machine.Tool{}, unsupportedConfig("tool", "official_runtime_tool", "tool",
					"官方运行时只提供 Pi", map[string]any{"tool": normalized.Tool})
			}
			normalized.Tool = "pi"
			machineID, err := s.officialMachine(ctx, tx, workspaceID)
			if err != nil {
				return RuntimePool{}, machine.Tool{}, err
			}
			normalized.MachineID = machineID
			if reported, ok, err := reportedTool(ctx, tx, workspaceID, machineID, "pi"); err != nil {
				return RuntimePool{}, machine.Tool{}, err
			} else if ok {
				tool = reported
			}
			tmpCfg := storedConfig{Model: normalized.Model, ThinkingLevel: normalized.ThinkingLevel}
			if err := s.adoptOfficialModel(ctx, workspaceID, &tmpCfg, normalized.FastMode); err != nil {
				return RuntimePool{}, machine.Tool{}, err
			}
			normalized.Model = tmpCfg.Model
			normalized.ThinkingLevel = tmpCfg.ThinkingLevel
			normalized.FastMode = false
		} else if kind == RuntimeKindLocal {
			if normalized.Tool != "" && normalized.Tool != "pi" {
				return RuntimePool{}, machine.Tool{}, unsupportedConfig("tool", "local_runtime_tool", "tool",
					"本地运行时只提供自带 Pi", map[string]any{"tool": normalized.Tool})
			}
			normalized.Tool = "pi"
			targetMachineID := normalized.MachineID
			if targetMachineID == "" && previous != nil {
				if prevID := previousLocalMachine(previous, slotID, in.RuntimePool == nil); prevID != "" {
					if resolvedID, bundledTool, err := s.validateLocalMachine(ctx, tx, workspaceID, ownerID, prevID); err == nil && resolvedID != "" {
						normalized.MachineID = resolvedID
						if bundledTool.Tool != "" {
							tool = bundledTool
						}
						targetMachineID = resolvedID
					}
				}
			}
			if normalized.MachineID == "" || targetMachineID == "" {
				resolvedID, bundledTool, err := s.validateLocalMachine(ctx, tx, workspaceID, ownerID, normalized.MachineID)
				if err != nil {
					return RuntimePool{}, machine.Tool{}, err
				}
				normalized.MachineID = resolvedID
				if bundledTool.Tool != "" {
					tool = bundledTool
				}
			}
			tmpCfg := storedConfig{Model: normalized.Model, ThinkingLevel: normalized.ThinkingLevel}
			if err := s.adoptOfficialModel(ctx, workspaceID, &tmpCfg, normalized.FastMode); err != nil {
				return RuntimePool{}, machine.Tool{}, err
			}
			normalized.Model = tmpCfg.Model
			normalized.ThinkingLevel = tmpCfg.ThinkingLevel
			normalized.FastMode = false
		} else {
			if !validToolName(normalized.Tool) {
				return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tool"})
			}
			if _, err := uuid.Parse(normalized.MachineID); err != nil {
				return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "machine_id", "reason": "machine_not_registered",
				})
			}
			machineTools, err := s.machineTools(ctx, tx, workspaceID, normalized.MachineID)
			if err != nil {
				return RuntimePool{}, machine.Tool{}, err
			}
			reported, ok := findTool(machineTools, normalized.Tool)
			if !ok || !reported.Installed {
				return RuntimePool{}, machine.Tool{}, unsupportedConfig("tool", "tool_not_installed", normalized.Tool,
					"该机器未安装所选工具", map[string]any{"tool": normalized.Tool})
			}
			if reported.VersionSupported != nil && !*reported.VersionSupported {
				return RuntimePool{}, machine.Tool{}, unsupportedConfig("tool", "tool_version_unsupported", normalized.Tool,
					firstNonEmpty(reported.Reason, "工具版本低于支持下限"), map[string]any{"tool": normalized.Tool, "version": reported.Version})
			}
			tool = reported
			legacyBundled, err := s.legacyDesktopPiRun(ctx, tx, workspaceID, normalized.MachineID, normalized.Tool)
			if err != nil {
				return RuntimePool{}, machine.Tool{}, err
			}
			if legacyBundled {
				tmpCfg := storedConfig{Model: normalized.Model, ThinkingLevel: normalized.ThinkingLevel}
				if err := s.adoptOfficialModel(ctx, workspaceID, &tmpCfg, normalized.FastMode); err != nil {
					return RuntimePool{}, machine.Tool{}, err
				}
				normalized.Model = tmpCfg.Model
				normalized.ThinkingLevel = tmpCfg.ThinkingLevel
				normalized.FastMode = false
			} else if err := validateModelOptions(tool, normalized.Model, normalized.ThinkingLevel, normalized.FastMode); err != nil {
				return RuntimePool{}, machine.Tool{}, err
			}
		}

		if normalized.Model != "" && !((kind == RuntimeKindOfficial || kind == RuntimeKindLocal) && tool.Tool == "") {
			if err := requireCapability(tool, "model_select", "model"); err != nil {
				return RuntimePool{}, machine.Tool{}, err
			}
		}
		if normalized.Enabled && !primarySelected {
			primaryTool = tool
			primarySelected = true
		}
		normalizedSlots = append(normalizedSlots, normalized)
	}

	if !hasEnabled {
		return RuntimePool{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_pool.slots", "reason": "no_enabled_slots"})
	}

	return RuntimePool{
		SchedulingMode: mode,
		Failover:       failover,
		Slots:          normalizedSlots,
	}, primaryTool, nil
}

// previousLocalMachine finds an existing local-runtime machine ID from the prior config version
// so edits that omit machine_id keep the Agent pinned to its existing desktop device.
func previousLocalMachine(previous *storedConfig, slotID string, singleSlot bool) string {
	if previous == nil {
		return ""
	}
	if !singleSlot {
		if prevSlot, ok := previous.effectivePool().findSlot(slotID); ok && prevSlot.RuntimeKind == RuntimeKindLocal {
			return strings.TrimSpace(prevSlot.MachineID)
		}
	}
	if previous.RuntimeKind == RuntimeKindLocal && previous.MachineID != nil {
		return strings.TrimSpace(*previous.MachineID)
	}
	return ""
}

// validateLocalMachine verifies a desktop machine for a local-runtime slot or resolves the owner's
// active desktop device when machineID is omitted.
func (s *Service) validateLocalMachine(ctx context.Context, tx pgx.Tx, workspaceID, ownerID, machineID string) (string, machine.Tool, error) {
	var kind, owner string
	var revokedAt *time.Time
	var bundledJSON, toolsJSON []byte

	if machineID == "" {
		err := tx.QueryRow(ctx, `
			SELECT id::text, bundled_tools, tools FROM machines
			WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL
			ORDER BY (daemon_state = 'online') DESC, last_seen_at DESC NULLS LAST, created_at DESC
			LIMIT 1`, workspaceID, ownerID).Scan(&machineID, &bundledJSON, &toolsJSON)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", machine.Tool{}, nil
		}
		if err != nil {
			return "", machine.Tool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	} else {
		if _, err := uuid.Parse(machineID); err != nil {
			return "", machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "machine_not_registered",
			})
		}
		err := tx.QueryRow(ctx, `
			SELECT kind, coalesce(owner_user_id::text, ''), revoked_at, bundled_tools, tools
			FROM machines WHERE workspace_id = $1 AND id = $2`,
			workspaceID, machineID).Scan(&kind, &owner, &revokedAt, &bundledJSON, &toolsJSON)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "machine_not_registered",
			})
		}
		if err != nil {
			return "", machine.Tool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if kind != "desktop" || owner != ownerID {
			return "", machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "local_runtime_device_mismatch",
			})
		}
		if revokedAt != nil {
			return "", machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "machine_revoked",
			})
		}
	}

	raw := bundledJSON
	if len(raw) == 0 || string(raw) == "[]" {
		raw = toolsJSON
	}
	if len(raw) > 0 {
		var items []machine.Tool
		if err := json.Unmarshal(raw, &items); err != nil {
			return "", machine.Tool{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
		}
		if item, ok := findTool(items, "pi"); ok && item.Installed && len(item.Capabilities) > 0 {
			return machineID, item, nil
		}
	}
	return machineID, machine.Tool{}, nil
}

func (s *Service) ensureOfficialProvisioned(ctx context.Context, in Write) error {
	needsOfficial := strings.TrimSpace(in.RuntimeKind) == RuntimeKindOfficial
	if in.RuntimePool != nil {
		for _, slot := range in.RuntimePool.Slots {
			if strings.TrimSpace(slot.RuntimeKind) == RuntimeKindOfficial {
				needsOfficial = true
				break
			}
		}
	}
	if !needsOfficial {
		return nil
	}
	if s.official == nil || !s.official.Enabled() {
		return unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时未开启", nil)
	}
	return nil
}

func (s *Service) provisionOfficialForWorkspace(ctx context.Context, workspaceID string, in Write) error {
	if err := s.ensureOfficialProvisioned(ctx, in); err != nil {
		return err
	}
	needsOfficial := strings.TrimSpace(in.RuntimeKind) == RuntimeKindOfficial
	if in.RuntimePool != nil {
		for _, slot := range in.RuntimePool.Slots {
			if strings.TrimSpace(slot.RuntimeKind) == RuntimeKindOfficial {
				needsOfficial = true
				break
			}
		}
	}
	if !needsOfficial {
		return nil
	}
	if _, err := s.official.Ensure(ctx, workspaceID); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"field": "runtime_kind", "reason": "official_runtime_unavailable",
		})
	}
	return nil
}

func (s *Service) loadSlotStates(ctx context.Context, workspaceID string) (map[string]map[string]slotHealth, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT agent_id::text, slot_id, cooldown_until, cooldown_reason, failure_count
		FROM agent_runtime_slot_states
		WHERE workspace_id = $1`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make(map[string]map[string]slotHealth)
	for rows.Next() {
		var agentID, slotID, reason string
		var cooldown *time.Time
		var failures int
		if err := rows.Scan(&agentID, &slotID, &cooldown, &reason, &failures); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if out[agentID] == nil {
			out[agentID] = make(map[string]slotHealth)
		}
		if cooldown != nil {
			utc := cooldown.UTC()
			cooldown = &utc
		}
		out[agentID][slotID] = slotHealth{
			CooldownUntil:  cooldown,
			CooldownReason: reason,
			FailureCount:   failures,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

func (s *Service) loadMachineToolQuotas(ctx context.Context, workspaceID string) (map[string]map[string]v1.ToolQuota, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT machine_id::text, tool, provider, quota_kind, plan, status,
		       windows, balance, source, detail, detected_at
		FROM machine_tool_quotas
		WHERE workspace_id = $1`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make(map[string]map[string]v1.ToolQuota)
	for rows.Next() {
		var machineID string
		var q v1.ToolQuota
		var windowsJSON, balanceJSON []byte
		if err := rows.Scan(&machineID, &q.Tool, &q.Provider, &q.Kind, &q.Plan, &q.Status,
			&windowsJSON, &balanceJSON, &q.Source, &q.Detail, &q.DetectedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		q.DetectedAt = q.DetectedAt.UTC()
		q.Windows = []v1.QuotaWindow{}
		if len(windowsJSON) > 0 {
			_ = json.Unmarshal(windowsJSON, &q.Windows)
		}
		if len(balanceJSON) > 0 {
			var b v1.QuotaBalance
			if json.Unmarshal(balanceJSON, &b) == nil {
				q.Balance = &b
			}
		}
		if out[machineID] == nil {
			out[machineID] = make(map[string]v1.ToolQuota)
		}
		out[machineID][q.Tool] = q
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

func hydratePool(agentID, createdBy string, pool RuntimePool, machines map[string]machineRef,
	quotas map[string]map[string]v1.ToolQuota, slotStates map[string]map[string]slotHealth,
	service modelcfg.View, now time.Time) RuntimePool {

	hydrated := RuntimePool{
		SchedulingMode: pool.SchedulingMode,
		Failover:       pool.Failover,
		Slots:          make([]RuntimeSlot, 0, len(pool.Slots)),
	}
	agentStates := slotStates[agentID]
	for _, slot := range pool.Slots {
		item := slot
		item.LaunchArgs = append([]string{}, slot.LaunchArgs...)
		targetMachineID := slot.MachineID
		switch slot.RuntimeKind {
		case RuntimeKindOfficial:
			if targetMachineID != "" {
				item.Runtime, item.ModelService = officialRuntimeSummary(targetMachineID, slot.Model, machines, service)
			}
		case RuntimeKindLocal:
			localID, found := resolveLocalMachine(machines, createdBy, slot.MachineID)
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

func sameRuntimePool(a, b RuntimePool) bool {
	pa := storedConfig{RuntimePool: a}.effectivePool()
	pb := storedConfig{RuntimePool: b}.effectivePool()
	rawA, _ := json.Marshal(pa)
	rawB, _ := json.Marshal(pb)
	return string(rawA) == string(rawB)
}
