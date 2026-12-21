package bot

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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

func loadAgentGateRow(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string) (agentGateRow, bool, error) {
	var row agentGateRow
	err := q.QueryRow(ctx, `
		SELECT name, visibility, created_by::text, enabled, archived_at IS NOT NULL, deleted_at IS NOT NULL
		FROM agents
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, agentID).Scan(&row.Name, &row.Visibility, &row.CreatedBy, &row.Enabled, &row.Archived, &row.Deleted)
	if sqlkit.IsNotFound(err) {
		return agentGateRow{}, false, nil
	}
	if err != nil {
		return agentGateRow{}, false, unavailable()
	}
	return row, true, nil
}

// evaluateAutonomousGateTx checks executing-user eligibility, quiet hours, daily wake/token
// budgets, and cooldown interval while the caller holds the FOR UPDATE lock on agent_bots.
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
		lastWake, err := sqlkit.QueryScalar[*time.Time](ctx, tx, `
			SELECT max(coalesce(finished_at, scheduled_at))
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2
			  AND `+autonomousWakeupSQL+`
			  AND status IN ('queued', 'running', 'completed', 'silent', 'failed')`,
			cfg.WorkspaceID, cfg.AgentID)
		if err != nil {
			return out, unavailable()
		}
		if lastWake != nil {
			readyAt := lastWake.UTC().Add(time.Duration(cfg.MinWakeIntervalSeconds) * time.Second)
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
