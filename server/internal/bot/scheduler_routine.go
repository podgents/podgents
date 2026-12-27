package bot

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// BeforeScheduledRoutine evaluates Bot autonomous guardrails before a scheduled workflow bound
// to a Bot fires, executing under the workflow creator's own grants.
func (s *Service) BeforeScheduledRoutine(
	ctx context.Context, parent pgx.Tx,
	workspaceID, workflowID, agentID, originUserID, prompt string,
	now time.Time,
) (effectiveUserID string, allowed bool, deferUntil *time.Time, afterCommit func(), err error) {
	var emitted *Wakeup
	var budgetGate *gateOutcome
	// A savepoint isolates a failed gate without borrowing another connection.
	err = sqlkit.WithTx(ctx, parent, func(tx pgx.Tx) error {
		cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil || !found || !cfg.Enabled || cfg.AutonomyPaused {
			return err
		}
		ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
		if err != nil || !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
			return err
		}
		effectiveOrigin := nonEmpty(originUserID, cfg.DelegatedBy)
		ts := now.UTC()
		gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, effectiveOrigin, false, ts)
		if err != nil {
			return err
		}
		if gate.DeferUntil != nil {
			deferUntil = gate.DeferUntil
			return nil
		}
		if !gate.Allowed {
			w, err := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID:   workspaceID,
				AgentID:       agentID,
				Source:        SourceRoutine,
				SourceID:      workflowID,
				CreatedByKind: "system",
				CreatedByID:   "workflow",
				OriginUserID:  effectiveOrigin,
				Prompt:        strings.TrimSpace(prompt),
				SlotID:        cfg.WakeSlotID,
				ScheduledAt:   ts,
				Status:        gate.Status,
				Reason:        gate.Reason,
				CreatedAt:     ts,
				FinishedAt:    &ts,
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
		effectiveUserID = effectiveOrigin
		allowed = true
		return nil
	})
	if err != nil {
		return "", false, nil, nil, err
	}
	if emitted != nil {
		afterCommit = func() {
			s.emitWakeupUpdated(ctx, workspaceID, systemSource(), *emitted, RequestMeta{})
			if budgetGate != nil {
				s.notifyBudgetReached(ctx, workspaceID, agentID, *budgetGate)
			}
		}
	}
	return effectiveUserID, allowed, deferUntil, afterCommit, nil
}

// ResolveRoutineSlot returns the explicit workflow slot override when set, otherwise the bot's wake_slot_id.
func (s *Service) ResolveRoutineSlot(ctx context.Context, workspaceID, agentID, workflowSlotID string) string {
	if trimmed := strings.TrimSpace(workflowSlotID); trimmed != "" {
		return trimmed
	}
	slotID, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT wake_slot_id FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID)
	return strings.TrimSpace(slotID)
}

// EnqueueSilentRoutineWork atomically creates a silent automation work item and its queued
// agent_bot_wakeups row in one transaction.
func (s *Service) EnqueueSilentRoutineWork(
	ctx context.Context,
	workspaceID, topicID, agentID, originUserID, sourceEventKey, workflowID, prompt, slotID string, link topic.AutomationLink,
) (topic.WorkItem, error) {
	now := s.now().UTC()
	var emitted *Wakeup
	work, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (topic.WorkItem, error) {
		effectiveSlot := strings.TrimSpace(slotID)
		if effectiveSlot == "" {
			raw, _ := sqlkit.QueryScalar[string](ctx, tx, `
				SELECT wake_slot_id FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
				workspaceID, agentID)
			effectiveSlot = strings.TrimSpace(raw)
		}
		work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, topicID, agentID, originUserID, sourceEventKey, []string{topic.TriggerAutomation})
		if err != nil {
			return topic.WorkItem{}, err
		}
		if err := link(tx, topicID, work.ID, ""); err != nil {
			return topic.WorkItem{}, err
		}
		w, err := insertWakeupTx(ctx, tx, wakeupInsert{
			WorkspaceID:            workspaceID,
			AgentID:                agentID,
			Source:                 SourceRoutine,
			SourceID:               workflowID,
			CreatedByKind:          "system",
			CreatedByID:            "workflow",
			OriginUserID:           originUserID,
			Prompt:                 strings.TrimSpace(prompt),
			SlotID:                 effectiveSlot,
			ScheduledAt:            now,
			Status:                 WakeupQueued,
			WorkItemID:             work.ID,
			CreatedAt:              now,
			IgnoreWorkItemConflict: true,
		})
		if err == nil {
			emitted = &w
		} else if !sqlkit.IsNotFound(err) {
			return topic.WorkItem{}, internalErr()
		}
		return work, nil
	})
	if err != nil {
		return topic.WorkItem{}, err
	}
	if emitted != nil {
		s.emitWakeupUpdated(ctx, workspaceID, systemSource(), *emitted, RequestMeta{})
	}
	return work, nil
}

// RecordRoutineWakeup writes a queued routine wakeup entry tied to a workflow step's work item,
// ignoring duplicate inserts when the same work item is recorded again during a retry.
func (s *Service) RecordRoutineWakeup(ctx context.Context, workspaceID, agentID, originUserID, workflowID, prompt, slotID, workItemID string) error {
	now := s.now().UTC()
	effectiveSlot := s.ResolveRoutineSlot(ctx, workspaceID, agentID, slotID)
	w, err := insertWakeupTx(ctx, s.pool, wakeupInsert{
		WorkspaceID:            workspaceID,
		AgentID:                agentID,
		Source:                 SourceRoutine,
		SourceID:               workflowID,
		CreatedByKind:          "system",
		CreatedByID:            "workflow",
		OriginUserID:           originUserID,
		Prompt:                 strings.TrimSpace(prompt),
		SlotID:                 effectiveSlot,
		ScheduledAt:            now,
		Status:                 WakeupQueued,
		WorkItemID:             workItemID,
		CreatedAt:              now,
		IgnoreWorkItemConflict: true,
	})
	if sqlkit.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	s.emitWakeupUpdated(ctx, workspaceID, systemSource(), w, RequestMeta{})
	return nil
}
