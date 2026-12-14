package topic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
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

func (s *Service) interactions(ctx context.Context, q attachmentQueryer, workspaceID string, messageIDs []string) (map[string][]MessageInteraction, error) {
	out := map[string][]MessageInteraction{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT i.id::text, i.message_id::text, i.block_id, i.kind, i.actor_id::text,
		       coalesce(u.display_name, ''), i.payload, coalesce(i.reply_message_id::text, ''),
		       i.created_at, i.updated_at
		FROM topic_message_interactions i
		LEFT JOIN users u ON u.id = i.actor_id
		WHERE i.workspace_id = $1 AND i.message_id = ANY($2::uuid[])
		ORDER BY i.created_at, i.id`, workspaceID, messageIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var item MessageInteraction
		var rawPayload []byte
		if err := rows.Scan(&item.ID, &item.MessageID, &item.BlockID, &item.Kind, &item.ActorID,
			&item.ActorName, &rawPayload, &item.ReplyMessageID, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		if len(rawPayload) > 0 {
			_ = json.Unmarshal(rawPayload, &item.Payload)
		}
		if item.Payload == nil {
			item.Payload = map[string]any{}
		}
		out[item.MessageID] = append(out[item.MessageID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return SubmitInteractionResult{}, err
	}
	if err := s.authorizeVisible(ctx, tx, topic, actorUserID); err != nil {
		return SubmitInteractionResult{}, err
	}

	msg, err := scanMessage(tx.QueryRow(ctx, `SELECT `+messageColumns+`
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = $3 AND m.withdrawn_at IS NULL
		FOR UPDATE`, workspaceID, topic.ID, messageID))
	if errors.Is(err, pgx.ErrNoRows) {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	var targetBlock MessageBlock
	for _, blk := range msg.Blocks {
		if strVal(blk["id"]) == blockID {
			targetBlock = blk
			break
		}
	}
	if targetBlock == nil {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "block_not_found"})
	}

	kind := strVal(targetBlock["type"])
	if kind != "form" && kind != "confirm" && !(kind == "checklist" && boolVal(targetBlock["interactive"])) {
		return SubmitInteractionResult{}, invalid("block_id", "block_not_interactive")
	}

	if strVal(targetBlock["respondent"]) == "owner" {
		if topic.OwnerKind != "user" || topic.OwnerID != actorUserID {
			return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "owner_only"})
		}
	}

	var existingID string
	err = tx.QueryRow(ctx, `
		SELECT id::text FROM topic_message_interactions
		WHERE workspace_id = $1 AND message_id = $2 AND block_id = $3
		LIMIT 1`, workspaceID, msg.ID, blockID).Scan(&existingID)
	if err == nil && existingID != "" {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "interaction_already_submitted"})
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	normalizedPayload, replyBody, err := validateInteractionPayload(kind, targetBlock, in.Payload)
	if err != nil {
		return SubmitInteractionResult{}, err
	}

	gate := msg.Meta["type"] == "human_gate"
	if gate && in.Delegated {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "human_only"})
	}
	var mentions []string
	if msg.AuthorKind == "agent" && msg.AuthorID != "" {
		ok, err := isParticipant(ctx, tx, workspaceID, topic.ID, "agent", msg.AuthorID)
		if err != nil {
			return SubmitInteractionResult{}, err
		}
		if ok {
			mentions = []string{msg.AuthorID}
		}
	}

	draft := topic.ParentTopicID != "" && topic.StartedAt == nil
	replyMeta := map[string]any{
		"type":              "interaction_reply",
		"source_message_id": msg.ID,
		"block_id":          blockID,
		"interaction_kind":  kind,
		"payload":           normalizedPayload,
	}
	replyResult, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
		AuthorKind:      "user",
		AuthorID:        actorUserID,
		CausedBy:        actorUserID,
		BodyFormat:      "markdown",
		Body:            replyBody,
		Mentions:        mentions,
		Meta:            replyMeta,
		ClientMessageID: strings.TrimSpace(in.ClientMessageID),
		Trigger:         !draft && !gate,
		Draft:           draft,
	})
	if err != nil {
		return SubmitInteractionResult{}, err
	}

	// A retry on this card was already rejected by the interaction check.
	// A replay here would attach a different message's receipt to this gate.
	if gate && replyResult.Replayed {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "client_message_id_reused"})
	}

	if err := s.addPublicParticipant(ctx, tx, topic, actorUserID); err != nil {
		return SubmitInteractionResult{}, err
	}
	if err := s.resumeStatusTx(ctx, tx, topic, len(replyResult.Targets) > 0); err != nil {
		return SubmitInteractionResult{}, err
	}

	payloadJSON, err := json.Marshal(normalizedPayload)
	if err != nil {
		return SubmitInteractionResult{}, invalid("payload", "invalid_payload")
	}
	interactionID := uuid.NewString()
	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		INSERT INTO topic_message_interactions (
			id, workspace_id, topic_id, message_id, block_id, kind, actor_id, payload, reply_message_id, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10)`,
		interactionID, workspaceID, topic.ID, msg.ID, blockID, kind, actorUserID, payloadJSON, replyResult.Message.ID, now); err != nil {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	var actorName string
	_ = tx.QueryRow(ctx, `SELECT coalesce(display_name, '') FROM users WHERE id = $1`, actorUserID).Scan(&actorName)

	attachments, err := s.attachments(ctx, tx, workspaceID, []string{msg.ID})
	if err != nil {
		return SubmitInteractionResult{}, err
	}
	if list := attachments[msg.ID]; list != nil {
		msg.Attachments = list
	}
	interactionsMap, err := s.interactions(ctx, tx, workspaceID, []string{msg.ID})
	if err != nil {
		return SubmitInteractionResult{}, err
	}
	msg.Interactions = interactionsMap[msg.ID]

	var resume func()
	if gate {
		if s.workflowEvents == nil {
			return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		resume, err = s.workflowEvents.ResolveGateTx(ctx, tx, workspaceID, msg, MessageInteraction{
			ID: interactionID, MessageID: msg.ID, BlockID: blockID, Kind: kind, ActorID: actorUserID, Payload: normalizedPayload,
		})
		if err != nil {
			return SubmitInteractionResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return SubmitInteractionResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if !replyResult.Replayed {
		s.emitMessageEvents(ctx, topic, replyResult, "", meta)
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventMessageInteracted,
		Source:      v1.EventSource{Kind: v1.SourceKindUser, ID: actorUserID},
		Subject:     v1.Subject{TopicID: topic.ID, MessageID: msg.ID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), InputWatermark: replyResult.Message.Sequence},
		Payload: mustPayload(v1.MessageInteractedPayload{
			BlockID:        blockID,
			Kind:           kind,
			ActorID:        actorUserID,
			ReplyMessageID: replyResult.Message.ID,
		}),
	})
	s.emitSilenceIfNeeded(ctx, workspaceID, topic.ID)
	if resume != nil {
		resume()
	}
	if !gate && !replyResult.Replayed {
		s.notifyWorkflowEvent(ctx, workspaceID, topic.ID, "message.posted", "message:"+replyResult.Message.ID)
	}

	interaction := MessageInteraction{
		ID:             interactionID,
		MessageID:      msg.ID,
		BlockID:        blockID,
		Kind:           kind,
		ActorID:        actorUserID,
		ActorName:      actorName,
		Payload:        normalizedPayload,
		ReplyMessageID: replyResult.Message.ID,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	replyMsg := replyResult.Message
	return SubmitInteractionResult{
		Interaction:  interaction,
		Message:      msg,
		ReplyMessage: &replyMsg,
	}, nil
}

func validateInteractionPayload(kind string, blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	switch kind {
	case "form":
		return validateFormSubmission(blk, raw)
	case "confirm":
		return validateConfirmSubmission(blk, raw)
	case "checklist":
		return validateChecklistSubmission(blk, raw)
	default:
		return nil, "", invalid("block_id", "block_not_interactive")
	}
}

func validateFormSubmission(blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	title := strVal(blk["title"])
	if boolVal(raw["cancelled"]) {
		if !boolVal(blk["allow_cancel"]) {
			return nil, "", invalid("payload.cancelled", "cancel_not_allowed")
		}
		note := trimLimit(strVal(raw["note"]), 500)
		payload := map[string]any{"cancelled": true}
		if note != "" {
			payload["note"] = note
		}
		body := fmt.Sprintf("已跳过「%s」", title)
		if note != "" {
			body += "：" + note
		}
		return payload, body, nil
	}

	values, ok := mapVal(raw["values"])
	if !ok {
		return nil, "", invalid("payload.values", "values_required")
	}
	rawFields, _ := sliceVal(blk["fields"])
	normalizedValues := make(map[string]any, len(rawFields))
	displayLabels := make(map[string]string, len(rawFields))
	lines := make([]string, 0, len(rawFields)+1)
	lines = append(lines, fmt.Sprintf("已回复「%s」：", title))

	for _, rf := range rawFields {
		fm, _ := mapVal(rf)
		name := strVal(fm["name"])
		label := strVal(fm["label"])
		ftype := strVal(fm["type"])
		required := boolVal(fm["required"])
		val, exists := values[name]

		switch ftype {
		case "radio", "option_cards", "select":
			s := strings.TrimSpace(strVal(val))
			if s == "" {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			optLabel, valid := findOptionLabel(fm["options"], s)
			if !valid {
				return nil, "", invalid("payload.values."+name, "invalid_option")
			}
			normalizedValues[name] = s
			displayLabels[name] = optLabel
			lines = append(lines, fmt.Sprintf("- %s：%s", label, optLabel))

		case "checkbox":
			rawSlice, ok := sliceVal(val)
			if !ok || len(rawSlice) == 0 {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			selected := make([]string, 0, len(rawSlice))
			selectedLabels := make([]string, 0, len(rawSlice))
			seen := map[string]bool{}
			for _, item := range rawSlice {
				s := strings.TrimSpace(strVal(item))
				if s == "" || seen[s] {
					continue
				}
				optLabel, valid := findOptionLabel(fm["options"], s)
				if !valid {
					return nil, "", invalid("payload.values."+name, "invalid_option")
				}
				seen[s] = true
				selected = append(selected, s)
				selectedLabels = append(selectedLabels, optLabel)
			}
			if len(selected) == 0 {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			normalizedValues[name] = selected
			displayLabels[name] = strings.Join(selectedLabels, ", ")
			lines = append(lines, fmt.Sprintf("- %s：%s", label, strings.Join(selectedLabels, "、")))

		case "text", "textarea", "date":
			s := trimLimit(strVal(val), 4000)
			if s == "" {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			normalizedValues[name] = s
			displayLabels[name] = s
			lines = append(lines, fmt.Sprintf("- %s：%s", label, s))

		case "number", "slider":
			if !exists || val == nil || val == "" {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			n, ok := floatVal(val)
			if !ok {
				return nil, "", invalid("payload.values."+name, "invalid_number")
			}
			if minVal, ok := floatVal(fm["min"]); ok && n < minVal {
				return nil, "", invalid("payload.values."+name, "below_min")
			}
			if maxVal, ok := floatVal(fm["max"]); ok && n > maxVal {
				return nil, "", invalid("payload.values."+name, "above_max")
			}
			normalizedValues[name] = n
			unit := strVal(fm["unit"])
			formatted := fmt.Sprintf("%g%s", n, unit)
			displayLabels[name] = formatted
			lines = append(lines, fmt.Sprintf("- %s：%s", label, formatted))

		case "toggle":
			b := boolVal(val)
			normalizedValues[name] = b
			text := "否"
			if b {
				text = "是"
			}
			displayLabels[name] = text
			lines = append(lines, fmt.Sprintf("- %s：%s", label, text))

		case "entity_select":
			if boolVal(fm["multiple"]) {
				rawSlice, ok := sliceVal(val)
				if !ok || len(rawSlice) == 0 {
					if required {
						return nil, "", invalid("payload.values."+name, "field_required")
					}
					continue
				}
				ids := make([]string, 0, len(rawSlice))
				for _, item := range rawSlice {
					s := strings.TrimSpace(strVal(item))
					if s != "" && len(s) <= 128 {
						ids = append(ids, s)
					}
				}
				if len(ids) == 0 {
					if required {
						return nil, "", invalid("payload.values."+name, "field_required")
					}
					continue
				}
				normalizedValues[name] = ids
				disp := extractDisplayLabel(raw["labels"], name, strings.Join(ids, ", "))
				displayLabels[name] = disp
				lines = append(lines, fmt.Sprintf("- %s：%s", label, disp))
			} else {
				s := strings.TrimSpace(strVal(val))
				if s == "" {
					if required {
						return nil, "", invalid("payload.values."+name, "field_required")
					}
					continue
				}
				if len(s) > 128 {
					return nil, "", invalid("payload.values."+name, "invalid_entity_id")
				}
				normalizedValues[name] = s
				disp := extractDisplayLabel(raw["labels"], name, s)
				displayLabels[name] = disp
				lines = append(lines, fmt.Sprintf("- %s：%s", label, disp))
			}
		}
	}

	payload := map[string]any{
		"values": normalizedValues,
		"labels": displayLabels,
	}
	if note := trimLimit(strVal(raw["note"]), 500); note != "" {
		payload["note"] = note
		lines = append(lines, fmt.Sprintf("- 补充说明：%s", note))
	}
	return payload, strings.Join(lines, "\n"), nil
}

func validateConfirmSubmission(blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	decision := strings.TrimSpace(strVal(raw["decision"]))
	if decision != "confirmed" && decision != "cancelled" {
		return nil, "", invalid("payload.decision", "invalid_decision")
	}
	title := strVal(blk["title"])
	if decision == "confirmed" {
		if expected := strings.TrimSpace(strVal(blk["confirm_text"])); expected != "" {
			got := strings.TrimSpace(strVal(raw["confirm_text"]))
			if got != expected {
				return nil, "", invalid("payload.confirm_text", "confirm_text_mismatch")
			}
		}
	}
	note := trimLimit(strVal(raw["note"]), 500)
	payload := map[string]any{"decision": decision}
	if note != "" {
		payload["note"] = note
	}
	verb := "已确认"
	if decision == "cancelled" {
		verb = "已取消"
	}
	body := fmt.Sprintf("%s「%s」", verb, title)
	if note != "" {
		body += "：" + note
	}
	return payload, body, nil
}

func validateChecklistSubmission(blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	rawItems, _ := sliceVal(blk["items"])
	itemLabels := make(map[string]string, len(rawItems))
	itemOrder := make([]string, 0, len(rawItems))
	for _, ri := range rawItems {
		im, _ := mapVal(ri)
		itemID := strVal(im["id"])
		itemLabels[itemID] = strVal(im["label"])
		itemOrder = append(itemOrder, itemID)
	}
	checkedSet := map[string]bool{}
	if rawChecked, ok := sliceVal(raw["checked"]); ok {
		for _, item := range rawChecked {
			id := strings.TrimSpace(strVal(item))
			if id == "" {
				continue
			}
			if _, ok := itemLabels[id]; !ok {
				return nil, "", invalid("payload.checked", "invalid_checklist_item")
			}
			checkedSet[id] = true
		}
	}
	checked := make([]string, 0, len(checkedSet))
	for _, id := range itemOrder {
		if checkedSet[id] {
			checked = append(checked, id)
		}
	}
	title := strVal(blk["title"])
	if title == "" {
		title = "清单"
	}
	lines := make([]string, 0, len(itemOrder)+2)
	lines = append(lines, fmt.Sprintf("已提交清单「%s」（%d/%d）：", title, len(checked), len(itemOrder)))
	for _, id := range itemOrder {
		mark := "[ ]"
		if checkedSet[id] {
			mark = "[x]"
		}
		lines = append(lines, fmt.Sprintf("- %s %s", mark, itemLabels[id]))
	}
	payload := map[string]any{
		"checked": checked,
		"total":   len(itemOrder),
	}
	if note := trimLimit(strVal(raw["note"]), 500); note != "" {
		payload["note"] = note
		lines = append(lines, fmt.Sprintf("- 备注：%s", note))
	}
	return payload, strings.Join(lines, "\n"), nil
}

func findOptionLabel(rawOptions any, value string) (string, bool) {
	opts, ok := sliceVal(rawOptions)
	if !ok {
		return "", false
	}
	for _, raw := range opts {
		om, ok := mapVal(raw)
		if !ok {
			continue
		}
		if strVal(om["value"]) == value {
			return strVal(om["label"]), true
		}
	}
	return "", false
}

func extractDisplayLabel(rawLabels any, name, fallback string) string {
	if lm, ok := mapVal(rawLabels); ok {
		if v := trimLimit(strVal(lm[name]), 200); v != "" {
			return v
		}
	}
	return fallback
}
