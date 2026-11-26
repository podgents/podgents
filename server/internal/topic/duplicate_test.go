package topic

import (
	"testing"

	"github.com/podgents/podgents/server/internal/routing"
)

func TestFilterDuplicableRulesKeepsRegularRulesAndDropsUnavailableAutomations(t *testing.T) {
	rules := []routing.Rule{
		{ID: "r1", Then: routing.Then{Action: routing.ActionEnd}},
		{ID: "r2", Then: routing.Then{Action: routing.ActionAutomation, AutomationID: "a1"}},
		{ID: "r3", Then: routing.Then{Action: routing.ActionAutomation, AutomationID: "a2"}},
		{ID: "r4", Then: routing.Then{Action: routing.ActionHandoff}},
	}
	out, skipped := filterDuplicableRules(rules, func(id string) bool { return id == "a1" })
	if skipped != 1 {
		t.Fatalf("expected one skipped rule, got %d", skipped)
	}
	if len(out) != 3 {
		t.Fatalf("expected three copied rules, got %d", len(out))
	}
	if out[1].Then.AutomationID != "a1" {
		t.Fatalf("available automation rule was not kept: %+v", out[1])
	}
	for _, rule := range out {
		if rule.ID == "r3" {
			t.Fatal("unavailable automation rule must be dropped")
		}
	}
}
