package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	archiveSummaryMaxRunes      = 2400
	archiveTitleMaxRunes        = 80
	archiveLLMInputMaxRunes     = 14_000
	archiveLLMSummaryTimeout    = 12 * time.Second
	archiveDistillTimeout       = 15 * time.Second
	archiveMaxLoadedMessages    = 500
	maxPromptRecentArchives     = 3
	maxPromptCueMatchedArchives = 2
	maxPromptArchiveTokens      = 1600
	maxBotArchiveAnchorMessages = 6
	maxBotArchiveAnchorTokens   = 2500
)

var (
	archiveURLPattern    = regexp.MustCompile(`https?://[^\s)\]}>"']+`)
	archivePRPattern     = regexp.MustCompile(`(?i)\b(?:PR\s*#?\d+|#[1-9]\d{0,5})\b`)
	archiveBranchPattern = regexp.MustCompile(`\b(?:feat|fix|chore|refactor|docs|test|release)/[A-Za-z0-9._/-]+\b`)
	archivePathPattern   = regexp.MustCompile(`(?:^|[\s(` + "`" + `"'(\[])([A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+\.[A-Za-z0-9]{1,10})`)
)

// TextGenerator is the minimal helper LLM interface used to asynchronously upgrade archive summaries.
type TextGenerator interface {
	Enabled() bool
	GenerateText(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

type pendingArchiveJob struct {
	ArchiveID     string
	WorkspaceID   string
	AgentID       string
	TopicID       string
	StartSequence int64
	EndSequence   int64
}

type botSessionArchive struct {
	ID            string
	Tool          string
	SessionEpoch  int
	StartSequence int64
	EndSequence   int64
	MessageCount  int
	Title         string
	Summary       string
	SummaryKind   string
	StartedAt     *time.Time
	EndedAt       time.Time
}

type archiveMessageRow struct {
	Sequence   int64
	AuthorKind string
	AuthorName string
	Body       string
	CreatedAt  time.Time
}

type sqlQueryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// archiveBotSessionTx creates an idempotent extractive summary row for a retiring bot_home session
// epoch directly from topic_messages so expired runtime sessions are never woken up to summarize.
func (s *Service) archiveBotSessionTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID, agentID, tool string,
	row contextRow, reason string, now time.Time) (*pendingArchiveJob, error) {
	endSeq := row.LastSyncedSequence
	if endSeq <= 0 {
		return nil, nil
	}
	startSeq := row.SessionStartSequence
	if startSeq <= 0 {
		var prevEnd int64
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(max(end_sequence), 0)
			FROM agent_bot_session_archives
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND tool = $4`,
			workspaceID, topicID, agentID, tool).Scan(&prevEnd); err != nil {
			return nil, unavailable()
		}
		startSeq = prevEnd + 1
	}
	if endSeq < startSeq {
		return nil, nil
	}

	msgs, totalCount, err := loadArchiveMessages(ctx, tx, workspaceID, topicID, startSeq, endSeq)
	if err != nil {
		return nil, err
	}
	filtered := filterArchiveMessages(msgs)
	if len(filtered) == 0 {
		return nil, nil
	}

	epoch := row.SessionEpoch
	if epoch < 1 {
		epoch = 1
	}
	prevRef := strings.TrimSpace(row.SessionRef)
	if prevRef == "" {
		_ = tx.QueryRow(ctx, `
			SELECT coalesce(a.session_ref, '')
			FROM run_attempts a
			JOIN runs r ON r.id = a.run_id AND r.workspace_id = a.workspace_id
			WHERE a.workspace_id = $1 AND r.topic_id = $2 AND r.agent_id = $3
			  AND a.tool = $4 AND a.session_epoch = $5 AND a.session_ref <> ''
			ORDER BY a.created_at DESC
			LIMIT 1`,
			workspaceID, topicID, agentID, tool, epoch).Scan(&prevRef)
	}

	actualStart := filtered[0].Sequence
	if startSeq > 0 && startSeq < actualStart {
		actualStart = startSeq
	}
	actualEnd := filtered[len(filtered)-1].Sequence
	if endSeq > actualEnd {
		actualEnd = endSeq
	}
	if totalCount < len(filtered) {
		totalCount = len(filtered)
	}
	title, summary := buildExtractiveArchiveSummary(filtered, actualStart, actualEnd, totalCount)
	startedAt := row.SessionStartedAt
	if startedAt == nil {
		t := filtered[0].CreatedAt.UTC()
		startedAt = &t
	}
	endedAt := now.UTC()
	if row.LastActivityAt != nil && !row.LastActivityAt.IsZero() {
		endedAt = row.LastActivityAt.UTC()
	}
	turnCount := row.TurnCount
	if turnCount < 0 {
		turnCount = 0
	}
	lastCtx := row.ContextTokens
	if lastCtx <= 0 {
		lastCtx = row.EstimatedTokens
	}
	if lastCtx < 0 {
		lastCtx = 0
	}

	var archiveID string
	err = tx.QueryRow(ctx, `
		INSERT INTO agent_bot_session_archives (
			workspace_id, agent_id, topic_id, tool, session_epoch, prev_session_ref,
			start_sequence, end_sequence, message_count, turn_count, last_context_tokens,
			rotation_reason, title, summary, summary_kind, started_at, ended_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'extractive',$15,$16,$17,$17)
		ON CONFLICT (workspace_id, topic_id, agent_id, tool, session_epoch) DO NOTHING
		RETURNING id::text`,
		workspaceID, agentID, topicID, tool, epoch, prevRef,
		actualStart, actualEnd, totalCount, turnCount, lastCtx,
		strings.TrimSpace(reason), title, summary, startedAt, endedAt, now.UTC(),
	).Scan(&archiveID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, unavailable()
	}
	return &pendingArchiveJob{
		ArchiveID:     archiveID,
		WorkspaceID:   workspaceID,
		AgentID:       agentID,
		TopicID:       topicID,
		StartSequence: actualStart,
		EndSequence:   actualEnd,
	}, nil
}

func loadArchiveMessages(ctx context.Context, q sqlQueryer, workspaceID, topicID string, startSeq, endSeq int64) ([]archiveMessageRow, int, error) {
	var total int
	if err := q.QueryRow(ctx, `
		SELECT count(*)
		FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2
		  AND sequence >= $3 AND sequence <= $4 AND withdrawn_at IS NULL`,
		workspaceID, topicID, startSeq, endSeq).Scan(&total); err != nil {
		return nil, 0, unavailable()
	}
	if total == 0 {
		return nil, 0, nil
	}
	rows, err := q.Query(ctx, `
		SELECT m.sequence, m.author_kind,
		       coalesce(nullif(u.display_name, ''), nullif(a.name, ''), ''),
		       m.body, m.created_at
		FROM topic_messages m
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE m.workspace_id = $1 AND m.topic_id = $2
		  AND m.sequence >= $3 AND m.sequence <= $4 AND m.withdrawn_at IS NULL
		ORDER BY m.sequence DESC
		LIMIT $5`, workspaceID, topicID, startSeq, endSeq, archiveMaxLoadedMessages)
	if err != nil {
		return nil, 0, unavailable()
	}
	defer rows.Close()
	out := make([]archiveMessageRow, 0, min(total, 64))
	for rows.Next() {
		var item archiveMessageRow
		if scanErr := rows.Scan(&item.Sequence, &item.AuthorKind, &item.AuthorName, &item.Body, &item.CreatedAt); scanErr != nil {
			return nil, 0, unavailable()
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out = append(out, item)
	}
	if rows.Err() != nil {
		return nil, 0, unavailable()
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, total, nil
}

func filterArchiveMessages(messages []archiveMessageRow) []archiveMessageRow {
	out := make([]archiveMessageRow, 0, len(messages))
	for _, msg := range messages {
		trimmed := strings.TrimSpace(msg.Body)
		if trimmed == "" || trimmed == v1.NoReplyToken {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func archiveAuthorLabel(msg archiveMessageRow) string {
	if name := strings.TrimSpace(msg.AuthorName); name != "" {
		return name
	}
	switch msg.AuthorKind {
	case "user":
		return "用户"
	case "agent":
		return "助手"
	case "system":
		return "系统"
	default:
		return "成员"
	}
}

func distillArchiveBody(body string, maxRunes int) string {
	lines := strings.Split(body, "\n")
	picked := make([]string, 0, 3)
	inCode := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inCode = !inCode
			continue
		}
		if inCode || line == "" {
			continue
		}
		line = strings.TrimLeft(line, "#>* ")
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		picked = append(picked, line)
		if len([]rune(strings.Join(picked, " / "))) >= maxRunes {
			break
		}
	}
	joined := strings.Join(picked, " / ")
	if joined == "" {
		joined = strings.Join(strings.Fields(body), " ")
	}
	return truncateRunes(strings.TrimSpace(joined), maxRunes)
}

func extractArchiveRefs(body string) []string {
	refs := make([]string, 0, 6)
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.TrimRight(strings.TrimSpace(value), ".,;:!?)`\"'")
		if value == "" || seen[value] || len(refs) >= 12 {
			return
		}
		seen[value] = true
		refs = append(refs, value)
	}
	for _, m := range archiveBranchPattern.FindAllString(body, 3) {
		add(m)
	}
	for _, m := range archivePRPattern.FindAllString(body, 3) {
		add(m)
	}
	for _, m := range archiveURLPattern.FindAllString(body, 3) {
		add(m)
	}
	for _, sub := range archivePathPattern.FindAllStringSubmatch(body, 4) {
		if len(sub) > 1 {
			add(sub[1])
		}
	}
	return refs
}

