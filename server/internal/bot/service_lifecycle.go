package bot

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Enable turns Bot mode on for an agent, provisioning its persistent bot_home topic and memory row atomically.
func (s *Service) Enable(ctx context.Context, workspaceID, agentID string, actor Actor, in UpdateInput, meta RequestMeta) (View, error) {
	if err := requireNonExternal(actor); err != nil {
		return View{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return View{}, err
	}
	if item.ArchivedAt != nil {
		return View{}, conflict("agent_archived")
	}
	if !item.Enabled {
		return View{}, conflict("agent_disabled")
	}
	if item.Visibility != "private" {
		return View{}, conflict("bot_private_only")
	}
	if in.DelegatedBy != nil {
		if actor.Kind == "agent" {
			return View{}, forbidden("agent_cannot_change_delegator")
		}
		target := strings.TrimSpace(*in.DelegatedBy)
		if target != "" && target != actor.UserID {
			return View{}, forbidden("delegated_by_must_be_self")
		}
	}

	now := s.now().UTC()
	err = s.withAPITx(ctx, func(tx pgx.Tx) error {
		var agentName, visibility, createdBy string
		var agentEnabled bool
		var archivedAt *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT name, visibility, created_by::text, enabled, archived_at
			FROM agents
			WHERE workspace_id = $1 AND id = $2 AND kind = 'standard' AND deleted_at IS NULL
			FOR UPDATE`, workspaceID, agentID).Scan(&agentName, &visibility, &createdBy, &agentEnabled, &archivedAt); err != nil {
			if sqlkit.IsNotFound(err) {
				return notFound("agent")
			}
			return unavailable()
		}
		if archivedAt != nil {
			return conflict("agent_archived")
		}
		if !agentEnabled {
			return conflict("agent_disabled")
		}
		if visibility != "private" {
			return conflict("bot_private_only")
		}

		existing, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return err
		}
		if found {
			if err := checkVersionMatch(in.IfMatch, existing.Version); err != nil {
				return err
			}
		}

		cfg := botRow{
			AgentID:                  agentID,
			WorkspaceID:              workspaceID,
			DelegatedBy:              actor.UserID,
			QuietHours:               DefaultQuietHours(),
			DailyWakeLimit:           DefaultDailyWakeLimit,
			DailyTokenBudget:         DefaultDailyTokenBudget,
			MinWakeIntervalSeconds:   DefaultMinWakeIntervalSeconds,
			HeartbeatIntervalMinutes: DefaultHeartbeatIntervalMinutes,
		}
		if found {
			cfg = existing
		}
		if visibility == "private" && cfg.DelegatedBy != createdBy {
			if actor.UserID != createdBy {
				return forbidden("private_agent_creator_only")
			}
			cfg.DelegatedBy = createdBy
		}
		if err := applyConfigPatch(&cfg, item, in); err != nil {
			return err
		}
		if err := s.verifyDelegator(ctx, tx, workspaceID, item, cfg.DelegatedBy); err != nil {
			return err
		}
		if cfg.DesktopMachineID != "" && (in.DesktopMachineID != nil || !found || existing.DesktopMachineID != cfg.DesktopMachineID) {
			if err := s.verifyDesktopMachine(ctx, tx, workspaceID, cfg.DesktopMachineID); err != nil {
				return err
			}
		}
		cfg.Enabled = true

		homeTopicID := cfg.HomeTopicID
		if homeTopicID != "" {
			alive, err := sqlkit.QueryScalar[bool](ctx, tx, `
				SELECT EXISTS (SELECT 1 FROM topics WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
				workspaceID, homeTopicID)
			if err != nil {
				return unavailable()
			}
			if !alive {
				homeTopicID = ""
			}
		}
		if homeTopicID == "" {
			homeTopicID, err = s.topics.CreateBotHomeTx(ctx, tx, workspaceID, agentID, agentName, visibility, createdBy, cfg.DelegatedBy)
			if err != nil {
				return err
			}
		}
		cfg.HomeTopicID = homeTopicID
		cfg.NextHeartbeatAt = computeNextHeartbeat(cfg, now, !found || !existing.Enabled || !existing.HeartbeatEnabled ||
			existing.HeartbeatIntervalMinutes != cfg.HeartbeatIntervalMinutes || (existing.AutonomyPaused && !cfg.AutonomyPaused))

		qhJSON, _ := json.Marshal(cfg.QuietHours)
		if !found {
			err = tx.QueryRow(ctx, `
				INSERT INTO agent_bots (
					agent_id, workspace_id, enabled, autonomy_paused, delegated_by, home_topic_id,
					wake_slot_id, quiet_hours, daily_wake_limit, daily_token_budget,
					min_wake_interval_seconds, heartbeat_enabled, heartbeat_interval_minutes,
					heartbeat_prompt, desktop_preference, desktop_source, desktop_machine_id, next_heartbeat_at, version, created_at, updated_at
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,1,$19,$19)
				RETURNING version`,
				agentID, workspaceID, cfg.Enabled, cfg.AutonomyPaused, cfg.DelegatedBy, cfg.HomeTopicID,
				cfg.WakeSlotID, qhJSON, cfg.DailyWakeLimit, cfg.DailyTokenBudget,
				cfg.MinWakeIntervalSeconds, cfg.HeartbeatEnabled, cfg.HeartbeatIntervalMinutes,
				cfg.HeartbeatPrompt, normalizeDesktopPreference(cfg.DesktopPreference), normalizeDesktopSource(cfg.DesktopSource),
				nullableUUID(cfg.DesktopMachineID), cfg.NextHeartbeatAt, now).Scan(&cfg.Version)
		} else {
			err = tx.QueryRow(ctx, `
				UPDATE agent_bots
				SET enabled = $3, autonomy_paused = $4, delegated_by = $5, home_topic_id = $6,
				    wake_slot_id = $7, quiet_hours = $8, daily_wake_limit = $9, daily_token_budget = $10,
				    min_wake_interval_seconds = $11, heartbeat_enabled = $12, heartbeat_interval_minutes = $13,
				    heartbeat_prompt = $14, desktop_preference = $15, desktop_source = $16, desktop_machine_id = $17,
				    next_heartbeat_at = $18, version = version + 1, updated_at = $19
				WHERE workspace_id = $1 AND agent_id = $2
				RETURNING version`,
				workspaceID, agentID, cfg.Enabled, cfg.AutonomyPaused, cfg.DelegatedBy, cfg.HomeTopicID,
				cfg.WakeSlotID, qhJSON, cfg.DailyWakeLimit, cfg.DailyTokenBudget,
				cfg.MinWakeIntervalSeconds, cfg.HeartbeatEnabled, cfg.HeartbeatIntervalMinutes,
				cfg.HeartbeatPrompt, normalizeDesktopPreference(cfg.DesktopPreference), normalizeDesktopSource(cfg.DesktopSource),
				nullableUUID(cfg.DesktopMachineID), cfg.NextHeartbeatAt, now).Scan(&cfg.Version)
		}
		if err != nil {
			return internalErr()
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO agent_bot_memories (
				workspace_id, agent_id, content, max_bytes, version, updated_by_kind, updated_by_id, updated_at
			) VALUES ($1, $2, '', $3, 1, $4, $5, $6)
			ON CONFLICT (workspace_id, agent_id) DO NOTHING`,
			workspaceID, agentID, DefaultMemoryMaxBytes, actor.Kind, actor.ID, now); err != nil {
			return internalErr()
		}
		return writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.enabled", map[string]any{
			"home_topic_id": cfg.HomeTopicID,
			"delegated_by":  cfg.DelegatedBy,
			"version":       cfg.Version,
		}, meta)
	})
	if err != nil {
		return View{}, err
	}

	view, err := s.buildView(ctx, workspaceID, item)
	if err != nil {
		return View{}, err
	}
	s.emitBotUpdated(ctx, workspaceID, actor, view, meta)
	return view, nil
}

// Disable turns Bot mode off while retaining home_topic_id, memory, todos, and wakeup history.
func (s *Service) Disable(ctx context.Context, workspaceID, agentID string, actor Actor, ifMatch *int, meta RequestMeta) (View, error) {
	if err := requireNonExternal(actor); err != nil {
		return View{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return View{}, err
	}
	now := s.now().UTC()
	var updated bool
	err = s.withAPITx(ctx, func(tx pgx.Tx) error {
		existing, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil || !found {
			return err
		}
		if err := checkVersionMatch(ifMatch, existing.Version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bots
			SET enabled = false, next_heartbeat_at = NULL, version = version + 1, updated_at = $3
			WHERE workspace_id = $1 AND agent_id = $2`,
			workspaceID, agentID, now); err != nil {
			return internalErr()
		}
		updated = true
		return writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.disabled", nil, meta)
	})
	if err != nil {
		return View{}, err
	}

	view, err := s.buildView(ctx, workspaceID, item)
	if err != nil {
		return View{}, err
	}
	if updated {
		s.emitBotUpdated(ctx, workspaceID, actor, view, meta)
	}
	return view, nil
}

