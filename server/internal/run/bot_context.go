package run

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	defaultBotMemoryMaxBytes = 8192
	maxPromptBotTodos        = 50
)

type botPromptTodo struct {
	ID         string
	Title      string
	Note       string
	DueAt      *time.Time
	FollowUpAt *time.Time
}

type botPromptWakeup struct {
	ID          string
	Source      string
	SourceID    string
	RoutineName string
	TodoID      string
	Prompt      string
	ScheduledAt time.Time
}

func (w botPromptWakeup) isAutonomous() bool {
	return w.Source != "" && w.Source != "manual_wake"
}

type botPromptContext struct {
	Enabled       bool
	MemoryContent string
	MemoryBytes   int
	MemoryMax     int
	Todos         []botPromptTodo
	TotalOpenTodo int
	Wakeup        *botPromptWakeup
}

func (s *Service) loadBotPromptContext(ctx context.Context, workspaceID, agentID, workItemID string) (*botPromptContext, error) {
	var enabled bool
	err := s.pool.QueryRow(ctx, `
		SELECT enabled FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&enabled)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, unavailable()
	}

	var wakeup *botPromptWakeup
	if workItemID != "" {
		var w botPromptWakeup
		wErr := s.pool.QueryRow(ctx, `
			SELECT bw.id::text, bw.source, bw.source_id,
			       coalesce(wf.name, ''), coalesce(bw.todo_id::text, ''),
			       bw.prompt, bw.scheduled_at
			FROM agent_bot_wakeups bw
			LEFT JOIN workflows wf
			  ON bw.source = 'routine' AND wf.workspace_id = bw.workspace_id AND wf.id::text = bw.source_id
			WHERE bw.workspace_id = $1 AND bw.work_item_id = $2
			ORDER BY bw.created_at DESC LIMIT 1`,
			workspaceID, workItemID).Scan(
			&w.ID, &w.Source, &w.SourceID, &w.RoutineName, &w.TodoID, &w.Prompt, &w.ScheduledAt,
		)
		if wErr == nil {
			w.ScheduledAt = w.ScheduledAt.UTC()
			wakeup = &w
		} else if !errors.Is(wErr, pgx.ErrNoRows) {
			return nil, unavailable()
		}
	}

	if !enabled && wakeup == nil {
		return nil, nil
	}

	out := &botPromptContext{
		Enabled:   enabled,
		MemoryMax: defaultBotMemoryMaxBytes,
		Wakeup:    wakeup,
	}

	var memContent string
	var memMax int
	mErr := s.pool.QueryRow(ctx, `
		SELECT content, max_bytes FROM agent_bot_memories
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&memContent, &memMax)
	if mErr == nil {
		out.MemoryContent = memContent
		out.MemoryBytes = len(memContent)
		if memMax > 0 {
			out.MemoryMax = memMax
		}
	} else if !errors.Is(mErr, pgx.ErrNoRows) {
		return nil, unavailable()
	}

	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM agent_bot_todos
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'open'`,
		workspaceID, agentID).Scan(&out.TotalOpenTodo); err != nil {
		return nil, unavailable()
	}

	tRows, err := s.pool.Query(ctx, `
		SELECT id::text, title, note, due_at, follow_up_at
		FROM agent_bot_todos
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'open'
		ORDER BY coalesce(due_at, follow_up_at) ASC NULLS LAST, created_at ASC
		LIMIT $3`, workspaceID, agentID, maxPromptBotTodos)
	if err != nil {
		return nil, unavailable()
	}
	defer tRows.Close()
	for tRows.Next() {
		var td botPromptTodo
		if err := tRows.Scan(&td.ID, &td.Title, &td.Note, &td.DueAt, &td.FollowUpAt); err != nil {
			return nil, unavailable()
		}
		if td.DueAt != nil {
			u := td.DueAt.UTC()
			td.DueAt = &u
		}
		if td.FollowUpAt != nil {
			u := td.FollowUpAt.UTC()
			td.FollowUpAt = &u
		}
		out.Todos = append(out.Todos, td)
	}
	if tRows.Err() != nil {
		return nil, unavailable()
	}
	return out, nil
}

func botBrowserSessionName(agentID string) string {
	compact := strings.ReplaceAll(strings.TrimSpace(strings.ToLower(agentID)), "-", "")
	if len(compact) > 12 {
		compact = compact[:12]
	}
	if compact == "" {
		return "bot"
	}
	return "bot-" + compact
}

func wakeupSourceLabel(source string) string {
	switch source {
	case "followup":
		return "预约跟进（followup）"
	case "routine":
		return "例行任务（routine）"
	case "heartbeat":
		return "周期巡检（heartbeat）"
	case "alert":
		return "告警（alert）"
	case "manual_wake":
		return "手动唤醒（manual_wake）"
	default:
		return source
	}
}

func renderBotPromptSection(agentID, topicKind string, ctx *botPromptContext) string {
	if ctx == nil {
		return ""
	}
	remaining := ctx.MemoryMax - ctx.MemoryBytes
	if remaining < 0 {
		remaining = 0
	}
	var b strings.Builder
	b.WriteString("\n## Bot 上下文\n")

	b.WriteString(fmt.Sprintf("\n### 长期记忆（MEMORY.md · 已用 %d / %d 字节，剩余 %d 字节）\n",
		ctx.MemoryBytes, ctx.MemoryMax, remaining))
	if trimmed := strings.TrimSpace(ctx.MemoryContent); trimmed != "" {
		b.WriteString(trimmed)
		b.WriteString("\n")
	} else {
		b.WriteString("（暂无记录）\n")
	}

	b.WriteString(fmt.Sprintf("\n### 当前待办（Open Work · %d 项）\n", ctx.TotalOpenTodo))
	if len(ctx.Todos) == 0 {
		b.WriteString("（暂无未完成待办）\n")
	} else {
		for _, td := range ctx.Todos {
			meta := make([]string, 0, 2)
			if td.DueAt != nil {
				meta = append(meta, "截止 "+td.DueAt.Format(time.RFC3339))
			}
			if td.FollowUpAt != nil {
				meta = append(meta, "跟进 "+td.FollowUpAt.Format(time.RFC3339))
			}
			suffix := ""
			if len(meta) > 0 {
				suffix = "（" + strings.Join(meta, "，") + "）"
			}
			b.WriteString(fmt.Sprintf("- [%s] %s%s\n", td.ID, td.Title, suffix))
			if note := strings.TrimSpace(td.Note); note != "" {
				b.WriteString("  " + truncateRunes(strings.Join(strings.Fields(note), " "), 240) + "\n")
			}
		}
		if ctx.TotalOpenTodo > len(ctx.Todos) {
			b.WriteString(fmt.Sprintf("（其余 %d 项可用 `podgents bot todo list %s --status open` 查看）\n",
				ctx.TotalOpenTodo-len(ctx.Todos), agentID))
		}
	}

	if ctx.Wakeup != nil {
		b.WriteString("\n### 本次唤醒\n")
		label := wakeupSourceLabel(ctx.Wakeup.Source)
		if ctx.Wakeup.RoutineName != "" {
			label += " · " + ctx.Wakeup.RoutineName
		}
		b.WriteString(fmt.Sprintf("来源：%s\n", label))
		b.WriteString(fmt.Sprintf("计划时间：%s\n", ctx.Wakeup.ScheduledAt.Format(time.RFC3339)))
		if ctx.Wakeup.TodoID != "" {
			b.WriteString(fmt.Sprintf("关联待办：%s\n", ctx.Wakeup.TodoID))
		}
		if prompt := strings.TrimSpace(ctx.Wakeup.Prompt); prompt != "" {
			b.WriteString("指令：\n" + prompt + "\n")
		}
		if ctx.Wakeup.isAutonomous() {
			b.WriteString("静默约定：若无实质进展或需要通知用户的内容，仅输出 `" + v1.NoReplyToken + "`，不要发送聊天消息。\n")
		}
	} else if topicKind == "bot_home" {
		b.WriteString("\n### 本次唤醒\n来源：人工消息（常驻主会话）\n")
	}

	session := botBrowserSessionName(agentID)
	b.WriteString("\n### Bot 自助工具\n")
	b.WriteString(fmt.Sprintf("- 记忆：`podgents bot memory get|set|append|clear %s`\n", agentID))
	b.WriteString(fmt.Sprintf("- 待办：`podgents bot todo list|add|done|remove %s`\n", agentID))
	b.WriteString(fmt.Sprintf("- 延迟跟进：`podgents bot followup list|add|cancel %s`（`--in 20m` / `--at <RFC3339>` / `--todo <id>`）\n", agentID))
	b.WriteString(fmt.Sprintf("- 例行任务：`podgents automation create|update ... --bot %s`（支持 `--slot` / `--silent-on-no-reply`）\n", agentID))
	b.WriteString(fmt.Sprintf("- 浏览器固定会话：`agent-browser --session %s`（或 `AGENT_BROWSER_SESSION=%s`）\n", session, session))
	return b.String()
}
