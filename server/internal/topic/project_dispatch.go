package topic

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type lockedProjectDispatch struct {
	Key          string
	DispatchMode string
	MaxParallel  int
}

// lockAndAuthorizeProjectDispatchTx locks the project row and atomically verifies caller
// authority and archive state against the locked snapshot.
func (s *ProjectService) lockAndAuthorizeProjectDispatchTx(ctx context.Context, tx pgx.Tx,
	workspaceID, projectID string, actor Actor, actorUserID string) (lockedProjectDispatch, error) {
	if _, err := uuid.Parse(projectID); err != nil {
		return lockedProjectDispatch{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var createdBy, role, leadAgentID, projectKey, dispatchMode string
	var archived bool
	var maxParallel int
	err := tx.QueryRow(ctx, `
		SELECT p.created_by::text, (p.archived_at IS NOT NULL), coalesce(p.lead_agent_id::text, ''),
		       p.key, p.dispatch_mode, p.max_parallel_tasks, m.role
		FROM projects p
		JOIN workspace_members m ON m.workspace_id = p.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE p.workspace_id = $1 AND p.id = $2 AND p.deleted_at IS NULL
		FOR UPDATE OF p`,
		workspaceID, projectID, actorUserID).Scan(
		&createdBy, &archived, &leadAgentID, &projectKey, &dispatchMode, &maxParallel, &role)
	if sqlkit.IsNotFound(err) {
		return lockedProjectDispatch{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return lockedProjectDispatch{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	isManager := createdBy == actorUserID || role == "admin" || role == "superadmin"
	manage := isManager || (actor.Kind == "agent" && leadAgentID != "" && actor.ID == leadAgentID)
	if !manage {
		return lockedProjectDispatch{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
	}
	if archived {
		return lockedProjectDispatch{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
	}
	return lockedProjectDispatch{Key: projectKey, DispatchMode: dispatchMode, MaxParallel: maxParallel}, nil
}

// DispatchTask provisions or resumes a task's dedicated project_task execution topic,
// transitions the task to in_progress, and enqueues execution for the assigned agent.
func (s *ProjectService) DispatchTask(ctx context.Context, workspaceID, projectID, taskID string,
	actor Actor, in ProjectTaskDispatch, meta RequestMeta) (ProjectTask, error) {
	actorUserID := actorUserIDOf(actor)
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return ProjectTask{}, err
	}
	if _, err := uuid.Parse(taskID); err != nil {
		return ProjectTask{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	instruction := strings.TrimSpace(in.Instruction)
	if utf8.RuneCountInString(instruction) > maxTaskInstruction {
		return ProjectTask{}, invalid("instruction", "instruction_too_long")
	}

	type dispatchOut struct {
		topic  topicRow
		result messageResult
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (dispatchOut, error) {
		projState, err := s.lockAndAuthorizeProjectDispatchTx(ctx, tx, workspaceID, projectID, actor, actorUserID)
		if err != nil {
			return dispatchOut{}, err
		}
		projectKey, maxParallel := projState.Key, projState.MaxParallel

		cur, err := s.lockTaskTx(ctx, tx, workspaceID, projectID, taskID)
		if err != nil {
			return dispatchOut{}, err
		}
		if cur.Status == TaskStatusDone || cur.Status == TaskStatusCancelled {
			return dispatchOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "task_terminal"})
		}
		if cur.AssigneeKind != "agent" || cur.AssigneeID == "" {
			return dispatchOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "task_assignee_agent_required"})
		}

		assignee, err := s.validateLeadAgentTx(ctx, tx, workspaceID, cur.AssigneeID, actorUserID)
		if err != nil {
			return dispatchOut{}, err
		}

		if !in.Force {
			unmet, err := sqlkit.QueryScalar[int](ctx, tx, `
				SELECT count(*)
				FROM project_task_dependencies d
				JOIN project_tasks dep ON dep.id = d.depends_on_task_id AND dep.deleted_at IS NULL
				WHERE d.workspace_id = $1 AND d.task_id = $2 AND dep.status <> 'done'`,
				workspaceID, taskID)
			if err != nil {
				return dispatchOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			if unmet > 0 {
				return dispatchOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "dependencies_unmet", "unmet": unmet})
			}
			activeCount, err := sqlkit.QueryScalar[int](ctx, tx, `
				SELECT count(*) FROM project_tasks
				WHERE workspace_id = $1 AND project_id = $2 AND deleted_at IS NULL
				  AND status = 'in_progress' AND id <> $3`,
				workspaceID, projectID, taskID)
			if err != nil {
				return dispatchOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			if activeCount >= maxParallel {
				return dispatchOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "max_parallel_reached", "limit": maxParallel, "active": activeCount,
				})
			}
		}

		taskKey := formatTaskKey(projectKey, cur.Seq)
		topicID := cur.TopicID
		if topicID != "" {
			alive, err := sqlkit.QueryScalar[bool](ctx, tx, `
				SELECT EXISTS (SELECT 1 FROM topics WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
				workspaceID, topicID)
			if err != nil {
				return dispatchOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			if !alive {
				topicID = ""
			}
		}

		var item topicRow
		var msgBody string
		if topicID == "" {
			topicTitle := fmt.Sprintf("[%s] %s", taskKey, cur.Title)
			if runes := []rune(topicTitle); len(runes) > maxTitleRunes {
				topicTitle = string(runes[:maxTitleRunes])
			}
			visibility := assignee.Visibility
			if !visibilityValues[visibility] {
				visibility = "private"
			}
			topicID, err = sqlkit.QueryScalar[string](ctx, tx, `
				INSERT INTO topics (
					workspace_id, kind, title, visibility, mode, owner_kind, owner_id,
					project_id, created_by, hidden, started_at, started_by, creator_kind, creator_id
				) VALUES ($1, 'project_task', $2, $3, 'directed', 'agent', $4,
					$5, $6, false, now(), $6, $7, $8)
				RETURNING id::text`,
				workspaceID, topicTitle, visibility, assignee.ID, projectID, actorUserID, authorKind(actor), actor.ID)
			if err != nil {
				return dispatchOut{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := s.syncTaskTopicParticipantsTx(ctx, tx, workspaceID, topicID, cur, assignee, actorUserID); err != nil {
				return dispatchOut{}, err
			}
			item, err = s.topics.loadTopic(ctx, tx, workspaceID, topicID, true)
			if err != nil {
				return dispatchOut{}, err
			}
			upstream, err := s.loadUpstreamSummariesTx(ctx, tx, workspaceID, projectID, projectKey, taskID)
			if err != nil {
				return dispatchOut{}, err
			}
			msgBody = buildTaskDispatchPrompt(projectID, taskID, taskKey, cur, upstream, instruction)
		} else {
			if _, err := tx.Exec(ctx, `
				UPDATE topics SET owner_kind = 'agent', owner_id = $3, version = version + 1, updated_at = now()
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, topicID, assignee.ID); err != nil {
				return dispatchOut{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := s.syncTaskTopicParticipantsTx(ctx, tx, workspaceID, topicID, cur, assignee, actorUserID); err != nil {
				return dispatchOut{}, err
			}
			item, err = s.topics.loadTopic(ctx, tx, workspaceID, topicID, true)
			if err != nil {
				return dispatchOut{}, err
			}
			if instruction != "" {
				msgBody = instruction
			} else {
				msgBody = fmt.Sprintf("继续推进任务 %s（%s）。完成后请通过 `podgents project task report %s %s --status in_review --summary \"...\"` 汇报结果。",
					taskKey, cur.Title, projectID, taskID)
			}
		}

		// When an agent dispatches a task assigned to itself, post the kickoff as a system dispatch
		// message in the isolated project_task topic and enqueue a direct work item for the assignee
		// so task execution stays completely independent from the Lead Room session.
		selfDispatch := actor.Kind == "agent" && actor.ID == assignee.ID
		draftAuthorKind := authorKind(actor)
		draftAuthorID := actor.ID
		metaMap := map[string]any{
			"type":       "project_task_dispatch",
			"project_id": projectID,
			"task_id":    taskID,
			"task_key":   taskKey,
		}
		if selfDispatch {
			draftAuthorKind = "system"
			draftAuthorID = "system"
			metaMap["dispatched_by_agent_id"] = actor.ID
		}
		result, err := s.topics.startMessageTx(ctx, tx, &item, messageDraft{
			AuthorKind: draftAuthorKind,
			AuthorID:   draftAuthorID,
			CausedBy:   actorUserID,
			BodyFormat: "markdown",
			Body:       msgBody,
			Mentions:   []string{assignee.ID},
			Meta:       metaMap,
			Trigger:    !selfDispatch,
		})
		if err != nil {
			return dispatchOut{}, err
		}
		if selfDispatch {
			created, err := s.topics.recordWorkItemTx(ctx, tx, item, result.Round, assignee.ID,
				[]string{TriggerDirect}, "message:"+result.Message.ID, result.Message.ID, "",
				result.Message.Sequence, actorUserID)
			if err != nil {
				return dispatchOut{}, err
			}
			result.Targets = append(result.Targets, targetHit{
				AgentID: assignee.ID, Triggers: []string{TriggerDirect}, Created: created,
			})
			if err := s.topics.refreshMessageStateTx(ctx, tx, workspaceID, item.ID, result.Message.ID); err != nil {
				return dispatchOut{}, err
			}
		}
		triggered := false
		for _, target := range result.Targets {
			if target.AgentID == assignee.ID {
				triggered = true
				break
			}
		}
		if !triggered {
			return dispatchOut{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "assignee_not_triggered"})
		}

		now := s.now().UTC()
		if _, err := tx.Exec(ctx, `
			UPDATE project_tasks
			SET topic_id = $4, status = 'in_progress', blocked_reason = '',
			    started_at = COALESCE(started_at, $5), completed_at = NULL,
			    version = version + 1, updated_at = $5
			WHERE workspace_id = $1 AND project_id = $2 AND id = $3`,
			workspaceID, projectID, taskID, topicID, now); err != nil {
			return dispatchOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, actor, "project.task.dispatched", "project_task", taskID,
			map[string]any{"project_id": projectID, "topic_id": topicID, "assignee_id": assignee.ID}, meta)
		return dispatchOut{topic: item, result: result}, nil
	})
	if err != nil {
		return ProjectTask{}, err
	}
	s.topics.emitMessageEvents(ctx, committed.topic, committed.result, "", meta)
	s.topics.emitSilenceIfNeeded(ctx, workspaceID, committed.topic.ID)

	updated, err := s.GetTask(ctx, workspaceID, projectID, taskID, actorUserID)
	if err != nil {
		return ProjectTask{}, err
	}
	s.emitProjectTaskUpdated(ctx, workspaceID, actor, updated, "dispatched", meta)
	return updated, nil
}

// DispatchReadyTasks dispatches ready todo tasks with assigned agents up to max_parallel_tasks.
func (s *ProjectService) DispatchReadyTasks(ctx context.Context, workspaceID, projectID string,
	actor Actor, meta RequestMeta) (DispatchReadyResult, error) {
	actorUserID := actorUserIDOf(actor)
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return DispatchReadyResult{}, err
	}
	projState, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (lockedProjectDispatch, error) {
		return s.lockAndAuthorizeProjectDispatchTx(ctx, tx, workspaceID, projectID, actor, actorUserID)
	})
	if err != nil {
		return DispatchReadyResult{}, err
	}
	tasks, err := s.ListTasks(ctx, workspaceID, projectID, actorUserID, ProjectTaskListOptions{})
	if err != nil {
		return DispatchReadyResult{}, err
	}
	inProgress := 0
	candidates := make([]ProjectTask, 0)
	for _, t := range tasks {
		if t.Status == TaskStatusInProgress {
			inProgress++
		}
		if t.Status == TaskStatusTodo && t.Ready && t.Assignee != nil && t.Assignee.Kind == "agent" {
			candidates = append(candidates, t)
		}
	}
	slots := projState.MaxParallel - inProgress
	if slots <= 0 {
		return DispatchReadyResult{Dispatched: []ProjectTask{}, Skipped: len(candidates)}, nil
	}
	dispatched := make([]ProjectTask, 0, min(slots, len(candidates)))
	skipped := 0
	for _, cand := range candidates {
		if len(dispatched) >= slots {
			skipped++
			continue
		}
		item, err := s.DispatchTask(ctx, workspaceID, projectID, cand.ID, actor, ProjectTaskDispatch{}, meta)
		if err != nil {
			var apiErr v1.APIError
			if errors.As(err, &apiErr) && apiErr.Code == v1.ErrForbidden {
				return DispatchReadyResult{}, err
			}
			skipped++
			continue
		}
		dispatched = append(dispatched, item)
	}
	return DispatchReadyResult{Dispatched: dispatched, Skipped: skipped}, nil
}

func (s *ProjectService) syncTaskTopicParticipantsTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID string,
	cur taskRow, assignee leadAgentRecord, addedBy string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE topic_participants SET role = 'member'
		WHERE workspace_id = $1 AND topic_id = $2 AND role = 'owner'
		  AND NOT (participant_kind = 'agent' AND participant_id = $3)`,
		workspaceID, topicID, assignee.ID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	upsert := func(kind, id, role string) error {
		if kind == "" || id == "" {
			return nil
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO topic_participants (
				workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
			) VALUES ($1, $2, $3, $4, $5, $6, now(), NULL)
			ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
			SET role = EXCLUDED.role, removed_at = NULL`,
			workspaceID, topicID, kind, id, role, addedBy)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}
	if err := upsert("agent", assignee.ID, "owner"); err != nil {
		return err
	}
	if err := upsert("user", addedBy, "member"); err != nil {
		return err
	}
	if cur.ReviewerKind != "" && cur.ReviewerID != "" && !(cur.ReviewerKind == "agent" && cur.ReviewerID == assignee.ID) {
		if err := upsert(cur.ReviewerKind, cur.ReviewerID, "member"); err != nil {
			return err
		}
	}
	return nil
}

