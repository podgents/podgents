package run

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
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
		prevEnd, err := sqlkit.QueryScalar[int64](ctx, tx, `
			SELECT coalesce(max(end_sequence), 0)
			FROM agent_bot_session_archives
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND tool = $4`,
			workspaceID, topicID, agentID, tool)
		if err != nil {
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

	archiveID, err := sqlkit.QueryScalar[string](ctx, tx, `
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
	)
	if sqlkit.IsNotFound(err) {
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

func loadArchiveMessages(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string, startSeq, endSeq int64) ([]archiveMessageRow, int, error) {
	total := 0
	out, err := sqlkit.QueryAllCap(ctx, q, 64, `
		SELECT m.sequence, m.author_kind,
		       coalesce(nullif(u.display_name, ''), nullif(a.name, ''), ''),
		       m.body, m.created_at, COUNT(*) OVER()::int
		FROM topic_messages m
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE m.workspace_id = $1 AND m.topic_id = $2
		  AND m.sequence >= $3 AND m.sequence <= $4 AND m.withdrawn_at IS NULL
		ORDER BY m.sequence DESC
		LIMIT $5`,
		func(sc sqlkit.Scanner) (archiveMessageRow, error) {
			var item archiveMessageRow
			if err := sc.Scan(&item.Sequence, &item.AuthorKind, &item.AuthorName, &item.Body, &item.CreatedAt, &total); err != nil {
				return archiveMessageRow{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return item, nil
		}, workspaceID, topicID, startSeq, endSeq, archiveMaxLoadedMessages)
	if err != nil {
		return nil, 0, unavailable()
	}
	if len(out) == 0 {
		return nil, 0, nil
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, total, nil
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
