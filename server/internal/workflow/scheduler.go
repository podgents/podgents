package workflow

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// StartScheduler runs the schedule scanner until the context ends. Only one scanner should be
// started per process; row locks make additional instances safe but unnecessary.
func (s *Service) StartScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = s.opts.SchedulerInterval
	}
	s.reconcileInterrupted(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.scanDue(ctx); err != nil {
				s.logger().Error("workflow_schedule_scan_failed", "error", err)
			}
			s.reconcileInterrupted(ctx)
		}
	}
}

type dueWorkflow struct {
	id, workspaceID, createdBy, botAgentID, name string
	trigger                                      Trigger
	steps                                        []Step
}

type launchItem struct {
	runID, workflowID, workspaceID string
}

// scanDue claims due recipes in one transaction. Row locks serialize multiple
// control-plane instances and the unique active-run index is the second guard.
func (s *Service) scanDue(ctx context.Context) error {
	now := s.now().UTC()
	var afterCommit []func()
	launch, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) ([]launchItem, error) {
		// A manual run needs a foreign-key KEY SHARE lock before its insert can
		// commit. Serialize scanners without blocking that lock on the unique-index race.
		items, err := sqlkit.QueryAll(ctx, tx, `
			SELECT id::text, workspace_id::text, trigger, steps, enabled, created_by::text,
			       coalesce(bot_agent_id::text, ''), name
			FROM workflows
			WHERE enabled AND deleted_at IS NULL AND archived_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM work_groups g
			                  WHERE g.id = workflows.work_group_id
			                    AND g.workspace_id = workflows.workspace_id
			                    AND g.archived_at IS NOT NULL)
			  AND next_run_at IS NOT NULL AND next_run_at <= $1
			ORDER BY next_run_at
			LIMIT 5
			FOR NO KEY UPDATE SKIP LOCKED`, func(r sqlkit.Scanner) (dueWorkflow, error) {
			var item dueWorkflow
			var raw, stepsRaw []byte
			var enabled bool
			if err := r.Scan(&item.id, &item.workspaceID, &raw, &stepsRaw, &enabled, &item.createdBy, &item.botAgentID, &item.name); err != nil {
				return dueWorkflow{}, err
			}
			if err := json.Unmarshal(raw, &item.trigger); err != nil {
				return dueWorkflow{}, err
			}
			item.steps, _ = decodeSteps(stepsRaw)
			return item, nil
		}, now)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			return nil, nil
		}

		// Batch active-run check across all claimed workflows in one query.
		workflowIDs := make([]string, len(items))
		for i, item := range items {
			workflowIDs[i] = item.id
		}
		activeIDs, err := sqlkit.QueryScalars[string](ctx, tx, `
			SELECT DISTINCT workflow_id::text
			FROM workflow_runs
			WHERE workflow_id = ANY($1::text[]::uuid[]) AND status IN ('queued', 'running')`, workflowIDs)
		if err != nil {
			return nil, err
		}
		activeSet := make(map[string]bool, len(activeIDs))
		for _, id := range activeIDs {
			activeSet[id] = true
		}

		// Gate locks survive savepoint release. Order only the claimed batch so
		// scanners lock bots consistently and each bot keeps its due order.
		if s.botHook != nil {
			slices.SortStableFunc(items, func(a, b dueWorkflow) int {
				return cmp.Or(cmp.Compare(a.workspaceID, b.workspaceID), cmp.Compare(a.botAgentID, b.botAgentID))
			})
		}
		out := make([]launchItem, 0, len(items))
		for _, item := range items {
			active := activeSet[item.id]
			next, err := NextRun(item.trigger, now)
			if err != nil {
				s.logger().Error("workflow_schedule_invalid", "workflow_id", item.id, "error", err)
				next = nil
			}
			runUser := item.createdBy
			if item.botAgentID != "" && s.botHook != nil && !active {
				prompt := firstStepInstruction(item.steps)
				if prompt == "" {
					prompt = item.name
				}
				effectiveUser, allowed, deferUntil, publish, gateErr := s.botHook.BeforeScheduledRoutine(ctx, tx, item.workspaceID, item.id, item.botAgentID, item.createdBy, prompt, now)
				if gateErr != nil {
					s.logger().Warn("workflow_bot_gate_failed", "workflow_id", item.id, "agent_id", item.botAgentID, "error", gateErr)
					continue
				}
				if publish != nil {
					afterCommit = append(afterCommit, publish)
				}
				if deferUntil != nil {
					// Cooldown active: keep enabled and retry once the bot's cooldown clears.
					if _, err := tx.Exec(ctx, `UPDATE workflows SET next_run_at = $2 WHERE id = $1`, item.id, deferUntil.UTC()); err != nil {
						return nil, err
					}
					continue
				}
				if !allowed {
					enabled := next != nil
					if _, err := tx.Exec(ctx, `UPDATE workflows SET next_run_at = $2, enabled = $3 WHERE id = $1`, item.id, next, enabled); err != nil {
						return nil, err
					}
					continue
				}
				if effectiveUser != "" {
					runUser = effectiveUser
				}
			}
			enabled := next != nil
			if _, err := tx.Exec(ctx, `UPDATE workflows SET next_run_at = $2, enabled = $3
				WHERE id = $1`, item.id, next, enabled); err != nil {
				return nil, err
			}
			if active {
				continue
			}
			runID, err := sqlkit.QueryScalar[string](ctx, tx, `
				INSERT INTO workflow_runs (workspace_id, workflow_id, status, trigger, created_by, definition_version, definition)
				SELECT $1, $2, 'queued', 'schedule', NULLIF($3,'')::uuid, w.version, `+workflowDefinitionJSON+`
				FROM workflows w WHERE w.id = $2
				ON CONFLICT (workflow_id) WHERE status IN ('queued', 'running') DO NOTHING
				RETURNING id::text`, item.workspaceID, item.id, runUser)
			if err != nil {
				if sqlkit.IsNotFound(err) {
					continue
				}
				return nil, err
			}
			if _, err := tx.Exec(ctx, `UPDATE workflows SET last_run_at = $2 WHERE id = $1`, item.id, now); err != nil {
				return nil, err
			}
			out = append(out, launchItem{runID: runID, workflowID: item.id, workspaceID: item.workspaceID})
		}
		return out, nil
	})
	if err != nil {
		return err
	}
	for _, publish := range afterCommit {
		publish()
	}
	for _, item := range launch {
		s.launchExecute(item.runID, item.workflowID, item.workspaceID)
	}
	return nil
}
