// Multi-source resolution and safe fetching for skill imports and updates.
package skill

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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

var customHTTPClient = &http.Client{
	Timeout: repoFetchTimeout,
	Transport: &http.Transport{
		DialContext: safeDialContext,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRepoRedirects {
			return errors.New("too many redirects")
		}
		if _, err := validateCustomFetchURL(req.URL.String()); err != nil {
			return err
		}
		return nil
	},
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

func validateCustomFetchURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "https" {
		return nil, errors.New("non-https url is not allowed")
	}
	if parsed.User != nil {
		return nil, errors.New("url userinfo is not allowed")
	}
	if parsed.Host == "" {
		return nil, errors.New("empty host")
	}
	return parsed, nil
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
		pkg := strings.Join(segments[1:], "/")
		if strings.HasPrefix(segments[1], "@") && len(segments) >= 3 {
			pkg = segments[1] + "/" + segments[2]
		} else {
			pkg = segments[1]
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
	if len(segments) < 2 {
		return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	owner, repo := segments[0], strings.TrimSuffix(segments[1], ".git")
	rest := segments[2:]
	ref, filePath := "HEAD", "SKILL.md"
	switch {
	case len(rest) == 0:
	case (rest[0] == "blob" || rest[0] == "tree" || rest[0] == "raw") && len(rest) >= 3:
		ref = rest[1]
		filePath = strings.Join(rest[2:], "/")
		if rest[0] == "tree" {
			filePath = path.Join(filePath, "SKILL.md")
		}
	default:
		return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	if !strings.HasSuffix(strings.ToLower(filePath), ".md") {
		return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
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
		projectPath = strings.Join(segments, "/")
		projectPath = strings.TrimSuffix(projectPath, ".git")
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
	if len(segments) < 2 {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	owner, repo := segments[0], strings.TrimSuffix(segments[1], ".git")
	rest := segments[2:]
	ref, filePath := "HEAD", "SKILL.md"
	switch {
	case len(rest) == 0:
	case (rest[0] == "blob" || rest[0] == "tree" || rest[0] == "raw") && len(rest) >= 3:
		ref = rest[1]
		filePath = strings.Join(rest[2:], "/")
		if rest[0] == "tree" {
			filePath = path.Join(filePath, "SKILL.md")
		}
	default:
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	if !strings.HasSuffix(strings.ToLower(filePath), ".md") {
		return resolvedSource{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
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

func (s *Service) importFromSource(ctx context.Context, rawURL string, allowCustom bool) (importContent, error) {
	spec, err := resolveSourceTarget(rawURL, allowCustom)
	if err != nil {
		return importContent{}, err
	}
	var body []byte
	var upstreamVersion string
	if spec.npmPkg != "" && s.fetcher == nil {
		body, upstreamVersion, err = fetchNPMSkill(ctx, spec.npmPkg)
	} else {
		body, err = s.fetchCandidates(ctx, spec.candidates, spec.custom)
	}
	if err != nil {
		return importContent{}, err
	}
	name, description, parsedVersion, content := parseSkillFileDetailed(body, originNameHint(rawURL))
	if content == "" {
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
	}
	if upstreamVersion == "" {
		upstreamVersion = parsedVersion
	}
	return importContent{
		write:           Write{Name: name, Description: description, Content: content},
		origin:          spec.origin,
		upstreamVersion: upstreamVersion,
	}, nil
}

func (s *Service) fetchCandidates(ctx context.Context, candidates []string, allowCustom bool) ([]byte, error) {
	var lastErr error
	for _, target := range candidates {
		body, err := s.fetchWithPolicy(ctx, target, allowCustom)
		if err == nil {
			return body, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
}

func (s *Service) fetchWithPolicy(ctx context.Context, rawURL string, allowCustom bool) ([]byte, error) {
	fetcher := s.fetcher
	if fetcher == nil {
		if allowCustom {
			fetcher = customFetch
		} else {
			fetcher = defaultFetch
		}
	}
	body, err := fetcher(ctx, rawURL)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	if len(body) > maxImportBytes {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_too_large"})
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
	}
	return body, nil
}

func customFetch(ctx context.Context, rawURL string) ([]byte, error) {
	return fetchURLWithClient(ctx, customHTTPClient, validateCustomFetchURL, rawURL)
}

func fetchURLWithClient(ctx context.Context, client *http.Client, validate func(string) (*url.URL, error), rawURL string) ([]byte, error) {
	parsed, err := validate(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/plain, text/markdown, application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %d", rawURL, resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxImportBytes+1)
	return io.ReadAll(limited)
}

func fetchNPMSkill(ctx context.Context, pkg string) ([]byte, string, error) {
	segments := strings.Split(pkg, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	metaURL := "https://registry.npmjs.org/" + strings.Join(segments, "/") + "/latest"
	metaBytes, err := defaultFetch(ctx, metaURL)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	var meta struct {
		Version string `json:"version"`
		Dist    struct {
			Tarball string `json:"tarball"`
		} `json:"dist"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil || strings.TrimSpace(meta.Dist.Tarball) == "" {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	tarURL, err := validateFetchURL(meta.Dist.Tarball)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_host_unsupported"})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tarURL.String(), nil)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	resp, err := defaultHTTPClient.Do(req)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	tarBytes, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	gz, err := gzip.NewReader(bytes.NewReader(tarBytes))
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	var fallback []byte
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if clean == "package/SKILL.md" {
			data, err := io.ReadAll(io.LimitReader(tr, maxImportBytes+1))
			if err != nil {
				return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
			}
			if len(data) > maxImportBytes {
				return nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_too_large"})
			}
			return data, strings.TrimSpace(meta.Version), nil
		}
		if strings.HasSuffix(clean, "/SKILL.md") && fallback == nil {
			data, err := io.ReadAll(io.LimitReader(tr, maxImportBytes+1))
			if err == nil && len(data) <= maxImportBytes {
				fallback = data
			}
		}
	}
	if len(fallback) > 0 {
		return fallback, strings.TrimSpace(meta.Version), nil
	}
	return nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
}

// contentHash computes the canonical sha256 digest of trimmed skill content.
func contentHash(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	return hex.EncodeToString(sum[:])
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