// UpdateConfig patches Bot settings, delegating to Enable when enabled is set to true.
func (s *Service) UpdateConfig(ctx context.Context, workspaceID, agentID string, actor Actor, in UpdateInput, meta RequestMeta) (View, error) {
	if err := requireNonExternal(actor); err != nil {
		return View{}, err
	}
	if in.Enabled != nil && *in.Enabled {
		return s.Enable(ctx, workspaceID, agentID, actor, in, meta)
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return View{}, err
	}
	if in.DelegatedBy != nil && actor.Kind == "agent" {
		return View{}, forbidden("agent_cannot_change_delegator")
	}

	now := s.now().UTC()
	err = s.withAPITx(ctx, func(tx pgx.Tx) error {
		agentVisibility, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT visibility FROM agents
			WHERE workspace_id = $1 AND id = $2 AND kind = 'standard' AND deleted_at IS NULL
			FOR SHARE`, workspaceID, agentID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return notFound("agent")
			}
			return unavailable()
		}

		existing, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return err
		}
		if !found {
			return notFound("bot")
		}
		if err := checkVersionMatch(in.IfMatch, existing.Version); err != nil {
			return err
		}
		if in.DelegatedBy != nil {
			target := strings.TrimSpace(*in.DelegatedBy)
			if target != "" && target != existing.DelegatedBy && target != actor.UserID {
				return forbidden("delegated_by_must_be_self")
			}
		}

		cfg := existing
		if agentVisibility == "private" && cfg.DelegatedBy != item.CreatedBy && in.DelegatedBy == nil && actor.UserID == item.CreatedBy {
			cfg.DelegatedBy = item.CreatedBy
		}
		if err := applyConfigPatch(&cfg, item, in); err != nil {
			return err
		}
		if in.Enabled != nil {
			cfg.Enabled = *in.Enabled
		}
		if cfg.Enabled && agentVisibility != "private" {
			return conflict("bot_private_only")
		}
		if err := s.verifyDelegator(ctx, tx, workspaceID, item, cfg.DelegatedBy); err != nil {
			return err
		}
		if cfg.DesktopMachineID != "" && (in.DesktopMachineID != nil || existing.DesktopMachineID != cfg.DesktopMachineID) {
			if err := s.verifyDesktopMachine(ctx, tx, workspaceID, cfg.DesktopMachineID); err != nil {
				return err
			}
		}
		resetHeartbeat := !existing.HeartbeatEnabled ||
			existing.HeartbeatIntervalMinutes != cfg.HeartbeatIntervalMinutes ||
			(existing.AutonomyPaused && !cfg.AutonomyPaused) ||
			(!existing.Enabled && cfg.Enabled)
		cfg.NextHeartbeatAt = computeNextHeartbeat(cfg, now, resetHeartbeat)

		qhJSON, _ := json.Marshal(cfg.QuietHours)
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bots
			SET enabled = $3, autonomy_paused = $4, delegated_by = $5, wake_slot_id = $6,
			    quiet_hours = $7, daily_wake_limit = $8, daily_token_budget = $9,
			    min_wake_interval_seconds = $10, heartbeat_enabled = $11,
			    heartbeat_interval_minutes = $12, heartbeat_prompt = $13,
			    desktop_preference = $14, desktop_source = $15, desktop_machine_id = $16,
			    next_heartbeat_at = $17, version = version + 1, updated_at = $18
			WHERE workspace_id = $1 AND agent_id = $2`,
			workspaceID, agentID, cfg.Enabled, cfg.AutonomyPaused, cfg.DelegatedBy, cfg.WakeSlotID,
			qhJSON, cfg.DailyWakeLimit, cfg.DailyTokenBudget,
			cfg.MinWakeIntervalSeconds, cfg.HeartbeatEnabled, cfg.HeartbeatIntervalMinutes,
			cfg.HeartbeatPrompt, normalizeDesktopPreference(cfg.DesktopPreference), normalizeDesktopSource(cfg.DesktopSource),
			nullableUUID(cfg.DesktopMachineID), cfg.NextHeartbeatAt, now); err != nil {
			return internalErr()
		}
		return writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.updated", nil, meta)
	})
	if err != nil {
		return View{}, err
	}

	view, err := s.buildView(ctx, workspaceID, item)
	if err != nil {
		return View{}, err
	}
	s.emitBotUpdated(ctx, workspaceID, actor, view, meta)
	return view, nil
}

// Pause pauses autonomous wakeups without disabling Bot mode or blocking direct human messages.
func (s *Service) Pause(ctx context.Context, workspaceID, agentID string, actor Actor, ifMatch *int, meta RequestMeta) (View, error) {
	paused := true
	return s.UpdateConfig(ctx, workspaceID, agentID, actor, UpdateInput{AutonomyPaused: &paused, IfMatch: ifMatch}, meta)
}

// Resume resumes autonomous wakeups for an enabled Bot.
func (s *Service) Resume(ctx context.Context, workspaceID, agentID string, actor Actor, ifMatch *int, meta RequestMeta) (View, error) {
	paused := false
	return s.UpdateConfig(ctx, workspaceID, agentID, actor, UpdateInput{AutonomyPaused: &paused, IfMatch: ifMatch}, meta)
}
