package workflow

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNormalizeWriteBuildsRecursiveSteps(t *testing.T) {
	agentID := uuid.NewString()
	in := Write{
		Name:    "Morning brief",
		Enabled: true,
		Trigger: Trigger{
			Kind: "schedule", Mode: "cron", Cron: "0 9 * * *", Timezone: "Asia/Shanghai",
		},
		Steps: []Step{{
			Kind:      StepLoop,
			Condition: "只要上一步还有未处理的条目",
			Body: []Step{{
				Kind:       StepCondition,
				Condition:  "输出包含「error」",
				TrueSteps:  []Step{{Kind: StepAgent, AgentID: agentID, Instruction: "修复它"}},
				FalseSteps: []Step{{Kind: StepBreak}},
			}},
		}},
	}
	next, err := normalizeWrite(&in, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), false)
	if err != nil {
		t.Fatal(err)
	}
	if next == nil {
		t.Fatal("scheduled recipe should have a next run")
	}
	if in.Steps[0].MaxIterations != defaultLoopRepeats {
		t.Fatalf("default iterations = %d", in.Steps[0].MaxIterations)
	}
	if in.Steps[0].Body[0].TrueSteps[0].ID == "" {
		t.Fatal("step ids should be generated")
	}
}

func TestNormalizeWriteRejectsBreakOutsideLoop(t *testing.T) {
	in := Write{Name: "bad", Steps: []Step{{Kind: StepBreak}}}
	if _, err := normalizeWrite(&in, time.Now(), false); err == nil {
		t.Fatal("break outside a loop must fail")
	}
}

