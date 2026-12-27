package topic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Handoff evaluates the topic's creation-time routing rules and dispatches work, automation,
// or an end decision. Repeated requests dedupe by dedupe_key.
func (s *Service) Handoff(ctx context.Context, workspaceID string, actor Actor, in HandoffInput, meta RequestMeta) (HandoffResult, error) {
	originUser, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return HandoffResult{}, err
	}
	if in.RequestedBy != "" {
		originUser = in.RequestedBy
	}
	if err := requireMember(ctx, s.pool, workspaceID, originUser); err != nil {
		return HandoffResult{}, err
	}
	if err := validateHandoffInput(actor, &in); err != nil {
		return HandoffResult{}, err
	}
	scopedDedupeKey := "agent:" + in.FromAgentID + ":" + in.DedupeKey

	snapshot, err := s.loadTopic(ctx, s.pool, workspaceID, in.TopicID, false)
	if err != nil {
		return HandoffResult{}, err
	}
	if snapshot.GroupID == "" {
		return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "topic_has_no_work_group"})
	}
	if in.SourceRunID != "" && in.AutomationRunID == "" {
		origin, err := s.automationRunForSource(ctx, workspaceID, snapshot.ID, in.SourceRunID)
		if err != nil {
			return HandoffResult{}, err
		}
		in.AutomationRunID = origin
	}
	if snapshot.Visibility == "private" {
		ok, err := isParticipant(ctx, s.pool, workspaceID, snapshot.ID, "user", originUser)
		if err != nil {
			return HandoffResult{}, err
		}
		if !ok {
			return HandoffResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "requester_not_participant"})
		}
	}
	if existing, found, err := s.existingHandoffDecision(ctx, s.pool, workspaceID, snapshot.ID, scopedDedupeKey, in); err != nil {
		return HandoffResult{}, err
	} else if found {
		if existing.Decision.Action == routing.ActionAutomation && in.AutomationRunID != "" {
			return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "automation_recursion"})
		}
		if existing.Decision.Action == routing.ActionAutomation && existing.Decision.WorkflowRunID == "" {
			return s.startDecisionAutomation(ctx, workspaceID, snapshot.ID, existing)
		}
		return existing, nil
	}

	judgeContext := ""
	for _, rule := range snapshot.GroupRoutingRules {
		if rule.When.Kind == routing.WhenJudge && in.Outcome == "" {
			judgeContext, err = s.routingContext(ctx, workspaceID, snapshot.ID, in.Note)
			if err != nil {
				return HandoffResult{}, err
			}
			break
		}
	}
	decision, err := routing.Decide(ctx, snapshot.GroupRoutingRules, routing.Input{
		Outcome: in.Outcome, Note: in.Note, ToAgentID: in.ToAgentID,
		Roster: snapshot.GroupRoster, JudgeContext: judgeContext,
	}, s.routingJudge)
	if err != nil {
		return HandoffResult{}, routing.APIError(err)
	}
	if decision.Action == routing.ActionAutomation && in.AutomationRunID != "" {
		return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "automation_recursion"})
	}

	type txOut struct {
		topic      topicRow
		result     HandoffResult
		message    messageResult
		dispatched bool
		replayed   bool
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		topic, err := s.loadTopic(ctx, tx, workspaceID, in.TopicID, true)
		if err != nil {
			return txOut{}, err
		}
		if topic.GroupID == "" {
			return txOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "topic_has_no_work_group"})
		}
		if existing, found, err := s.existingHandoffDecision(ctx, tx, workspaceID, topic.ID, scopedDedupeKey, in); err != nil {
			return txOut{}, err
		} else if found {
			return txOut{result: existing, replayed: true}, nil
		}
		round, target, err := s.verifyHandoffTx(ctx, tx, workspaceID, topic, originUser, in, decision)
		if err != nil {
			return txOut{}, err
		}
		decisionID, result, err := s.insertRoutingDecisionTx(ctx, tx, workspaceID, topic, round, originUser, scopedDedupeKey, in, decision)
		if err != nil {
			return txOut{}, err
		}
		if decision.Action == routing.ActionHandoff || decision.Action == routing.ActionChoose {
			handoffID := uuid.NewString()
			message, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
				AuthorKind: "system", AuthorID: "system", CausedBy: originUser,
				BodyFormat: "markdown", Body: in.Note, RoundID: round.ID, Trigger: false,
				Meta: handoffMeta(map[string]any{
					"type": "handoff", "handoff_id": handoffID, "decision_id": decisionID,
					"from_agent_id": in.FromAgentID, "to_agent_id": target,
					"rule_id": decision.RuleID, "outcome": decision.Outcome, "action": decision.Action,
				}, in.AutomationRunID),
			})
			if err != nil {
				return txOut{}, err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO topic_handoffs (
					id, workspace_id, topic_id, from_agent_id, to_agent_id, source_run_id,
					note, dedupe_key, created_by, message_id, decision_id
				) VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,$10,$11)`,
				handoffID, workspaceID, topic.ID, in.FromAgentID, target, in.SourceRunID,
				in.Note, scopedDedupeKey, originUser, message.Message.ID, decisionID); err != nil {
				return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if _, err := s.recordWorkItemTx(ctx, tx, topic, message.Round, target,
				[]string{TriggerGroupHandoff}, "handoff:"+handoffID, message.Message.ID, handoffID,
				message.Message.Sequence, originUser); err != nil {
				return txOut{}, err
			}
			work, _, err := s.workBySourceKey(ctx, tx, workspaceID, topic.ID, target, "handoff:"+handoffID)
			if err != nil {
				return txOut{}, err
			}
			result.HandoffID = handoffID
			result.MessageID = message.Message.ID
			result.WorkItem = &work
			if in.LinkAutomation != nil {
				if err := in.LinkAutomation(tx, topic.ID, work.ID, decisionID); err != nil {
					return txOut{}, err
				}
			}
			s.audit(ctx, tx, workspaceID, actor, "topic.handoff", "topic", topic.ID, map[string]any{
				"from_agent_id": in.FromAgentID, "to_agent_id": target, "handoff_id": handoffID,
				"decision_id": decisionID, "rule_id": decision.RuleID, "outcome": decision.Outcome,
			}, meta)
			return txOut{topic: topic, result: result, message: message, dispatched: true}, nil
		}
		if in.LinkAutomation != nil {
			if err := in.LinkAutomation(tx, topic.ID, "", decisionID); err != nil {
				return txOut{}, err
			}
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.handoff", "topic", topic.ID, map[string]any{
			"from_agent_id": in.FromAgentID, "decision_id": decisionID,
			"rule_id": decision.RuleID, "outcome": decision.Outcome, "action": decision.Action,
			"automation_id": decision.AutomationID,
		}, meta)
		return txOut{topic: topic, result: result}, nil
	})
	if err != nil {
		return HandoffResult{}, err
	}
	if committed.replayed {
		return committed.result, nil
	}
	if committed.dispatched {
		s.emitMessageEvents(ctx, committed.topic, committed.message, "", meta)
		s.emitSilenceIfNeeded(ctx, workspaceID, committed.topic.ID)
		if in.AutomationRunID == "" {
			s.notifyWorkflowEvent(ctx, workspaceID, committed.topic.ID, "handoff.created", "handoff:"+committed.result.HandoffID)
		}
		return committed.result, nil
	}
	if decision.Action == routing.ActionAutomation {
		return s.startDecisionAutomation(ctx, workspaceID, committed.topic.ID, committed.result)
	}
	return committed.result, nil
}

func validateHandoffInput(actor Actor, in *HandoffInput) error {
	if in.FromAgentID == "" && actor.Kind == "agent" {
		in.FromAgentID = actor.ID
	}
	in.FromAgentID = strings.TrimSpace(in.FromAgentID)
	in.ToAgentID = strings.TrimSpace(in.ToAgentID)
	in.Outcome = strings.TrimSpace(in.Outcome)
	in.Note = strings.TrimSpace(in.Note)
	if in.FromAgentID == "" {
		return invalid("from_agent_id", "from_agent_required")
	}
	if _, err := uuid.Parse(in.FromAgentID); err != nil {
		return invalid("from_agent_id", "invalid_uuid")
	}
	if in.ToAgentID != "" {
		if _, err := uuid.Parse(in.ToAgentID); err != nil {
			return invalid("to_agent_id", "invalid_uuid")
		}
		if in.FromAgentID == in.ToAgentID {
			return invalid("to_agent_id", "handoff_to_self")
		}
	}
	if actor.Kind == "agent" && actor.ID != in.FromAgentID {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "handoff_source_mismatch"})
	}
	if len([]rune(in.Outcome)) > 40 || hasControlChars(in.Outcome) {
		return invalid("outcome", "invalid_outcome")
	}
	if len([]rune(in.Note)) > 2000 {
		return invalid("note", "note_too_long")
	}
	return normalizeHandoffDedupeKey(in)
}

func (s *Service) verifyHandoffTx(ctx context.Context, tx pgx.Tx, workspaceID string, topic topicRow,
	originUser string, in HandoffInput, decision routing.Decision) (*Round, string, error) {
	if topic.Visibility == "private" {
		ok, err := isParticipant(ctx, tx, workspaceID, topic.ID, "user", originUser)
		if err != nil {
			return nil, "", err
		}
		if !ok {
			return nil, "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "requester_not_participant"})
		}
	}
	if fromOK, err := isParticipant(ctx, tx, workspaceID, topic.ID, "agent", in.FromAgentID); err != nil {
		return nil, "", err
	} else if !fromOK {
		return nil, "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_not_participant"})
	}
	target := ""
	if len(decision.AgentIDs) == 1 {
		target = decision.AgentIDs[0]
	}
	if decision.Action == routing.ActionHandoff || decision.Action == routing.ActionChoose {
		if target == "" {
			return nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "handoff_target_missing"})
		}
		if target == in.FromAgentID {
			return nil, "", invalid("to_agent_id", "handoff_to_self")
		}
		if !containsString(topic.GroupRoster, target) {
			return nil, "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "handoff_target_not_in_roster"})
		}
		if toOK, err := isParticipant(ctx, tx, workspaceID, topic.ID, "agent", target); err != nil {
			return nil, "", err
		} else if !toOK {
			return nil, "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_not_participant"})
		}
		brief, err := loadAgentBrief(ctx, tx, workspaceID, target)
		if err != nil {
			return nil, "", err
		}
		usable, err := s.canUse(ctx, tx, workspaceID, target, originUser, brief.CreatedBy == originUser)
		if err != nil {
			return nil, "", err
		}
		if !usable {
			return nil, "", v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": target})
		}
	}
	if in.SourceRunID != "" {
		found, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS(SELECT 1 FROM runs
				WHERE workspace_id = $1 AND id = $2 AND topic_id = $3 AND agent_id = $4)`,
			workspaceID, in.SourceRunID, topic.ID, in.FromAgentID)
		if err != nil {
			return nil, "", v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if !found {
			return nil, "", invalid("source_run_id", "source_run_mismatch")
		}
	}
	round, err := s.currentRound(ctx, tx, workspaceID, topic.ID)
	if err != nil {
		return nil, "", err
	}
	if round == nil {
		return nil, "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "round_unavailable"})
	}
	handoffs, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*) FROM topic_handoffs
		WHERE workspace_id = $1 AND topic_id = $2 AND created_at >= $3`,
		workspaceID, topic.ID, round.OpenedAt)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if handoffs >= maxHandoffsPerRound {
		return nil, "", v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "handoff_chain_limit", "limit": maxHandoffsPerRound,
		})
	}
	return round, target, nil
}

func (s *Service) insertRoutingDecisionTx(ctx context.Context, tx pgx.Tx, workspaceID string, topic topicRow,
	round *Round, originUser, scopedDedupeKey string, in HandoffInput, decision routing.Decision) (string, HandoffResult, error) {
	decisionID := uuid.NewString()
	reason := decision.Condition
	if reason == "" {
		reason = decision.DecidedBy
	}
	inputText := decision.InputText
	if inputText == "" {
		inputText = "{}"
	}
	createdAt, err := sqlkit.QueryScalar[time.Time](ctx, tx, `
		INSERT INTO topic_routing_decisions (
			id, workspace_id, topic_id, round_id, source_run_id, from_agent_id,
			rule_id, outcome, action, target_agent_ids, automation_id, decided_by, input_digest,
			input_text, reason, dedupe_key, created_by
		) VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10::text[]::uuid[],
			NULLIF($11,'')::uuid,$12,$13,$14::jsonb,$15,$16,$17)
		RETURNING created_at`,
		decisionID, workspaceID, topic.ID, round.ID, in.SourceRunID, in.FromAgentID,
		decision.RuleID, decision.Outcome, decision.Action, decision.AgentIDs,
		decision.AutomationID, decision.DecidedBy, decision.InputDigest, inputText, reason, scopedDedupeKey,
		originUser)
	if err != nil {
		return "", HandoffResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return decisionID, HandoffResult{Decision: RoutingDecision{
		ID: decisionID, TopicID: topic.ID, RoundID: round.ID, SourceRunID: in.SourceRunID,
		FromAgentID: in.FromAgentID, RuleID: decision.RuleID, Outcome: decision.Outcome,
		Action: decision.Action, TargetAgentIDs: decision.AgentIDs, AutomationID: decision.AutomationID,
		DecidedBy: decision.DecidedBy, InputDigest: decision.InputDigest, Reason: reason,
		CreatedAt: createdAt.UTC(),
	}}, nil
}

func handoffMeta(meta map[string]any, automationRunID string) map[string]any {
	if automationRunID != "" {
		meta["automation_run_id"] = automationRunID
	}
	return meta
}

func normalizeHandoffDedupeKey(in *HandoffInput) error {
	in.DedupeKey = strings.TrimSpace(in.DedupeKey)
	if in.DedupeKey == "" {
		if in.SourceRunID == "" && in.Outcome == "" && in.ToAgentID == "" {
			return invalid("dedupe_key", "dedupe_key_required")
		}
		seed := strings.Join([]string{in.SourceRunID, in.Outcome, in.ToAgentID}, "\x00")
		sum := sha256.Sum256([]byte(seed))
		in.DedupeKey = "auto:" + hex.EncodeToString(sum[:8])
	}
	if len(in.DedupeKey) > 160 || hasControlChars(in.DedupeKey) {
		return invalid("dedupe_key", "dedupe_key_required")
	}
	return nil
}
