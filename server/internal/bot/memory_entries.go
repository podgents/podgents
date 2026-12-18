package bot

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/llm"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const memoryEntryColumns = `
	id::text, workspace_id::text, agent_id::text, kind, summary, content, tags,
	importance, pinned, status, coalesce(superseded_by::text, ''),
	recall_count, last_recalled_at, source_kind, source_id,
	coalesce(source_topic_id::text, ''), coalesce(source_run_id::text, ''),
	provenance, embedding_model <> '', version, created_at, updated_at, archived_at`

const memoryEntryWithVecColumns = `
	id::text, workspace_id::text, agent_id::text, kind, summary, content, tags,
	importance, pinned, status, coalesce(superseded_by::text, ''),
	recall_count, last_recalled_at, source_kind, source_id,
	coalesce(source_topic_id::text, ''), coalesce(source_run_id::text, ''),
	provenance, embedding, embedding_model, version, created_at, updated_at, archived_at`

type memoryEntryRow struct {
	entry          MemoryEntry
	embedding      []byte
	embeddingModel string
}

func scanMemoryEntry(row sqlkit.Scanner, now time.Time) (MemoryEntry, error) {
	var e MemoryEntry
	err := row.Scan(
		&e.ID, &e.WorkspaceID, &e.AgentID, &e.Kind, &e.Summary, &e.Content, &e.Tags,
		&e.Importance, &e.Pinned, &e.Status, &e.SupersededBy,
		&e.RecallCount, &e.LastRecalled, &e.SourceKind, &e.SourceID,
		&e.SourceTopicID, &e.SourceRunID,
		&e.Provenance, &e.HasEmbedding, &e.Version, &e.CreatedAt, &e.UpdatedAt, &e.ArchivedAt,
	)
	if err != nil {
		return MemoryEntry{}, err
	}
	return finalizeMemoryEntry(e, now), nil
}

func scanMemoryEntryWithVec(row sqlkit.Scanner, now time.Time) (memoryEntryRow, error) {
	var out memoryEntryRow
	err := row.Scan(
		&out.entry.ID, &out.entry.WorkspaceID, &out.entry.AgentID, &out.entry.Kind, &out.entry.Summary, &out.entry.Content, &out.entry.Tags,
		&out.entry.Importance, &out.entry.Pinned, &out.entry.Status, &out.entry.SupersededBy,
		&out.entry.RecallCount, &out.entry.LastRecalled, &out.entry.SourceKind, &out.entry.SourceID,
		&out.entry.SourceTopicID, &out.entry.SourceRunID,
		&out.entry.Provenance, &out.embedding, &out.embeddingModel, &out.entry.Version, &out.entry.CreatedAt, &out.entry.UpdatedAt, &out.entry.ArchivedAt,
	)
	if err != nil {
		return memoryEntryRow{}, err
	}
	out.entry.HasEmbedding = len(out.embedding) > 0 && out.embeddingModel != ""
	out.entry = finalizeMemoryEntry(out.entry, now)
	return out, nil
}

func finalizeMemoryEntry(e MemoryEntry, now time.Time) MemoryEntry {
	if e.Tags == nil {
		e.Tags = []string{}
	}
	e.CreatedAt = e.CreatedAt.UTC()
	e.UpdatedAt = e.UpdatedAt.UTC()
	e.LastRecalled = utcPtr(e.LastRecalled)
	e.ArchivedAt = utcPtr(e.ArchivedAt)
	e.Retention = ComputeMemoryRetention(e.Kind, e.Importance, e.RecallCount, e.Pinned, memoryAnchorTime(e), now)
	return e
}

func memoryAnchorTime(e MemoryEntry) time.Time {
	anchor := e.CreatedAt
	if e.UpdatedAt.After(anchor) {
		anchor = e.UpdatedAt
	}
	if e.LastRecalled != nil && e.LastRecalled.After(anchor) {
		anchor = *e.LastRecalled
	}
	return anchor
}

func (s *Service) computeEmbeddingBestEffort(ctx context.Context, text string) ([]byte, string) {
	if s.llm == nil || !s.llm.EmbeddingEnabled() {
		return nil, ""
	}
	embedCtx, cancel := context.WithTimeout(ctx, memoryEmbedTimeout)
	defer cancel()
	vec, err := s.llm.Embed(embedCtx, text)
	if err != nil {
		s.logger.Debug("bot_memory_embed_skipped", "error", err)
		return nil, ""
	}
	return llm.EncodeEmbedding(vec), s.llm.EmbeddingModel()
}

func (s *Service) requireMemoryWriteAccessTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string, actor Actor) error {
	var visibility, createdBy string
	if err := tx.QueryRow(ctx, `
		SELECT visibility, created_by::text
		FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR SHARE`,
		workspaceID, agentID).Scan(&visibility, &createdBy); err != nil {
		if sqlkit.IsNotFound(err) {
			return notFound("agent")
		}
		return unavailable()
	}
	if visibility == "public" && !actor.ManagesAny && actor.UserID != createdBy {
		delegatedBy, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT delegated_by::text FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
			workspaceID, agentID)
		if err != nil && !sqlkit.IsNotFound(err) {
			return unavailable()
		}
		if delegatedBy == "" || actor.UserID != delegatedBy {
			return forbidden("bot_memory_manager_only")
		}
	}
	return nil
}

func validateMemoryText(field, raw string, maxRunes int) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", invalid(field, "required")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", invalid(field, "null_byte")
	}
	if utf8.RuneCountInString(trimmed) > maxRunes {
		return "", invalid(field, "too_long")
	}
	return trimmed, nil
}

// ListMemoryEntries returns structured long-term memory entries for a bot ordered by pinned status and recency.
func (s *Service) ListMemoryEntries(ctx context.Context, workspaceID, agentID string, actor Actor, filter MemoryEntryFilter) ([]MemoryEntry, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	limit := sqlkit.ClampLimit(filter.Limit, 100, 200)
	w := sqlkit.NewWhere().AndEq("workspace_id", workspaceID).AndEq("agent_id", agentID)

	if kind := strings.TrimSpace(filter.Kind); kind != "" && kind != "all" {
		if !validMemoryKind[kind] {
			return nil, invalid("kind", "invalid_kind")
		}
		w.AndEq("kind", kind)
	}
	status := strings.TrimSpace(filter.Status)
	if status == "" {
		status = MemoryStatusActive
	}
	if status != "all" {
		if !validMemoryStatus[status] {
			return nil, invalid("status", "invalid_status")
		}
		w.AndEq("status", status)
	}
	if tag := strings.ToLower(strings.TrimSpace(filter.Tag)); tag != "" {
		w.And("? = ANY(tags)", tag)
	}
	if filter.Pinned != nil {
		w.AndEq("pinned", *filter.Pinned)
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		pLike := w.AddArg("%" + escapeSQLLike(q) + "%")
		pTag := w.AddArg(strings.ToLower(q))
		w.And("(summary ILIKE " + pLike + " ESCAPE '\\' OR content ILIKE " + pLike + " ESCAPE '\\' OR " + pTag + " = ANY(tags))")
	}
	limitArg := w.AddArg(limit)

	now := s.now().UTC()
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		`+w.Clause()+`
		ORDER BY pinned DESC, importance DESC, updated_at DESC, id DESC
		LIMIT `+limitArg,
		func(sc sqlkit.Scanner) (MemoryEntry, error) { return scanMemoryEntry(sc, now) },
		w.Args()...)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// DeleteMemoryEntry permanently removes a long-term memory entry.
func (s *Service) DeleteMemoryEntry(ctx context.Context, workspaceID, agentID, entryID string, actor Actor, meta RequestMeta) error {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return err
	}
	if _, err := uuid.Parse(entryID); err != nil {
		return notFound("memory_entry")
	}

	var kind string
	if err := s.withAPITx(ctx, func(tx pgx.Tx) error {
		if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
			return err
		}
		var provenance string
		if err := tx.QueryRow(ctx, `
			SELECT kind, provenance
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, workspaceID, agentID, entryID).Scan(&kind, &provenance); err != nil {
			if sqlkit.IsNotFound(err) {
				return notFound("memory_entry")
			}
			return unavailable()
		}
		if actor.IsExternalProvenance() && !IsExternalProvenance(provenance) {
			return forbidden("external_provenance_cannot_delete")
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
			workspaceID, agentID, entryID); err != nil {
			return internalErr()
		}
		return writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.memory_entry.deleted", map[string]any{
			"entry_id": entryID, "kind": kind,
		}, meta)
	}); err != nil {
		return err
	}

	s.emitMemoryEntryUpdated(ctx, workspaceID, actor, agentID, entryID, "deleted", kind, "", 0, meta)
	return nil
}
