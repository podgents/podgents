package machine

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeRuntimeSkills(t *testing.T) {
	items, err := normalizeRuntimeSkills([]RuntimeSkill{{
		Tool: "pi", Name: "review", Description: "检查", Path: "/home/u/.pi/agent/skills/review",
		Hash: "abc", Content: "步骤",
	}})
	if err != nil {
		t.Fatalf("valid runtime skill rejected: %v", err)
	}
	if len(items) != 1 || items[0].Tool != "pi" || items[0].Path == "" {
		t.Fatalf("normalized = %#v", items)
	}
}

func TestNormalizeRuntimeSkillsRejectsInvalid(t *testing.T) {
	long := strings.Repeat("x", 20001)
	cases := []struct {
		name  string
		input []RuntimeSkill
	}{
		{"unknown tool", []RuntimeSkill{{Tool: "other", Name: "n", Path: "/p", Hash: "h"}}},
		{"empty name", []RuntimeSkill{{Tool: "pi", Name: " ", Path: "/p", Hash: "h"}}},
		{"empty path", []RuntimeSkill{{Tool: "pi", Name: "n", Path: " ", Hash: "h"}}},
		{"empty hash", []RuntimeSkill{{Tool: "pi", Name: "n", Path: "/p"}}},
		{"content too large", []RuntimeSkill{{Tool: "pi", Name: "n", Path: "/p", Hash: "h", Content: long}}},
		{"duplicate path", []RuntimeSkill{
			{Tool: "pi", Name: "a", Path: "/p", Hash: "h"},
			{Tool: "pi", Name: "b", Path: "/p", Hash: "h2"},
		}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if _, err := normalizeRuntimeSkills(item.input); err == nil {
				t.Fatal("invalid runtime skills must be rejected")
			}
		})
	}
}

func TestMergeRuntimeSkillsKeepsUpdatedAtForUnchangedContent(t *testing.T) {
	now := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	previous := []RuntimeSkill{{
		Tool: "pi", Name: "review", Path: "/s/review", Hash: "h1",
		Content: "v1 内容", UpdatedAt: now.Add(-time.Hour),
	}}

	merged := mergeRuntimeSkills(previous, []RuntimeSkill{{
		Tool: "pi", Name: "review", Path: "/s/review", Hash: "h1", Content: "v1 内容",
	}}, now)
	if len(merged) != 1 || merged[0].Content != "v1 内容" || !merged[0].UpdatedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("unchanged probe = %#v", merged)
	}

	merged = mergeRuntimeSkills(previous, []RuntimeSkill{{
		Tool: "pi", Name: "review", Path: "/s/review", Hash: "h2", Content: "v2 内容",
	}}, now)
	if merged[0].Content != "v2 内容" || !merged[0].UpdatedAt.Equal(now) {
		t.Fatalf("changed probe = %#v", merged)
	}

	// Skill absent from this probe: treat it as deleted on the tool side.
	if merged := mergeRuntimeSkills(previous, nil, now); len(merged) != 0 {
		t.Fatalf("removed skills must be dropped: %#v", merged)
	}
}

func TestMergeRuntimeSkillsDropsStaleContentWhenHashChanges(t *testing.T) {
	now := time.Now().UTC()
	previous := []RuntimeSkill{{Tool: "pi", Name: "review", Path: "/s", Hash: "h1", Content: "old"}}

	// Same hash: reuse stored content, so import need not refetch.
	same := mergeRuntimeSkills(previous, []RuntimeSkill{{Tool: "pi", Name: "review", Path: "/s", Hash: "h1"}}, now)
	if same[0].Content != "old" {
		t.Fatalf("unchanged hash must keep stored content: %#v", same[0])
	}

	// Hash changed with no new content: drop old content and refetch by path on import.
	changed := mergeRuntimeSkills(previous, []RuntimeSkill{{Tool: "pi", Name: "review", Path: "/s", Hash: "h2"}}, now)
	if changed[0].Content != "" {
		t.Fatalf("changed hash without body must drop stale content: %#v", changed[0])
	}
}

