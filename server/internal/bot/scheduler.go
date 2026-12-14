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

// autonomousWakeupSQL selects wakeup rows counted against daily limits and cooldowns:
// all scheduled/event-driven sources plus agent-initiated manual wakes.
const autonomousWakeupSQL = `(source IN ('followup', 'routine', 'heartbeat', 'alert', 'watcher', 'webhook') OR (source = 'manual_wake' AND created_by_kind = 'agent'))`

const wakeupColumns = `
	id::text, workspace_id::text, agent_id::text, source, source_id, provenance,
	created_by_kind, created_by_id, coalesce(origin_user_id::text, ''),
	coalesce(todo_id::text, ''), prompt, slot_id, scheduled_at, status,
	coalesce(run_id::text, ''), coalesce(work_item_id::text, ''), reason,
	created_at, finished_at`

func scanWakeup(row pgx.Row) (Wakeup, error) {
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
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Wakeup{}, forbidden("origin_user_required")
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

	childProvenance := ""
	if actor.IsExternalProvenance() {
		childProvenance = actor.Provenance
	}
	wakeup, err := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, provenance, created_by_kind, created_by_id,
			origin_user_id, todo_id, prompt, slot_id, scheduled_at, status, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::uuid,NULLIF($9,'')::uuid,$10,$11,$12,'scheduled',$13)
		RETURNING `+wakeupColumns,
		workspaceID, agentID, SourceFollowup, actor.ID, childProvenance, actor.Kind, actor.ID,
		actor.UserID, todoID, prompt, slotID, scheduledAt, now))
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
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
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

// StartScheduler runs wakeup scheduling and HTTP watcher probing on separate loops until ctx is cancelled
// so slow outbound watcher probes never delay followups or periodic heartbeats.
func (s *Service) StartScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultSchedulerInterval
	}
	if err := s.reconcileWakeups(ctx); err != nil {
		s.logger.Error("bot_scheduler_reconcile_failed", "error", err)
	}
	go s.startHTTPWatcherLoop(ctx, interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.scanDueWakeups(ctx); err != nil {
				s.logger.Error("bot_scheduler_scan_failed", "error", err)
			}
		}
	}
}

func (s *Service) startHTTPWatcherLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.scanDueHTTPWatchers(ctx); err != nil && ctx.Err() == nil {
				s.logger.Error("bot_http_watcher_scan_failed", "error", err)
			}
		}
	}
}

func (s *Service) scanDueWakeups(ctx context.Context) error {
	if err := s.reconcileWakeups(ctx); err != nil {
		return err
	}
	if err := s.scanDueFollowups(ctx); err != nil {
		return err
	}
	if err := s.scanDueHeartbeats(ctx); err != nil {
		return err
	}
	if err := s.expireDueTakeovers(ctx); err != nil {
		return err
	}
	if err := s.maintainDecayedMemories(ctx); err != nil {
		s.logger.Warn("bot_memory_maintenance_failed", "error", err)
	}
	return s.cleanupExpiredWebhookDeliveries(ctx)
}

// ScanDue runs a single synchronous pass: reconcile stale queued/running wakeups against actual
// run/work-item state, dispatch due scheduled wakeups and periodic heartbeats, poll due HTTP
// watchers at zero LLM tokens, and prune expired webhook replay records.
func (s *Service) ScanDue(ctx context.Context) error {
	if err := s.scanDueWakeups(ctx); err != nil {
		return err
	}
	return s.scanDueHTTPWatchers(ctx)
}

// reconcileWakeups converges agent_bot_wakeups rows left in queued/running when an in-process
// event was dropped or the server restarted mid-run.
func (s *Service) reconcileWakeups(ctx context.Context) error {
	now := s.now().UTC()
	rows, err := s.pool.Query(ctx, `
		SELECT
			w.workspace_id::text, w.agent_id::text, w.id::text, w.status,
			coalesce(w.run_id::text, ''), coalesce(w.work_item_id::text, ''), w.created_at,
			coalesce(r.id::text, ''), coalesce(r.state, ''), coalesce(r.result_outcome, ''),
			coalesce(r.failure_reason, ''), r.updated_at,
			coalesce(tw.id::text, ''), coalesce(tw.state, ''), coalesce(tw.outcome, ''), tw.completed_at
		FROM agent_bot_wakeups w
		LEFT JOIN LATERAL (
			SELECT r.id, r.state, r.result_outcome, r.failure_reason, r.updated_at
			FROM runs r
			WHERE r.workspace_id = w.workspace_id
			  AND (
			      (w.run_id IS NOT NULL AND r.id = w.run_id)
			      OR (w.work_item_id IS NOT NULL AND r.work_item_id = w.work_item_id)
			  )
			ORDER BY (w.run_id IS NOT NULL AND r.id = w.run_id) DESC, r.created_at DESC
			LIMIT 1
		) r ON true
		LEFT JOIN topic_work_items tw
		  ON tw.workspace_id = w.workspace_id AND tw.id = w.work_item_id
		WHERE w.status IN ('queued', 'running')
		ORDER BY w.created_at ASC, w.id ASC
		LIMIT 100`)
	if err != nil {
		return err
	}
	type candidate struct {
		workspaceID   string
		agentID       string
		wakeupID      string
		wakeupStatus  string
		wakeupRunID   string
		workItemID    string
		createdAt     time.Time
		runID         string
		runState      string
		runOutcome    string
		failureReason string
		runUpdatedAt  *time.Time
		twID          string
		twState       string
		twOutcome     string
		twCompletedAt *time.Time
	}
	items := make([]candidate, 0)
	for rows.Next() {
		var c candidate
		if err := rows.Scan(
			&c.workspaceID, &c.agentID, &c.wakeupID, &c.wakeupStatus,
			&c.wakeupRunID, &c.workItemID, &c.createdAt,
			&c.runID, &c.runState, &c.runOutcome, &c.failureReason, &c.runUpdatedAt,
			&c.twID, &c.twState, &c.twOutcome, &c.twCompletedAt,
		); err != nil {
			rows.Close()
			return err
		}
		items = append(items, c)
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
	}

	orphanCutoff := now.Add(-StaleWakeupOrphanGrace)
	for _, c := range items {
		var (
			nextStatus string
			nextReason string
			nextRunID  = nonEmpty(c.runID, c.wakeupRunID)
			finishedAt *time.Time
			terminal   bool
		)
		switch {
		case c.runID != "":
			end := now
			if c.runUpdatedAt != nil {
				end = c.runUpdatedAt.UTC()
			}
			switch c.runState {
			case "succeeded":
				terminal = true
				finishedAt = &end
				if c.runOutcome == "no_reply" {
					nextStatus = WakeupSilent
				} else {
					nextStatus = WakeupCompleted
				}
			case "failed":
				terminal = true
				finishedAt = &end
				nextStatus = WakeupFailed
				nextReason = nonEmpty(c.failureReason, "run_failed")
			case "unknown":
				terminal = true
				finishedAt = &end
				nextStatus = WakeupFailed
				nextReason = nonEmpty(c.failureReason, "run_result_unknown")
			case "cancelled":
				terminal = true
				finishedAt = &end
				nextStatus = WakeupCancelled
				nextReason = "run_cancelled"
			case "leased", "running":
				if c.wakeupStatus != WakeupRunning || c.wakeupRunID != c.runID {
					nextStatus = WakeupRunning
				}
			case "queued", "waiting":
				if c.wakeupStatus != WakeupQueued || c.wakeupRunID != c.runID {
					nextStatus = WakeupQueued
				}
			}
		case c.twID != "":
			end := now
			if c.twCompletedAt != nil {
				end = c.twCompletedAt.UTC()
			}
			switch c.twState {
			case "completed":
				terminal = true
				finishedAt = &end
				switch c.twOutcome {
				case "no_reply":
					nextStatus = WakeupSilent
				case "failed":
					nextStatus = WakeupFailed
					nextReason = "work_item_failed"
				default:
					nextStatus = WakeupCompleted
				}
			case "cancelled":
				terminal = true
				finishedAt = &end
				nextStatus = WakeupCancelled
				nextReason = "work_item_cancelled"
			}
		default:
			if !c.createdAt.UTC().After(orphanCutoff) {
				terminal = true
				end := now
				finishedAt = &end
				nextStatus = WakeupFailed
				nextReason = "orphaned_wakeup"
			}
		}
		if nextStatus == "" {
			continue
		}

		var updated Wakeup
		var uErr error
		if terminal {
			updated, uErr = scanWakeup(s.pool.QueryRow(ctx, `
				UPDATE agent_bot_wakeups
				SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
				    status = $4,
				    reason = CASE WHEN $5 <> '' THEN $5 ELSE reason END,
				    finished_at = coalesce(finished_at, $6)
				WHERE workspace_id = $1 AND id = $2 AND status IN ('queued', 'running')
				RETURNING `+wakeupColumns,
				c.workspaceID, c.wakeupID, nextRunID, nextStatus, nextReason, *finishedAt))
		} else {
			updated, uErr = scanWakeup(s.pool.QueryRow(ctx, `
				UPDATE agent_bot_wakeups
				SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
				    status = $4
				WHERE workspace_id = $1 AND id = $2 AND status IN ('queued', 'running')
				  AND (status <> $4 OR run_id IS DISTINCT FROM coalesce(NULLIF($3, '')::uuid, run_id))
				RETURNING `+wakeupColumns,
				c.workspaceID, c.wakeupID, nextRunID, nextStatus))
		}
		if errors.Is(uErr, pgx.ErrNoRows) {
			continue
		}
		if uErr != nil {
			s.logger.Warn("bot_wakeup_reconcile_update_failed",
				"workspace_id", c.workspaceID, "agent_id", c.agentID, "wakeup_id", c.wakeupID, "error", uErr)
			continue
		}
		s.logger.Warn("bot_wakeup_reconciled",
			"workspace_id", c.workspaceID, "agent_id", c.agentID, "wakeup_id", c.wakeupID,
			"from_status", c.wakeupStatus, "to_status", updated.Status, "reason", updated.Reason)
		s.emitWakeupUpdated(ctx, c.workspaceID, systemSource(), updated, RequestMeta{})
	}
	return nil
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

// evaluateAutonomousGateTx checks executing-user eligibility, quiet hours, daily wake/token
// budgets, and cooldown interval while the caller holds the FOR UPDATE lock on agent_bots.
// When deferOnQuiet is true (one-shot followups), quiet hours defer scheduled_at until the end
// of the current quiet window instead of discarding the wakeup.
func (s *Service) evaluateAutonomousGateTx(ctx context.Context, tx pgx.Tx, cfg botRow, ag agentGateRow, originUserID string, deferOnQuiet bool, now time.Time) (gateOutcome, error) {
	out := gateOutcome{
		AgentName:   ag.Name,
		DelegatedBy: cfg.DelegatedBy,
	}
	eligible, err := s.isDelegatorEligible(ctx, tx, cfg.WorkspaceID, ag.Visibility, ag.CreatedBy, originUserID)
	if err != nil {
		return out, err
	}
	if !eligible {
		out.Status = WakeupFailed
		if originUserID != "" && originUserID == cfg.DelegatedBy {
			out.Reason = "delegator_unavailable"
		} else {
			out.Reason = "origin_user_unavailable"
		}
		return out, nil
	}
	if inQuiet, quietEnd := IsInQuietHours(cfg.QuietHours, now); inQuiet {
		if deferOnQuiet && quietEnd.After(now) {
			end := quietEnd.UTC()
			out.DeferUntil = &end
			out.Reason = "quiet_hours_deferred"
			return out, nil
		}
		out.Status = WakeupSkippedQuietHours
		out.Reason = "quiet_hours"
		return out, nil
	}

	dayStart, dayEnd := DayWindow(cfg.QuietHours.Timezone, now)
	var todayWakes, priorBudgetSkips int
	if err := tx.QueryRow(ctx, `
		SELECT
			count(*) FILTER (
				WHERE `+autonomousWakeupSQL+`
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
			  AND `+autonomousWakeupSQL+`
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
		WHERE w.source IN ('followup', 'watcher', 'webhook') AND w.status = 'scheduled' AND w.scheduled_at <= $1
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

	// User-, agent-, watcher-, and webhook-created wakeups execute under their own originating user's grants;
	// never fall back to cfg.DelegatedBy if that user was deleted or left unknown.
	originUser := w.OriginUserID
	if originUser == "" && w.CreatedByKind == "system" && w.Source == SourceFollowup {
		originUser = cfg.DelegatedBy
	}

	deferOnQuiet := w.Source == SourceFollowup
	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, originUser, deferOnQuiet, now)
	if err != nil {
		return err
	}
	if gate.DeferUntil != nil {
		deferred, err := scanWakeup(tx.QueryRow(ctx, `
			UPDATE agent_bot_wakeups
			SET scheduled_at = $4, reason = $5
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+wakeupColumns,
			workspaceID, agentID, wakeupID, *gate.DeferUntil, gate.Reason))
		if err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), deferred, RequestMeta{})
		return nil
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
	trigger := topic.TriggerSchedule
	if w.Source == SourceWebhook {
		trigger = topic.TriggerAutomation
	}
	work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
		originUser, "bot_wakeup:"+w.ID, []string{trigger})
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

	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, cfg.DelegatedBy, false, now)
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
				workspace_id, agent_id, source, created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,'system','bot-scheduler',NULLIF($4,'')::uuid,$5,$6,$7,$8,$9,$7,$7)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceHeartbeat, cfg.DelegatedBy, prompt, cfg.WakeSlotID, now, gate.Status, gate.Reason))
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
			id, workspace_id, agent_id, source, created_by_kind, created_by_id, origin_user_id,
			prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,'system','bot-scheduler',NULLIF($5,'')::uuid,$6,$7,$8,'queued',$9,$8)
		RETURNING `+wakeupColumns,
		wakeupID, workspaceID, agentID, SourceHeartbeat, cfg.DelegatedBy, prompt, cfg.WakeSlotID, now, work.ID))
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
// to a Bot fires. Scheduled routines execute under the workflow creator's own grants rather than
// elevating another member's workflow to the bot's delegated_by user.
func (s *Service) BeforeScheduledRoutine(
	ctx context.Context,
	workspaceID, workflowID, agentID, originUserID, prompt string,
	now time.Time,
) (effectiveUserID string, allowed bool, deferUntil *time.Time, err error) {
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
	effectiveOrigin := nonEmpty(originUserID, cfg.DelegatedBy)
	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, effectiveOrigin, false, now.UTC())
	if err != nil {
		return "", false, nil, err
	}
	if gate.DeferUntil != nil {
		return "", false, gate.DeferUntil, nil
	}
	if !gate.Allowed {
		w, err := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
				origin_user_id, prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,'system','workflow',NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$8,$8)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceRoutine, workflowID, effectiveOrigin, strings.TrimSpace(prompt),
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
	return effectiveOrigin, true, nil, nil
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
	workspaceID, topicID, agentID, originUserID, sourceEventKey, workflowID, prompt, slotID string, link topic.AutomationLink,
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
	if err := link(tx, topicID, work.ID, ""); err != nil {
		return topic.WorkItem{}, err
	}
	var inserted bool
	w, err := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
			origin_user_id, prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,'system','workflow',NULLIF($5,'')::uuid,$6,$7,$8,'queued',$9,$8)
		ON CONFLICT (workspace_id, work_item_id) WHERE work_item_id IS NOT NULL DO NOTHING
		RETURNING `+wakeupColumns,
		workspaceID, agentID, SourceRoutine, workflowID, strings.TrimSpace(originUserID),
		strings.TrimSpace(prompt), effectiveSlot, now, work.ID))
	if err == nil {
		inserted = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return topic.WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return topic.WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if inserted {
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), w, RequestMeta{})
	}
	return work, nil
}

// RecordRoutineWakeup writes a queued routine wakeup entry tied to a workflow step's work item,
// ignoring duplicate inserts when the same work item is recorded again during a retry.
func (s *Service) RecordRoutineWakeup(ctx context.Context, workspaceID, agentID, originUserID, workflowID, prompt, slotID, workItemID string) error {
	now := s.now().UTC()
	effectiveSlot := s.ResolveRoutineSlot(ctx, workspaceID, agentID, slotID)
	w, err := scanWakeup(s.pool.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
			origin_user_id, prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,'system','workflow',NULLIF($5,'')::uuid,$6,$7,$8,'queued',NULLIF($9,'')::uuid,$8)
		ON CONFLICT (workspace_id, work_item_id) WHERE work_item_id IS NOT NULL DO NOTHING
		RETURNING `+wakeupColumns,
		workspaceID, agentID, SourceRoutine, workflowID, strings.TrimSpace(originUserID),
		strings.TrimSpace(prompt), effectiveSlot, now, workItemID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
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
