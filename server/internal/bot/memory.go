package bot

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// GetMemory reads the persistent MEMORY.md document for a bot. When no row exists yet, it returns
// an empty document at version 0 with the default byte budget.
func (s *Service) GetMemory(ctx context.Context, workspaceID, agentID string, actor Actor) (Memory, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return Memory{}, err
	}
	return s.readMemory(ctx, s.pool, workspaceID, agentID, false)
}

func (s *Service) readMemory(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string, forUpdate bool) (Memory, error) {
	query := `
		SELECT content, max_bytes, version, updated_by_kind, updated_by_id, updated_at
		FROM agent_bot_memories
		WHERE workspace_id = $1 AND agent_id = $2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	var content, byKind, byID string
	var maxBytes, version int
	var updatedAt time.Time
	err := q.QueryRow(ctx, query, workspaceID, agentID).Scan(&content, &maxBytes, &version, &byKind, &byID, &updatedAt)
	if sqlkit.IsNotFound(err) {
		return Memory{
			WorkspaceID:    workspaceID,
			AgentID:        agentID,
			MaxBytes:       DefaultMemoryMaxBytes,
			RemainingBytes: DefaultMemoryMaxBytes,
		}, nil
	}
	if err != nil {
		return Memory{}, unavailable()
	}
	size := len(content)
	remaining := max(0, maxBytes-size)
	u := updatedAt.UTC()
	return Memory{
		WorkspaceID:    workspaceID,
		AgentID:        agentID,
		Content:        content,
		SizeBytes:      size,
		MaxBytes:       maxBytes,
		RemainingBytes: remaining,
		Version:        version,
		UpdatedByKind:  byKind,
		UpdatedByID:    byID,
		UpdatedAt:      &u,
	}, nil
}

// SetMemory replaces the bot's MEMORY.md content, enforcing the UTF-8 byte limit and optimistic lock.
func (s *Service) SetMemory(ctx context.Context, workspaceID, agentID string, actor Actor, content string, ifMatch *int, meta RequestMeta) (Memory, error) {
	return s.mutateMemory(ctx, workspaceID, agentID, actor, ifMatch, "bot.memory.set", meta, func(_ string) string {
		return content
	})
}

// AppendMemory appends a Markdown block to the bot's MEMORY.md content.
func (s *Service) AppendMemory(ctx context.Context, workspaceID, agentID string, actor Actor, addition string, ifMatch *int, meta RequestMeta) (Memory, error) {
	if strings.TrimSpace(addition) == "" {
		return Memory{}, invalid("content", "required")
	}
	return s.mutateMemory(ctx, workspaceID, agentID, actor, ifMatch, "bot.memory.append", meta, func(existing string) string {
		if existing == "" {
			return addition
		}
		if strings.HasSuffix(existing, "\n") {
			return existing + addition
		}
		return existing + "\n" + addition
	})
}

// ClearMemory empties the bot's MEMORY.md content while incrementing its optimistic lock version.
func (s *Service) ClearMemory(ctx context.Context, workspaceID, agentID string, actor Actor, ifMatch *int, meta RequestMeta) (Memory, error) {
	return s.mutateMemory(ctx, workspaceID, agentID, actor, ifMatch, "bot.memory.clear", meta, func(_ string) string {
		return ""
	})
}

func (s *Service) mutateMemory(
	ctx context.Context,
	workspaceID, agentID string,
	actor Actor,
	ifMatch *int,
	action string,
	meta RequestMeta,
	transform func(existing string) string,
) (Memory, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return Memory{}, err
	}
	now := s.now().UTC()
	updated, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (Memory, error) {
		if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
			return Memory{}, err
		}
		current, err := s.readMemory(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return Memory{}, err
		}
		if err := checkVersionMatch(ifMatch, current.Version); err != nil {
			return Memory{}, err
		}
		nextContent := transform(current.Content)
		if strings.ContainsRune(nextContent, 0) {
			return Memory{}, invalid("content", "null_byte")
		}
		maxBytes := current.MaxBytes
		if maxBytes <= 0 {
			maxBytes = DefaultMemoryMaxBytes
		}
		if len(nextContent) > maxBytes {
			return Memory{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field":      "content",
				"reason":     "memory_limit_exceeded",
				"size_bytes": len(nextContent),
				"max_bytes":  maxBytes,
			})
		}

		var version int
		if current.Version == 0 {
			err = tx.QueryRow(ctx, `
				INSERT INTO agent_bot_memories (
					workspace_id, agent_id, content, max_bytes, version, updated_by_kind, updated_by_id, updated_at
				) VALUES ($1, $2, $3, $4, 1, $5, $6, $7)
				ON CONFLICT (workspace_id, agent_id) DO NOTHING
				RETURNING version`,
				workspaceID, agentID, nextContent, maxBytes, actor.Kind, actor.ID, now).Scan(&version)
			if sqlkit.IsNotFound(err) {
				return Memory{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
					"expected": 0, "actual": 1,
				})
			}
		} else {
			err = tx.QueryRow(ctx, `
				UPDATE agent_bot_memories
				SET content = $3, version = version + 1, updated_by_kind = $4, updated_by_id = $5, updated_at = $6
				WHERE workspace_id = $1 AND agent_id = $2
				RETURNING version`,
				workspaceID, agentID, nextContent, actor.Kind, actor.ID, now).Scan(&version)
		}
		if err != nil {
			return Memory{}, internalErr()
		}

		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, action, map[string]any{
			"size_bytes": len(nextContent),
			"max_bytes":  maxBytes,
			"version":    version,
		}, meta); err != nil {
			return Memory{}, err
		}
		return Memory{
			WorkspaceID:    workspaceID,
			AgentID:        agentID,
			Content:        nextContent,
			SizeBytes:      len(nextContent),
			MaxBytes:       maxBytes,
			RemainingBytes: maxBytes - len(nextContent),
			Version:        version,
			UpdatedByKind:  actor.Kind,
			UpdatedByID:    actor.ID,
			UpdatedAt:      &now,
		}, nil
	})
	if err != nil {
		return Memory{}, err
	}

	s.emitMemoryUpdated(ctx, workspaceID, actor, updated, meta)
	return updated, nil
}
