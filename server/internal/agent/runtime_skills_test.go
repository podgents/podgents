package agent

import (
	"testing"
)

func TestNormalizeRuntimeSkillsAcceptsCurrentTool(t *testing.T) {
	items, err := normalizeRuntimeSkills([]RuntimeSkillToggle{
		{Tool: "pi", Name: "review", Path: "/skills/review", Enabled: false},
		{Tool: "pi", Name: "test", Path: "/skills/test", Enabled: true},
	}, "pi")
	if err != nil {
		t.Fatalf("valid toggles rejected: %v", err)
	}
	if len(items) != 2 || items[0].Enabled || !items[1].Enabled {
		t.Fatalf("normalized = %#v", items)
	}
}

func TestNormalizeRuntimeSkillsRejectsCrossToolAndDuplicates(t *testing.T) {
	cases := []struct {
		name  string
		items []RuntimeSkillToggle
	}{
		{"other tool", []RuntimeSkillToggle{{Tool: "claude-code", Name: "n", Path: "/p"}}},
		{"empty name", []RuntimeSkillToggle{{Tool: "pi", Name: " ", Path: "/p"}}},
		{"empty path", []RuntimeSkillToggle{{Tool: "pi", Name: "n", Path: " "}}},
		{"duplicate path", []RuntimeSkillToggle{
			{Tool: "pi", Name: "a", Path: "/p"},
			{Tool: "pi", Name: "b", Path: "/p"},
		}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if _, err := normalizeRuntimeSkills(item.items, "pi"); err == nil {
				t.Fatal("invalid runtime toggles must be rejected")
			}
		})
	}
}

func TestNormalizeRuntimeSkillsEmptyIsDefault(t *testing.T) {
	items, err := normalizeRuntimeSkills(nil, "claude-code")
	if err != nil {
		t.Fatalf("empty toggles must be accepted: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("empty toggles must stay empty: %#v", items)
	}
}
