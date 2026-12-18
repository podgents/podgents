package bot

import (
	"context"
	"time"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) deriveStatus(ctx context.Context, workspaceID string, item agent.Agent, cfg Config) (Status, error) {
	now := s.now().UTC()
	dayStart, dayEnd := DayWindow(cfg.QuietHours.Timezone, now)
	status := Status{
		MemoryMaxBytes: DefaultMemoryMaxBytes,
		BrowserSession: BrowserSessionName(item.ID),
	}

	// Query 1: active run, queued flag, pending approvals, active takeovers, and last wakeup.
	var queued bool
	var activeStartedAt, lastWakeAt *time.Time
	if err := s.pool.QueryRow(ctx, `
		WITH active_takeovers AS (
			SELECT id::text AS id, status, created_at
			FROM agent_bot_takeovers
			WHERE workspace_id = $1 AND agent_id = $2
			  AND status IN ('pending', 'in_control') AND expires_at > $3
		)
		SELECT
			coalesce(ar.run_id, ''), coalesce(ar.topic_id, ''), coalesce(ar.topic_title, ''),
			ar.started_at, coalesce(ar.source, ''),
			(EXISTS (SELECT 1 FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND state IN ('queued', 'waiting'))
			 OR EXISTS (SELECT 1 FROM topic_work_items WHERE workspace_id = $1 AND agent_id = $2 AND state = 'pending')
			 OR EXISTS (SELECT 1 FROM agent_bot_wakeups WHERE workspace_id = $1 AND agent_id = $2 AND status = 'queued')),
			(SELECT count(*)::int FROM operation_journal
			 WHERE workspace_id = $1 AND agent_id = $2 AND state = 'requested' AND expires_at > $3),
			(SELECT count(*)::int FROM active_takeovers),
			coalesce(top_tk.id, ''), coalesce(top_tk.status, ''),
			lw.wake_at, coalesce(lw.status, '')
		FROM (SELECT 1) AS _
		LEFT JOIN LATERAL (
			SELECT r.id::text AS run_id, r.topic_id::text AS topic_id, coalesce(t.title, '') AS topic_title,
			       coalesce(ra.started_at, r.created_at) AS started_at, coalesce(bw.source, '') AS source
			FROM runs r
			LEFT JOIN topics t ON t.workspace_id = r.workspace_id AND t.id = r.topic_id
			LEFT JOIN run_attempts ra ON ra.id = r.current_attempt_id AND ra.workspace_id = r.workspace_id
			LEFT JOIN agent_bot_wakeups bw ON bw.workspace_id = r.workspace_id
			  AND (bw.run_id = r.id OR bw.work_item_id = r.work_item_id)
			WHERE r.workspace_id = $1 AND r.agent_id = $2 AND r.state IN ('leased', 'running')
			ORDER BY r.created_at ASC
			LIMIT 1
		) ar ON true
		LEFT JOIN LATERAL (
			SELECT id, status FROM active_takeovers
			ORDER BY (status = 'in_control') DESC, created_at DESC
			LIMIT 1
		) top_tk ON true
		LEFT JOIN LATERAL (
			SELECT coalesce(finished_at, scheduled_at) AS wake_at, status
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2 AND status <> 'scheduled'
			ORDER BY coalesce(finished_at, created_at) DESC
			LIMIT 1
		) lw ON true`, workspaceID, item.ID, now).Scan(
		&status.ActiveRunID, &status.ActiveRunTopicID, &status.ActiveRunTopicTitle,
		&activeStartedAt, &status.ActiveWakeupSource,
		&queued, &status.PendingApprovalCount,
		&status.PendingTakeoverCount, &status.ActiveTakeoverID, &status.ActiveTakeoverStatus,
		&lastWakeAt, &status.LastWakeStatus,
	); err != nil {
		return Status{}, unavailable()
	}
	status.ActiveRunStartedAt = utcPtr(activeStartedAt)
	status.LastWakeAt = utcPtr(lastWakeAt)

	// Query 2: daily wakeups/skips/tokens, open todos, routines, watchers/webhooks, and memory stats.
	var nextFollowup, nextRoutine *time.Time
	if err := s.pool.QueryRow(ctx, `
		SELECT
			wk.today_wakes, wk.today_zero_skips, wk.pending_followups, wk.next_followup,
			(SELECT coalesce(sum(
				CASE WHEN jsonb_typeof(ra.usage -> 'input_tokens') = 'number'
				     THEN (ra.usage ->> 'input_tokens')::bigint ELSE 0 END +
				CASE WHEN jsonb_typeof(ra.usage -> 'output_tokens') = 'number'
				     THEN (ra.usage ->> 'output_tokens')::bigint ELSE 0 END), 0)
			 FROM run_attempts ra
			 JOIN runs r ON r.workspace_id = ra.workspace_id AND r.id = ra.run_id
			 WHERE ra.workspace_id = $1 AND r.agent_id = $2 AND ra.created_at >= $3 AND ra.created_at < $4),
			(SELECT count(*)::int FROM agent_bot_todos
			 WHERE workspace_id = $1 AND agent_id = $2 AND status = 'open'),
			wf.routine_count, wf.next_routine,
			(SELECT count(*)::int FROM agent_bot_watchers WHERE workspace_id = $1 AND agent_id = $2),
			(SELECT count(*)::int FROM agent_bot_webhooks WHERE workspace_id = $1 AND agent_id = $2),
			coalesce(mem.mem_bytes, 0), coalesce(mem.max_bytes, $5),
			(SELECT count(*)::int FROM agent_bot_memory_entries
			 WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active')
		FROM (SELECT 1) AS _
		LEFT JOIN LATERAL (
			SELECT
				count(*) FILTER (
					WHERE `+autonomousWakeupSQL+`
					  AND status IN ('queued', 'running', 'completed', 'silent', 'failed')
					  AND ((scheduled_at >= $3 AND scheduled_at < $4)
					       OR (finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4))
				)::int AS today_wakes,
				count(*) FILTER (
					WHERE status IN ('skipped_unchanged', 'skipped_filtered')
					  AND finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4
				)::int AS today_zero_skips,
				count(*) FILTER (WHERE source = 'followup' AND status = 'scheduled')::int AS pending_followups,
				min(scheduled_at) FILTER (WHERE status = 'scheduled') AS next_followup
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2
		) wk ON true
		LEFT JOIN LATERAL (
			SELECT count(*)::int AS routine_count,
			       min(next_run_at) FILTER (WHERE enabled AND next_run_at IS NOT NULL) AS next_routine
			FROM workflows
			WHERE workspace_id = $1 AND bot_agent_id = $2 AND deleted_at IS NULL AND archived_at IS NULL
		) wf ON true
		LEFT JOIN LATERAL (
			SELECT octet_length(content)::int AS mem_bytes, max_bytes
			FROM agent_bot_memories
			WHERE workspace_id = $1 AND agent_id = $2
		) mem ON true`, workspaceID, item.ID, dayStart, dayEnd, DefaultMemoryMaxBytes).Scan(
		&status.TodayWakeCount, &status.TodayZeroTokenSkips, &status.PendingFollowupCount, &nextFollowup,
		&status.TodayTokenUsage, &status.OpenTodoCount,
		&status.RoutineCount, &nextRoutine,
		&status.WatcherCount, &status.WebhookCount,
		&status.MemoryBytes, &status.MemoryMaxBytes, &status.MemoryEntryCount,
	); err != nil {
		return Status{}, unavailable()
	}

	if cfg.Enabled && !cfg.AutonomyPaused {
		status.NextWakeAt = earliestTime(nextFollowup, nextRoutine, cfg.NextHeartbeatAt)
	}
	status.State = DeriveState(StateFacts{
		AgentEnabled:     item.Enabled,
		AgentArchived:    item.ArchivedAt != nil,
		BotEnabled:       cfg.Enabled,
		Offline:          IsAgentOffline(item),
		Working:          status.ActiveRunID != "",
		Queued:           queued,
		PendingApprovals: status.PendingApprovalCount,
		PendingTakeovers: status.PendingTakeoverCount,
		DailyWakeLimit:   cfg.DailyWakeLimit,
		TodayWakeCount:   status.TodayWakeCount,
		DailyTokenBudget: cfg.DailyTokenBudget,
		TodayTokenUsage:  status.TodayTokenUsage,
		AutonomyPaused:   cfg.AutonomyPaused,
	})
	return status, nil
}

func (s *Service) todayTokenUsage(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string, from, to time.Time) (int64, error) {
	total, err := sqlkit.QueryScalar[int64](ctx, q, `
		SELECT coalesce(sum(
			CASE WHEN jsonb_typeof(ra.usage -> 'input_tokens') = 'number'
			     THEN (ra.usage ->> 'input_tokens')::bigint ELSE 0 END +
			CASE WHEN jsonb_typeof(ra.usage -> 'output_tokens') = 'number'
			     THEN (ra.usage ->> 'output_tokens')::bigint ELSE 0 END), 0)
		FROM run_attempts ra
		JOIN runs r ON r.workspace_id = ra.workspace_id AND r.id = ra.run_id
		WHERE ra.workspace_id = $1 AND r.agent_id = $2 AND ra.created_at >= $3 AND ra.created_at < $4`,
		workspaceID, agentID, from, to)
	if err != nil {
		return 0, unavailable()
	}
	return total, nil
}
