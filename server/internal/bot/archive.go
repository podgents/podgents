package bot

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

const (
	defaultArchiveListLimit = 20
	maxArchiveListLimit     = 100
	maxArchiveQueryRunes    = 200
)

// SessionArchive represents one archived bot_home session epoch and its generated handoff summary.
type SessionArchive struct {
	ID                string     `json:"id"`
	AgentID           string     `json:"agent_id"`
	TopicID           string     `json:"topic_id"`
	Tool              string     `json:"tool"`
	SessionEpoch      int        `json:"session_epoch"`
	StartSequence     int64      `json:"start_sequence"`
	EndSequence       int64      `json:"end_sequence"`
	MessageCount      int        `json:"message_count"`
	TurnCount         int        `json:"turn_count"`
	LastContextTokens int64      `json:"last_context_tokens"`
	RotationReason    string     `json:"rotation_reason,omitempty"`
	Title             string     `json:"title"`
	Summary           string     `json:"summary"`
	SummaryKind       string     `json:"summary_kind"`
	StartedAt         *time.Time `json:"started_at,omitempty"`
	EndedAt           time.Time  `json:"ended_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

func scanSessionArchive(sc sqlkit.Scanner) (SessionArchive, error) {
	var a SessionArchive
	if err := sc.Scan(&a.ID, &a.AgentID, &a.TopicID, &a.Tool, &a.SessionEpoch,
		&a.StartSequence, &a.EndSequence, &a.MessageCount, &a.TurnCount, &a.LastContextTokens,
		&a.RotationReason, &a.Title, &a.Summary, &a.SummaryKind, &a.StartedAt, &a.EndedAt, &a.UpdatedAt); err != nil {
		return SessionArchive{}, err
	}
	a.StartedAt = utcPtr(a.StartedAt)
	a.EndedAt = a.EndedAt.UTC()
	a.UpdatedAt = a.UpdatedAt.UTC()
	return a, nil
}

// ListSessionArchives lists or searches archived session summaries for a bot agent.
func (s *Service) ListSessionArchives(ctx context.Context, workspaceID, agentID string, actor Actor, query string, limit int) ([]SessionArchive, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	homeTopicID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT coalesce(home_topic_id::text, '')
		FROM agent_bots
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID)
	if sqlkit.IsNotFound(err) || homeTopicID == "" {
		return []SessionArchive{}, nil
	}
	if err != nil {
		return nil, unavailable()
	}
	if _, err := s.topics.Get(ctx, workspaceID, homeTopicID, actor.UserID); err != nil {
		return nil, err
	}
	limit = sqlkit.ClampLimit(limit, defaultArchiveListLimit, maxArchiveListLimit)
	q := clipRunes(strings.TrimSpace(query), maxArchiveQueryRunes)

	var items []SessionArchive
	if q == "" {
		items, err = sqlkit.QueryAll(ctx, s.pool, `
			SELECT id::text, agent_id::text, topic_id::text, tool, session_epoch,
			       start_sequence, end_sequence, message_count, turn_count, last_context_tokens,
			       rotation_reason, title, summary, summary_kind, started_at, ended_at, updated_at
			FROM agent_bot_session_archives
			WHERE workspace_id = $1 AND agent_id = $2 AND topic_id = $3
			ORDER BY end_sequence DESC, ended_at DESC, session_epoch DESC
			LIMIT $4`, scanSessionArchive, workspaceID, agentID, homeTopicID, limit)
	} else {
		terms := archiveSearchTerms(q, 6)
		patterns := make([]string, 0, len(terms)+1)
		patterns = append(patterns, "%"+escapeSQLLike(q)+"%")
		for _, term := range terms {
			pat := "%" + escapeSQLLike(term) + "%"
			if pat != patterns[0] {
				patterns = append(patterns, pat)
			}
		}
		items, err = sqlkit.QueryAll(ctx, s.pool, `
			SELECT id::text, agent_id::text, topic_id::text, tool, session_epoch,
			       start_sequence, end_sequence, message_count, turn_count, last_context_tokens,
			       rotation_reason, title, summary, summary_kind, started_at, ended_at, updated_at
			FROM agent_bot_session_archives
			WHERE workspace_id = $1 AND agent_id = $2 AND topic_id = $3
			  AND (
			      search_tsv @@ plainto_tsquery('simple', $4)
			      OR EXISTS (
			          SELECT 1 FROM unnest($5::text[]) AS pat
			          WHERE title ILIKE pat ESCAPE '\' OR summary ILIKE pat ESCAPE '\'
			      )
			  )
			ORDER BY ts_rank(search_tsv, plainto_tsquery('simple', $4)) DESC, end_sequence DESC, session_epoch DESC
			LIMIT $6`, scanSessionArchive, workspaceID, agentID, homeTopicID, q, patterns, limit)
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

// ListSessionArchiveMessages returns detailed topic_messages bounded to one archived session epoch.
func (s *Service) ListSessionArchiveMessages(ctx context.Context, workspaceID, agentID string, actor Actor,
	epoch int, tool string, after int64, query string, limit int) (topic.MessageList, error) {
	if epoch < 1 {
		return topic.MessageList{}, invalid("epoch", "must_be_positive")
	}
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return topic.MessageList{}, err
	}
	var topicID string
	var startSeq, endSeq int64
	tool = strings.TrimSpace(tool)
	var err error
	if tool != "" {
		err = s.pool.QueryRow(ctx, `
			SELECT topic_id::text, start_sequence, end_sequence
			FROM agent_bot_session_archives
			WHERE workspace_id = $1 AND agent_id = $2 AND session_epoch = $3 AND tool = $4
			ORDER BY ended_at DESC
			LIMIT 1`, workspaceID, agentID, epoch, tool).Scan(&topicID, &startSeq, &endSeq)
	} else {
		err = s.pool.QueryRow(ctx, `
			SELECT topic_id::text, start_sequence, end_sequence
			FROM agent_bot_session_archives
			WHERE workspace_id = $1 AND agent_id = $2 AND session_epoch = $3
			ORDER BY ended_at DESC, end_sequence DESC
			LIMIT 1`, workspaceID, agentID, epoch).Scan(&topicID, &startSeq, &endSeq)
	}
	if sqlkit.IsNotFound(err) {
		return topic.MessageList{}, notFound("session_archive")
	}
	if err != nil {
		return topic.MessageList{}, unavailable()
	}
	floorAfter := max(int64(0), startSeq-1)
	if after < floorAfter {
		after = floorAfter
	}
	return s.topics.ListMessagesFiltered(ctx, workspaceID, topicID, actor.UserID, topic.ListMessagesFilter{
		AfterSequence: after,
		ToSequence:    endSeq,
		Query:         query,
		Limit:         limit,
	})
}

func archiveSearchTerms(text string, maxTerms int) []string {
	var out []string
	seen := map[string]bool{}
	var buf []rune
	flush := func() {
		if len(buf) == 0 {
			return
		}
		word := strings.ToLower(strings.TrimSpace(string(buf)))
		buf = buf[:0]
		if utf8.RuneCountInString(word) < 2 || seen[word] {
			return
		}
		seen[word] = true
		out = append(out, word)
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/' {
			buf = append(buf, r)
		} else {
			flush()
			if len(out) >= maxTerms {
				break
			}
		}
	}
	if len(out) < maxTerms {
		flush()
	}
	return out
}
