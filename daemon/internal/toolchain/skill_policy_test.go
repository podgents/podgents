package toolchain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteClaudeSkillSettings covers Claude per-item disabling: only disabled skills are written;
// disabled entries matching a workspace skill name are skipped (workspace skills are Agent config and must not be shadowed by same-name runtime skills).
func TestWriteClaudeSkillSettings(t *testing.T) {
	dir := t.TempDir()
	skillsDir := filepath.Join(dir, "skills")
	if err := os.MkdirAll(filepath.Join(skillsDir, "review"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path, cleanup, err := writeClaudeSkillSettings(dir, "run1", []RuntimeSkillToggle{
		{Name: "review", Path: "/u/review", Enabled: false},
		{Name: "deploy", Path: "/u/deploy", Enabled: false},
		{Name: "keep", Path: "/u/keep", Enabled: true},
	}, skillsDir)
	if err != nil {
		t.Fatalf("write settings: %v", err)
	}
	defer cleanup()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var payload struct {
		SkillOverrides map[string]string `json:"skillOverrides"`
		Permissions    struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if _, ok := payload.SkillOverrides["review"]; ok {
		t.Fatal("skill hidden by a workspace skill of the same name must be kept")
	}
	if payload.SkillOverrides["deploy"] != "off" {
		t.Fatalf("disabled skill must be off: %#v", payload.SkillOverrides)
	}
	if _, ok := payload.SkillOverrides["keep"]; ok {
		t.Fatal("enabled skill must not be overridden")
	}
	if len(payload.Permissions.Deny) != 1 || payload.Permissions.Deny[0] != "Skill(deploy)" {
		t.Fatalf("deny rules = %v", payload.Permissions.Deny)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("settings file must be removed on cleanup: %v", err)
	}
}

// TestWriteClaudeSkillSettingsNoop covers that no file is written when nothing is disabled.
func TestWriteClaudeSkillSettingsNoop(t *testing.T) {
	dir := t.TempDir()
	path, cleanup, err := writeClaudeSkillSettings(dir, "run1", []RuntimeSkillToggle{
		{Name: "keep", Path: "/u/keep", Enabled: true},
	}, "")
	defer cleanup()
	if err != nil {
		t.Fatalf("write settings: %v", err)
	}
	if path != "" {
		t.Fatalf("no disabled skills must not write a settings file: %q", path)
	}
}

// TestPiSkillArgs covers Pi: a disabled entry restricts discovery, and the workspace skills are
// passed back explicitly so disabling one runtime skill does not hide the Agent's own Skills.
func TestPiSkillArgs(t *testing.T) {
	dir := t.TempDir()
	userSkill := filepath.Join(dir, "user-skill")
	workspaceSkills := filepath.Join(dir, "workspace-skills")
	for _, path := range []string{userSkill, filepath.Join(workspaceSkills, "release")} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("---\nname: test\n---\n"), 0o600); err != nil {
			t.Fatalf("write skill: %v", err)
		}
	}
	missing := filepath.Join(dir, "gone")
	args := piSkillArgs([]RuntimeSkillToggle{
		{Name: "user", Path: userSkill, Enabled: true},
		{Name: "gone", Path: missing, Enabled: true},
		{Name: "off", Path: filepath.Join(dir, "off"), Enabled: false},
	}, workspaceSkills, false)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--no-skills") {
		t.Fatalf("missing --no-skills: %v", args)
	}
	if strings.Count(joined, "--skill") != 2 || !strings.Contains(joined, userSkill) || !strings.Contains(joined, workspaceSkills) {
		t.Fatalf("enabled runtime skills and workspace skills must load: %v", args)
	}
	if strings.Contains(joined, "gone") || strings.Contains(joined, "off") {
		t.Fatalf("disabled or missing path leaked: %v", args)
	}

	if args := piSkillArgs(nil, workspaceSkills, false); len(args) != 0 {
		t.Fatalf("no toggles must keep defaults: %v", args)
	}
	if args := piSkillArgs([]RuntimeSkillToggle{{Name: "user", Path: userSkill, Enabled: true}}, workspaceSkills, false); len(args) != 0 {
		t.Fatalf("all-enabled toggles must keep discovery: %v", args)
	}
	// Isolated runs never fall back to discovery: the workspace skills stay, the user directories go.
	isolated := piSkillArgs(nil, workspaceSkills, true)
	joined = strings.Join(isolated, " ")
	if !strings.Contains(joined, "--no-skills") {
		t.Fatalf("isolated run must disable discovery: %v", isolated)
	}
	if strings.Count(joined, "--skill") != 1 || !strings.Contains(joined, workspaceSkills) {
		t.Fatalf("isolated run must load the workspace skills: %v", isolated)
	}
}

// TestCodexSkillConfigArg covers Codex's skills.config override string.
func TestCodexSkillConfigArg(t *testing.T) {
	if got := codexSkillConfigArg(nil); got != "" {
		t.Fatalf("no toggles = %q, want empty", got)
	}
	got := codexSkillConfigArg([]RuntimeSkillToggle{
		{Name: "a", Path: "/u/a", Enabled: false},
		{Name: "b", Path: "/u/b/SKILL.md", Enabled: false},
		{Name: "c", Path: "/u/c", Enabled: true},
	})
	if !strings.Contains(got, `{path='/u/a/SKILL.md',enabled=false}`) {
		t.Fatalf("directory path must resolve to SKILL.md: %s", got)
	}
	if !strings.Contains(got, `{path='/u/b/SKILL.md',enabled=false}`) {
		t.Fatalf("explicit SKILL.md path must be kept: %s", got)
	}
	if strings.Contains(got, "/u/c") {
		t.Fatalf("enabled skill must not be disabled: %s", got)
	}
}
