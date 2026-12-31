package topic

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Delete soft-deletes a project, clears standard topic project assignments, and removes app and ops links.
func (s *ProjectService) Delete(ctx context.Context, workspaceID, projectID, actorUserID string, meta RequestMeta) error {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return err
	}
	return s.withTx(ctx, func(tx pgx.Tx) error {
		manage, _, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		batch := &pgx.Batch{}
		batch.Queue(`
			UPDATE topics SET project_id = NULL, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND project_id = $2 AND kind = 'standard'`, workspaceID, projectID)
		batch.Queue(`DELETE FROM project_apps WHERE workspace_id = $1 AND project_id = $2`, workspaceID, projectID)
		batch.Queue(`DELETE FROM project_members WHERE workspace_id = $1 AND project_id = $2`, workspaceID, projectID)
		batch.Queue(`
			DELETE FROM object_agent_assignments
			WHERE workspace_id = $1 AND object_kind = 'project' AND object_id = $2`, workspaceID, projectID)
		batch.Queue(`
			UPDATE projects SET deleted_at = now(), version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, projectID)
		if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "project.deleted", "project", projectID, nil, meta)
		return nil
	})
}

// SetArchived archives or restores a project without altering its apps, topics, tasks, or links.
func (s *ProjectService) SetArchived(ctx context.Context, workspaceID, projectID, actorUserID string, archived bool, meta RequestMeta) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		manage, _, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		var archivedAt any
		if archived {
			archivedAt = s.now()
		}
		tag, err := tx.Exec(ctx, `
			UPDATE projects
			SET archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
			    version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, projectID, archived, archivedAt)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		action := "project.archive"
		if !archived {
			action = "project.unarchive"
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), action, "project", projectID,
			map[string]any{"archived": archived}, meta)
		return nil
	})
	if err != nil {
		return Project{}, err
	}
	updated, err := s.Get(ctx, workspaceID, projectID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	s.emitProjectUpdated(ctx, workspaceID, UserActor(actorUserID), updated, meta)
	return updated, nil
}

func mapProjectUniqueConflict(err error) error {
	if strings.Contains(err.Error(), "projects_workspace_key_uniq") {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_key_exists"})
	}
	return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_name_exists"})
}

// ReportTask allows an assigned worker, reviewer, lead agent, or project manager to report progress
// and deliverables using topic message permission, triggering Lead wake-ups on transitions.
func (s *ProjectService) ReportTask(ctx context.Context, workspaceID, projectID, taskID string, actor Actor,
	in ProjectTaskReport, meta RequestMeta) (ProjectTask, error) {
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
		manage, archived, leadAgentID, err := s.canManageProjectTasksTx(ctx, tx, workspaceID, projectID, actor, actorUserID)
		if err != nil {
			return txOut{}, err
		}
		if archived {
			return txOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
		}
		cur, err := s.lockTaskTx(ctx, tx, workspaceID, projectID, taskID)
		if err != nil {
			return txOut{}, err
		}
		actorKind, actorID := participantIsAgent(actor, actorUserID)
		isAssignee := cur.AssigneeKind == actorKind && cur.AssigneeID == actorID
		isReviewer := cur.ReviewerKind == actorKind && cur.ReviewerID == actorID
		if actor.Kind == "agent" {
			isLead := leadAgentID != "" && actor.ID == leadAgentID
			if !isLead && !isAssignee && !isReviewer {
				return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_task_participant"})
			}
		} else if !manage && !isAssignee && !isReviewer {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_task_participant"})
		}

		status, branch, prURL, summary, blocked := cur.Status, cur.Branch, cur.PRURL, cur.ResultSummary, cur.BlockedReason
		if in.Status != nil {
			status = strings.TrimSpace(*in.Status)
			if !taskReportStatusValues[status] {
				return txOut{}, invalid("status", "invalid_status")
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
		if err := validateTaskTextFields(cur.Title, cur.Spec, branch, summary, blocked); err != nil {
			return txOut{}, err
		}

		now := s.now().UTC()
		startedAt, completedAt := cur.StartedAt, cur.CompletedAt
		if status == TaskStatusInProgress && startedAt == nil {
			startedAt = &now
		}
		if status == TaskStatusDone {
			if completedAt == nil {
				completedAt = &now
			}
		} else {
			completedAt = nil
		}
		newVersion := cur.Version + 1
		if _, err := tx.Exec(ctx, `
			UPDATE project_tasks
			SET status = $4, branch = $5, pr_url = $6, result_summary = $7, blocked_reason = $8,
			    started_at = $9, completed_at = $10, version = $11, updated_at = $12
			WHERE workspace_id = $1 AND project_id = $2 AND id = $3`,
			workspaceID, projectID, taskID, status, branch, prURL, summary, blocked,
			startedAt, completedAt, newVersion, now); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, actor, "project.task.reported", "project_task", taskID,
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
			s.log.Error("project_task_report_notice_failed", "error", err, "project_id", projectID, "task_id", taskID)
		}
	}
	return updated, nil
}

// DeleteTask soft-deletes a project task and clears any dependency edges referencing it.
func (s *ProjectService) DeleteTask(ctx context.Context, workspaceID, projectID, taskID string, actor Actor, meta RequestMeta) error {
	actorUserID := actorUserIDOf(actor)
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return err
	}
	if _, err := uuid.Parse(taskID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var deleted ProjectTask
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		manage, archived, _, err := s.canManageProjectTasksTx(ctx, tx, workspaceID, projectID, actor, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		if archived {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
		}
		cur, err := s.lockTaskTx(ctx, tx, workspaceID, projectID, taskID)
		if err != nil {
			return err
		}
		batch := &pgx.Batch{}
		batch.Queue(`
			DELETE FROM project_task_dependencies
			WHERE workspace_id = $1 AND (task_id = $2 OR depends_on_task_id = $2)`, workspaceID, taskID)
		batch.Queue(`
			UPDATE project_tasks SET deleted_at = now(), version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND project_id = $2 AND id = $3 AND deleted_at IS NULL`,
			workspaceID, projectID, taskID)
		if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, actor, "project.task.deleted", "project_task", taskID,
			map[string]any{"project_id": projectID}, meta)
		deleted = ProjectTask{ID: cur.ID, ProjectID: cur.ProjectID, Status: cur.Status, TopicID: cur.TopicID, Version: cur.Version + 1}
		return nil
	})
	if err != nil {
		return err
	}
	s.emitProjectTaskUpdated(ctx, workspaceID, actor, deleted, "deleted", meta)
	return nil
}
