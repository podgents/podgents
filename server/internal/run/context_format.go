package run

import (
	"fmt"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/routing"
)

// routingPrompt describes the group's ordered handoff rules and the exact handoff command.
func routingPrompt(topicID string, topic topicPromptRow, participants []promptParticipant) string {
	if strings.TrimSpace(topic.GroupName) == "" || len(topic.GroupRoutingRules) == 0 {
		return ""
	}
	names := make(map[string]string, len(participants))
	for _, participant := range participants {
		if participant.Kind == "agent" && participant.Name != "" {
			names[participant.ID] = participant.Name
		}
	}
	nameOf := func(agentID string) string {
		if name := names[agentID]; name != "" {
			return name
		}
		return shortID(agentID)
	}
	var builder strings.Builder
	builder.WriteString("\n### 工作群交接\n")
	builder.WriteString("按本群规则交接；需要交接时先声明结论，不要直接指定规则外的目标。\n")
	for _, rule := range topic.GroupRoutingRules {
		when := ""
		switch rule.When.Kind {
		case routing.WhenOutcome:
			when = "结论「" + rule.When.Value + "」"
		case routing.WhenJudge:
			when = "模型判断「" + rule.When.Condition + "」"
		case routing.WhenAlways:
			when = "其余"
		}
		if when == "" {
			continue
		}
		then := ""
		switch rule.Then.Action {
		case routing.ActionHandoff:
			if len(rule.Then.AgentIDs) == 1 {
				then = "交给 " + nameOf(rule.Then.AgentIDs[0])
			}
		case routing.ActionChoose:
			if len(rule.Then.AgentIDs) == 0 {
				then = "由当前 Agent 在名册内选择"
			} else {
				labels := make([]string, 0, len(rule.Then.AgentIDs))
				for _, agentID := range rule.Then.AgentIDs {
					labels = append(labels, nameOf(agentID))
				}
				then = "由当前 Agent 在 " + strings.Join(labels, "、") + " 中选择"
			}
		case routing.ActionEnd:
			then = "结束交接"
		case routing.ActionAutomation:
			then = "运行自动化"
		}
		if then == "" {
			continue
		}
		builder.WriteString("- " + when + " → " + then + "\n")
	}
	builder.WriteString("需要交接时用 `podgents topic handoff " + topicID +
		" --outcome <结论> --note-file ./handoff.md`；交接说明写清已完成的工作和下一步。\n")
	for _, rule := range topic.GroupRoutingRules {
		if rule.Then.Action == routing.ActionChoose {
			builder.WriteString("需要在名册内自行选择目标时，再加 `--to <agent-id>`。\n")
			break
		}
	}
	return builder.String()
}

// promptIntro opens the dynamic context with where this run is, why it is running, and its next step.
func promptIntro(topicID string, topic topicPromptRow, run Run, firstRun bool, inputs int, canPost bool) string {
	var builder strings.Builder
	builder.WriteString("## 话题\n")
	builder.WriteString("标题：" + topic.Title + "\n")
	builder.WriteString("ID：" + topicID + "\n")
	builder.WriteString("可见性：" + visibilityPrompt(topic.Visibility) + "\n")
	builder.WriteString("模式：" + topicModePrompt(topic.Kind, topic.Mode) + "\n")
	builder.WriteString("状态：" + statusPrompt(topic.Status) + "\n")
	fmt.Fprintf(&builder, "这轮轮到你：%s；消息已带到 #%d。\n", triggerPrompt(run.Trigger), run.InputWatermark)
	if inputs > 0 {
		fmt.Fprintf(&builder, "这轮有 %d 条新输入，列在下面。\n", inputs)
	}
	skipRename := topic.Kind == "bot_home" || topic.Kind == "project_lead" || topic.Kind == "project_task"
	builder.WriteString(nextStepPrompt(topic.Mode, firstRun && !skipRename, topicID))
	if topic.Kind != "project_lead" {
		builder.WriteString(topicStatusBlock(topicID))
	}
	builder.WriteString(replyInstruction(topicID, canPost))
	return builder.String()
}

func topicModePrompt(kind, mode string) string {
	switch kind {
	case "bot_home":
		return "Bot 常驻主会话（直接发消息即可触发，无需 @）。"
	case "project_lead":
		return "项目 Lead 专属指挥会话（直接发消息即可触发，无需 @）。"
	case "project_task":
		return "项目任务独立执行会话（直接发消息即可触发，无需 @）。"
	default:
		return modePrompt(mode)
	}
}

func topicShortModeLabel(kind, mode string) string {
	switch kind {
	case "bot_home":
		return "Bot 主会话"
	case "project_lead":
		return "项目 Lead 指挥会话"
	case "project_task":
		return "项目任务执行会话"
	default:
		return shortModeLabel(mode)
	}
}

