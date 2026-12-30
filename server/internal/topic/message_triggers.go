package topic

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) processedWatermarks(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string, agentIDs []string) (map[string]int64, error) {
	ids := sqlkit.UniqueNonEmpty(agentIDs)
	if len(ids) == 0 {
		return map[string]int64{}, nil
	}
	out, err := sqlkit.QueryMap(ctx, q, `
		SELECT agent_id::text, last_processed_sequence FROM topic_agent_state
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = ANY($3::uuid[])`,
		func(sc sqlkit.Scanner) (string, int64, error) {
			var agentID string
			var wm int64
			err := sc.Scan(&agentID, &wm)
			return agentID, wm, err
		}, workspaceID, topicID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// recordTriggersTx computes trigger candidates and inserts or merges work items for one message.
func (s *Service) recordTriggersTx(ctx context.Context, tx pgx.Tx, topic topicRow, msg Message, round Round) ([]targetHit, error) {
	if (topic.ParentTopicID != "" && topic.StartedAt == nil) || round.State != "open" || msg.AuthorKind == "system" {
		return nil, nil
	}
	participants, err := s.activeAgentParticipants(ctx, tx, topic.WorkspaceID, topic.ID)
	if err != nil || len(participants) == 0 {
		return nil, err
	}
	originUser := msg.CausedBy
	if originUser == "" && msg.AuthorKind == "user" {
		originUser = msg.AuthorID
	}
	if _, err := uuid.Parse(originUser); err != nil {
		return nil, nil
	}
	agents := make(map[string]participantAgent, len(participants))
	for _, p := range participants {
		agents[p.ID] = p
	}
	automation := false
	if msg.Meta != nil {
		_, automation = msg.Meta["automation_run_id"].(string)
	}

	hits := map[string]map[string]bool{}
	addHit := func(agentID, trigger string) {
		if agentID == "" || (msg.AuthorKind == "agent" && msg.AuthorID == agentID) {
			return
		}
		if hits[agentID] == nil {
			hits[agentID] = map[string]bool{}
		}
		hits[agentID][trigger] = true
	}
	usable := func(agentID string) (bool, error) {
		p, ok := agents[agentID]
		if !ok {
			return false, nil
		}
		return s.canUse(ctx, tx, topic.WorkspaceID, agentID, originUser, p.CreatedBy == originUser)
	}

	if !automation && msg.Sequence == 1 && topic.GroupFirstHandlerID != "" && containsString(topic.GroupRoster, topic.GroupFirstHandlerID) {
		if ok, err := usable(topic.GroupFirstHandlerID); err != nil {
			return nil, err
		} else if ok {
			addHit(topic.GroupFirstHandlerID, TriggerGroupFirst)
		}
	}

	agentMentioned := false
	for _, mention := range msg.Mentions {
		if _, ok := agents[mention]; !ok {
			continue
		}
		agentMentioned = true
		ok, err := usable(mention)
		if err != nil {
			return nil, err
		}
		if ok {
			if automation {
				addHit(mention, TriggerAutomation)
			} else {
				addHit(mention, TriggerMention)
			}
		}
	}

	if (topic.Kind == KindBotHome || topic.Kind == KindProjectTask ||
		(topic.Kind == KindProjectLead && topic.Status != "done" && topic.Status != "cancelled")) &&
		!automation && msg.AuthorKind == "user" && !agentMentioned &&
		topic.OwnerKind == "agent" && topic.OwnerID != "" {
		if _, ok := agents[topic.OwnerID]; ok {
			if canRun, err := usable(topic.OwnerID); err != nil {
				return nil, err
			} else if canRun {
				addHit(topic.OwnerID, TriggerDirect)
			}
		}
	}

	directModelAutoTriggered := false
	if topic.DirectModelAgentID != "" && !automation && msg.AuthorKind == "user" && !agentMentioned && len(participants) == 1 {
		if _, ok := agents[topic.DirectModelAgentID]; ok {
			if canRun, err := usable(topic.DirectModelAgentID); err != nil {
				return nil, err
			} else if canRun {
				addHit(topic.DirectModelAgentID, TriggerDirect)
				directModelAutoTriggered = true
			}
		}
	}

	if topic.Mode == "free" && !automation && !directModelAutoTriggered {
		candidateIDs := make([]string, 0, len(participants))
		for _, p := range participants {
			if !(msg.AuthorKind == "agent" && msg.AuthorID == p.ID) {
				candidateIDs = append(candidateIDs, p.ID)
			}
		}
		watermarks, err := s.processedWatermarks(ctx, tx, topic.WorkspaceID, topic.ID, candidateIDs)
		if err != nil {
			return nil, err
		}
		for _, agentID := range candidateIDs {
			if watermarks[agentID] >= msg.Sequence {
				continue
			}
			if ok, err := usable(agentID); err != nil {
				return nil, err
			} else if ok {
				addHit(agentID, TriggerFree)
			}
		}
	}

	sourceKey := "message:" + msg.ID
	targets := make([]targetHit, 0, len(hits))
	for agentID, triggerSet := range hits {
		triggers := make([]string, 0, len(triggerSet))
		for trigger := range triggerSet {
			triggers = append(triggers, trigger)
		}
		sort.Strings(triggers)
		created, err := s.recordWorkItemTx(ctx, tx, topic, round, agentID, triggers, sourceKey,
			msg.ID, "", msg.Sequence, originUser)
		if err != nil {
			return nil, err
		}
		targets = append(targets, targetHit{AgentID: agentID, Triggers: triggers, Created: created})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].AgentID < targets[j].AgentID })
	return targets, nil
}

