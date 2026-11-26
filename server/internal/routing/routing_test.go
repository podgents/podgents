package routing

import (
	"context"
	"errors"
	"testing"
)

func rules() []Rule {
	return []Rule{
		{ID: "review", When: When{Kind: WhenOutcome, Value: "需复核"}, Then: Then{Action: ActionHandoff, AgentIDs: []string{"b"}}},
		{ID: "done", When: When{Kind: WhenOutcome, Value: "完成"}, Then: Then{Action: ActionEnd, AgentIDs: []string{}}},
		{ID: "rest", When: When{Kind: WhenAlways}, Then: Then{Action: ActionChoose, AgentIDs: []string{}}},
	}
}

func TestNormalizeTrimsAndKeepsOrder(t *testing.T) {
	parsed, err := Normalize([]Rule{
		{ID: "review", When: When{Kind: WhenOutcome, Value: " 需复核 "}, Then: Then{Action: ActionHandoff, AgentIDs: []string{"b"}}},
		{ID: "rest", When: When{Kind: WhenAlways}, Then: Then{Action: ActionChoose, AgentIDs: []string{}}},
	}, []string{"a", "b"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if parsed[1].When.Kind != WhenAlways || parsed[1].Then.Action != ActionChoose {
		t.Fatalf("default must stay last: %+v", parsed)
	}
	if parsed[0].When.Value != "需复核" {
		t.Fatalf("outcome not trimmed: %+v", parsed[0])
	}
}

func TestNormalizeRejectsInvalidRules(t *testing.T) {
	cases := []struct {
		name  string
		rules []Rule
	}{
		{"default not last", []Rule{
			{When: When{Kind: WhenAlways}, Then: Then{Action: ActionChoose, AgentIDs: []string{}}},
			{When: When{Kind: WhenOutcome, Value: "需复核"}, Then: Then{Action: ActionHandoff, AgentIDs: []string{"b"}}},
		}},
		{"duplicate outcome", []Rule{
			{When: When{Kind: WhenOutcome, Value: "复核"}, Then: Then{Action: ActionHandoff, AgentIDs: []string{"b"}}},
			{When: When{Kind: WhenOutcome, Value: " 复核 "}, Then: Then{Action: ActionEnd, AgentIDs: []string{}}},
		}},
		{"handoff outside roster", []Rule{
			{When: When{Kind: WhenAlways}, Then: Then{Action: ActionHandoff, AgentIDs: []string{"c"}}},
		}},
		{"handoff without one target", []Rule{
			{When: When{Kind: WhenAlways}, Then: Then{Action: ActionHandoff, AgentIDs: []string{"a", "b"}}},
		}},
		{"choose outside roster", []Rule{
			{When: When{Kind: WhenAlways}, Then: Then{Action: ActionChoose, AgentIDs: []string{"c"}}},
		}},
	}
	for _, tc := range cases {
		if _, err := Normalize(tc.rules, []string{"a", "b"}); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestDecideOutcomeAndEnd(t *testing.T) {
	decision, err := Decide(context.Background(), rules(), Input{
		Outcome: "需复核", Note: "改完了", ToAgentID: "", Roster: []string{"a", "b"},
	}, nil)
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if decision.RuleID != "review" || decision.Action != ActionHandoff ||
		len(decision.AgentIDs) != 1 || decision.AgentIDs[0] != "b" || decision.DecidedBy != DecidedByAgent {
		t.Fatalf("decision = %+v", decision)
	}
	if decision.InputDigest == "" || decision.InputText == "" {
		t.Fatal("decision must record its input")
	}

	end, err := Decide(context.Background(), rules(), Input{Outcome: "完成", Roster: []string{"a", "b"}}, nil)
	if err != nil {
		t.Fatalf("end: %v", err)
	}
	if end.Action != ActionEnd || len(end.AgentIDs) != 0 {
		t.Fatalf("end decision = %+v", end)
	}
}

func TestDecideChooseAndErrors(t *testing.T) {
	decision, err := Decide(context.Background(), rules(), Input{
		Roster: []string{"a", "b"}, ToAgentID: "a",
	}, nil)
	if err != nil {
		t.Fatalf("choose: %v", err)
	}
	if decision.Action != ActionChoose || decision.AgentIDs[0] != "a" || decision.DecidedBy != DecidedByRule {
		t.Fatalf("choose decision = %+v", decision)
	}

	if _, err := Decide(context.Background(), rules(), Input{Roster: []string{"a", "b"}}, nil); !errors.Is(err, ErrTargetRequired) {
		t.Fatalf("missing target: %v", err)
	}
	if _, err := Decide(context.Background(), rules(), Input{Roster: []string{"a", "b"}, ToAgentID: "c"}, nil); !errors.Is(err, ErrTargetNotAllowed) {
		t.Fatalf("outside choose set: %v", err)
	}
	if _, err := Decide(context.Background(), rules(), Input{Outcome: "需复核", ToAgentID: "a", Roster: []string{"a", "b"}}, nil); !errors.Is(err, ErrTargetNotAllowed) {
		t.Fatalf("fixed target override: %v", err)
	}
}

func TestAutomationAction(t *testing.T) {
	automationID := "00000000-0000-0000-0000-000000000001"
	rules := []Rule{{
		ID: "auto", When: When{Kind: WhenOutcome, Value: "分诊"},
		Then: Then{Action: ActionAutomation, AutomationID: automationID},
	}}
	parsed, err := Normalize(rules, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	decision, err := Decide(context.Background(), parsed, Input{Outcome: "分诊", Roster: []string{"a"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Action != ActionAutomation || decision.AutomationID != automationID || len(decision.AgentIDs) != 0 {
		t.Fatalf("decision = %+v", decision)
	}
	if _, err := Normalize([]Rule{{
		When: When{Kind: WhenAlways}, Then: Then{Action: ActionAutomation},
	}}, []string{"a"}); err == nil {
		t.Fatal("automation without id must fail")
	}
}

func TestDecideNoRouteAndJudge(t *testing.T) {
	strict := []Rule{{
		ID: "review", When: When{Kind: WhenOutcome, Value: "需复核"},
		Then: Then{Action: ActionHandoff, AgentIDs: []string{"b"}},
	}}
	_, err := Decide(context.Background(), strict, Input{Outcome: "未知", Roster: []string{"a", "b"}}, nil)
	var noRoute *NoRouteError
	if !errors.As(err, &noRoute) || len(noRoute.Outcomes) != 1 {
		t.Fatalf("no route: %v", err)
	}

	judged := []Rule{{
		ID: "db", When: When{Kind: WhenJudge, Condition: "涉及数据库"},
		Then: Then{Action: ActionHandoff, AgentIDs: []string{"b"}},
	}, {
		ID: "rest", When: When{Kind: WhenAlways},
		Then: Then{Action: ActionEnd, AgentIDs: []string{}},
	}}
	decision, err := Decide(context.Background(), judged, Input{
		Roster: []string{"a", "b"}, JudgeContext: "改了一个迁移",
	}, func(_ context.Context, condition, contextText string) (bool, error) {
		if condition != "涉及数据库" || contextText != "改了一个迁移" {
			t.Fatalf("judge input = %q %q", condition, contextText)
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("judge: %v", err)
	}
	if decision.DecidedBy != DecidedByModel || decision.AgentIDs[0] != "b" {
		t.Fatalf("judge decision = %+v", decision)
	}

	if _, err := Decide(context.Background(), judged, Input{Roster: []string{"a", "b"}}, nil); !errors.Is(err, ErrUndetermined) {
		t.Fatalf("judge without model: %v", err)
	}
}

func TestDefaultChoosesAnyMember(t *testing.T) {
	parsed := Default([]string{"a", "b"})
	decision, err := Decide(context.Background(), parsed, Input{Roster: []string{"a", "b"}, ToAgentID: "b"}, nil)
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	if decision.Action != ActionChoose || decision.AgentIDs[0] != "b" {
		t.Fatalf("default decision = %+v", decision)
	}
}
