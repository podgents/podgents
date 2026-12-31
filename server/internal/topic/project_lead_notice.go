package topic

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type leadNotice struct {
	Reason        string
	Key           string
	RunID         string
	AgentID       string
	RoundID       string
	CompletedWork int
}

// NotifyTaskStatus posts a deduplicated status event into the project's Lead Room and wakes the Lead Agent.
// Loop guard: edits made by the Lead Agent itself never re-wake the Lead.
func (s *ProjectService) NotifyTaskStatus(ctx context.Context, workspaceID, projectID, taskID, status string, version int, actor Actor) error {
	switch status {
	case TaskStatusInReview, TaskStatusDone, TaskStatusBlocked, TaskStatusCancelled:
	default:
		return nil
	}
	return s.postLeadNotice(ctx, workspaceID, projectID, taskID, actor, leadNotice{
		Reason: status,
		Key:    fmt.Sprintf("project_task:%s:status:%d", taskID, version),
	})
}

// NotifyTaskIdle notifies the Project Lead when a project_task execution topic finishes a round
// while the task is still in_progress, ensuring zero-polling handback.
func (s *ProjectService) NotifyTaskIdle(ctx context.Context, workspaceID, topicID, roundID string) error {
	projectID, taskID, status, ok, err := s.findTaskByTopic(ctx, workspaceID, topicID)
	if err != nil || !ok || status != TaskStatusInProgress {
		return err
	}
	var completed int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND round_id = $3
		  AND state = 'completed' AND outcome IN ('replied', 'no_reply')`,
		workspaceID, topicID, roundID).Scan(&completed); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if completed == 0 {
		return nil
	}
	return s.postLeadNotice(ctx, workspaceID, projectID, taskID, Actor{}, leadNotice{
		Reason:        SubtopicNoticeIdle,
		Key:           fmt.Sprintf("project_task:%s:idle:%s:%d", taskID, roundID, completed),
		RoundID:       roundID,
		CompletedWork: completed,
	})
}

// NotifyTaskRunFailure notifies the Project Lead when a task execution run fails or ends unknown.
func (s *ProjectService) NotifyTaskRunFailure(ctx context.Context, workspaceID, topicID, runID, agentID, reason string) error {
	projectID, taskID, status, ok, err := s.findTaskByTopic(ctx, workspaceID, topicID)
	if err != nil || !ok || status == TaskStatusDone || status == TaskStatusCancelled {
		return err
	}
	return s.postLeadNotice(ctx, workspaceID, projectID, taskID, Actor{}, leadNotice{
		Reason:  reason,
		Key:     fmt.Sprintf("project_task:%s:run:%s", taskID, runID),
		RunID:   runID,
		AgentID: agentID,
	})
}

func (s *ProjectService) findTaskByTopic(ctx context.Context, workspaceID, topicID string) (projectID, taskID, status string, ok bool, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT t.project_id::text, t.id::text, t.status
		FROM project_tasks t
		JOIN topics tp ON tp.workspace_id = t.workspace_id AND tp.id = t.topic_id
		WHERE t.workspace_id = $1 AND t.topic_id = $2 AND t.deleted_at IS NULL AND tp.kind = 'project_task'
		LIMIT 1`, workspaceID, topicID).Scan(&projectID, &taskID, &status)
	if sqlkit.IsNotFound(err) {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return projectID, taskID, status, true, nil
}

