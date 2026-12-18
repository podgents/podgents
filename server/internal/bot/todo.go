package bot

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

const todoColumns = `
	id::text, workspace_id::text, agent_id::text, title, note, status,
	due_at, follow_up_at, created_by_kind, created_by_id, version, created_at, updated_at`

func scanTodo(row sqlkit.Scanner) (Todo, error) {
	var item Todo
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.AgentID, &item.Title, &item.Note, &item.Status,
		&item.DueAt, &item.FollowUpAt, &item.CreatedByKind, &item.CreatedByID,
		&item.Version, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return Todo{}, err
	}
	item.DueAt = utcPtr(item.DueAt)
	item.FollowUpAt = utcPtr(item.FollowUpAt)
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

// ListTodos returns Open Work items for a bot, optionally filtered by status (open/done/cancelled).
func (s *Service) ListTodos(ctx context.Context, workspaceID, agentID string, actor Actor, statusFilter string) ([]Todo, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	w := sqlkit.NewWhere().AndEq("workspace_id", workspaceID).AndEq("agent_id", agentID)
	if st := strings.TrimSpace(statusFilter); st != "" && st != "all" {
		if !validTodoStatus[st] {
			return nil, invalid("status", "invalid_status")
		}
		w.AndEq("status", st)
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+todoColumns+`
		FROM agent_bot_todos
		`+w.Clause()+`
		ORDER BY (status = 'open') DESC, coalesce(due_at, follow_up_at) ASC NULLS LAST, created_at ASC`,
		scanTodo, w.Args()...)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// CreateTodo adds a new Open Work item for a bot.
func (s *Service) CreateTodo(ctx context.Context, workspaceID, agentID string, actor Actor, in TodoCreateInput, meta RequestMeta) (Todo, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return Todo{}, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return Todo{}, invalid("title", "required")
	}
	if utf8.RuneCountInString(title) > MaxTodoTitleRunes {
		return Todo{}, invalid("title", "too_long")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > MaxTodoNoteRunes {
		return Todo{}, invalid("note", "too_long")
	}

	now := s.now().UTC()
	item, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (Todo, error) {
		created, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO agent_bot_todos (
				workspace_id, agent_id, title, note, status, due_at, follow_up_at,
				created_by_kind, created_by_id, version, created_at, updated_at
			) VALUES ($1,$2,$3,$4,'open',$5,$6,$7,$8,1,$9,$9)
			RETURNING `+todoColumns,
			scanTodo, workspaceID, agentID, title, note, utcPtr(in.DueAt), utcPtr(in.FollowUpAt),
			actor.Kind, actor.ID, now)
		if err != nil {
			return Todo{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.todo.created", map[string]any{
			"todo_id": created.ID,
			"title":   created.Title,
		}, meta); err != nil {
			return Todo{}, err
		}
		return created, nil
	})
	if err != nil {
		return Todo{}, err
	}

	s.emitTodoUpdated(ctx, workspaceID, actor, agentID, item.ID, "created", item.Status, item.Version, meta)
	return item, nil
}

// UpdateTodo modifies an existing Open Work item with optional optimistic concurrency checking.
func (s *Service) UpdateTodo(ctx context.Context, workspaceID, agentID, todoID string, actor Actor, in TodoUpdateInput, meta RequestMeta) (Todo, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return Todo{}, err
	}
	if _, err := uuid.Parse(todoID); err != nil {
		return Todo{}, notFound("todo")
	}

	now := s.now().UTC()
	updated, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (Todo, error) {
		current, err := sqlkit.QueryOneOrNotFound(ctx, tx, notFound("todo"), `
			SELECT `+todoColumns+`
			FROM agent_bot_todos
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, scanTodo, workspaceID, agentID, todoID)
		if err != nil {
			return Todo{}, mapAPITxErr(err, false)
		}
		if err := checkVersionMatch(in.IfMatch, current.Version); err != nil {
			return Todo{}, err
		}

		if in.Title != nil {
			title := strings.TrimSpace(*in.Title)
			if title == "" {
				return Todo{}, invalid("title", "required")
			}
			if utf8.RuneCountInString(title) > MaxTodoTitleRunes {
				return Todo{}, invalid("title", "too_long")
			}
			current.Title = title
		}
		if in.Note != nil {
			note := strings.TrimSpace(*in.Note)
			if utf8.RuneCountInString(note) > MaxTodoNoteRunes {
				return Todo{}, invalid("note", "too_long")
			}
			current.Note = note
		}
		if in.Status != nil {
			st := strings.TrimSpace(*in.Status)
			if !validTodoStatus[st] {
				return Todo{}, invalid("status", "invalid_status")
			}
			current.Status = st
		}
		if in.ClearDueAt {
			current.DueAt = nil
		} else if in.DueAt != nil {
			current.DueAt = utcPtr(in.DueAt)
		}
		if in.ClearFollowUpAt {
			current.FollowUpAt = nil
		} else if in.FollowUpAt != nil {
			current.FollowUpAt = utcPtr(in.FollowUpAt)
		}

		row, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE agent_bot_todos
			SET title = $4, note = $5, status = $6, due_at = $7, follow_up_at = $8,
			    version = version + 1, updated_at = $9
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+todoColumns,
			scanTodo, workspaceID, agentID, todoID, current.Title, current.Note, current.Status,
			current.DueAt, current.FollowUpAt, now)
		if err != nil {
			return Todo{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.todo.updated", map[string]any{
			"todo_id": row.ID,
			"status":  row.Status,
			"version": row.Version,
		}, meta); err != nil {
			return Todo{}, err
		}
		return row, nil
	})
	if err != nil {
		return Todo{}, err
	}

	s.emitTodoUpdated(ctx, workspaceID, actor, agentID, updated.ID, "updated", updated.Status, updated.Version, meta)
	return updated, nil
}

