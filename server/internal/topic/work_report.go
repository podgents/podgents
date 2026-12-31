package topic

import (
	"context"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// AppendAgentMessage records an agent's visible reply for a claimed work item, preserving its round.
func (s *Service) AppendAgentMessage(ctx context.Context, workspaceID string, in AgentMessageInput, meta RequestMeta) (Message, error) {
	var message Message
	var publish func()
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		message, publish, err = s.AppendAgentMessageTx(ctx, tx, workspaceID, in, meta)
		return err
	})
	if err == nil && publish != nil {
		publish()
	}
	return message, err
}

// AppendAgentMessageTx saves the reply in the run transaction and returns its post-commit events.
func (s *Service) AppendAgentMessageTx(ctx context.Context, tx pgx.Tx, workspaceID string, in AgentMessageInput, meta RequestMeta) (Message, func(), error) {
	message := MessageInput{
		BodyFormat: in.BodyFormat, Body: in.Body, Blocks: in.Blocks,
		Mentions: in.Mentions, AttachmentIDs: in.AttachmentIDs,
		ReplyToMessageID: in.ReplyToMessageID,
	}
	if err := normalizeMessageInput(&message); err != nil {
		return Message{}, nil, err
	}
	in.BodyFormat, in.Body, in.Blocks = message.BodyFormat, message.Body, message.Blocks
	in.Mentions, in.AttachmentIDs = message.Mentions, message.AttachmentIDs
	in.ReplyToMessageID = message.ReplyToMessageID
	bodyRefs := message.BodyRefs
	if in.DedupeKey == "" || len(in.DedupeKey) > 160 || hasControlChars(in.DedupeKey) {
		return Message{}, nil, invalid("dedupe_key", "dedupe_key_required")
	}
	scopedDedupeKey := "agent:" + in.AgentID + ":" + in.DedupeKey

	topic, err := s.loadTopic(ctx, tx, workspaceID, in.TopicID, true)
	if err != nil {
		return Message{}, nil, err
	}
	if existing, found, err := s.findMessageByDedupe(ctx, tx, topic, in.RequestedBy, scopedDedupeKey); err != nil {
		return Message{}, nil, err
	} else if found {
		return existing, nil, nil
	}
	work, err := s.lockWorkTx(ctx, tx, workspaceID, in.WorkID)
	if err != nil {
		return Message{}, nil, err
	}
	if work.TopicID != in.TopicID || work.AgentID != in.AgentID {
		return Message{}, nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "work_id", "reason": "work_agent_or_topic_mismatch",
		})
	}
	if in.RequestedBy != "" && work.OriginUserID != in.RequestedBy {
		return Message{}, nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "work_origin_mismatch"})
	}
	if work.State != "claimed" {
		return Message{}, nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "work_not_claimed", "work_id": work.ID,
		})
	}
	if err := requireMember(ctx, tx, workspaceID, work.OriginUserID); err != nil {
		return Message{}, nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "requester_not_member"})
	}
	in.Mentions, err = s.mergeBodyMentions(ctx, tx, topic, in.Body, in.Mentions)
	if err != nil {
		return Message{}, nil, err
	}
	if err := s.validateMentions(ctx, tx, topic, in.Mentions); err != nil {
		return Message{}, nil, err
	}
	quoteLoc, err := s.resolveQuoteTargetTx(ctx, tx, topic, in.ReplyToMessageID)
	if err != nil {
		return Message{}, nil, err
	}
	result, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
		AuthorKind: "agent", AuthorID: in.AgentID, CausedBy: work.OriginUserID,
		BodyFormat: in.BodyFormat, Body: in.Body, Blocks: in.Blocks, Mentions: in.Mentions,
		AttachmentIDs: in.AttachmentIDs, BodyRefs: bodyRefs, Meta: applyQuoteMeta(nil, quoteLoc),
		DedupeKey: scopedDedupeKey, RoundID: work.RoundID, RunID: in.RunID, Trigger: true,
	})
	if err != nil {
		return Message{}, nil, err
	}
	if result.Replayed {
		return result.Message, nil, nil
	}
	watermark, err := s.completeWorkTx(ctx, tx, work, "replied")
	if err != nil {
		return Message{}, nil, err
	}
	if err := s.refreshMessageStateTx(ctx, tx, workspaceID, in.TopicID, work.TriggerMessageID); err != nil {
		return Message{}, nil, err
	}
	return result.Message, func() {
		s.emitMessageEvents(ctx, topic, result, in.RunID, meta)
		s.emitProcessed(ctx, workspaceID, in.TopicID, work, in.RunID, true, watermark, meta)
		s.emitSilenceIfNeeded(ctx, workspaceID, in.TopicID)
	}, nil
}