func (s *Service) recordWorkItemTx(ctx context.Context, tx pgx.Tx, topic topicRow, round Round,
	agentID string, triggers []string, sourceKey, triggerMessageID, triggerHandoffID string,
	watermark int64, originUserID string) (bool, error) {
	if topic.ParentTopicID != "" && topic.StartedAt == nil {
		return false, nil
	}
	if _, err := uuid.Parse(agentID); err != nil {
		return false, invalid("agent_id", "invalid_uuid")
	}
	_, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO topic_work_items (
			workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
			trigger_message_id, trigger_handoff_id, input_watermark, origin_user_id, state
		) VALUES ($1,$2,$3,$4,$5,$6::text[],NULLIF($7,'')::uuid,NULLIF($8,'')::uuid,$9,$10,'pending')
		ON CONFLICT (workspace_id, topic_id, agent_id, source_event_key) DO NOTHING
		RETURNING id::text`,
		topic.WorkspaceID, topic.ID, round.ID, agentID, sourceKey, triggers,
		triggerMessageID, triggerHandoffID, watermark, originUserID)
	if sqlkit.IsNotFound(err) {
		if _, err := tx.Exec(ctx, `
			UPDATE topic_work_items
			SET triggers = ARRAY(SELECT DISTINCT unnest(triggers || $5::text[]))
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND source_event_key = $4
			  AND state <> 'cancelled'`,
			topic.WorkspaceID, topic.ID, agentID, sourceKey, triggers); err != nil {
			return false, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return false, nil
	}
	if err != nil {
		return false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return true, nil
}

func (s *Service) advanceWatermarkTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID, agentID string, watermark int64) (int64, error) {
	current, err := sqlkit.QueryScalar[int64](ctx, tx, `
		INSERT INTO topic_agent_state (workspace_id, topic_id, agent_id, last_processed_sequence)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (workspace_id, topic_id, agent_id) DO UPDATE
		SET last_processed_sequence = GREATEST(topic_agent_state.last_processed_sequence, EXCLUDED.last_processed_sequence),
		    updated_at = now()
		RETURNING last_processed_sequence`,
		workspaceID, topicID, agentID, watermark)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return current, nil
}

func (s *Service) refreshMessageStateTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID, messageID string) error {
	if messageID == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_messages m SET state = CASE
			WHEN EXISTS (
				SELECT 1 FROM topic_work_items w
				WHERE w.workspace_id = m.workspace_id AND w.topic_id = m.topic_id
				  AND w.trigger_message_id = m.id AND w.state IN ('pending', 'claimed')
			) THEN 'delivered'
			WHEN EXISTS (
				SELECT 1 FROM topic_work_items w
				WHERE w.workspace_id = m.workspace_id AND w.topic_id = m.topic_id
				  AND w.trigger_message_id = m.id AND w.state = 'completed' AND w.outcome = 'failed'
			) THEN 'delivered'
			ELSE 'processed' END
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = $3 AND m.state <> 'failed'`,
		workspaceID, topicID, messageID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *Service) pendingWorkCount(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string) (int, error) {
	count, err := sqlkit.QueryScalar[int](ctx, q, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND state IN ('pending', 'claimed')`,
		workspaceID, topicID)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return count, nil
}

func (s *Service) mentionsInBody(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, body string) ([]string, error) {
	if !strings.Contains(body, "@") {
		return nil, nil
	}
	participants, err := s.participants(ctx, q, workspaceID, topicID)
	if err != nil {
		return nil, err
	}
	return matchBodyMentions(body, participants), nil
}

func (s *Service) mergeBodyMentions(ctx context.Context, tx pgx.Tx, topic topicRow, body string, explicit []string) ([]string, error) {
	bodyMentions, err := s.mentionsInBody(ctx, tx, topic.WorkspaceID, topic.ID, body)
	if err != nil {
		return nil, err
	}
	if len(bodyMentions) == 0 {
		return explicit, nil
	}
	merged := dedupeStrings(append(append([]string{}, explicit...), bodyMentions...))
	if len(merged) > maxMentions {
		return nil, invalid("mentions", "too_many_mentions")
	}
	return merged, nil
}

// matchBodyMentions resolves @name references to participant IDs in appearance order,
// preferring longer display names at the same offset.
func matchBodyMentions(body string, participants []Participant) []string {
	if body == "" || len(participants) == 0 {
		return nil
	}
	ordered := make([]Participant, 0, len(participants))
	for _, p := range participants {
		if name := strings.TrimSpace(p.Name); name != "" {
			p.Name = name
			ordered = append(ordered, p)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool { return len(ordered[i].Name) > len(ordered[j].Name) })

	seen := map[string]bool{}
	out := make([]string, 0, len(ordered))
	for index := 0; index < len(body); index++ {
		if body[index] != '@' {
			continue
		}
		rest := body[index+1:]
		for _, p := range ordered {
			if !strings.HasPrefix(rest, p.Name) {
				continue
			}
			key := p.Kind + ":" + p.ID
			if !seen[key] {
				seen[key] = true
				out = append(out, p.ID)
			}
			index += len(p.Name)
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// validateMentions batch-verifies @ targets: agents must be active topic participants and users must be workspace members.
func (s *Service) validateMentions(ctx context.Context, tx pgx.Tx, topic topicRow, mentions []string) error {
	if len(mentions) == 0 {
		return nil
	}
	canonical := make([]string, len(mentions))
	for i, mention := range mentions {
		parsed, ok := sqlkit.CanonicalUUID(mention)
		if !ok {
			return invalid("mentions", "invalid_mention_id")
		}
		canonical[i] = parsed
	}
	unique := sqlkit.UniqueNonEmpty(canonical)
	foundAgents, err := sqlkit.QueryScalars[string](ctx, tx, `
		SELECT id::text FROM agents
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND deleted_at IS NULL`,
		topic.WorkspaceID, unique)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	agentSet := make(map[string]bool, len(foundAgents))
	for _, id := range foundAgents {
		agentSet[id] = true
	}
	var agentIDs, userIDs []string
	for _, id := range unique {
		if agentSet[id] {
			agentIDs = append(agentIDs, id)
		} else {
			userIDs = append(userIDs, id)
		}
	}
	agentParticipants := make(map[string]bool, len(agentIDs))
	if len(agentIDs) > 0 {
		found, err := sqlkit.QueryScalars[string](ctx, tx, `
			SELECT participant_id::text FROM topic_participants
			WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = 'agent'
			  AND participant_id = ANY($3::uuid[]) AND removed_at IS NULL`,
			topic.WorkspaceID, topic.ID, agentIDs)
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		for _, id := range found {
			agentParticipants[id] = true
		}
	}
	activeUsers, err := loadActiveMembers(ctx, tx, topic.WorkspaceID, userIDs)
	if err != nil {
		return err
	}
	for i, mention := range mentions {
		canon := canonical[i]
		if agentSet[canon] {
			if !agentParticipants[canon] {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "mentions", "reason": "agent_not_participant", "agent_id": mention,
				})
			}
		} else if !activeUsers[canon] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mentions", "reason": "mention_not_member", "user_id": mention,
			})
		}
	}
	return nil
}
