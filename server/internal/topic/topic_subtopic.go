package topic

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// CreateSubtopic creates a dormant subtopic inheriting visibility and project from its parent.
func (s *Service) CreateSubtopic(ctx context.Context, workspaceID, parentID string, actor Actor, in SubtopicInput, meta RequestMeta) (Topic, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermSubtopicCreate)
	if err != nil {
		return Topic{}, err
	}
	if err := normalizeSubtopicInput(&in); err != nil {
		return Topic{}, err
	}
	if in.Title == "" {
		in.Title = s.generateTopicTitle(ctx, strings.TrimSpace(in.Background+"\n"+in.FirstMessage.Body))
	}

	type txOut struct {
		item   topicRow
		result messageResult
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		parent, err := s.loadTopic(ctx, tx, workspaceID, parentID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeActorVisible(ctx, tx, parent, actor, actorUserID); err != nil {
			return txOut{}, err
		}
		if err := s.requireAgentParticipant(ctx, tx, parent, actor); err != nil {
			return txOut{}, err
		}
		normalized, err := s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, in.Owner, in.Participants, true, "")
		if err != nil {
			return txOut{}, err
		}
		mode := parent.Mode
		if in.Mode != "" {
			mode = in.Mode
		}
		topicID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO topics (
				workspace_id, parent_topic_id, title, visibility, mode, owner_kind, owner_id,
				project_id, background, created_by, creator_kind, creator_id
			) VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,$10,$11,$12)
			RETURNING id::text`,
			workspaceID, parentID, in.Title, parent.Visibility, mode, in.Owner.Kind, in.Owner.ID,
			parent.ProjectID, in.Background, actorUserID, authorKind(actor), actor.ID)
		if err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.applyParticipants(ctx, tx, item, actorUserID, normalized, in.Owner); err != nil {
			return txOut{}, err
		}
		if len(in.Fields) > 0 {
			if err := s.fields.SetValues(ctx, tx, workspaceID, "subtopic", topicID, actorUserID, in.Fields); err != nil {
				return txOut{}, err
			}
		}
		if actor.Kind == "agent" {
			in.FirstMessage.Mentions, err = s.mergeBodyMentions(ctx, tx, item, in.FirstMessage.Body, in.FirstMessage.Mentions)
			if err != nil {
				return txOut{}, err
			}
		}
		if err := s.validateMentions(ctx, tx, item, in.FirstMessage.Mentions); err != nil {
			return txOut{}, err
		}
		result, err := s.startMessageTx(ctx, tx, &item, messageDraft{
			AuthorKind: authorKind(actor), AuthorID: actor.ID, CausedBy: actorUserID,
			BodyFormat: in.FirstMessage.BodyFormat, Body: in.FirstMessage.Body, Blocks: in.FirstMessage.Blocks,
			Mentions: in.FirstMessage.Mentions, AttachmentIDs: in.FirstMessage.AttachmentIDs,
			BodyRefs: in.FirstMessage.BodyRefs, Meta: in.FirstMessage.Meta,
			ClientMessageID: in.FirstMessage.ClientMessageID, Trigger: false, Draft: true,
		})
		if err != nil {
			return txOut{}, err
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.subtopic_created", "topic", topicID, map[string]any{
			"parent_topic_id": parentID, "visibility": parent.Visibility, "mode": mode,
		}, meta)
		return txOut{item: item, result: result}, nil
	})
	if err != nil {
		return Topic{}, err
	}
	s.emitMessageEvents(ctx, committed.item, committed.result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, committed.item.ID)
	if committed.item.Kind == KindStandard && !committed.item.Hidden && committed.item.ProjectID != "" && s.projects != nil {
		scopedTopicID := ""
		if committed.item.Visibility == "private" {
			scopedTopicID = committed.item.ID
		}
		s.projects.emitProjectTopicChanged(ctx, workspaceID, actor, committed.item.ProjectID, scopedTopicID, meta)
	}
	return s.Get(ctx, workspaceID, committed.item.ID, actorUserID)
}

// PostConclusion posts a subtopic's explicit conclusion and current status into its parent topic.
func (s *Service) PostConclusion(ctx context.Context, workspaceID, childID string, actor Actor, in ConclusionInput, meta RequestMeta) (Message, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Message{}, err
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" {
		return Message{}, invalid("body", "body_required")
	}
	if utf8.RuneCountInString(in.Body) > maxConclusion {
		return Message{}, invalid("body", "body_too_long")
	}

	type txOut struct {
		parent topicRow
		result messageResult
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		child, err := s.loadTopic(ctx, tx, workspaceID, childID, false)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeActorVisible(ctx, tx, child, actor, actorUserID); err != nil {
			return txOut{}, err
		}
		kind, participantID := participantIsAgent(actor, actorUserID)
		ok, err := isParticipant(ctx, tx, workspaceID, childID, kind, participantID)
		if err != nil {
			return txOut{}, err
		}
		if !ok {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
		}
		if child.ParentTopicID == "" {
			return txOut{}, invalid("topic_id", "not_a_subtopic")
		}
		parent, err := s.loadTopic(ctx, tx, workspaceID, child.ParentTopicID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeActorVisible(ctx, tx, parent, actor, actorUserID); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "parent_topic_not_visible"})
		}
		result, err := s.startMessageTx(ctx, tx, &parent, messageDraft{
			AuthorKind: "system", AuthorID: "system", CausedBy: actorUserID,
			BodyFormat: "markdown", Body: in.Body,
			Meta: map[string]any{
				"type": "conclusion", "child_topic_id": childID, "child_status": child.Status,
			},
			Trigger: false,
		})
		if err != nil {
			return txOut{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO topic_conclusions (
				workspace_id, parent_topic_id, child_topic_id, body, child_status, message_id, created_by
			) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			workspaceID, parent.ID, childID, in.Body, child.Status, result.Message.ID, actorUserID); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.conclusion_posted", "topic", parent.ID, map[string]any{
			"child_topic_id": childID, "child_status": child.Status,
		}, meta)
		return txOut{parent: parent, result: result}, nil
	})
	if err != nil {
		return Message{}, err
	}
	s.emitMessageEvents(ctx, committed.parent, committed.result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, committed.parent.ID)
	return committed.result.Message, nil
}
