package topic

import (
	"context"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) startDecisionAutomation(ctx context.Context, workspaceID, topicID string, result HandoffResult) (HandoffResult, error) {
	if s.workflowEvents == nil {
		return result, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "automation_unavailable"})
	}
	runID, err := s.workflowEvents.StartAutomation(ctx, workspaceID, topicID,
		result.Decision.AutomationID, result.Decision.ID)
	if err != nil {
		return result, err
	}
	result.Decision.WorkflowRunID = runID
	return result, nil
}

// automationRunForSource resolves the workflow origin behind an agent handoff to prevent recursion.
func (s *Service) automationRunForSource(ctx context.Context, workspaceID, topicID, sourceRunID string) (string, error) {
	var trigger, messageID, handoffID string
	err := s.pool.QueryRow(ctx, `
		SELECT r.trigger, coalesce(w.trigger_message_id::text, ''), coalesce(w.trigger_handoff_id::text, '')
		FROM runs r
		JOIN topic_work_items w ON w.id = r.work_item_id
		WHERE r.workspace_id = $1 AND r.id = $2 AND r.topic_id = $3`,
		workspaceID, sourceRunID, topicID).Scan(&trigger, &messageID, &handoffID)
	if sqlkit.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if trigger == TriggerAutomation {
		if messageID != "" {
			if origin, err := sqlkit.QueryScalar[string](ctx, s.pool, `
				SELECT coalesce(meta->>'automation_run_id', '')
				FROM topic_messages WHERE workspace_id = $1 AND id = $2`,
				workspaceID, messageID); err == nil && origin != "" {
				return origin, nil
			}
		}
		return "run:" + sourceRunID, nil
	}
	if handoffID != "" {
		origin, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT coalesce(m.meta->>'automation_run_id', '')
			FROM topic_handoffs h
			JOIN topic_messages m ON m.id = h.message_id AND m.workspace_id = h.workspace_id
			WHERE h.workspace_id = $1 AND h.id = $2`,
			workspaceID, handoffID)
		return origin, nil
	}
	return "", nil
}

// existingHandoffDecision returns a previously recorded decision for dedupeKey and rejects conflicting reuses.
func (s *Service) existingHandoffDecision(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, dedupeKey string, in HandoffInput) (HandoffResult, bool, error) {
	decision, found, err := scanRoutingDecision(q.QueryRow(ctx, `
		SELECT id::text, topic_id::text, coalesce(round_id::text, ''),
		       coalesce(source_run_id::text, ''), from_agent_id::text, rule_id, outcome, action,
		       target_agent_ids::text[], coalesce(automation_id::text, ''),
		       coalesce(workflow_run_id::text, ''), decided_by, input_digest, reason, created_at
		FROM topic_routing_decisions
		WHERE workspace_id = $1 AND topic_id = $2 AND dedupe_key = $3`,
		workspaceID, topicID, dedupeKey))
	if err != nil || !found {
		return HandoffResult{}, found, err
	}
	if in.Outcome != "" && decision.Outcome != "" && !strings.EqualFold(in.Outcome, decision.Outcome) {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "handoff_dedupe_key_reused_with_different_outcome",
		})
	}
	if in.ToAgentID != "" && len(decision.TargetAgentIDs) == 1 && in.ToAgentID != decision.TargetAgentIDs[0] {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "handoff_dedupe_key_reused_with_different_target",
		})
	}
	result := HandoffResult{Decision: decision}
	if decision.Action == routing.ActionEnd || len(decision.TargetAgentIDs) != 1 {
		return result, true, nil
	}
	target := decision.TargetAgentIDs[0]
	var handoffID, messageID string
	err = q.QueryRow(ctx, `
		SELECT id::text, coalesce(message_id::text, '') FROM topic_handoffs
		WHERE workspace_id = $1 AND topic_id = $2 AND decision_id = $3
		ORDER BY created_at DESC LIMIT 1`, workspaceID, topicID, decision.ID).Scan(&handoffID, &messageID)
	if sqlkit.IsNotFound(err) {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "handoff_missing"})
	}
	if err != nil {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	work, found, err := s.workBySourceKey(ctx, q, workspaceID, topicID, target, "handoff:"+handoffID)
	if err != nil {
		return HandoffResult{}, false, err
	}
	if !found {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "handoff_work_missing"})
	}
	result.HandoffID, result.MessageID, result.WorkItem = handoffID, messageID, &work
	return result, true, nil
}

func scanRoutingDecision(row sqlkit.Scanner) (RoutingDecision, bool, error) {
	var item RoutingDecision
	err := row.Scan(&item.ID, &item.TopicID, &item.RoundID, &item.SourceRunID, &item.FromAgentID,
		&item.RuleID, &item.Outcome, &item.Action, &item.TargetAgentIDs, &item.AutomationID,
		&item.WorkflowRunID, &item.DecidedBy, &item.InputDigest, &item.Reason, &item.CreatedAt)
	if sqlkit.IsNotFound(err) {
		return RoutingDecision{}, false, nil
	}
	if err != nil {
		return RoutingDecision{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if item.TargetAgentIDs == nil {
		item.TargetAgentIDs = []string{}
	}
	return item, true, nil
}

// routingContext builds bounded context text (handoff note + latest messages) for judge rules.
func (s *Service) routingContext(ctx context.Context, workspaceID, topicID, note string) (string, error) {
	parts, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT body FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND withdrawn_at IS NULL
		ORDER BY sequence DESC LIMIT 20`, workspaceID, topicID)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for left, right := 0, len(parts)-1; left < right; left, right = left+1, right-1 {
		parts[left], parts[right] = parts[right], parts[left]
	}
	text := "交接说明：\n" + note + "\n\n最近消息：\n" + strings.Join(parts, "\n---\n")
	return truncateWithEllipsis(text, 12000), nil
}

// routingJudge asks the helper model for a yes/no routing decision.
func (s *Service) routingJudge(ctx context.Context, condition, contextText string) (bool, error) {
	if s.titles == nil || !s.titles.Enabled() {
		return false, routing.ErrUndetermined
	}
	timeout := s.titleTimeout
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	judgeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	answer, err := s.titles.GenerateText(judgeCtx,
		"You decide a natural-language routing condition for a work group. Answer with exactly one word: YES or NO. Use only the supplied context.",
		"Condition:\n"+condition+"\n\nContext:\n"+contextText)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "yes", "true", "是":
		return true, nil
	case "no", "false", "否":
		return false, nil
	}
	return false, routing.ErrUndetermined
}