// replyInstruction says how this turn's words reach the topic.
func replyInstruction(topicID string, canPost bool) string {
	if canPost {
		return "发言用 `podgents topic message post " + topicID + " --body-file ./reply.md`：" +
			"先把正文写进文件再发，发完删掉；发过之后最终输出只是兜底，不会再发一条。\n"
	}
	return "没有 collab.topic.message 权限时不用命令：这轮的最终输出就是话题消息，不要再另外发。\n"
}

// nextStepPrompt states this run's first action in one sentence.
func nextStepPrompt(mode string, firstRun bool, topicID string) string {
	if firstRun {
		return "这是话题的第一次运行：读完下面的内容，先按你的理解把标题改成一个能说明这件事的名字——" +
			"`podgents topic update " + topicID + " --title \"...\"`（一句话，同语言，不加引号，不用句末标点，" +
			"不超过 20 字；已经说得清楚就不改；没有 collab.topic.manage 权限就跳过），再开工。\n"
	}
	if mode == "directed" {
		return "接下来：处理这件事，结果按下面的方式发出来。\n"
	}
	return "接下来：读下面的消息，判断该不该你接、要做什么。\n"
}

// topicStatusBlock explains how to keep the topic's business status aligned with real work state.
func topicStatusBlock(topicID string) string {
	return "改状态：事实变了才改，`podgents topic update " + topicID + " --status <值>`——" +
		"要动手改成 in_progress，等对方回答或确认改成 awaiting_feedback，做完改成 done；" +
		"已经是这个值就别重复写，这轮不改变任务状态就不动。" +
		"改之前现读一次现状（`podgents topic get " + topicID + "`）：已经是 done 或 cancelled 就不往回改，" +
		"可能是别人刚设的。没有 collab.topic.manage 权限就跳过。\n"
}

func statusPrompt(status string) string {
	switch status {
	case "todo":
		return "待办（todo）"
	case "in_progress":
		return "进行中（in_progress）"
	case "awaiting_feedback":
		return "等对方回答或确认（awaiting_feedback）"
	case "done":
		return "已完成（done）"
	case "cancelled":
		return "已取消（cancelled）"
	default:
		return status
	}
}

func repositoryRoster(repositories promptRepositoryList) string {
	if len(repositories.Items) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("\n## 仓库\n")
	builder.WriteString("工作空间登记过这些仓库，要动代码就 `git clone` 到当前目录：\n")
	for _, repository := range repositories.Items {
		branch := ""
		if repository.DefaultBranch != "" {
			branch = "（默认分支 " + repository.DefaultBranch + "）"
		}
		fmt.Fprintf(&builder, "- %s — %s%s\n", repository.Name, repository.URL, branch)
	}
	if repositories.Total > len(repositories.Items) {
		fmt.Fprintf(&builder, "（共 %d 个，这里只列前 %d 个；其余地址请向使用人要。）\n",
			repositories.Total, len(repositories.Items))
	}
	return builder.String()
}

func repositoryGrantHint() string {
	return "\n## 仓库\n本次授权没有 `workspace.repo.read`：要 clone 仓库时看不到空间登记的地址，" +
		"请向使用人要，或请其在 Agent 页授予 `workspace.repo.read`。\n"
}

func modePrompt(mode string) string {
	switch mode {
	case "free":
		return "自由发言。和任何聊天室一样，每个人都会看到每条消息，有话想说的时候就说。"
	case "directed":
		return "指定发言。只有被 @ 的智能体才发言。"
	default:
		return mode
	}
}

func visibilityPrompt(visibility string) string {
	switch visibility {
	case "public":
		return "公开（同空间成员可读）"
	case "private":
		return "私有（仅参与者可读）"
	default:
		return visibility
	}
}

func triggerPrompt(trigger string) string {
	switch trigger {
	case "mention":
		return "有人 @ 了你"
	case "free":
		return "自由发言，可自行判断是否回应"
	case "group_first":
		return "工作群的首条消息默认交给你"
	case "group_handoff":
		return "工作群里上一环节交接给你"
	case "automation":
		return "自动化流程把这项工作交给你"
	case "schedule":
		return "到达定时唤醒计划"
	case "start":
		return "子话题创建者启动了讨论"
	case "direct":
		return "明确指派给你"
	default:
		return trigger
	}
}

