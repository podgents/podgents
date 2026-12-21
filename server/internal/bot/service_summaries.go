package bot

import (
	"context"
	"time"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// LoadAgentSummaries implements agent.BotSummaryLoader and batch-loads lightweight Bot summaries
// for rendered agents with constant query count (zero N+1).
func (s *Service) LoadAgentSummaries(ctx context.Context, workspaceID string, items []agent.Agent) (map[string]agent.BotSummary, error) {
	out := make(map[string]agent.BotSummary)
	if len(items) == 0 {
		return out, nil
	}
	agentIDs := make([]string, 0, len(items))
	byID := make(map[string]agent.Agent, len(items))
	for _, item := range items {
		agentIDs = append(agentIDs, item.ID)
		byID[item.ID] = item
	}

	type metaRow struct {
		agentID          string
		enabled          bool
		paused           bool
		homeTopicID      string
		quietHours       QuietHours
		dailyWakeLimit   int
		dailyTokenBudget int64
		nextHeartbeat    *time.Time
	}
	bots, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT agent_id::text, enabled, autonomy_paused, coalesce(home_topic_id::text, ''),
		       quiet_hours, daily_wake_limit, daily_token_budget, next_heartbeat_at
		FROM agent_bots
		WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])`,
		func(sc sqlkit.Scanner) (metaRow, error) {
			var m metaRow
			var qhRaw []byte
			if err := sc.Scan(&m.agentID, &m.enabled, &m.paused, &m.homeTopicID,
				&qhRaw, &m.dailyWakeLimit, &m.dailyTokenBudget, &m.nextHeartbeat); err != nil {
				return metaRow{}, err
			}
			m.quietHours = decodeQuietHours(qhRaw)
			m.nextHeartbeat = utcPtr(m.nextHeartbeat)
			return m, nil
		}, workspaceID, agentIDs)
	if err != nil {
		return nil, unavailable()
	}
	if len(bots) == 0 {
		return out, nil
	}

	enabledIDs := make([]string, 0, len(bots))
	budgetIDs := make([]string, 0)
	for _, m := range bots {
		if m.enabled {
			enabledIDs = append(enabledIDs, m.agentID)
			if m.dailyTokenBudget > 0 {
				budgetIDs = append(budgetIDs, m.agentID)
			}
		}
	}

	now := s.now().UTC()
	workingMap := map[string]bool{}
	queuedMap := map[string]bool{}
	approvalsMap := map[string]int{}
	takeoversMap := map[string]int{}
	nextFollowupMap := map[string]*time.Time{}
	nextRoutineMap := map[string]*time.Time{}
	wakeCountMap := map[string]int{}
	tokenUsageMap := map[string]int64{}

	if len(enabledIDs) > 0 {
		type runFlags struct{ working, queued bool }
		runMap, err := sqlkit.QueryMap(ctx, s.pool, `
			SELECT agent_id::text,
			       bool_or(state IN ('leased', 'running')),
			       bool_or(state IN ('queued', 'waiting'))
			FROM runs
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND state IN ('queued', 'leased', 'running', 'waiting')
			GROUP BY agent_id`,
			func(sc sqlkit.Scanner) (string, runFlags, error) {
				var id string
				var f runFlags
				err := sc.Scan(&id, &f.working, &f.queued)
				return id, f, err
			}, workspaceID, enabledIDs)
		if err != nil {
			return nil, unavailable()
		}
		for id, f := range runMap {
			workingMap[id] = f.working
			if f.queued {
				queuedMap[id] = true
			}
		}

		pendingWorkIDs, err := sqlkit.QueryScalars[string](ctx, s.pool, `
			SELECT DISTINCT agent_id::text
			FROM topic_work_items
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[]) AND state = 'pending'`,
			workspaceID, enabledIDs)
		if err != nil {
			return nil, unavailable()
		}
		for _, id := range pendingWorkIDs {
			queuedMap[id] = true
		}

		scanIDCount := func(sc sqlkit.Scanner) (string, int, error) {
			var id string
			var cnt int
			err := sc.Scan(&id, &cnt)
			return id, cnt, err
		}
		if approvalsMap, err = sqlkit.QueryMap(ctx, s.pool, `
			SELECT agent_id::text, count(*)::int
			FROM operation_journal
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND state = 'requested' AND expires_at > $3
			GROUP BY agent_id`, scanIDCount, workspaceID, enabledIDs, now); err != nil {
			return nil, unavailable()
		}
		if takeoversMap, err = sqlkit.QueryMap(ctx, s.pool, `
			SELECT agent_id::text, count(*)::int
			FROM agent_bot_takeovers
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND status IN ('pending', 'in_control') AND expires_at > $3
			GROUP BY agent_id`, scanIDCount, workspaceID, enabledIDs, now); err != nil {
			return nil, unavailable()
		}

		type wakeupMeta struct {
			queued bool
			next   *time.Time
		}
		wkMeta, err := sqlkit.QueryMap(ctx, s.pool, `
			SELECT agent_id::text,
			       bool_or(status = 'queued'),
			       min(scheduled_at) FILTER (WHERE status = 'scheduled')
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND status IN ('scheduled', 'queued')
			GROUP BY agent_id`,
			func(sc sqlkit.Scanner) (string, wakeupMeta, error) {
				var id string
				var wm wakeupMeta
				err := sc.Scan(&id, &wm.queued, &wm.next)
				return id, wm, err
			}, workspaceID, enabledIDs)
		if err != nil {
			return nil, unavailable()
		}
		for id, wm := range wkMeta {
			if wm.queued {
				queuedMap[id] = true
			}
			nextFollowupMap[id] = utcPtr(wm.next)
		}

		if nextRoutineMap, err = sqlkit.QueryMap(ctx, s.pool, `
			SELECT bot_agent_id::text, min(next_run_at)
			FROM workflows
			WHERE workspace_id = $1 AND bot_agent_id = ANY($2::uuid[])
			  AND enabled AND deleted_at IS NULL AND archived_at IS NULL AND next_run_at IS NOT NULL
			GROUP BY bot_agent_id`,
			func(sc sqlkit.Scanner) (string, *time.Time, error) {
				var id string
				var next *time.Time
				err := sc.Scan(&id, &next)
				return id, utcPtr(next), err
			}, workspaceID, enabledIDs); err != nil {
			return nil, unavailable()
		}

		var minStart, maxEnd time.Time
		dayBounds := make(map[string][2]time.Time, len(enabledIDs))
		for _, m := range bots {
			if !m.enabled {
				continue
			}
			st, en := DayWindow(m.quietHours.Timezone, now)
			dayBounds[m.agentID] = [2]time.Time{st, en}
			if minStart.IsZero() || st.Before(minStart) {
				minStart = st
			}
			if maxEnd.IsZero() || en.After(maxEnd) {
				maxEnd = en
			}
		}

		type wakeRow struct {
			id    string
			sched time.Time
			fin   *time.Time
		}
		bwItems, err := sqlkit.QueryAll(ctx, s.pool, `
			SELECT agent_id::text, scheduled_at, finished_at
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND `+autonomousWakeupSQL+`
			  AND status IN ('queued', 'running', 'completed', 'silent', 'failed')
			  AND ((scheduled_at >= $3 AND scheduled_at < $4)
			       OR (finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4))`,
			func(sc sqlkit.Scanner) (wakeRow, error) {
				var r wakeRow
				err := sc.Scan(&r.id, &r.sched, &r.fin)
				return r, err
			}, workspaceID, enabledIDs, minStart, maxEnd)
		if err != nil {
			return nil, unavailable()
		}
		for _, r := range bwItems {
			bounds := dayBounds[r.id]
			schedUTC := r.sched.UTC()
			inDay := !schedUTC.Before(bounds[0]) && schedUTC.Before(bounds[1])
			if !inDay && r.fin != nil {
				finUTC := r.fin.UTC()
				inDay = !finUTC.Before(bounds[0]) && finUTC.Before(bounds[1])
			}
			if inDay {
				wakeCountMap[r.id]++
			}
		}

		if len(budgetIDs) > 0 {
			type tokRow struct {
				id        string
				createdAt time.Time
				tokens    int64
			}
			tkItems, err := sqlkit.QueryAll(ctx, s.pool, `
				SELECT r.agent_id::text, ra.created_at,
				       CASE WHEN jsonb_typeof(ra.usage -> 'input_tokens') = 'number'
				            THEN (ra.usage ->> 'input_tokens')::bigint ELSE 0 END +
				       CASE WHEN jsonb_typeof(ra.usage -> 'output_tokens') = 'number'
				            THEN (ra.usage ->> 'output_tokens')::bigint ELSE 0 END
				FROM run_attempts ra
				JOIN runs r ON r.workspace_id = ra.workspace_id AND r.id = ra.run_id
				WHERE ra.workspace_id = $1 AND r.agent_id = ANY($2::uuid[])
				  AND ra.created_at >= $3 AND ra.created_at < $4`,
				func(sc sqlkit.Scanner) (tokRow, error) {
					var r tokRow
					err := sc.Scan(&r.id, &r.createdAt, &r.tokens)
					return r, err
				}, workspaceID, budgetIDs, minStart, maxEnd)
			if err != nil {
				return nil, unavailable()
			}
			for _, r := range tkItems {
				bounds := dayBounds[r.id]
				c := r.createdAt.UTC()
				if !c.Before(bounds[0]) && c.Before(bounds[1]) {
					tokenUsageMap[r.id] += r.tokens
				}
			}
		}
	}

	for _, m := range bots {
		item := byID[m.agentID]
		var nextWake *time.Time
		if m.enabled && !m.paused {
			nextWake = earliestTime(nextFollowupMap[m.agentID], nextRoutineMap[m.agentID], m.nextHeartbeat)
		}
		out[m.agentID] = agent.BotSummary{
			Enabled:        m.enabled,
			AutonomyPaused: m.paused,
			HomeTopicID:    m.homeTopicID,
			NextWakeAt:     nextWake,
			State: DeriveState(StateFacts{
				AgentEnabled:     item.Enabled,
				AgentArchived:    item.ArchivedAt != nil,
				BotEnabled:       m.enabled,
				Offline:          IsAgentOffline(item),
				Working:          workingMap[m.agentID],
				Queued:           queuedMap[m.agentID],
				PendingApprovals: approvalsMap[m.agentID],
				PendingTakeovers: takeoversMap[m.agentID],
				DailyWakeLimit:   m.dailyWakeLimit,
				TodayWakeCount:   wakeCountMap[m.agentID],
				DailyTokenBudget: m.dailyTokenBudget,
				TodayTokenUsage:  tokenUsageMap[m.agentID],
				AutonomyPaused:   m.paused,
			}),
		}
	}
	return out, nil
}
