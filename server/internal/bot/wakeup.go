package bot

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// autonomousWakeupSQL selects wakeup rows counted against daily limits and cooldowns:
// all scheduled/event-driven sources plus agent-initiated manual wakes.
const autonomousWakeupSQL = `(source IN ('followup', 'routine', 'heartbeat', 'alert', 'watcher', 'webhook') OR (source = 'manual_wake' AND created_by_kind = 'agent'))`

const wakeupColumns = `
	id::text, workspace_id::text, agent_id::text, source, source_id, provenance,
	created_by_kind, created_by_id, coalesce(origin_user_id::text, ''),
	coalesce(todo_id::text, ''), prompt, slot_id, scheduled_at, status,
	coalesce(run_id::text, ''), coalesce(work_item_id::text, ''), reason,
	created_at, finished_at`

func scanWakeup(row sqlkit.Scanner) (Wakeup, error) {
	var item Wakeup
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.AgentID, &item.Source, &item.SourceID, &item.Provenance,
		&item.CreatedByKind, &item.CreatedByID, &item.OriginUserID,
		&item.TodoID, &item.Prompt, &item.SlotID, &item.ScheduledAt, &item.Status,
		&item.RunID, &item.WorkItemID, &item.Reason, &item.CreatedAt, &item.FinishedAt,
	)
	if err != nil {
		return Wakeup{}, err
	}
	item.ScheduledAt = item.ScheduledAt.UTC()
	item.CreatedAt = item.CreatedAt.UTC()
	item.FinishedAt = utcPtr(item.FinishedAt)
	return item, nil
}

type wakeupInsert struct {
	ID                     string
	WorkspaceID            string
	AgentID                string
	Source                 string
	SourceID               string
	Provenance             string
	CreatedByKind          string
	CreatedByID            string
	OriginUserID           string
	TodoID                 string
	Prompt                 string
	SlotID                 string
	ScheduledAt            time.Time
	Status                 string
	WorkItemID             string
	Reason                 string
	CreatedAt              time.Time
	FinishedAt             *time.Time
	IgnoreWorkItemConflict bool
}

func insertWakeupTx(ctx context.Context, q sqlkit.Querier, p wakeupInsert) (Wakeup, error) {
	id := p.ID
	if id == "" {
		id = uuid.NewString()
	}
	conflictClause := ""
	if p.IgnoreWorkItemConflict {
		conflictClause = " ON CONFLICT (workspace_id, work_item_id) WHERE work_item_id IS NOT NULL DO NOTHING"
	}
	return sqlkit.QueryOne(ctx, q, `
		INSERT INTO agent_bot_wakeups (
			id, workspace_id, agent_id, source, source_id, provenance,
			created_by_kind, created_by_id, origin_user_id, todo_id,
			prompt, slot_id, scheduled_at, status, work_item_id, reason, created_at, finished_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, NULLIF($9, '')::uuid, NULLIF($10, '')::uuid,
			$11, $12, $13, $14, NULLIF($15, '')::uuid, $16, $17, $18
		)`+conflictClause+`
		RETURNING `+wakeupColumns,
		scanWakeup,
		id, p.WorkspaceID, p.AgentID, p.Source, p.SourceID, p.Provenance,
		p.CreatedByKind, p.CreatedByID, strings.TrimSpace(p.OriginUserID), strings.TrimSpace(p.TodoID),
		p.Prompt, p.SlotID, p.ScheduledAt, p.Status, strings.TrimSpace(p.WorkItemID), p.Reason, p.CreatedAt, p.FinishedAt)
}

