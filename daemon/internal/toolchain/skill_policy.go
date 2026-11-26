// Runtime skill toggles: express an Agent's runtime skill switches through each tool's own mechanism.
//
// Workspace skills are written by the executor as SKILL.md under the project directory and
// discovered natively by each tool; only user-level/tool-provided skills are handled here:
//
//   - Codex: `-c skills.config=[{path="…/SKILL.md",enabled=false}]` disables a single entry by SKILL.md path.
//     It only takes effect when path points at SKILL.md; a directory path does nothing.
//   - Claude Code: skillOverrides[name]=off via `--settings <file>`, plus permissions.deny for
//     Skill(name) (plugin skills ignore skillOverrides).
//   - Pi: a disabled entry adds `--no-skills` (discovered and configured skills off) plus explicit
//     `--skill <path>` for the enabled entries and for the workspace skill directory.
package toolchain

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// runtimeSkillEnabledPaths returns the runtime skill paths to load explicitly for this run.
func runtimeSkillEnabledPaths(toggles []RuntimeSkillToggle) []string {
	paths := make([]string, 0, len(toggles))
	for _, toggle := range toggles {
		path := strings.TrimSpace(toggle.Path)
		if !toggle.Enabled || path == "" {
			continue
		}
		paths = append(paths, path)
	}
	return paths
}

// skillSKILLMD returns a skill's SKILL.md path; Codex's config selector accepts file paths only.
func skillSKILLMD(path string) string {
	path = filepath.Clean(strings.TrimSpace(path))
	if strings.EqualFold(filepath.Base(path), "SKILL.md") {
		return path
	}
	return filepath.Join(path, "SKILL.md")
}

// codexSkillConfigArg builds Codex's skills.config override, containing only disabled skills.
//
// It uses the CLI -c override rather than editing the user's ~/.codex/config.toml, so the
// override expires when the run ends and leaves the operator's local skill config untouched.
func codexSkillConfigArg(toggles []RuntimeSkillToggle) string {
	disabled := make([]RuntimeSkillToggle, 0, len(toggles))
	for _, toggle := range toggles {
		if toggle.Enabled || strings.TrimSpace(toggle.Path) == "" {
			continue
		}
		disabled = append(disabled, toggle)
	}
	if len(disabled) == 0 {
		return ""
	}
	entries := make([]string, 0, len(disabled))
	for _, toggle := range disabled {
		entries = append(entries, "{path="+tomlString(skillSKILLMD(toggle.Path))+",enabled=false}")
	}
	return "skills.config=[" + strings.Join(entries, ",") + "]"
}

// claudeSkillSettings holds Claude Code's runtime skill toggle config.
//
// skillOverrides hides skills entirely; permissions.deny is the enforcement path for plugin skills.
type claudeSkillSettings struct {
	SkillOverrides map[string]string `json:"skillOverrides"`
	Permissions    struct {
		Deny []string `json:"deny"`
	} `json:"permissions"`
}

// writeClaudeSkillSettings writes a private Claude settings file for this run; no file is written when nothing is disabled.
func writeClaudeSkillSettings(dir, runID string, toggles []RuntimeSkillToggle, skillsDir string) (string, func(), error) {
	disabled := make([]RuntimeSkillToggle, 0, len(toggles))
	for _, toggle := range toggles {
		if toggle.Enabled {
			continue
		}
		if workspaceSkillName(toggle, skillsDir) {
			// A workspace skill with the same name would be hidden too; workspace skills are
			// bound by the Agent config and must not disappear because a runtime skill was disabled.
			continue
		}
		disabled = append(disabled, toggle)
	}
	if len(disabled) == 0 {
		return "", func() {}, nil
	}
	if strings.TrimSpace(dir) == "" {
		return "", nil, fmt.Errorf("claude skill settings: daemon mcp directory is not configured")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("claude skill settings: create directory: %w", err)
	}
	payload := claudeSkillSettings{SkillOverrides: map[string]string{}}
	for _, toggle := range disabled {
		name := strings.TrimSpace(toggle.Name)
		if name == "" {
			name = filepath.Base(filepath.Clean(toggle.Path))
		}
		if name == "" || name == "." || name == string(filepath.Separator) {
			continue
		}
		payload.SkillOverrides[name] = "off"
		payload.Permissions.Deny = append(payload.Permissions.Deny, "Skill("+name+")")
	}
	if len(payload.SkillOverrides) == 0 {
		return "", func() {}, nil
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", nil, fmt.Errorf("claude skill settings: encode: %w", err)
	}
	path := filepath.Join(dir, "claude-skills-"+runID+".json")
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", nil, fmt.Errorf("claude skill settings: write: %w", err)
	}
	return path, func() { _ = os.Remove(path) }, nil
}

// workspaceSkillName reports whether a disabled runtime skill shares a name with a workspace skill.
// Workspace skill directories are already on disk, so comparing directory names is enough.
func workspaceSkillName(toggle RuntimeSkillToggle, skillsDir string) bool {
	name := strings.TrimSpace(toggle.Name)
	if name == "" || strings.TrimSpace(skillsDir) == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(skillsDir, name))
	return err == nil && info.IsDir()
}

// piSkillArgs builds Pi's skill arguments.
//
// `--no-skills` turns off discovered and configured skills; it is added when the Agent disabled
// one, and whenever the run must ignore user-level skill directories. The enabled entries and
// the workspace skills are then passed back explicitly so the restriction does not also hide
// the Skills the Agent was configured with.
func piSkillArgs(toggles []RuntimeSkillToggle, skillsDir string, noUserSkills bool) []string {
	disabled := noUserSkills
	for _, toggle := range toggles {
		if !toggle.Enabled {
			disabled = true
			break
		}
	}
	if !disabled {
		return nil
	}
	paths := append(runtimeSkillEnabledPaths(toggles), strings.TrimSpace(skillsDir))
	return append([]string{"--no-skills"}, piExplicitSkillArgs(paths)...)
}

// piExplicitSkillArgs turns skill directories into --skill arguments. A root directory is
// expanded into the skills it contains, so loading never depends on recursive discovery.
func piExplicitSkillArgs(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths)*2)
	for _, raw := range paths {
		for _, dir := range skillDirectories(raw) {
			if seen[dir] {
				continue
			}
			seen[dir] = true
			out = append(out, "--skill", dir)
		}
	}
	return out
}

func skillDirectories(raw string) []string {
	path := filepath.Clean(strings.TrimSpace(raw))
	if path == "" || path == "." {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return nil
	}
	if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err == nil {
		return []string{path}
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(path, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err == nil {
			out = append(out, dir)
		}
	}
	return out
}
