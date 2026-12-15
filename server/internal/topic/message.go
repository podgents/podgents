package topic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/routing"
)

const (
	roundColumns = `
		r.id::text, r.topic_id::text, r.state, r.mode, r.opened_at, r.ended_at,
		coalesce(r.ended_by::text, ''), r.end_in_flight, r.end_cancelled, r.watermark,
		CASE WHEN r.state = 'open' THEN NOT EXISTS (
			SELECT 1 FROM topic_work_items w
			WHERE w.workspace_id = r.workspace_id AND w.topic_id = r.topic_id AND w.round_id = r.id
			  AND (w.state IN ('pending', 'claimed')
			       OR (w.state = 'completed' AND w.outcome = 'failed'))
		) ELSE false END`

	roundInsertReturning = `
		id::text, topic_id::text, state, mode, opened_at, ended_at,
		coalesce(ended_by::text, ''), end_in_flight, end_cancelled, watermark, false`

	messageColumns = `
		m.id::text, m.topic_id::text, coalesce(m.round_id::text, ''), m.sequence,
		m.author_kind, m.author_id, coalesce(m.caused_by::text, ''), m.body_format, m.body,
		coalesce(m.mentions::text[], '{}'::text[]), m.state, m.meta, m.blocks, m.created_at`

	workColumns = `
		id::text, workspace_id::text, topic_id::text, round_id::text, agent_id::text,
		source_event_key, triggers, coalesce(trigger_message_id::text, ''),
		coalesce(trigger_handoff_id::text, ''), input_watermark, origin_user_id::text,
		state, outcome, created_at, claimed_at, completed_at`
)

// messageDraft is the complete input for one message write.
type messageDraft struct {
	AuthorKind    string
	AuthorID      string
	CausedBy      string
	BodyFormat    string
	Body          string
	Blocks        []MessageBlock
	Mentions      []string
	AttachmentIDs []string
	// BodyRefs are files referenced in the body; missing files are skipped.
	BodyRefs  []string
	Meta      map[string]any
	DedupeKey string
	// ClientMessageID keeps a client message to a single row across retries with a new idempotency key.
	ClientMessageID string
	// RoundID pins the round (agent replies reuse the round of the claimed work, even if ended).
	RoundID string
	// RunID links a message posted with a run credential to that run.
	RunID string
	// When Trigger is false (system messages), no triggers are produced.
	Trigger bool
	// Draft keeps a pre-start subtopic message out of any discussion round and creates no work.
	Draft bool
}

// targetHit is an agent hit by a trigger and its sources.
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

func scanRound(row pgx.Row) (Round, error) {
	var item Round
	var endedAt *time.Time
	err := row.Scan(&item.ID, &item.TopicID, &item.State, &item.Mode, &item.OpenedAt, &endedAt,
		&item.EndedBy, &item.InFlight, &item.Cancelled, &item.Watermark, &item.Silent)
	if err != nil {
		return Round{}, err
	}
	item.OpenedAt = item.OpenedAt.UTC()
	if endedAt != nil {
		utc := endedAt.UTC()
		item.EndedAt = &utc
	}
	return item, nil
}

