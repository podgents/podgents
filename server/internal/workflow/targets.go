package workflow

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// validateAgents ensures single-agent steps reference an enabled agent the creator may use.
func (s *Service) validateAgents(ctx context.Context, workspaceID, userID string, steps []Step) error {
	ids := map[string]bool{}
	var walk func([]Step)
	walk = func(items []Step) {
		for _, step := range items {
			if (step.Kind == StepAgent || step.Kind == StepHandoff) && step.AgentID != "" {
				ids[step.AgentID] = true
			}
			walk(step.TrueSteps)
			walk(step.FalseSteps)
			walk(step.Body)
		}
	}
	walk(steps)
	if len(ids) == 0 {
		return nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	foundList, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT id::text FROM agents
		WHERE workspace_id = $1 AND id = ANY($2::text[]::uuid[]) AND kind = 'standard' AND deleted_at IS NULL AND enabled
		  AND (visibility = 'public' OR created_by = $3)`, workspaceID, list, userID)
	if err != nil {
		return unavailable()
	}
	found := make(map[string]bool, len(foundList))
	for _, id := range foundList {
		found[id] = true
	}
	for id := range ids {
		if !found[id] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "steps", "reason": "agent_unavailable", "agent_id": id,
			})
		}
	}
	return nil
}

// validateGroupTargets keeps fixed agent steps and handoff choices inside the
// group roster captured by the recipe. Rule-driven steps are checked at runtime.
func (s *Service) validateGroupTargets(ctx context.Context, workspaceID, groupID string, steps []Step) error {
	roster, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT gm.agent_id::text
		FROM work_group_members gm
		JOIN agents a ON a.id = gm.agent_id AND a.workspace_id = gm.workspace_id AND a.deleted_at IS NULL
		WHERE gm.workspace_id = $1 AND gm.group_id = $2`, workspaceID, groupID)
	if err != nil {
		return unavailable()
	}
	member := make(map[string]bool, len(roster))
	for _, agentID := range roster {
		member[agentID] = true
	}
	var walk func([]Step) error
	walk = func(items []Step) error {
		for _, step := range items {
			fixed := (step.Kind == StepAgent && (step.Target == TargetFixed ||
				(step.Target == TargetRule && step.AgentID != ""))) ||
				(step.Kind == StepHandoff && step.AgentID != "")
			if fixed && !member[step.AgentID] {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "steps", "reason": "handoff_target_not_in_roster", "agent_id": step.AgentID,
				})
			}
			if err := walk(step.TrueSteps); err != nil {
				return err
			}
			if err := walk(step.FalseSteps); err != nil {
				return err
			}
			if err := walk(step.Body); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(steps)
}

// validateBotAndTarget checks optional bot binding, target topic visibility, and slot membership.
func (s *Service) validateBotAndTarget(ctx context.Context, workspaceID, userID string, in *Write) (bool, error) {
	in.BotAgentID = strings.TrimSpace(in.BotAgentID)
	in.TargetTopicID = strings.TrimSpace(in.TargetTopicID)
	in.SlotID = strings.TrimSpace(in.SlotID)
	if len(in.SlotID) > 64 {
		return false, invalid("slot_id", "too_long")
	}
	if in.BotAgentID != "" {
		if in.WorkGroupID != "" {
			return false, invalid("bot_agent_id", "conflicts_with_work_group")
		}
		if _, err := uuid.Parse(in.BotAgentID); err != nil {
			return false, invalid("bot_agent_id", "invalid_uuid")
		}
		var botEnabled bool
		var homeTopicID string
		var poolRaw []byte
		err := s.pool.QueryRow(ctx, `
			SELECT coalesce(b.enabled, false), coalesce(b.home_topic_id::text, ''), a.runtime_pool
			FROM agents a
			LEFT JOIN agent_bots b ON b.workspace_id = a.workspace_id AND b.agent_id = a.id
			WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL AND a.archived_at IS NULL AND a.enabled
			  AND (a.visibility = 'public' OR a.created_by = $3)`,
			workspaceID, in.BotAgentID, userID).Scan(&botEnabled, &homeTopicID, &poolRaw)
		if sqlkit.IsNotFound(err) {
			return false, invalid("bot_agent_id", "agent_unavailable")
		}
		if err != nil {
			return false, unavailable()
		}
		if !botEnabled || homeTopicID == "" {
			return false, conflict("bot_disabled")
		}
		if in.TargetTopicID == "" {
			in.TargetTopicID = homeTopicID
		}
		if in.SlotID != "" && !slotExistsInPoolJSON(poolRaw, in.SlotID) {
			return false, invalid("slot_id", "unknown_slot")
		}
	}
	if in.TargetTopicID != "" {
		if _, err := uuid.Parse(in.TargetTopicID); err != nil {
			return false, invalid("target_topic_id", "invalid_uuid")
		}
		visible, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
			SELECT (t.visibility = 'public' OR EXISTS (
				SELECT 1 FROM topic_participants tp
				WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
				  AND tp.participant_kind = 'user' AND tp.participant_id = $3 AND tp.removed_at IS NULL
			))
			FROM topics t
			WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
			workspaceID, in.TargetTopicID, userID)
		if sqlkit.IsNotFound(err) || (err == nil && !visible) {
			return false, invalid("target_topic_id", "topic_unavailable")
		}
		if err != nil {
			return false, unavailable()
		}
	}
	if in.SilentOnNoReply != nil {
		return *in.SilentOnNoReply, nil
	}
	return in.BotAgentID != "", nil
}

func slotExistsInPoolJSON(raw []byte, slotID string) bool {
	var parsed struct {
		Slots []struct {
			ID string `json:"id"`
		} `json:"slots"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &parsed)
	}
	if len(parsed.Slots) == 0 {
		return slotID == "slot-1"
	}
	for _, slot := range parsed.Slots {
		if slot.ID == slotID {
			return true
		}
	}
	return false
}
