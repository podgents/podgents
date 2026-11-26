// Workspace skill delivery: writes skills bound to an Agent as SKILL.md files
// that each tool discovers natively.
//
// Semantics:
//   - each tool scans its own skills directory in the project; the platform only
//     places SKILL.md in the right location;
//   - the directory name (slug) is the callable name, so the frontmatter name must
//     match the directory name; otherwise the same skill has two names per tool;
//   - slugs are deduplicated within a batch: the second duplicate becomes <slug>-2
//     and does not overwrite the first;
//   - old directories not bound in this run are reclaimed from the manifest, so
//     reusing a working directory leaves no skills from the previous run.
//
// Each tool's native location lives in the tools descriptor table (registry.go);
// this file only writes to disk.
// Confirmed native locations: Codex `.codex/skills`, Claude Code `.claude/skills`,
// Pi `.pi/skills`, Qoder `.qoder/skills`; other tools use the project skills
// directory from their documentation.
package executor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/tools"
)

// skillsDirName is the skill manifest file name: it records the slugs written by
// this layer so a reused directory only reclaims what this layer wrote.
const skillsDirName = ".podgents-skills.json"

// skillsRoot returns the tool's skills root under workDir, or empty if the tool
// has no native skill mechanism.
//
// The directory comes from the tools descriptor table; a new tool only needs its
// skills directory declared there to receive skills.
func skillsRoot(workDir, tool string) string {
	descriptor, ok := tools.Describe(tools.Tool(tool))
	if !ok || len(descriptor.ProjectSkills) == 0 {
		return ""
	}
	return filepath.Join(append([]string{workDir}, descriptor.ProjectSkills...)...)
}

// materializeSkills writes the skills bound to this run into the tool's native
// skills directory.
//
// It returns the number of skills written and the root (empty if unsupported).
// A write failure fails the whole run: if skills bound in config were not
// delivered to the tool, the run did not complete as configured.
//
// If no skills are bound and none were written last time, no directory is
// created, leaving no empty skills root.
func materializeSkills(workDir, tool string, skills []v1.RunSkill) (int, string, error) {
	root := skillsRoot(workDir, tool)
	if root == "" {
		return 0, "", nil
	}
	previous := readSkillManifest(root)
	if len(skills) == 0 && len(previous.Slugs) == 0 {
		return 0, root, nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return 0, root, fmt.Errorf("create skills dir: %w", err)
	}
	slugs := allocateSkillSlugs(skills)
	for index, skill := range skills {
		dir := filepath.Join(root, slugs[index])
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, root, fmt.Errorf("create skill dir %s: %w", slugs[index], err)
		}
		content := renderSkillFile(skill.Content, slugs[index], skill.Name)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
			return 0, root, fmt.Errorf("write skill %s: %w", slugs[index], err)
		}
	}
	if err := pruneStaleSkills(root, previous, slugs); err != nil {
		return 0, root, err
	}
	return len(skills), root, nil
}

// readSkillManifest reads the skill directory manifest from the last write; a
// missing or unreadable file counts as empty.
func readSkillManifest(root string) skillManifest {
	var manifest skillManifest
	data, err := os.ReadFile(filepath.Join(root, skillsDirName))
	if err != nil {
		return manifest
	}
	_ = json.Unmarshal(data, &manifest)
	return manifest
}

// skillManifest is the list of skill directories written by this layer.
type skillManifest struct {
	Slugs []string `json:"slugs"`
}

// pruneStaleSkills removes skill directories written by the previous run that are
// no longer bound.
//
// Only directories in the manifest are deleted: the operator may have placed
// their own content in the skills root, and anything not in the manifest is left
// untouched.
func pruneStaleSkills(root string, previous skillManifest, keep []string) error {
	path := filepath.Join(root, skillsDirName)
	kept := make(map[string]bool, len(keep))
	for _, slug := range keep {
		kept[slug] = true
	}
	for _, slug := range previous.Slugs {
		if kept[slug] || !isSafeSlug(slug) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, slug)); err != nil {
			return fmt.Errorf("remove stale skill %s: %w", slug, err)
		}
	}
	payload, err := json.Marshal(skillManifest{Slugs: keep})
	if err != nil {
		return fmt.Errorf("encode skills manifest: %w", err)
	}
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		return fmt.Errorf("write skills manifest: %w", err)
	}
	return nil
}

