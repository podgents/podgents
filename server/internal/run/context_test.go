package run

import (
	"fmt"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/routing"
)

// TestPrefixExplainsDeniedPointRecovery verifies the prompt separates one-time elevation from
// the points that must be granted on the Agent page, so an Agent can suggest the next step.
func TestPrefixExplainsDeniedPointRecovery(t *testing.T) {
	prefix := buildPrefix(&agent.Execution{Name: "Pi", RolePrompt: "rule"}, 8000)
	for _, want := range []string{"可提权的点", "operation_id", "不可提权的点", "我的授权"} {
		if !strings.Contains(prefix, want) {
			t.Fatalf("prefix does not explain recovery with %q: %s", want, prefix)
		}
	}
}

// TestPrefixStatesAbsolutePathsForAntigravity verifies the absolute-path rule is stated for the
// runtime that rejects relative file paths, and stays out of the other runtimes' prompts.
func TestPrefixStatesAbsolutePathsForAntigravity(t *testing.T) {
	agy := buildPrefix(&agent.Execution{Name: "A", RolePrompt: "rule", Tool: "antigravity"}, 8000)
	if !strings.Contains(agy, "绝对路径") || !strings.Contains(agy, "pwd") {
		t.Fatalf("antigravity prefix must require absolute paths: %s", agy)
	}
	for _, tool := range []string{"pi", "claude-code", "codex"} {
		prefix := buildPrefix(&agent.Execution{Name: "A", RolePrompt: "rule", Tool: tool}, 8000)
		if strings.Contains(prefix, "绝对路径") {
			t.Fatalf("%s prefix must not carry the antigravity path rule: %s", tool, prefix)
		}
	}
}

// TestPrefixIncludesLongCommandAndBrowserGuidance verifies long-running command norms apply across
// tools while agent-browser guidance only appears when that skill is actually available.
func TestPrefixIncludesLongCommandAndBrowserGuidance(t *testing.T) {
	agy := buildPrefix(&agent.Execution{Name: "A", RolePrompt: "rule", Tool: "antigravity"}, 8000)
	for _, want := range []string{"长耗时命令规范", "command_status", "send_command_input", "targets[0]"} {
		if !strings.Contains(agy, want) {
			t.Fatalf("antigravity prefix missing %q:\n%s", want, agy)
		}
	}
	if strings.Contains(agy, "agent-browser") {
		t.Fatalf("standalone antigravity prefix must not assume agent-browser:\n%s", agy)
	}

	standalonePi := buildPrefix(&agent.Execution{Name: "Pi", RolePrompt: "rule", Tool: "pi"}, 8000)
	if !strings.Contains(standalonePi, "长耗时命令规范") || strings.Contains(standalonePi, "agent-browser") {
		t.Fatalf("standalone pi must keep long-task norm without agent-browser:\n%s", standalonePi)
	}

	bundledPi := buildPrefix(&agent.Execution{
		Name:         "Pi",
		RolePrompt:   "rule",
		Tool:         "pi",
		ModelService: &v1.RunModelService{BaseURL: "https://example.test"},
		Skills:       []agent.ResolvedSkill{{Name: "agent-browser", Version: 1}},
	}, 8000)
	if !strings.Contains(bundledPi, "agent-browser") {
		t.Fatalf("bundled pi with agent-browser enabled must recommend agent-browser:\n%s", bundledPi)
	}

	bundledPiDisabled := buildPrefix(&agent.Execution{
		Name:         "Pi",
		RolePrompt:   "rule",
		Tool:         "pi",
		ModelService: &v1.RunModelService{BaseURL: "https://example.test"},
	}, 8000)
	if strings.Contains(bundledPiDisabled, "优先使用平台自带的") || !strings.Contains(bundledPiDisabled, "targets[0]") {
		t.Fatalf("bundled pi without agent-browser bound must not recommend agent-browser:\n%s", bundledPiDisabled)
	}

	boundOnMachine := buildPrefix(&agent.Execution{
		Name:       "Codex",
		RolePrompt: "rule",
		Tool:       "codex",
		Skills:     []agent.ResolvedSkill{{Name: "agent-browser", Version: 1}},
	}, 8000)
	if !strings.Contains(boundOnMachine, "agent-browser") {
		t.Fatalf("machine agent with workspace agent-browser skill bound must recommend agent-browser:\n%s", boundOnMachine)
	}

	runtimeSkill := buildPrefix(&agent.Execution{
		Name:          "Pi",
		RolePrompt:    "rule",
		Tool:          "pi",
		RuntimeSkills: []agent.RuntimeSkillToggle{{Name: "agent-browser", Enabled: true}},
	}, 8000)
	if !strings.Contains(runtimeSkill, "agent-browser") {
		t.Fatalf("machine with enabled agent-browser runtime skill must recommend it:\n%s", runtimeSkill)
	}
}