type upstreamSummary struct {
	Key           string
	Title         string
	Branch        string
	PRURL         string
	ResultSummary string
}

func (s *ProjectService) loadUpstreamSummariesTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID, projectKey, taskID string) ([]upstreamSummary, error) {
	rows, err := sqlkit.QueryAll(ctx, tx, `
		SELECT dep.seq, dep.title, dep.branch, dep.pr_url, dep.result_summary
		FROM project_task_dependencies d
		JOIN project_tasks dep
		  ON dep.workspace_id = d.workspace_id AND dep.id = d.depends_on_task_id AND dep.deleted_at IS NULL
		WHERE d.workspace_id = $1 AND d.project_id = $2 AND d.task_id = $3
		ORDER BY dep.seq`,
		func(sc sqlkit.Scanner) (upstreamSummary, error) {
			var seq int
			var u upstreamSummary
			err := sc.Scan(&seq, &u.Title, &u.Branch, &u.PRURL, &u.ResultSummary)
			u.Key = formatTaskKey(projectKey, seq)
			return u, err
		}, workspaceID, projectID, taskID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return rows, nil
}

func buildTaskDispatchPrompt(projectID, taskID, taskKey string, cur taskRow, upstream []upstreamSummary, instruction string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### 任务派发：%s %s\n", taskKey, cur.Title)
	if strings.TrimSpace(cur.Spec) != "" {
		b.WriteString("\n" + strings.TrimSpace(cur.Spec) + "\n")
	}
	if len(upstream) > 0 {
		b.WriteString("\n#### 前置依赖成果\n")
		for _, u := range upstream {
			fmt.Fprintf(&b, "- **%s** %s", u.Key, u.Title)
			if u.Branch != "" {
				fmt.Fprintf(&b, "（分支 `%s`）", u.Branch)
			}
			if u.PRURL != "" {
				fmt.Fprintf(&b, " — %s", u.PRURL)
			}
			if u.ResultSummary != "" {
				fmt.Fprintf(&b, "\n  %s", u.ResultSummary)
			}
			b.WriteByte('\n')
		}
	}
	if instruction != "" {
		b.WriteString("\n#### 补充指示\n" + instruction + "\n")
	}
	fmt.Fprintf(&b, "\n完成后或遇阻塞时，使用以下 CLI 汇报状态（将自动通知项目 Lead）：\n"+
		"- 提交验收：`podgents project task report %s %s --status in_review --branch <分支> --pr-url <PR链接> --summary \"<结果摘要>\"`\n"+
		"- 汇报阻塞：`podgents project task report %s %s --status blocked --blocked-reason \"<阻塞原因>\"`\n",
		projectID, taskID, projectID, taskID)
	return b.String()
}