// isSafeSlug accepts only directory names of the shape this layer generates so a
// corrupted manifest cannot delete elsewhere.
func isSafeSlug(slug string) bool {
	if slug == "" || slug == "." || slug == ".." || strings.ContainsAny(slug, `/\`) {
		return false
	}
	return slugPattern.MatchString(slug)
}

var (
	nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)
	slugPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// allocateSkillSlugs assigns distinct directory names to a batch of skills,
// preserving input order.
//
// Names alone can collide ("A B" and "A-B" both become a-b), so later duplicates
// get -2, -3, and so on.
func allocateSkillSlugs(skills []v1.RunSkill) []string {
	slugs := make([]string, len(skills))
	taken := make(map[string]bool, len(skills))
	for index, skill := range skills {
		base := sanitizeSkillName(skill.Name)
		slug := base
		for attempt := 2; taken[slug]; attempt++ {
			slug = fmt.Sprintf("%s-%d", base, attempt)
		}
		taken[slug] = true
		slugs[index] = slug
	}
	return slugs
}

// sanitizeSkillName turns a skill name into a slug usable as a directory name.
func sanitizeSkillName(name string) string {
	slug := strings.ToLower(strings.TrimSpace(name))
	slug = nonSlugChars.ReplaceAllString(slug, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "skill"
	}
	return slug
}

// skillFrontmatter is the frontmatter written into SKILL.md.
//
// name must be the on-disk slug (tools derive the callable name from it; a
// mismatch between directory name and name yields two names for one skill).
// description is required by tools: Codex 0.164 rejects a SKILL.md without a
// description with "missing field `description`" and drops the skill, and other
// tools use it for selection.
type skillFrontmatter struct {
	name        string
	description string
	// extra keeps the skill's own remaining frontmatter lines (e.g. allowed-tools,
	// license) so author metadata survives a runtime switch.
	extra []string
}

// renderSkillFile builds the SKILL.md to write: the platform guarantees usable
// frontmatter name/description, and all other keys and the body are preserved
// verbatim.
func renderSkillFile(content, slug, name string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	frontmatter, body := splitFrontmatter(normalized)
	synthesized := skillFrontmatter{name: slug}
	extra := make([]string, 0, 4)
	if frontmatter != "" {
		var parsed map[string]any
		valid := yaml.Unmarshal([]byte(frontmatter), &parsed) == nil
		for _, line := range strings.Split(frontmatter, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			key, value, found := strings.Cut(trimmed, ":")
			key = strings.TrimSpace(key)
			nested := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
			// If the original YAML cannot be parsed, keep only the keys the platform
			// guarantees: broken frontmatter makes tools drop the skill (Codex reports
			// a parse error and skips it).
			if !valid {
				if !nested && found {
					switch strings.ToLower(key) {
					case "description":
						synthesized.description = strings.Trim(strings.TrimSpace(value), `"'`)
					}
				}
				continue
			}
			if !found || key == "" || nested {
				// Nested blocks (e.g. child keys of metadata) are kept with their parent key.
				extra = append(extra, line)
				continue
			}
			switch strings.ToLower(key) {
			case "name":
				// name is rewritten by the platform to the on-disk slug; see the function comment.
			case "description":
				synthesized.description = strings.Trim(strings.TrimSpace(value), `"'`)
			default:
				extra = append(extra, line)
			}
		}
	}
	if synthesized.description == "" {
		synthesized.description = firstParagraph(body, name)
	}
	synthesized.extra = extra
	return buildSkillFile(synthesized, body)
}

// splitFrontmatter splits out the frontmatter and the SKILL.md body; the former
// is empty when there is no valid frontmatter.
func splitFrontmatter(content string) (string, string) {
	trimmed := strings.TrimLeft(content, "\n")
	if !strings.HasPrefix(trimmed, "---\n") {
		return "", strings.TrimSpace(content)
	}
	rest := trimmed[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", strings.TrimSpace(content)
	}
	frontmatter := rest[:end]
	body := rest[end+4:]
	return frontmatter, strings.TrimSpace(strings.TrimPrefix(body, "\n"))
}

// firstParagraph provides a usable one-liner when the description is missing:
// tools require a non-empty description, and the body's first paragraph is closer
// to the author's intent than an invented one.
func firstParagraph(body, fallbackName string) string {
	for _, block := range strings.Split(body, "\n\n") {
		candidate := strings.TrimSpace(block)
		if candidate == "" || strings.HasPrefix(candidate, "#") || strings.HasPrefix(candidate, "```") {
			continue
		}
		candidate = strings.Join(strings.Fields(candidate), " ")
		if candidate == "" {
			continue
		}
		return clampDescription(candidate)
	}
	name := strings.TrimSpace(fallbackName)
	if name == "" {
		name = "工作空间技能"
	}
	return clampDescription(name)
}

// maxSkillDescriptionRunes caps the description written to frontmatter: the
// description indexes skills for tool selection, and an overly long one eats into
// the tool's skill listing budget.
const maxSkillDescriptionRunes = 300

func clampDescription(text string) string {
	runes := []rune(text)
	if len(runes) <= maxSkillDescriptionRunes {
		return text
	}
	return string(runes[:maxSkillDescriptionRunes]) + "…"
}

// buildSkillFile outputs a SKILL.md with name and description.
func buildSkillFile(frontmatter skillFrontmatter, body string) string {
	var builder strings.Builder
	builder.WriteString("---\n")
	builder.WriteString("name: " + yamlScalar(frontmatter.name) + "\n")
	builder.WriteString("description: " + yamlScalar(frontmatter.description) + "\n")
	for _, line := range frontmatter.extra {
		builder.WriteString(line + "\n")
	}
	builder.WriteString("---\n\n")
	builder.WriteString(body)
	builder.WriteString("\n")
	return builder.String()
}

// yamlScalar writes a scalar using JSON quoting rules: it is valid YAML and is not
// broken by colons, quotes, and similar characters.
func yamlScalar(value string) string {
	data, err := json.Marshal(value)
	if err != nil {
		return `"skill"`
	}
	return string(data)
}