// Tests that mode labels are human-readable rather than raw enum values.
func TestModePromptIsReadable(t *testing.T) {
	cases := map[string]struct {
		want  []string
		avoid string
	}{
		"free": {
			want:  []string{"自由发言", "有话想说的时候就说"},
			avoid: "free",
		},
		"directed": {
			want:  []string{"指定发言", "只有被 @ 的智能体才发言"},
			avoid: "directed",
		},
	}
	for mode, expect := range cases {
		got := modePrompt(mode)
		for _, want := range expect.want {
			if !strings.Contains(got, want) {
				t.Fatalf("modePrompt(%q) = %q, want it to contain %q", mode, got, want)
			}
		}
		if strings.Contains(got, expect.avoid) {
			t.Fatalf("modePrompt(%q) = %q, must not leak the raw enum", mode, got)
		}
	}
	// Unknown modes pass through unchanged to expose lease/config mismatches.
	if got := modePrompt("future-mode"); got != "future-mode" {
		t.Fatalf("unknown mode = %q, want it passed through", got)
	}
}

func TestTriggerPromptIsReadable(t *testing.T) {
	cases := map[string]string{
		"mention":       "有人 @ 了你",
		"free":          "可自行判断是否回应",
		"group_first":   "工作群的首条消息",
		"group_handoff": "交接给你",
		"automation":    "自动化流程",
		"schedule":      "定时唤醒",
		"start":         "子话题创建者启动",
		"direct":        "明确指派给你",
	}
	for trigger, want := range cases {
		if got := triggerPrompt(trigger); !strings.Contains(got, want) {
			t.Fatalf("triggerPrompt(%q) = %q, want it to contain %q", trigger, got, want)
		}
	}
	if got := triggerPrompt("custom_unknown"); got != "custom_unknown" {
		t.Fatalf("unknown trigger = %q, want it passed through", got)
	}
}

func TestRoutingPromptListsRulesAndCommand(t *testing.T) {
	topic := topicPromptRow{
		GroupName: "研发群",
		GroupRoutingRules: []routing.Rule{
			{ID: "review", When: routing.When{Kind: routing.WhenOutcome, Value: "需复核"},
				Then: routing.Then{Action: routing.ActionHandoff, AgentIDs: []string{"agent-2"}}},
			{ID: "rest", When: routing.When{Kind: routing.WhenAlways},
				Then: routing.Then{Action: routing.ActionChoose, AgentIDs: []string{}}},
		},
	}
	participants := []promptParticipant{
		{Kind: "agent", ID: "agent-1", Name: "产品"},
		{Kind: "agent", ID: "agent-2", Name: "复核"},
	}
	got := routingPrompt("topic-1", topic, participants)
	for _, want := range []string{
		"### 工作群交接",
		"结论「需复核」 → 交给 复核",
		"其余 → 由当前 Agent 在名册内选择",
		"podgents topic handoff topic-1",
		"--to <agent-id>",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("routing prompt missing %q:\n%s", want, got)
		}
	}
	if blank := routingPrompt("topic-1", topicPromptRow{}, participants); blank != "" {
		t.Fatalf("topic without rules must not render routing: %q", blank)
	}
	standalone := topic
	standalone.GroupName = ""
	if blank := routingPrompt("topic-1", standalone, participants); blank != "" {
		t.Fatalf("standalone topic must not render group routing: %q", blank)
	}
}

func TestParticipantRosterNamesEveryone(t *testing.T) {
	participants := []promptParticipant{
		{Kind: "user", ID: "user-1", Name: "陈晨", Role: "owner"},
		{Kind: "agent", ID: "agent-1", Name: "后端开发工程师", Role: "member", Description: "负责服务端"},
		{Kind: "agent", ID: "agent-2", Name: "", Role: "member"},
	}
	got := participantRoster(participants, "后端开发工程师", "agent-1")
	for _, want := range []string{
		"你是 后端开发工程师，是这个话题中的一员",
		"- 陈晨（人，负责人）",
		"- 后端开发工程师（智能体，你 · 职责：负责服务端）",
		// Missing names fall back to a short ID.
		"- agent-2（智能体）",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("roster missing %q:\n%s", want, got)
		}
	}
	// Do not emit an empty label when the speaker has no name.
	if empty := participantRoster(nil, "某人", "agent-1"); !strings.Contains(empty, "你是 某人") {
		t.Fatalf("roster without participants = %q", empty)
	}
}

func TestBotIdentityInPrefixAndRoster(t *testing.T) {
	prefix := buildPrefixFor(&agent.Execution{Name: "OpsBot", RolePrompt: "Watch prod"}, 8000, true)
	for _, want := range []string{
		"你是 PodGents 空间内的 Bot「OpsBot」",
		"Bot 配置「我的授权」",
		"## 长期记忆",
		"失忆测试",
		"MEMORY.md",
		"--supersedes",
	} {
		if !strings.Contains(prefix, want) {
			t.Fatalf("bot prefix missing %q:\n%s", want, prefix)
		}
	}
	agentPrefix := buildPrefixFor(&agent.Execution{Name: "Worker", RolePrompt: "Code"}, 8000, false)
	if strings.Contains(agentPrefix, "## 长期记忆") {
		t.Fatalf("non-bot prefix should not include bot memory guidance:\n%s", agentPrefix)
	}
	roster := participantRoster([]promptParticipant{
		{Kind: "user", ID: "user-1", Name: "Alice", Role: "owner"},
		{Kind: "agent", ID: "agent-1", Name: "OpsBot", Role: "member", IsBot: true, Description: "常驻运维"},
		{Kind: "agent", ID: "agent-2", Name: "Reviewer", Role: "member", IsBot: false},
	}, "OpsBot", "agent-1")
	for _, want := range []string{
		"- OpsBot（Bot，你 · 职责：常驻运维）",
		"- Reviewer（智能体）",
	} {
		if !strings.Contains(roster, want) {
			t.Fatalf("bot roster missing %q:\n%s", want, roster)
		}
	}
}

