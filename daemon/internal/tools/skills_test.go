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

func TestDiscoverSkillsDetectsUpstreamSource(t *testing.T) {
	home := t.TempDir()
	sharedDir := filepath.Join(home, ".agents", "skills")
	writeSkill(t, sharedDir, "from-frontmatter", "---\nname: from-frontmatter\nsource: https://github.com/acme/skills/tree/main/review\n---\nbody")
	writeSkill(t, sharedDir, "from-lock", "---\nname: from-lock\n---\nbody")
	lockBody := `{"skills":{"from-lock":{"source":"acme/repo","sourceType":"github","skillPath":"skills/from-lock/SKILL.md"}}}`
	if err := os.WriteFile(filepath.Join(home, ".agents", ".skill-lock.json"), []byte(lockBody), 0o600); err != nil {
		t.Fatalf("write lockfile: %v", err)
	}
	gitSkill := writeSkill(t, sharedDir, "from-git", "---\nname: from-git\n---\nbody")
	if err := os.MkdirAll(filepath.Join(gitSkill, ".git"), 0o700); err != nil {
		t.Fatalf("mkdir git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gitSkill, ".git", "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:org/my-skill.git\n"), 0o600); err != nil {
		t.Fatalf("write git config: %v", err)
	}

	items := DiscoverSkills(SkillRoots(home, map[Tool]bool{Pi: true}))
	byName := map[string]RuntimeSkill{}
	for _, item := range items {
		byName[item.Name] = item
	}
	if got := byName["from-frontmatter"].SourceURL; got != "https://github.com/acme/skills/tree/main/review" {
		t.Fatalf("frontmatter SourceURL = %q", got)
	}
	if got := byName["from-lock"].SourceURL; got != "https://github.com/acme/repo/blob/HEAD/skills/from-lock/SKILL.md" {
		t.Fatalf("lockfile SourceURL = %q", got)
	}
	if got := byName["from-git"].SourceURL; got != "https://github.com/org/my-skill" {
		t.Fatalf("git SourceURL = %q", got)
	}
}

func TestSkillRootsGooseSharedLibraryRequiresInstalled(t *testing.T) {
	home := t.TempDir()
	shared := filepath.Join(home, ".agents", "skills")

	withoutGoose := SkillRoots(home, nil)
	if len(withoutGoose[Goose]) != 0 {
		t.Fatalf("uninstalled goose must not inherit shared library: %#v", withoutGoose[Goose])
	}

	withGoose := SkillRoots(home, map[Tool]bool{Goose: true})
	if len(withGoose[Goose]) != 1 || withGoose[Goose][0] != shared {
		t.Fatalf("installed goose user skill roots = %#v, want [%q]", withGoose[Goose], shared)
	}
}
