package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GitBranchInfo describes a remote branch discovered from the app's Git repository.
type GitBranchInfo struct {
	Name      string `json:"name"`
	CommitSHA string `json:"commit_sha"`
	IsTrunk   bool   `json:"is_trunk"`
}

// GitCommitInfo describes a commit fetched from the repository hosting API.
type GitCommitInfo struct {
	SHA        string     `json:"sha"`
	ShortSHA   string     `json:"short_sha"`
	Title      string     `json:"title"`
	Author     string     `json:"author"`
	AuthoredAt *time.Time `json:"authored_at,omitempty"`
}

// GitCommitsResult is the response for listing commits on a branch.
type GitCommitsResult struct {
	Branch       string          `json:"branch"`
	APISupported bool            `json:"api_supported"`
	Commits      []GitCommitInfo `json:"commits"`
}

// GitCompareInfo reports how many commits head is ahead of base.
type GitCompareInfo struct {
	Base         string `json:"base"`
	Head         string `json:"head"`
	AheadBy      *int   `json:"ahead_by,omitempty"`
	BehindBy     *int   `json:"behind_by,omitempty"`
	APISupported bool   `json:"api_supported"`
}

// ListGitBranches lists remote branches for a Git-sourced app via `git ls-remote --heads`.
func (s *Service) ListGitBranches(ctx context.Context, workspaceID, appID string) ([]GitBranchInfo, error) {
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return nil, err
	}
	if item.Source != "git" || item.Git == nil {
		return nil, errInvalid("source", "not_git_app")
	}
	gitAuth, err := s.loadGitAuth(ctx, workspaceID, item.Git)
	if err != nil {
		return nil, errUnavailable(err.Error())
	}

	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Terminate options with `--` so a repository address starting with a dash is never parsed as a flag.
	cmd := exec.CommandContext(callCtx, "git", "ls-remote", "--heads", "--", item.Git.Repository)
	env, cleanup, err := buildAskpassEnv(gitAuth)
	if err != nil {
		return nil, errUnavailable("git_auth_setup_failed")
	}
	defer cleanup()
	cmd.Env = append(os.Environ(), env...)

	out, err := cmd.Output()
	if err != nil {
		return nil, errUnavailable("git_ls_remote_failed")
	}

	trunk := strings.TrimSpace(firstNonEmptyStr(item.TrunkBranch, item.Git.Branch))
	branches := make([]GitBranchInfo, 0)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 || !strings.HasPrefix(fields[1], "refs/heads/") {
			continue
		}
		name := strings.TrimPrefix(fields[1], "refs/heads/")
		branches = append(branches, GitBranchInfo{
			Name:      name,
			CommitSHA: strings.ToLower(strings.TrimSpace(fields[0])),
			IsTrunk:   name == trunk,
		})
	}
	sort.Slice(branches, func(i, j int) bool {
		if branches[i].IsTrunk != branches[j].IsTrunk {
			return branches[i].IsTrunk
		}
		return branches[i].Name < branches[j].Name
	})
	return branches, nil
}

// ListGitCommits fetches recent commits on a branch from GitHub or GitLab hosting APIs.
// When the repository host has no supported API, it returns APISupported=false without error.
func (s *Service) ListGitCommits(ctx context.Context, workspaceID, appID, branch string, limit int) (GitCommitsResult, error) {
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return GitCommitsResult{}, err
	}
	if item.Source != "git" || item.Git == nil {
		return GitCommitsResult{}, errInvalid("source", "not_git_app")
	}
	branch = strings.TrimSpace(firstNonEmptyStr(branch, item.TrunkBranch, item.Git.Branch))
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	result := GitCommitsResult{Branch: branch, Commits: []GitCommitInfo{}}
	scheme, host, repoPath, ok := parseGitRepoURL(item.Git.Repository)
	if !ok {
		return result, nil
	}
	token := s.gitToken(ctx, workspaceID, item.Git)

	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if isGitHubHost(host) {
		if commits, supported := fetchGitHubCommits(callCtx, scheme, host, repoPath, branch, limit, token); supported {
			result.APISupported = true
			result.Commits = commits
		}
		return result, nil
	}
	if commits, supported := fetchGitLabCommits(callCtx, scheme, host, repoPath, branch, limit, token); supported {
		result.APISupported = true
		result.Commits = commits
	}
	return result, nil
}