func TestDirectModelIdentityInPrefixAndRoster(t *testing.T) {
	prefix := buildPrefixFor(&agent.Execution{
		Kind: agent.KindDirectModel,
		Name: "Claude Opus 4.6",
		Tool: "claude-code",
	}, 8000, false)
	if !strings.Contains(prefix, "直接与用户对话（当前模型：Claude Opus 4.6）") {
		t.Fatalf("direct-model prefix missing direct chat header:\n%s", prefix)
	}
	if strings.Contains(prefix, "## 角色") {
		t.Fatalf("direct-model prefix without role prompt should omit role header:\n%s", prefix)
	}
	roster := participantRoster([]promptParticipant{
		{Kind: "user", ID: "user-1", Name: "Alice", Role: "owner"},
		{Kind: "agent", ID: "agent-1", Name: "Claude Opus 4.6", Role: "member", IsDirectModel: true},
	}, "Claude Opus 4.6", "agent-1")
	if !strings.Contains(roster, "- Claude Opus 4.6（模型，你）") {
		t.Fatalf("direct-model roster label mismatch:\n%s", roster)
	}
	guideline := respondingGuidelines("free", "direct", 1)
	if !strings.Contains(guideline, "对方正在直接与你对话") {
		t.Fatalf("direct trigger guideline mismatch:\n%s", guideline)
	}
}

// Role descriptions stay on one line to keep the roster readable.
func TestParticipantRoleLineStaysOneLine(t *testing.T) {
	participants := []promptParticipant{
		{Kind: "agent", ID: "agent-1", Name: "甲", Role: "member", Description: "负责实现\n与发布"},
		{Kind: "agent", ID: "agent-2", Name: "乙", Role: "member", Description: strings.Repeat("很长的职责", 60)},
	}
	got := participantRoster(participants, "甲", "agent-1")
	if !strings.Contains(got, "- 甲（智能体，你 · 职责：负责实现 与发布）") {
		t.Fatalf("multi-line role must be folded into one line:\n%s", got)
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if len([]rune(line)) > roleLineMaxRunes+16 {
			t.Fatalf("role line not truncated to %d runes: %q", roleLineMaxRunes, line)
		}
	}
	if !strings.Contains(got, "…") {
		t.Fatalf("long role must be truncated with an ellipsis:\n%s", got)
	}
}

func TestRespondingGuidelinesFollowTheMode(t *testing.T) {
	free := respondingGuidelines("free", "free", 2)
	for _, want := range []string{
		"自己判断要不要发言",
		"保持沉默",
		"每回合只发一条消息",
		"只输出 " + v1.NoReplyToken,
		"@名字 就是请对方接着回应",
		"不要调用运行器内置的本地阻塞提问工具",
		"--form-file",
		"使用话题正在使用的语言",
	} {
		if !strings.Contains(free, want) {
			t.Fatalf("free guidelines missing %q:\n%s", want, free)
		}
	}
	if strings.Contains(free, "上面有人 @ 了你") {
		t.Fatalf("free guidelines must not tell the agent it was mentioned:\n%s", free)
	}
	// Multi-agent free mode allows direct execution only when role ownership and intent are unambiguous.
	for _, want := range []string{
		"没有 @ 你的请求：职责明确归你、不会与其他成员冲突且指令清晰时，直接认领并执行",
		"不要擅自执行有副作用的操作（改代码或文件、发布、写入或删除数据）",
		"新消息可能在你工作时送达",
	} {
		if !strings.Contains(free, want) {
			t.Fatalf("free guidelines missing %q:\n%s", want, free)
		}
	}
	if strings.Contains(free, "除非有人 @ 你，否则不要执行有副作用的操作") {
		t.Fatalf("free guidelines must not unconditionally forbid unmentioned execution:\n%s", free)
	}

	soloFree := respondingGuidelines("free", "free", 1)
	if !strings.Contains(soloFree, "没有 @ 你的请求：指令明确且需要动手时直接执行") {
		t.Fatalf("solo free guidelines must allow direct execution for clear instructions:\n%s", soloFree)
	}
	if strings.Contains(soloFree, "不会与其他成员冲突") || strings.Contains(soloFree, "不要擅自执行有副作用的操作") {
		t.Fatalf("solo free guidelines must not reference peer conflicts:\n%s", soloFree)
	}

	directed := respondingGuidelines("directed", "mention", 2)
	if !strings.Contains(directed, "上面有人 @ 了你") {
		t.Fatalf("directed guidelines must answer the mention:\n%s", directed)
	}
	if strings.Contains(directed, "自己判断要不要发言") {
		t.Fatalf("directed guidelines must not ask the agent to decide by itself:\n%s", directed)
	}
	// Directed mode can be triggered by the first group message or a handoff, so the prompt must not claim a mention.
	if got := respondingGuidelines("directed", "group_first", 2); !strings.Contains(got, "首条消息默认交给你") ||
		strings.Contains(got, "上面有人 @ 了你") {
		t.Fatalf("group first guidelines = %q", got)
	}
	// Silence rules and mention conventions apply in both modes.
	for _, want := range []string{"只输出 " + v1.NoReplyToken, "@名字 就是请对方接着回应"} {
		if !strings.Contains(directed, want) {
			t.Fatalf("directed guidelines missing %q:\n%s", want, directed)
		}
	}
}