// RecordNoReply completes a claimed work item without posting a chat message and advances the watermark.
func (s *Service) RecordNoReply(ctx context.Context, workspaceID string, in NoReplyInput, meta RequestMeta) (int64, error) {
	return s.finishWorkWithoutMessage(ctx, workspaceID, in.TopicID, in.AgentID, in.WorkID, in.RunID,
		"no_reply", false, true, false, meta)
}

// RecordNoReplyTx completes silent work in the run transaction.
func (s *Service) RecordNoReplyTx(ctx context.Context, tx pgx.Tx, workspaceID string, in NoReplyInput, meta RequestMeta) (func(), error) {
	_, publish, err := s.finishWorkWithoutMessageTx(ctx, tx, workspaceID, in.TopicID, in.AgentID, in.WorkID, in.RunID,
		"no_reply", false, true, false, meta)
	return publish, err
}

// ConsumeWork closes a pending or claimed work item whose input was appended to an in-flight run.
func (s *Service) ConsumeWork(ctx context.Context, workspaceID string, in ConsumeWorkInput, meta RequestMeta) (int64, error) {
	return s.finishWorkWithoutMessage(ctx, workspaceID, in.TopicID, in.AgentID, in.WorkID, in.RunID,
		"replied", true, false, true, meta)
}

// CompleteRunReplyTx closes the work item of a run that posted its own reply message.
func (s *Service) CompleteRunReplyTx(ctx context.Context, tx pgx.Tx, workspaceID string, in CompleteRunReplyInput, meta RequestMeta) (func(), error) {
	_, publish, err := s.finishWorkWithoutMessageTx(ctx, tx, workspaceID, in.TopicID, in.AgentID, in.WorkID, in.RunID,
		"replied", true, false, false, meta)
	return publish, err
}

func (s *Service) finishWorkWithoutMessage(
	ctx context.Context,
	workspaceID, topicID, agentID, workID, runID, outcome string,
	reply, lockTopic, allowPending bool,
	meta RequestMeta,
) (int64, error) {
	var watermark int64
	var publish func()
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		watermark, publish, err = s.finishWorkWithoutMessageTx(ctx, tx, workspaceID, topicID, agentID, workID, runID, outcome, reply, lockTopic, allowPending, meta)
		return err
	})
	if err == nil && publish != nil {
		publish()
	}
	return watermark, err
}

func (s *Service) finishWorkWithoutMessageTx(
	ctx context.Context, tx pgx.Tx,
	workspaceID, topicID, agentID, workID, runID, outcome string,
	reply, lockTopic, allowPending bool,
	meta RequestMeta,
) (int64, func(), error) {
	if lockTopic {
		if _, err := s.loadTopic(ctx, tx, workspaceID, topicID, true); err != nil {
			return 0, nil, err
		}
	}
	work, err := s.lockWorkTx(ctx, tx, workspaceID, workID)
	if err != nil {
		return 0, nil, err
	}
	if work.TopicID != topicID || work.AgentID != agentID {
		return 0, nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "work_id", "reason": "work_agent_or_topic_mismatch",
		})
	}
	if work.State == "completed" && work.Outcome == outcome {
		wm := int64(0)
		if allowPending {
			wm = work.InputWatermark
		}
		return wm, nil, nil
	}
	if work.State != "claimed" && !(allowPending && work.State == "pending") {
		return 0, nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "work_not_claimed", "work_id": work.ID,
		})
	}
	watermark, err := s.completeWorkTx(ctx, tx, work, outcome)
	if err != nil {
		return 0, nil, err
	}
	if err := s.refreshMessageStateTx(ctx, tx, workspaceID, topicID, work.TriggerMessageID); err != nil {
		return 0, nil, err
	}
	return watermark, func() {
		s.emitProcessed(ctx, workspaceID, topicID, work, runID, reply, watermark, meta)
		s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	}, nil
}

// FailWork reports a work failure; Retry=true returns the item to pending for reclaim.
func (s *Service) FailWork(ctx context.Context, workspaceID string, in FailWorkInput) error {
	var topicID string
	var terminal bool
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		work, err := s.lockWorkTx(ctx, tx, workspaceID, in.WorkID)
		if err != nil {
			return err
		}
		if work.TopicID != in.TopicID {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "work_id", "reason": "work_topic_mismatch"})
		}
		if work.State != "claimed" {
			return nil
		}
		if err := s.FailWorkTx(ctx, tx, workspaceID, work.ID, in.Retry); err != nil {
			return err
		}
		if !in.Retry {
			if err := s.refreshMessageStateTx(ctx, tx, workspaceID, work.TopicID, work.TriggerMessageID); err != nil {
				return err
			}
			topicID = work.TopicID
			terminal = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if terminal {
		s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	}
	return nil
}
