package topic

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// CreateBotHomeTx creates an empty persistent home topic for a bot inside the caller's transaction.
// Visibility matches the owning agent so public bots share one workspace room while private bots
// remain visible only to their creator.
func (s *Service) CreateBotHomeTx(
	ctx context.Context,
	tx pgx.Tx,
	workspaceID, agentID, agentName, visibility, agentCreatedBy, delegatedBy string,
) (string, error) {
	if !visibilityValues[visibility] {
		return "", invalid("visibility", "invalid_visibility")
	}
	title := strings.TrimSpace(agentName)
	if title == "" {
		title = "Bot"
	}
	if runes := []rune(title); len(runes) > maxTitleRunes {
		title = string(runes[:maxTitleRunes])
	}
	var topicID string
	err := tx.QueryRow(ctx, `
		INSERT INTO topics (
			workspace_id, kind, title, visibility, mode, owner_kind, owner_id,
			created_by, hidden, started_at, started_by, creator_kind, creator_id
		) VALUES ($1, 'bot_home', $2, $3, 'directed', 'agent', $4,
			$5, false, now(), $5, 'user', $5)
		RETURNING id::text`,
		workspaceID, title, visibility, agentID, delegatedBy).Scan(&topicID)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return "", err
	}
	owner := ParticipantInput{Kind: "agent", ID: agentID}
	participants := []ParticipantInput{
		owner,
		{Kind: "user", ID: delegatedBy},
	}
	if agentCreatedBy != "" && agentCreatedBy != delegatedBy {
		role, err := memberRole(ctx, tx, workspaceID, agentCreatedBy)
		if err != nil {
			return "", err
		}
		if role != "" {
			participants = append(participants, ParticipantInput{Kind: "user", ID: agentCreatedBy})
		}
	}
	if err := s.applyParticipants(ctx, tx, item, delegatedBy, participants, owner); err != nil {
		return "", err
	}
	return topicID, nil
}

// EnqueueSilentWorkTx queues a work item directly on a topic without appending a visible chat
// message. Used for autonomous bot wakeups and silent routines so NO_REPLY turns leave the
// conversation timeline clean.
func (s *Service) EnqueueSilentWorkTx(
	ctx context.Context,
	tx pgx.Tx,
	workspaceID, topicID, agentID, originUserID, sourceEventKey string,
	triggers []string,
) (WorkItem, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return WorkItem{}, invalid("agent_id", "invalid_uuid")
	}
	if _, err := uuid.Parse(originUserID); err != nil {
		return WorkItem{}, invalid("origin_user_id", "invalid_uuid")
	}
	sourceEventKey = strings.TrimSpace(sourceEventKey)
	if sourceEventKey == "" {
		return WorkItem{}, invalid("source_event_key", "required")
	}
	normalizedTriggers := dedupeStrings(triggers)
	if len(normalizedTriggers) == 0 {
		normalizedTriggers = []string{TriggerSchedule}
	}
	sort.Strings(normalizedTriggers)

	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return WorkItem{}, err
	}
	// Ensure the target agent is an active participant so run context and replies stay valid.
	if _, err := tx.Exec(ctx, `
		INSERT INTO topic_participants (
			workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
		) VALUES ($1, $2, 'agent', $3, CASE WHEN $4 THEN 'owner' ELSE 'member' END, $5, now(), NULL)
		ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
		SET removed_at = NULL`,
		workspaceID, topicID, agentID, item.OwnerKind == "agent" && item.OwnerID == agentID, originUserID); err != nil {
		return WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	round, err := s.openRound(ctx, tx, workspaceID, topicID)
	if err != nil {
		return WorkItem{}, err
	}
	var activeRound Round
	if round != nil {
		activeRound = *round
	} else {
		opened, err := s.insertRoundTx(ctx, tx, item, "", originUserID, item.LastMessageSequence)
		if err != nil {
			return WorkItem{}, err
		}
		activeRound = opened
	}
	if _, err := s.recordWorkItemTx(ctx, tx, item, activeRound, agentID, normalizedTriggers,
		sourceEventKey, "", "", item.LastMessageSequence, originUserID); err != nil {
		return WorkItem{}, err
	}
	work, err := scanWorkItem(tx.QueryRow(ctx, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND source_event_key = $4`,
		workspaceID, topicID, agentID, sourceEventKey))
	if err != nil {
		return WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return work, nil
}

// EnqueueSilentWork opens a transaction and queues a single silent work item on the topic.
func (s *Service) EnqueueSilentWork(
	ctx context.Context,
	workspaceID, topicID, agentID, originUserID, sourceEventKey string,
	triggers []string,
) (WorkItem, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WorkItem{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	work, err := s.EnqueueSilentWorkTx(ctx, tx, workspaceID, topicID, agentID, originUserID, sourceEventKey, triggers)
	if err != nil {
		return WorkItem{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return work, nil
}

// BotNoticePost carries a non-triggering system message written inside a caller's transaction
// so events can be emitted only after commit.
type BotNoticePost struct {
	topic  topicRow
	result messageResult
}

// MessageID returns the persisted message UUID.
func (p BotNoticePost) MessageID() string {
	return p.result.Message.ID
}

// Sequence returns the persisted message sequence number in the topic.
func (p BotNoticePost) Sequence() int64 {
	return p.result.Message.Sequence
}

// PostBotNoticeTx appends a non-triggering system message to a topic inside the caller's
// transaction. It never creates agent work items or blocks ordinary chat.
func (s *Service) PostBotNoticeTx(
	ctx context.Context,
	tx pgx.Tx,
	workspaceID, topicID, causedBy, body string,
	meta map[string]any,
) (BotNoticePost, error) {
	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, false)
	if err != nil {
		return BotNoticePost{}, err
	}
	result, err := s.startMessageTx(ctx, tx, &item, messageDraft{
		AuthorKind: "system",
		AuthorID:   "system",
		CausedBy:   causedBy,
		BodyFormat: "markdown",
		Body:       strings.TrimSpace(body),
		Meta:       meta,
		Trigger:    false,
	})
	if err != nil {
		return BotNoticePost{}, err
	}
	return BotNoticePost{topic: item, result: result}, nil
}

// EmitBotNotice publishes the message-created event for a committed PostBotNoticeTx result.
func (s *Service) EmitBotNotice(ctx context.Context, post BotNoticePost, meta RequestMeta) {
	if post.result.Message.ID == "" {
		return
	}
	s.emitMessageEvents(ctx, post.topic, post.result, "", meta)
}