func participantRoster(participants []promptParticipant, selfName, selfAgentID string) string {
	var builder strings.Builder
	builder.WriteString("你是 " + selfName + "，是这个话题中的一员；话题里有人，也有其他智能体，每个人都会看到你写的内容。\n")
	if len(participants) == 0 {
		return builder.String()
	}
	builder.WriteByte('\n')
	for _, item := range participants {
		name := item.Name
		if name == "" {
			name = shortID(item.ID)
		}
		kind := "人"
		if item.Kind == "agent" {
			switch {
			case item.IsDirectModel:
				kind = "模型"
			case item.IsBot:
				kind = "Bot"
			default:
				kind = "智能体"
			}
		}
		role := ""
		if duty := roleLine(item.Description); duty != "" {
			role = " · 职责：" + duty
		}
		switch {
		case item.Kind == "agent" && item.ID == selfAgentID:
			fmt.Fprintf(&builder, "- %s（%s，你%s）\n", name, kind, role)
		case item.Role == "owner":
			fmt.Fprintf(&builder, "- %s（%s，负责人%s）\n", name, kind, role)
		default:
			fmt.Fprintf(&builder, "- %s（%s%s）\n", name, kind, role)
		}
	}
	return builder.String()
}

const roleLineMaxRunes = 200

func roleLine(description string) string {
	duty := strings.Join(strings.Fields(description), " ")
	if duty == "" {
		return ""
	}
	return truncateRunes(duty, roleLineMaxRunes)
}

func countAgentParticipants(participants []promptParticipant) int {
	count := 0
	for _, item := range participants {
		if item.Kind == "agent" {
			count++
		}
	}
	return count
}

func respondingGuidelines(mode, trigger string, agentCount int) string {
	return respondingGuidelinesForKind("", mode, trigger, agentCount)
}

func respondingGuidelinesForKind(topicKind, mode, trigger string, agentCount int) string {
	var builder strings.Builder
	if mode == "directed" || trigger == "direct" {
		switch trigger {
		case "group_first":
			builder.WriteString("- 这个话题的首条消息默认交给你，按工作群约定处理。\n")
		case "group_handoff":
			builder.WriteString("- 工作群里上一环节把工作交接给了你，接着做。\n")
		case "automation":
			builder.WriteString("- 自动化流程把这项工作交给你，按指令完成。\n")
		case "schedule":
			builder.WriteString("- 本次为自主定时唤醒，按唤醒指令检查并处理；若无实质进展则保持静默。\n")
		case "start":
			builder.WriteString("- 子话题创建者启动了讨论，先读启动前的内容，再决定如何接手。\n")
		case "direct":
			builder.WriteString("- 对方正在直接与你对话，直接回应即可。\n")
		default:
			builder.WriteString("- 上面有人 @ 了你，回答别人问你的问题。\n")
		}
	} else {
		builder.WriteString("- 像话题里的一个人那样自己判断要不要发言：一个回答、一个观点、一个问题、一处纠正、" +
			"一个结果，或者别人正在等的回应，有话要说就说；有人 @ 你时回复。\n")
		builder.WriteString("- 如果你要说的话别人已经说过，就保持沉默，不要重复、附和、道谢或总结。\n")
		if agentCount <= 1 {
			builder.WriteString("- 没有 @ 你的请求：指令明确且需要动手时直接执行；如果只是开放讨论或需求尚不明确，先给方案或确认后再动手。\n")
		} else {
			builder.WriteString("- 没有 @ 你的请求：职责明确归你、不会与其他成员冲突且指令清晰时，直接认领并执行；" +
				"如果归属不明确、多方职责重叠或只是探讨方案，先给建议、说明该由谁处理或保持沉默，不要擅自执行有副作用的操作（改代码或文件、发布、写入或删除数据）。\n")
		}
	}
	builder.WriteString("- 先把这轮该做的做完再发言：发言之后手上的工作就停住，不要拆成先汇报进度再继续。\n")
	builder.WriteString("- 其他人可能正在同时回复同样的消息；新消息可能在你工作时送达，否则你会在下一回合看到它们。\n")
	builder.WriteString("- 篇幅跟着场景走，不写满也不敷衍：日常讨论几句话（约 20–50 字），沟通方案几段话（约 100–200 字）；" +
		"完整方案、代码、清单写成文档附件，正文只留结论和要点。每回合只发一条消息。\n")
	builder.WriteString("- 没有要说的，只输出 " + v1.NoReplyToken + "，不要输出别的内容，也不要宣布你保持沉默。\n")
	builder.WriteString("- 只能提及上面列出的成员：在回复里写 @名字 就是请对方接着回应，只在需要它参与时才这样做。\n")
	if topicKind == "project_task" {
		builder.WriteString("- 不要调用运行器内置的本地阻塞提问工具，也不要向用户发送确认表单或交互式审批卡片；需要决策或遇阻时通过 `podgents project task report --status blocked` 回报给项目 Lead。\n")
	} else {
		builder.WriteString("- 不要调用运行器内置的本地阻塞提问工具；需要向用户收集选择、参数或确认时，使用 `podgents topic message post` 的 `--form-file` / `--blocks-file`（`form` / `confirm` / `actions` / 交互式 `checklist`），用户提交后答案会自动回传唤醒你。\n")
	}
	builder.WriteString("- 使用话题正在使用的语言。\n")
	return builder.String()
}
