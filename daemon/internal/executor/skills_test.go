package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestSkillMaterializationWritesToolNativeLayout covers native skill directories for three tools:
// one <slug>/SKILL.md per skill, with frontmatter name matching the directory name.
func TestSkillMaterializationWritesToolNativeLayout(t *testing.T) {
	cases := map[string]string{
		"codex":       filepath.Join(".codex", "skills"),
		"claude-code": filepath.Join(".claude", "skills"),
		"pi":          filepath.Join(".pi", "skills"),
	}
	skills := []v1.RunSkill{
		{ID: "s1", Name: "PR Review", Version: 3, Content: "---\nname: 旧名字\ndescription: 审查改动\n---\n按步骤审查。"},
	}
	for tool, relative := range cases {
		t.Run(tool, func(t *testing.T) {
			dir := t.TempDir()
			count, root, err := materializeSkills(dir, tool, skills)
			if err != nil {
				t.Fatalf("materialize: %v", err)
			}
			if count != 1 {
				t.Fatalf("count = %d, want 1", count)
			}
			if root != filepath.Join(dir, relative) {
				t.Fatalf("root = %q, want %q", root, filepath.Join(dir, relative))
			}
			data, err := os.ReadFile(filepath.Join(root, "pr-review", "SKILL.md"))
			if err != nil {
				t.Fatalf("read skill: %v", err)
			}
			content := string(data)
			if !strings.Contains(content, "name: \"pr-review\"") {
				t.Fatalf("frontmatter name must match the slug:%s", content)
			}
			if !strings.Contains(content, "description: \"审查改动\"") {
				t.Fatalf("description must be kept:%s", content)
			}
			if !strings.Contains(content, "按步骤审查。") {
				t.Fatalf("body must be kept:%s", content)
			}
		})
	}
}

// TestSkillMaterializationSynthesizesRequiredFrontmatter covers skills with no frontmatter or missing description:
// Codex drops SKILL.md without a description, so the platform must add one.
func TestSkillMaterializationSynthesizesRequiredFrontmatter(t *testing.T) {
	dir := t.TempDir()
	count, root, err := materializeSkills(dir, "codex", []v1.RunSkill{
		{ID: "s1", Name: "无描述技能", Version: 1, Content: "先读配置。\n\n再执行步骤。"},
	})
	if err != nil || count != 1 {
		t.Fatalf("materialize: count=%d err=%v", count, err)
	}
	data, err := os.ReadFile(filepath.Join(root, "skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("read skill: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "description: \"先读配置。\"") {
		t.Fatalf("missing description must be taken from the first paragraph:%s", content)
	}
	if !strings.HasPrefix(content, "---\nname: ") {
		t.Fatalf("frontmatter must lead the file:%s", content)
	}
}

// TestSkillMaterializationKeepsExtraFrontmatter covers preservation of other frontmatter keys authored in the skill.
func TestSkillMaterializationKeepsExtraFrontmatter(t *testing.T) {
	dir := t.TempDir()
	_, root, err := materializeSkills(dir, "claude-code", []v1.RunSkill{
		{ID: "s", Name: "工具技能", Version: 1,
			Content: "---\nname: old\ndescription: 用工具\ntools: [Read, Bash]\nmetadata:\n  origin: repo\n---\n正文"},
	})
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, sanitizeSkillName("工具技能"), "SKILL.md"))
	if err != nil {
		t.Fatalf("read skill: %v", err)
	}
	content := string(data)
	for _, want := range []string{"tools: [Read, Bash]", "  origin: repo", "正文"} {
		if !strings.Contains(content, want) {
			t.Fatalf("extra frontmatter lost (%q):%s", want, content)
		}
	}
}

// TestSkillMaterializationDeduplicatesSlugs covers duplicate skill names: the second gets -2 and does not overwrite the first.
func TestSkillMaterializationDeduplicatesSlugs(t *testing.T) {
	dir := t.TempDir()
	_, root, err := materializeSkills(dir, "codex", []v1.RunSkill{
		{ID: "a", Name: "A B", Version: 1, Content: "一"},
		{ID: "b", Name: "A-B", Version: 1, Content: "二"},
	})
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	first, err := os.ReadFile(filepath.Join(root, "a-b", "SKILL.md"))
	if err != nil {
		t.Fatalf("read first: %v", err)
	}
	second, err := os.ReadFile(filepath.Join(root, "a-b-2", "SKILL.md"))
	if err != nil {
		t.Fatalf("read second: %v", err)
	}
	if !strings.Contains(string(first), "一") || !strings.Contains(string(second), "二") {
		t.Fatalf("colliding skills must not overwrite each other: %q / %q", first, second)
	}
}

// TestSkillMaterializationPrunesStaleSkills covers reusing a work directory: skills written previously are pruned,
// while directories placed in the skills root by the operator are left untouched.
func TestSkillMaterializationPrunesStaleSkills(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := materializeSkills(dir, "codex", []v1.RunSkill{
		{ID: "a", Name: "keep", Version: 1, Content: "保留"},
		{ID: "b", Name: "drop", Version: 1, Content: "下轮不再绑定"},
	}); err != nil {
		t.Fatalf("first materialize: %v", err)
	}
	root := skillsRoot(dir, "codex")
	userDir := filepath.Join(root, "user-owned")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatalf("mkdir user dir: %v", err)
	}
	if _, _, err := materializeSkills(dir, "codex", []v1.RunSkill{
		{ID: "a", Name: "keep", Version: 2, Content: "保留"},
	}); err != nil {
		t.Fatalf("second materialize: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "drop")); !os.IsNotExist(err) {
		t.Fatalf("stale skill must be removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "keep", "SKILL.md")); err != nil {
		t.Fatalf("kept skill must stay: %v", err)
	}
	if info, err := os.Stat(userDir); err != nil || !info.IsDir() {
		t.Fatalf("user-owned dir under skills root must survive: %v", err)
	}
}

// TestSkillMaterializationIgnoresUnknownTool covers tools without a native skill mechanism: nothing is written.
func TestSkillMaterializationIgnoresUnknownTool(t *testing.T) {
	dir := t.TempDir()
	count, root, err := materializeSkills(dir, "unknown-tool", []v1.RunSkill{
		{ID: "a", Name: "x", Version: 1, Content: "y"},
	})
	if err != nil || count != 0 || root != "" {
		t.Fatalf("unknown tool: count=%d root=%q err=%v", count, root, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("unknown tool must not write: %v %d", err, len(entries))
	}
}

// TestSkillMaterializationSkipsEmptyRun covers no bound skills and no previous writes: no empty skills root is created.
func TestSkillMaterializationSkipsEmptyRun(t *testing.T) {
	dir := t.TempDir()
	count, root, err := materializeSkills(dir, "claude-code", nil)
	if err != nil || count != 0 {
		t.Fatalf("empty run: count=%d err=%v", count, err)
	}
	if root != filepath.Join(dir, ".claude", "skills") {
		t.Fatalf("root = %q", root)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("empty run must not create a skills dir: %v", err)
	}
}