// TestRespondingGuidelinesSuggestLength keeps the size advice soft: it names a typical range per
// kind of turn instead of a hard cap, and points long content at a document.
func TestRespondingGuidelinesSuggestLength(t *testing.T) {
	for _, mode := range []string{"free", "directed"} {
		got := respondingGuidelines(mode, "free", 2)
		for _, want := range []string{
			"先把这轮该做的做完再发言",
			"约 20–50 字",
			"约 100–200 字",
			"文档附件",
			"每回合只发一条消息",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("%s guidelines missing %q:\n%s", mode, want, got)
			}
		}
	}
}

func TestAuthorLabelFallsBackToShortID(t *testing.T) {
	names := map[string]string{"user:user-1234567890": "陈晨", "agent:agent-1234567890": "评审"}
	cases := []struct {
		message promptSource
		want    string
	}{
		{promptSource{AuthorKind: "user", AuthorID: "user-1234567890"}, "陈晨"},
		{promptSource{AuthorKind: "agent", AuthorID: "agent-1234567890"}, "评审"},
		{promptSource{AuthorKind: "system", AuthorID: "sys"}, "系统"},
		{promptSource{AuthorKind: "user", AuthorID: "user-unknown-9999"}, "用户 user-unk"},
		{promptSource{AuthorKind: "agent", AuthorID: "agent-unknown-9999"}, "智能体 agent-un"},
	}
	for _, item := range cases {
		if got := authorLabel(item.message, names); got != item.want {
			t.Fatalf("authorLabel(%s/%s) = %q, want %q",
				item.message.AuthorKind, item.message.AuthorID, got, item.want)
		}
	}
}

// Message lines in dynamic context use names instead of UUID prefixes so agents know who spoke.
func TestMessageLineUsesParticipantName(t *testing.T) {
	message := promptSource{
		Sequence: 3, AuthorKind: "agent", AuthorID: "agent-1234567890",
		Body: "迁移顺序没问题。", CreatedAt: time.Date(2026, 11, 10, 7, 17, 44, 0, time.UTC),
	}
	line := messageLine(message, participantNames([]promptParticipant{
		{Kind: "agent", ID: "agent-1234567890", Name: "评审"},
	}))
	if want := "#3 2026-11-10T07:17:44Z 评审：迁移顺序没问题。"; line != want {
		t.Fatalf("messageLine = %q, want %q", line, want)
	}
}

// The intro states where the run is and what to do next before any history, so the runtime does
// not have to find its topic in a listing or infer the reply mechanics from the environment.
func TestPromptIntroOrientsTheRun(t *testing.T) {
	topic := topicPromptRow{Title: "重构话题页", Visibility: "public", Mode: "free", Status: "in_progress"}
	got := promptIntro("topic-1", topic, Run{Trigger: "mention", InputWatermark: 7}, false, 0, true)
	for _, want := range []string{
		"## 话题",
		"标题：重构话题页",
		"ID：topic-1",
		"状态：进行中（in_progress）",
		"这轮轮到你：有人 @ 了你；消息已带到 #7。",
		"接下来：读下面的消息，判断该不该你接、要做什么",
		"podgents topic message post topic-1 --body-file ./reply.md",
		"发过之后最终输出只是兜底",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("intro missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "--title") {
		t.Fatalf("a later run must not ask for naming:\n%s", got)
	}
}

// The first runner names the topic: the intro carries the exact command and naming rules, and
// allows skipping when permission is missing so naming cannot block the work.
func TestPromptIntroNamesTheTopicOnFirstRun(t *testing.T) {
	topic := topicPromptRow{Title: "优化agent 执行任务时，daemon 拉起 runti…", Visibility: "public", Mode: "free"}
	got := promptIntro("topic-1", topic, Run{Trigger: "free", InputWatermark: 1}, true, 0, true)
	for _, want := range []string{
		"这是话题的第一次运行",
		"podgents topic update topic-1 --title",
		"不加引号",
		"不超过 20 字",
		"已经说得清楚就不改",
		"没有 collab.topic.manage 权限就跳过",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("first-run intro missing %q:\n%s", want, got)
		}
	}
}

