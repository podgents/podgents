package run

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

type promptProjectInfo struct {
	ID               string
	Key              string
	Name             string
	Status           string
	DispatchMode     string
	Brief            string
	MaxParallelTasks int
	Repositories     []topic.ProjectRepository
}

type promptProjectMember struct {
	AgentID     string
	Name        string
	Role        string
	Description string
	Enabled     bool
}

type promptProjectTask struct {
	ID            string
	Seq           int
	Title         string
	Spec          string
	Status        string
	Priority      string
	AssigneeKind  string
	AssigneeName  string
	ReviewerName  string
	TopicID       string
	Branch        string
	PRURL         string
	ResultSummary string
	BlockedReason string
	DependsOnKeys []string
	BlockedBy     int
}

const (
	maxPromptProjectBriefRunes = 4000
	maxPromptProjectTasks      = 40
	maxPromptTaskSpecRunes     = 4000
)

// loadProjectPromptBlock builds the dynamic project context section injected into project_lead,
// project_task, and project-linked standard topic runs.
func (s *Service) loadProjectPromptBlock(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string, row topicPromptRow) (string, error) {
	if strings.TrimSpace(row.ProjectID) == "" {
		return "", nil
	}
	proj, found, err := s.loadPromptProjectInfo(ctx, q, workspaceID, row.ProjectID)
	if err != nil || !found {
		return "", err
	}
	switch row.Kind {
	case topic.KindProjectLead:
		members, err := s.loadPromptProjectMembers(ctx, q, workspaceID, proj.ID)
		if err != nil {
			return "", err
		}
		tasks, err := s.loadPromptProjectTasks(ctx, q, workspaceID, proj.ID, proj.Key)
		if err != nil {
			return "", err
		}
		return renderProjectLeadContext(proj, members, tasks), nil
	case topic.KindProjectTask:
		taskItem, ok, err := s.loadPromptTaskByTopic(ctx, q, workspaceID, proj.ID, proj.Key, topicID)
		if err != nil {
			return "", err
		}
		if !ok {
			return renderProjectBasicContext(proj), nil
		}
		upstream, err := s.loadPromptTaskUpstream(ctx, q, workspaceID, proj.ID, proj.Key, taskItem.ID)
		if err != nil {
			return "", err
		}
		return renderProjectTaskContext(proj, taskItem, upstream), nil
	default:
		if strings.TrimSpace(proj.Brief) == "" && len(proj.Repositories) == 0 {
			return "", nil
		}
		return renderProjectBasicContext(proj), nil
	}
}

