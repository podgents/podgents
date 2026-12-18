package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
)

func splitPath(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func hasDotDot(segments []string) bool {
	for _, segment := range segments {
		if segment == ".." || segment == "." {
			return true
		}
	}
	return false
}

// originNameHint returns the package directory name from the URL as the name fallback when frontmatter is absent.
func originNameHint(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	segments := splitPath(parsed.Path)
	for i := len(segments) - 1; i >= 0; i-- {
		if strings.HasSuffix(strings.ToLower(segments[i]), ".md") {
			continue
		}
		if i > 0 && (segments[i-1] == "tree" || segments[i-1] == "blob") {
			continue
		}
		if segments[i] == "tree" || segments[i] == "blob" || segments[i] == "raw" {
			continue
		}
		return segments[i]
	}
	if len(segments) >= 2 {
		return strings.TrimSuffix(segments[1], ".git")
	}
	return ""
}

// contentHash computes the canonical sha256 digest of trimmed skill content.
func contentHash(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	return hex.EncodeToString(sum[:])
}

// parseSkillFile reads SKILL.md: frontmatter supplies name and description, the body becomes the content.
func parseSkillFile(body []byte, nameHint string) (name, description, content string) {
	name, description, _, content = parseSkillFileDetailed(body, nameHint)
	return name, description, content
}

// parseSkillFileDetailed extracts name, description, version, and body from SKILL.md.
func parseSkillFileDetailed(body []byte, nameHint string) (name, description, version, content string) {
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	trimmed := strings.TrimSpace(text)
	front := map[string]string{}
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
				if key == "name" || key == "description" || key == "version" {
					if front[key] == "" {
						front[key] = value
					}
				}
			}
			rest := trimmed[4+end+4:]
			trimmed = strings.TrimSpace(strings.TrimPrefix(rest, "---"))
		}
	}
	name = strings.TrimSpace(front["name"])
	if name == "" {
		name = strings.TrimSpace(nameHint)
	}
	if name == "" {
		name = "imported-skill"
	}
	description = strings.TrimSpace(front["description"])
	version = strings.TrimSpace(front["version"])
	content = strings.TrimSpace(trimmed)
	return name, description, version, content
}
