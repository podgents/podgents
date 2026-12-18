package bot

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// Wake triggers an immediate manual wakeup in the bot's persistent home topic under the caller's grants.
func (s *Service) Wake(ctx context.Context, workspaceID, agentID string, actor Actor, in WakeInput, meta RequestMeta) (Wakeup, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Wakeup{}, err
	}
	if item.ArchivedAt != nil {
		return Wakeup{}, conflict("agent_archived")
	}
	if !item.Enabled {
		return Wakeup{}, conflict("agent_disabled")
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		prompt = DefaultManualWakePrompt
	}
	if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
		return Wakeup{}, invalid("prompt", "too_long")
	}
	slotID := strings.TrimSpace(in.SlotID)
	if err := validateSlotExists(item, slotID); err != nil {
		return Wakeup{}, err
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Wakeup{}, forbidden("origin_user_required")
	}

	now := s.now().UTC()
	type wakeOutcome struct {
		wakeup      Wakeup
		budgetBlock *gateOutcome
	}
	res, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (wakeOutcome, error) {
		cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return wakeOutcome{}, err
		}
		if !found || !cfg.Enabled || cfg.HomeTopicID == "" {
			return wakeOutcome{}, conflict("bot_disabled")
		}
		queuedManual, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS (
				SELECT 1 FROM agent_bot_wakeups
				WHERE workspace_id = $1 AND agent_id = $2
				  AND source = 'manual_wake' AND status = 'queued'
			)`, workspaceID, agentID)
		if err != nil {
			return wakeOutcome{}, unavailable()
		}
		if queuedManual {
			return wakeOutcome{}, conflict("wakeup_already_queued")
		}

		if actor.Kind == "agent" {
			if cfg.AutonomyPaused {
				return wakeOutcome{}, conflict("autonomy_paused")
			}
			ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
			if err != nil {
				return wakeOutcome{}, err
			}
			if !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
				return wakeOutcome{}, conflict("agent_disabled")
			}
			gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, actor.UserID, false, now)
			if err != nil {
				return wakeOutcome{}, err
			}
			if gate.DeferUntil != nil {
				return wakeOutcome{}, conflict("cooldown_active", map[string]any{
					"retry_after": gate.DeferUntil.Format(time.RFC3339),
				})
			}
			if !gate.Allowed {
				if gate.Status == WakeupSkippedBudget {
					skipped, insErr := insertWakeupTx(ctx, tx, wakeupInsert{
						WorkspaceID:   workspaceID,
						AgentID:       agentID,
						Source:        SourceManualWake,
						SourceID:      actor.ID,
						CreatedByKind: actor.Kind,
						CreatedByID:   actor.ID,
						OriginUserID:  actor.UserID,
						Prompt:        prompt,
						SlotID:        slotID,
						ScheduledAt:   now,
						Status:        gate.Status,
						Reason:        gate.Reason,
						CreatedAt:     now,
						FinishedAt:    &now,
					})
					if insErr != nil {
						return wakeOutcome{}, internalErr()
					}
					return wakeOutcome{wakeup: skipped, budgetBlock: &gate}, nil
				}
				return wakeOutcome{}, conflict(gate.Reason)
			}
		}

		wakeupID := uuid.NewString()
		work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
			actor.UserID, "bot_wakeup:"+wakeupID, []string{topic.TriggerDirect})
		if err != nil {
			return wakeOutcome{}, err
		}
		childProvenance := ""
		if actor.IsExternalProvenance() {
			childProvenance = actor.Provenance
		}
		wakeup, err := insertWakeupTx(ctx, tx, wakeupInsert{
			ID:            wakeupID,
			WorkspaceID:   workspaceID,
			AgentID:       agentID,
			Source:        SourceManualWake,
			SourceID:      actor.ID,
			Provenance:    childProvenance,
			CreatedByKind: actor.Kind,
			CreatedByID:   actor.ID,
			OriginUserID:  actor.UserID,
			Prompt:        prompt,
			SlotID:        slotID,
			ScheduledAt:   now,
			Status:        WakeupQueued,
			WorkItemID:    work.ID,
			CreatedAt:     now,
		})
		if err != nil {
			return wakeOutcome{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.woken", map[string]any{
			"wakeup_id": wakeup.ID,
			"slot_id":   slotID,
		}, meta); err != nil {
			return wakeOutcome{}, err
		}
		return wakeOutcome{wakeup: wakeup}, nil
	})
	if err != nil {
		return Wakeup{}, err
	}

	s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), res.wakeup, meta)
	if res.budgetBlock != nil {
		if res.budgetBlock.NotifyBudget {
			s.notifyBudgetReached(ctx, workspaceID, agentID, *res.budgetBlock)
		}
		return Wakeup{}, conflict(res.budgetBlock.Reason)
	}
	return res.wakeup, nil
}

func applyConfigPatch(cfg *botRow, item agent.Agent, in UpdateInput) error {
	if in.AutonomyPaused != nil {
		cfg.AutonomyPaused = *in.AutonomyPaused
	}
	if in.DelegatedBy != nil {
		if trimmed := strings.TrimSpace(*in.DelegatedBy); trimmed != "" {
			cfg.DelegatedBy = trimmed
		}
	}
	if in.WakeSlotID != nil {
		slotID := strings.TrimSpace(*in.WakeSlotID)
		if err := validateSlotExists(item, slotID); err != nil {
			return err
		}
		cfg.WakeSlotID = slotID
	}
	if in.QuietHours != nil {
		qh, err := NormalizeQuietHours(*in.QuietHours)
		if err != nil {
			return err
		}
		cfg.QuietHours = qh
	}
	if in.DailyWakeLimit != nil {
		if *in.DailyWakeLimit < 0 || *in.DailyWakeLimit > MaxDailyWakeLimit {
			return invalid("daily_wake_limit", "out_of_range")
		}
		cfg.DailyWakeLimit = *in.DailyWakeLimit
	}
	if in.DailyTokenBudget != nil {
		if *in.DailyTokenBudget < 0 {
			return invalid("daily_token_budget", "out_of_range")
		}
		cfg.DailyTokenBudget = *in.DailyTokenBudget
	}
	if in.MinWakeIntervalSeconds != nil {
		if *in.MinWakeIntervalSeconds < 0 || *in.MinWakeIntervalSeconds > MaxMinWakeIntervalSeconds {
			return invalid("min_wake_interval_seconds", "out_of_range")
		}
		cfg.MinWakeIntervalSeconds = *in.MinWakeIntervalSeconds
	}
	if in.HeartbeatEnabled != nil {
		cfg.HeartbeatEnabled = *in.HeartbeatEnabled
	}
	if in.DesktopPreference != nil {
		pref := strings.TrimSpace(*in.DesktopPreference)
		if !v1.IsValidDesktopPreference(pref) {
			return invalid("desktop_preference", "invalid_value")
		}
		cfg.DesktopPreference = pref
	}
	if in.DesktopSource != nil {
		src := strings.TrimSpace(*in.DesktopSource)
		if !v1.IsValidDesktopSource(src) {
			return invalid("desktop_source", "invalid_value")
		}
		cfg.DesktopSource = src
	}
	effectiveSource := normalizeDesktopSource(cfg.DesktopSource)
	if in.DesktopMachineID != nil {
		mid := strings.TrimSpace(*in.DesktopMachineID)
		if mid != "" {
			if effectiveSource == v1.DesktopSourceLocal {
				return invalid("desktop_machine_id", "desktop_source_local_only")
			}
			if _, err := uuid.Parse(mid); err != nil {
				return invalid("desktop_machine_id", "invalid_uuid")
			}
		}
		cfg.DesktopMachineID = mid
	} else if effectiveSource == v1.DesktopSourceLocal {
		cfg.DesktopMachineID = ""
	}
	if in.HeartbeatIntervalMinutes != nil {
		if *in.HeartbeatIntervalMinutes < MinHeartbeatIntervalMinutes || *in.HeartbeatIntervalMinutes > MaxHeartbeatIntervalMinutes {
			return invalid("heartbeat_interval_minutes", "out_of_range")
		}
		cfg.HeartbeatIntervalMinutes = *in.HeartbeatIntervalMinutes
	}
	if in.HeartbeatPrompt != nil {
		trimmed := strings.TrimSpace(*in.HeartbeatPrompt)
		if utf8.RuneCountInString(trimmed) > MaxHeartbeatPromptRunes {
			return invalid("heartbeat_prompt", "too_long")
		}
		cfg.HeartbeatPrompt = trimmed
	}
	return nil
}

func computeNextHeartbeat(cfg botRow, now time.Time, reset bool) *time.Time {
	if !cfg.Enabled || cfg.AutonomyPaused || !cfg.HeartbeatEnabled {
		return nil
	}
	interval := cfg.HeartbeatIntervalMinutes
	if interval < MinHeartbeatIntervalMinutes {
		interval = DefaultHeartbeatIntervalMinutes
	}
	if !reset && cfg.NextHeartbeatAt != nil && cfg.NextHeartbeatAt.After(now) {
		return utcPtr(cfg.NextHeartbeatAt)
	}
	next := now.Add(time.Duration(interval) * time.Minute).UTC()
	return &next
}
