package bot

import (
	"context"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
		s.logger.Warn("bot_takeover_expire_failed", "error", err)
	}
	if err := s.maintainDecayedMemories(ctx); err != nil {
		s.logger.Warn("bot_memory_maintenance_failed", "error", err)
	}
	return s.cleanupExpiredWebhookDeliveries(ctx)
}

// ScanDue runs a single synchronous pass: reconcile stale queued/running wakeups, dispatch due
// scheduled wakeups and periodic heartbeats, poll due HTTP watchers, and prune expired replays.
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
	items, err := sqlkit.QueryAll(ctx, s.pool, `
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
		LIMIT 100`,
		func(sc sqlkit.Scanner) (candidate, error) {
			var c candidate
			err := sc.Scan(
				&c.workspaceID, &c.agentID, &c.wakeupID, &c.wakeupStatus,
				&c.wakeupRunID, &c.workItemID, &c.createdAt,
				&c.runID, &c.runState, &c.runOutcome, &c.failureReason, &c.runUpdatedAt,
				&c.twID, &c.twState, &c.twOutcome, &c.twCompletedAt,
			)
			return c, err
		})
	if err != nil {
		return err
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
			updated, uErr = sqlkit.QueryOne(ctx, s.pool, `
				UPDATE agent_bot_wakeups
				SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
				    status = $4,
				    reason = CASE WHEN $5 <> '' THEN $5 ELSE reason END,
				    finished_at = coalesce(finished_at, $6)
				WHERE workspace_id = $1 AND id = $2 AND status IN ('queued', 'running')
				RETURNING `+wakeupColumns,
				scanWakeup, c.workspaceID, c.wakeupID, nextRunID, nextStatus, nextReason, *finishedAt)
		} else {
			updated, uErr = sqlkit.QueryOne(ctx, s.pool, `
				UPDATE agent_bot_wakeups
				SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
				    status = $4
				WHERE workspace_id = $1 AND id = $2 AND status IN ('queued', 'running')
				  AND (status <> $4 OR run_id IS DISTINCT FROM coalesce(NULLIF($3, '')::uuid, run_id))
				RETURNING `+wakeupColumns,
				scanWakeup, c.workspaceID, c.wakeupID, nextRunID, nextStatus)
		}
		if sqlkit.IsNotFound(uErr) {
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

func systemSource() v1.EventSource {
	return systemEventSource("bot-scheduler")
}