func buildExtractiveArchiveSummary(messages []archiveMessageRow, startSeq, endSeq int64, totalCount int) (string, string) {
	if len(messages) == 0 {
		return fmt.Sprintf("阶段记录 #%d–#%d", startSeq, endSeq), ""
	}
	title := ""
	for _, msg := range messages {
		if msg.AuthorKind == "user" {
			if candidate := distillArchiveBody(msg.Body, archiveTitleMaxRunes); candidate != "" {
				title = candidate
				break
			}
		}
	}
	if title == "" {
		title = distillArchiveBody(messages[0].Body, archiveTitleMaxRunes)
	}
	if title == "" {
		title = fmt.Sprintf("阶段记录 #%d–#%d", startSeq, endSeq)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "覆盖消息 #%d–#%d（共 %d 条）：\n", startSeq, endSeq, totalCount)

	const maxBullets = 12
	selected := messages
	if len(messages) > maxBullets {
		// Keep the opening 2 turns plus the newest turns so both initial intent and final outcome survive.
		selected = make([]archiveMessageRow, 0, maxBullets)
		selected = append(selected, messages[:2]...)
		selected = append(selected, messages[len(messages)-(maxBullets-2):]...)
	}
	for idx, msg := range selected {
		if len(messages) > maxBullets && idx == 2 {
			fmt.Fprintf(&b, "- （中间略去 %d 条消息，可按序号回溯原文）\n", len(messages)-maxBullets)
		}
		snippet := distillArchiveBody(msg.Body, 160)
		if snippet == "" {
			continue
		}
		fmt.Fprintf(&b, "- #%d %s：%s\n", msg.Sequence, archiveAuthorLabel(msg), snippet)
	}

	refs := make([]string, 0, 12)
	seenRef := map[string]bool{}
	for _, msg := range messages {
		for _, ref := range extractArchiveRefs(msg.Body) {
			if !seenRef[ref] && len(refs) < 12 {
				seenRef[ref] = true
				refs = append(refs, ref)
			}
		}
	}
	if len(refs) > 0 {
		b.WriteString("关键线索：" + strings.Join(refs, " · "))
	}
	return title, truncateRunes(strings.TrimSpace(b.String()), archiveSummaryMaxRunes)
}

