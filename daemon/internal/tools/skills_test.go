package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

func TestDiscoverSkillsReadsUserSkillDirs(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "skills")
	piDir := filepath.Join(home, ".pi", "agent", "skills")
	codexDir := filepath.Join(home, ".codex", "skills")
	writeSkill(t, claudeDir, "review", "---\nname: review\ndescription: 代码审查\n---\n先读变更。")
	writeSkill(t, piDir, "deploy", "部署步骤")
	writeSkill(t, codexDir, "release", "---\nname: release\ndescription: 发布流程\n---\n预检后发布。")

	items := DiscoverSkills(SkillRoots(home, nil))
	if len(items) != 3 {
		t.Fatalf("skills = %#v", items)
	}
	byTool := map[Tool]RuntimeSkill{}
	for _, item := range items {
		byTool[item.Tool] = item
		if item.Hash == "" || item.Content == "" || item.Path == "" {
			t.Fatalf("incomplete skill: %#v", item)
		}
	}
	if byTool[Codex].Name != "release" || byTool[Codex].Description != "发布流程" {
		t.Fatalf("codex user skills must be discovered: %#v", byTool[Codex])
	}
	if byTool[ClaudeCode].Name != "review" || byTool[ClaudeCode].Description != "代码审查" {
		t.Fatalf("frontmatter not parsed: %#v", byTool[ClaudeCode])
	}
	if byTool[Pi].Name != "deploy" || byTool[Pi].Content != "部署步骤" {
		t.Fatalf("fallback name/content wrong: %#v", byTool[Pi])
	}
}

func TestDiscoverSkillsSkipsEmptyAndKeepsOversizedAsMetadata(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".pi", "agent", "skills")
	writeSkill(t, root, "empty", "---\nname: empty\n---\n")
	writeSkill(t, root, "huge", strings.Repeat("x", MaxRuntimeSkillBytes+1))
	writeSkill(t, root, "ok", "可用技能")

	items := DiscoverSkills(SkillRoots(home, nil))
	if len(items) != 2 {
		t.Fatalf("skills = %#v", items)
	}
	byName := map[string]RuntimeSkill{}
	for _, item := range items {
		byName[item.Name] = item
	}
	if byName["ok"].Content != "可用技能" {
		t.Fatalf("normal skill keeps content: %#v", byName["ok"])
	}
	// Oversized skills stay listed with metadata only; import reports content unavailable.
	if huge, ok := byName["huge"]; !ok || huge.Content != "" || huge.Hash == "" {
		t.Fatalf("oversized skill must stay as metadata: %#v", byName["huge"])
	}
}

func TestDiscoverSkillsMissingRootsIsEmpty(t *testing.T) {
	if items := DiscoverSkills(SkillRoots(t.TempDir(), nil)); len(items) != 0 {
		t.Fatalf("skills = %#v", items)
	}
	if items := DiscoverSkills(SkillRoots("", nil)); len(items) != 0 {
		t.Fatalf("empty home must yield no skills: %#v", items)
	}
}

func TestSkillRootsAddsSharedLibraryToInstalledTools(t *testing.T) {
	home := t.TempDir()
	roots := SkillRoots(home, map[Tool]bool{Pi: true})
	if len(roots[Pi]) != 2 || roots[Pi][1] != filepath.Join(home, ".agents", "skills") {
		t.Fatalf("installed tool must also scan the shared library: %#v", roots[Pi])
	}
	if len(roots[ClaudeCode]) != 1 {
		t.Fatalf("tools that are not installed keep their own root only: %#v", roots[ClaudeCode])
	}
}

func TestDiscoverSkillsSharedLibraryPerInstalledTool(t *testing.T) {
	home := t.TempDir()
	sharedDir := filepath.Join(home, ".agents", "skills")
	piDir := filepath.Join(home, ".pi", "agent", "skills")
	writeSkill(t, sharedDir, "shared", "---\nname: shared\ndescription: 共享技能\n---\n共享步骤。")
	writeSkill(t, sharedDir, "review", "---\nname: review\ndescription: 共享审查\n---\n共享版本。")
	writeSkill(t, piDir, "review", "---\nname: review\ndescription: Pi 审查\n---\nPi 版本。")

	items := DiscoverSkills(SkillRoots(home, map[Tool]bool{Pi: true, Codex: true}))
	byKey := map[string]RuntimeSkill{}
	for _, item := range items {
		byKey[string(item.Tool)+"/"+item.Name] = item
	}
	if len(items) != 4 {
		t.Fatalf("shared skills must be listed once per installed tool: %#v", items)
	}
	if got := byKey["pi/review"].Path; got != filepath.Join(piDir, "review") {
		t.Fatalf("a tool's own skill must win over the shared copy: %q", got)
	}
	if got := byKey["codex/review"].Path; got != filepath.Join(sharedDir, "review") {
		t.Fatalf("installed tools without their own copy use the shared skill: %q", got)
	}
	if _, ok := byKey["claude-code/shared"]; ok {
		t.Fatalf("uninstalled tools must not list shared skills: %#v", byKey)
	}
}
