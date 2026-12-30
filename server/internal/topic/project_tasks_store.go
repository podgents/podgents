package topic

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type taskRow struct {
	ID             string
	ProjectID      string
	ProjectKey     string
	Seq            int
	ParentTaskID   string
	Title          string
	Spec           string
	Status         string
	Priority       string
	AssigneeKind   string
	AssigneeID     string
	AssigneeName   string
	AssigneeAvatar string
	ReviewerKind   string
	ReviewerID     string
	ReviewerName   string
	ReviewerAvatar string
	TopicID        string
	Branch         string
	PRURL          string
	ResultSummary  string
	BlockedReason  string
	Position       int
	Version        int
	StartedAt      *time.Time
	CompletedAt    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

const taskSelectColumns = `
	t.id::text, t.project_id::text, p.key, t.seq, coalesce(t.parent_task_id::text, ''),
	t.title, t.spec, t.status, t.priority,
	t.assignee_kind, coalesce(t.assignee_id::text, ''),
	coalesce(au.display_name, aa.name, ''), coalesce(au.avatar, aa.avatar, ''),
	t.reviewer_kind, coalesce(t.reviewer_id::text, ''),
	coalesce(ru.display_name, ra.name, ''), coalesce(ru.avatar, ra.avatar, ''),
	coalesce(t.topic_id::text, ''), t.branch, t.pr_url, t.result_summary, t.blocked_reason,
	t.position, t.version, t.started_at, t.completed_at, t.created_at, t.updated_at`

const taskFromClause = `
	FROM project_tasks t
	JOIN projects p ON p.workspace_id = t.workspace_id AND p.id = t.project_id
	LEFT JOIN users au ON t.assignee_kind = 'user' AND au.id = t.assignee_id
	LEFT JOIN agents aa ON t.assignee_kind = 'agent' AND aa.id = t.assignee_id
	LEFT JOIN users ru ON t.reviewer_kind = 'user' AND ru.id = t.reviewer_id
	LEFT JOIN agents ra ON t.reviewer_kind = 'agent' AND ra.id = t.reviewer_id`

func scanTaskRow(sc sqlkit.Scanner) (taskRow, error) {
	var r taskRow
	if err := sc.Scan(
		&r.ID, &r.ProjectID, &r.ProjectKey, &r.Seq, &r.ParentTaskID,
		&r.Title, &r.Spec, &r.Status, &r.Priority,
		&r.AssigneeKind, &r.AssigneeID, &r.AssigneeName, &r.AssigneeAvatar,
		&r.ReviewerKind, &r.ReviewerID, &r.ReviewerName, &r.ReviewerAvatar,
		&r.TopicID, &r.Branch, &r.PRURL, &r.ResultSummary, &r.BlockedReason,
		&r.Position, &r.Version, &r.StartedAt, &r.CompletedAt, &r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return taskRow{}, err
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	if r.StartedAt != nil {
		utc := r.StartedAt.UTC()
		r.StartedAt = &utc
	}
	if r.CompletedAt != nil {
		utc := r.CompletedAt.UTC()
		r.CompletedAt = &utc
	}
	return r, nil
}

func (r taskRow) toTask(deps []string, blockedBy int, running []string) ProjectTask {
	if deps == nil {
		deps = []string{}
	}
	terminal := r.Status == TaskStatusDone || r.Status == TaskStatusCancelled
	task := ProjectTask{
		ID:             r.ID,
		ProjectID:      r.ProjectID,
		Seq:            r.Seq,
		Key:            formatTaskKey(r.ProjectKey, r.Seq),
		ParentTaskID:   r.ParentTaskID,
		Title:          r.Title,
		Spec:           r.Spec,
		Status:         r.Status,
		Priority:       r.Priority,
		DependsOn:      deps,
		Ready:          !terminal && blockedBy == 0,
		BlockedByCount: blockedBy,
		TopicID:        r.TopicID,
		RunningAgents:  running,
		Branch:         r.Branch,
		PRURL:          r.PRURL,
		ResultSummary:  r.ResultSummary,
		BlockedReason:  r.BlockedReason,
		Position:       r.Position,
		Version:        r.Version,
		StartedAt:      r.StartedAt,
		CompletedAt:    r.CompletedAt,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
	if r.AssigneeKind != "" && r.AssigneeID != "" {
		task.Assignee = &ProjectTaskActor{Kind: r.AssigneeKind, ID: r.AssigneeID, Name: r.AssigneeName, Avatar: r.AssigneeAvatar}
	}
	if r.ReviewerKind != "" && r.ReviewerID != "" {
		task.Reviewer = &ProjectTaskActor{Kind: r.ReviewerKind, ID: r.ReviewerID, Name: r.ReviewerName, Avatar: r.ReviewerAvatar}
	}
	return task
}

func (s *ProjectService) hydrateTasks(ctx context.Context, q sqlkit.Querier, workspaceID, projectID string, rows []taskRow) ([]ProjectTask, error) {
	if len(rows) == 0 {
		return []ProjectTask{}, nil
	}
	taskIDs := make([]string, len(rows))
	topicIDs := make([]string, 0, len(rows))
	for i, r := range rows {
		taskIDs[i] = r.ID
		if r.TopicID != "" {
			topicIDs = append(topicIDs, r.TopicID)
		}
	}
	type depInfo struct {
		DepID string
		Done  bool
	}
	depsByTask, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT d.task_id::text, d.depends_on_task_id::text, (dep.status = 'done')
		FROM project_task_dependencies d
		JOIN project_tasks dep
		  ON dep.workspace_id = d.workspace_id AND dep.id = d.depends_on_task_id AND dep.deleted_at IS NULL
		WHERE d.workspace_id = $1 AND d.project_id = $2 AND d.task_id = ANY($3::uuid[])
		ORDER BY dep.seq`,
		func(sc sqlkit.Scanner) (string, depInfo, error) {
			var taskID string
			var info depInfo
			err := sc.Scan(&taskID, &info.DepID, &info.Done)
			return taskID, info, err
		}, workspaceID, projectID, taskIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	runningByTopic := map[string][]string{}
	if len(topicIDs) > 0 {
		runningByTopic, err = sqlkit.QueryGrouped(ctx, q, `
			SELECT DISTINCT r.topic_id::text, r.agent_id::text
			FROM runs r
			WHERE r.workspace_id = $1 AND r.topic_id = ANY($2::uuid[])
			  AND r.state IN ('leased', 'running')
			ORDER BY r.topic_id::text, r.agent_id::text`,
			func(sc sqlkit.Scanner) (string, string, error) {
				var topicID, agentID string
				err := sc.Scan(&topicID, &agentID)
				return topicID, agentID, err
			}, workspaceID, topicIDs)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	}

	out := make([]ProjectTask, len(rows))
	for i, r := range rows {
		rawDeps := depsByTask[r.ID]
		deps := make([]string, 0, len(rawDeps))
		blockedBy := 0
		for _, d := range rawDeps {
			deps = append(deps, d.DepID)
			if !d.Done {
				blockedBy++
			}
		}
		out[i] = r.toTask(deps, blockedBy, runningByTopic[r.TopicID])
	}
	return out, nil
}

func (s *ProjectService) loadTaskEdgesTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID string) (map[string][]string, error) {
	grouped, err := sqlkit.QueryGrouped(ctx, tx, `
		SELECT d.task_id::text, d.depends_on_task_id::text
		FROM project_task_dependencies d
		JOIN project_tasks t ON t.id = d.task_id AND t.deleted_at IS NULL
		JOIN project_tasks dep ON dep.id = d.depends_on_task_id AND dep.deleted_at IS NULL
		WHERE d.workspace_id = $1 AND d.project_id = $2`,
		func(sc sqlkit.Scanner) (string, string, error) {
			var taskID, depID string
			err := sc.Scan(&taskID, &depID)
			return taskID, depID, err
		}, workspaceID, projectID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return grouped, nil
}

func (s *ProjectService) validateTaskActorRefTx(ctx context.Context, tx pgx.Tx, workspaceID, field, kind, id string) (string, string, error) {
	kind = strings.TrimSpace(kind)
	id = strings.TrimSpace(id)
	if kind == "" && id == "" {
		return "", "", nil
	}
	if id == "" || (kind != "agent" && kind != "user") {
		return "", "", invalid(field, "invalid_actor")
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", "", invalid(field, "invalid_uuid")
	}
	if kind == "user" {
		role, err := memberRole(ctx, tx, workspaceID, id)
		if err != nil {
			return "", "", err
		}
		if role == "" {
			return "", "", invalid(field, "member_not_found")
		}
		return kind, id, nil
	}
	exists, err := sqlkit.QueryScalar[bool](ctx, tx, `
		SELECT EXISTS (
			SELECT 1 FROM agents
			WHERE workspace_id = $1 AND id = $2 AND kind = 'standard'
			  AND deleted_at IS NULL AND archived_at IS NULL
		)`, workspaceID, id)
	if err != nil {
		return "", "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !exists {
		return "", "", invalid(field, "agent_not_found")
	}
	return kind, id, nil
}

func (s *ProjectService) validateProjectTaskRefsTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID, field string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	count, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*) FROM project_tasks
		WHERE workspace_id = $1 AND project_id = $2 AND id = ANY($3::uuid[]) AND deleted_at IS NULL`,
		workspaceID, projectID, ids)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if count != len(ids) {
		return invalid(field, "task_not_found")
	}
	return nil
}

func (s *ProjectService) replaceTaskDependenciesTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID, taskID string, deps []string) error {
	// Lock the parent project row to serialize dependency graph reads, cycle checks, and writes.
	var locked bool
	if err := tx.QueryRow(ctx, `
		SELECT true FROM projects
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, projectID).Scan(&locked); err != nil {
		if sqlkit.IsNotFound(err) {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	taskID = canonicalUUID(taskID)
	if err := s.validateProjectTaskRefsTx(ctx, tx, workspaceID, projectID, "depends_on", deps); err != nil {
		return err
	}
	edges, err := s.loadTaskEdgesTx(ctx, tx, workspaceID, projectID)
	if err != nil {
		return err
	}
	if detectDependencyCycle(edges, taskID, deps) {
		return invalid("depends_on", "dependency_cycle")
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM project_task_dependencies WHERE workspace_id = $1 AND task_id = $2`,
		workspaceID, taskID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if len(deps) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, depID := range deps {
		batch.Queue(`
			INSERT INTO project_task_dependencies (workspace_id, project_id, task_id, depends_on_task_id)
			VALUES ($1, $2, $3, $4)`,
			workspaceID, projectID, taskID, depID)
	}
	if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *ProjectService) canManageProjectTasksTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID string, actor Actor, actorUserID string) (bool, bool, string, error) {
	if _, err := uuid.Parse(projectID); err != nil {
		return false, false, "", v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var createdBy, role, leadAgentID string
	var archived bool
	err := tx.QueryRow(ctx, `
		SELECT p.created_by::text, (p.archived_at IS NOT NULL), coalesce(p.lead_agent_id::text, ''), m.role
		FROM projects p
		JOIN workspace_members m ON m.workspace_id = p.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE p.workspace_id = $1 AND p.id = $2 AND p.deleted_at IS NULL`,
		workspaceID, projectID, actorUserID).Scan(&createdBy, &archived, &leadAgentID, &role)
	if sqlkit.IsNotFound(err) {
		return false, false, "", v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return false, false, "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	// Agent callers are authorized strictly by their own agent identity (Lead Agent),
	// never inheriting the originating human's admin or creator status.
	if actor.Kind == "agent" {
		return leadAgentID != "" && actor.ID == leadAgentID, archived, leadAgentID, nil
	}
	if createdBy == actorUserID || role == "admin" || role == "superadmin" {
		return true, archived, leadAgentID, nil
	}
	return false, archived, leadAgentID, nil
}

func (s *ProjectService) emitProjectTaskUpdated(ctx context.Context, workspaceID string, actor Actor, task ProjectTask, action string, meta RequestMeta) {
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventProjectTaskUpdated,
		Source:      sourceFor(actor),
		Subject:     v1.Subject{ProjectID: task.ProjectID, TaskID: task.ID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Payload: mustPayload(v1.ProjectTaskUpdatedPayload{
			ProjectID: task.ProjectID,
			TaskID:    task.ID,
			Action:    action,
			Status:    task.Status,
			TopicID:   task.TopicID,
			Version:   task.Version,
		}),
	})
}

func validateTaskTextFields(title, spec, branch, summary, blocked string) error {
	if utf8.RuneCountInString(title) > maxTaskTitle {
		return invalid("title", "title_too_long")
	}
	if utf8.RuneCountInString(spec) > maxTaskSpec {
		return invalid("spec", "spec_too_long")
	}
	if utf8.RuneCountInString(branch) > maxTaskBranch {
		return invalid("branch", "branch_too_long")
	}
	if utf8.RuneCountInString(summary) > maxTaskResultSummary {
		return invalid("result_summary", "result_summary_too_long")
	}
	if utf8.RuneCountInString(blocked) > maxTaskBlockedReason {
		return invalid("blocked_reason", "blocked_reason_too_long")
	}
	return nil
}
