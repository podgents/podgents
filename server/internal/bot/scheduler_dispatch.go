package bot

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

func (s *Service) scanDueFollowups(ctx context.Context) error {
	now := s.now().UTC()
	type candidate struct{ workspaceID, agentID, wakeupID string }
	candidates, err := sqlkit.QueryAllCap(ctx, s.pool, 20, `
		SELECT w.workspace_id::text, w.agent_id::text, w.id::text
		FROM agent_bot_wakeups w
		JOIN agent_bots b ON b.workspace_id = w.workspace_id AND b.agent_id = w.agent_id
		JOIN agents a ON a.workspace_id = w.workspace_id AND a.id = w.agent_id
		LEFT JOIN agent_bot_todos t ON t.workspace_id = w.workspace_id AND t.id = w.todo_id
		WHERE w.source IN ('followup', 'watcher', 'webhook') AND w.status = 'scheduled' AND w.scheduled_at <= $1
		  AND b.enabled AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
		  AND (NOT b.autonomy_paused OR (w.todo_id IS NOT NULL AND (t.id IS NULL OR t.status <> 'open')))
		ORDER BY w.scheduled_at ASC, w.id ASC
		LIMIT 20`,
		func(sc sqlkit.Scanner) (candidate, error) {
			var c candidate
			err := sc.Scan(&c.workspaceID, &c.agentID, &c.wakeupID)
			return c, err
		}, now)
	if err != nil {
		return err
	}
	for _, c := range candidates {
		if err := s.processDueFollowup(ctx, c.workspaceID, c.agentID, c.wakeupID, now); err != nil {
			s.logger.Warn("bot_followup_dispatch_failed",
				"workspace_id", c.workspaceID, "agent_id", c.agentID, "wakeup_id", c.wakeupID, "error", err)
		}
	}
	return nil
}