// A resumed run with appended input points at those inputs first; a directed run is told to do
// the work instead of judging whether to respond.
func TestPromptIntroCoversInputsAndDirectedRuns(t *testing.T) {
	topic := topicPromptRow{Title: "修复", Visibility: "private", Mode: "free"}
	if got := promptIntro("topic-2", topic, Run{Trigger: "free", InputWatermark: 3}, false, 2, true); !strings.Contains(got, "这轮有 2 条新输入") {
		t.Fatalf("intro must point at pending inputs:\n%s", got)
	}
	topic.Mode = "directed"
	got := promptIntro("topic-2", topic, Run{Trigger: "direct", InputWatermark: 3}, false, 0, true)
	if !strings.Contains(got, "接下来：处理这件事") || strings.Contains(got, "判断该不该你接") {
		t.Fatalf("directed intro = %q", got)
	}
}

// The status line names every state in plain language and keeps the value the CLI expects.
func TestStatusPromptNamesEveryState(t *testing.T) {
	cases := map[string]string{
		"todo":              "待办（todo）",
		"in_progress":       "进行中（in_progress）",
		"awaiting_feedback": "等对方回答或确认（awaiting_feedback）",
		"done":              "已完成（done）",
		"cancelled":         "已取消（cancelled）",
	}
	for status, want := range cases {
		if got := statusPrompt(status); got != want {
			t.Fatalf("statusPrompt(%q) = %q, want %q", status, got, want)
		}
	}
	// Unknown values pass through instead of being silently relabelled.
	if got := statusPrompt("archived"); got != "archived" {
		t.Fatalf("unknown status = %q, want it passed through", got)
	}
}

// The status rule hangs on a state change, not on every turn: it names the three moves, asks for
// no rewrite of the current value, keeps a human cancellation, and allows skipping without the grant.
func TestTopicStatusBlockHangsOnTheStateChange(t *testing.T) {
	got := topicStatusBlock("topic-1")
	for _, want := range []string{
		"podgents topic update topic-1 --status",
		"要动手改成 in_progress",
		"等对方回答或确认改成 awaiting_feedback",
		"做完改成 done",
		"已经是这个值就别重复写",
		"这轮不改变任务状态就不动",
		"改之前现读一次现状",
		"podgents topic get topic-1",
		"已经是 done 或 cancelled 就不往回改",
		"没有 collab.topic.manage 权限就跳过",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("status block missing %q:\n%s", want, got)
		}
	}
}

// The reply instruction follows the grant: with collab.topic.message the agent posts the message
// itself, otherwise the final output is the message and no command is needed.
func TestReplyInstructionFollowsTheGrant(t *testing.T) {
	withPost := replyInstruction("topic-1", true)
	for _, want := range []string{
		"podgents topic message post topic-1",
		"--body-file",
		"发过之后最终输出只是兜底",
	} {
		if !strings.Contains(withPost, want) {
			t.Fatalf("post instruction missing %q:\n%s", want, withPost)
		}
	}
	withoutPost := replyInstruction("topic-1", false)
	if strings.Contains(withoutPost, "message post") {
		t.Fatalf("without the grant the agent must not be sent to the command:\n%s", withoutPost)
	}
	if !strings.Contains(withoutPost, "最终输出就是话题消息") {
		t.Fatalf("without the grant the final output is the message:\n%s", withoutPost)
	}
}

// Registered repositories are listed as clone targets; an empty catalog adds no section.
func TestRepositoryRosterListsCloneTargets(t *testing.T) {
	got := repositoryRoster(promptRepositoryList{Total: 1, Items: []promptRepository{
		{Name: "podgents", URL: "https://github.com/podgents/podgents", DefaultBranch: "main"},
	}})
	for _, want := range []string{
		"## 仓库",
		"- podgents — https://github.com/podgents/podgents（默认分支 main）",
		"git clone",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("repository roster missing %q:\n%s", want, got)
		}
	}
	if empty := repositoryRoster(promptRepositoryList{}); empty != "" {
		t.Fatalf("empty catalog must not add a section: %q", empty)
	}
}

// The catalog is an index: cap it and say how many entries were left out.
func TestRepositoryRosterDisclosesTruncation(t *testing.T) {
	items := make([]promptRepository, 0, maxPromptRepositories)
	for index := 0; index < maxPromptRepositories; index++ {
		items = append(items, promptRepository{Name: fmt.Sprintf("repo-%02d", index), URL: "https://example.com/repo"})
	}
	got := repositoryRoster(promptRepositoryList{Items: items, Total: maxPromptRepositories + 3})
	if !strings.Contains(got, "共 11 个，这里只列前 8 个") {
		t.Fatalf("truncated catalog must say so:\n%s", got)
	}
	full := repositoryRoster(promptRepositoryList{Items: items, Total: maxPromptRepositories})
	if strings.Contains(full, "这里只列前") {
		t.Fatalf("a complete catalog must not add a truncation note:\n%s", full)
	}
}

