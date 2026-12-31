package run

import (
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/topic"
)

func TestRenderProjectLeadContextModes(t *testing.T) {
	proj := promptProjectInfo{
		ID:               "p-1",
		Name:             "Billing Engine",
		Key:              "PAY",
		Status:           topic.ProjectStatusActive,
		DispatchMode:     topic.ProjectDispatchReview,
		Brief:            "Keep migrations backward compatible.",
		MaxParallelTasks: 3,
		Repositories: []topic.ProjectRepository{
			{Name: "billing", URL: "https://github.com/acme/billing", DefaultBranch: "main"},
		},
	}
	members := []promptProjectMember{
		{AgentID: "a-worker", Name: "Coder", Role: topic.ProjectMemberRoleWorker, Enabled: true, Description: "Backend Go specialist"},
		{AgentID: "a-rev", Name: "Reviewer", Role: topic.ProjectMemberRoleReviewer, Enabled: true},
	}
	tasks := []promptProjectTask{
		{ID: "t-1", Seq: 1, Title: "Add ledger table", Status: topic.TaskStatusDone, Priority: topic.TaskPriorityHigh, AssigneeName: "Coder", PRURL: "https://github.com/acme/billing/pull/1"},
		{ID: "t-2", Seq: 2, Title: "Expose API", Status: topic.TaskStatusTodo, Priority: topic.TaskPriorityMedium, AssigneeName: "Coder", DependsOnKeys: []string{"PAY-1"}, BlockedBy: 0},
	}

	reviewText := renderProjectLeadContext(proj, members, tasks)
	for _, want := range []string{
		"Billing Engine", "[PAY]", "Keep migrations backward compatible.",
		"billing — https://github.com/acme/billing", "Coder", "Reviewer",
		"PAY-1", "PAY-2", "依赖已满足", "先确认后派发模式", "podgents project task create p-1",
	} {
		if !strings.Contains(reviewText, want) {
			t.Fatalf("review lead context missing %q:\n%s", want, reviewText)
		}
	}

	proj.DispatchMode = topic.ProjectDispatchAutonomous
	autoText := renderProjectLeadContext(proj, members, tasks)
	if !strings.Contains(autoText, "自主推进模式") {
		t.Fatalf("autonomous lead context missing autonomous instructions:\n%s", autoText)
	}
}

func TestRenderProjectTaskContextWithUpstream(t *testing.T) {
	proj := promptProjectInfo{
		ID:     "p-1",
		Name:   "Billing Engine",
		Key:    "PAY",
		Status: topic.ProjectStatusActive,
		Brief:  "Use strict JSON tags.",
		Repositories: []topic.ProjectRepository{
			{Name: "billing", URL: "https://github.com/acme/billing", DefaultBranch: "main"},
		},
	}
	item := promptProjectTask{
		ID:           "t-2",
		Seq:          2,
		Title:        "Expose API",
		Spec:         "Implement GET /invoices",
		Status:       topic.TaskStatusInProgress,
		Priority:     topic.TaskPriorityHigh,
		ReviewerName: "Reviewer",
	}
	upstream := []promptProjectTask{
		{
			ID:            "t-1",
			Seq:           1,
			Title:         "Add ledger table",
			Status:        topic.TaskStatusDone,
			Branch:        "feat/ledger",
			PRURL:         "https://github.com/acme/billing/pull/1",
			ResultSummary: "Migration 0040 merged",
		},
	}

	text := renderProjectTaskContext(proj, item, upstream)
	for _, want := range []string{
		"PAY-2", "Expose API", "Reviewer", "Use strict JSON tags.",
		"Implement GET /invoices", "PAY-1", "feat/ledger", "Migration 0040 merged",
		"podgents project task report p-1 t-2",
		"不要在任务执行话题中向用户发送确认表单",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("task context missing %q:\n%s", want, text)
		}
	}
}

func TestProjectLeadPromptsAvoidDirectedModeDriftAndTopicClose(t *testing.T) {
	leadTopic := topicPromptRow{
		Kind:           topic.KindProjectLead,
		Title:          "Billing Engine",
		Visibility:     "public",
		Mode:           "directed",
		Status:         "in_progress",
		ProjectContext: "## Board\n- PAY-1 done",
	}
	intro := promptIntro("lead-topic-1", leadTopic, Run{Trigger: "direct", InputWatermark: 1}, true, 0, true)
	if strings.Contains(intro, "podgents topic update lead-topic-1 --status") {
		t.Fatalf("project_lead intro must not instruct closing the command room topic:\n%s", intro)
	}
	if strings.Contains(intro, "指定发言") {
		t.Fatalf("project_lead intro must not describe the room as directed mode:\n%s", intro)
	}

	exec := &agent.Execution{AgentID: "a-lead", Name: "LeadBot", Tool: "claude-code"}
	delta := []promptSource{{
		MessageID: "m2", Sequence: 2, AuthorKind: "system", AuthorID: "system",
		Body: "任务 PAY-1 已完成。", CreatedAt: time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC),
	}}
	resumed := buildTopicResumePrompt(
		"lead-topic-1", leadTopic, exec, Run{TopicID: "lead-topic-1", Trigger: "direct", InputWatermark: 2},
		"sha256:same", "sha256:board-updated",
		&sessionPlan{TopicKind: topic.KindProjectLead, CanResume: true, PrevPrefixHash: "sha256:same", PrevTopicStateHash: "sha256:board-old"},
		nil, nil, "", delta, map[string]string{}, nil, nil, nil, nil, 0, 0, 0, true,
	)
	if strings.Contains(resumed, "指定发言") {
		t.Fatalf("project_lead resumed prompt must not drift to directed-mode wording:\n%s", resumed)
	}
	if !strings.Contains(resumed, "项目 Lead") {
		t.Fatalf("project_lead resumed prompt missing Lead room mode label:\n%s", resumed)
	}
}

func TestHashTopicStateTracksProjectContext(t *testing.T) {
	base := topicPromptRow{
		Title:          "Project Lead",
		Visibility:     "public",
		Mode:           "free",
		ProjectContext: "## Board\n- PAY-1 todo",
	}
	updated := base
	updated.ProjectContext = "## Board\n- PAY-1 done"

	h1 := hashTopicState(base, nil, "")
	h2 := hashTopicState(updated, nil, "")
	if h1 == h2 {
		t.Fatalf("expected hashTopicState to change when ProjectContext changes (%s)", h1)
	}
}

func TestRespondingGuidelinesSuppressesUserFormsForProjectTask(t *testing.T) {
	taskRules := respondingGuidelinesForKind(topic.KindProjectTask, "directed", "direct", 1)
	if strings.Contains(taskRules, "--form-file") || strings.Contains(taskRules, "--blocks-file") {
		t.Fatalf("project_task guidelines must not instruct sending user forms:\n%s", taskRules)
	}
	if !strings.Contains(taskRules, "podgents project task report --status blocked") {
		t.Fatalf("project_task guidelines must direct blockers to project task report:\n%s", taskRules)
	}

	for _, kind := range []string{"", topic.KindStandard, topic.KindProjectLead} {
		rules := respondingGuidelinesForKind(kind, "free", "free", 1)
		if !strings.Contains(rules, "--form-file") {
			t.Fatalf("kind %q guidelines must keep --form-file guidance:\n%s", kind, rules)
		}
	}
}
