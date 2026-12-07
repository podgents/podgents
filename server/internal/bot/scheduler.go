package bot

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/topic"
)

const wakeupColumns = `
	id::text, workspace_id::text, agent_id::text, source, source_id,
	coalesce(todo_id::text, ''), prompt, slot_id, scheduled_at, status,
	coalesce(run_id::text, ''), coalesce(work_item_id::text, ''), reason,
	created_at, finished_at`

func scanWakeup(row pgx.Row) (Wakeup, error) {
	var item Wakeup
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.AgentID, &item.Source, &item.SourceID,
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

// ListWakeups returns wakeup history for a bot ordered newest first.
func (s *Service) ListWakeups(ctx context.Context, workspaceID, agentID string, actor Actor, filter WakeupFilter) ([]Wakeup, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	args := []any{workspaceID, agentID}
	conds := []string{"workspace_id = $1", "agent_id = $2"}
	if src := strings.TrimSpace(filter.Source); src != "" && src != "all" {
		if !validSource[src] {
			return nil, invalid("source", "invalid_source")
		}
		args = append(args, src)
		conds = append(conds, "source = $"+strconv.Itoa(len(args)))
	}
	if st := strings.TrimSpace(filter.Status); st != "" && st != "all" {
		if !validWakeupStatus[st] {
			return nil, invalid("status", "invalid_status")
		}
		args = append(args, st)
		conds = append(conds, "status = $"+strconv.Itoa(len(args)))
	}
	args = append(args, limit)
	orderBy := "created_at DESC, id DESC"
	if strings.TrimSpace(filter.Status) == WakeupScheduled {
		orderBy = "scheduled_at ASC, id ASC"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+wakeupColumns+`
		FROM agent_bot_wakeups
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY `+orderBy+`
		LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	out := make([]Wakeup, 0)
	for rows.Next() {
		item, err := scanWakeup(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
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
	todoID := strings.TrimSpace(in.TodoID)
	if todoID != "" {
		if _, err := uuid.Parse(todoID); err != nil {
			return Wakeup{}, invalid("todo_id", "invalid_uuid")
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Wakeup{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the bot row so concurrent callers cannot exceed MaxPendingFollowups.
	cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return Wakeup{}, err
	}
	if !found || !cfg.Enabled || cfg.HomeTopicID == "" {
		return Wakeup{}, conflict("bot_disabled")
	}

	var pendingCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND agent_id = $2 AND source = 'followup' AND status = 'scheduled'`,
		workspaceID, agentID).Scan(&pendingCount); err != nil {
		return Wakeup{}, unavailable()
	}
	if pendingCount >= MaxPendingFollowups {
		return Wakeup{}, conflict("followup_limit_reached", map[string]any{"limit": MaxPendingFollowups})
	}

	if todoID != "" {
		var todoStatus string
		err := tx.QueryRow(ctx, `
			SELECT status FROM agent_bot_todos
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, workspaceID, agentID, todoID).Scan(&todoStatus)
		if errors.Is(err, pgx.ErrNoRows) {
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
			return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}

	wakeup, err := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, todo_id, prompt, slot_id,
			scheduled_at, status, created_at
		) VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,'scheduled',$9)
		RETURNING `+wakeupColumns,
		workspaceID, agentID, SourceFollowup, actor.ID, todoID, prompt, slotID, scheduledAt, now))
	if err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.followup.created",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"wakeup_id":    wakeup.ID,
			"todo_id":      todoID,
			"scheduled_at": scheduledAt.Format(time.RFC3339),
		},
	}); err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), wakeup, meta)
	return wakeup, nil
}