func (s *Service) scheduleArchiveSummaries(jobs []pendingArchiveJob) {
	if len(jobs) == 0 || s == nil {
		return
	}
	summaryEnabled := s.llm != nil && s.llm.Enabled()
	distiller, ok := s.botMemory.(BotMemoryDistiller)
	distillEnabled := ok && distiller != nil && distiller.DistillEnabled()
	if !summaryEnabled && !distillEnabled {
		return
	}
	for _, job := range jobs {
		j := job
		go func() {
			s.processArchiveJobAsync(j, summaryEnabled, distillEnabled, distiller)
		}()
	}
}

const archiveSummarySystemPrompt = `Summarize this archived bot conversation segment for internal session handoff.
Return ONLY valid JSON: {"title":"<=50 chars concise Chinese title","summary":"concise structured Chinese markdown"}
Cover: 目标/背景、已定结论、已完成事项、未决事项、关键线索（文件路径、分支、PR、ID、URL、关键序号 #N）.
Do not fabricate details not present in the transcript. Keep summary under 1200 Chinese characters.`

func (s *Service) processArchiveJobAsync(job pendingArchiveJob, summaryEnabled, distillEnabled bool, distiller BotMemoryDistiller) {
	loadCtx, loadCancel := context.WithTimeout(context.Background(), archiveLLMSummaryTimeout)
	msgs, _, err := loadArchiveMessages(loadCtx, s.pool, job.WorkspaceID, job.TopicID, job.StartSequence, job.EndSequence)
	loadCancel()
	if err != nil {
		return
	}
	filtered := filterArchiveMessages(msgs)
	if len(filtered) == 0 {
		return
	}
	transcript := buildArchiveLLMTranscript(filtered)
	if strings.TrimSpace(transcript) == "" {
		return
	}

	if summaryEnabled {
		sumCtx, sumCancel := context.WithTimeout(context.Background(), archiveLLMSummaryTimeout)
		s.upgradeArchiveSummaryTranscript(sumCtx, job, transcript)
		sumCancel()
	}

	if distillEnabled && job.AgentID != "" {
		distillCtx, distillCancel := context.WithTimeout(context.Background(), archiveDistillTimeout)
		distiller.DistillArchiveTranscript(distillCtx, job.WorkspaceID, job.AgentID, job.TopicID, job.StartSequence, job.EndSequence, transcript)
		distillCancel()
	}
}