// DeleteTodo removes an Open Work item and marks any still-scheduled linked followups skipped_done.
func (s *Service) DeleteTodo(ctx context.Context, workspaceID, agentID, todoID string, actor Actor, meta RequestMeta) error {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return err
	}
	if _, err := uuid.Parse(todoID); err != nil {
		return notFound("todo")
	}

	now := s.now().UTC()
	skippedWakeups, err := withAPITxValue(ctx, s, func(tx pgx.Tx) ([]Wakeup, error) {
		// Lock order: agent_bots -> agent_bot_todos -> agent_bot_wakeups.
		if _, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT id::text FROM agent_bot_todos
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, workspaceID, agentID, todoID); err != nil {
			if sqlkit.IsNotFound(err) {
				return nil, notFound("todo")
			}
			return nil, unavailable()
		}

		skipped, err := sqlkit.QueryAll(ctx, tx, `
			UPDATE agent_bot_wakeups
			SET status = 'skipped_done', reason = 'todo_deleted', finished_at = $4
			WHERE workspace_id = $1 AND agent_id = $2 AND todo_id = $3 AND status = 'scheduled'
			RETURNING `+wakeupColumns, scanWakeup, workspaceID, agentID, todoID, now)
		if err != nil {
			return nil, internalErr()
		}

		tag, err := tx.Exec(ctx, `
			DELETE FROM agent_bot_todos
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
			workspaceID, agentID, todoID)
		if err != nil {
			return nil, internalErr()
		}
		if tag.RowsAffected() == 0 {
			return nil, notFound("todo")
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.todo.deleted", map[string]any{
			"todo_id": todoID,
		}, meta); err != nil {
			return nil, err
		}
		return skipped, nil
	})
	if err != nil {
		return err
	}

	for _, w := range skippedWakeups {
		s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), w, meta)
	}
	s.emitTodoUpdated(ctx, workspaceID, actor, agentID, todoID, "deleted", "", 0, meta)
	return nil
}
