// Multi-source URL resolution and SKILL.md parsing for skill imports and updates.
package skill

import (
	"net/url"
	"path"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Source provider identifiers stored in origin.provider.
const (
	ProviderGitHub   = "github"
	ProviderGitLab   = "gitlab"
	ProviderGitee    = "gitee"
	ProviderSkillsSH = "skills_sh"
	ProviderClawHub  = "clawhub"
	ProviderNPM      = "npm"
	ProviderCustom   = "custom"
)

type resolvedSource struct {
	provider   string
	candidates []string
	npmPkg     string
	origin     map[string]any
	custom     bool
}

func isAllowedRepoHost(host string) bool {
	switch strings.ToLower(host) {
	case "raw.githubusercontent.com", "github.com", "www.github.com",
		"gitlab.com", "www.gitlab.com",
		"gitee.com", "www.gitee.com",
		"skills.sh", "www.skills.sh",
		"clawhub.ai", "www.clawhub.ai",
		"registry.npmjs.org", "www.npmjs.com", "npmjs.com":
		return true
	default:
		return false
	}
}

// repoFetchTarget normalizes an allowed repo URL into a directly fetchable raw URL and builds origin info.
func repoFetchTarget(raw string) (fetchURL string, origin map[string]any, err error) {
	spec, err := resolveSourceTarget(raw, false)
	if err != nil {
		return "", nil, err
	}
	if len(spec.candidates) > 0 {
		return spec.candidates[0], spec.origin, nil
	}
	if spec.npmPkg != "" {
		return "https://registry.npmjs.org/" + spec.npmPkg + "/latest", spec.origin, nil
	}
	return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
}

// resolveSourceTarget normalizes supported repository, registry, or custom HTTPS skill sources.
func resolveSourceTarget(raw string, allowCustom bool) (resolvedSource, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len([]rune(raw)) > maxImportURLRunes {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "url"})
	}
	if strings.HasPrefix(strings.ToLower(raw), "npm:") {
		pkg := strings.TrimSpace(raw[4:])
		if pkg == "" || strings.ContainsAny(pkg, " \t\r\n") {
			return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		return resolvedSource{
			provider: ProviderNPM,
			npmPkg:   pkg,
			origin: map[string]any{
				"kind": SourceRepo, "provider": ProviderNPM, "url": "npm:" + pkg, "package": pkg,
			},
		}, nil
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	host := strings.ToLower(parsed.Host)
	segments := splitPath(parsed.Path)
	if len(segments) == 0 || hasDotDot(segments) {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}

	switch host {
	case "github.com", "www.github.com", "raw.githubusercontent.com":
		fetchURL, origin, err := githubFetchTarget(host, raw, segments)
		if err != nil {
			return resolvedSource{}, err
		}
		origin["provider"] = ProviderGitHub
		return resolvedSource{provider: ProviderGitHub, candidates: []string{fetchURL}, origin: origin}, nil

	case "gitlab.com", "www.gitlab.com":
		return gitlabFetchTarget(raw, segments)

	case "gitee.com", "www.gitee.com":
		return giteeFetchTarget(raw, segments)

	case "skills.sh", "www.skills.sh":
		return skillsSHFetchTarget(raw, segments)

	case "clawhub.ai", "www.clawhub.ai":
		return clawHubFetchTarget(raw, segments)

	case "registry.npmjs.org":
		pkg := npmPackageFromRegistryPath(segments)
		if pkg == "" {
			return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		return resolvedSource{
			provider: ProviderNPM,
			npmPkg:   pkg,
			origin: map[string]any{
				"kind": SourceRepo, "provider": ProviderNPM, "url": raw, "package": pkg,
			},
		}, nil

	case "www.npmjs.com", "npmjs.com":
		if len(segments) < 2 || segments[0] != "package" {
			return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		pkg := segments[1]
		if strings.HasPrefix(segments[1], "@") && len(segments) >= 3 {
			pkg = segments[1] + "/" + segments[2]
		}
		return resolvedSource{
			provider: ProviderNPM,
			npmPkg:   pkg,
			origin: map[string]any{
				"kind": SourceRepo, "provider": ProviderNPM, "url": raw, "package": pkg,
			},
		}, nil

	default:
		if !allowCustom {
			return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_host_unsupported"})
		}
		if !strings.HasSuffix(strings.ToLower(segments[len(segments)-1]), ".md") {
			return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		return resolvedSource{
			provider:   ProviderCustom,
			candidates: []string{raw},
			custom:     true,
			origin: map[string]any{
				"kind": SourceRepo, "provider": ProviderCustom, "url": raw, "custom": true,
				"path": strings.Join(segments, "/"),
			},
		}, nil
	}
}

// parseForgePath extracts owner, repo, ref, and markdown file path from GitHub/Gitee-style URL segments.
func parseForgePath(segments []string) (owner, repo, ref, filePath string, err error) {
	if len(segments) < 2 {
		return "", "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	owner, repo = segments[0], strings.TrimSuffix(segments[1], ".git")
	rest := segments[2:]
	ref, filePath = "HEAD", "SKILL.md"
	switch {
	case len(rest) == 0:
	case (rest[0] == "blob" || rest[0] == "tree" || rest[0] == "raw") && len(rest) >= 3:
		ref = rest[1]
		filePath = strings.Join(rest[2:], "/")
		if rest[0] == "tree" {
			filePath = path.Join(filePath, "SKILL.md")
		}
	default:
		return "", "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	if !strings.HasSuffix(strings.ToLower(filePath), ".md") {
		return "", "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	return owner, repo, ref, filePath, nil
}

func githubFetchTarget(host, raw string, segments []string) (string, map[string]any, error) {
	if host == "raw.githubusercontent.com" {
		if len(segments) < 3 || !strings.HasSuffix(strings.ToLower(segments[len(segments)-1]), ".md") {
			return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		origin := map[string]any{
			"kind": SourceRepo, "url": raw, "ref": segments[2],
			"path": strings.Join(segments[3:], "/"),
		}
		return raw, origin, nil
	}
	owner, repo, ref, filePath, err := parseForgePath(segments)
	if err != nil {
		return "", nil, err
	}
	fetchURL := "https://raw.githubusercontent.com/" + owner + "/" + repo + "/" + ref + "/" + filePath
	origin := map[string]any{"kind": SourceRepo, "url": raw, "ref": ref, "path": filePath}
	return fetchURL, origin, nil
}

func gitlabFetchTarget(raw string, segments []string) (resolvedSource, error) {
	if len(segments) < 2 {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	dashIdx := -1
	for i, seg := range segments {
		if seg == "-" {
			dashIdx = i
			break
		}
	}
	var projectPath string
	ref, filePath := "HEAD", "SKILL.md"
	if dashIdx < 0 {
		projectPath = strings.TrimSuffix(strings.Join(segments, "/"), ".git")
	} else {
		if dashIdx < 2 || len(segments) < dashIdx+4 {
			return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		projectPath = strings.Join(segments[:dashIdx], "/")
		kind := segments[dashIdx+1]
		ref = segments[dashIdx+2]
		filePath = strings.Join(segments[dashIdx+3:], "/")
		switch kind {
		case "blob", "raw":
		case "tree":
			filePath = path.Join(filePath, "SKILL.md")
		default:
			return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
	}
	if !strings.HasSuffix(strings.ToLower(filePath), ".md") {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	fetchURL := "https://gitlab.com/" + projectPath + "/-/raw/" + ref + "/" + filePath
	return resolvedSource{
		provider:   ProviderGitLab,
		candidates: []string{fetchURL},
		origin: map[string]any{
			"kind": SourceRepo, "provider": ProviderGitLab, "url": raw, "ref": ref, "path": filePath,
		},
	}, nil
}

func giteeFetchTarget(raw string, segments []string) (resolvedSource, error) {
	owner, repo, ref, filePath, err := parseForgePath(segments)
	if err != nil {
		return resolvedSource{}, err
	}
	fetchURL := "https://gitee.com/" + owner + "/" + repo + "/raw/" + ref + "/" + filePath
	return resolvedSource{
		provider:   ProviderGitee,
		candidates: []string{fetchURL},
		origin: map[string]any{
			"kind": SourceRepo, "provider": ProviderGitee, "url": raw, "ref": ref, "path": filePath,
		},
	}, nil
}

func skillsSHFetchTarget(raw string, segments []string) (resolvedSource, error) {
	if len(segments) < 2 {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	owner, repo := segments[0], segments[1]
	var candidates []string
	var skillPath string
	if len(segments) == 2 {
		skillPath = "SKILL.md"
		candidates = []string{
			"https://raw.githubusercontent.com/" + owner + "/" + repo + "/HEAD/SKILL.md",
		}
	} else {
		skillName := strings.Join(segments[2:], "/")
		skillPath = "skills/" + skillName + "/SKILL.md"
		candidates = []string{
			"https://raw.githubusercontent.com/" + owner + "/" + repo + "/HEAD/skills/" + skillName + "/SKILL.md",
			"https://raw.githubusercontent.com/" + owner + "/" + repo + "/HEAD/" + skillName + "/SKILL.md",
			"https://raw.githubusercontent.com/" + owner + "/" + repo + "/HEAD/SKILL.md",
		}
	}
	return resolvedSource{
		provider:   ProviderSkillsSH,
		candidates: candidates,
		origin: map[string]any{
			"kind": SourceRepo, "provider": ProviderSkillsSH, "url": raw, "ref": "HEAD", "path": skillPath,
		},
	}, nil
}

func clawHubFetchTarget(raw string, segments []string) (resolvedSource, error) {
	if len(segments) < 1 {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	slug := segments[len(segments)-1]
	if slug == "" {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	return resolvedSource{
		provider: ProviderClawHub,
		candidates: []string{
			"https://clawhub.ai/api/v1/skills/" + url.PathEscape(slug) + "/file?path=SKILL.md",
			"https://clawhub.ai/" + strings.Join(segments, "/") + "/SKILL.md",
		},
		origin: map[string]any{
			"kind": SourceRepo, "provider": ProviderClawHub, "url": raw, "path": slug + "/SKILL.md",
		},
	}, nil
}

func npmPackageFromRegistryPath(segments []string) string {
	if len(segments) == 1 {
		return segments[0]
	}
	if len(segments) >= 2 && strings.HasPrefix(segments[0], "@") {
		return segments[0] + "/" + segments[1]
	}
	return ""
}