// CancelFollowup cancels a pending scheduled followup wakeup.
func (s *Service) CancelFollowup(ctx context.Context, workspaceID, agentID, wakeupID string, actor Actor, meta RequestMeta) (Wakeup, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return Wakeup{}, err
	}
	if _, err := uuid.Parse(wakeupID); err != nil {
		return Wakeup{}, notFound("followup")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Wakeup{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := scanWakeup(tx.QueryRow(ctx, `
		SELECT `+wakeupColumns+`
		FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND source = 'followup'
		FOR UPDATE`, workspaceID, agentID, wakeupID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Wakeup{}, notFound("followup")
	}
	if err != nil {
		return Wakeup{}, unavailable()
	}
	if current.Status != WakeupScheduled {
		return Wakeup{}, conflict("followup_not_scheduled", map[string]any{"status": current.Status})
	}
	reason := "cancelled_by_user"
	if actor.Kind == "agent" {
		reason = "cancelled_by_agent"
	}
	updated, err := scanWakeup(tx.QueryRow(ctx, `
		UPDATE agent_bot_wakeups
		SET status = 'cancelled', reason = $4, finished_at = $5
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+wakeupColumns,
		workspaceID, agentID, wakeupID, reason, now))
	if err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.followup.cancelled",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     map[string]any{"wakeup_id": wakeupID},
	}); err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), updated, meta)
	return updated, nil
}

// StartScheduler scans due followups and periodic heartbeats until ctx is cancelled.
func (s *Service) StartScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultSchedulerInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.ScanDue(ctx); err != nil {
				s.logger.Error("bot_scheduler_scan_failed", "error", err)
			}
		}
	}
}

// ScanDue runs a single synchronous scan pass over due followups and heartbeats.
func (s *Service) ScanDue(ctx context.Context) error {
	if err := s.scanDueFollowups(ctx); err != nil {
		return err
	}
	return s.scanDueHeartbeats(ctx)
}

type gateOutcome struct {
	Allowed         bool
	Status          string
	Reason          string
	DeferUntil      *time.Time
	NotifyBudget    bool
	AgentName       string
	DelegatedBy     string
	TodayWakeCount  int
	TodayTokenUsage int64
}

type agentGateRow struct {
	Name       string
	Visibility string
	CreatedBy  string
	Enabled    bool
	Archived   bool
	Deleted    bool
}

func loadAgentGateRow(ctx context.Context, q rowQuerier, workspaceID, agentID string) (agentGateRow, bool, error) {
	var row agentGateRow
	err := q.QueryRow(ctx, `
		SELECT name, visibility, created_by::text, enabled, archived_at IS NOT NULL, deleted_at IS NOT NULL
		FROM agents
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, agentID).Scan(&row.Name, &row.Visibility, &row.CreatedBy, &row.Enabled, &row.Archived, &row.Deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return agentGateRow{}, false, nil
	}
	if err != nil {
		return agentGateRow{}, false, unavailable()
	}
	return row, true, nil
}

// evaluateAutonomousGateTx checks delegator eligibility, quiet hours, daily wake/token budgets,
// and cooldown interval while the caller holds the FOR UPDATE lock on agent_bots.
func (s *Service) evaluateAutonomousGateTx(ctx context.Context, tx pgx.Tx, cfg botRow, ag agentGateRow, now time.Time) (gateOutcome, error) {
	out := gateOutcome{
		AgentName:   ag.Name,
		DelegatedBy: cfg.DelegatedBy,
	}
	eligible, err := s.isDelegatorEligible(ctx, tx, cfg.WorkspaceID, ag.Visibility, ag.CreatedBy, cfg.DelegatedBy)
	if err != nil {
		return out, err
	}
	if !eligible {
		out.Status = WakeupFailed
		out.Reason = "delegator_unavailable"
		return out, nil
	}
	if inQuiet, _ := IsInQuietHours(cfg.QuietHours, now); inQuiet {
		out.Status = WakeupSkippedQuietHours
		out.Reason = "quiet_hours"
		return out, nil
	}

	dayStart, dayEnd := DayWindow(cfg.QuietHours.Timezone, now)
	var todayWakes, priorBudgetSkips int
	if err := tx.QueryRow(ctx, `
		SELECT
			count(*) FILTER (
				WHERE source IN ('followup', 'routine', 'heartbeat', 'alert')
				  AND status IN ('queued', 'running', 'completed', 'silent', 'failed')
				  AND ((scheduled_at >= $3 AND scheduled_at < $4)
				       OR (finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4))
			),
			count(*) FILTER (
				WHERE status = 'skipped_budget'
				  AND finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4
			)
		FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND agent_id = $2`,
		cfg.WorkspaceID, cfg.AgentID, dayStart, dayEnd).Scan(&todayWakes, &priorBudgetSkips); err != nil {
		return out, unavailable()
	}
	out.TodayWakeCount = todayWakes
	if cfg.DailyWakeLimit > 0 && todayWakes >= cfg.DailyWakeLimit {
		out.Status = WakeupSkippedBudget
		out.Reason = "daily_wake_limit_reached"
		out.NotifyBudget = priorBudgetSkips == 0
		return out, nil
	}
	if cfg.DailyTokenBudget > 0 {
		tokens, err := s.todayTokenUsage(ctx, tx, cfg.WorkspaceID, cfg.AgentID, dayStart, dayEnd)
		if err != nil {
			return out, err
		}
		out.TodayTokenUsage = tokens
		if tokens >= cfg.DailyTokenBudget {
			out.Status = WakeupSkippedBudget
			out.Reason = "daily_token_budget_reached"
			out.NotifyBudget = priorBudgetSkips == 0
			return out, nil
		}
	}

	if cfg.MinWakeIntervalSeconds > 0 {
		var lastWake *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT max(coalesce(finished_at, scheduled_at))
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2
			  AND source IN ('followup', 'routine', 'heartbeat', 'alert')
			  AND status IN ('queued', 'running', 'completed', 'silent', 'failed')`,
			cfg.WorkspaceID, cfg.AgentID).Scan(&lastWake); err != nil {
			return out, unavailable()
		}
		if lastWake != nil {
			cooldown := time.Duration(cfg.MinWakeIntervalSeconds) * time.Second
			readyAt := lastWake.UTC().Add(cooldown)
			if now.Before(readyAt) {
				out.DeferUntil = &readyAt
				out.Reason = "cooldown_deferred"
				return out, nil
			}
		}
	}

	out.Allowed = true
	return out, nil
}

func (s *Service) scanDueFollowups(ctx context.Context) error {
	now := s.now().UTC()
	rows, err := s.pool.Query(ctx, `
		SELECT w.workspace_id::text, w.agent_id::text, w.id::text
		FROM agent_bot_wakeups w
		JOIN agent_bots b ON b.workspace_id = w.workspace_id AND b.agent_id = w.agent_id
		JOIN agents a ON a.workspace_id = w.workspace_id AND a.id = w.agent_id
		LEFT JOIN agent_bot_todos t ON t.workspace_id = w.workspace_id AND t.id = w.todo_id
		WHERE w.source = 'followup' AND w.status = 'scheduled' AND w.scheduled_at <= $1
		  AND b.enabled AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
		  AND (NOT b.autonomy_paused OR (w.todo_id IS NOT NULL AND (t.id IS NULL OR t.status <> 'open')))
		ORDER BY w.scheduled_at ASC, w.id ASC
		LIMIT 20`, now)
	if err != nil {
		return err
	}
	type candidate struct{ workspaceID, agentID, wakeupID string }
	candidates := make([]candidate, 0, 20)
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.workspaceID, &c.agentID, &c.wakeupID); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, c)
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil || !found || !cfg.Enabled || cfg.HomeTopicID == "" {
		return err
	}
	ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
	if err != nil || !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
		return err
	}

	// Peek todo_id first so we lock agent_bot_todos before agent_bot_wakeups, matching
	// CreateFollowup and DeleteTodo lock ordering (agent_bots -> agent_bot_todos -> agent_bot_wakeups).
	var peekTodoID string
	peekErr := tx.QueryRow(ctx, `
		SELECT coalesce(todo_id::text, '')
		FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND status = 'scheduled' AND scheduled_at <= $4`,
		workspaceID, agentID, wakeupID, now).Scan(&peekTodoID)
	if errors.Is(peekErr, pgx.ErrNoRows) {
		return nil
	}
	if peekErr != nil {
		return peekErr
	}

	var lockedTodoStatus string
	var lockedTodoMissing bool
	if peekTodoID != "" {
		tErr := tx.QueryRow(ctx, `
			SELECT status FROM agent_bot_todos
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, workspaceID, agentID, peekTodoID).Scan(&lockedTodoStatus)
		if errors.Is(tErr, pgx.ErrNoRows) {
			lockedTodoMissing = true
		} else if tErr != nil {
			return tErr
		}
	}

	w, err := scanWakeup(tx.QueryRow(ctx, `
		SELECT `+wakeupColumns+`
		FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND status = 'scheduled' AND scheduled_at <= $4
		FOR UPDATE SKIP LOCKED`, workspaceID, agentID, wakeupID, now))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	// Skip immediately with zero tokens when the linked Open Work todo is no longer open.
	// todo_id is immutable after creation (except ON DELETE SET NULL), so peekTodoID is already locked above.
	if peekTodoID != "" && (lockedTodoMissing || lockedTodoStatus != TodoOpen) {
		reason := "todo_deleted"
		if !lockedTodoMissing {
			reason = "todo_" + lockedTodoStatus
		}
		updated, uErr := scanWakeup(tx.QueryRow(ctx, `
			UPDATE agent_bot_wakeups
			SET status = 'skipped_done', reason = $4, finished_at = $5
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+wakeupColumns,
			workspaceID, agentID, wakeupID, reason, now))
		if uErr != nil {
			return uErr
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), updated, RequestMeta{})
		return nil
	}

	if cfg.AutonomyPaused {
		return nil
	}

	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, now)
	if err != nil {
		return err
	}
	if gate.DeferUntil != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_wakeups
			SET scheduled_at = $4, reason = $5
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
			workspaceID, agentID, wakeupID, *gate.DeferUntil, gate.Reason); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if !gate.Allowed {
		updated, err := scanWakeup(tx.QueryRow(ctx, `
			UPDATE agent_bot_wakeups
			SET status = $4, reason = $5, finished_at = $6
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+wakeupColumns,
			workspaceID, agentID, wakeupID, gate.Status, gate.Reason, now))
		if err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), updated, RequestMeta{})
		if gate.NotifyBudget {
			s.notifyBudgetReached(ctx, workspaceID, agentID, gate)
		}
		return nil
	}

	effectiveSlot := nonEmpty(w.SlotID, cfg.WakeSlotID)
	work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
		cfg.DelegatedBy, "bot_wakeup:"+w.ID, []string{topic.TriggerSchedule})
	if err != nil {
		return err
	}
	updated, err := scanWakeup(tx.QueryRow(ctx, `
		UPDATE agent_bot_wakeups
		SET status = 'queued', slot_id = $4, work_item_id = $5, reason = ''
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+wakeupColumns,
		workspaceID, agentID, wakeupID, effectiveSlot, work.ID))
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.emitWakeupUpdated(ctx, workspaceID, systemSource(), updated, RequestMeta{})
	return nil
}

func (s *Service) scanDueHeartbeats(ctx context.Context) error {
	now := s.now().UTC()
	rows, err := s.pool.Query(ctx, `
		SELECT b.workspace_id::text, b.agent_id::text
		FROM agent_bots b
		JOIN agents a ON a.workspace_id = b.workspace_id AND a.id = b.agent_id
		WHERE b.enabled AND NOT b.autonomy_paused AND b.heartbeat_enabled
		  AND b.next_heartbeat_at IS NOT NULL AND b.next_heartbeat_at <= $1
		  AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
		ORDER BY b.next_heartbeat_at ASC
		LIMIT 20`, now)
	if err != nil {
		return err
	}
	type candidate struct{ workspaceID, agentID string }
	candidates := make([]candidate, 0, 20)
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.workspaceID, &c.agentID); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, c)
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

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

	// Avoid piling up heartbeats while a previous heartbeat is still queued or running.
	var activeHeartbeat bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2
			  AND source = 'heartbeat' AND status IN ('queued', 'running')
		)`, workspaceID, agentID).Scan(&activeHeartbeat); err != nil {
		return err
	}
	if activeHeartbeat {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bots SET next_heartbeat_at = $3
			WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID, nextHeartbeat); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, now)
	if err != nil {
		return err
	}
	if gate.DeferUntil != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bots SET next_heartbeat_at = $3
			WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID, *gate.DeferUntil); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE agent_bots SET next_heartbeat_at = $3
		WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID, nextHeartbeat); err != nil {
		return err
	}

	prompt := nonEmpty(cfg.HeartbeatPrompt, DefaultHeartbeatPrompt)
	if !gate.Allowed {
		w, err := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, prompt, slot_id,
				scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$6,$6)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceHeartbeat, prompt, cfg.WakeSlotID, now, gate.Status, gate.Reason))
		if err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), w, RequestMeta{})
		if gate.NotifyBudget {
			s.notifyBudgetReached(ctx, workspaceID, agentID, gate)
		}
		return nil
	}

	wakeupID := uuid.NewString()
	work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
		cfg.DelegatedBy, "bot_wakeup:"+wakeupID, []string{topic.TriggerSchedule})
	if err != nil {
		return err
	}
	w, err := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			id, workspace_id, agent_id, source, prompt, slot_id,
			scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'queued',$8,$7)
		RETURNING `+wakeupColumns,
		wakeupID, workspaceID, agentID, SourceHeartbeat, prompt, cfg.WakeSlotID, now, work.ID))
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.emitWakeupUpdated(ctx, workspaceID, systemSource(), w, RequestMeta{})
	return nil
}

// BeforeScheduledRoutine evaluates Bot autonomous guardrails before a scheduled workflow bound
// to a Bot fires. When skipped it records a skipped_* wakeup row and notifies once per day on budget.
func (s *Service) BeforeScheduledRoutine(
	ctx context.Context,
	workspaceID, workflowID, agentID, prompt string,
	now time.Time,
) (delegatedBy string, allowed bool, deferUntil *time.Time, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", false, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil || !found || !cfg.Enabled || cfg.AutonomyPaused {
		return "", false, nil, err
	}
	ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
	if err != nil || !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
		return "", false, nil, err
	}
	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, now.UTC())
	if err != nil {
		return "", false, nil, err
	}
	if gate.DeferUntil != nil {
		return "", false, gate.DeferUntil, nil
	}
	if !gate.Allowed {
		w, err := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, prompt, slot_id,
				scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$7,$7)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceRoutine, workflowID, strings.TrimSpace(prompt),
			cfg.WakeSlotID, now.UTC(), gate.Status, gate.Reason))
		if err != nil {
			return "", false, nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", false, nil, err
		}
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), w, RequestMeta{})
		if gate.NotifyBudget {
			s.notifyBudgetReached(ctx, workspaceID, agentID, gate)
		}
		return "", false, nil, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, nil, err
	}
	return cfg.DelegatedBy, true, nil, nil
}

// ResolveRoutineSlot returns the explicit workflow slot override when set, otherwise the bot's wake_slot_id.
func (s *Service) ResolveRoutineSlot(ctx context.Context, workspaceID, agentID, workflowSlotID string) string {
	if trimmed := strings.TrimSpace(workflowSlotID); trimmed != "" {
		return trimmed
	}
	var slotID string
	_ = s.pool.QueryRow(ctx, `
		SELECT wake_slot_id FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&slotID)
	return strings.TrimSpace(slotID)
}