func (s *Service) upgradeArchiveSummaryTranscript(ctx context.Context, job pendingArchiveJob, transcript string) {
	raw, err := s.llm.GenerateText(ctx, archiveSummarySystemPrompt, transcript)
	if err != nil {
		s.logger().Warn("bot_archive_llm_summary_failed", "workspace_id", job.WorkspaceID, "archive_id", job.ArchiveID, "error", err)
		return
	}
	title, summary := parseArchiveLLMResponse(raw)
	if summary == "" {
		return
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE agent_bot_session_archives
		SET title = coalesce(nullif($3, ''), title),
		    summary = $4,
		    summary_kind = 'llm',
		    updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND summary_kind = 'extractive'`,
		job.WorkspaceID, job.ArchiveID, title, summary); err != nil {
		s.logger().Warn("bot_archive_llm_summary_save_failed", "workspace_id", job.WorkspaceID, "archive_id", job.ArchiveID, "error", err)
	}
}

func buildArchiveLLMTranscript(messages []archiveMessageRow) string {
	lines := make([]string, 0, len(messages))
	used := 0
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		body := distillArchiveBody(msg.Body, 600)
		if body == "" {
			continue
		}
		line := fmt.Sprintf("#%d [%s] %s: %s", msg.Sequence, msg.AuthorKind, archiveAuthorLabel(msg), body)
		rlen := len([]rune(line))
		if used+rlen > archiveLLMInputMaxRunes && len(lines) > 0 {
			break
		}
		used += rlen
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return strings.Join(lines, "\n")
}

func parseArchiveLLMResponse(raw string) (string, string) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "```") {
		if nl := strings.IndexByte(cleaned, '\n'); nl >= 0 {
			cleaned = cleaned[nl+1:]
		}
		if end := strings.LastIndex(cleaned, "```"); end >= 0 {
			cleaned = cleaned[:end]
		}
		cleaned = strings.TrimSpace(cleaned)
	}
	var parsed struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err == nil && strings.TrimSpace(parsed.Summary) != "" {
		return truncateRunes(strings.TrimSpace(parsed.Title), archiveTitleMaxRunes),
			truncateRunes(strings.TrimSpace(parsed.Summary), archiveSummaryMaxRunes)
	}
	if cleaned == "" {
		return "", ""
	}
	return "", truncateRunes(cleaned, archiveSummaryMaxRunes)
}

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
		if len([]rune(word)) < 2 || seen[word] {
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
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}

