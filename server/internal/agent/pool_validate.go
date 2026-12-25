package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
		"traecli", "grok", "antigravity", "qwenpaw", "mcode", "dsh", "dim", "zeroclaw", "cline", "kilo", "goose", "command-code", "mistral-vibe", "crush":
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
	singleSlot := in.RuntimePool == nil

	for i, slot := range rawPool.Slots {
		normalized, tool, err := s.validatePoolSlot(ctx, tx, workspaceID, ownerID, visibility, i, slot, singleSlot, seenIDs, previous)
		if err != nil {
			return RuntimePool{}, machine.Tool{}, err
		}
		if normalized.Enabled {
			hasEnabled = true
			if !primarySelected {
				primaryTool = tool
				primarySelected = true
			}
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

func (s *Service) validatePoolSlot(ctx context.Context, tx pgx.Tx, workspaceID, ownerID, visibility string,
	index int, slot RuntimeSlot, singleSlot bool, seenIDs map[string]bool, previous *storedConfig) (RuntimeSlot, machine.Tool, error) {

	slotID := strings.TrimSpace(slot.ID)
	if slotID == "" {
		slotID = fmt.Sprintf("slot-%d", index+1)
	}
	if len(slotID) > 64 || seenIDs[slotID] {
		return RuntimeSlot{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_pool.slots.id"})
	}
	seenIDs[slotID] = true

	if singleSlot {
		slot.Enabled = true
	}
	priority := slot.Priority
	if priority <= 0 {
		priority = index + 1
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
		return RuntimeSlot{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_kind"})
	}
	if kind == RuntimeKindLocal && visibility != "private" {
		return RuntimeSlot{}, machine.Tool{}, unsupportedConfig("visibility", "local_runtime_private", "visibility",
			"本地运行时只对本人生效", nil)
	}

	model := strings.TrimSpace(slot.Model)
	if model != "" && !modelPattern.MatchString(model) {
		return RuntimeSlot{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "model"})
	}
	launchArgs, err := normalizeLaunchArgs(slot.LaunchArgs)
	if err != nil {
		return RuntimeSlot{}, machine.Tool{}, err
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
	switch kind {
	case RuntimeKindOfficial:
		if normalized.Tool != "" && normalized.Tool != "pi" {
			return RuntimeSlot{}, machine.Tool{}, unsupportedConfig("tool", "official_runtime_tool", "tool",
				"官方运行时只提供 Pi", map[string]any{"tool": normalized.Tool})
		}
		normalized.Tool = "pi"
		machineID, err := s.officialMachine(ctx, tx, workspaceID)
		if err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		}
		normalized.MachineID = machineID
		if reported, ok, err := reportedTool(ctx, tx, workspaceID, machineID, "pi"); err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		} else if ok {
			tool = reported
		}
		if err := s.applyOfficialModelToSlot(ctx, workspaceID, &normalized); err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		}

	case RuntimeKindLocal:
		if normalized.Tool != "" && normalized.Tool != "pi" {
			return RuntimeSlot{}, machine.Tool{}, unsupportedConfig("tool", "local_runtime_tool", "tool",
				"本地运行时只提供自带 Pi", map[string]any{"tool": normalized.Tool})
		}
		normalized.Tool = "pi"
		targetMachineID := normalized.MachineID
		if targetMachineID == "" && previous != nil {
			if prevID := previousLocalMachine(previous, slotID, singleSlot); prevID != "" {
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
				return RuntimeSlot{}, machine.Tool{}, err
			}
			normalized.MachineID = resolvedID
			if bundledTool.Tool != "" {
				tool = bundledTool
			}
		}
		if err := s.applyOfficialModelToSlot(ctx, workspaceID, &normalized); err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		}

	default:
		if !validToolName(normalized.Tool) {
			return RuntimeSlot{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tool"})
		}
		if _, err := uuid.Parse(normalized.MachineID); err != nil {
			return RuntimeSlot{}, machine.Tool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "machine_not_registered",
			})
		}
		machineTools, err := s.machineTools(ctx, tx, workspaceID, normalized.MachineID)
		if err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		}
		reported, ok := findTool(machineTools, normalized.Tool)
		if !ok || !reported.Installed {
			return RuntimeSlot{}, machine.Tool{}, unsupportedConfig("tool", "tool_not_installed", normalized.Tool,
				"该机器未安装所选工具", map[string]any{"tool": normalized.Tool})
		}
		if reported.VersionSupported != nil && !*reported.VersionSupported {
			return RuntimeSlot{}, machine.Tool{}, unsupportedConfig("tool", "tool_version_unsupported", normalized.Tool,
				firstNonEmpty(reported.Reason, "工具版本低于支持下限"), map[string]any{"tool": normalized.Tool, "version": reported.Version})
		}
		tool = reported
		legacyBundled, err := s.legacyDesktopPiRun(ctx, tx, workspaceID, normalized.MachineID, normalized.Tool)
		if err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		}
		if legacyBundled {
			if err := s.applyOfficialModelToSlot(ctx, workspaceID, &normalized); err != nil {
				return RuntimeSlot{}, machine.Tool{}, err
			}
		} else if err := validateModelOptions(tool, normalized.Model, normalized.ThinkingLevel, normalized.FastMode); err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		}
	}

	if normalized.Model != "" && !((kind == RuntimeKindOfficial || kind == RuntimeKindLocal) && tool.Tool == "") {
		if err := requireCapability(tool, "model_select", "model"); err != nil {
			return RuntimeSlot{}, machine.Tool{}, err
		}
	}
	return normalized, tool, nil
}

