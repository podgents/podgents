package bot

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// CreateMemoryEntry stores a new atomic long-term memory entry and optionally supersedes an older active entry.
func (s *Service) CreateMemoryEntry(ctx context.Context, workspaceID, agentID string, actor Actor, in MemoryEntryCreateInput, meta RequestMeta) (MemoryEntry, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return MemoryEntry{}, err
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = MemoryKindSemantic
	}
	if !validMemoryKind[kind] {
		return MemoryEntry{}, invalid("kind", "invalid_kind")
	}
	summary, err := validateMemoryText("summary", in.Summary, MaxMemorySummaryRunes)
	if err != nil {
		return MemoryEntry{}, err
	}
	content, err := validateMemoryText("content", in.Content, MaxMemoryContentRunes)
	if err != nil {
		return MemoryEntry{}, err
	}
	tags, err := normalizeMemoryTags(in.Tags)
	if err != nil {
		return MemoryEntry{}, err
	}
	importance := in.Importance
	if importance == 0 {
		importance = DefaultMemoryImportance
	}
	if importance < MinMemoryImportance || importance > MaxMemoryImportance {
		return MemoryEntry{}, invalid("importance", "out_of_range")
	}
	if actor.IsExternalProvenance() {
		if in.Pinned {
			return MemoryEntry{}, forbidden("external_provenance_cannot_pin")
		}
		if importance > DefaultMemoryImportance {
			importance = DefaultMemoryImportance
		}
	}
	supersedesID := strings.TrimSpace(in.SupersedesID)
	if supersedesID != "" {
		if _, err := uuid.Parse(supersedesID); err != nil {
			return MemoryEntry{}, invalid("supersedes_id", "invalid_uuid")
		}
	}
	sourceTopicID := strings.TrimSpace(in.SourceTopicID)
	if sourceTopicID != "" {
		if _, err := uuid.Parse(sourceTopicID); err != nil {
			return MemoryEntry{}, invalid("source_topic_id", "invalid_uuid")
		}
	}
	sourceRunID := ""
	if actor.RunID != "" {
		if _, err := uuid.Parse(actor.RunID); err == nil {
			sourceRunID = actor.RunID
		}
	}
	provenance := ""
	if actor.IsExternalProvenance() {
		provenance = actor.Provenance
	}

	embedBytes, embedModel := s.computeEmbeddingBestEffort(ctx, memoryEmbeddingText(kind, summary, content, tags))
	now := s.now().UTC()
	sourceKind := actor.Kind
	if sourceKind != "user" && sourceKind != "agent" && sourceKind != "system" {
		sourceKind = "user"
	}

	created, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (MemoryEntry, error) {
		if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
			return MemoryEntry{}, err
		}
		activeCount, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*)::int
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'`,
			workspaceID, agentID)
		if err != nil {
			return MemoryEntry{}, unavailable()
		}
		if activeCount >= MaxMemoryEntriesPerBot && supersedesID == "" {
			return MemoryEntry{}, conflict("memory_entry_limit_reached", map[string]any{"limit": MaxMemoryEntriesPerBot})
		}

		if supersedesID != "" {
			var oldStatus, oldProvenance string
			if err := tx.QueryRow(ctx, `
				SELECT status, provenance
				FROM agent_bot_memory_entries
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				FOR UPDATE`,
				workspaceID, agentID, supersedesID).Scan(&oldStatus, &oldProvenance); err != nil {
				if sqlkit.IsNotFound(err) {
					return MemoryEntry{}, notFound("memory_entry")
				}
				return MemoryEntry{}, unavailable()
			}
			if actor.IsExternalProvenance() && !IsExternalProvenance(oldProvenance) {
				return MemoryEntry{}, forbidden("external_provenance_cannot_supersede")
			}
			if oldStatus != MemoryStatusActive {
				return MemoryEntry{}, conflict("memory_entry_not_active", map[string]any{"status": oldStatus})
			}
		}

		entry, err := scanMemoryEntry(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_memory_entries (
				workspace_id, agent_id, kind, summary, content, tags,
				importance, pinned, status, source_kind, source_id,
				source_topic_id, source_run_id, provenance,
				embedding, embedding_model, version, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, $6,
				$7, $8, 'active', $9, $10,
				NULLIF($11, '')::uuid, NULLIF($12, '')::uuid, $13,
				$14, $15, 1, $16, $16
			)
			RETURNING `+memoryEntryColumns,
			workspaceID, agentID, kind, summary, content, tags,
			importance, in.Pinned, sourceKind, actor.ID,
			sourceTopicID, sourceRunID, provenance,
			embedBytes, embedModel, now), now)
		if err != nil {
			return MemoryEntry{}, internalErr()
		}
		if supersedesID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE agent_bot_memory_entries
				SET status = 'superseded', superseded_by = $4::uuid, archived_at = $5, updated_at = $5, version = version + 1
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
				workspaceID, agentID, supersedesID, entry.ID, now); err != nil {
				return MemoryEntry{}, internalErr()
			}
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.memory_entry.created", map[string]any{
			"entry_id":      entry.ID,
			"kind":          entry.Kind,
			"importance":    entry.Importance,
			"pinned":        entry.Pinned,
			"supersedes_id": supersedesID,
		}, meta); err != nil {
			return MemoryEntry{}, err
		}
		return entry, nil
	})
	if err != nil {
		return MemoryEntry{}, err
	}

	s.emitMemoryEntryUpdated(ctx, workspaceID, actor, agentID, created.ID, "created", created.Kind, created.Status, created.Version, meta)
	return created, nil
}

// UpdateMemoryEntry updates editable fields on a long-term memory entry with optimistic locking.
func (s *Service) UpdateMemoryEntry(ctx context.Context, workspaceID, agentID, entryID string, actor Actor, in MemoryEntryUpdateInput, meta RequestMeta) (MemoryEntry, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return MemoryEntry{}, err
	}
	if _, err := uuid.Parse(entryID); err != nil {
		return MemoryEntry{}, notFound("memory_entry")
	}

	now := s.now().UTC()
	var textChanged bool
	updated, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (MemoryEntry, error) {
		if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
			return MemoryEntry{}, err
		}
		current, err := scanMemoryEntry(tx.QueryRow(ctx, `
			SELECT `+memoryEntryColumns+`
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, workspaceID, agentID, entryID), now)
		if sqlkit.IsNotFound(err) {
			return MemoryEntry{}, notFound("memory_entry")
		}
		if err != nil {
			return MemoryEntry{}, unavailable()
		}
		if err := checkVersionMatch(in.IfMatch, current.Version); err != nil {
			return MemoryEntry{}, err
		}
		if actor.IsExternalProvenance() && !IsExternalProvenance(current.Provenance) {
			return MemoryEntry{}, forbidden("external_provenance_cannot_modify")
		}

		next := current
		if in.Kind != nil {
			k := strings.ToLower(strings.TrimSpace(*in.Kind))
			if !validMemoryKind[k] {
				return MemoryEntry{}, invalid("kind", "invalid_kind")
			}
			next.Kind = k
		}
		if in.Summary != nil {
			sum, vErr := validateMemoryText("summary", *in.Summary, MaxMemorySummaryRunes)
			if vErr != nil {
				return MemoryEntry{}, vErr
			}
			next.Summary = sum
		}
		if in.Content != nil {
			cnt, vErr := validateMemoryText("content", *in.Content, MaxMemoryContentRunes)
			if vErr != nil {
				return MemoryEntry{}, vErr
			}
			next.Content = cnt
		}
		if in.Tags != nil {
			parsedTags, tErr := normalizeMemoryTags(*in.Tags)
			if tErr != nil {
				return MemoryEntry{}, tErr
			}
			next.Tags = parsedTags
		}
		if in.Importance != nil {
			imp := *in.Importance
			if imp < MinMemoryImportance || imp > MaxMemoryImportance {
				return MemoryEntry{}, invalid("importance", "out_of_range")
			}
			if actor.IsExternalProvenance() && imp > DefaultMemoryImportance {
				imp = DefaultMemoryImportance
			}
			next.Importance = imp
		}
		if in.Pinned != nil {
			if actor.IsExternalProvenance() && *in.Pinned {
				return MemoryEntry{}, forbidden("external_provenance_cannot_pin")
			}
			next.Pinned = *in.Pinned
		}
		if in.Status != nil {
			st := strings.ToLower(strings.TrimSpace(*in.Status))
			if st != MemoryStatusActive && st != MemoryStatusArchived {
				return MemoryEntry{}, invalid("status", "invalid_status")
			}
			next.Status = st
			if st == MemoryStatusArchived {
				t := now
				next.ArchivedAt = &t
			} else {
				next.ArchivedAt = nil
			}
		}

		textChanged = next.Kind != current.Kind || next.Summary != current.Summary || next.Content != current.Content ||
			strings.Join(next.Tags, ",") != strings.Join(current.Tags, ",")

		entry, err := scanMemoryEntry(tx.QueryRow(ctx, `
			UPDATE agent_bot_memory_entries
			SET kind = $4, summary = $5, content = $6, tags = $7,
			    importance = $8, pinned = $9, status = $10, archived_at = $11,
			    superseded_by = CASE WHEN $10 = 'active' THEN NULL ELSE superseded_by END,
			    embedding = CASE WHEN $13 THEN NULL ELSE embedding END,
			    embedding_model = CASE WHEN $13 THEN '' ELSE embedding_model END,
			    version = version + 1, updated_at = $12
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+memoryEntryColumns,
			workspaceID, agentID, entryID,
			next.Kind, next.Summary, next.Content, next.Tags,
			next.Importance, next.Pinned, next.Status, next.ArchivedAt, now, textChanged), now)
		if err != nil {
			return MemoryEntry{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.memory_entry.updated", map[string]any{
			"entry_id": entry.ID,
			"kind":     entry.Kind,
			"status":   entry.Status,
			"pinned":   entry.Pinned,
			"version":  entry.Version,
		}, meta); err != nil {
			return MemoryEntry{}, err
		}
		return entry, nil
	})
	if err != nil {
		return MemoryEntry{}, err
	}

	if textChanged && s.llm != nil && s.llm.EmbeddingEnabled() {
		if embBytes, embModel := s.computeEmbeddingBestEffort(ctx, memoryEmbeddingText(updated.Kind, updated.Summary, updated.Content, updated.Tags)); len(embBytes) > 0 {
			if _, err := s.pool.Exec(ctx, `
				UPDATE agent_bot_memory_entries
				SET embedding = $4, embedding_model = $5
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND version = $6`,
				workspaceID, agentID, updated.ID, embBytes, embModel, updated.Version); err == nil {
				updated.HasEmbedding = true
			}
		}
	}

	s.emitMemoryEntryUpdated(ctx, workspaceID, actor, agentID, updated.ID, "updated", updated.Kind, updated.Status, updated.Version, meta)
	return updated, nil
}