func (s *Service) loadRound(ctx context.Context, q rowQuerier, workspaceID, topicID, roundID string) (Round, error) {
	if _, err := uuid.Parse(roundID); err != nil {
		return Round{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := scanRound(q.QueryRow(ctx, `SELECT `+roundColumns+`
		FROM topic_rounds r WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.id = $3`,
		workspaceID, topicID, roundID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Round{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Round{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

func (s *Service) openRound(ctx context.Context, q rowQuerier, workspaceID, topicID string) (*Round, error) {
	item, err := scanRound(q.QueryRow(ctx, `SELECT `+roundColumns+`
		FROM topic_rounds r
		WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.state = 'open'`,
		workspaceID, topicID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return &item, nil
}

// currentRound returns the current round: the open one if any, else the latest (possibly ended).
func (s *Service) currentRound(ctx context.Context, q rowQuerier, workspaceID, topicID string) (*Round, error) {
	item, err := scanRound(q.QueryRow(ctx, `SELECT `+roundColumns+`
		FROM topic_rounds r
		WHERE r.workspace_id = $1 AND r.topic_id = $2
		ORDER BY (r.state = 'open') DESC, r.opened_at DESC, r.id DESC
		LIMIT 1`, workspaceID, topicID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return &item, nil
}

func (s *Service) resolveRoundTx(ctx context.Context, tx pgx.Tx, topic topicRow, msg Message, fixedRoundID string) (Round, bool, error) {
	if fixedRoundID != "" {
		round, err := s.loadRound(ctx, tx, topic.WorkspaceID, topic.ID, fixedRoundID)
		return round, false, err
	}
	open, err := s.openRound(ctx, tx, topic.WorkspaceID, topic.ID)
	if err != nil {
		return Round{}, false, err
	}
	if open != nil {
		return *open, false, nil
	}
	if msg.AuthorKind == "system" {
		// System messages (conclusion/handoff) do not open a new round: attach to the open round, else the latest.
		latest, err := s.currentRound(ctx, tx, topic.WorkspaceID, topic.ID)
		if err != nil {
			return Round{}, false, err
		}
		if latest != nil {
			return *latest, false, nil
		}
	}
	openedBy := msg.CausedBy
	if openedBy == "" && msg.AuthorKind == "user" {
		openedBy = msg.AuthorID
	}
	round, err := s.insertRoundTx(ctx, tx, topic, msg.ID, openedBy, msg.Sequence)
	if err != nil {
		return Round{}, false, err
	}
	return round, true, nil
}

// insertRoundTx opens a new discussion round with the given trigger message and input watermark.
func (s *Service) insertRoundTx(ctx context.Context, tx pgx.Tx, topic topicRow,
	triggerMessageID, openedBy string, watermark int64) (Round, error) {
	round, err := scanRound(tx.QueryRow(ctx, `
		INSERT INTO topic_rounds (
			workspace_id, topic_id, state, mode, trigger_message_id, opened_by, watermark
		) VALUES ($1,$2,'open',$3,NULLIF($4,'')::uuid,NULLIF($5,'')::uuid,$6)
		RETURNING `+roundInsertReturning,
		topic.WorkspaceID, topic.ID, topic.Mode, triggerMessageID, openedBy, watermark))
	if err != nil {
		return Round{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return round, nil
}

func scanMessage(row pgx.Row) (Message, error) {
	var item Message
	var rawMentions []string
	var rawMeta []byte
	var rawBlocks []byte
	err := row.Scan(&item.ID, &item.TopicID, &item.RoundID, &item.Sequence, &item.AuthorKind,
		&item.AuthorID, &item.CausedBy, &item.BodyFormat, &item.Body, &rawMentions, &item.State,
		&rawMeta, &rawBlocks, &item.CreatedAt)
	if err != nil {
		return Message{}, err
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

type messageQuerier interface {
	rowQuerier
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *Service) findMessageByDedupe(ctx context.Context, q messageQuerier, topic topicRow, dedupeKey string) (Message, bool, error) {
	item, err := scanMessage(q.QueryRow(ctx, `SELECT `+messageColumns+`
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.dedupe_key = $3`,
		topic.WorkspaceID, topic.ID, dedupeKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	attachments, err := s.attachments(ctx, q, topic.WorkspaceID, []string{item.ID})
	if err != nil {
		return Message{}, false, err
	}
	item.Attachments = attachments[item.ID]
	if item.Attachments == nil {
		item.Attachments = []Attachment{}
	}
	interactionsMap, err := s.interactions(ctx, q, topic.WorkspaceID, []string{item.ID})
	if err != nil {
		return Message{}, false, err
	}
	if list := interactionsMap[item.ID]; len(list) > 0 {
		item.Interactions = list
	}
	return item, true, nil
}

type attachmentQueryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// GetMessage returns a single message (with attachments) in a topic.
//
// It does not reuse ListMessages because pages only search the latest window for
// result_message_id, so replies of older runs fall out of reach. Fetch by id directly,
// with the same visibility checks.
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
	item, err := scanMessage(s.pool.QueryRow(ctx, `SELECT `+messageColumns+`
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = $3`,
		topic.WorkspaceID, topic.ID, messageID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	attachments, err := s.attachments(ctx, s.pool, topic.WorkspaceID, []string{item.ID})
	if err != nil {
		return Message{}, err
	}
	item.Attachments = attachments[item.ID]
	if item.Attachments == nil {
		item.Attachments = []Attachment{}
	}
	interactionsMap, err := s.interactions(ctx, s.pool, topic.WorkspaceID, []string{item.ID})
	if err != nil {
		return Message{}, err
	}
	if list := interactionsMap[item.ID]; len(list) > 0 {
		item.Interactions = list
	}
	return item, nil
}

func (s *Service) attachments(ctx context.Context, q attachmentQueryer, workspaceID string, messageIDs []string) (map[string][]Attachment, error) {
	out := map[string][]Attachment{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT a.message_id::text, f.id::text, f.name, f.content_type, f.size_bytes, f.checksum,
		       CASE WHEN f.deleted_at IS NULL THEN a.status ELSE 'missing' END,
		       f.uploader_id::text, a.created_at
		FROM topic_message_attachments a
		JOIN files f ON f.id = a.file_id AND f.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.message_id = ANY($2::uuid[]) AND a.status = 'attached'
		ORDER BY a.created_at, f.name`, workspaceID, messageIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var messageID string
		var item Attachment
		if err := rows.Scan(&messageID, &item.FileID, &item.Name, &item.ContentType, &item.SizeBytes,
			&item.Checksum, &item.Status, &item.UploadedBy, &item.CreatedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out[messageID] = append(out[messageID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// attachFilesTx verifies attachments belong to the workspace and are not deleted, then links
// them to the message. Only file IDs are stored; executor paths are not deliveries.
//
// `fileIDs` are explicit attachments: if missing, the whole message fails and the caller fixes it.
// `bodyRefs` are body references: if unavailable, only that reference is dropped; the body and
// the remaining attachments still go through.
func (s *Service) attachFilesTx(ctx context.Context, tx pgx.Tx, topic topicRow, msg *Message, fileIDs, bodyRefs []string) error {
	explicit := make(map[string]bool, len(fileIDs))
	ids := make([]string, 0, len(fileIDs)+len(bodyRefs))
	for _, fileID := range fileIDs {
		if explicit[fileID] {
			continue
		}
		explicit[fileID] = true
		ids = append(ids, fileID)
	}
	for _, fileID := range bodyRefs {
		if _, ok := explicit[fileID]; ok {
			continue
		}
		explicit[fileID] = false
		ids = append(ids, fileID)
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id::text, name, content_type, size_bytes, checksum, uploader_id::text, created_at
		FROM files
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND deleted_at IS NULL`,
		topic.WorkspaceID, ids)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	found := map[string]Attachment{}
	for rows.Next() {
		var item Attachment
		if err := rows.Scan(&item.FileID, &item.Name, &item.ContentType, &item.SizeBytes,
			&item.Checksum, &item.UploadedBy, &item.CreatedAt); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.Status = "attached"
		found[item.FileID] = item
	}
	if err := rows.Err(); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	attachments := make([]Attachment, 0, len(ids))
	for _, fileID := range ids {
		item, ok := found[fileID]
		if !ok {
			// Body reference unavailable: still send the body, leave the reference in the text,
			// and let the UI mark the file unavailable.
			if !explicit[fileID] {
				continue
			}
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "attachment_ids", "reason": "attachment_not_found", "file_id": fileID,
			})
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO topic_message_attachments (workspace_id, message_id, file_id, status)
			VALUES ($1,$2,$3,'attached') ON CONFLICT (message_id, file_id) DO NOTHING`,
			topic.WorkspaceID, msg.ID, fileID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		attachments = append(attachments, item)
	}
	msg.Attachments = attachments
	return nil
}

// startMessageTx writes the message, resolves the round, computes trigger work items, and
// updates delivery state in the transaction.
func (s *Service) startMessageTx(ctx context.Context, tx pgx.Tx, topic *topicRow, draft messageDraft) (messageResult, error) {
	if draft.DedupeKey == "" && draft.ClientMessageID != "" {
		draft.DedupeKey = "client:" + draft.AuthorKind + ":" + draft.AuthorID + ":" + draft.ClientMessageID
	}
	if draft.DedupeKey != "" {
		existing, found, err := s.findMessageByDedupe(ctx, tx, *topic, draft.DedupeKey)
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
	var sequence int64
	if err := tx.QueryRow(ctx, `
		UPDATE topics SET last_message_sequence = last_message_sequence + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING last_message_sequence`, topic.WorkspaceID, topic.ID).Scan(&sequence); err != nil {
		return messageResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	meta := draft.Meta
	if meta == nil {
		meta = map[string]any{}
	}
	// A message posted with a run credential records that run, so the run's result can refer to
	// this message instead of appending the tool's final output as a second one. The link lives in
	// meta rather than a foreign key: the fallback insert runs inside the run's own transaction,
	// where a key-share check on the runs row would block behind the lock that transaction holds.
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
	topic.LastMessageSequence = sequence
	return messageResult{
		Message: msg, Round: round, RoundOpened: opened, RoundIsOpen: round.State == "open",
		Targets: targets,
	}, nil
}

func (s *Service) processedWatermark(ctx context.Context, q rowQuerier, workspaceID, topicID, agentID string) (int64, error) {
	var watermark int64
	err := q.QueryRow(ctx, `
		SELECT last_processed_sequence FROM topic_agent_state
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3`,
		workspaceID, topicID, agentID).Scan(&watermark)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return watermark, nil
}

// recordTriggersTx computes trigger candidates and inserts or merges work items.
// The merge key is the event itself: mention, group-first, and other paths for one message
// yield a single work item per agent.
func (s *Service) recordTriggersTx(ctx context.Context, tx pgx.Tx, topic topicRow, msg Message, round Round) ([]targetHit, error) {
	if topic.ParentTopicID != "" && topic.StartedAt == nil {
		return nil, nil
	}
	if round.State != "open" || msg.AuthorKind == "system" {
		return nil, nil
	}
	participants, err := s.activeAgentParticipants(ctx, tx, topic.WorkspaceID, topic.ID)
	if err != nil {
		return nil, err
	}
	if len(participants) == 0 {
		return nil, nil
	}
	originUser := msg.CausedBy
	if originUser == "" && msg.AuthorKind == "user" {
		originUser = msg.AuthorID
	}
	if _, err := uuid.Parse(originUser); err != nil {
		return nil, nil
	}
	agents := map[string]participantAgent{}
	for _, participant := range participants {
		agents[participant.ID] = participant
	}
	automation := false
	if msg.Meta != nil {
		_, automation = msg.Meta["automation_run_id"].(string)
	}
	hits := map[string]map[string]bool{}
	addHit := func(agentID, trigger string) {
		if agentID == "" {
			return
		}
		// A message does not trigger its own author.
		if msg.AuthorKind == "agent" && msg.AuthorID == agentID {
			return
		}
		if hits[agentID] == nil {
			hits[agentID] = map[string]bool{}
		}
		hits[agentID][trigger] = true
	}
	usable := func(agentID string) (bool, error) {
		participant, ok := agents[agentID]
		if !ok {
			return false, nil
		}
		return s.canUse(ctx, topic.WorkspaceID, agentID, originUser,
			participant.CreatedBy == originUser)
	}
	// Automation-created topics run the recipe's chosen first target; the group's
	// first handler only wins for a real first message from a participant.
	if !automation && msg.Sequence == 1 && topic.GroupFirstHandlerID != "" && containsString(topic.GroupRoster, topic.GroupFirstHandlerID) {
		ok, err := usable(topic.GroupFirstHandlerID)
		if err != nil {
			return nil, err
		}
		if ok {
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
	// In a bot_home topic, direct human messages trigger the owning bot without requiring an @mention.
	if topic.Kind == KindBotHome && !automation && msg.AuthorKind == "user" && !agentMentioned &&
		topic.OwnerKind == "agent" && topic.OwnerID != "" {
		if _, ok := agents[topic.OwnerID]; ok {
			canRun, err := usable(topic.OwnerID)
			if err != nil {
				return nil, err
			}
			if canRun {
				addHit(topic.OwnerID, TriggerDirect)
			}
		}
	}
	if topic.Mode == "free" && !automation {
		for _, participant := range participants {
			if msg.AuthorKind == "agent" && msg.AuthorID == participant.ID {
				continue
			}
			processed, err := s.processedWatermark(ctx, tx, topic.WorkspaceID, topic.ID, participant.ID)
			if err != nil {
				return nil, err
			}
			if processed >= msg.Sequence {
				continue
			}
			ok, err := usable(participant.ID)
			if err != nil {
				return nil, err
			}
			if ok {
				addHit(participant.ID, TriggerFree)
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
	var id string
	err := tx.QueryRow(ctx, `
		INSERT INTO topic_work_items (
			workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
			trigger_message_id, trigger_handoff_id, input_watermark, origin_user_id, state
		) VALUES ($1,$2,$3,$4,$5,$6::text[],NULLIF($7,'')::uuid,NULLIF($8,'')::uuid,$9,$10,'pending')
		ON CONFLICT (workspace_id, topic_id, agent_id, source_event_key) DO NOTHING
		RETURNING id::text`,
		topic.WorkspaceID, topic.ID, round.ID, agentID, sourceKey, triggers,
		triggerMessageID, triggerHandoffID, watermark, originUserID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// Already exists: merge trigger sources; cancelled free work (round ended) is not revived.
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
	var current int64
	err := tx.QueryRow(ctx, `
		INSERT INTO topic_agent_state (workspace_id, topic_id, agent_id, last_processed_sequence)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (workspace_id, topic_id, agent_id) DO UPDATE
		SET last_processed_sequence = GREATEST(topic_agent_state.last_processed_sequence, EXCLUDED.last_processed_sequence),
		    updated_at = now()
		RETURNING last_processed_sequence`,
		workspaceID, topicID, agentID, watermark).Scan(&current)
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

func (s *Service) pendingWorkCount(ctx context.Context, q rowQuerier, workspaceID, topicID string) (int, error) {
	var count int
	if err := q.QueryRow(ctx, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND state IN ('pending', 'claimed')`,
		workspaceID, topicID).Scan(&count); err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return count, nil
}

// mentionsInBody resolves @name in an agent message body to topic participants, matching the
// composer convention: writing @name mentions that member by display name.
func (s *Service) mentionsInBody(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, workspaceID, topicID, body string) ([]string, error) {
	if !strings.Contains(body, "@") {
		return nil, nil
	}
	participants, err := s.participants(ctx, q, workspaceID, topicID)
	if err != nil {
		return nil, err
	}
	return matchBodyMentions(body, participants), nil
}

// mergeBodyMentions resolves @name references in an agent message body and merges them with explicit mentions.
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

// matchBodyMentions returns mentioned participant ids in order of appearance. At the same
// position a longer name wins, so a short name does not mis-match inside a longer mention;
// text inside an already matched span is not counted again.
func matchBodyMentions(body string, participants []Participant) []string {
	if body == "" || len(participants) == 0 {
		return nil
	}
	ordered := make([]Participant, 0, len(participants))
	for _, participant := range participants {
		if name := strings.TrimSpace(participant.Name); name != "" {
			participant.Name = name
			ordered = append(ordered, participant)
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
		for _, participant := range ordered {
			if !strings.HasPrefix(rest, participant.Name) {
				continue
			}
			key := participant.Kind + ":" + participant.ID
			if !seen[key] {
				seen[key] = true
				out = append(out, participant.ID)
			}
			index += len(participant.Name)
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// validateMentions checks @ targets: users must be workspace members; agents must already be
// topic participants (not auto-joined).
func (s *Service) validateMentions(ctx context.Context, tx pgx.Tx, topic topicRow, mentions []string) error {
	for _, mention := range mentions {
		if _, err := uuid.Parse(mention); err != nil {
			return invalid("mentions", "invalid_mention_id")
		}
		var agentName string
		err := tx.QueryRow(ctx, `
			SELECT name FROM agents WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			topic.WorkspaceID, mention).Scan(&agentName)
		switch {
		case err == nil:
			ok, err := isParticipant(ctx, tx, topic.WorkspaceID, topic.ID, "agent", mention)
			if err != nil {
				return err
			}
			if !ok {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "mentions", "reason": "agent_not_participant", "agent_id": mention,
				})
			}
		case errors.Is(err, pgx.ErrNoRows):
			if err := requireMember(ctx, tx, topic.WorkspaceID, mention); err != nil {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "mentions", "reason": "mention_not_member", "user_id": mention,
				})
			}
		default:
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	}
	return nil
}

// resumeStatusTx reactivates a topic that was finished or waiting when its person posts again.
// New input is in progress as soon as agent work is queued and stays todo while nothing runs;
// cancelled topics keep their status until someone reopens them on purpose.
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

// PostMessage sends a message: persist, then decide triggers; a public topic adds the
// user as a participant after their first successful post.
func (s *Service) PostMessage(ctx context.Context, workspaceID, topicID string, actor Actor, in MessageInput, meta RequestMeta) (Message, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Message{}, err
	}
	if err := normalizeMessageInput(&in); err != nil {
		return Message{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return Message{}, err
	}
	if err := s.authorizeVisible(ctx, tx, topic, actorUserID); err != nil {
		return Message{}, err
	}
	if actor.Kind == "agent" {
		in.Mentions, err = s.mergeBodyMentions(ctx, tx, topic, in.Body, in.Mentions)
		if err != nil {
			return Message{}, err
		}
	}
	if err := s.validateMentions(ctx, tx, topic, in.Mentions); err != nil {
		return Message{}, err
	}
	draft := topic.ParentTopicID != "" && topic.StartedAt == nil
	result, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
		AuthorKind: authorKind(actor), AuthorID: authorID(actor), CausedBy: actorUserID,
		BodyFormat: in.BodyFormat, Body: in.Body, Blocks: in.Blocks,
		Mentions: in.Mentions, AttachmentIDs: in.AttachmentIDs, BodyRefs: in.BodyRefs,
		Meta: in.Meta, ClientMessageID: in.ClientMessageID, Trigger: !draft && in.ParkGate == nil, Draft: draft, RunID: actor.RunID,
	})
	if err != nil {
		return Message{}, err
	}
	if link := in.LinkAutomation; link != nil {
		if err := s.linkAutomationMessageTx(ctx, tx, workspaceID, result.Message, link); err != nil {
			return Message{}, err
		}
	}
	if result.Replayed {
		// Rebind the existing result without re-emitting events or adding participants.
		if in.LinkAutomation != nil {
			if err := tx.Commit(ctx); err != nil {
				return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		return result.Message, nil
	}
	if in.ParkGate != nil {
		if draft {
			return Message{}, invalid("topic_id", "topic_not_started")
		}
		if err := in.ParkGate(ctx, tx, result.Message); err != nil {
			return Message{}, err
		}
	}
	if actor.Kind == "user" {
		if err := s.addPublicParticipant(ctx, tx, topic, actorUserID); err != nil {
			return Message{}, err
		}
		// A person speaking again continues the task, so a finished or waiting topic becomes
		// pending work again. Automation posts are activity from the platform, not a reply, and
		// leave the status alone.
		if _, automated := in.Meta["automation_run_id"].(string); !automated {
			if err := s.resumeStatusTx(ctx, tx, topic, len(result.Targets) > 0); err != nil {
				return Message{}, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, topic, result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	if actor.Kind == "user" {
		if _, automated := in.Meta["automation_run_id"].(string); !automated {
			s.notifyWorkflowEvent(ctx, workspaceID, topicID, "message.posted", "message:"+result.Message.ID)
		}
	}
	return result.Message, nil
}

// ListMessagesFilter narrows topic message reads by sequence bounds and optional substring query.
type ListMessagesFilter struct {
	AfterSequence int64
	ToSequence    int64
	Query         string
	Limit         int
}

const maxMessageQueryRunes = 200

// ListMessages reads messages by topic sequence.
func (s *Service) ListMessages(ctx context.Context, workspaceID, topicID, viewerID string,
	after int64, limit int) (MessageList, error) {
	return s.ListMessagesFiltered(ctx, workspaceID, topicID, viewerID, ListMessagesFilter{
		AfterSequence: after,
		Limit:         limit,
	})
}

// ListMessagesFiltered reads messages by topic sequence with optional upper sequence bound and
// case-insensitive substring matching.
func (s *Service) ListMessagesFiltered(ctx context.Context, workspaceID, topicID, viewerID string,
	filter ListMessagesFilter) (MessageList, error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return MessageList{}, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return MessageList{}, err
	}
	after := filter.AfterSequence
	if after < 0 {
		after = 0
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	toSeq := filter.ToSequence
	if toSeq > 0 && after >= toSeq {
		return MessageList{Items: []Message{}, After: after}, nil
	}
	queryText := strings.TrimSpace(filter.Query)
	if runes := []rune(queryText); len(runes) > maxMessageQueryRunes {
		queryText = string(runes[:maxMessageQueryRunes])
	}

	args := []any{workspaceID, topicID, after}
	var cond strings.Builder
	cond.WriteString("m.workspace_id = $1 AND m.topic_id = $2 AND m.sequence > $3 AND m.withdrawn_at IS NULL")
	if toSeq > 0 {
		args = append(args, toSeq)
		cond.WriteString(fmt.Sprintf(" AND m.sequence <= $%d", len(args)))
	}
	if queryText != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(queryText)
		args = append(args, "%"+escaped+"%")
		cond.WriteString(fmt.Sprintf(" AND m.body ILIKE $%d ESCAPE '\\'", len(args)))
	}
	args = append(args, limit+1)
	sqlText := fmt.Sprintf(`SELECT %s
		FROM topic_messages m
		WHERE %s
		ORDER BY m.sequence
		LIMIT $%d`, messageColumns, cond.String(), len(args))
	rows, err := s.pool.Query(ctx, sqlText, args...)
	if err != nil {
		return MessageList{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	items := make([]Message, 0)
	ids := make([]string, 0)
	for rows.Next() {
		item, err := scanMessage(rows)
		if err != nil {
			return MessageList{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		items = append(items, item)
		ids = append(ids, item.ID)
	}
	if err := rows.Err(); err != nil {
		return MessageList{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	result := MessageList{Items: items, After: after}
	if len(items) > limit {
		result.Items = items[:limit]
		result.HasMore = true
	}
	ids = ids[:0]
	for _, item := range result.Items {
		ids = append(ids, item.ID)
	}
	attachments, err := s.attachments(ctx, s.pool, workspaceID, ids)
	if err != nil {
		return MessageList{}, err
	}
	interactionsMap, err := s.interactions(ctx, s.pool, workspaceID, ids)
	if err != nil {
		return MessageList{}, err
	}
	for index := range result.Items {
		if list := attachments[result.Items[index].ID]; list != nil {
			result.Items[index].Attachments = list
		}
		if list := interactionsMap[result.Items[index].ID]; len(list) > 0 {
			result.Items[index].Interactions = list
		}
	}
	if len(result.Items) > 0 {
		result.After = result.Items[len(result.Items)-1].Sequence
	}
	return result, nil
}

// PendingTargetAgentsForMessage returns agent IDs with pending work items triggered by this message.
func (s *Service) PendingTargetAgentsForMessage(ctx context.Context, workspaceID, topicID, messageID string) ([]string, error) {
	if _, err := uuid.Parse(messageID); err != nil {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT agent_id::text
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND trigger_message_id = $3 AND state = 'pending'
		ORDER BY agent_id::text`, workspaceID, topicID, messageID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]string, 0, 2)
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

// WithdrawMessage cancels an unread user message before any agent claims or consumes it.
// Once any triggered work item is claimed/completed, any run input is consumed, or a non-cancelled
// run has read up to this message's sequence, withdrawal is rejected with conflict.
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, false)
	if err != nil {
		return Message{}, err
	}
	if err := s.authorizeVisible(ctx, tx, topic, actorUserID); err != nil {
		return Message{}, err
	}

	var withdrawnAt *time.Time
	var withdrawnBy string
	var msg Message
	var rawMentions []string
	var rawMeta []byte
	var rawBlocks []byte
	err = tx.QueryRow(ctx, `
		SELECT `+messageColumns+`, m.withdrawn_at, coalesce(m.withdrawn_by::text, '')
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = $3
		FOR UPDATE`, workspaceID, topicID, messageID).Scan(
		&msg.ID, &msg.TopicID, &msg.RoundID, &msg.Sequence, &msg.AuthorKind,
		&msg.AuthorID, &msg.CausedBy, &msg.BodyFormat, &msg.Body, &rawMentions, &msg.State,
		&rawMeta, &rawBlocks, &msg.CreatedAt, &withdrawnAt, &withdrawnBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	msg.CreatedAt = msg.CreatedAt.UTC()
	msg.Mentions = rawMentions
	if msg.Mentions == nil {
		msg.Mentions = []string{}
	}
	if len(rawMeta) > 0 {
		_ = json.Unmarshal(rawMeta, &msg.Meta)
	}
	if len(rawBlocks) > 0 {
		var blocks []MessageBlock
		if json.Unmarshal(rawBlocks, &blocks) == nil && len(blocks) > 0 {
			msg.Blocks = blocks
		}
	}
	msg.Attachments = []Attachment{}
	if msg.AuthorKind != "user" || msg.AuthorID != actorUserID {
		return Message{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_message_author"})
	}
	if withdrawnAt != nil {
		utc := withdrawnAt.UTC()
		msg.WithdrawnAt = &utc
		msg.WithdrawnBy = withdrawnBy
		return msg, nil
	}

	// Lock all work items for this message to serialize with run claiming and consumption.
	workRows, err := tx.Query(ctx, `
		SELECT state FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND trigger_message_id = $3
		FOR UPDATE`, workspaceID, topicID, messageID)
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	pendingCount := 0
	for workRows.Next() {
		var state string
		if err := workRows.Scan(&state); err != nil {
			workRows.Close()
			return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		switch state {
		case "pending":
			pendingCount++
		case "claimed", "completed":
			workRows.Close()
			return Message{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
		}
	}
	if err := workRows.Err(); err != nil {
		workRows.Close()
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	workRows.Close()
	if pendingCount == 0 {
		return Message{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
	}

	// Lock any run_inputs referencing this message to serialize with ConsumeInput.
	inputRows, err := tx.Query(ctx, `
		SELECT state FROM run_inputs
		WHERE workspace_id = $1 AND message_id = $2
		FOR UPDATE`, workspaceID, messageID)
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for inputRows.Next() {
		var state string
		if err := inputRows.Scan(&state); err != nil {
			inputRows.Close()
			return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if state == "consumed" {
			inputRows.Close()
			return Message{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
		}
	}
	if err := inputRows.Err(); err != nil {
		inputRows.Close()
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	inputRows.Close()

	var readByRun bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM runs
			WHERE workspace_id = $1 AND topic_id = $2 AND input_watermark >= $3 AND state <> 'cancelled')`,
		workspaceID, topicID, msg.Sequence).Scan(&readByRun); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if readByRun {
		return Message{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "message_already_read"})
	}

	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'cancelled', completed_at = $3
		WHERE workspace_id = $1 AND topic_id = $2 AND trigger_message_id = $4 AND state = 'pending'`,
		workspaceID, topicID, now, messageID); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM run_inputs
		WHERE workspace_id = $1 AND message_id = $2 AND state <> 'consumed'`,
		workspaceID, messageID); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_messages SET withdrawn_at = $3, withdrawn_by = $4::uuid
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, messageID, now, actorUserID); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	msg.WithdrawnAt = &now
	msg.WithdrawnBy = actorUserID
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventMessageWithdrawn,
		Source:      v1.EventSource{Kind: v1.SourceKindUser, ID: actorUserID},
		Subject:     v1.Subject{TopicID: topicID, RoundID: msg.RoundID, MessageID: msg.ID},
		Causality:   v1.Causality{TraceID: meta.TraceID, InputWatermark: msg.Sequence},
		Payload:     mustPayload(v1.MessageWithdrawnPayload{WithdrawnBy: actorUserID}),
	})
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	return msg, nil
}

// lastMessages previews the newest message of each topic for list rows: author, a flattened
// one-line excerpt and the attachment count. One query per page instead of one per row.
func (s *Service) lastMessages(ctx context.Context, workspaceID string, topicIDs []string) (map[string]LastMessage, error) {
	out := make(map[string]LastMessage, len(topicIDs))
	if len(topicIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (m.topic_id)
		       m.topic_id::text, m.author_kind, m.author_id,
		       coalesce(u.display_name, a.name, ''), m.body_format,
		       left(regexp_replace(m.body, '[[:space:]]+', ' ', 'g'), 200),
		       m.blocks,
		       (SELECT count(*) FROM topic_message_attachments f
		         WHERE f.workspace_id = m.workspace_id AND f.message_id = m.id AND f.status = 'attached'),
		       m.sequence, m.created_at
		FROM topic_messages m
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE m.workspace_id = $1 AND m.topic_id = ANY($2::uuid[]) AND m.withdrawn_at IS NULL
		ORDER BY m.topic_id, m.sequence DESC`, workspaceID, topicIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var topicID string
		var item LastMessage
		var rawBlocks []byte
		if err := rows.Scan(&topicID, &item.Kind, &item.AuthorID, &item.AuthorName, &item.BodyFormat,
			&item.Excerpt, &rawBlocks, &item.Attachments, &item.Sequence, &item.CreatedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if strings.TrimSpace(item.Excerpt) == "" && len(rawBlocks) > 0 {
			var blocks []MessageBlock
			if json.Unmarshal(rawBlocks, &blocks) == nil && len(blocks) > 0 {
				item.Excerpt = SummarizeBlocksExcerpt(blocks)
			}
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out[topicID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// RunReply returns the newest message this run posted with its own credential. A run that already
// spoke does not need the tool's final output appended as a second message.
//
// Failure notices are authored by the Agent but are not replies: a run that failed and was
// retried must still be able to post its own answer afterwards.
func (s *Service) RunReply(ctx context.Context, workspaceID, topicID, runID string) (Message, bool, error) {
	if strings.TrimSpace(runID) == "" {
		return Message{}, false, nil
	}
	item, err := scanMessage(s.pool.QueryRow(ctx, `SELECT `+messageColumns+`
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.author_kind = 'agent'
		  AND m.meta->>'run_id' = $3
		  AND coalesce(m.meta->>'type', '') <> 'run_failed'
		ORDER BY m.sequence DESC
		LIMIT 1`, workspaceID, topicID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, true, nil
}

// The message keeps the work item's round; if that round ended, it only records the message
// and produces no new free replies.
func (s *Service) AppendAgentMessage(ctx context.Context, workspaceID string, in AgentMessageInput, meta RequestMeta) (Message, error) {
	message := MessageInput{
		BodyFormat: in.BodyFormat, Body: in.Body, Blocks: in.Blocks,
		Mentions: in.Mentions, AttachmentIDs: in.AttachmentIDs,
	}
	if err := normalizeMessageInput(&message); err != nil {
		return Message{}, err
	}
	in.BodyFormat, in.Body, in.Blocks = message.BodyFormat, message.Body, message.Blocks
	in.Mentions, in.AttachmentIDs = message.Mentions, message.AttachmentIDs
	bodyRefs := message.BodyRefs
	if in.DedupeKey == "" || len(in.DedupeKey) > 160 || hasControlChars(in.DedupeKey) {
		return Message{}, invalid("dedupe_key", "dedupe_key_required")
	}
	scopedDedupeKey := "agent:" + in.AgentID + ":" + in.DedupeKey
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topic, err := s.loadTopic(ctx, tx, workspaceID, in.TopicID, true)
	if err != nil {
		return Message{}, err
	}
	// Dedupe runs before the work-state check: a repeated report of the same logical work
	// returns the first message without advancing the watermark or emitting events.
	if existing, found, err := s.findMessageByDedupe(ctx, tx, topic, scopedDedupeKey); err != nil {
		return Message{}, err
	} else if found {
		_ = tx.Rollback(ctx)
		return existing, nil
	}
	work, err := s.lockWorkTx(ctx, tx, workspaceID, in.WorkID)
	if err != nil {
		return Message{}, err
	}
	if work.TopicID != in.TopicID || work.AgentID != in.AgentID {
		return Message{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "work_id", "reason": "work_agent_or_topic_mismatch",
		})
	}
	if in.RequestedBy != "" && work.OriginUserID != in.RequestedBy {
		return Message{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "work_origin_mismatch"})
	}
	if work.State != "claimed" {
		return Message{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "work_not_claimed", "work_id": work.ID,
		})
	}
	if err := requireMember(ctx, tx, workspaceID, work.OriginUserID); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "requester_not_member"})
	}
	// Agent reply bodies may also mention people: resolve them with the same convention,
	// then validate and trigger once.
	in.Mentions, err = s.mergeBodyMentions(ctx, tx, topic, in.Body, in.Mentions)
	if err != nil {
		return Message{}, err
	}
	if err := s.validateMentions(ctx, tx, topic, in.Mentions); err != nil {
		return Message{}, err
	}
	result, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
		AuthorKind: "agent", AuthorID: in.AgentID, CausedBy: work.OriginUserID,
		BodyFormat: in.BodyFormat, Body: in.Body, Blocks: in.Blocks, Mentions: in.Mentions,
		AttachmentIDs: in.AttachmentIDs, BodyRefs: bodyRefs, DedupeKey: scopedDedupeKey, RoundID: work.RoundID,
		RunID: in.RunID, Trigger: true,
	})
	if err != nil {
		return Message{}, err
	}
	if result.Replayed {
		_ = tx.Rollback(ctx)
		return result.Message, nil
	}
	watermark, err := s.completeWorkTx(ctx, tx, work, "replied")
	if err != nil {
		return Message{}, err
	}
	if err := s.refreshMessageStateTx(ctx, tx, workspaceID, in.TopicID, work.TriggerMessageID); err != nil {
		return Message{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, topic, result, in.RunID, meta)
	s.emitProcessed(ctx, workspaceID, in.TopicID, work, in.RunID, true, watermark, meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, in.TopicID)
	return result.Message, nil
}

// RecordNoReply records a decision not to speak: no chat message, no triggers for other
// agents, but the input watermark advances.
func (s *Service) RecordNoReply(ctx context.Context, workspaceID string, in NoReplyInput, meta RequestMeta) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := s.loadTopic(ctx, tx, workspaceID, in.TopicID, true); err != nil {
		return 0, err
	}
	work, err := s.lockWorkTx(ctx, tx, workspaceID, in.WorkID)
	if err != nil {
		return 0, err
	}
	if work.TopicID != in.TopicID || work.AgentID != in.AgentID {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "work_id", "reason": "work_agent_or_topic_mismatch",
		})
	}
	if work.State == "completed" && work.Outcome == "no_reply" {
		return 0, nil
	}
	if work.State != "claimed" {
		return 0, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "work_not_claimed", "work_id": work.ID,
		})
	}
	watermark, err := s.completeWorkTx(ctx, tx, work, "no_reply")
	if err != nil {
		return 0, err
	}
	if err := s.refreshMessageStateTx(ctx, tx, workspaceID, in.TopicID, work.TriggerMessageID); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitProcessed(ctx, workspaceID, in.TopicID, work, in.RunID, false, watermark, meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, in.TopicID)
	return watermark, nil
}

// ConsumeWork is called when new input was appended to an in-flight run: the work no longer
// gets its own reply, since the same run produces the result. It advances the input watermark
// and completes the work item without fabricating a visible reply.
func (s *Service) ConsumeWork(ctx context.Context, workspaceID string, in ConsumeWorkInput, meta RequestMeta) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	work, err := s.lockWorkTx(ctx, tx, workspaceID, in.WorkID)
	if err != nil {
		return 0, err
	}
	if work.TopicID != in.TopicID || work.AgentID != in.AgentID {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "work_id", "reason": "work_agent_or_topic_mismatch",
		})
	}
	if work.State == "completed" && work.Outcome == "replied" {
		// Repeated report of already consumed work: idempotent return without advancing the
		// watermark or emitting events.
		return work.InputWatermark, nil
	}
	// Input can be consumed by an in-flight run (delivered but not claimed): both pending and
	// claimed may be closed. Other states (cancelled/completed) mean the work is over, so the
	// watermark does not advance.
	if work.State != "claimed" && work.State != "pending" {
		return 0, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "work_not_claimed", "work_id": work.ID,
		})
	}
	watermark, err := s.completeWorkTx(ctx, tx, work, "replied")
	if err != nil {
		return 0, err
	}
	if err := s.refreshMessageStateTx(ctx, tx, workspaceID, in.TopicID, work.TriggerMessageID); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitProcessed(ctx, workspaceID, in.TopicID, work, in.RunID, true, watermark, meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, in.TopicID)
	return watermark, nil
}

// CompleteRunReply closes the work item of a run that posted its own reply. The message already
// exists, so this only finishes the work, advances the input watermark, and marks the triggering
// message processed. Repeated result reports are idempotent.
func (s *Service) CompleteRunReply(ctx context.Context, workspaceID string, in CompleteRunReplyInput, meta RequestMeta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	work, err := s.lockWorkTx(ctx, tx, workspaceID, in.WorkID)
	if err != nil {
		return err
	}
	if work.TopicID != in.TopicID || work.AgentID != in.AgentID {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "work_id", "reason": "work_agent_or_topic_mismatch",
		})
	}
	if work.State == "completed" && work.Outcome == "replied" {
		// A repeated report finds the work already closed; do not advance the watermark or emit again.
		return nil
	}
	if work.State != "claimed" {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "work_not_claimed", "work_id": work.ID,
		})
	}
	watermark, err := s.completeWorkTx(ctx, tx, work, "replied")
	if err != nil {
		return err
	}
	if err := s.refreshMessageStateTx(ctx, tx, workspaceID, in.TopicID, work.TriggerMessageID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitProcessed(ctx, workspaceID, in.TopicID, work, in.RunID, true, watermark, meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, in.TopicID)
	return nil
}

// FailWork reports a work failure: Retry=true returns it to the queue for reclaim; otherwise
// it becomes a terminal failure (not disguised as processed).
func (s *Service) FailWork(ctx context.Context, workspaceID string, in FailWorkInput) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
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
	if in.Retry {
		if _, err := tx.Exec(ctx, `
			UPDATE topic_work_items SET state = 'pending', claimed_at = NULL
			WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`, workspaceID, work.ID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE topic_work_items SET state = 'completed', outcome = 'failed', completed_at = now()
			WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`, workspaceID, work.ID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.refreshMessageStateTx(ctx, tx, workspaceID, work.TopicID, work.TriggerMessageID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if !in.Retry {
		s.emitSilenceIfNeeded(ctx, workspaceID, work.TopicID)
	}
	return nil
}

func (s *Service) lockWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) (WorkItem, error) {
	if _, err := uuid.Parse(workID); err != nil {
		return WorkItem{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := scanWorkItem(tx.QueryRow(ctx, `SELECT `+workColumns+`
		FROM topic_work_items WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, workID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkItem{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return WorkItem{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

func (s *Service) completeWorkTx(ctx context.Context, tx pgx.Tx, work WorkItem, outcome string) (int64, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'completed', outcome = $3, completed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state IN ('claimed', 'pending')`,
		work.WorkspaceID, work.ID, outcome); err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.advanceWatermarkTx(ctx, tx, work.WorkspaceID, work.TopicID, work.AgentID, work.InputWatermark)
}

func scanWorkItem(row pgx.Row) (WorkItem, error) {
	var item WorkItem
	var claimedAt, completedAt *time.Time
	err := row.Scan(&item.ID, &item.WorkspaceID, &item.TopicID, &item.RoundID, &item.AgentID,
		&item.SourceEventKey, &item.Triggers, &item.TriggerMessageID, &item.TriggerHandoffID,
		&item.InputWatermark, &item.OriginUserID, &item.State, &item.Outcome, &item.CreatedAt,
		&claimedAt, &completedAt)
	if err != nil {
		return WorkItem{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if claimedAt != nil {
		utc := claimedAt.UTC()
		item.ClaimedAt = &utc
	}
	if completedAt != nil {
		utc := completedAt.UTC()
		item.CompletedAt = &utc
	}
	if item.Triggers == nil {
		item.Triggers = []string{}
	}
	return item, nil
}

// ClaimWorkTx claims a specific pending work item inside the caller's transaction, with the
// same semantics as ClaimNextWork: at most one claimed item per topic and agent (backed by a
// partial unique index). It lets the caller claim work and create the run in one transaction,
// so a failed run creation cannot leave an orphaned claimed item.
func (s *Service) ClaimWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) (WorkItem, bool, error) {
	item, err := scanWorkItem(tx.QueryRow(ctx, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND id = $2 AND state = 'pending'
		FOR UPDATE SKIP LOCKED`, workspaceID, workID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkItem{}, false, nil
	}
	if err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'claimed', claimed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state = 'pending'`, workspaceID, item.ID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return WorkItem{}, false, nil
		}
		return WorkItem{}, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.State = "claimed"
	now := s.now().UTC()
	item.ClaimedAt = &now
	return item, true, nil
}

// FailWorkTx reports a work failure inside the caller's transaction: Retry=true returns it to
// pending, otherwise it becomes a terminal failure. It closes the run and the work item in one
// transaction, so a failed run cannot leave the item stuck in claimed. Events and silence are
// emitted by the caller after commit (a terminal failure keeps the round from showing silence).
func (s *Service) FailWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string, retry bool) error {
	if _, err := uuid.Parse(workID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if retry {
		if _, err := tx.Exec(ctx, `
			UPDATE topic_work_items SET state = 'pending', claimed_at = NULL
			WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`, workspaceID, workID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'completed', outcome = 'failed', completed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`, workspaceID, workID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// CancelWorkTx marks the work item of a user-cancelled run as cancelled.
// Only claimed items change; completed or cancelled items are not rewritten by a cancellation.
func (s *Service) CancelWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) error {
	if _, err := uuid.Parse(workID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'cancelled', completed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`, workspaceID, workID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// ClaimNextWork is the claim entry point: at most one claimed item per topic and agent.
func (s *Service) ClaimNextWork(ctx context.Context, workspaceID, topicID, agentID string) (WorkItem, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var claimed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM topic_work_items
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'claimed')`,
		workspaceID, topicID, agentID).Scan(&claimed); err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if claimed {
		return WorkItem{}, false, nil
	}
	item, err := scanWorkItem(tx.QueryRow(ctx, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'pending'
		ORDER BY input_watermark, created_at, id
		LIMIT 1
		FOR UPDATE SKIP LOCKED`, workspaceID, topicID, agentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkItem{}, false, nil
	}
	if err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'claimed', claimed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND state = 'pending'`, workspaceID, item.ID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// The same topic and agent already has a claimed work item (concurrent claim); skip.
			_ = tx.Rollback(ctx)
			return WorkItem{}, false, nil
		}
		return WorkItem{}, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.State = "claimed"
	now := s.now().UTC()
	item.ClaimedAt = &now
	return item, true, nil
}

// ListWork returns the topic's work items for pending/delivered display and reconciliation.
func (s *Service) ListWork(ctx context.Context, workspaceID, topicID, viewerID string) ([]WorkItem, error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2
		ORDER BY created_at, id`, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]WorkItem, 0)
	for rows.Next() {
		item, err := scanWorkItem(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// EndRound ends automatic replies for this round: it cancels only not-started free replies and
// keeps explicit and in-flight work.
func (s *Service) EndRound(ctx context.Context, workspaceID, topicID, roundID string, actor Actor, meta RequestMeta) (Round, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Round{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Round{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return Round{}, err
	}
	if err := s.authorizeActorVisible(ctx, tx, topic, actor, actorUserID); err != nil {
		return Round{}, err
	}
	kind, participantID := participantIsAgent(actor, actorUserID)
	ok, err := isParticipant(ctx, tx, workspaceID, topicID, kind, participantID)
	if err != nil {
		return Round{}, err
	}
	if !ok {
		return Round{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
	}
	round, err := scanRound(tx.QueryRow(ctx, `SELECT `+roundColumns+`
		FROM topic_rounds r
		WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.id = $3 FOR UPDATE OF r`,
		workspaceID, topicID, roundID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Round{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Round{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if round.State == "ended" {
		return round, nil
	}
	cancelled, err := tx.Exec(ctx, `
		UPDATE topic_work_items
		SET state = 'cancelled', completed_at = now()
		WHERE workspace_id = $1 AND topic_id = $2 AND round_id = $3 AND state = 'pending'
		  AND NOT (triggers && $4::text[])`, workspaceID, topicID, roundID, explicitTriggers)
	if err != nil {
		return Round{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	var inFlight int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND round_id = $3 AND state = 'claimed'`,
		workspaceID, topicID, roundID).Scan(&inFlight); err != nil {
		return Round{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	endedAt := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE topic_rounds
		SET state = 'ended', ended_at = $4, ended_by = $5, end_in_flight = $6, end_cancelled = $7
		WHERE workspace_id = $1 AND topic_id = $2 AND id = $3`,
		workspaceID, topicID, roundID, endedAt, actorUserID, inFlight, cancelled.RowsAffected()); err != nil {
		return Round{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.round_ended", "topic", topicID, map[string]any{
		"round_id": roundID, "in_flight": inFlight, "cancelled_free_replies": cancelled.RowsAffected(),
	}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Round{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventRoundEnded,
		Source:      sourceFor(actor),
		Subject:     v1.Subject{TopicID: topicID, RoundID: roundID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Payload: mustPayload(v1.RoundEndedPayload{
			EndedBy: actorUserID, InFlight: inFlight, Cancelled: int(cancelled.RowsAffected()),
		}),
	})
	round.State = "ended"
	round.EndedAt = &endedAt
	round.EndedBy = actorUserID
	round.InFlight = inFlight
	round.Cancelled = int(cancelled.RowsAffected())
	round.Silent = false
	return round, nil
}

// Handoff evaluates the topic's creation-time routing rules and passes work to
// the resulting agent. The declared outcome selects the rule; a choose rule uses
// the caller's target. Repeated requests dedupe by dedupe_key.
func (s *Service) Handoff(ctx context.Context, workspaceID string, actor Actor, in HandoffInput, meta RequestMeta) (HandoffResult, error) {
	originUser, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return HandoffResult{}, err
	}
	if in.RequestedBy != "" {
		originUser = in.RequestedBy
	}
	if err := requireMember(ctx, s.pool, workspaceID, originUser); err != nil {
		return HandoffResult{}, err
	}
	if in.FromAgentID == "" && actor.Kind == "agent" {
		in.FromAgentID = actor.ID
	}
	in.FromAgentID = strings.TrimSpace(in.FromAgentID)
	in.ToAgentID = strings.TrimSpace(in.ToAgentID)
	in.Outcome = strings.TrimSpace(in.Outcome)
	in.Note = strings.TrimSpace(in.Note)
	if in.FromAgentID == "" {
		return HandoffResult{}, invalid("from_agent_id", "from_agent_required")
	}
	if _, err := uuid.Parse(in.FromAgentID); err != nil {
		return HandoffResult{}, invalid("from_agent_id", "invalid_uuid")
	}
	if in.ToAgentID != "" {
		if _, err := uuid.Parse(in.ToAgentID); err != nil {
			return HandoffResult{}, invalid("to_agent_id", "invalid_uuid")
		}
		if in.FromAgentID == in.ToAgentID {
			return HandoffResult{}, invalid("to_agent_id", "handoff_to_self")
		}
	}
	if actor.Kind == "agent" && actor.ID != in.FromAgentID {
		return HandoffResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "handoff_source_mismatch"})
	}
	if len([]rune(in.Outcome)) > 40 || hasControlChars(in.Outcome) {
		return HandoffResult{}, invalid("outcome", "invalid_outcome")
	}
	if len([]rune(in.Note)) > 2000 {
		return HandoffResult{}, invalid("note", "note_too_long")
	}
	if err := normalizeHandoffDedupeKey(&in); err != nil {
		return HandoffResult{}, err
	}
	scopedDedupeKey := "agent:" + in.FromAgentID + ":" + in.DedupeKey

	snapshot, err := s.loadTopic(ctx, s.pool, workspaceID, in.TopicID, false)
	if err != nil {
		return HandoffResult{}, err
	}
	if snapshot.GroupID == "" {
		return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "topic_has_no_work_group"})
	}
	if in.SourceRunID != "" && in.AutomationRunID == "" {
		origin, err := s.automationRunForSource(ctx, workspaceID, snapshot.ID, in.SourceRunID)
		if err != nil {
			return HandoffResult{}, err
		}
		in.AutomationRunID = origin
	}
	if snapshot.Visibility == "private" {
		ok, err := isParticipant(ctx, s.pool, workspaceID, snapshot.ID, "user", originUser)
		if err != nil {
			return HandoffResult{}, err
		}
		if !ok {
			return HandoffResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "requester_not_participant"})
		}
	}
	if existing, found, err := s.existingHandoffDecision(ctx, s.pool, workspaceID, snapshot.ID, scopedDedupeKey, in); err != nil {
		return HandoffResult{}, err
	} else if found {
		if existing.Decision.Action == routing.ActionAutomation && in.AutomationRunID != "" {
			return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "automation_recursion",
			})
		}
		if existing.Decision.Action == routing.ActionAutomation && existing.Decision.WorkflowRunID == "" {
			return s.startDecisionAutomation(ctx, workspaceID, snapshot.ID, existing)
		}
		return existing, nil
	}

	judgeContext := ""
	for _, rule := range snapshot.GroupRoutingRules {
		if rule.When.Kind == routing.WhenJudge && in.Outcome == "" {
			judgeContext, err = s.routingContext(ctx, workspaceID, snapshot.ID, in.Note)
			if err != nil {
				return HandoffResult{}, err
			}
			break
		}
	}
	decision, err := routing.Decide(ctx, snapshot.GroupRoutingRules, routing.Input{
		Outcome: in.Outcome, Note: in.Note, ToAgentID: in.ToAgentID,
		Roster: snapshot.GroupRoster, JudgeContext: judgeContext,
	}, s.routingJudge)
	if err != nil {
		return HandoffResult{}, routing.APIError(err)
	}
	if decision.Action == routing.ActionAutomation && in.AutomationRunID != "" {
		return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "automation_recursion",
		})
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return HandoffResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	topic, err := s.loadTopic(ctx, tx, workspaceID, in.TopicID, true)
	if err != nil {
		return HandoffResult{}, err
	}
	if topic.GroupID == "" {
		return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "topic_has_no_work_group"})
	}
	if existing, found, err := s.existingHandoffDecision(ctx, tx, workspaceID, topic.ID, scopedDedupeKey, in); err != nil {
		return HandoffResult{}, err
	} else if found {
		return existing, nil
	}
	if topic.Visibility == "private" {
		ok, err := isParticipant(ctx, tx, workspaceID, topic.ID, "user", originUser)
		if err != nil {
			return HandoffResult{}, err
		}
		if !ok {
			return HandoffResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "requester_not_participant"})
		}
	}
	fromOK, err := isParticipant(ctx, tx, workspaceID, topic.ID, "agent", in.FromAgentID)
	if err != nil {
		return HandoffResult{}, err
	}
	if !fromOK {
		return HandoffResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_not_participant"})
	}
	target := ""
	if len(decision.AgentIDs) == 1 {
		target = decision.AgentIDs[0]
	}
	if decision.Action == routing.ActionHandoff || decision.Action == routing.ActionChoose {
		if target == "" {
			return HandoffResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "handoff_target_missing"})
		}
		if target == in.FromAgentID {
			return HandoffResult{}, invalid("to_agent_id", "handoff_to_self")
		}
		if !containsString(topic.GroupRoster, target) {
			return HandoffResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "handoff_target_not_in_roster"})
		}
		toOK, err := isParticipant(ctx, tx, workspaceID, topic.ID, "agent", target)
		if err != nil {
			return HandoffResult{}, err
		}
		if !toOK {
			return HandoffResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_not_participant"})
		}
		brief, err := loadAgentBrief(ctx, tx, workspaceID, target)
		if err != nil {
			return HandoffResult{}, err
		}
		usable, err := s.canUse(ctx, workspaceID, target, originUser, brief.CreatedBy == originUser)
		if err != nil {
			return HandoffResult{}, err
		}
		if !usable {
			return HandoffResult{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": target})
		}
	}
	if in.SourceRunID != "" {
		var found bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM runs
				WHERE workspace_id = $1 AND id = $2 AND topic_id = $3 AND agent_id = $4)`,
			workspaceID, in.SourceRunID, topic.ID, in.FromAgentID).Scan(&found); err != nil {
			return HandoffResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if !found {
			return HandoffResult{}, invalid("source_run_id", "source_run_mismatch")
		}
	}
	round, err := s.currentRound(ctx, tx, workspaceID, topic.ID)
	if err != nil {
		return HandoffResult{}, err
	}
	if round == nil {
		return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "round_unavailable"})
	}
	var handoffs int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM topic_handoffs
		WHERE workspace_id = $1 AND topic_id = $2 AND created_at >= $3`,
		workspaceID, topic.ID, round.OpenedAt).Scan(&handoffs); err != nil {
		return HandoffResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if handoffs >= maxHandoffsPerRound {
		return HandoffResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "handoff_chain_limit", "limit": maxHandoffsPerRound,
		})
	}
	decisionID := uuid.NewString()
	reason := decision.Condition
	if reason == "" {
		reason = decision.DecidedBy
	}
	inputText := decision.InputText
	if inputText == "" {
		inputText = "{}"
	}
	var createdAt time.Time
	if err := tx.QueryRow(ctx, `
		INSERT INTO topic_routing_decisions (
			id, workspace_id, topic_id, round_id, source_run_id, from_agent_id,
			rule_id, outcome, action, target_agent_ids, automation_id, decided_by, input_digest,
			input_text, reason, dedupe_key, created_by
		) VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10::text[]::uuid[],
			NULLIF($11,'')::uuid,$12,$13,$14::jsonb,$15,$16,$17)
		RETURNING created_at`,
		decisionID, workspaceID, topic.ID, round.ID, in.SourceRunID, in.FromAgentID,
		decision.RuleID, decision.Outcome, decision.Action, decision.AgentIDs,
		decision.AutomationID, decision.DecidedBy, decision.InputDigest, inputText, reason, scopedDedupeKey,
		originUser).Scan(&createdAt); err != nil {
		return HandoffResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	result := HandoffResult{Decision: RoutingDecision{
		ID: decisionID, TopicID: topic.ID, RoundID: round.ID, SourceRunID: in.SourceRunID,
		FromAgentID: in.FromAgentID, RuleID: decision.RuleID, Outcome: decision.Outcome,
		Action: decision.Action, TargetAgentIDs: decision.AgentIDs, AutomationID: decision.AutomationID,
		DecidedBy: decision.DecidedBy, InputDigest: decision.InputDigest, Reason: reason,
		CreatedAt: createdAt.UTC(),
	}}
	if decision.Action == routing.ActionHandoff || decision.Action == routing.ActionChoose {
		handoffID := uuid.NewString()
		message, err := s.startMessageTx(ctx, tx, &topic, messageDraft{
			AuthorKind: "system", AuthorID: "system", CausedBy: originUser,
			BodyFormat: "markdown", Body: in.Note, RoundID: round.ID, Trigger: false,
			Meta: handoffMeta(map[string]any{
				"type": "handoff", "handoff_id": handoffID, "decision_id": decisionID,
				"from_agent_id": in.FromAgentID, "to_agent_id": target,
				"rule_id": decision.RuleID, "outcome": decision.Outcome, "action": decision.Action,
			}, in.AutomationRunID),
		})
		if err != nil {
			return HandoffResult{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO topic_handoffs (
				id, workspace_id, topic_id, from_agent_id, to_agent_id, source_run_id,
				note, dedupe_key, created_by, message_id, decision_id
			) VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,$10,$11)`,
			handoffID, workspaceID, topic.ID, in.FromAgentID, target, in.SourceRunID,
			in.Note, scopedDedupeKey, originUser, message.Message.ID, decisionID); err != nil {
			return HandoffResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := s.recordWorkItemTx(ctx, tx, topic, message.Round, target,
			[]string{TriggerGroupHandoff}, "handoff:"+handoffID, message.Message.ID, handoffID,
			message.Message.Sequence, originUser); err != nil {
			return HandoffResult{}, err
		}
		work, _, err := s.workBySourceKey(ctx, tx, workspaceID, topic.ID, target, "handoff:"+handoffID)
		if err != nil {
			return HandoffResult{}, err
		}
		result.HandoffID = handoffID
		result.MessageID = message.Message.ID
		result.WorkItem = &work
		if in.LinkAutomation != nil {
			if err := in.LinkAutomation(tx, topic.ID, work.ID, decisionID); err != nil {
				return HandoffResult{}, err
			}
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.handoff", "topic", topic.ID, map[string]any{
			"from_agent_id": in.FromAgentID, "to_agent_id": target, "handoff_id": handoffID,
			"decision_id": decisionID, "rule_id": decision.RuleID, "outcome": decision.Outcome,
		}, meta)
		if err := tx.Commit(ctx); err != nil {
			return HandoffResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitMessageEvents(ctx, topic, message, "", meta)
		s.emitSilenceIfNeeded(ctx, workspaceID, topic.ID)
		if in.AutomationRunID == "" {
			s.notifyWorkflowEvent(ctx, workspaceID, topic.ID, "handoff.created", "handoff:"+handoffID)
		}
		return result, nil
	}
	if in.LinkAutomation != nil {
		if err := in.LinkAutomation(tx, topic.ID, "", decisionID); err != nil {
			return HandoffResult{}, err
		}
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.handoff", "topic", topic.ID, map[string]any{
		"from_agent_id": in.FromAgentID, "decision_id": decisionID,
		"rule_id": decision.RuleID, "outcome": decision.Outcome, "action": decision.Action,
		"automation_id": decision.AutomationID,
	}, meta)
	if err := tx.Commit(ctx); err != nil {
		return HandoffResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if decision.Action == routing.ActionAutomation {
		return s.startDecisionAutomation(ctx, workspaceID, topic.ID, result)
	}
	return result, nil
}

// startDecisionAutomation launches the workflow chosen by an automation rule and
// records its run on the decision.
func (s *Service) startDecisionAutomation(ctx context.Context, workspaceID, topicID string, result HandoffResult) (HandoffResult, error) {
	if s.workflowEvents == nil {
		return result, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "automation_unavailable"})
	}
	runID, err := s.workflowEvents.StartAutomation(ctx, workspaceID, topicID,
		result.Decision.AutomationID, result.Decision.ID)
	if err != nil {
		return result, err
	}
	result.Decision.WorkflowRunID = runID
	return result, nil
}

// automationRunForSource resolves the workflow origin behind an agent handoff.
// A run triggered by an automation message, or by a handoff created by a
// workflow, must not start another rule automation.
func (s *Service) automationRunForSource(ctx context.Context, workspaceID, topicID, sourceRunID string) (string, error) {
	var trigger, messageID, handoffID string
	err := s.pool.QueryRow(ctx, `
		SELECT r.trigger, coalesce(w.trigger_message_id::text, ''), coalesce(w.trigger_handoff_id::text, '')
		FROM runs r
		JOIN topic_work_items w ON w.id = r.work_item_id
		WHERE r.workspace_id = $1 AND r.id = $2 AND r.topic_id = $3`,
		workspaceID, sourceRunID, topicID).Scan(&trigger, &messageID, &handoffID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if trigger == TriggerAutomation {
		var origin string
		if messageID != "" {
			_ = s.pool.QueryRow(ctx, `SELECT coalesce(meta->>'automation_run_id', '')
				FROM topic_messages WHERE workspace_id = $1 AND id = $2`,
				workspaceID, messageID).Scan(&origin)
		}
		if origin != "" {
			return origin, nil
		}
		return "run:" + sourceRunID, nil
	}
	if handoffID != "" {
		var origin string
		_ = s.pool.QueryRow(ctx, `
			SELECT coalesce(m.meta->>'automation_run_id', '')
			FROM topic_handoffs h
			JOIN topic_messages m ON m.id = h.message_id AND m.workspace_id = h.workspace_id
			WHERE h.workspace_id = $1 AND h.id = $2`,
			workspaceID, handoffID).Scan(&origin)
		return origin, nil
	}
	return "", nil
}

// handoffMeta adds the automation origin when a workflow created the handoff.
func handoffMeta(meta map[string]any, automationRunID string) map[string]any {
	if automationRunID != "" {
		meta["automation_run_id"] = automationRunID
	}
	return meta
}

// normalizeHandoffDedupeKey derives a stable key when the caller omits one.
func normalizeHandoffDedupeKey(in *HandoffInput) error {
	in.DedupeKey = strings.TrimSpace(in.DedupeKey)
	if in.DedupeKey == "" {
		if in.SourceRunID == "" && in.Outcome == "" && in.ToAgentID == "" {
			return invalid("dedupe_key", "dedupe_key_required")
		}
		seed := strings.Join([]string{in.SourceRunID, in.Outcome, in.ToAgentID}, "\x00")
		sum := sha256.Sum256([]byte(seed))
		in.DedupeKey = "auto:" + hex.EncodeToString(sum[:8])
	}
	if len(in.DedupeKey) > 160 || hasControlChars(in.DedupeKey) {
		return invalid("dedupe_key", "dedupe_key_required")
	}
	return nil
}

// existingHandoffDecision returns the result of an earlier request with the same
// dedupe key and rejects reuse for a different outcome or target.
func (s *Service) existingHandoffDecision(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, workspaceID, topicID, dedupeKey string, in HandoffInput) (HandoffResult, bool, error) {
	decision, found, err := scanRoutingDecision(q.QueryRow(ctx, `
		SELECT id::text, topic_id::text, coalesce(round_id::text, ''),
		       coalesce(source_run_id::text, ''), from_agent_id::text, rule_id, outcome, action,
		       target_agent_ids::text[], coalesce(automation_id::text, ''),
		       coalesce(workflow_run_id::text, ''), decided_by, input_digest, reason, created_at
		FROM topic_routing_decisions
		WHERE workspace_id = $1 AND topic_id = $2 AND dedupe_key = $3`,
		workspaceID, topicID, dedupeKey))
	if err != nil || !found {
		return HandoffResult{}, found, err
	}
	if in.Outcome != "" && decision.Outcome != "" && !strings.EqualFold(in.Outcome, decision.Outcome) {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "handoff_dedupe_key_reused_with_different_outcome",
		})
	}
	if in.ToAgentID != "" && len(decision.TargetAgentIDs) == 1 && in.ToAgentID != decision.TargetAgentIDs[0] {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "handoff_dedupe_key_reused_with_different_target",
		})
	}
	result := HandoffResult{Decision: decision}
	if decision.Action == routing.ActionEnd || len(decision.TargetAgentIDs) != 1 {
		return result, true, nil
	}
	target := decision.TargetAgentIDs[0]
	var handoffID, messageID string
	err = q.QueryRow(ctx, `
		SELECT id::text, coalesce(message_id::text, '') FROM topic_handoffs
		WHERE workspace_id = $1 AND topic_id = $2 AND decision_id = $3
		ORDER BY created_at DESC LIMIT 1`, workspaceID, topicID, decision.ID).Scan(&handoffID, &messageID)
	if errors.Is(err, pgx.ErrNoRows) {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "handoff_missing"})
	}
	if err != nil {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	work, found, err := s.workBySourceKey(ctx, q, workspaceID, topicID, target, "handoff:"+handoffID)
	if err != nil {
		return HandoffResult{}, false, err
	}
	if !found {
		return HandoffResult{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "handoff_work_missing"})
	}
	result.HandoffID, result.MessageID, result.WorkItem = handoffID, messageID, &work
	return result, true, nil
}

func scanRoutingDecision(row pgx.Row) (RoutingDecision, bool, error) {
	var item RoutingDecision
	err := row.Scan(&item.ID, &item.TopicID, &item.RoundID, &item.SourceRunID, &item.FromAgentID,
		&item.RuleID, &item.Outcome, &item.Action, &item.TargetAgentIDs, &item.AutomationID,
		&item.WorkflowRunID, &item.DecidedBy, &item.InputDigest, &item.Reason, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RoutingDecision{}, false, nil
	}
	if err != nil {
		return RoutingDecision{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if item.TargetAgentIDs == nil {
		item.TargetAgentIDs = []string{}
	}
	return item, true, nil
}

// routingContext builds the text a judge rule can inspect: the handoff note plus
// the newest messages in the topic. It is bounded before the helper model sees it.
func (s *Service) routingContext(ctx context.Context, workspaceID, topicID, note string) (string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT body FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2
		ORDER BY sequence DESC LIMIT 20`, workspaceID, topicID)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	parts := make([]string, 0, 20)
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		parts = append(parts, body)
	}
	if err := rows.Err(); err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	for left, right := 0, len(parts)-1; left < right; left, right = left+1, right-1 {
		parts[left], parts[right] = parts[right], parts[left]
	}
	text := "交接说明：\n" + note + "\n\n最近消息：\n" + strings.Join(parts, "\n---\n")
	return truncateWithEllipsis(text, 12000), nil
}

// routingJudge asks the helper model for a yes/no decision. Without a model the
// condition is reported as undetermined instead of being guessed.
func (s *Service) routingJudge(ctx context.Context, condition, contextText string) (bool, error) {
	if s.titles == nil || !s.titles.Enabled() {
		return false, routing.ErrUndetermined
	}
	timeout := s.titleTimeout
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	judgeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	answer, err := s.titles.GenerateText(judgeCtx,
		"You decide a natural-language routing condition for a work group. Answer with exactly one word: YES or NO. Use only the supplied context.",
		"Condition:\n"+condition+"\n\nContext:\n"+contextText)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "yes", "true", "是":
		return true, nil
	case "no", "false", "否":
		return false, nil
	}
	return false, routing.ErrUndetermined
}

func (s *Service) workBySourceKey(ctx context.Context, q rowQuerier, workspaceID, topicID, agentID, sourceKey string) (WorkItem, bool, error) {
	item, err := scanWorkItem(q.QueryRow(ctx, `SELECT `+workColumns+`
		FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND source_event_key = $4`,
		workspaceID, topicID, agentID, sourceKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkItem{}, false, nil
	}
	if err != nil {
		return WorkItem{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, true, nil
}

// emitMessageEvents emits message, delivery, and round-opened events after commit.
func (s *Service) emitMessageEvents(ctx context.Context, topic topicRow, result messageResult, runID string, meta RequestMeta) {
	trace := traceOr(meta.TraceID, meta.RequestID)
	if result.RoundOpened {
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: topic.WorkspaceID,
			Type:        v1.EventRoundOpened,
			Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:     v1.Subject{TopicID: topic.ID, RoundID: result.Round.ID},
			Causality:   v1.Causality{TraceID: trace},
			Payload: mustPayload(v1.RoundOpenedPayload{
				TriggerMessageID: result.Message.ID, Mode: result.Round.Mode,
			}),
		})
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: topic.WorkspaceID,
		Type:        v1.EventMessageCreated,
		Source:      messageSource(result.Message),
		Subject:     v1.Subject{TopicID: topic.ID, RoundID: result.Message.RoundID, MessageID: result.Message.ID},
		Causality:   v1.Causality{TraceID: trace, CorrelationID: result.Message.ID},
		Payload: mustPayload(v1.MessageCreatedPayload{
			Kind: result.Message.AuthorKind, AuthorID: result.Message.AuthorID,
			BodyFormat: result.Message.BodyFormat, AgentRunID: runID, VisibleTo: visibleTo(topic),
		}),
	})
	for _, target := range result.Targets {
		if !target.Created {
			continue
		}
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: topic.WorkspaceID,
			Type:        v1.EventMessageDelivered,
			Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:     v1.Subject{TopicID: topic.ID, MessageID: result.Message.ID, AgentID: target.AgentID},
			Causality:   v1.Causality{TraceID: trace, CorrelationID: result.Message.ID, InputWatermark: result.Message.Sequence},
			Payload:     mustPayload(v1.MessageDeliveredPayload{Status: v1.MessageDelivered}),
		})
	}
}

func messageSource(msg Message) v1.EventSource {
	switch msg.AuthorKind {
	case "agent":
		return v1.EventSource{Kind: v1.SourceKindAgent, ID: msg.AuthorID}
	case "user":
		return v1.EventSource{Kind: v1.SourceKindUser, ID: msg.AuthorID}
	default:
		return v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"}
	}
}

func (s *Service) emitProcessed(ctx context.Context, workspaceID, topicID string, work WorkItem,
	runID string, reply bool, watermark int64, meta RequestMeta) {
	if work.TriggerMessageID == "" {
		return
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventMessageProcessed,
		Source:      v1.EventSource{Kind: v1.SourceKindAgent, ID: work.AgentID},
		Subject: v1.Subject{
			TopicID: topicID, MessageID: work.TriggerMessageID, AgentID: work.AgentID,
			RunID: runID, RoundID: work.RoundID,
		},
		Causality: v1.Causality{
			TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: work.SourceEventKey,
			InputWatermark: watermark,
		},
		Payload: mustPayload(v1.MessageProcessedPayload{
			Watermark: watermark, RunID: runID, Reply: reply,
		}),
	})
}

// emitSilenceIfNeeded broadcasts silence when the current round has no pending or claimed work
// and no failed placeholder. Silence is derived, not topic completion, and changes no agent state.
func (s *Service) emitSilenceIfNeeded(ctx context.Context, workspaceID, topicID string) {
	var roundID string
	var watermark int64
	err := s.pool.QueryRow(ctx, `
		WITH open_round AS (
			SELECT r.id, r.silent_watermark, t.last_message_sequence AS watermark
			FROM topic_rounds r
			JOIN topics t ON t.id = r.topic_id AND t.workspace_id = r.workspace_id
			WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.state = 'open'
			  AND r.silent_watermark < t.last_message_sequence
		), blocked AS (
			SELECT 1
			FROM topic_work_items w
			JOIN open_round o ON o.id = w.round_id
			WHERE w.workspace_id = $1 AND w.topic_id = $2
			  AND (w.state IN ('pending', 'claimed')
			       OR (w.state = 'completed' AND w.outcome = 'failed'))
		)
		UPDATE topic_rounds r SET silent_watermark = o.watermark
		FROM open_round o
		WHERE r.id = o.id AND NOT EXISTS (SELECT 1 FROM blocked)
		RETURNING r.id::text, o.watermark`, workspaceID, topicID).Scan(&roundID, &watermark)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.Error("topic_silence_check_failed", "error", err, "workspace_id", workspaceID, "topic_id", topicID)
		}
		return
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventRoundSilent,
		Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject:     v1.Subject{TopicID: topicID, RoundID: roundID},
		Causality:   v1.Causality{TraceID: uuid.NewString(), InputWatermark: watermark},
		Payload:     mustPayload(v1.RoundSilentPayload{Watermark: watermark}),
	})
}