// CompareGitBranches compares base and head via GitHub or GitLab compare APIs when available.
func (s *Service) CompareGitBranches(ctx context.Context, workspaceID, appID, base, head string) (GitCompareInfo, error) {
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return GitCompareInfo{}, err
	}
	if item.Source != "git" || item.Git == nil {
		return GitCompareInfo{}, errInvalid("source", "not_git_app")
	}
	base = strings.TrimSpace(firstNonEmptyStr(base, item.TrunkBranch))
	head = strings.TrimSpace(head)
	if head == "" {
		return GitCompareInfo{}, errInvalid("head", "required")
	}
	out := GitCompareInfo{Base: base, Head: head}
	scheme, host, repoPath, ok := parseGitRepoURL(item.Git.Repository)
	if !ok {
		return out, nil
	}
	token := s.gitToken(ctx, workspaceID, item.Git)

	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if isGitHubHost(host) {
		if ahead, behind, ok := compareGitHub(callCtx, scheme, host, repoPath, base, head, token); ok {
			out.APISupported = true
			out.AheadBy = &ahead
			out.BehindBy = &behind
		}
		return out, nil
	}
	if ahead, ok := compareGitLab(callCtx, scheme, host, repoPath, base, head, token); ok {
		out.APISupported = true
		out.AheadBy = &ahead
	}
	return out, nil
}

func (s *Service) gitToken(ctx context.Context, workspaceID string, git *GitSource) string {
	gitAuth, _ := s.loadGitAuth(ctx, workspaceID, git)
	if gitAuth == nil {
		return ""
	}
	return gitAuth.Password
}

func (s *Service) loadGitAuth(ctx context.Context, workspaceID string, git *GitSource) (*BuildAuth, error) {
	if git == nil || git.ConnectionID == "" {
		return nil, nil
	}
	gitAuth, _, err := s.loadConnectionAuth(ctx, s.pool, workspaceID, git.ConnectionID, "git", "git")
	return gitAuth, err
}

func buildAskpassEnv(auth *BuildAuth) ([]string, func(), error) {
	baseEnv := []string{"GIT_TERMINAL_PROMPT=0"}
	if auth == nil || auth.Password == "" {
		return baseEnv, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "podgents-git-askpass-*")
	if err != nil {
		return nil, func() {}, err
	}
	scriptPath := filepath.Join(dir, "askpass.sh")
	script := "#!/bin/sh\ncase \"$1\" in\n  *Username*) printf '%s\\n' \"$PODGENTS_GIT_USERNAME\" ;;\n  *) printf '%s\\n' \"$PODGENTS_GIT_PASSWORD\" ;;\nesac\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, func() {}, err
	}
	username := firstNonEmptyStr(auth.Username, defaultTokenUsername(auth.Host))
	env := append(baseEnv,
		"GIT_ASKPASS="+scriptPath,
		"PODGENTS_GIT_USERNAME="+username,
		"PODGENTS_GIT_PASSWORD="+auth.Password,
	)
	return env, func() { _ = os.RemoveAll(dir) }, nil
}

// parseGitRepoURL extracts HTTP scheme, host, and owner/repo path from HTTP(S) or SSH Git URLs.
func parseGitRepoURL(raw string) (string, string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", false
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "ssh://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", "", "", false
		}
		path := strings.TrimPrefix(strings.TrimSuffix(u.Path, ".git"), "/")
		if path == "" || !strings.Contains(path, "/") {
			return "", "", "", false
		}
		scheme := "https"
		if strings.EqualFold(u.Scheme, "http") {
			scheme = "http"
		}
		return scheme, strings.ToLower(u.Host), path, true
	}
	if at := strings.IndexByte(raw, '@'); at >= 0 {
		rest := raw[at+1:]
		if colon := strings.IndexByte(rest, ':'); colon > 0 {
			host := strings.ToLower(rest[:colon])
			path := strings.TrimPrefix(strings.TrimSuffix(rest[colon+1:], ".git"), "/")
			if path != "" && strings.Contains(path, "/") {
				return "https", host, path, true
			}
		}
	}
	return "", "", "", false
}

func isGitHubHost(host string) bool {
	return host == "github.com" || strings.HasSuffix(host, ".github.com")
}

func gitHubAPIBase(scheme, host string) string {
	if host == "github.com" {
		return "https://api.github.com"
	}
	if scheme == "" {
		scheme = "https"
	}
	return scheme + "://" + host + "/api/v3"
}

