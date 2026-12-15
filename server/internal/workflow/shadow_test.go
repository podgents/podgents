package workflow

import (
	"strings"
	"testing"
)

func recorded(step Step, round int, output string) RunStep {
	return RunStep{StepID: step.ID, Kind: step.Kind, Status: StatusSucceeded, Iteration: round, Output: output}
}

func TestShadowHumanApproval(t *testing.T) {
	card := approval("review")
	branch := Step{ID: "check", Kind: StepCondition, Condition: "gate.approved"}
	pinned := runDefinition{Steps: []Step{card, branch}}
	run := Run{Steps: []RunStep{recorded(card, 0, `{"decision":"cancelled","note":"confirmed"}`), recorded(branch, 0, "false")}}
	branch.Condition = "gate.decision == cancelled"
	got, err := compareShadow(run, pinned, Workflow{Steps: []Step{card, branch}})
	if err != nil || got.Stopped != "" || got.FirstDivergence != 2 || got.After[0].Source != "sample" || !*got.After[1].Decision {
		t.Fatal(got, err)
	}
	edited := approval("review")
	edited.Gate["title"] = "Another release?"
	got, err = compareShadow(run, pinned, Workflow{Steps: []Step{edited, branch}})
	if err != nil || got.Stopped != "missing_sample" || len(got.After) != 1 || !got.After[0].Changed {
		t.Fatal(got, err)
	}
}

func TestShadowApprovalKeepsRecentEvidence(t *testing.T) {
	task := Step{ID: "prepare", Kind: StepAgent}
	card := approval("review")
	branch := Step{ID: "check", Kind: StepCondition, Condition: "gate.approved"}
	pinned := runDefinition{Steps: []Step{task, card, branch}}
	run := Run{Steps: []RunStep{recorded(task, 0, strings.Repeat("旧", contextLimit)), recorded(card, 0, `{"decision":"confirmed","note":"今晚发布"}`), recorded(branch, 0, "true")}}
	branch.Condition = "包含「今晚发布」"
	got, err := compareShadow(run, pinned, Workflow{Steps: []Step{task, card, branch}})
	if err != nil || got.Stopped != "" || got.After[2].EvidenceStep != 2 || !*got.After[2].Decision {
		t.Fatal(got, err)
	}
}

func TestShadowEvidenceAndDivergence(t *testing.T) {
	a := Step{ID: "a", Kind: StepAgent, Instruction: "check"}
	b := Step{ID: "b", Kind: StepHandoff, Note: "report"}
	gate := Step{ID: "c", Kind: StepCondition, Condition: "包含「成功」", TrueSteps: []Step{{Kind: StepAgent, ID: "new"}}}
	run := Run{Steps: []RunStep{recorded(a, 0, "ok"), recorded(b, 0, strings.Repeat("明细", 200)+"：Error 503"), recorded(gate, 0, "false")}}
	before := runDefinition{Steps: []Step{a, b, gate}}
	a.Instruction = "new check"
	gate.Condition = `contains "ERROR"`
	got, err := compareShadow(run, before, Workflow{Steps: []Step{a, b, gate}})
	if err != nil || got.FirstChange != 1 || got.FirstDivergence != 3 || got.Stopped != "missing_sample" || len(got.After) != 4 {
		t.Fatalf("comparison = %+v, %v", got, err)
	}
	check := got.After[2]
	if got.After[0].Source != "sample" || check.Source != "local" || !*check.Decision || check.Match != "Error" || check.EvidenceStep != 2 || !strings.Contains(check.Excerpt, "：Error 503") {
		t.Fatalf("evidence = %+v", check)
	}
	if got.After[3].Source != "unknown" || got.After[3].Excerpt != "" {
		t.Fatal("invented output for unvisited branch")
	}
}

func TestShadowOnlyReportsMissForQuotedSearch(t *testing.T) {
	task := Step{ID: "a", Kind: StepAgent}
	gate := Step{ID: "c", Kind: StepCondition, Condition: "「结果」不为空"}
	run := Run{Steps: []RunStep{recorded(task, 0, "结果：通过"), recorded(gate, 0, "true")}}
	before := runDefinition{Steps: []Step{task, gate}}
	gate.Condition = "不包含「失败」"
	got, err := compareShadow(run, before, Workflow{Steps: []Step{task, gate}})
	if err != nil {
		t.Fatal(err)
	}
	if row := got.Before[1]; row.NoMatch || row.Match != "" || !*row.Decision {
		t.Fatalf("non-empty rule did not search for a fragment: %+v", row)
	}
	if row := got.After[1]; !row.NoMatch || row.Match != "" || !*row.Decision {
		t.Fatalf("negative search should report the missing fragment: %+v", row)
	}
}