func (s *Service) loadPromptProjectInfo(ctx context.Context, q sqlkit.Querier, workspaceID, projectID string) (promptProjectInfo, bool, error) {
	var p promptProjectInfo
	var reposRaw []byte
	err := q.QueryRow(ctx, `
		SELECT id::text, key, name, status, dispatch_mode, brief, max_parallel_tasks, repositories
		FROM projects
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, projectID).Scan(
		&p.ID, &p.Key, &p.Name, &p.Status, &p.DispatchMode, &p.Brief, &p.MaxParallelTasks, &reposRaw,
	)
	if sqlkit.IsNotFound(err) {
		return promptProjectInfo{}, false, nil
	}
	if err != nil {
		return promptProjectInfo{}, false, unavailable()
	}
	if len(reposRaw) > 0 {
		_ = json.Unmarshal(reposRaw, &p.Repositories)
	}
	return p, true, nil
}

func (s *Service) loadPromptProjectMembers(ctx context.Context, q sqlkit.Querier, workspaceID, projectID string) ([]promptProjectMember, error) {
	out, err := sqlkit.QueryAllCap(ctx, q, 8, `
		SELECT pm.agent_id::text, coalesce(a.name, ''), pm.role, coalesce(a.description, ''), coalesce(a.enabled, false)
		FROM project_members pm
		JOIN agents a ON a.workspace_id = pm.workspace_id AND a.id = pm.agent_id
		  AND a.deleted_at IS NULL AND a.archived_at IS NULL
		WHERE pm.workspace_id = $1 AND pm.project_id = $2
		ORDER BY pm.created_at, a.name`,
		func(sc sqlkit.Scanner) (promptProjectMember, error) {
			var m promptProjectMember
			err := sc.Scan(&m.AgentID, &m.Name, &m.Role, &m.Description, &m.Enabled)
			return m, err
		}, workspaceID, projectID)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) loadPromptProjectTasks(ctx context.Context, q sqlkit.Querier, workspaceID, projectID, projectKey string) ([]promptProjectTask, error) {
	items, err := sqlkit.QueryAllCap(ctx, q, 16, `
		SELECT t.id::text, t.seq, t.title, t.status, t.priority,
		       t.assignee_kind, coalesce(au.display_name, aa.name, ''),
		       coalesce(ru.display_name, ra.name, ''),
		       coalesce(t.topic_id::text, ''), t.branch, t.pr_url, t.blocked_reason
		FROM project_tasks t
		LEFT JOIN users au ON t.assignee_kind = 'user' AND au.id = t.assignee_id
		LEFT JOIN agents aa ON t.assignee_kind = 'agent' AND aa.id = t.assignee_id
		LEFT JOIN users ru ON t.reviewer_kind = 'user' AND ru.id = t.reviewer_id
		LEFT JOIN agents ra ON t.reviewer_kind = 'agent' AND ra.id = t.reviewer_id
		WHERE t.workspace_id = $1 AND t.project_id = $2 AND t.deleted_at IS NULL
		ORDER BY t.position ASC, t.seq ASC
		LIMIT $3`,
		func(sc sqlkit.Scanner) (promptProjectTask, error) {
			var item promptProjectTask
			err := sc.Scan(&item.ID, &item.Seq, &item.Title, &item.Status, &item.Priority,
				&item.AssigneeKind, &item.AssigneeName, &item.ReviewerName,
				&item.TopicID, &item.Branch, &item.PRURL, &item.BlockedReason)
			return item, err
		}, workspaceID, projectID, maxPromptProjectTasks)
	if err != nil {
		return nil, unavailable()
	}
	if len(items) == 0 {
		return items, nil
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	type depRow struct {
		Seq  int
		Done bool
	}
	depsByTask, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT d.task_id::text, dep.seq, (dep.status = 'done')
		FROM project_task_dependencies d
		JOIN project_tasks dep ON dep.id = d.depends_on_task_id AND dep.deleted_at IS NULL
		WHERE d.workspace_id = $1 AND d.project_id = $2 AND d.task_id = ANY($3::uuid[])
		ORDER BY dep.seq`,
		func(sc sqlkit.Scanner) (string, depRow, error) {
			var tid string
			var r depRow
			err := sc.Scan(&tid, &r.Seq, &r.Done)
			return tid, r, err
		}, workspaceID, projectID, ids)
	if err != nil {
		return nil, unavailable()
	}
	for i := range items {
		for _, dep := range depsByTask[items[i].ID] {
			items[i].DependsOnKeys = append(items[i].DependsOnKeys, formatPromptTaskKey(projectKey, dep.Seq))
			if !dep.Done {
				items[i].BlockedBy++
			}
		}
	}
	return items, nil
}

func (s *Service) loadPromptTaskByTopic(ctx context.Context, q sqlkit.Querier, workspaceID, projectID, projectKey, topicID string) (promptProjectTask, bool, error) {
	var item promptProjectTask
	err := q.QueryRow(ctx, `
		SELECT t.id::text, t.seq, t.title, t.spec, t.status, t.priority,
		       t.assignee_kind, coalesce(au.display_name, aa.name, ''),
		       coalesce(ru.display_name, ra.name, ''),
		       coalesce(t.topic_id::text, ''), t.branch, t.pr_url, t.result_summary, t.blocked_reason
		FROM project_tasks t
		LEFT JOIN users au ON t.assignee_kind = 'user' AND au.id = t.assignee_id
		LEFT JOIN agents aa ON t.assignee_kind = 'agent' AND aa.id = t.assignee_id
		LEFT JOIN users ru ON t.reviewer_kind = 'user' AND ru.id = t.reviewer_id
		LEFT JOIN agents ra ON t.reviewer_kind = 'agent' AND ra.id = t.reviewer_id
		WHERE t.workspace_id = $1 AND t.project_id = $2 AND t.topic_id = $3 AND t.deleted_at IS NULL
		LIMIT 1`, workspaceID, projectID, topicID).Scan(
		&item.ID, &item.Seq, &item.Title, &item.Spec, &item.Status, &item.Priority,
		&item.AssigneeKind, &item.AssigneeName, &item.ReviewerName,
		&item.TopicID, &item.Branch, &item.PRURL, &item.ResultSummary, &item.BlockedReason,
	)
	if sqlkit.IsNotFound(err) {
		return promptProjectTask{}, false, nil
	}
	if err != nil {
		return promptProjectTask{}, false, unavailable()
	}
	_ = projectKey
	return item, true, nil
}