func TestNormalizeWriteUsesGroupTargetAndClearsAgent(t *testing.T) {
	in := Write{
		Name:  "Group recipe",
		Steps: []Step{{Kind: StepAgent, AgentID: uuid.NewString(), Instruction: "整理今天的进展"}},
	}
	if _, err := normalizeWrite(&in, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if in.Steps[0].AgentID != "" {
		t.Fatal("group recipes target the roster, not one agent")
	}
}

func TestNormalizeGroupStepTargets(t *testing.T) {
	agentID := uuid.NewString()
	in := Write{
		Name: "Group targets",
		Steps: []Step{
			{Kind: StepAgent, Target: TargetFixed, AgentID: agentID, Instruction: "先处理"},
			{Kind: StepAgent, Target: TargetRule, Outcome: "需复核", Note: "看一眼", Instruction: "继续"},
			{Kind: StepHandoff, Outcome: "完成", Note: "交回"},
		},
	}
	if _, err := normalizeWrite(&in, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if in.Steps[0].AgentID != agentID || in.Steps[0].Target != TargetFixed {
		t.Fatalf("fixed target = %+v", in.Steps[0])
	}
	if in.Steps[1].AgentID != "" || in.Steps[1].Outcome != "需复核" {
		t.Fatalf("rule target = %+v", in.Steps[1])
	}
	if in.Steps[2].Kind != StepHandoff || in.Steps[2].Note != "交回" {
		t.Fatalf("handoff step = %+v", in.Steps[2])
	}
}

func TestNormalizeFirstStepCannotRouteByRule(t *testing.T) {
	agentID := uuid.NewString()
	in := Write{Name: "First rule", Steps: []Step{{
		Kind: StepAgent, Target: TargetRule, AgentID: agentID, Instruction: "处理",
	}}}
	if _, err := normalizeWrite(&in, time.Now(), true); err == nil {
		t.Fatal("first step cannot use group rules")
	}
	handoff := Write{Name: "First handoff", Steps: []Step{{Kind: StepHandoff, Outcome: "完成"}}}
	if _, err := normalizeWrite(&handoff, time.Now(), true); err == nil {
		t.Fatal("first step cannot be a handoff")
	}
}

func TestNormalizeEventTrigger(t *testing.T) {
	in := Write{
		Name: "Event recipe", Enabled: true,
		Trigger: Trigger{Kind: TriggerEvent, Event: EventMessagePosted},
		Steps:   []Step{{Kind: StepCondition, Condition: "结果为空"}},
	}
	next, err := normalizeWrite(&in, time.Now(), true)
	if err != nil {
		t.Fatal(err)
	}
	if next != nil || in.Trigger.Event != EventMessagePosted {
		t.Fatalf("event trigger = %+v, next = %v", in.Trigger, next)
	}
	bad := Write{Name: "Bad event", Trigger: Trigger{Kind: TriggerEvent, Event: "unknown"}}
	if _, err := normalizeWrite(&bad, time.Now(), true); err == nil {
		t.Fatal("unknown event must fail")
	}
}

func TestNormalizeScheduleClearsEvent(t *testing.T) {
	trigger := Trigger{Kind: TriggerSchedule, Mode: "cron", Cron: "0 9 * * *", Event: EventMessagePosted}
	if err := normalizeTrigger(&trigger, time.Now()); err != nil {
		t.Fatal(err)
	}
	if trigger.Event != "" {
		t.Fatalf("schedule retained event: %+v", trigger)
	}
}

func TestNormalizeHandoffRequiresGroup(t *testing.T) {
	in := Write{Name: "No group", Steps: []Step{{Kind: StepHandoff, Outcome: "完成"}}}
	if _, err := normalizeWrite(&in, time.Now(), false); err == nil {
		t.Fatal("handoff outside a work group must fail")
	}
}

func TestWorkflowForRunUsesPinnedDefinition(t *testing.T) {
	agentID := uuid.NewString()
	run := Run{
		WorkspaceID: "ws-1",
		Definition:  []byte(`{"name":"Pinned","work_group_id":"g-1","steps":[{"id":"s1","kind":"agent","target":"fixed","agent_id":"` + agentID + `","instruction":"整理"}]}`),
	}
	service := &Service{}
	workflow, err := service.workflowForRun(context.Background(), "ws-1", "wf-1", run)
	if err != nil {
		t.Fatal(err)
	}
	if workflow.Name != "Pinned" || workflow.WorkGroupID != "g-1" || len(workflow.Steps) != 1 {
		t.Fatalf("pinned workflow = %+v", workflow)
	}
	if workflow.Steps[0].Instruction != "整理" || workflow.Steps[0].AgentID != agentID {
		t.Fatalf("pinned step = %+v", workflow.Steps[0])
	}
}

func TestLocalDecision(t *testing.T) {
	cases := []struct {
		condition string
		context   string
		want      bool
		decided   bool
	}{
		{"如果输出包含「登录失败」", "日志里出现了登录失败", true, true},
		{"如果输出不包含「完成」", "任务还没有完成", false, true},
		{"结果为空", "  ", true, true},
		{"结果不为空", "有内容", true, true},
		{"输出是否提到了数据库", "我们检查了缓存", false, false},
	}
	for _, item := range cases {
		got, decided := localDecision(item.condition, item.context)
		if got != item.want || decided != item.decided {
			t.Errorf("localDecision(%q, %q) = %v, %v; want %v, %v",
				item.condition, item.context, got, decided, item.want, item.decided)
		}
	}
}

func TestParseDecision(t *testing.T) {
	for _, value := range []string{"YES", "yes.", "是", "是的"} {
		if got, ok := parseDecision(value); !ok || !got {
			t.Errorf("parseDecision(%q) should be true", value)
		}
	}
	for _, value := range []string{"NO", "no.", "否", "不是"} {
		if got, ok := parseDecision(value); !ok || got {
			t.Errorf("parseDecision(%q) should be false", value)
		}
	}
	if _, ok := parseDecision("maybe"); ok {
		t.Fatal("ambiguous answers must not decide")
	}
}

func TestRenderInstructionAppendsPreviousOutput(t *testing.T) {
	ex := &execution{last: "检查完成", workflow: Workflow{Name: "Daily"}}
	got := ex.renderInstruction("整理结论")
	if !strings.Contains(got, "整理结论") || !strings.Contains(got, "检查完成") {
		t.Fatalf("rendered = %q", got)
	}
	got = ex.renderInstruction("基于 {{previous}} 写摘要")
	if strings.Contains(got, "{{previous}}") || !strings.Contains(got, "检查完成") {
		t.Fatalf("rendered = %q", got)
	}
}
