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

// MessageInteraction records a user's persisted submission for an interactive block on a message.
type MessageInteraction struct {
	ID             string         `json:"id"`
	MessageID      string         `json:"message_id"`
	BlockID        string         `json:"block_id"`
	Kind           string         `json:"kind"`
	ActorID        string         `json:"actor_id"`
	ActorName      string         `json:"actor_name,omitempty"`
	Payload        map[string]any `json:"payload"`
	ReplyMessageID string         `json:"reply_message_id,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// SubmitInteractionInput is the user payload submitted against an interactive message block.
type SubmitInteractionInput struct {
	Delegated       bool           `json:"-"`
	Payload         map[string]any `json:"payload"`
	ClientMessageID string         `json:"client_message_id,omitempty"`
}

// SubmitInteractionResult returns the recorded interaction, updated source message, and optional reply message.
type SubmitInteractionResult struct {
	Interaction  MessageInteraction `json:"interaction"`
	Message      Message            `json:"message"`
	ReplyMessage *Message           `json:"reply_message,omitempty"`
}

func (s *Service) interactions(ctx context.Context, q sqlkit.Querier, workspaceID string, messageIDs []string) (map[string][]MessageInteraction, error) {
	if len(messageIDs) == 0 {
		return map[string][]MessageInteraction{}, nil
	}
	out, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT i.id::text, i.message_id::text, i.block_id, i.kind, i.actor_id::text,
		       coalesce(u.display_name, ''),
		       CASE WHEN reply.withdrawn_at IS NULL THEN i.payload ELSE '{}'::jsonb END,
		       coalesce(i.reply_message_id::text, ''),
		       i.created_at, i.updated_at
		FROM topic_message_interactions i
		LEFT JOIN users u ON u.id = i.actor_id
		LEFT JOIN topic_messages reply ON reply.workspace_id = i.workspace_id AND reply.id = i.reply_message_id
		WHERE i.workspace_id = $1 AND i.message_id = ANY($2::uuid[])
		ORDER BY i.created_at, i.id`,
		func(sc sqlkit.Scanner) (string, MessageInteraction, error) {
			var item MessageInteraction
			var rawPayload []byte
			if err := sc.Scan(&item.ID, &item.MessageID, &item.BlockID, &item.Kind, &item.ActorID,
				&item.ActorName, &rawPayload, &item.ReplyMessageID, &item.CreatedAt, &item.UpdatedAt); err != nil {
				return "", MessageInteraction{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			item.UpdatedAt = item.UpdatedAt.UTC()
			item.Payload = sqlkit.UnmarshalJSONOr[map[string]any](rawPayload, nil)
			if item.Payload == nil {
				item.Payload = map[string]any{}
			}
			return item.MessageID, item, nil
		}, workspaceID, messageIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// SubmitInteraction validates and persists a user submission on a message's interactive block,
// posts a structured user reply to notify the asking agent, and emits real-time events.
func (s *Service) SubmitInteraction(
	ctx context.Context,
	workspaceID, topicID, messageID, blockID string,
	actor Actor,
	in SubmitInteractionInput,
	meta RequestMeta,
) (SubmitInteractionResult, error) {
	if actor.Kind != "user" {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "human_only"})
	}
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return SubmitInteractionResult{}, err
	}
	if _, err := uuid.Parse(messageID); err != nil {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	blockID = strings.TrimSpace(blockID)
	if !blockIDPattern.MatchString(blockID) {
		return SubmitInteractionResult{}, invalid("block_id", "invalid_block_id")
	}
	if in.Payload == nil {
		in.Payload = map[string]any{}
	}

	type txOut struct {
		topic       topicRow
		msg         Message
		replyResult messageResult
		interaction MessageInteraction
		kind        string
		gate        bool
		resume      func()
	}

	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeVisible(ctx, tx, topic, actorUserID); err != nil {
			return txOut{}, err
		}
		msg, err := scanMessage(tx.QueryRow(ctx, `SELECT `+messageColumns+`
			FROM topic_messages m
			WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = $3 AND m.withdrawn_at IS NULL
			FOR UPDATE`, workspaceID, topic.ID, messageID))
		if sqlkit.IsNotFound(err) {
			return txOut{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}

		var targetBlock MessageBlock
		for _, blk := range msg.Blocks {
			if strVal(blk["id"]) == blockID {
				targetBlock = blk
				break
			}
		}
		if targetBlock == nil {
			return txOut{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "block_not_found"})
		}

		kind := strVal(targetBlock["type"])
		if kind != "form" && kind != "confirm" && !(kind == "checklist" && boolVal(targetBlock["interactive"])) {
			return txOut{}, invalid("block_id", "block_not_interactive")
		}
		if strVal(targetBlock["respondent"]) == "owner" && (topic.OwnerKind != "user" || topic.OwnerID != actorUserID) {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "owner_only"})
		}

		existingID, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT id::text FROM topic_message_interactions
			WHERE workspace_id = $1 AND message_id = $2 AND block_id = $3
			LIMIT 1`, workspaceID, msg.ID, blockID)
		if err == nil && existingID != "" {
			return txOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "interaction_already_submitted"})
		}
		if err != nil && !sqlkit.IsNotFound(err) {
			return txOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}

		normalizedPayload, replyBody, err := validateInteractionPayload(kind, targetBlock, in.Payload)
		if err != nil {
			return txOut{}, err
		}

		gate := msg.Meta["type"] == "human_gate"
		if gate && in.Delegated {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "human_only"})
		}
		var mentions []string
		if msg.AuthorKind == "agent" && msg.AuthorID != "" {
			ok, err := isParticipant(ctx, tx, workspaceID, topic.ID, "agent", msg.AuthorID)
			if err != nil {
				return txOut{}, err
			}
			if ok {
				mentions = []string{msg.AuthorID}
			}
		}

		draft := topic.ParentTopicID != "" && topic.StartedAt == nil
		replyResult, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
			AuthorKind: "user", AuthorID: actorUserID, CausedBy: actorUserID,
			BodyFormat: "markdown", Body: replyBody, Mentions: mentions,
			Meta: map[string]any{
				"type":              "interaction_reply",
				"source_message_id": msg.ID,
				"block_id":          blockID,
				"interaction_kind":  kind,
				"payload":           normalizedPayload,
			},
			ClientMessageID: strings.TrimSpace(in.ClientMessageID),
			Trigger:         !draft && !gate,
			Draft:           draft,
		})
		if err != nil {
			return txOut{}, err
		}
		if gate && replyResult.Replayed {
			return txOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "client_message_id_reused"})
		}
		if err := s.addPublicParticipant(ctx, tx, topic, actorUserID); err != nil {
			return txOut{}, err
		}
		if err := s.resumeStatusTx(ctx, tx, topic, len(replyResult.Targets) > 0); err != nil {
			return txOut{}, err
		}

		payloadJSON, err := json.Marshal(normalizedPayload)
		if err != nil {
			return txOut{}, invalid("payload", "invalid_payload")
		}
		interactionID := uuid.NewString()
		now := s.now().UTC()
		if _, err := tx.Exec(ctx, `
			INSERT INTO topic_message_interactions (
				id, workspace_id, topic_id, message_id, block_id, kind, actor_id, payload, reply_message_id, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10)`,
			interactionID, workspaceID, topic.ID, msg.ID, blockID, kind, actorUserID, payloadJSON, replyResult.Message.ID, now); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}

		actorName, _ := sqlkit.QueryScalar[string](ctx, tx, `SELECT coalesce(display_name, '') FROM users WHERE id = $1`, actorUserID)
		attachments, err := s.attachments(ctx, tx, workspaceID, []string{msg.ID})
		if err != nil {
			return txOut{}, err
		}
		if list := attachments[msg.ID]; list != nil {
			msg.Attachments = list
		}
		interactionsMap, err := s.interactions(ctx, tx, workspaceID, []string{msg.ID})
		if err != nil {
			return txOut{}, err
		}
		msg.Interactions = interactionsMap[msg.ID]

		interaction := MessageInteraction{
			ID: interactionID, MessageID: msg.ID, BlockID: blockID, Kind: kind,
			ActorID: actorUserID, ActorName: actorName, Payload: normalizedPayload,
			ReplyMessageID: replyResult.Message.ID, CreatedAt: now, UpdatedAt: now,
		}
		var resume func()
		if gate {
			if s.workflowEvents == nil {
				return txOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			resume, err = s.workflowEvents.ResolveGateTx(ctx, tx, workspaceID, msg, interaction)
			if err != nil {
				return txOut{}, err
			}
		}
		return txOut{
			topic: topic, msg: msg, replyResult: replyResult,
			interaction: interaction, kind: kind, gate: gate, resume: resume,
		}, nil
	})
	if err != nil {
		return SubmitInteractionResult{}, err
	}

	if !committed.replyResult.Replayed {
		s.emitMessageEvents(ctx, committed.topic, committed.replyResult, "", meta)
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventMessageInteracted,
		Source:      v1.EventSource{Kind: v1.SourceKindUser, ID: actorUserID},
		Subject:     v1.Subject{TopicID: committed.topic.ID, MessageID: committed.msg.ID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), InputWatermark: committed.replyResult.Message.Sequence},
		Payload: mustPayload(v1.MessageInteractedPayload{
			BlockID:        blockID,
			Kind:           committed.kind,
			ActorID:        actorUserID,
			ReplyMessageID: committed.replyResult.Message.ID,
		}),
	})
	s.emitSilenceIfNeeded(ctx, workspaceID, committed.topic.ID)
	if committed.resume != nil {
		committed.resume()
	}
	if !committed.gate && !committed.replyResult.Replayed {
		s.notifyWorkflowEvent(ctx, workspaceID, committed.topic.ID, "message.posted", "message:"+committed.replyResult.Message.ID)
	}
	replyMsg := committed.replyResult.Message
	return SubmitInteractionResult{
		Interaction:  committed.interaction,
		Message:      committed.msg,
		ReplyMessage: &replyMsg,
	}, nil
}
