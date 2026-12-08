package bot

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	postRunDistillTimeout  = 10 * time.Second
	postRunMaxEntries      = 2
	postRunExcerptMaxRunes = 1200
)

// maybeDistillRunTurn asynchronously extracts up to two durable atomic memories from a completed
// non-external bot conversation turn when the optional control-plane helper LLM is configured.
func (s *Service) maybeDistillRunTurn(workspaceID, agentID, runID, traceID string) {
	if s == nil || s.pool == nil || s.llm == nil || !s.llm.Enabled() {
		return
	}
	if workspaceID == "" || agentID == "" || runID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), postRunDistillTimeout)
		defer cancel()
		s.distillRunTurn(ctx, workspaceID, agentID, runID, traceID)
	}()
}

func (s *Service) distillRunTurn(ctx context.Context, workspaceID, agentID, runID, traceID string) {
	var topicID, originUserID, provenance string
	var homeTopicID string
	var enabled bool
	err := s.pool.QueryRow(ctx, `
		SELECT r.topic_id::text, coalesce(r.origin_user_id::text, b.delegated_by::text, ''), coalesce(r.provenance, ''),
		       coalesce(b.home_topic_id::text, ''), coalesce(b.enabled, false)
		FROM runs r
		JOIN agent_bots b ON b.workspace_id = r.workspace_id AND b.agent_id = r.agent_id
		WHERE r.workspace_id = $1 AND r.agent_id = $2 AND r.id = $3`,
		workspaceID, agentID, runID).Scan(&topicID, &originUserID, &provenance, &homeTopicID, &enabled)
	if err != nil || !enabled || topicID == "" || topicID != homeTopicID {
		return
	}
	if IsExternalProvenance(provenance) {
		return
	}

	// Load the bot's reply produced by this run and the immediately preceding human message.
	var replySeq int64
	var replyBody string
	err = s.pool.QueryRow(ctx, `
		SELECT sequence, body
		FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_run_id = $3
		ORDER BY sequence DESC
		LIMIT 1`, workspaceID, topicID, runID).Scan(&replySeq, &replyBody)
	if err != nil || strings.TrimSpace(replyBody) == "" {
		return
	}

	var userBody string
	err = s.pool.QueryRow(ctx, `
		SELECT body
		FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND author_kind = 'user' AND sequence < $3
		ORDER BY sequence DESC
		LIMIT 1`, workspaceID, topicID, replySeq).Scan(&userBody)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return
	}
	userBody = strings.TrimSpace(userBody)
	replyBody = strings.TrimSpace(replyBody)
	if utf8.RuneCountInString(userBody)+utf8.RuneCountInString(replyBody) < 24 {
		return
	}

	prompt := "User:\n" + clipRunes(userBody, postRunExcerptMaxRunes) +
		"\n\nBot:\n" + clipRunes(replyBody, postRunExcerptMaxRunes)
	sysPrompt := `Extract durable long-term memories from this bot conversation turn.
Only extract concrete user preferences, lasting facts, important decisions, or reusable lessons.
Skip greetings, transient status chatter, or trivial acknowledgements.
Return ONLY a JSON array (0 to 2 items). Each item:
{"kind":"semantic"|"episodic"|"procedural","summary":"<=100 chars","content":"<=400 chars","tags":["tag"],"importance":3}
If nothing worth remembering occurred, return [].`

	raw, err := s.llm.GenerateText(ctx, sysPrompt, prompt)
	if err != nil {
		return
	}
	drafts := parseDistilledDrafts(raw)
	if len(drafts) == 0 {
		return
	}

	// Load existing active memories directly to avoid inserting near-duplicates.
	eRows, err := s.pool.Query(ctx, `
		SELECT summary, content
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
		ORDER BY updated_at DESC
		LIMIT 200`, workspaceID, agentID)
	if err != nil {
		return
	}
	existingSets := make([]map[string]struct{}, 0, 64)
	for eRows.Next() {
		var sum, cnt string
		if scanErr := eRows.Scan(&sum, &cnt); scanErr == nil {
			existingSets = append(existingSets, tokenSet(TokenizeMemoryText(sum+" "+cnt)))
		}
	}
	eRows.Close()

	actor := Actor{
		Kind:       "agent",
		ID:         agentID,
		UserID:     originUserID,
		RunID:      runID,
		ManagesAny: true,
	}
	saved := 0
	for _, d := range drafts {
		if saved >= postRunMaxEntries {
			break
		}
		summary := strings.TrimSpace(d.Summary)
		content := strings.TrimSpace(d.Content)
		if summary == "" || content == "" {
			continue
		}
		if !validMemoryKind[d.Kind] {
			d.Kind = MemoryKindEpisodic
		}
		candSet := tokenSet(TokenizeMemoryText(summary + " " + content))
		duplicate := false
		for _, prev := range existingSets {
			if jaccardSimilarity(candSet, prev) >= 0.78 {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		if _, err := s.CreateMemoryEntry(ctx, workspaceID, agentID, actor, MemoryEntryCreateInput{
			Kind:          d.Kind,
			Summary:       clipRunes(summary, MaxMemorySummaryRunes),
			Content:       clipRunes(content, MaxMemoryContentRunes),
			Tags:          d.Tags,
			Importance:    d.Importance,
			SourceTopicID: topicID,
		}, RequestMeta{TraceID: traceID}); err == nil {
			existingSets = append(existingSets, candSet)
			saved++
		}
	}
}

func clipRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