func (s *Service) processDueFollowup(ctx context.Context, workspaceID, agentID, wakeupID string, now time.Time) error {
	var emitted *Wakeup
	var budgetGate *gateOutcome
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil || !found || !cfg.Enabled || cfg.HomeTopicID == "" {
			return err
		}
		ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
		if err != nil || !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
			return err
		}

		// Lock order: agent_bots -> agent_bot_todos -> agent_bot_wakeups.
		peekTodoID, peekErr := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT coalesce(todo_id::text, '')
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND status = 'scheduled' AND scheduled_at <= $4`,
			workspaceID, agentID, wakeupID, now)
		if sqlkit.IsNotFound(peekErr) {
			return nil
		}
		if peekErr != nil {
			return peekErr
		}

		var lockedTodoStatus string
		var lockedTodoMissing bool
		if peekTodoID != "" {
			lockedTodoStatus, err = sqlkit.QueryScalar[string](ctx, tx, `
				SELECT status FROM agent_bot_todos
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				FOR UPDATE`, workspaceID, agentID, peekTodoID)
			if sqlkit.IsNotFound(err) {
				lockedTodoMissing = true
			} else if err != nil {
				return err
			}
		}

		w, err := sqlkit.QueryOne(ctx, tx, `
			SELECT `+wakeupColumns+`
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND status = 'scheduled' AND scheduled_at <= $4
			FOR UPDATE SKIP LOCKED`, scanWakeup, workspaceID, agentID, wakeupID, now)
		if sqlkit.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}

		if peekTodoID != "" && (lockedTodoMissing || lockedTodoStatus != TodoOpen) {
			reason := "todo_deleted"
			if !lockedTodoMissing {
				reason = "todo_" + lockedTodoStatus
			}
			updated, uErr := sqlkit.QueryOne(ctx, tx, `
				UPDATE agent_bot_wakeups
				SET status = 'skipped_done', reason = $4, finished_at = $5
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING `+wakeupColumns, scanWakeup, workspaceID, agentID, wakeupID, reason, now)
			if uErr != nil {
				return uErr
			}
			emitted = &updated
			return nil
		}
		if cfg.AutonomyPaused {
			return nil
		}

		originUser := w.OriginUserID
		if originUser == "" && w.CreatedByKind == "system" && w.Source == SourceFollowup {
			originUser = cfg.DelegatedBy
		}
		gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, originUser, w.Source == SourceFollowup, now)
		if err != nil {
			return err
		}
		if gate.DeferUntil != nil {
			deferred, err := sqlkit.QueryOne(ctx, tx, `
				UPDATE agent_bot_wakeups
				SET scheduled_at = $4, reason = $5
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING `+wakeupColumns, scanWakeup, workspaceID, agentID, wakeupID, *gate.DeferUntil, gate.Reason)
			if err != nil {
				return err
			}
			emitted = &deferred
			return nil
		}
		if !gate.Allowed {
			updated, err := sqlkit.QueryOne(ctx, tx, `
				UPDATE agent_bot_wakeups
				SET status = $4, reason = $5, finished_at = $6
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING `+wakeupColumns, scanWakeup, workspaceID, agentID, wakeupID, gate.Status, gate.Reason, now)
			if err != nil {
				return err
			}
			emitted = &updated
			if gate.NotifyBudget {
				budgetGate = &gate
			}
			return nil
		}

		effectiveSlot := nonEmpty(w.SlotID, cfg.WakeSlotID)
		trigger := topic.TriggerSchedule
		if w.Source == SourceWebhook {
			trigger = topic.TriggerAutomation
		}
		work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
			originUser, "bot_wakeup:"+w.ID, []string{trigger})
		if err != nil {
			return err
		}
		updated, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE agent_bot_wakeups
			SET status = 'queued', slot_id = $4, work_item_id = $5, reason = ''
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+wakeupColumns, scanWakeup, workspaceID, agentID, wakeupID, effectiveSlot, work.ID)
		if err != nil {
			return err
		}
		emitted = &updated
		return nil
	})
	if err != nil {
		return err
	}
	if emitted != nil {
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), *emitted, RequestMeta{})
	}
	if budgetGate != nil {
		s.notifyBudgetReached(ctx, workspaceID, agentID, *budgetGate)
	}
	return nil
}

func (s *Service) scanDueHeartbeats(ctx context.Context) error {
	now := s.now().UTC()
	type candidate struct{ workspaceID, agentID string }
	candidates, err := sqlkit.QueryAllCap(ctx, s.pool, 20, `
		SELECT b.workspace_id::text, b.agent_id::text
		FROM agent_bots b
		JOIN agents a ON a.workspace_id = b.workspace_id AND a.id = b.agent_id
		WHERE b.enabled AND NOT b.autonomy_paused AND b.heartbeat_enabled
		  AND b.next_heartbeat_at IS NOT NULL AND b.next_heartbeat_at <= $1
		  AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
		ORDER BY b.next_heartbeat_at ASC
		LIMIT 20`,
		func(sc sqlkit.Scanner) (candidate, error) {
			var c candidate
			err := sc.Scan(&c.workspaceID, &c.agentID)
			return c, err
		}, now)
	if err != nil {
		return err
	}
	for _, c := range candidates {
		if err := s.processDueHeartbeat(ctx, c.workspaceID, c.agentID, now); err != nil {
			s.logger.Warn("bot_heartbeat_dispatch_failed",
				"workspace_id", c.workspaceID, "agent_id", c.agentID, "error", err)
		}
	}
	return nil
}

func (s *Service) processDueHeartbeat(ctx context.Context, workspaceID, agentID string, now time.Time) error {
	var emitted *Wakeup
	var budgetGate *gateOutcome
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil || !found || !cfg.Enabled || cfg.AutonomyPaused || !cfg.HeartbeatEnabled ||
			cfg.HomeTopicID == "" || cfg.NextHeartbeatAt == nil || cfg.NextHeartbeatAt.After(now) {
			return err
		}
		ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
		if err != nil || !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
			return err
		}

		interval := cfg.HeartbeatIntervalMinutes
		if interval < MinHeartbeatIntervalMinutes {
			interval = DefaultHeartbeatIntervalMinutes
		}
		nextHeartbeat := now.Add(time.Duration(interval) * time.Minute).UTC()

		activeHeartbeat, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS (
				SELECT 1 FROM agent_bot_wakeups
				WHERE workspace_id = $1 AND agent_id = $2
				  AND source = 'heartbeat' AND status IN ('queued', 'running')
			)`, workspaceID, agentID)
		if err != nil {
			return err
		}
		if activeHeartbeat {
			_, err = tx.Exec(ctx, `
				UPDATE agent_bots SET next_heartbeat_at = $3
				WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID, nextHeartbeat)
			return err
		}

		gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, cfg.DelegatedBy, false, now)
		if err != nil {
			return err
		}
		if gate.DeferUntil != nil {
			_, err = tx.Exec(ctx, `
				UPDATE agent_bots SET next_heartbeat_at = $3
				WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID, *gate.DeferUntil)
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bots SET next_heartbeat_at = $3
			WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID, nextHeartbeat); err != nil {
			return err
		}

		prompt := nonEmpty(cfg.HeartbeatPrompt, DefaultHeartbeatPrompt)
		if !gate.Allowed {
			w, err := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID:   workspaceID,
				AgentID:       agentID,
				Source:        SourceHeartbeat,
				CreatedByKind: "system",
				CreatedByID:   "bot-scheduler",
				OriginUserID:  cfg.DelegatedBy,
				Prompt:        prompt,
				SlotID:        cfg.WakeSlotID,
				ScheduledAt:   now,
				Status:        gate.Status,
				Reason:        gate.Reason,
				CreatedAt:     now,
				FinishedAt:    &now,
			})
			if err != nil {
				return err
			}
			emitted = &w
			if gate.NotifyBudget {
				budgetGate = &gate
			}
			return nil
		}

		wakeupID := uuid.NewString()
		work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
			cfg.DelegatedBy, "bot_wakeup:"+wakeupID, []string{topic.TriggerSchedule})
		if err != nil {
			return err
		}
		w, err := insertWakeupTx(ctx, tx, wakeupInsert{
			ID:            wakeupID,
			WorkspaceID:   workspaceID,
			AgentID:       agentID,
			Source:        SourceHeartbeat,
			CreatedByKind: "system",
			CreatedByID:   "bot-scheduler",
			OriginUserID:  cfg.DelegatedBy,
			Prompt:        prompt,
			SlotID:        cfg.WakeSlotID,
			ScheduledAt:   now,
			Status:        WakeupQueued,
			WorkItemID:    work.ID,
			CreatedAt:     now,
		})
		if err != nil {
			return err
		}
		emitted = &w
		return nil
	})
	if err != nil {
		return err
	}
	if emitted != nil {
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), *emitted, RequestMeta{})
	}
	if budgetGate != nil {
		s.notifyBudgetReached(ctx, workspaceID, agentID, *budgetGate)
	}
	return nil
}