func (s *ProjectService) postLeadNotice(ctx context.Context, workspaceID, projectID, taskID string, actor Actor, notice leadNotice) error {
	if s.topics == nil {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var projKey, projStatus, leadAgentID, leadTopicID, delegatedBy string
	var archived bool
	err = tx.QueryRow(ctx, `
		SELECT key, status, coalesce(lead_agent_id::text, ''), coalesce(lead_topic_id::text, ''),
		       coalesce(lead_delegated_by::text, ''), archived_at IS NOT NULL
		FROM projects WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, projectID).Scan(&projKey, &projStatus, &leadAgentID, &leadTopicID, &delegatedBy, &archived)
	if sqlkit.IsNotFound(err) || leadTopicID == "" || archived {
		return nil
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	// Suppress self-wake loops when the update originates from the Lead Room itself.
	// Reports from an independent project_task execution topic by the same agent still wake the Lead Room.
	if actor.Kind == "agent" && leadAgentID != "" && actor.ID == leadAgentID {
		sameAsLeadRoom := true
		if actor.RunID != "" {
			var runTopicID string
			if rErr := tx.QueryRow(ctx, `
				SELECT topic_id::text FROM runs WHERE workspace_id = $1 AND id = $2`,
				workspaceID, actor.RunID).Scan(&runTopicID); rErr == nil && runTopicID != "" {
				sameAsLeadRoom = runTopicID == leadTopicID
			}
		}
		if sameAsLeadRoom {
			return nil
		}
	}

	task, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+taskSelectColumns+taskFromClause+` WHERE t.workspace_id = $1 AND t.project_id = $2 AND t.id = $3 AND t.deleted_at IS NULL`,
		scanTaskRow, workspaceID, projectID, taskID)
	if err != nil {
		return nil
	}

	leadTopic, err := s.topics.loadTopic(ctx, tx, workspaceID, leadTopicID, true)
	if err != nil {
		return nil
	}

	var unblocked []string
	if notice.Reason == TaskStatusDone {
		unblocked, err = s.findUnblockedDownstreamTx(ctx, tx, workspaceID, projectID, projKey, taskID)
		if err != nil {
			return err
		}
	}

	taskKey := formatTaskKey(projKey, task.Seq)
	body := buildLeadNoticeBody(taskKey, task, notice.Reason, unblocked)
	meta := map[string]any{
		"type":          "project_task_event",
		"reason":        notice.Reason,
		"project_id":    projectID,
		"task_id":       task.ID,
		"task_key":      taskKey,
		"task_status":   task.Status,
		"task_topic_id": task.TopicID,
	}
	if len(unblocked) > 0 {
		meta["unblocked_tasks"] = unblocked
	}
	if notice.RunID != "" {
		meta["run_id"] = notice.RunID
	}
	if notice.RoundID != "" {
		meta["round_id"] = notice.RoundID
	}

	causedBy := delegatedBy
	if causedBy == "" {
		causedBy = leadTopic.CreatedBy
	}
	mentions := []string{}
	if leadAgentID != "" {
		mentions = append(mentions, leadAgentID)
	}
	result, err := s.topics.startMessageTx(ctx, tx, &leadTopic, messageDraft{
		AuthorKind: "system",
		AuthorID:   "system",
		CausedBy:   causedBy,
		BodyFormat: "markdown",
		Body:       body,
		Mentions:   mentions,
		Meta:       meta,
		DedupeKey:  notice.Key,
		Trigger:    false,
	})
	if err != nil {
		return err
	}
	if result.Replayed {
		_ = tx.Rollback(ctx)
		return nil
	}

	if projStatus == ProjectStatusActive && leadAgentID != "" && delegatedBy != "" {
		if ok, err := s.leadWakeableTx(ctx, tx, workspaceID, leadTopic.ID, leadAgentID, delegatedBy); err != nil {
			return err
		} else if ok {
			created, err := s.topics.recordWorkItemTx(ctx, tx, leadTopic, result.Round, leadAgentID,
				[]string{TriggerDirect}, notice.Key, result.Message.ID, "", result.Message.Sequence, delegatedBy)
			if err != nil {
				return err
			}
			if created {
				result.Targets = append(result.Targets, targetHit{
					AgentID: leadAgentID, Triggers: []string{TriggerDirect}, Created: true,
				})
			}
			if err := s.topics.refreshMessageStateTx(ctx, tx, workspaceID, leadTopic.ID, result.Message.ID); err != nil {
				return err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.topics.emitMessageEvents(ctx, leadTopic, result, "", RequestMeta{})
	s.topics.emitSilenceIfNeeded(ctx, workspaceID, leadTopic.ID)
	return nil
}

func (s *ProjectService) leadWakeableTx(ctx context.Context, tx pgx.Tx, workspaceID, leadTopicID, leadAgentID, delegatedBy string) (bool, error) {
	role, err := memberRole(ctx, tx, workspaceID, delegatedBy)
	if err != nil || role == "" {
		return false, err
	}
	participant, err := isParticipant(ctx, tx, workspaceID, leadTopicID, "agent", leadAgentID)
	if err != nil || !participant {
		return false, err
	}
	brief, err := loadAgentBrief(ctx, tx, workspaceID, leadAgentID)
	if err != nil || !brief.Enabled || brief.Deleted {
		return false, nil
	}
	return s.canUse(ctx, tx, workspaceID, leadAgentID, delegatedBy, brief.CreatedBy == delegatedBy)
}

func (s *ProjectService) findUnblockedDownstreamTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID, projectKey, doneTaskID string) ([]string, error) {
	seqs, err := sqlkit.QueryScalars[int](ctx, tx, `
		SELECT t.seq
		FROM project_task_dependencies d
		JOIN project_tasks t ON t.id = d.task_id AND t.deleted_at IS NULL
		WHERE d.workspace_id = $1 AND d.project_id = $2 AND d.depends_on_task_id = $3
		  AND t.status IN ('backlog', 'todo')
		  AND NOT EXISTS (
		      SELECT 1 FROM project_task_dependencies other
		      JOIN project_tasks dep ON dep.id = other.depends_on_task_id AND dep.deleted_at IS NULL
		      WHERE other.task_id = t.id AND dep.status <> 'done'
		  )
		ORDER BY t.seq`, workspaceID, projectID, doneTaskID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := make([]string, len(seqs))
	for i, seq := range seqs {
		out[i] = formatTaskKey(projectKey, seq)
	}
	return out, nil
}

func buildLeadNoticeBody(taskKey string, task taskRow, reason string, unblocked []string) string {
	var b strings.Builder
	subject := fmt.Sprintf("任务 **%s**（%s）", taskKey, task.Title)
	switch reason {
	case TaskStatusInReview:
		b.WriteString(subject + "已提交验收（in_review）。")
	case TaskStatusDone:
		b.WriteString(subject + "已完成（done）。")
	case TaskStatusBlocked:
		b.WriteString(subject + "已阻塞（blocked）。")
	case TaskStatusCancelled:
		b.WriteString(subject + "已取消（cancelled）。")
	case SubtopicNoticeIdle:
		b.WriteString(subject + "本轮执行已结束但状态仍为进行中，请检查进展并决定下一步。")
	case SubtopicNoticeFailed:
		b.WriteString(subject + "执行失败，请排查或重新派发。")
	case SubtopicNoticeUnknown:
		b.WriteString(subject + "执行结果待确认，请核查。")
	default:
		b.WriteString(subject + "状态已更新。")
	}
	if task.Branch != "" {
		b.WriteString("\n- 分支：`" + task.Branch + "`")
	}
	if task.PRURL != "" {
		b.WriteString("\n- PR：" + task.PRURL)
	}
	if task.ResultSummary != "" {
		b.WriteString("\n- 摘要：" + task.ResultSummary)
	}
	if task.BlockedReason != "" {
		b.WriteString("\n- 阻塞原因：" + task.BlockedReason)
	}
	if len(unblocked) > 0 {
		b.WriteString("\n- 新就绪下游任务：" + strings.Join(unblocked, "、"))
	}
	return b.String()
}