func TestShadowEvidenceRequiresOneOutput(t *testing.T) {
	a := Step{ID: "a", Kind: StepAgent}
	b := Step{ID: "b", Kind: StepAgent}
	gate := Step{ID: "c", Kind: StepCondition, Condition: "empty"}
	run := Run{Steps: []RunStep{recorded(a, 0, "A"), recorded(b, 0, "B"), recorded(gate, 0, "false")}}
	before := runDefinition{Steps: []Step{a, b, gate}}
	for _, tc := range []struct {
		fragment string
		step     int
	}{
		{"---", 0},
		{"A" + contextSeparator + "B", 0},
		{"A", 1},
		{"B", 2},
	} {
		gate.Condition = "包含「" + tc.fragment + "」"
		got, err := compareShadow(run, before, Workflow{Steps: []Step{a, b, gate}})
		if err != nil {
			t.Fatal(err)
		}
		row := got.After[2]
		if got.FirstDivergence != 3 || !*row.Decision || row.Match != tc.fragment || row.EvidenceStep != tc.step {
			t.Errorf("fragment %q, want source %d: %+v", tc.fragment, tc.step, row)
		}
	}
}

func TestShadowPreservesDecisionsOnlyForIdenticalInputs(t *testing.T) {
	a := Step{ID: "task", Kind: StepAgent}
	gate := Step{ID: "gate", Kind: StepCondition, Condition: "Can we ship?"}
	steps := []Step{a, gate}
	run := Run{Steps: []RunStep{recorded(a, 0, "approved"), recorded(gate, 0, "true")}}
	before := runDefinition{Steps: steps}
	got, err := compareShadow(run, before, Workflow{Steps: steps})
	if err != nil || got.Stopped != "" || got.FirstChange != 0 || got.After[1].Source != "recorded" || !*got.After[1].Decision {
		t.Fatal(got, err)
	}
	got, err = compareShadow(run, before, Workflow{Steps: []Step{gate}})
	if err != nil || got.Stopped != "unknown_condition" || got.After[0].Decision != nil {
		t.Fatal(got, err)
	}
	gate.Condition = "Is this finished?"
	got, err = compareShadow(run, before, Workflow{Steps: []Step{a, gate}})
	if err != nil || got.Stopped != "unknown_condition" || got.FirstDivergence != 0 || got.FirstChange != 2 {
		t.Fatal(got, err)
	}
	gate.Condition = `does not contain "late"`
	run.Steps[0].Output = strings.Repeat("中", contextLimit) + "late"
	got, err = compareShadow(run, before, Workflow{Steps: []Step{a, gate}})
	if err != nil || got.FirstDivergence != 0 || !*got.After[1].Decision {
		t.Fatal(got, err)
	}
	got, err = compareShadow(run, before, Workflow{Steps: []Step{a}})
	if err != nil || got.FirstDivergence != 2 {
		t.Fatal(got, err)
	}
}

func TestShadowNestedLoopsAndBreak(t *testing.T) {
	task := Step{ID: "check", Kind: StepAgent}
	exit := Step{ID: "exit", Kind: StepBreak}
	inner := Step{ID: "inner", Kind: StepLoop, MaxIterations: 3, Body: []Step{task, exit}}
	outer := Step{ID: "outer", Kind: StepLoop, MaxIterations: 3, Condition: "continue?", Body: []Step{inner}}
	run := Run{Steps: []RunStep{recorded(outer, 0, "rounds=2"), recorded(inner, 1, "rounds=0 break"), recorded(task, 1, "first"), recorded(exit, 1, "break"), recorded(inner, 2, "rounds=0 break"), recorded(task, 1, "second"), recorded(exit, 1, "break")}}
	before := runDefinition{Steps: []Step{outer}}
	got, err := compareShadow(run, before, Workflow{Steps: before.Steps})
	if err != nil || got.FirstDivergence != 0 || got.Stopped != "" || len(got.After) != 9 || got.After[6].Excerpt != "second" || *got.After[8].Decision {
		t.Fatal(got, err)
	}
	inner.Body = []Step{task}
	outer.Body = []Step{inner}
	got, err = compareShadow(run, before, Workflow{Steps: []Step{outer}})
	if err != nil || got.Stopped != "missing_sample" || got.After[4].Excerpt != "" {
		t.Fatal(got, err)
	}
}

func TestShadowBoundsAndRejectsIncompleteSamples(t *testing.T) {
	gate := Step{ID: "test", Kind: StepCondition, Condition: "empty"}
	before := runDefinition{Steps: []Step{gate}}
	if _, err := compareShadow(Run{}, before, Workflow{}); err == nil {
		t.Fatal("missing trace accepted")
	}
	loop := Step{ID: "loop", Kind: StepLoop, MaxIterations: 50, Body: []Step{gate}}
	outer := Step{ID: "outer", Kind: StepLoop, MaxIterations: 50, Body: []Step{loop}}
	got, err := compareShadow(Run{Steps: []RunStep{recorded(gate, 0, "true")}}, before, Workflow{Steps: []Step{outer}})
	if err != nil || got.Stopped != "shadow_limit" || len(got.After) != maxShadowSteps {
		t.Fatal(got.Stopped, err)
	}
}