// loadPromptArchives loads the most recent session archives plus any older cue-matched archives
// for a fresh bot_home session bootstrap using the caller's queryer so uncommitted rows are visible.
func loadPromptArchives(ctx context.Context, q sqlQueryer, workspaceID, agentID, topicID, cue string) ([]botSessionArchive, int, int64, error) {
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

	scanRows := func(rows pgx.Rows) ([]botSessionArchive, error) {
		defer rows.Close()
		var out []botSessionArchive
		for rows.Next() {
			var a botSessionArchive
			if err := rows.Scan(&a.ID, &a.Tool, &a.SessionEpoch, &a.StartSequence, &a.EndSequence,
				&a.MessageCount, &a.Title, &a.Summary, &a.SummaryKind, &a.StartedAt, &a.EndedAt); err != nil {
				return nil, unavailable()
			}
			a.EndedAt = a.EndedAt.UTC()
			if a.StartedAt != nil {
				t := a.StartedAt.UTC()
				a.StartedAt = &t
			}
			out = append(out, a)
		}
		if rows.Err() != nil {
			return nil, unavailable()
		}
		return out, nil
	}

	rows, err := q.Query(ctx, `
		SELECT id::text, tool, session_epoch, start_sequence, end_sequence,
		       message_count, title, summary, summary_kind, started_at, ended_at
		FROM agent_bot_session_archives
		WHERE workspace_id = $1 AND agent_id = $2 AND topic_id = $3
		ORDER BY end_sequence DESC, ended_at DESC, session_epoch DESC
		LIMIT $4`, workspaceID, agentID, topicID, maxPromptRecentArchives)
	if err != nil {
		return nil, 0, 0, unavailable()
	}
	recent, err := scanRows(rows)
	if err != nil {
		return nil, 0, 0, err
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
			mRows, mErr := q.Query(ctx, `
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
				workspaceID, agentID, topicID, excludeIDs, trimmedCue, patterns, maxPromptCueMatchedArchives)
			if mErr == nil {
				if matched, sErr := scanRows(mRows); sErr == nil {
					for _, a := range matched {
						if !seen[a.ID] {
							seen[a.ID] = true
							merged = append(merged, a)
						}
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
		header := fmt.Sprintf("\n#### 第 %d 段（#%d–#%d，%s）", a.SessionEpoch, a.StartSequence, a.EndSequence, a.EndedAt.UTC().Format("2006-01-02 15:04"))
		if multiTool && a.Tool != "" {
			header += " [" + a.Tool + "]"
		}
		if strings.TrimSpace(a.Title) != "" {
			header += "：" + strings.TrimSpace(a.Title)
		}
		b.WriteString(header + "\n")
		if s := strings.TrimSpace(a.Summary); s != "" {
			b.WriteString(s + "\n")
		}
	}
	if total > len(picked) {
		fmt.Fprintf(&b, "\n（还有 %d 段更早归档，可用 `podgents bot archive search %s --query \"...\"` 检索。）\n",
			total-len(picked), agentID)
	}
	return b.String()
}