// Without the catalog grant the prompt still explains the gap and gives the agent an action.
func TestRepositoryGrantHintPointsToTheUser(t *testing.T) {
	got := repositoryGrantHint()
	for _, want := range []string{
		"## 仓库",
		"workspace.repo.read",
		"要 clone 仓库时看不到空间登记的地址",
		"向使用人要",
		"Agent 页授予",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("repository grant hint missing %q:\n%s", want, got)
		}
	}
}

// Local mirror paths are reported by one daemon and cannot be cloned elsewhere, so they are not
// prompt material; remote URLs in every supported form are.
func TestRemoteRepositoryURL(t *testing.T) {
	for _, local := range []string{
		"/Users/me/.local/share/podgents/repos/cache.git",
		"./repo", "../repo", "~/repo", "file:///tmp/repo.git",
		`\\server\share\repo.git`, `C:\repo`, "C:/repo", "",
	} {
		if remoteRepositoryURL(local) {
			t.Fatalf("local catalog entry %q must not reach the prompt", local)
		}
	}
	for _, remote := range []string{
		"https://github.com/podgents/podgents",
		"http://git.example.com/team/repo.git",
		"ssh://git@example.com/team/repo.git",
		"git@github.com:podgents/podgents.git",
	} {
		if !remoteRepositoryURL(remote) {
			t.Fatalf("remote catalog entry %q must reach the prompt", remote)
		}
	}
}

// The prompt reads the same grant snapshot the prefix describes: no point, no catalog section.
func TestHasPermissionPoint(t *testing.T) {
	points := []string{" app.release.deploy ", string(v1.PermRepoRead)}
	if !hasPermissionPoint(points, v1.PermRepoRead) {
		t.Fatal("granted point must be found even with surrounding spaces")
	}
	if hasPermissionPoint(points, v1.PermWorkspaceSettings) {
		t.Fatal("missing point must not be reported as granted")
	}
}

// TestHashTopicStateSensitivity verifies topic status changes do not invalidate the metadata hash
// (status is always shown in the compact resume header), while member or background changes do.
func TestHashTopicStateSensitivity(t *testing.T) {
	baseTopic := topicPromptRow{
		Title: "优化提示词", Visibility: "public", Mode: "free", Status: "todo",
		Background: "评估 token 消耗",
	}
	members := []promptParticipant{
		{Kind: "user", ID: "u1", Name: "Alice", Role: "owner"},
		{Kind: "agent", ID: "a1", Name: "Dev", Role: "member"},
	}
	h1 := hashTopicState(baseTopic, members, "## 仓库\n- podgents")

	statusChanged := baseTopic
	statusChanged.Status = "in_progress"
	if h2 := hashTopicState(statusChanged, members, "## 仓库\n- podgents"); h2 != h1 {
		t.Fatal("status-only change must not alter topicStateHash")
	}

	titleChanged := baseTopic
	titleChanged.Title = "提示词优化方案"
	if hashTopicState(titleChanged, members, "## 仓库\n- podgents") == h1 {
		t.Fatal("title change must alter topicStateHash")
	}

	moreMembers := append(append([]promptParticipant{}, members...), promptParticipant{Kind: "agent", ID: "a2", Name: "Reviewer"})
	if hashTopicState(baseTopic, moreMembers, "## 仓库\n- podgents") == h1 {
		t.Fatal("participant change must alter topicStateHash")
	}
}

