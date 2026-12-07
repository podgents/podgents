package topic

import (
	"context"
	"errors"
	"sort"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// startMessageRef identifies the newest pre-start message used as the start trigger input.
type startMessageRef struct {
	ID       string
	Sequence int64
}

// Start activates a dormant subtopic. It opens a round and enqueues one work item per target
// while leaving the business status untouched. Repeated calls are idempotent.
func (s *Service) Start(ctx context.Context, workspaceID, topicID string, actor Actor, meta RequestMeta) (Topic, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Topic{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return Topic{}, err
	}
	if err := requireMember(ctx, tx, workspaceID, actorUserID); err != nil {
		return Topic{}, err
	}
	allowed, err := s.canStart(ctx, tx, item, actor, actorUserID)
	if err != nil {
		return Topic{}, err
	}
	if !allowed {
		return Topic{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
	}
	if item.ParentTopicID == "" {
		return Topic{}, invalid("topic_id", "not_a_subtopic")
	}
	if item.StartedAt != nil {
		_ = tx.Rollback(ctx)
		return s.Get(ctx, workspaceID, topicID, actorUserID)
	}
	if item.Status == "done" || item.Status == "cancelled" {
		return Topic{}, invalid("status", "topic_terminal")
	}

	latest, err := s.latestMessageRef(ctx, tx, workspaceID, topicID)
	if err != nil {
		return Topic{}, err
	}
	startedAt := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE topics
		SET started_at = $3, started_by = $4, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND started_at IS NULL`,
		workspaceID, topicID, startedAt, actorUserID); err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.StartedAt = &startedAt
	item.StartedBy = actorUserID
	item.Version++

	round, err := s.insertRoundTx(ctx, tx, item, latest.ID, actorUserID, latest.Sequence)
	if err != nil {
		return Topic{}, err
	}
	targets, err := s.startTargetsTx(ctx, tx, item, actorUserID)
	if err != nil {
		return Topic{}, err
	}
	created := make([]targetHit, 0, len(targets))
	for _, target := range targets {
		inserted, err := s.recordWorkItemTx(ctx, tx, item, round, target.AgentID, target.Triggers,
			"start:"+item.ID, latest.ID, "", latest.Sequence, actorUserID)
		if err != nil {
			return Topic{}, err
		}
		if inserted {
			created = append(created, target)
		}
	}
	if len(created) > 0 {
		if err := s.refreshMessageStateTx(ctx, tx, workspaceID, topicID, latest.ID); err != nil {
			return Topic{}, err
		}
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.subtopic_started", "topic", topicID, map[string]any{
		"round_id": round.ID, "targets": len(created), "mode": item.Mode,
	}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitStartEvents(ctx, item, latest, round, created, meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	return s.Get(ctx, workspaceID, topicID, actorUserID)
}

// canStart allows the creator (when the originating user can see the topic), owner, or an active
// child participant, so a delegating agent can start a private subtopic it created without joining it.
func (s *Service) canStart(ctx context.Context, q rowQuerier, item topicRow, actor Actor, actorUserID string) (bool, error) {
	kind, id := participantIsAgent(actor, actorUserID)
	if item.CreatorKind == kind && item.CreatorID == id {
		if err := s.authorizeVisible(ctx, q, item, actorUserID); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := s.authorizeActorVisible(ctx, q, item, actor, actorUserID); err != nil {
		return false, err
	}
	if item.OwnerKind == kind && item.OwnerID == id {
		return true, nil
	}
	return isParticipant(ctx, q, item.WorkspaceID, item.ID, kind, id)
}

func (s *Service) latestMessageRef(ctx context.Context, q rowQuerier, workspaceID, topicID string) (startMessageRef, error) {
	var ref startMessageRef
	err := q.QueryRow(ctx, `
		SELECT id::text, sequence FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2
		ORDER BY sequence DESC LIMIT 1`, workspaceID, topicID).Scan(&ref.ID, &ref.Sequence)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return startMessageRef{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "topic_has_no_message"})
		}
		return startMessageRef{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return ref, nil
}

// startTargetsTx selects the agents that should receive the start work. Free topics wake every
// usable agent; group topics use the first handler; directed topics use agents mentioned before
// the start and fall back to the agent owner when nobody was mentioned.
func (s *Service) startTargetsTx(ctx context.Context, tx pgx.Tx, item topicRow, actorUserID string) ([]targetHit, error) {
	agents, err := s.activeAgentParticipants(ctx, tx, item.WorkspaceID, item.ID)
	if err != nil {
		return nil, err
	}
	if len(agents) == 0 {
		return []targetHit{}, nil
	}
	byID := make(map[string]participantAgent, len(agents))
	for _, agent := range agents {
		byID[agent.ID] = agent
	}
	usable := func(agentID string) (bool, error) {
		agent, ok := byID[agentID]
		if !ok {
			return false, nil
		}
		return s.canUse(ctx, item.WorkspaceID, agentID, actorUserID, agent.CreatedBy == actorUserID)
	}
	hits := map[string]map[string]bool{}
	add := func(agentID, trigger string) {
		if agentID == "" {
			return
		}
		if hits[agentID] == nil {
			hits[agentID] = map[string]bool{}
		}
		hits[agentID][trigger] = true
	}

	switch {
	case item.GroupID != "":
		target := item.GroupFirstHandlerID
		if target == "" && item.OwnerKind == "agent" {
			target = item.OwnerID
		}
		if target != "" {
			ok, err := usable(target)
			if err != nil {
				return nil, err
			}
			if ok {
				trigger := TriggerGroupFirst
				if item.GroupFirstHandlerID == "" {
					trigger = TriggerStart
				}
				add(target, trigger)
			} else if item.OwnerKind == "agent" && item.OwnerID != target {
				ok, err := usable(item.OwnerID)
				if err != nil {
					return nil, err
				}
				if ok {
					add(item.OwnerID, TriggerStart)
				}
			}
		}
	case item.Mode == "free":
		for _, agent := range agents {
			ok, err := usable(agent.ID)
			if err != nil {
				return nil, err
			}
			if ok {
				add(agent.ID, TriggerFree)
			}
		}
	default:
		mentions, err := s.startMentionsTx(ctx, tx, item.WorkspaceID, item.ID)
		if err != nil {
			return nil, err
		}
		for _, mention := range mentions {
			if _, ok := byID[mention]; !ok {
				continue
			}
			ok, err := usable(mention)
			if err != nil {
				return nil, err
			}
			if ok {
				add(mention, TriggerMention)
			}
		}
		if len(hits) == 0 && item.OwnerKind == "agent" {
			ok, err := usable(item.OwnerID)
			if err != nil {
				return nil, err
			}
			if ok {
				add(item.OwnerID, TriggerStart)
			}
		}
	}

	out := make([]targetHit, 0, len(hits))
	for agentID, triggerSet := range hits {
		triggers := make([]string, 0, len(triggerSet))
		for trigger := range triggerSet {
			triggers = append(triggers, trigger)
		}
		sort.Strings(triggers)
		out = append(out, targetHit{AgentID: agentID, Triggers: triggers})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out, nil
}

// startMentionsTx returns distinct agent or user IDs mentioned before start, ignoring agent self-mentions.
func (s *Service) startMentionsTx(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, workspaceID, topicID string) ([]string, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT mention::text
		FROM topic_messages m, unnest(m.mentions) AS mention
		WHERE m.workspace_id = $1 AND m.topic_id = $2
		  AND NOT (m.author_kind = 'agent' AND m.author_id = mention::text)
		ORDER BY mention`, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

func (s *Service) emitStartEvents(ctx context.Context, item topicRow, latest startMessageRef,
	round Round, targets []targetHit, meta RequestMeta) {
	trace := traceOr(meta.TraceID, meta.RequestID)
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: item.WorkspaceID,
		Type:        v1.EventRoundOpened,
		Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject:     v1.Subject{TopicID: item.ID, RoundID: round.ID},
		Causality:   v1.Causality{TraceID: trace},
		Payload:     mustPayload(v1.RoundOpenedPayload{TriggerMessageID: latest.ID, Mode: round.Mode}),
	})
	for _, target := range targets {
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: item.WorkspaceID,
			Type:        v1.EventMessageDelivered,
			Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject: v1.Subject{
				TopicID: item.ID, MessageID: latest.ID, AgentID: target.AgentID, RoundID: round.ID,
			},
			Causality: v1.Causality{
				TraceID: trace, CorrelationID: "start:" + item.ID, InputWatermark: latest.Sequence,
			},
			Payload: mustPayload(v1.MessageDeliveredPayload{Status: v1.MessageDelivered}),
		})
	}
}