// ListWakeups returns wakeup history for a bot ordered newest first.
func (s *Service) ListWakeups(ctx context.Context, workspaceID, agentID string, actor Actor, filter WakeupFilter) ([]Wakeup, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	limit := sqlkit.ClampLimit(filter.Limit, 50, 200)
	w := sqlkit.NewWhere().AndEq("workspace_id", workspaceID).AndEq("agent_id", agentID)
	if src := strings.TrimSpace(filter.Source); src != "" && src != "all" {
		if !validSource[src] {
			return nil, invalid("source", "invalid_source")
		}
		w.AndEq("source", src)
	}
	if st := strings.TrimSpace(filter.Status); st != "" && st != "all" {
		if !validWakeupStatus[st] {
			return nil, invalid("status", "invalid_status")
		}
		w.AndEq("status", st)
	}
	limitArg := w.AddArg(limit)
	orderBy := "created_at DESC, id DESC"
	if strings.TrimSpace(filter.Status) == WakeupScheduled {
		orderBy = "scheduled_at ASC, id ASC"
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+wakeupColumns+`
		FROM agent_bot_wakeups
		`+w.Clause()+`
		ORDER BY `+orderBy+`
		LIMIT `+limitArg, scanWakeup, w.Args()...)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// ListFollowups returns delayed followup wakeups for a bot (defaults to scheduled pending ones).
func (s *Service) ListFollowups(ctx context.Context, workspaceID, agentID string, actor Actor, statusFilter string, limit int) ([]Wakeup, error) {
	statusFilter = strings.TrimSpace(statusFilter)
	if statusFilter == "" {
		statusFilter = WakeupScheduled
	}
	return s.ListWakeups(ctx, workspaceID, agentID, actor, WakeupFilter{
		Source: SourceFollowup,
		Status: statusFilter,
		Limit:  limit,
	})
}

// CreateFollowup schedules a delayed one-time followup wakeup, enforcing the 32-pending cap per bot.
func (s *Service) CreateFollowup(ctx context.Context, workspaceID, agentID string, actor Actor, in FollowupCreateInput, meta RequestMeta) (Wakeup, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Wakeup{}, err
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return Wakeup{}, invalid("prompt", "required")
	}
	if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
		return Wakeup{}, invalid("prompt", "too_long")
	}
	if in.ScheduledAt != nil && in.InSeconds > 0 {
		return Wakeup{}, invalid("scheduled_at", "conflicting_schedule_fields")
	}
	now := s.now().UTC()
	var scheduledAt time.Time
	switch {
	case in.ScheduledAt != nil:
		scheduledAt = in.ScheduledAt.UTC()
	case in.InSeconds > 0:
		scheduledAt = now.Add(time.Duration(in.InSeconds) * time.Second).UTC()
	default:
		return Wakeup{}, invalid("scheduled_at", "required")
	}
	if !scheduledAt.After(now) {
		return Wakeup{}, invalid("scheduled_at", "time_must_be_future")
	}
	slotID := strings.TrimSpace(in.SlotID)
	if err := validateSlotExists(item, slotID); err != nil {
		return Wakeup{}, err
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Wakeup{}, forbidden("origin_user_required")
	}
	todoID := strings.TrimSpace(in.TodoID)
	if todoID != "" {
		if _, err := uuid.Parse(todoID); err != nil {
			return Wakeup{}, invalid("todo_id", "invalid_uuid")
		}
	}

	wakeup, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (Wakeup, error) {
		cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return Wakeup{}, err
		}
		if !found || !cfg.Enabled || cfg.HomeTopicID == "" {
			return Wakeup{}, conflict("bot_disabled")
		}
		pendingCount, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*)::int FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2 AND source = 'followup' AND status = 'scheduled'`,
			workspaceID, agentID)
		if err != nil {
			return Wakeup{}, unavailable()
		}
		if pendingCount >= MaxPendingFollowups {
			return Wakeup{}, conflict("followup_limit_reached", map[string]any{"limit": MaxPendingFollowups})
		}

		if todoID != "" {
			todoStatus, err := sqlkit.QueryScalar[string](ctx, tx, `
				SELECT status FROM agent_bot_todos
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				FOR UPDATE`, workspaceID, agentID, todoID)
			if sqlkit.IsNotFound(err) {
				return Wakeup{}, notFound("todo")
			}
			if err != nil {
				return Wakeup{}, unavailable()
			}
			if todoStatus != TodoOpen {
				return Wakeup{}, conflict("todo_not_open", map[string]any{"status": todoStatus})
			}
			if _, err := tx.Exec(ctx, `
				UPDATE agent_bot_todos
				SET follow_up_at = LEAST(coalesce(follow_up_at, $4), $4), updated_at = $5
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
				workspaceID, agentID, todoID, scheduledAt, now); err != nil {
				return Wakeup{}, internalErr()
			}
		}

		childProvenance := ""
		if actor.IsExternalProvenance() {
			childProvenance = actor.Provenance
		}
		w, err := insertWakeupTx(ctx, tx, wakeupInsert{
			WorkspaceID:   workspaceID,
			AgentID:       agentID,
			Source:        SourceFollowup,
			SourceID:      actor.ID,
			Provenance:    childProvenance,
			CreatedByKind: actor.Kind,
			CreatedByID:   actor.ID,
			OriginUserID:  actor.UserID,
			TodoID:        todoID,
			Prompt:        prompt,
			SlotID:        slotID,
			ScheduledAt:   scheduledAt,
			Status:        WakeupScheduled,
			CreatedAt:     now,
		})
		if err != nil {
			return Wakeup{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.followup.created", map[string]any{
			"wakeup_id":    w.ID,
			"todo_id":      todoID,
			"scheduled_at": scheduledAt.Format(time.RFC3339),
		}, meta); err != nil {
			return Wakeup{}, err
		}
		return w, nil
	})
	if err != nil {
		return Wakeup{}, err
	}

	s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), wakeup, meta)
	return wakeup, nil
}

// CancelFollowup cancels a pending scheduled followup wakeup.
func (s *Service) CancelFollowup(ctx context.Context, workspaceID, agentID, wakeupID string, actor Actor, meta RequestMeta) (Wakeup, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Wakeup{}, err
	}
	if _, err := uuid.Parse(wakeupID); err != nil {
		return Wakeup{}, notFound("followup")
	}

	now := s.now().UTC()
	updated, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (Wakeup, error) {
		current, err := sqlkit.QueryOneOrNotFound(ctx, tx, notFound("followup"), `
			SELECT `+wakeupColumns+`
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND source = 'followup'
			FOR UPDATE`, scanWakeup, workspaceID, agentID, wakeupID)
		if err != nil {
			return Wakeup{}, mapAPITxErr(err, false)
		}
		if item.Visibility == "public" && !actor.ManagesAny && actor.UserID != item.CreatedBy {
			if current.OriginUserID == "" || current.OriginUserID != actor.UserID {
				return Wakeup{}, forbidden("not_followup_owner")
			}
		}
		if current.Status != WakeupScheduled {
			return Wakeup{}, conflict("followup_not_scheduled", map[string]any{"status": current.Status})
		}
		reason := "cancelled_by_user"
		if actor.Kind == "agent" {
			reason = "cancelled_by_agent"
		}
		w, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE agent_bot_wakeups
			SET status = 'cancelled', reason = $4, finished_at = $5
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+wakeupColumns,
			scanWakeup, workspaceID, agentID, wakeupID, reason, now)
		if err != nil {
			return Wakeup{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.followup.cancelled", map[string]any{
			"wakeup_id": wakeupID,
		}, meta); err != nil {
			return Wakeup{}, err
		}
		return w, nil
	})
	if err != nil {
		return Wakeup{}, err
	}

	s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), updated, meta)
	return updated, nil
}
