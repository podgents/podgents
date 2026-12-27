package topic

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListMessagesFilter narrows topic message reads by sequence bounds and optional substring query.
type ListMessagesFilter struct {
	AfterSequence int64
	ToSequence    int64
	Query         string
	Limit         int
}

const maxMessageQueryRunes = 200

// resumeStatusTx reactivates a done or awaiting_feedback topic when a human posts again.
func (s *Service) resumeStatusTx(ctx context.Context, tx pgx.Tx, topic topicRow, queued bool) error {
	if topic.Status != "done" && topic.Status != "awaiting_feedback" {
		return nil
	}
	status := "todo"
	if queued {
		status = "in_progress"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topics SET status = $3, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`, topic.WorkspaceID, topic.ID, status); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// PostMessage persists a message, evaluates triggers, and adds public-topic posters as participants.
func (s *Service) PostMessage(ctx context.Context, workspaceID, topicID string, actor Actor, in MessageInput, meta RequestMeta) (Message, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Message{}, err
	}
	if err := normalizeMessageInput(&in); err != nil {
		return Message{}, err
	}

	type txOut struct {
		topic  topicRow
		result messageResult
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeVisible(ctx, tx, topic, actorUserID); err != nil {
			return txOut{}, err
		}
		if actor.Kind == "agent" {
			in.Mentions, err = s.mergeBodyMentions(ctx, tx, topic, in.Body, in.Mentions)
			if err != nil {
				return txOut{}, err
			}
		}
		if err := s.validateMentions(ctx, tx, topic, in.Mentions); err != nil {
			return txOut{}, err
		}
		quoteLoc, err := s.resolveQuoteTargetTx(ctx, tx, topic, in.ReplyToMessageID)
		if err != nil {
			return txOut{}, err
		}
		draft := topic.ParentTopicID != "" && topic.StartedAt == nil
		result, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
			AuthorKind: authorKind(actor), AuthorID: actor.ID, CausedBy: actorUserID,
			BodyFormat: in.BodyFormat, Body: in.Body, Blocks: in.Blocks,
			Mentions: in.Mentions, AttachmentIDs: in.AttachmentIDs, BodyRefs: in.BodyRefs,
			Meta: applyQuoteMeta(in.Meta, quoteLoc), ClientMessageID: in.ClientMessageID, Trigger: !draft && in.ParkGate == nil, Draft: draft, RunID: actor.RunID,
		})
		if err != nil {
			return txOut{}, err
		}
		if link := in.LinkAutomation; link != nil {
			if err := s.linkAutomationMessageTx(ctx, tx, workspaceID, result.Message, link); err != nil {
				return txOut{}, err
			}
		}
		if result.Replayed {
			return txOut{topic: topic, result: result}, nil
		}
		if in.ParkGate != nil {
			if draft {
				return txOut{}, invalid("topic_id", "topic_not_started")
			}
			if err := in.ParkGate(ctx, tx, result.Message); err != nil {
				return txOut{}, err
			}
		}
		if actor.Kind == "user" {
			if err := s.addPublicParticipant(ctx, tx, topic, actorUserID); err != nil {
				return txOut{}, err
			}
			if _, automated := in.Meta["automation_run_id"].(string); !automated {
				if err := s.resumeStatusTx(ctx, tx, topic, len(result.Targets) > 0); err != nil {
					return txOut{}, err
				}
			}
		}
		return txOut{topic: topic, result: result}, nil
	})
	if err != nil {
		return Message{}, err
	}
	if committed.result.Replayed {
		return committed.result.Message, nil
	}
	s.emitMessageEvents(ctx, committed.topic, committed.result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	if actor.Kind == "user" {
		if _, automated := in.Meta["automation_run_id"].(string); !automated {
			s.notifyWorkflowEvent(ctx, workspaceID, topicID, "message.posted", "message:"+committed.result.Message.ID)
		}
	}
	return committed.result.Message, nil
}

// ListMessages reads messages by topic sequence.
func (s *Service) ListMessages(ctx context.Context, workspaceID, topicID, viewerID string,
	after int64, limit int) (MessageList, error) {
	return s.ListMessagesFiltered(ctx, workspaceID, topicID, viewerID, ListMessagesFilter{
		AfterSequence: after,
		Limit:         limit,
	})
}

// ListMessagesFiltered reads messages by topic sequence with optional upper bound and substring filter.
func (s *Service) ListMessagesFiltered(ctx context.Context, workspaceID, topicID, viewerID string,
	filter ListMessagesFilter) (MessageList, error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return MessageList{}, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return MessageList{}, err
	}
	after := max(filter.AfterSequence, int64(0))
	limit := sqlkit.ClampLimit(filter.Limit, 50, 200)
	if filter.ToSequence > 0 && after >= filter.ToSequence {
		return MessageList{Items: []Message{}, After: after}, nil
	}
	queryText := strings.TrimSpace(filter.Query)
	if runes := []rune(queryText); len(runes) > maxMessageQueryRunes {
		queryText = string(runes[:maxMessageQueryRunes])
	}

	w := sqlkit.NewWhere().
		AndEq("m.workspace_id", workspaceID).
		AndEq("m.topic_id", topicID).
		And("m.sequence > ?", after).
		And("m.withdrawn_at IS NULL")
	if filter.ToSequence > 0 {
		w.And("m.sequence <= ?", filter.ToSequence)
	}
	if queryText != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(queryText)
		w.And(`m.body ILIKE ? ESCAPE '\'`, "%"+escaped+"%")
	}
	limitArg := w.AddArg(limit + 1)
	sqlText := `SELECT ` + messageColumns + ` FROM topic_messages m ` + w.Clause() + ` ORDER BY m.sequence LIMIT ` + limitArg
	items, err := sqlkit.QueryAllCap(ctx, s.pool, limit+1, sqlText, scanMessage, w.Args()...)
	if err != nil {
		return MessageList{}, mapDBErr(err, v1.ErrUnavailable)
	}
	page, hasMore := sqlkit.TrimPage(items, limit)
	if err := s.hydrateMessages(ctx, s.pool, workspaceID, viewerID, page); err != nil {
		return MessageList{}, err
	}
	result := MessageList{Items: page, After: after, HasMore: hasMore}
	if len(page) > 0 {
		result.After = page[len(page)-1].Sequence
	}
	return result, nil
}