func (s *Service) loadPromptTaskUpstream(ctx context.Context, q sqlkit.Querier, workspaceID, projectID, projectKey, taskID string) ([]promptProjectTask, error) {
	out, err := sqlkit.QueryAllCap(ctx, q, 4, `
		SELECT dep.id::text, dep.seq, dep.title, dep.status, dep.branch, dep.pr_url, dep.result_summary
		FROM project_task_dependencies d
		JOIN project_tasks dep ON dep.id = d.depends_on_task_id AND dep.deleted_at IS NULL
		WHERE d.workspace_id = $1 AND d.project_id = $2 AND d.task_id = $3
		ORDER BY dep.seq`,
		func(sc sqlkit.Scanner) (promptProjectTask, error) {
			var item promptProjectTask
			err := sc.Scan(&item.ID, &item.Seq, &item.Title, &item.Status, &item.Branch, &item.PRURL, &item.ResultSummary)
			return item, err
		}, workspaceID, projectID, taskID)
	if err != nil {
		return nil, unavailable()
	}
	_ = projectKey
	return out, nil
}

func formatPromptTaskKey(projectKey string, seq int) string {
	if strings.TrimSpace(projectKey) == "" {
		return fmt.Sprintf("#%d", seq)
	}
	return fmt.Sprintf("%s-%d", projectKey, seq)
}

func renderProjectRepos(b *strings.Builder, repos []topic.ProjectRepository) {
	if len(repos) == 0 {
		return
	}
	b.WriteString("\n### 项目关联仓库\n")
	for _, repo := range repos {
		branch := ""
		if repo.DefaultBranch != "" {
			branch = "（默认分支 " + repo.DefaultBranch + "）"
		}
		name := repo.Name
		if name == "" {
			name = repo.URL
		}
		fmt.Fprintf(b, "- %s — %s%s\n", name, repo.URL, branch)
	}
}

func renderProjectBasicContext(proj promptProjectInfo) string {
	var b strings.Builder
	b.WriteString("\n## 所属项目\n")
	fmt.Fprintf(&b, "项目：%s（ID：%s，状态：%s）\n", proj.Name, proj.ID, proj.Status)
	if brief := strings.TrimSpace(proj.Brief); brief != "" {
		b.WriteString("\n### 项目上下文\n")
		b.WriteString(truncateRunes(brief, maxPromptProjectBriefRunes) + "\n")
	}
	renderProjectRepos(&b, proj.Repositories)
	return b.String()
}

func renderProjectLeadContext(proj promptProjectInfo, members []promptProjectMember, tasks []promptProjectTask) string {
	var b strings.Builder
	b.WriteString("\n## 项目 Lead 指挥台\n")
	keyTag := ""
	if proj.Key != "" {
		keyTag = " [" + proj.Key + "]"
	}
	fmt.Fprintf(&b, "你是项目「%s」%s 的 Lead Agent（项目 ID：`%s`）。\n", proj.Name, keyTag, proj.ID)
	fmt.Fprintf(&b, "状态：%s｜派发策略：%s｜最大并发任务数：%d\n", proj.Status, proj.DispatchMode, proj.MaxParallelTasks)

	if brief := strings.TrimSpace(proj.Brief); brief != "" {
		b.WriteString("\n### 项目上下文与约定\n")
		b.WriteString(truncateRunes(brief, maxPromptProjectBriefRunes) + "\n")
	}
	renderProjectRepos(&b, proj.Repositories)

	if len(members) > 0 {
		b.WriteString("\n### 项目团队成员\n")
		for _, m := range members {
			state := ""
			if !m.Enabled {
				state = "，已停用"
			}
			duty := ""
			if d := roleLine(m.Description); d != "" {
				duty = " · " + d
			}
			fmt.Fprintf(&b, "- %s（`agent:%s`，角色：%s%s%s）\n", m.Name, m.AgentID, m.Role, state, duty)
		}
	}

	b.WriteString("\n### 当前任务板\n")
	if len(tasks) == 0 {
		b.WriteString("（暂无任务）\n")
	} else {
		for _, t := range tasks {
			key := formatPromptTaskKey(proj.Key, t.Seq)
			assignee := "未指派"
			if t.AssigneeName != "" {
				assignee = t.AssigneeName
			}
			extra := make([]string, 0, 4)
			extra = append(extra, t.Status, t.Priority, "执行："+assignee)
			if len(t.DependsOnKeys) > 0 {
				if t.BlockedBy > 0 {
					extra = append(extra, "等待："+strings.Join(t.DependsOnKeys, ","))
				} else {
					extra = append(extra, "依赖已满足")
				}
			}
			if t.PRURL != "" {
				extra = append(extra, "PR："+t.PRURL)
			}
			if t.BlockedReason != "" {
				extra = append(extra, "阻塞："+truncateRunes(t.BlockedReason, 80))
			}
			fmt.Fprintf(&b, "- **%s** `%s` %s（%s）\n", key, t.ID, t.Title, strings.Join(extra, "｜"))
		}
	}

	b.WriteString("\n### Lead 编排指令\n")
	fmt.Fprintf(&b, "- 职责隔离：Lead 会话只负责需求对齐、拆解、派发、验收与推进，不要在 Lead 窗口直接执行具体开发任务；即使任务的执行者与 Lead 是同一个智能体，也必须通过 `podgents project task dispatch` 或 `dispatch-ready` 为任务创建独立执行话题与会话，避免串台。\n")
	fmt.Fprintf(&b, "- 更新项目配置：`podgents project update %s [--lead <agent-id>|none] [--dispatch-mode autonomous|review_before_dispatch] [--status active|paused|completed] [--brief-file <path>] [--max-parallel <n>]`\n", proj.ID)
	fmt.Fprintf(&b, "- 创建任务：`podgents project task create %s --title \"...\" --spec-file ./spec.md --priority high --assignee agent:<id> [--depends-on <task-id>]`\n", proj.ID)
	fmt.Fprintf(&b, "- 更新任务：`podgents project task update %s <task-id> --status done|todo|blocked ...`\n", proj.ID)
	fmt.Fprintf(&b, "- 派发任务：`podgents project task dispatch %s <task-id>` 或一键派发就绪任务 `podgents project task dispatch-ready %s`\n", proj.ID, proj.ID)
	if proj.DispatchMode == topic.ProjectDispatchAutonomous {
		b.WriteString("- 当前为自主推进模式：拆解任务与依赖后可直接按并发上限派发就绪任务；收到任务完成/验收/阻塞事件后主动验收并推进下游，仅在关键决策或无法自动解除的阻塞时用 `--form-file`/`--blocks-file` 向人确认。\n")
	} else {
		b.WriteString("- 当前为先确认后派发模式：拆解好任务与依赖后，先向用户展示计划摘要并等待用户确认；收到用户确认后由你派发（或由用户在工作台直接派发）。\n")
	}
	return b.String()
}

