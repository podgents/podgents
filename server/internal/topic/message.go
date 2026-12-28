package topic

import (
	"context"
	"encoding/json"
	"maps"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const messageColumns = `
	m.id::text, m.topic_id::text, coalesce(m.round_id::text, ''), m.sequence,
	m.author_kind, m.author_id, coalesce(m.caused_by::text, ''), m.body_format, m.body,
	coalesce(m.mentions::text[], '{}'::text[]), m.state, m.meta, m.blocks, m.created_at, m.withdrawn_at`

type messageDraft struct {
	AuthorKind      string
	AuthorID        string
	CausedBy        string
	BodyFormat      string
	Body            string
	Blocks          []MessageBlock
	Mentions        []string
	AttachmentIDs   []string
	BodyRefs        []string
	Meta            map[string]any
	DedupeKey       string
	ClientMessageID string
	RoundID         string
	RunID           string
	Trigger         bool
	Draft           bool
}

type targetHit struct {
	AgentID  string
	Triggers []string
	Created  bool
}

type messageResult struct {
	Message     Message
	Round       Round
	RoundOpened bool
	RoundIsOpen bool
	Replayed    bool
	Targets     []targetHit
}

func scanMessage(row sqlkit.Scanner) (Message, error) {
	var item Message
	var rawMentions []string
	var rawMeta, rawBlocks []byte
	err := row.Scan(&item.ID, &item.TopicID, &item.RoundID, &item.Sequence, &item.AuthorKind,
		&item.AuthorID, &item.CausedBy, &item.BodyFormat, &item.Body, &rawMentions, &item.State,
		&rawMeta, &rawBlocks, &item.CreatedAt, &item.WithdrawnAt)
	if err != nil {
		return Message{}, err
	}
	// A withdrawn dedupe key remains reserved, but its message cannot be replayed.
	if item.WithdrawnAt != nil {
		return Message{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "message_withdrawn"})
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.Mentions = rawMentions
	if item.Mentions == nil {
		item.Mentions = []string{}
	}
	if len(rawMeta) > 0 {
		if err := json.Unmarshal(rawMeta, &item.Meta); err != nil {
			return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if len(rawBlocks) > 0 {
		var blocks []MessageBlock
		if err := json.Unmarshal(rawBlocks, &blocks); err != nil {
			return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if len(blocks) > 0 {
			item.Blocks = blocks
		}
	}
	item.Attachments = []Attachment{}
	return item, nil
}

func (s *Service) hydrateMessages(ctx context.Context, q sqlkit.Querier, workspaceID, viewerID string, items []Message) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	attachments, err := s.attachments(ctx, q, workspaceID, ids)
	if err != nil {
		return err
	}
	interactionsMap, err := s.interactions(ctx, q, workspaceID, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if list := attachments[items[i].ID]; list != nil {
			items[i].Attachments = list
		} else {
			items[i].Attachments = []Attachment{}
		}
		if list := interactionsMap[items[i].ID]; len(list) > 0 {
			items[i].Interactions = list
		}
	}
	return s.hydrateQuotes(ctx, q, workspaceID, viewerID, items)
}

func (s *Service) findMessageByDedupe(ctx context.Context, q sqlkit.Querier, topic topicRow, viewerID, dedupeKey string) (Message, bool, error) {
	item, err := scanMessage(q.QueryRow(ctx, `SELECT `+messageColumns+`
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.dedupe_key = $3`,
		topic.WorkspaceID, topic.ID, dedupeKey))
	if sqlkit.IsNotFound(err) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, mapDBErr(err, v1.ErrUnavailable)
	}
	items := []Message{item}
	if err := s.hydrateMessages(ctx, q, topic.WorkspaceID, viewerID, items); err != nil {
		return Message{}, false, err
	}
	return items[0], true, nil
}

// GetMessage returns a single message (with attachments and interactions) in a topic.
func (s *Service) GetMessage(ctx context.Context, workspaceID, topicID, messageID, viewerID string) (Message, error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return Message{}, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return Message{}, err
	}
	messageID = strings.TrimSpace(messageID)
	if _, err := uuid.Parse(messageID); err != nil {
		return Message{}, invalid("message_id", "invalid")
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+messageColumns+` FROM topic_messages m WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = $3 AND m.withdrawn_at IS NULL`,
		scanMessage, topic.WorkspaceID, topic.ID, messageID)
	if err != nil {
		return Message{}, mapDBErr(err, v1.ErrUnavailable)
	}
	items := []Message{item}
	if err := s.hydrateMessages(ctx, s.pool, topic.WorkspaceID, viewerID, items); err != nil {
		return Message{}, err
	}
	return items[0], nil
}

func (s *Service) attachments(ctx context.Context, q sqlkit.Querier, workspaceID string, messageIDs []string) (map[string][]Attachment, error) {
	if len(messageIDs) == 0 {
		return map[string][]Attachment{}, nil
	}
	out, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT a.message_id::text, f.id::text, f.name, f.content_type, f.size_bytes, f.checksum,
		       CASE WHEN f.deleted_at IS NULL THEN a.status ELSE 'missing' END,
		       f.uploader_id::text, a.created_at
		FROM topic_message_attachments a
		JOIN files f ON f.id = a.file_id AND f.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.message_id = ANY($2::uuid[]) AND a.status = 'attached'
		ORDER BY a.created_at, f.name`,
		func(sc sqlkit.Scanner) (string, Attachment, error) {
			var messageID string
			var item Attachment
			if err := sc.Scan(&messageID, &item.FileID, &item.Name, &item.ContentType, &item.SizeBytes,
				&item.Checksum, &item.Status, &item.UploadedBy, &item.CreatedAt); err != nil {
				return "", Attachment{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return messageID, item, nil
		}, workspaceID, messageIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// attachFilesTx verifies workspace file ownership and batch-links attachments to the message.
// Missing explicit fileIDs fail the message; missing bodyRefs are skipped.
func (s *Service) attachFilesTx(ctx context.Context, tx pgx.Tx, topic topicRow, msg *Message, fileIDs, bodyRefs []string) error {
	explicit := make(map[string]bool, len(fileIDs))
	ids := make([]string, 0, len(fileIDs)+len(bodyRefs))
	for _, fileID := range fileIDs {
		if !explicit[fileID] {
			explicit[fileID] = true
			ids = append(ids, fileID)
		}
	}
	for _, fileID := range bodyRefs {
		if _, ok := explicit[fileID]; !ok {
			explicit[fileID] = false
			ids = append(ids, fileID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	found, err := sqlkit.QueryMap(ctx, tx, `
		SELECT id::text, name, content_type, size_bytes, checksum, uploader_id::text, created_at
		FROM files
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND deleted_at IS NULL`,
		func(sc sqlkit.Scanner) (string, Attachment, error) {
			var item Attachment
			if err := sc.Scan(&item.FileID, &item.Name, &item.ContentType, &item.SizeBytes,
				&item.Checksum, &item.UploadedBy, &item.CreatedAt); err != nil {
				return "", Attachment{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			item.Status = "attached"
			return item.FileID, item, nil
		}, topic.WorkspaceID, ids)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	attachments := make([]Attachment, 0, len(ids))
	attachIDs := make([]string, 0, len(ids))
	for _, fileID := range ids {
		item, ok := found[fileID]
		if !ok {
			if !explicit[fileID] {
				continue
			}
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "attachment_ids", "reason": "attachment_not_found", "file_id": fileID,
			})
		}
		attachIDs = append(attachIDs, fileID)
		attachments = append(attachments, item)
	}
	if len(attachIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO topic_message_attachments (workspace_id, message_id, file_id, status)
			SELECT $1, $2, unnest($3::uuid[]), 'attached'
			ON CONFLICT (message_id, file_id) DO NOTHING`,
			topic.WorkspaceID, msg.ID, attachIDs); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	msg.Attachments = attachments
	return nil
}

