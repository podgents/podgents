package bot

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

const todoColumns = `
	id::text, workspace_id::text, agent_id::text, title, note, status,
	due_at, follow_up_at, created_by_kind, created_by_id, version, created_at, updated_at`

func scanTodo(row pgx.Row) (Todo, error) {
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
	statusFilter = strings.TrimSpace(statusFilter)
	args := []any{workspaceID, agentID}
	cond := "workspace_id = $1 AND agent_id = $2"
	if statusFilter != "" && statusFilter != "all" {
		if !validTodoStatus[statusFilter] {
			return nil, invalid("status", "invalid_status")
		}
		args = append(args, statusFilter)
		cond += " AND status = $3"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+todoColumns+`
		FROM agent_bot_todos
		WHERE `+cond+`
		ORDER BY (status = 'open') DESC, coalesce(due_at, follow_up_at) ASC NULLS LAST, created_at ASC`, args...)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	out := make([]Todo, 0)
	for rows.Next() {
		item, err := scanTodo(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Todo{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	item, err := scanTodo(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_todos (
			workspace_id, agent_id, title, note, status, due_at, follow_up_at,
			created_by_kind, created_by_id, version, created_at, updated_at
		) VALUES ($1,$2,$3,$4,'open',$5,$6,$7,$8,1,$9,$9)
		RETURNING `+todoColumns,
		workspaceID, agentID, title, note, utcPtr(in.DueAt), utcPtr(in.FollowUpAt),
		actor.Kind, actor.ID, now))
	if err != nil {
		return Todo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.todo.created",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"todo_id": item.ID,
			"title":   item.Title,
		},
	}); err != nil {
		return Todo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Todo{}, v1.NewAPIError(v1.ErrInternal, nil)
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Todo{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := scanTodo(tx.QueryRow(ctx, `
		SELECT `+todoColumns+`
		FROM agent_bot_todos
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, todoID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Todo{}, notFound("todo")
	}
	if err != nil {
		return Todo{}, unavailable()
	}
	if in.IfMatch != nil && *in.IfMatch != current.Version {
		return Todo{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *in.IfMatch, "actual": current.Version,
		})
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

	updated, err := scanTodo(tx.QueryRow(ctx, `
		UPDATE agent_bot_todos
		SET title = $4, note = $5, status = $6, due_at = $7, follow_up_at = $8,
		    version = version + 1, updated_at = $9
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+todoColumns,
		workspaceID, agentID, todoID, current.Title, current.Note, current.Status,
		current.DueAt, current.FollowUpAt, now))
	if err != nil {
		return Todo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.todo.updated",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"todo_id": updated.ID,
			"status":  updated.Status,
			"version": updated.Version,
		},
	}); err != nil {
		return Todo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Todo{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitTodoUpdated(ctx, workspaceID, actor, agentID, updated.ID, "updated", updated.Status, updated.Version, meta)
	return updated, nil
}

// DeleteTodo removes an Open Work item and marks any still-scheduled linked followups skipped_done
// so deleted tasks never trigger orphaned wakeups.
func (s *Service) DeleteTodo(ctx context.Context, workspaceID, agentID, todoID string, actor Actor, meta RequestMeta) error {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return err
	}
	if _, err := uuid.Parse(todoID); err != nil {
		return notFound("todo")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the todo row before touching linked wakeups (consistent lock order: agent_bots -> agent_bot_todos -> agent_bot_wakeups)
	// so concurrent CreateFollowup or scheduler dispatch cannot leave an orphaned scheduled wakeup.
	var lockedID string
	if err := tx.QueryRow(ctx, `
		SELECT id::text FROM agent_bot_todos
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, todoID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("todo")
		}
		return unavailable()
	}

	var skippedWakeups []Wakeup
	wRows, err := tx.Query(ctx, `
		UPDATE agent_bot_wakeups
		SET status = 'skipped_done', reason = 'todo_deleted', finished_at = $4
		WHERE workspace_id = $1 AND agent_id = $2 AND todo_id = $3 AND status = 'scheduled'
		RETURNING `+wakeupColumns,
		workspaceID, agentID, todoID, now)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	for wRows.Next() {
		w, scanErr := scanWakeup(wRows)
		if scanErr != nil {
			wRows.Close()
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		skippedWakeups = append(skippedWakeups, w)
	}
	wRows.Close()
	if wRows.Err() != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	tag, err := tx.Exec(ctx, `
		DELETE FROM agent_bot_todos
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, todoID)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return notFound("todo")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.todo.deleted",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     map[string]any{"todo_id": todoID},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	for _, w := range skippedWakeups {
		s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), w, meta)
	}
	s.emitTodoUpdated(ctx, workspaceID, actor, agentID, todoID, "deleted", "", 0, meta)
	return nil
}