func renderProjectTaskContext(proj promptProjectInfo, item promptProjectTask, upstream []promptProjectTask) string {
	var b strings.Builder
	key := formatPromptTaskKey(proj.Key, item.Seq)
	b.WriteString("\n## 项目任务上下文\n")
	fmt.Fprintf(&b, "所属项目：%s（ID：`%s`）\n", proj.Name, proj.ID)
	fmt.Fprintf(&b, "当前任务：**%s** %s（任务 ID：`%s`｜状态：%s｜优先级：%s）\n", key, item.Title, item.ID, item.Status, item.Priority)
	b.WriteString("执行隔离：这是该任务的独立执行会话，与项目 Lead 指挥窗口相互独立，请专注完成当前任务并通过汇报命令回传结果。\n")
	if item.ReviewerName != "" {
		fmt.Fprintf(&b, "评审者：%s\n", item.ReviewerName)
	}
	if brief := strings.TrimSpace(proj.Brief); brief != "" {
		b.WriteString("\n### 项目上下文与约定\n")
		b.WriteString(truncateRunes(brief, maxPromptProjectBriefRunes) + "\n")
	}
	renderProjectRepos(&b, proj.Repositories)
	if spec := strings.TrimSpace(item.Spec); spec != "" {
		b.WriteString("\n### 任务说明与验收标准\n")
		b.WriteString(truncateRunes(spec, maxPromptTaskSpecRunes) + "\n")
	}
	if len(upstream) > 0 {
		b.WriteString("\n### 前置依赖成果\n")
		for _, u := range upstream {
			fmt.Fprintf(&b, "- **%s** %s（%s）", formatPromptTaskKey(proj.Key, u.Seq), u.Title, u.Status)
			if u.Branch != "" {
				fmt.Fprintf(&b, " 分支 `%s`", u.Branch)
			}
			if u.PRURL != "" {
				fmt.Fprintf(&b, " %s", u.PRURL)
			}
			if u.ResultSummary != "" {
				fmt.Fprintf(&b, "\n  %s", u.ResultSummary)
			}
			b.WriteByte('\n')
		}
	}
	fmt.Fprintf(&b, "\n### 任务汇报\n完成或遇阻时务必更新任务状态，系统将自动通知项目 Lead：\n"+
		"- 提交验收：`podgents project task report %s %s --status in_review --branch <分支> --pr-url <PR链接> --summary \"<摘要>\"`\n"+
		"- 汇报阻塞：`podgents project task report %s %s --status blocked --blocked-reason \"<原因>\"`\n"+
		"- 不要在任务执行话题中向用户发送确认表单或交互式审批卡片（如 `--form-file` / `--blocks-file` 中的 `form`/`confirm`）；若需人工决策或澄清，直接汇报阻塞交由项目 Lead 统一对接用户。\n",
		proj.ID, item.ID, proj.ID, item.ID)
	return b.String()
}