func clientMessageKeyPrefix(kind, authorID string) string {
	return "client:" + kind + ":" + authorID + ":"
}

// startMessageTx persists a message, resolves its round, computes trigger work items, and updates state.
func (s *Service) startMessageTx(ctx context.Context, tx pgx.Tx, topic *topicRow, draft messageDraft) (messageResult, error) {
	if draft.DedupeKey == "" && draft.ClientMessageID != "" {
		draft.DedupeKey = clientMessageKeyPrefix(draft.AuthorKind, draft.AuthorID) + draft.ClientMessageID
	}
	if draft.DedupeKey != "" {
		existing, found, err := s.findMessageByDedupe(ctx, tx, *topic, draft.CausedBy, draft.DedupeKey)
		if err != nil {
			return messageResult{}, err
		}
		if found {
			if existing.RoundID == "" {
				return messageResult{Message: existing, Replayed: true}, nil
			}
			round, err := s.loadRound(ctx, tx, topic.WorkspaceID, topic.ID, existing.RoundID)
			if err != nil {
				return messageResult{}, err
			}
			return messageResult{
				Message: existing, Round: round, RoundIsOpen: round.State == "open", Replayed: true,
			}, nil
		}
	}
	sequence, err := sqlkit.QueryScalar[int64](ctx, tx, `
		UPDATE topics SET last_message_sequence = last_message_sequence + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING last_message_sequence`, topic.WorkspaceID, topic.ID)
	if err != nil {
		return messageResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	meta := draft.Meta
	if meta == nil {
		meta = map[string]any{}
	}
	if draft.RunID != "" {
		meta = maps.Clone(meta)
		meta["run_id"] = draft.RunID
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return messageResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "meta"})
	}
	blocksJSON := []byte("[]")
	if len(draft.Blocks) > 0 {
		blocksJSON, err = json.Marshal(draft.Blocks)
		if err != nil {
			return messageResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "blocks"})
		}
	}
	mentions := draft.Mentions
	if mentions == nil {
		mentions = []string{}
	}
	messageID := uuid.NewString()
	createdAt := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		INSERT INTO topic_messages (
			id, workspace_id, topic_id, sequence, author_kind, author_id, caused_by,
			body_format, body, mentions, state, meta, blocks, dedupe_key, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9,$10::text[]::uuid[],
			'pending',$11,$12,NULLIF($13,''),$14)`,
		messageID, topic.WorkspaceID, topic.ID, sequence, draft.AuthorKind, draft.AuthorID,
		draft.CausedBy, draft.BodyFormat, draft.Body, mentions, metaJSON, blocksJSON, draft.DedupeKey,
		createdAt); err != nil {
		return messageResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	msg := Message{
		ID: messageID, TopicID: topic.ID, Sequence: sequence, CausedBy: draft.CausedBy,
		AuthorKind: draft.AuthorKind, AuthorID: draft.AuthorID, BodyFormat: draft.BodyFormat,
		Body: draft.Body, Blocks: draft.Blocks, Mentions: mentions, State: "pending", Meta: meta,
		Attachments: []Attachment{}, CreatedAt: createdAt,
	}
	if err := s.attachFilesTx(ctx, tx, *topic, &msg, draft.AttachmentIDs, draft.BodyRefs); err != nil {
		return messageResult{}, err
	}
	var round Round
	opened := false
	if !draft.Draft {
		round, opened, err = s.resolveRoundTx(ctx, tx, *topic, msg, draft.RoundID)
		if err != nil {
			return messageResult{}, err
		}
		msg.RoundID = round.ID
		if _, err := tx.Exec(ctx, `UPDATE topic_messages SET round_id = $3 WHERE workspace_id = $1 AND id = $2`,
			topic.WorkspaceID, messageID, round.ID); err != nil {
			return messageResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	var targets []targetHit
	if draft.Trigger && !draft.Draft {
		targets, err = s.recordTriggersTx(ctx, tx, *topic, msg, round)
		if err != nil {
			return messageResult{}, err
		}
	}
	state := "processed"
	if len(targets) > 0 {
		state = "delivered"
	}
	if _, err := tx.Exec(ctx, `UPDATE topic_messages SET state = $3 WHERE workspace_id = $1 AND id = $2`,
		topic.WorkspaceID, messageID, state); err != nil {
		return messageResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	msg.State = state
	single := []Message{msg}
	if err := s.hydrateQuotes(ctx, tx, topic.WorkspaceID, draft.CausedBy, single); err != nil {
		return messageResult{}, err
	}
	msg = single[0]
	topic.LastMessageSequence = sequence
	return messageResult{
		Message: msg, Round: round, RoundOpened: opened, RoundIsOpen: round.State == "open", Targets: targets,
	}, nil
}