// TestBuildTopicResumePromptDeltaAndMetadataDiff verifies standard topic resume prompts stay
// compact on steady turns and emit targeted sections only when permissions or topic metadata change.
func TestBuildTopicResumePromptDeltaAndMetadataDiff(t *testing.T) {
	exec := &agent.Execution{
		AgentID: "a1", Name: "Dev", RolePrompt: "role", Tool: "claude-code",
		PermissionPoints: []string{"collab.topic.message", "workspace.repo.read"},
	}
	topic := topicPromptRow{
		Title: "优化提示词", Visibility: "public", Mode: "free", Status: "in_progress",
		Background: "背景说明",
	}
	members := []promptParticipant{
		{Kind: "user", ID: "u1", Name: "Alice", Role: "owner"},
		{Kind: "agent", ID: "a1", Name: "Dev", Role: "member"},
	}
	names := participantNames(members)
	reposBlock := "\n## 仓库\n- podgents — https://github.com/podgents/podgents\n"
	delta := []promptSource{{
		MessageID: "m2", Sequence: 2, AuthorKind: "user", AuthorID: "u1",
		Body: "可以，开始优化", CreatedAt: time.Date(2026, 12, 8, 8, 37, 0, 0, time.UTC),
	}}

	// Steady resumed turn: unchanged prefix and topic state should omit roster, background, and repos.
	steadyPlan := &sessionPlan{
		TopicKind:           "standard",
		CanResume:           true,
		ResumeAfterSequence: 1,
		PrevPrefixHash:      "sha256:same",
		PrevTopicStateHash:  "sha256:topic-same",
	}
	steady := buildTopicResumePrompt("topic-1", topic, exec, Run{TopicID: "topic-1", Trigger: "free", InputWatermark: 2},
		"sha256:same", "sha256:topic-same", steadyPlan, nil, members, reposBlock,
		delta, names, nil, nil, nil, nil, 0, 0, 0, true)
	for _, want := range []string{
		"[续接会话 · 本轮增量输入]",
		"话题：topic-1",
		"状态：进行中（in_progress）",
		"#2 2026-12-08T08:37:00Z Alice：可以，开始优化",
		v1.NoReplyToken,
		"podgents topic message post topic-1",
	} {
		if !strings.Contains(steady, want) {
			t.Fatalf("steady resume prompt missing %q:\n%s", want, steady)
		}
	}
	for _, avoid := range []string{"### 话题上下文已更新", "### 本轮授权快照更新", "背景说明", "github.com/podgents"} {
		if strings.Contains(steady, avoid) {
			t.Fatalf("steady resume prompt should not repeat %q:\n%s", avoid, steady)
		}
	}

	// Drift turn: changed permissions and topic metadata are disclosed inline.
	drift := buildTopicResumePrompt("topic-1", topic, exec, Run{TopicID: "topic-1", Trigger: "mention", InputWatermark: 2},
		"sha256:new-prefix", "sha256:new-topic", steadyPlan, nil, members, reposBlock,
		delta, names, nil, nil, nil, nil, 2, 2, 3, false)
	for _, want := range []string{
		"### 本轮授权快照更新",
		"collab.topic.message、workspace.repo.read",
		"### 话题上下文已更新",
		"背景说明",
		"github.com/podgents",
		"增量消息按预算裁剪：省略 2 条较早消息（序号 2–3）",
		"直接输出最终回复",
	} {
		if !strings.Contains(drift, want) {
			t.Fatalf("drift resume prompt missing %q:\n%s", want, drift)
		}
	}

	// Cleared background and group prompt are explicitly disclosed on metadata drift.
	clearedTopic := topicPromptRow{
		Title: "优化提示词", Visibility: "public", Mode: "free", Status: "in_progress",
		GroupName: "研发群",
	}
	cleared := buildTopicResumePrompt("topic-1", clearedTopic, exec, Run{TopicID: "topic-1", Trigger: "free", InputWatermark: 2},
		"sha256:same", "sha256:cleared", steadyPlan, nil, members, "",
		delta, names, nil, nil, nil, nil, 0, 0, 0, true)
	for _, want := range []string{"背景：（无）", "工作群约定（研发群）：（无）"} {
		if !strings.Contains(cleared, want) {
			t.Fatalf("cleared metadata resume prompt missing %q:\n%s", want, cleared)
		}
	}
}

// TestSelectDeltaMessagesExcludesSyncedHistoryFromOmissionStats verifies delta budget trimming
// only counts unsynced messages above afterSeq and never misreports already-synced sequences.
func TestSelectDeltaMessagesExcludesSyncedHistoryFromOmissionStats(t *testing.T) {
	// History is newest-first as returned by loadPromptMessages.
	body := strings.Repeat("甲", 900) // ~300 estimated tokens per message
	history := []promptSource{
		{MessageID: "m5", Sequence: 5, Body: body},
		{MessageID: "m4", Sequence: 4, Body: body},
		{MessageID: "m3", Sequence: 3, Body: body},
		{MessageID: "m2", Sequence: 2, Body: body},
		{MessageID: "m1", Sequence: 1, Body: body},
	}
	selected, omitted, oldest, newest := selectDeltaMessages(history, 2, nil, 450)
	if len(selected) != 1 || selected[0].Sequence != 5 {
		t.Fatalf("selected = %+v, want only sequence 5", selected)
	}
	if omitted != 2 || oldest != 3 || newest != 4 {
		t.Fatalf("omitted=%d range=%d..%d, want omitted=2 range=3..4 (excluding synced #1..#2)",
			omitted, oldest, newest)
	}
}

// TestBotPromptMemoryBudgetDisplay verifies the default 32 KB byte budget is rendered accurately
// in both full bootstrap sections and resumed delta memory updates.
func TestBotPromptMemoryBudgetDisplay(t *testing.T) {
	if defaultBotMemoryMaxBytes != 32768 {
		t.Fatalf("defaultBotMemoryMaxBytes = %d, want 32768", defaultBotMemoryMaxBytes)
	}
	content := strings.Repeat("中", 4000) // 12000 UTF-8 bytes (> 8 KB, within 32 KB)
	ctx := &botPromptContext{
		Enabled:       true,
		MemoryContent: content,
		MemoryBytes:   len(content),
		MemoryMax:     defaultBotMemoryMaxBytes,
	}
	section := renderBotPromptSection("agent-1", "topic-home", "bot_home", ctx)
	wantMeta := "已用 12000 / 32768 字节，剩余 20768 字节"
	if !strings.Contains(section, wantMeta) {
		t.Fatalf("renderBotPromptSection missing %q:\n%s", wantMeta, section)
	}
	if !strings.Contains(section, "agent-browser --session bot-agent1") {
		t.Fatalf("bot_home section should keep bot browser session:\n%s", section)
	}

	leadSection := renderBotPromptSection("a9eba0c2-08f3-443a-aed5-eaf671efe03b", "394662f9-ca22-4691-a1b1-084c61d5634e", "project_lead", ctx)
	if !strings.Contains(leadSection, "agent-browser --session topic-394662f9-a9eba0c2") ||
		!strings.Contains(leadSection, "--session topic-394662f9-a9eba0c2") {
		t.Fatalf("project_lead section must use topic-scoped browser session:\n%s", leadSection)
	}
	taskSection := renderBotPromptSection("a9eba0c2-08f3-443a-aed5-eaf671efe03b", "11223344-ca22-4691-a1b1-084c61d5634e", "project_task", ctx)
	if !strings.Contains(taskSection, "agent-browser --session topic-11223344-a9eba0c2") {
		t.Fatalf("project_task section must use topic-scoped browser session:\n%s", taskSection)
	}

	var delta strings.Builder
	writeBotContextDelta(&delta, &agent.Execution{AgentID: "agent-1"}, &sessionPlan{PrevMemoryHash: "sha256:old"}, ctx)
	if !strings.Contains(delta.String(), wantMeta) {
		t.Fatalf("writeBotContextDelta missing %q:\n%s", wantMeta, delta.String())
	}
}

