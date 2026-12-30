package topic

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListTasks returns project tasks with dependency readiness and live execution topic status.
func (s *ProjectService) ListTasks(ctx context.Context, workspaceID, projectID, viewerID string, opts ProjectTaskListOptions) ([]ProjectTask, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return nil, err
	}
	if _, err := s.loadProject(ctx, s.pool, workspaceID, projectID); err != nil {
		return nil, err
	}
	w := sqlkit.NewWhere().
		AndEq("t.workspace_id", workspaceID).
		AndEq("t.project_id", projectID).
		And("t.deleted_at IS NULL")
	if st := strings.TrimSpace(opts.Status); st != "" {
		if !taskStatusValues[st] {
			return nil, invalid("status", "invalid_status")
		}
		w.AndEq("t.status", st)
	}
	if prio := strings.TrimSpace(opts.Priority); prio != "" {
		if !taskPriorityValues[prio] {
			return nil, invalid("priority", "invalid_priority")
		}
		w.AndEq("t.priority", prio)
	}
	if assignee := strings.TrimSpace(opts.AssigneeID); assignee != "" {
		if _, err := uuid.Parse(assignee); err != nil {
			return nil, invalid("assignee_id", "invalid_uuid")
		}
		w.AndEq("t.assignee_id", assignee)
	}
	rows, err := sqlkit.QueryAll(ctx, s.pool,
		`SELECT `+taskSelectColumns+taskFromClause+` `+w.Clause()+` ORDER BY t.position ASC, t.seq ASC`,
		scanTaskRow, w.Args()...)
	if err != nil {
		return nil, mapDBErr(err, v1.ErrUnavailable)
	}
	tasks, err := s.hydrateTasks(ctx, s.pool, workspaceID, projectID, rows)
	if err != nil {
		return nil, err
	}
	if opts.Ready != nil {
		filtered := make([]ProjectTask, 0, len(tasks))
		for _, task := range tasks {
			if task.Ready == *opts.Ready {
				filtered = append(filtered, task)
			}
		}
		return filtered, nil
	}
	return tasks, nil
}