func (s *Service) applyOfficialModelToSlot(ctx context.Context, workspaceID string, slot *RuntimeSlot) error {
	tmpCfg := storedConfig{Model: slot.Model, ThinkingLevel: slot.ThinkingLevel}
	if err := s.adoptOfficialModel(ctx, workspaceID, &tmpCfg, slot.FastMode); err != nil {
		return err
	}
	slot.Model = tmpCfg.Model
	slot.ThinkingLevel = tmpCfg.ThinkingLevel
	slot.FastMode = false
	return nil
}

// previousLocalMachine finds an existing local-runtime machine ID from the prior config version
// so edits omitting machine_id stay pinned to the existing desktop device.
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
func (s *Service) validateLocalMachine(ctx context.Context, q sqlkit.Querier, workspaceID, ownerID, machineID string) (string, machine.Tool, error) {
	var kind, owner string
	var revokedAt *time.Time
	var bundledJSON, toolsJSON []byte

	if machineID == "" {
		err := q.QueryRow(ctx, `
			SELECT id::text, bundled_tools, tools FROM machines
			WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL
			ORDER BY (daemon_state = 'online') DESC, last_seen_at DESC NULLS LAST, created_at DESC
			LIMIT 1`, workspaceID, ownerID).Scan(&machineID, &bundledJSON, &toolsJSON)
		if sqlkit.IsNotFound(err) {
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
		err := q.QueryRow(ctx, `
			SELECT kind, coalesce(owner_user_id::text, ''), revoked_at, bundled_tools, tools
			FROM machines WHERE workspace_id = $1 AND id = $2`,
			workspaceID, machineID).Scan(&kind, &owner, &revokedAt, &bundledJSON, &toolsJSON)
		if sqlkit.IsNotFound(err) {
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

func needsOfficialRuntime(in Write) bool {
	if strings.TrimSpace(in.RuntimeKind) == RuntimeKindOfficial {
		return true
	}
	if in.RuntimePool != nil {
		for _, slot := range in.RuntimePool.Slots {
			if strings.TrimSpace(slot.RuntimeKind) == RuntimeKindOfficial {
				return true
			}
		}
	}
	return false
}

func (s *Service) provisionOfficialForWorkspace(ctx context.Context, workspaceID string, in Write) error {
	if !needsOfficialRuntime(in) {
		return nil
	}
	if s.official == nil || !s.official.Enabled() {
		return unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时未开启", nil)
	}
	if _, err := s.official.Ensure(ctx, workspaceID); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"field": "runtime_kind", "reason": "official_runtime_unavailable",
		})
	}
	return nil
}
