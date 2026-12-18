package run

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

var likePatternReplacer = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func extractCueTerms(cue string, maxTerms int) []string {
	var terms []string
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
		terms = append(terms, word)
	}
	for _, r := range cue {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/' {
			buf = append(buf, r)
		} else {
			flush()
			if len(terms) >= maxTerms {
				break
			}
		}
	}
	if len(terms) < maxTerms {
		flush()
	}
	return terms
}

func escapeLikePattern(value string) string {
	return likePatternReplacer.Replace(value)
}

func scanBotSessionArchive(sc sqlkit.Scanner) (botSessionArchive, error) {
	var a botSessionArchive
	if err := sc.Scan(&a.ID, &a.Tool, &a.SessionEpoch, &a.StartSequence, &a.EndSequence,
		&a.MessageCount, &a.Title, &a.Summary, &a.SummaryKind, &a.StartedAt, &a.EndedAt); err != nil {
		return botSessionArchive{}, err
	}
	a.EndedAt = a.EndedAt.UTC()
	if a.StartedAt != nil {
		t := a.StartedAt.UTC()
		a.StartedAt = &t
	}
	return a, nil
}

// loadPromptArchives loads the most recent session archives plus any older cue-matched archives
// for a fresh bot_home session bootstrap using the caller's queryer so uncommitted rows are visible.
func loadPromptArchives(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, topicID, cue string) ([]botSessionArchive, int, int64, error) {
	var total int
	var maxEndSeq int64
	if err := q.QueryRow(ctx, `
		SELECT count(*), coalesce(max(end_sequence), 0)
		FROM agent_bot_session_archives
		WHERE workspace_id = $1 AND agent_id = $2 AND topic_id = $3`,
		workspaceID, agentID, topicID).Scan(&total, &maxEndSeq); err != nil {
		return nil, 0, 0, unavailable()
	}
	if total == 0 {
		return nil, 0, 0, nil
	}

	recent, err := sqlkit.QueryAll(ctx, q, `
		SELECT id::text, tool, session_epoch, start_sequence, end_sequence,
		       message_count, title, summary, summary_kind, started_at, ended_at
		FROM agent_bot_session_archives
		WHERE workspace_id = $1 AND agent_id = $2 AND topic_id = $3
		ORDER BY end_sequence DESC, ended_at DESC, session_epoch DESC
		LIMIT $4`, scanBotSessionArchive, workspaceID, agentID, topicID, maxPromptRecentArchives)
	if err != nil {
		return nil, 0, 0, unavailable()
	}

	seen := make(map[string]bool, len(recent)+maxPromptCueMatchedArchives)
	excludeIDs := make([]string, 0, len(recent))
	merged := make([]botSessionArchive, 0, len(recent)+maxPromptCueMatchedArchives)
	for _, a := range recent {
		seen[a.ID] = true
		excludeIDs = append(excludeIDs, a.ID)
		merged = append(merged, a)
	}

	if total > len(recent) {
		trimmedCue := strings.TrimSpace(truncateRunes(cue, 400))
		if trimmedCue != "" {
			terms := extractCueTerms(trimmedCue, 4)
			patterns := make([]string, 0, len(terms))
			for _, term := range terms {
				patterns = append(patterns, "%"+escapeLikePattern(term)+"%")
			}
			matched, mErr := sqlkit.QueryAll(ctx, q, `
				SELECT id::text, tool, session_epoch, start_sequence, end_sequence,
				       message_count, title, summary, summary_kind, started_at, ended_at
				FROM agent_bot_session_archives
				WHERE workspace_id = $1 AND agent_id = $2 AND topic_id = $3
				  AND NOT (id = ANY($4::uuid[]))
				  AND (
				      search_tsv @@ plainto_tsquery('simple', $5)
				      OR EXISTS (
				          SELECT 1 FROM unnest($6::text[]) AS pat
				          WHERE title ILIKE pat ESCAPE '\' OR summary ILIKE pat ESCAPE '\'
				      )
				  )
				ORDER BY ts_rank(search_tsv, plainto_tsquery('simple', $5)) DESC, end_sequence DESC
				LIMIT $7`,
				scanBotSessionArchive,
				workspaceID, agentID, topicID, excludeIDs, trimmedCue, patterns, maxPromptCueMatchedArchives)
			if mErr == nil {
				for _, a := range matched {
					if !seen[a.ID] {
						seen[a.ID] = true
						merged = append(merged, a)
					}
				}
			}
		}
	}

	sort.Slice(merged, func(i, j int) bool {
		if merged[i].EndSequence != merged[j].EndSequence {
			return merged[i].EndSequence < merged[j].EndSequence
		}
		if !merged[i].EndedAt.Equal(merged[j].EndedAt) {
			return merged[i].EndedAt.Before(merged[j].EndedAt)
		}
		return merged[i].SessionEpoch < merged[j].SessionEpoch
	})
	return merged, total, maxEndSeq, nil
}

func renderBotArchivesSection(agentID, topicID string, archives []botSessionArchive, total int) string {
	if len(archives) == 0 {
		return ""
	}
	multiTool := false
	firstTool := archives[0].Tool
	for _, a := range archives[1:] {
		if a.Tool != firstTool {
			multiTool = true
			break
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n### 历史阶段摘要（内部交接 · 展示 %d / %d 段）\n", len(archives), total)
	fmt.Fprintf(&b, "（以下为系统内部自动归档的历史交接摘要，请自然衔接对话，不要向用户提及会话切换或归档机制；需要某段详细原文时可调用 `podgents bot archive messages %s --epoch <N>` 或 `podgents topic message list %s --after-sequence <n> --to-sequence <m>` 回溯。）\n",
		agentID, topicID)

	// Fit newest archives first within token budget, then emit chronologically.
	picked := make([]botSessionArchive, 0, len(archives))
	used := 0
	for i := len(archives) - 1; i >= 0; i-- {
		a := archives[i]
		cost := estimateTokens(a.Title) + estimateTokens(a.Summary) + 28
		if len(picked) > 0 && used+cost > maxPromptArchiveTokens {
			continue
		}
		if len(picked) == 0 && cost > maxPromptArchiveTokens {
			a.Summary = truncateRunes(a.Summary, (maxPromptArchiveTokens-40)*3)
		}
		used += cost
		picked = append(picked, a)
	}
	for i, j := 0, len(picked)-1; i < j; i, j = i+1, j-1 {
		picked[i], picked[j] = picked[j], picked[i]
	}
	for _, a := range picked {
		fmt.Fprintf(&b, "\n#### 第 %d 段（#%d–#%d，%s）", a.SessionEpoch, a.StartSequence, a.EndSequence, a.EndedAt.UTC().Format("2006-01-02 15:04"))
		if multiTool && a.Tool != "" {
			b.WriteString(" [" + a.Tool + "]")
		}
		if title := strings.TrimSpace(a.Title); title != "" {
			b.WriteString("：" + title)
		}
		b.WriteByte('\n')
		if s := strings.TrimSpace(a.Summary); s != "" {
			b.WriteString(s)
			b.WriteByte('\n')
		}
	}
	if total > len(picked) {
		fmt.Fprintf(&b, "\n（还有 %d 段更早归档，可用 `podgents bot archive search %s --query \"...\"` 检索。）\n",
			total-len(picked), agentID)
	}
	return b.String()
}
