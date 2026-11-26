// Runtime skill discovery: reads SKILL.md under each tool's user-level skill directories.
//
// Boundaries:
//   - Reads each tool's own user directory (Claude Code's ~/.claude/skills, Pi's
//     ~/.pi/agent/skills, Codex's ~/.codex/skills) and, for installed tools, the shared
//     Agent Skills directory ~/.agents/skills; project directories, caches and plugin
//     bundles are not scanned, so project-private content is never reported as a
//     machine-level skill.
//   - A skill found in a tool's own directory wins over a same-named skill in the shared
//     library, matching how the runtimes resolve name collisions.
//   - Codex's skill directory follows CODEX_HOME; here it defaults to ~/.codex. Runtime skill
//     delivery does not use this path (the executor writes .codex/skills under the project
//     directory and the tool discovers it itself).
//   - Only the SKILL.md body is read; an oversized skill or a count over the limit is skipped
//     while the rest stay available, never blocking the heartbeat.
package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RuntimeSkill is a runtime skill reported by the machine. Content is reported only when it changes; the control plane merges by Hash.
type RuntimeSkill struct {
	Tool        Tool   `json:"tool"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
	Hash        string `json:"hash"`
	Content     string `json:"content,omitempty"`
}

const (
	// MaxRuntimeSkills is the per-probe skill cap. The shared library is listed once per
	// installed tool, so the limit must cover many tools without dropping a whole runtime.
	MaxRuntimeSkills = 1000
	// MaxRuntimeSkillBytes matches the workspace skill content limit (20000 characters).
	MaxRuntimeSkillBytes = 20000
	// maxSkillFileBytes is the read limit for a single SKILL.md; larger skills are skipped to avoid abnormal files.
	maxSkillFileBytes = 1 << 20
	maxSkillNameRunes = 80
	maxSkillDescRunes = 500
	maxSkillDirDepth  = 4
)

// SkillRoots returns each tool's user-level skill root directories in lookup order:
// the tool's own directory first, then the shared Agent Skills library for installed
// tools, which is available to every runtime that follows the convention.
func SkillRoots(home string, installed map[Tool]bool) map[Tool][]string {
	if strings.TrimSpace(home) == "" {
		return map[Tool][]string{}
	}
	shared := filepath.Join(home, ".agents", "skills")
	roots := make(map[Tool][]string, len(descriptors))
	for _, descriptor := range descriptors {
		if len(descriptor.UserSkills) == 0 {
			continue
		}
		roots[descriptor.Tool] = []string{filepath.Join(append([]string{home}, descriptor.UserSkills...)...)}
		if installed[descriptor.Tool] {
			roots[descriptor.Tool] = append(roots[descriptor.Tool], shared)
		}
	}
	return roots
}

// DiscoverSkills scans skills under the given roots (each subdirectory holds one SKILL.md,
// descending up to maxSkillDirDepth when skills are organized in nested categories).
//
// A failed read, an over-limit size or empty content only skips that entry: runtime skills are
// the tools' own assets, so the platform does not report an error.
func DiscoverSkills(roots map[Tool][]string) []RuntimeSkill {
	toolsOrder := All()
	out := make([]RuntimeSkill, 0, MaxRuntimeSkills)
	for _, tool := range toolsOrder {
		names := make(map[string]bool)
		visited := make(map[string]bool)
		for _, root := range roots[tool] {
			scanSkillDirectory(tool, root, 0, names, visited, &out)
			if len(out) >= MaxRuntimeSkills {
				return sortSkills(out)
			}
		}
	}
	return sortSkills(out)
}

func scanSkillDirectory(tool Tool, currentDir string, depth int, names, visited map[string]bool, out *[]RuntimeSkill) {
	if depth >= maxSkillDirDepth || len(*out) >= MaxRuntimeSkills {
		return
	}
	entries, err := os.ReadDir(currentDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if len(*out) >= MaxRuntimeSkills {
			return
		}
		dir := filepath.Join(currentDir, entry.Name())
		// Users often symlink skill directories to their own library (e.g.
		// ~/.config/magpie/library/skills/<name>); DirEntry.IsDir() does not follow
		// symlinks, so Stat resolves the real type and dangling links are skipped.
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		realKey := dir
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			realKey = resolved
		}
		if visited[realKey] {
			continue
		}
		visited[realKey] = true
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err == nil {
			skill, ok := readRuntimeSkill(tool, dir)
			if !ok || names[skill.Name] {
				continue
			}
			names[skill.Name] = true
			*out = append(*out, skill)
			continue
		}
		scanSkillDirectory(tool, dir, depth+1, names, visited, out)
	}
}

func sortSkills(items []RuntimeSkill) []RuntimeSkill {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Tool != items[j].Tool {
			return items[i].Tool < items[j].Tool
		}
		return items[i].Path < items[j].Path
	})
	return items
}

func readRuntimeSkill(tool Tool, dir string) (RuntimeSkill, bool) {
	file := filepath.Join(dir, "SKILL.md")
	info, err := os.Stat(file)
	if err != nil || info.IsDir() || info.Size() > maxSkillFileBytes {
		return RuntimeSkill{}, false
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return RuntimeSkill{}, false
	}
	name, description, body := parseSkillFrontmatter(string(data), filepath.Base(dir))
	body = strings.TrimSpace(body)
	if body == "" {
		return RuntimeSkill{}, false
	}
	sum := sha256.Sum256([]byte(body))
	skill := RuntimeSkill{
		Tool: tool, Name: clampRunes(name, maxSkillNameRunes),
		Description: clampRunes(description, maxSkillDescRunes),
		Path:        dir, Hash: hex.EncodeToString(sum[:]),
	}
	// Discovery reports metadata only: a body over the import limit is omitted (import
	// reports it as unavailable), but the skill stays in the list.
	if len(body) <= MaxRuntimeSkillBytes {
		skill.Content = body
	}
	return skill, true
}

// parseSkillFrontmatter reads name/description; incomplete frontmatter is treated as absent.
func parseSkillFrontmatter(text, fallbackName string) (name, description, body string) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	trimmed := strings.TrimSpace(normalized)
	body = trimmed
	if strings.HasPrefix(trimmed, "---\n") {
		if end := strings.Index(trimmed[4:], "\n---"); end >= 0 {
			block := trimmed[4 : 4+end]
			for _, line := range strings.Split(block, "\n") {
				key, value, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				key = strings.ToLower(strings.TrimSpace(key))
				value = strings.Trim(strings.TrimSpace(value), `"'`)
				switch key {
				case "name":
					name = value
				case "description":
					description = value
				}
			}
			body = strings.TrimSpace(strings.TrimPrefix(trimmed[4+end+4:], "---"))
		}
	}
	if strings.TrimSpace(name) == "" {
		name = fallbackName
	}
	return strings.TrimSpace(name), strings.TrimSpace(description), body
}

func clampRunes(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