// TestFormatPendingInputIncludesBlockSummary verifies pending input formatting preserves rich
// block summaries even when the message body is empty.
func TestFormatPendingInputIncludesBlockSummary(t *testing.T) {
	blocksJSON := []byte(`[{"id":"b1","type":"form","title":"Deploy Config","fields":[{"name":"env","label":"Env","type":"text"}]}]`)

	blocksOnly := formatPendingInput("11111111-2222-3333-4444-555555555555", "markdown", "", blocksJSON)
	if !strings.Contains(blocksOnly, "Deploy Config") {
		t.Fatalf("blocks-only pending input missing block summary: %s", blocksOnly)
	}

	withBody := formatPendingInput("11111111-2222-3333-4444-555555555555", "markdown", "Please configure:", blocksJSON)
	if !strings.Contains(withBody, "Please configure:") || !strings.Contains(withBody, "Deploy Config") {
		t.Fatalf("body+blocks pending input missing body or summary: %s", withBody)
	}

	plain := formatPendingInput("11111111-2222-3333-4444-555555555555", "markdown", "hello", nil)
	if !strings.HasSuffix(plain, "\nhello") {
		t.Fatalf("plain pending input unexpected format: %q", plain)
	}

	replied := formatPendingInputWithReply("11111111-2222-3333-4444-555555555555", "markdown", "Agreed", nil, 4)
	if !strings.Contains(replied, "回复 #4") {
		t.Fatalf("replied pending input missing reply tag: %q", replied)
	}

	quotedLine := messageLine(promptSource{
		Sequence:        9,
		AuthorKind:      "user",
		AuthorID:        "u1",
		Body:            "Looks good",
		ReplyToSequence: 3,
		CreatedAt:       time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC),
	}, map[string]string{"user:u1": "Alice"})
	if !strings.Contains(quotedLine, "Alice（回复 #3）：Looks good") {
		t.Fatalf("messageLine with reply = %q", quotedLine)
	}
}

func TestBuildMemoryRecallCue(t *testing.T) {
	// History is newest-first as returned by loadPromptMessages.
	history := []promptSource{
		{MessageID: "m4", Sequence: 4, AuthorKind: "user", Body: "按老规矩发一下"},
		{MessageID: "m3", Sequence: 3, AuthorKind: "agent", Body: "好的，正在确认环境"},
		{MessageID: "m2", Sequence: 2, AuthorKind: "user", Body: "生产发布窗口改到周四晚上，记得走灰度检查"},
		{MessageID: "m1", Sequence: 1, AuthorKind: "user", Body: "还有 Redis 慢查询监控也看一下"},
	}

	// Short pending input in bot_home pulls recent user context and omits bot-name title.
	cue := buildMemoryRecallCue("bot_home", "OpsBot", []string{"按老规矩发一下"}, history, map[string]bool{"m4": true})
	for _, want := range []string{"按老规矩发一下", "生产发布窗口改到周四晚上", "Redis 慢查询监控"} {
		if !strings.Contains(cue, want) {
			t.Fatalf("short bot_home cue missing %q:\n%s", want, cue)
		}
	}
	if strings.Contains(cue, "OpsBot") {
		t.Fatalf("bot_home cue with message text should omit bot-name title:\n%s", cue)
	}
	if strings.Contains(cue, "正在确认环境") {
		t.Fatalf("short cue history backfill should skip agent messages:\n%s", cue)
	}

	// Long input in a standard topic stays focused and includes the topic title.
	longInput := strings.Repeat("需要排查订单服务数据库主从延迟导致的查询超时问题并核对慢查询索引", 3)
	stdCue := buildMemoryRecallCue("standard", "订单慢查询排查", []string{longInput}, history, nil)
	if !strings.Contains(stdCue, "订单慢查询排查") {
		t.Fatalf("standard topic cue should include topic title:\n%s", stdCue)
	}
	if strings.Contains(stdCue, "生产发布窗口") {
		t.Fatalf("long cue should not pull unrelated older user turns:\n%s", stdCue)
	}
}
