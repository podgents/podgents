package topic

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	metaReplyToMessageID = "reply_to_message_id"
	metaReplyToSequence  = "reply_to_sequence"
	maxQuoteExcerptRunes = 160
)

var (
	quoteFencedCodePattern   = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")
	quoteAttachImagePattern  = regexp.MustCompile(`!\[([^\]]*)\]\(\s*attachment:[0-9a-fA-F-]{36}\s*\)`)
	quoteAttachLinkPattern   = regexp.MustCompile(`\[([^\]]*)\]\(\s*attachment:[0-9a-fA-F-]{36}\s*\)`)
	quoteMarkdownLinkPattern = regexp.MustCompile(`!?\[([^\]]+)\]\([^)]+\)`)
)

type quoteLocator struct {
	MessageID string
	Sequence  int64
}

// resolveQuoteTargetTx validates that a quoted message exists in the same topic,
// has not been withdrawn, and is a normal human or agent message.
func (s *Service) resolveQuoteTargetTx(ctx context.Context, tx pgx.Tx, topic topicRow, messageID string) (*quoteLocator, error) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return nil, nil
	}
	if _, err := uuid.Parse(messageID); err != nil {
		return nil, invalid("reply_to_message_id", "invalid_uuid")
	}
	var (
		targetID    string
		targetTopic string
		sequence    int64
		authorKind  string
		metaType    string
		withdrawnAt *time.Time
	)
	err := tx.QueryRow(ctx, `
		SELECT m.id::text, m.topic_id::text, m.sequence, m.author_kind,
		       coalesce(m.meta->>'type', ''), m.withdrawn_at
		FROM topic_messages m
		JOIN topics t ON t.id = m.topic_id AND t.workspace_id = m.workspace_id AND t.deleted_at IS NULL
		WHERE m.workspace_id = $1 AND m.id = $2`,
		topic.WorkspaceID, messageID,
	).Scan(&targetID, &targetTopic, &sequence, &authorKind, &metaType, &withdrawnAt)
	if sqlkit.IsNotFound(err) || (err == nil && targetTopic != topic.ID) {
		return nil, invalid("reply_to_message_id", "quoted_message_not_found")
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if withdrawnAt != nil {
		return nil, invalid("reply_to_message_id", "message_withdrawn")
	}
	if (authorKind != "user" && authorKind != "agent") || metaType == "run_failed" {
		return nil, invalid("reply_to_message_id", "quoted_message_not_quotable")
	}
	return &quoteLocator{MessageID: targetID, Sequence: sequence}, nil
}

// applyQuoteMeta returns a cloned metadata map with the validated reply locator fields.
func applyQuoteMeta(meta map[string]any, loc *quoteLocator) map[string]any {
	if loc == nil {
		return meta
	}
	next := maps.Clone(meta)
	if next == nil {
		next = map[string]any{}
	}
	next[metaReplyToMessageID] = loc.MessageID
	next[metaReplyToSequence] = loc.Sequence
	return next
}

// extractQuoteLocator pops the internal reply locator fields from message metadata.
func extractQuoteLocator(msg *Message) (quoteLocator, bool) {
	if msg.Meta == nil {
		return quoteLocator{}, false
	}
	rawID, ok := msg.Meta[metaReplyToMessageID].(string)
	if !ok {
		return quoteLocator{}, false
	}
	id := strings.TrimSpace(rawID)
	var seq int64
	switch v := msg.Meta[metaReplyToSequence].(type) {
	case float64:
		seq = int64(v)
	case int64:
		seq = v
	case int:
		seq = int64(v)
	}
	delete(msg.Meta, metaReplyToMessageID)
	delete(msg.Meta, metaReplyToSequence)
	if len(msg.Meta) == 0 {
		msg.Meta = nil
	}
	if _, err := uuid.Parse(id); err != nil {
		return quoteLocator{}, false
	}
	return quoteLocator{MessageID: id, Sequence: seq}, true
}