func fetchGitAPIJSON(ctx context.Context, endpoint string, headers map[string]string, maxBytes int64, dst any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBytes)).Decode(dst) == nil
}

func gitHubHeaders(token string) map[string]string {
	headers := map[string]string{"Accept": "application/vnd.github+json"}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	return headers
}

func fetchGitHubCommits(ctx context.Context, scheme, host, repoPath, branch string, limit int, token string) ([]GitCommitInfo, bool) {
	endpoint := fmt.Sprintf("%s/repos/%s/commits?sha=%s&per_page=%d",
		gitHubAPIBase(scheme, host), repoPath, url.QueryEscape(branch), limit)
	var payload []struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
				Date string `json:"date"`
			} `json:"author"`
		} `json:"commit"`
	}
	if !fetchGitAPIJSON(ctx, endpoint, gitHubHeaders(token), 2<<20, &payload) {
		return nil, false
	}
	out := make([]GitCommitInfo, 0, len(payload))
	for _, entry := range payload {
		info := GitCommitInfo{
			SHA:      entry.SHA,
			ShortSHA: shortSHA(entry.SHA),
			Title:    firstLine(entry.Commit.Message),
			Author:   entry.Commit.Author.Name,
		}
		if parsed, err := time.Parse(time.RFC3339, entry.Commit.Author.Date); err == nil {
			utc := parsed.UTC()
			info.AuthoredAt = &utc
		}
		out = append(out, info)
	}
	return out, true
}

func fetchGitLabCommits(ctx context.Context, scheme, host, repoPath, branch string, limit int, token string) ([]GitCommitInfo, bool) {
	if scheme == "" {
		scheme = "https"
	}
	endpoint := fmt.Sprintf("%s://%s/api/v4/projects/%s/repository/commits?ref_name=%s&per_page=%d",
		scheme, host, url.PathEscape(repoPath), url.QueryEscape(branch), limit)
	var payload []struct {
		ID           string `json:"id"`
		ShortID      string `json:"short_id"`
		Title        string `json:"title"`
		AuthorName   string `json:"author_name"`
		AuthoredDate string `json:"authored_date"`
	}
	if !fetchGitAPIJSON(ctx, endpoint, map[string]string{"PRIVATE-TOKEN": token}, 2<<20, &payload) {
		return nil, false
	}
	out := make([]GitCommitInfo, 0, len(payload))
	for _, entry := range payload {
		info := GitCommitInfo{
			SHA:      entry.ID,
			ShortSHA: firstNonEmptyStr(entry.ShortID, shortSHA(entry.ID)),
			Title:    entry.Title,
			Author:   entry.AuthorName,
		}
		if parsed, err := time.Parse(time.RFC3339, entry.AuthoredDate); err == nil {
			utc := parsed.UTC()
			info.AuthoredAt = &utc
		}
		out = append(out, info)
	}
	return out, true
}

func compareGitHub(ctx context.Context, scheme, host, repoPath, base, head, token string) (int, int, bool) {
	endpoint := fmt.Sprintf("%s/repos/%s/compare/%s...%s",
		gitHubAPIBase(scheme, host), repoPath, url.PathEscape(base), url.PathEscape(head))
	var payload struct {
		AheadBy  int `json:"ahead_by"`
		BehindBy int `json:"behind_by"`
	}
	if !fetchGitAPIJSON(ctx, endpoint, gitHubHeaders(token), 1<<20, &payload) {
		return 0, 0, false
	}
	return payload.AheadBy, payload.BehindBy, true
}

func compareGitLab(ctx context.Context, scheme, host, repoPath, base, head, token string) (int, bool) {
	if scheme == "" {
		scheme = "https"
	}
	endpoint := fmt.Sprintf("%s://%s/api/v4/projects/%s/repository/compare?from=%s&to=%s",
		scheme, host, url.PathEscape(repoPath), url.QueryEscape(base), url.QueryEscape(head))
	var payload struct {
		Commits []json.RawMessage `json:"commits"`
	}
	if !fetchGitAPIJSON(ctx, endpoint, map[string]string{"PRIVATE-TOKEN": token}, 2<<20, &payload) {
		return 0, false
	}
	return len(payload.Commits), true
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if idx := strings.IndexAny(text, "\r\n"); idx >= 0 {
		return strings.TrimSpace(text[:idx])
	}
	return text
}