// PendingTargetAgentsForMessage returns agent IDs with pending work items triggered by messageID.
func (s *Service) PendingTargetAgentsForMessage(ctx context.Context, workspaceID, topicID, messageID string) ([]string, error) {
	if _, err := uuid.Parse(messageID); err != nil {
		return nil, nil
	}
	out, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT DISTINCT agent_id::text
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND trigger_message_id = $3 AND state = 'pending'
		ORDER BY agent_id::text`, workspaceID, topicID, messageID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// WithdrawMessage cancels an unread user message before any agent claims or consumes it.
func (s *Service) WithdrawMessage(ctx context.Context, workspaceID, topicID, messageID string,
	actor Actor, meta RequestMeta) (Message, error) {
	if actor.Kind != "user" {
		return Message{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "human_only"})
	}
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Message{}, err
	}
	if _, err := uuid.Parse(messageID); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	type txOut struct {
		msg              Message
		alreadyWithdrawn bool
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, false)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeVisible(ctx, tx, topic, actorUserID); err != nil {
			return txOut{}, err
		}
		msg, already, err := s.loadMessageForWithdrawTx(ctx, tx, workspaceID, topicID, messageID, actorUserID)
		if err != nil || already {
			return txOut{msg: msg, alreadyWithdrawn: already}, err
		}
		if err := s.ensureMessageUnreadTx(ctx, tx, workspaceID, topicID, msg); err != nil {
			return txOut{}, err
		}
		now := s.now().UTC()
		batch := &pgx.Batch{}
		batch.Queue(`
			UPDATE topic_work_items SET state = 'cancelled', completed_at = $3
			WHERE workspace_id = $1 AND topic_id = $2 AND trigger_message_id = $4 AND state = 'pending'`,
			workspaceID, topicID, now, messageID)
		batch.Queue(`
			DELETE FROM run_inputs
			WHERE workspace_id = $1 AND message_id = $2 AND state <> 'consumed'`,
			workspaceID, messageID)
		batch.Queue(`
			UPDATE topic_messages SET withdrawn_at = $3, withdrawn_by = $4::uuid
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, messageID, now, actorUserID)
		if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		msg.WithdrawnAt = &now
		msg.WithdrawnBy = actorUserID
		return txOut{msg: msg}, nil
	})
	if err != nil {
		return Message{}, err
	}
	if committed.alreadyWithdrawn {
		return committed.msg, nil
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventMessageWithdrawn,
		Source:      v1.EventSource{Kind: v1.SourceKindUser, ID: actorUserID},
		Subject:     v1.Subject{TopicID: topicID, RoundID: committed.msg.RoundID, MessageID: committed.msg.ID},
		Causality:   v1.Causality{TraceID: meta.TraceID, InputWatermark: committed.msg.Sequence},
		Payload:     mustPayload(v1.MessageWithdrawnPayload{WithdrawnBy: actorUserID}),
	})
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	return committed.msg, nil
}

func (s *Service) loadMessageForWithdrawTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID, messageID, actorUserID string) (Message, bool, error) {
	var (
		withdrawnAt *time.Time
		withdrawnBy string
		msg         Message
		rawMentions []string
		rawMeta     []byte
		rawBlocks   []byte
	)
	err := tx.QueryRow(ctx, `
		SELECT `+messageColumns+`, m.withdrawn_at, coalesce(m.withdrawn_by::text, '')
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = $3
		FOR UPDATE`, workspaceID, topicID, messageID).Scan(
		&msg.ID, &msg.TopicID, &msg.RoundID, &msg.Sequence, &msg.AuthorKind,
		&msg.AuthorID, &msg.CausedBy, &msg.BodyFormat, &msg.Body, &rawMentions, &msg.State,
		&rawMeta, &rawBlocks, &msg.CreatedAt, &withdrawnAt, &withdrawnBy,
	)
	if sqlkit.IsNotFound(err) {
		return Message{}, false, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Message{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	msg.CreatedAt = msg.CreatedAt.UTC()
	msg.Mentions = rawMentions
	if msg.Mentions == nil {
		msg.Mentions = []string{}
	}
	msg.Meta = sqlkit.UnmarshalJSONOr[map[string]any](rawMeta, nil)
	extractQuoteLocator(&msg)
	if len(rawBlocks) > 0 {
		var blocks []MessageBlock
		if json.Unmarshal(rawBlocks, &blocks) == nil && len(blocks) > 0 {
			msg.Blocks = blocks
		}
	}
	msg.Attachments = []Attachment{}
	if msg.AuthorKind != "user" || msg.AuthorID != actorUserID {
		return Message{}, false, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_message_author"})
	}
	if withdrawnAt != nil {
		utc := withdrawnAt.UTC()
		msg.WithdrawnAt = &utc
		msg.WithdrawnBy = withdrawnBy
		return msg, true, nil
	}
	return msg, false, nil
}

func (s *Service) ensureMessageUnreadTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID string, msg Message) error {
	workStates, err := sqlkit.QueryScalars[string](ctx, tx, `
		SELECT state FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND trigger_message_id = $3
		FOR UPDATE`, workspaceID, topicID, msg.ID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	pendingCount := 0
	for _, state := range workStates {
		switch state {
		case "pending":
			pendingCount++
		case "claimed", "completed":
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
		}
	}
	if pendingCount == 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
	}
	inputStates, err := sqlkit.QueryScalars[string](ctx, tx, `
		SELECT state FROM run_inputs WHERE workspace_id = $1 AND message_id = $2 FOR UPDATE`,
		workspaceID, msg.ID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for _, state := range inputStates {
		if state == "consumed" {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
		}
	}
	readByRun, err := sqlkit.QueryScalar[bool](ctx, tx, `
		SELECT EXISTS (
			SELECT 1 FROM runs
			WHERE workspace_id = $1 AND topic_id = $2 AND input_watermark >= $3 AND state <> 'cancelled')`,
		workspaceID, topicID, msg.Sequence)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if readByRun {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
	}
	return nil
}

// RunReply returns the newest non-failure agent message posted with runID's credential.
func (s *Service) RunReply(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, runID string) (Message, bool, error) {
	if strings.TrimSpace(runID) == "" {
		return Message{}, false, nil
	}
	item, err := scanMessage(q.QueryRow(ctx, `SELECT `+messageColumns+`
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.author_kind = 'agent'
		  AND m.meta->>'run_id' = $3
		  AND coalesce(m.meta->>'type', '') <> 'run_failed'
		ORDER BY m.sequence DESC
		LIMIT 1`, workspaceID, topicID, runID))
	if sqlkit.IsNotFound(err) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, mapDBErr(err, v1.ErrUnavailable)
	}
	return item, true, nil
}
