package run

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
)

// Run log streams.
//
// A chunk is the executor's transcript of tool events turned into readable text; the server
// stores chunks idempotently by (attempt_id, chunk_index) and the UI uses the auto-increment id
// as an incremental cursor. Logs are not business facts: they do not affect run status or how a
// result settles; but every chunk of an attempt is retained (deleted along with the run), so the
// whole output can be reviewed and exported.
const (
	// maxLogChunkBytes is the per-chunk limit: the executor aggregates by line, so chunks are normally far smaller.
	maxLogChunkBytes = 8 << 10
	// maxLogChunksPerRequest caps the chunks in one upload so a single request stays small.
	maxLogChunksPerRequest = 100
)

// AppendLogs stores log chunks uploaded by the executor. Re-uploading the same chunk is idempotent.
func (s *Service) AppendLogs(ctx context.Context, m machine.Credential, runID string,
	req v1.RunLogAppendRequest) (int, error) {
	if len(req.Chunks) == 0 {
		return 0, nil
	}
	if len(req.Chunks) > maxLogChunksPerRequest {
		return 0, invalid("chunks", "too_many")
	}
	if _, err := uuid.Parse(req.AttemptID); err != nil {
		return 0, invalid("attempt_id", "invalid")
	}
	run, err := s.loadRun(ctx, s.pool, m.WorkspaceID, runID, false)
	if err != nil {
		return 0, err
	}
	if run.MachineID != m.MachineID {
		return 0, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason": "run_machine_mismatch", "run_id": runID,
		})
	}
	// The attempt must belong to this run: logs may not be written to another run. "Current attempt"
	// is not required, since the last flush before settling and cleanup after an abort may both
	// arrive after the status has settled.
	var ownsAttempt bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM run_attempts
			WHERE workspace_id = $1 AND run_id = $2 AND id = $3)`,
		m.WorkspaceID, run.ID, req.AttemptID).Scan(&ownsAttempt); err != nil {
		return 0, unavailable()
	}
	if !ownsAttempt {
		return 0, notFound()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := s.now().UTC()
	type queuedChunk struct {
		stream  string
		content string
	}
	queued := make([]queuedChunk, 0, len(req.Chunks))
	batch := &pgx.Batch{}
	for _, chunk := range req.Chunks {
		if chunk.Index <= 0 {
			continue
		}
		content := normalizeLogContent(chunk.Content)
		if content == "" {
			continue
		}
		stream := chunk.Stream
		if stream != v1.RunLogStreamAssistant && stream != v1.RunLogStreamTool && stream != v1.RunLogStreamSystem {
			stream = v1.RunLogStreamAssistant
		}
		batch.Queue(`
			INSERT INTO run_log_chunks (workspace_id, run_id, attempt_id, chunk_index, stream, content, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (attempt_id, chunk_index) DO NOTHING
			RETURNING id`,
			m.WorkspaceID, run.ID, req.AttemptID, chunk.Index, stream, content, now)
		queued = append(queued, queuedChunk{stream: stream, content: content})
	}
	if len(queued) == 0 {
		return 0, nil
	}
	// Broadcast with the persisted auto-increment id: the UI dedupes and resumes from it.
	written := make([]v1.RunLogChunk, 0, len(queued))
	results := tx.SendBatch(ctx, batch)
	accepted := 0
	for _, item := range queued {
		var id int64
		err := results.QueryRow().Scan(&id)
		if err != nil {
			// A duplicate chunk deduped by the unique constraint returns no row: it is visible to retries,
			// but is not a write failure.
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			_ = results.Close()
			return 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		accepted++
		written = append(written, v1.RunLogChunk{
			ID: id, AttemptID: req.AttemptID, Stream: item.stream,
			Content: item.content, CreatedAt: now,
		})
	}
	if err := results.Close(); err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Publish after commit: subscribers always see ids that are already readable, so a reconnect
	// catch-up never lags behind the broadcast.
	if s.logStream != nil {
		s.logStream.Publish(run.ID, written)
	}
	return accepted, nil
}

// CanViewLogs reuses the log visibility check so live subscriptions can confirm permission before connecting.
func (s *Service) CanViewLogs(ctx context.Context, workspaceID, runID, viewerID string) error {
	run, err := s.loadRun(ctx, s.pool, workspaceID, runID, false)
	if err != nil {
		return err
	}
	visible, err := s.topics.CanViewTopic(ctx, workspaceID, run.TopicID, viewerID)
	if err != nil {
		return err
	}
	if !visible {
		return notFound()
	}
	return nil
}

// Logs returns run logs. after is the id of the last item on the previous page; tail=true returns
// the most recent chunks (first open). Visibility follows run details: whoever cannot see the
// topic cannot see the logs.
func (s *Service) Logs(ctx context.Context, workspaceID, runID, viewerID string, after int64,
	tail bool, limit int) (v1.RunLogPage, error) {
	run, err := s.loadRun(ctx, s.pool, workspaceID, runID, false)
	if err != nil {
		return v1.RunLogPage{}, err
	}
	visible, err := s.topics.CanViewTopic(ctx, workspaceID, run.TopicID, viewerID)
	if err != nil {
		return v1.RunLogPage{}, err
	}
	if !visible {
		return v1.RunLogPage{}, notFound()
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if tail {
		rows, err := s.pool.Query(ctx, `
			SELECT id, attempt_id::text, stream, content, created_at FROM (
				SELECT id, attempt_id, stream, content, created_at FROM run_log_chunks
				WHERE workspace_id = $1 AND run_id = $2
				ORDER BY id DESC LIMIT $3
			) recent ORDER BY id`, workspaceID, run.ID, limit)
		if err != nil {
			return v1.RunLogPage{}, unavailable()
		}
		items, err := scanLogChunks(rows)
		if err != nil {
			return v1.RunLogPage{}, err
		}
		page := v1.RunLogPage{Items: items}
		if len(items) > 0 {
			page.LastID = items[len(items)-1].ID
		}
		return page, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, attempt_id::text, stream, content, created_at FROM run_log_chunks
		WHERE workspace_id = $1 AND run_id = $2 AND id > $3
		ORDER BY id LIMIT $4`, workspaceID, run.ID, after, limit+1)
	if err != nil {
		return v1.RunLogPage{}, unavailable()
	}
	items, err := scanLogChunks(rows)
	if err != nil {
		return v1.RunLogPage{}, err
	}
	page := v1.RunLogPage{}
	if len(items) > limit {
		page.HasMore = true
		items = items[:limit]
	}
	page.Items = items
	if len(items) > 0 {
		page.LastID = items[len(items)-1].ID
	}
	return page, nil
}

func scanLogChunks(rows pgx.Rows) ([]v1.RunLogChunk, error) {
	defer rows.Close()
	out := make([]v1.RunLogChunk, 0, 64)
	for rows.Next() {
		var item v1.RunLogChunk
		if err := rows.Scan(&item.ID, &item.AttemptID, &item.Stream, &item.Content, &item.CreatedAt); err != nil {
			return nil, unavailable()
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// normalizeLogContent cleans a chunk: strips control characters (keeping newlines and tabs) and
// caps the length. When too long it keeps the head (chunks are split by event, so the head is the
// event content) and marks the truncation.
func normalizeLogContent(value string) string {
	value = strings.TrimRight(value, "\n")
	if strings.TrimSpace(value) == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(len(value))
	for _, char := range value {
		if char == '\n' || char == '\t' || char >= 0x20 {
			builder.WriteRune(char)
		}
	}
	clean := builder.String()
	if len(clean) <= maxLogChunkBytes {
		return clean
	}
	cut := maxLogChunkBytes
	for cut > 0 && (clean[cut]&0xC0) == 0x80 {
		cut--
	}
	return clean[:cut] + "\n…（片段过长已截断）"
}
