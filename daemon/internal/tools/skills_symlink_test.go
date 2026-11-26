package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// Skill directories symlinked into the user's library must also be discovered.
func TestDiscoverSkillsFollowsSymlinkedDirectories(t *testing.T) {
	library := t.TempDir()
	real := filepath.Join(library, "review")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "SKILL.md"), []byte("---\nname: review\ndescription: 检查\n---\n步骤一\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	root := filepath.Join(home, ".pi", "agent", "skills")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "review")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(library, "missing"), filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}

	skills := DiscoverSkills(SkillRoots(home, nil))
	if len(skills) != 1 || skills[0].Name != "review" || skills[0].Tool != Pi {
		t.Fatalf("软链目录下的技能必须被发现且悬空链接跳过: %#v", skills)
	}
	if skills[0].Path != filepath.Join(root, "review") {
		t.Fatalf("path 应保持工具看到的路径: %q", skills[0].Path)
	}
}