// EnqueueSilentRoutineWork atomically creates a silent automation work item and its queued
// agent_bot_wakeups row in one transaction so a daemon cannot claim the work before wakeup
// metadata and slot_id are visible.
func (s *Service) EnqueueSilentRoutineWork(
	ctx context.Context,
	workspaceID, topicID, agentID, originUserID, sourceEventKey, workflowID, prompt, slotID string,
) (topic.WorkItem, error) {
	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return topic.WorkItem{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	effectiveSlot := strings.TrimSpace(slotID)
	if effectiveSlot == "" {
		_ = tx.QueryRow(ctx, `
			SELECT wake_slot_id FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
			workspaceID, agentID).Scan(&effectiveSlot)
		effectiveSlot = strings.TrimSpace(effectiveSlot)
	}
	work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, topicID, agentID, originUserID, sourceEventKey, []string{topic.TriggerAutomation})
	if err != nil {
		return topic.WorkItem{}, err
	}
	w, err := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, prompt, slot_id,
			scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'queued',$8,$7)
		RETURNING `+wakeupColumns,
		workspaceID, agentID, SourceRoutine, workflowID, strings.TrimSpace(prompt),
		effectiveSlot, now, work.ID))
	if err != nil {
		return topic.WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return topic.WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitWakeupUpdated(ctx, workspaceID, systemSource(), w, RequestMeta{})
	return work, nil
}

// RecordRoutineWakeup writes a queued routine wakeup entry tied to a workflow step's work item.
func (s *Service) RecordRoutineWakeup(ctx context.Context, workspaceID, agentID, workflowID, prompt, slotID, workItemID string) error {
	now := s.now().UTC()
	effectiveSlot := s.ResolveRoutineSlot(ctx, workspaceID, agentID, slotID)
	w, err := scanWakeup(s.pool.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, prompt, slot_id,
			scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'queued',NULLIF($8,'')::uuid,$7)
		RETURNING `+wakeupColumns,
		workspaceID, agentID, SourceRoutine, workflowID, strings.TrimSpace(prompt),
		effectiveSlot, now, workItemID))
	if err != nil {
		return err
	}
	s.emitWakeupUpdated(ctx, workspaceID, systemSource(), w, RequestMeta{})
	return nil
}

func (s *Service) notifyBudgetReached(ctx context.Context, workspaceID, agentID string, gate gateOutcome) {
	if s.notifier == nil || gate.DelegatedBy == "" {
		return
	}
	nCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.notifier.Publish(nCtx, notification.Input{
		WorkspaceID: workspaceID,
		Category:    "agent",
		Type:        notification.TypeBotBudgetReached,
		Severity:    "warning",
		Link:        "agents/" + agentID + "/bot",
		Recipients:  []string{gate.DelegatedBy},
		Metadata: map[string]any{
			"agent_id":          agentID,
			"agent_name":        gate.AgentName,
			"reason":            gate.Reason,
			"today_wake_count":  gate.TodayWakeCount,
			"today_token_usage": gate.TodayTokenUsage,
		},
	})
}

func systemSource() v1.EventSource {
	return v1.EventSource{Kind: v1.SourceKindSystem, ID: "bot-scheduler"}
}