// hydrateQuotes resolves live quote previews for messages according to viewer visibility
// and target withdrawal state, using at most one batched SQL query per page.
func (s *Service) hydrateQuotes(ctx context.Context, q sqlkit.Querier, workspaceID, viewerID string, items []Message) error {
	if len(items) == 0 {
		return nil
	}
	locators := make(map[int]quoteLocator)
	quoteIDs := make([]string, 0)
	seen := make(map[string]bool)
	for i := range items {
		loc, ok := extractQuoteLocator(&items[i])
		if !ok {
			continue
		}
		locators[i] = loc
		if !seen[loc.MessageID] {
			seen[loc.MessageID] = true
			quoteIDs = append(quoteIDs, loc.MessageID)
		}
	}
	if len(quoteIDs) == 0 {
		return nil
	}

	type quotedRow struct {
		ID              string
		TopicID         string
		Sequence        int64
		AuthorKind      string
		AuthorID        string
		AuthorName      string
		BodyFormat      string
		Body            string
		BlocksRaw       []byte
		WithdrawnAt     *time.Time
		TopicDeleted    bool
		ViewerVisible   bool
		AttachmentCount int
	}

	viewerParam := ""
	if _, err := uuid.Parse(strings.TrimSpace(viewerID)); err == nil {
		viewerParam = strings.TrimSpace(viewerID)
	}

	rows, err := sqlkit.QueryMap(ctx, q, `
		SELECT m.id::text, m.topic_id::text, m.sequence, m.author_kind, m.author_id,
		       coalesce(u.display_name, a.name, ''),
		       m.body_format, m.body, m.blocks, m.withdrawn_at,
		       (t.id IS NULL OR t.deleted_at IS NOT NULL) AS topic_deleted,
		       (t.id IS NOT NULL AND t.deleted_at IS NULL AND (
		           t.visibility = 'public' OR (
		               $3 <> '' AND EXISTS (
		                   SELECT 1 FROM topic_participants p
		                   WHERE p.workspace_id = t.workspace_id AND p.topic_id = t.id
		                     AND p.participant_kind = 'user' AND p.participant_id = NULLIF($3, '')::uuid
		                     AND p.removed_at IS NULL
		               )
		           )
		       )) AS viewer_visible,
		       (SELECT count(*) FROM topic_message_attachments ma
		        JOIN files f ON f.id = ma.file_id AND f.workspace_id = ma.workspace_id AND f.deleted_at IS NULL
		        WHERE ma.workspace_id = m.workspace_id AND ma.message_id = m.id AND ma.status = 'attached') AS attachment_count
		FROM topic_messages m
		LEFT JOIN topics t ON t.id = m.topic_id AND t.workspace_id = m.workspace_id
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE m.workspace_id = $1 AND m.id = ANY($2::uuid[])`,
		func(sc sqlkit.Scanner) (string, quotedRow, error) {
			var r quotedRow
			err := sc.Scan(
				&r.ID, &r.TopicID, &r.Sequence, &r.AuthorKind, &r.AuthorID, &r.AuthorName,
				&r.BodyFormat, &r.Body, &r.BlocksRaw, &r.WithdrawnAt, &r.TopicDeleted,
				&r.ViewerVisible, &r.AttachmentCount,
			)
			return r.ID, r, err
		}, workspaceID, quoteIDs, viewerParam)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	for idx, loc := range locators {
		target, found := rows[loc.MessageID]
		if !found {
			items[idx].Quote = &MessageQuote{Withdrawn: true}
			continue
		}
		if target.TopicDeleted || !target.ViewerVisible || target.TopicID != items[idx].TopicID {
			items[idx].Quote = &MessageQuote{Restricted: true}
			continue
		}
		if target.WithdrawnAt != nil {
			items[idx].Quote = &MessageQuote{Withdrawn: true}
			continue
		}
		items[idx].Quote = &MessageQuote{
			MessageID:       target.ID,
			Sequence:        target.Sequence,
			AuthorKind:      target.AuthorKind,
			AuthorID:        target.AuthorID,
			AuthorName:      target.AuthorName,
			Excerpt:         deriveQuoteExcerpt(target.Body, target.BodyFormat, target.BlocksRaw),
			AttachmentCount: target.AttachmentCount,
		}
	}
	return nil
}

// deriveQuoteExcerpt produces a single-line plain-text preview free of raw attachment references.
func deriveQuoteExcerpt(body, bodyFormat string, blocksRaw []byte) string {
	text := ""
	if bodyFormat != "attachment_only" {
		cleaned := quoteAttachImagePattern.ReplaceAllString(body, "$1")
		cleaned = quoteAttachLinkPattern.ReplaceAllString(cleaned, "$1")
		cleaned = quoteFencedCodePattern.ReplaceAllString(cleaned, " ")
		cleaned = quoteMarkdownLinkPattern.ReplaceAllString(cleaned, "$1")
		cleaned = attachmentRefPattern.ReplaceAllString(cleaned, "")
		cleaned = strings.NewReplacer("#", " ", "`", "", "*", "", ">", " ").Replace(cleaned)
		text = strings.Join(strings.Fields(cleaned), " ")
	}
	if text == "" && len(blocksRaw) > 0 {
		text = firstBlockQuoteLabel(blocksRaw)
	}
	if text == "" {
		return ""
	}
	if utf8.RuneCountInString(text) <= maxQuoteExcerptRunes {
		return text
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:maxQuoteExcerptRunes-1])) + "…"
}

func firstBlockQuoteLabel(blocksRaw []byte) string {
	var blocks []MessageBlock
	if err := json.Unmarshal(blocksRaw, &blocks); err != nil || len(blocks) == 0 {
		return ""
	}
	for _, b := range blocks {
		if title := strings.TrimSpace(strVal(b["title"])); title != "" {
			return title
		}
		if body := strings.TrimSpace(strVal(b["body"])); body != "" {
			return strings.Join(strings.Fields(body), " ")
		}
	}
	return ""
}