// GetTask returns one project task with dependency readiness and live execution topic status.
func (s *ProjectService) GetTask(ctx context.Context, workspaceID, projectID, taskID, viewerID string) (ProjectTask, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return ProjectTask{}, err
	}
	if _, err := uuid.Parse(projectID); err != nil {
		return ProjectTask{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if _, err := uuid.Parse(taskID); err != nil {
		return ProjectTask{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	row, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+taskSelectColumns+taskFromClause+` WHERE t.workspace_id = $1 AND t.project_id = $2 AND t.id = $3 AND t.deleted_at IS NULL`,
		scanTaskRow, workspaceID, projectID, taskID)
	if err != nil {
		return ProjectTask{}, mapDBErr(err, v1.ErrUnavailable)
	}
	tasks, err := s.hydrateTasks(ctx, s.pool, workspaceID, projectID, []taskRow{row})
	if err != nil {
		return ProjectTask{}, err
	}
	return tasks[0], nil
}

// CreateTask creates a new project task with monotonic project sequence numbering and dependency validation.
func (s *ProjectService) CreateTask(ctx context.Context, workspaceID, projectID string, actor Actor, in ProjectTaskWrite, meta RequestMeta) (ProjectTask, error) {
	actorUserID := actorUserIDOf(actor)
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return ProjectTask{}, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return ProjectTask{}, invalid("title", "title_required")
	}
	spec := strings.TrimSpace(in.Spec)
	if err := validateTaskTextFields(title, spec, "", "", ""); err != nil {
		return ProjectTask{}, err
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = TaskStatusTodo
	}
	if !taskStatusValues[status] {
		return ProjectTask{}, invalid("status", "invalid_status")
	}
	priority := strings.TrimSpace(in.Priority)
	if priority == "" {
		priority = TaskPriorityMedium
	}
	if !taskPriorityValues[priority] {
		return ProjectTask{}, invalid("priority", "invalid_priority")
	}
	deps, err := normalizeTaskDeps(in.DependsOn, "")
	if err != nil {
		return ProjectTask{}, err
	}
	parentID := strings.TrimSpace(in.ParentTaskID)
	if parentID != "" {
		parsedParent, err := uuid.Parse(parentID)
		if err != nil {
			return ProjectTask{}, invalid("parent_task_id", "invalid_uuid")
		}
		parentID = parsedParent.String()
	}

	taskID, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (string, error) {
		manage, archived, _, err := s.canManageProjectTasksTx(ctx, tx, workspaceID, projectID, actor, actorUserID)
		if err != nil {
			return "", err
		}
		if !manage {
			return "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		if archived {
			return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
		}
		if parentID != "" {
			if err := s.validateProjectTaskRefsTx(ctx, tx, workspaceID, projectID, "parent_task_id", []string{parentID}); err != nil {
				return "", err
			}
		}
		aKind, aID, err := s.validateTaskActorRefTx(ctx, tx, workspaceID, "assignee", in.AssigneeKind, in.AssigneeID)
		if err != nil {
			return "", err
		}
		rKind, rID, err := s.validateTaskActorRefTx(ctx, tx, workspaceID, "reviewer", in.ReviewerKind, in.ReviewerID)
		if err != nil {
			return "", err
		}

		seq, err := sqlkit.QueryScalar[int](ctx, tx, `
			UPDATE projects SET task_seq = task_seq + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			RETURNING task_seq`, workspaceID, projectID)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		pos := seq * 10
		if in.Position != nil {
			pos = *in.Position
		}
		var startedAt, completedAt *time.Time
		now := s.now().UTC()
		if status == TaskStatusInProgress {
			startedAt = &now
		} else if status == TaskStatusDone || status == TaskStatusCancelled {
			completedAt = &now
		}
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO project_tasks (
				workspace_id, project_id, seq, parent_task_id, title, spec, status, priority,
				assignee_kind, assignee_id, reviewer_kind, reviewer_id, position,
				created_by_kind, created_by_id, started_at, completed_at
			) VALUES (
				$1, $2, $3, NULLIF($4,'')::uuid, $5, $6, $7, $8,
				$9, NULLIF($10,'')::uuid, $11, NULLIF($12,'')::uuid, $13,
				$14, $15, $16, $17
			) RETURNING id::text`,
			workspaceID, projectID, seq, parentID, title, spec, status, priority,
			aKind, aID, rKind, rID, pos,
			authorKind(actor), actor.ID, startedAt, completedAt)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if len(deps) > 0 {
			if err := s.replaceTaskDependenciesTx(ctx, tx, workspaceID, projectID, id, deps); err != nil {
				return "", err
			}
		}
		s.audit(ctx, tx, workspaceID, actor, "project.task.created", "project_task", id,
			map[string]any{"project_id": projectID, "seq": seq, "status": status}, meta)
		return id, nil
	})
	if err != nil {
		return ProjectTask{}, err
	}
	created, err := s.GetTask(ctx, workspaceID, projectID, taskID, actorUserID)
	if err != nil {
		return ProjectTask{}, err
	}
	s.emitProjectTaskUpdated(ctx, workspaceID, actor, created, "created", meta)
	return created, nil
}

// UpdateTask updates a task's metadata, workflow state, assignments, deliverables, or dependencies.
func (s *ProjectService) UpdateTask(ctx context.Context, workspaceID, projectID, taskID string, actor Actor,
	in ProjectTaskPatch, ifMatch *int, meta RequestMeta) (ProjectTask, error) {
	actorUserID := actorUserIDOf(actor)
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return ProjectTask{}, err
	}
	parsedTaskID, err := uuid.Parse(strings.TrimSpace(taskID))
	if err != nil {
		return ProjectTask{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	taskID = parsedTaskID.String()

	type txOut struct {
		statusChanged bool
		newStatus     string
		newVersion    int
	}
	out, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		manage, archived, _, err := s.canManageProjectTasksTx(ctx, tx, workspaceID, projectID, actor, actorUserID)
		if err != nil {
			return txOut{}, err
		}
		if !manage {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		if archived {
			return txOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
		}
		// Lock project before locking the task when dependencies change to preserve projects -> project_tasks lock order.
		if in.DependsOn != nil {
			var locked bool
			if err := tx.QueryRow(ctx, `
				SELECT true FROM projects
				WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
				workspaceID, projectID).Scan(&locked); err != nil {
				if sqlkit.IsNotFound(err) {
					return txOut{}, v1.NewAPIError(v1.ErrNotFound, nil)
				}
				return txOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
		}
		cur, err := s.lockTaskTx(ctx, tx, workspaceID, projectID, taskID)
		if err != nil {
			return txOut{}, err
		}
		if ifMatch != nil && *ifMatch != cur.Version {
			return txOut{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": cur.Version})
		}

		title, spec, status, priority := cur.Title, cur.Spec, cur.Status, cur.Priority
		parentID, branch, prURL, summary, blocked := cur.ParentTaskID, cur.Branch, cur.PRURL, cur.ResultSummary, cur.BlockedReason
		aKind, aID, rKind, rID := cur.AssigneeKind, cur.AssigneeID, cur.ReviewerKind, cur.ReviewerID
		position := cur.Position

		if in.Title != nil {
			title = strings.TrimSpace(*in.Title)
			if title == "" {
				return txOut{}, invalid("title", "title_required")
			}
		}
		if in.Spec != nil {
			spec = strings.TrimSpace(*in.Spec)
		}
		if in.Status != nil {
			status = strings.TrimSpace(*in.Status)
			if !taskStatusValues[status] {
				return txOut{}, invalid("status", "invalid_status")
			}
		}
		if in.Priority != nil {
			priority = strings.TrimSpace(*in.Priority)
			if !taskPriorityValues[priority] {
				return txOut{}, invalid("priority", "invalid_priority")
			}
		}
		if in.ParentTaskID != nil {
			parentID = strings.TrimSpace(*in.ParentTaskID)
			if parentID == taskID {
				return txOut{}, invalid("parent_task_id", "self_parent")
			}
			if parentID != "" {
				if _, err := uuid.Parse(parentID); err != nil {
					return txOut{}, invalid("parent_task_id", "invalid_uuid")
				}
				if err := s.validateProjectTaskRefsTx(ctx, tx, workspaceID, projectID, "parent_task_id", []string{parentID}); err != nil {
					return txOut{}, err
				}
			}
		}
		if in.AssigneeKind != nil || in.AssigneeID != nil {
			if in.AssigneeKind != nil {
				aKind = *in.AssigneeKind
			}
			if in.AssigneeID != nil {
				aID = *in.AssigneeID
			}
			aKind, aID, err = s.validateTaskActorRefTx(ctx, tx, workspaceID, "assignee", aKind, aID)
			if err != nil {
				return txOut{}, err
			}
		}
		if in.ReviewerKind != nil || in.ReviewerID != nil {
			if in.ReviewerKind != nil {
				rKind = *in.ReviewerKind
			}
			if in.ReviewerID != nil {
				rID = *in.ReviewerID
			}
			rKind, rID, err = s.validateTaskActorRefTx(ctx, tx, workspaceID, "reviewer", rKind, rID)
			if err != nil {
				return txOut{}, err
			}
		}
		if in.Branch != nil {
			branch = strings.TrimSpace(*in.Branch)
		}
		if in.PRURL != nil {
			prURL, err = normalizeTaskPRURL(*in.PRURL)
			if err != nil {
				return txOut{}, err
			}
		}
		if in.ResultSummary != nil {
			summary = strings.TrimSpace(*in.ResultSummary)
		}
		if in.BlockedReason != nil {
			blocked = strings.TrimSpace(*in.BlockedReason)
		}
		if in.Position != nil {
			position = *in.Position
		}
		if err := validateTaskTextFields(title, spec, branch, summary, blocked); err != nil {
			return txOut{}, err
		}
		if in.DependsOn != nil {
			deps, err := normalizeTaskDeps(*in.DependsOn, taskID)
			if err != nil {
				return txOut{}, err
			}
			if err := s.replaceTaskDependenciesTx(ctx, tx, workspaceID, projectID, taskID, deps); err != nil {
				return txOut{}, err
			}
		}

		now := s.now().UTC()
		startedAt, completedAt := cur.StartedAt, cur.CompletedAt
		if status == TaskStatusInProgress && startedAt == nil {
			startedAt = &now
		}
		if status == TaskStatusDone || status == TaskStatusCancelled {
			if completedAt == nil {
				completedAt = &now
			}
		} else {
			completedAt = nil
		}

		newVersion := cur.Version + 1
		if _, err := tx.Exec(ctx, `
			UPDATE project_tasks
			SET parent_task_id = NULLIF($4,'')::uuid, title = $5, spec = $6, status = $7, priority = $8,
			    assignee_kind = $9, assignee_id = NULLIF($10,'')::uuid,
			    reviewer_kind = $11, reviewer_id = NULLIF($12,'')::uuid,
			    branch = $13, pr_url = $14, result_summary = $15, blocked_reason = $16,
			    position = $17, started_at = $18, completed_at = $19,
			    version = $20, updated_at = $21
			WHERE workspace_id = $1 AND project_id = $2 AND id = $3`,
			workspaceID, projectID, taskID,
			parentID, title, spec, status, priority,
			aKind, aID, rKind, rID,
			branch, prURL, summary, blocked,
			position, startedAt, completedAt, newVersion, now); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, actor, "project.task.updated", "project_task", taskID,
			map[string]any{"project_id": projectID, "status": status}, meta)
		return txOut{statusChanged: status != cur.Status, newStatus: status, newVersion: newVersion}, nil
	})
	if err != nil {
		return ProjectTask{}, err
	}
	updated, err := s.GetTask(ctx, workspaceID, projectID, taskID, actorUserID)
	if err != nil {
		return ProjectTask{}, err
	}
	s.emitProjectTaskUpdated(ctx, workspaceID, actor, updated, "updated", meta)
	if out.statusChanged {
		if err := s.NotifyTaskStatus(ctx, workspaceID, projectID, taskID, out.newStatus, out.newVersion, actor); err != nil {
			s.log.Error("project_task_status_notice_failed", "error", err, "project_id", projectID, "task_id", taskID)
		}
	}
	return updated, nil
}

func (s *ProjectService) lockTaskTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID, taskID string) (taskRow, error) {
	row, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+taskSelectColumns+taskFromClause+`
		 WHERE t.workspace_id = $1 AND t.project_id = $2 AND t.id = $3 AND t.deleted_at IS NULL
		 FOR UPDATE OF t`,
		scanTaskRow, workspaceID, projectID, taskID)
	if err != nil {
		return taskRow{}, mapDBErr(err, v1.ErrUnavailable)
	}
	return row, nil
}

func actorUserIDOf(actor Actor) string {
	if actor.Kind == "user" {
		return actor.ID
	}
	return actor.UserID
}
