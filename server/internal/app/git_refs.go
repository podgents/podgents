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

	// `--` terminates options: a repository address that starts with a dash is never parsed as a git flag.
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

	trunk := strings.TrimSpace(item.TrunkBranch)
	if trunk == "" {
		trunk = strings.TrimSpace(item.Git.Branch)
	}
	branches := make([]GitBranchInfo, 0)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sha := strings.ToLower(strings.TrimSpace(fields[0]))
		ref := strings.TrimSpace(fields[1])
		if !strings.HasPrefix(ref, "refs/heads/") {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/heads/")
		branches = append(branches, GitBranchInfo{
			Name:      name,
			CommitSHA: sha,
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
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = item.TrunkBranch
		if branch == "" {
			branch = item.Git.Branch
		}
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	result := GitCommitsResult{Branch: branch, Commits: []GitCommitInfo{}}
	scheme, host, repoPath, ok := parseGitRepoURL(item.Git.Repository)
	if !ok {
		return result, nil
	}
	gitAuth, _ := s.loadGitAuth(ctx, workspaceID, item.Git)
	token := ""
	if gitAuth != nil {
		token = gitAuth.Password
	}

	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if isGitHubHost(host) {
		commits, supported := fetchGitHubCommits(callCtx, scheme, host, repoPath, branch, limit, token)
		result.APISupported = supported
		if supported {
			result.Commits = commits
		}
		return result, nil
	}
	if commits, supported := fetchGitLabCommits(callCtx, scheme, host, repoPath, branch, limit, token); supported {
		result.APISupported = true
		result.Commits = commits
		return result, nil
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
	base = strings.TrimSpace(base)
	if base == "" {
		base = item.TrunkBranch
	}
	head = strings.TrimSpace(head)
	if head == "" {
		return GitCompareInfo{}, errInvalid("head", "required")
	}
	out := GitCompareInfo{Base: base, Head: head}
	scheme, host, repoPath, ok := parseGitRepoURL(item.Git.Repository)
	if !ok {
		return out, nil
	}
	gitAuth, _ := s.loadGitAuth(ctx, workspaceID, item.Git)
	token := ""
	if gitAuth != nil {
		token = gitAuth.Password
	}

	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if isGitHubHost(host) {
		ahead, behind, ok := compareGitHub(callCtx, scheme, host, repoPath, base, head, token)
		if ok {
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
	username := auth.Username
	if username == "" {
		username = defaultTokenUsername(auth.Host)
	}
	env := append(baseEnv,
		"GIT_ASKPASS="+scriptPath,
		"PODGENTS_GIT_USERNAME="+username,
		"PODGENTS_GIT_PASSWORD="+auth.Password,
	)
	return env, func() { _ = os.RemoveAll(dir) }, nil
}

// parseGitRepoURL extracts HTTP scheme, host and owner/repo path from HTTP(S) or SSH Git URLs.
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
	if strings.Contains(raw, ":") && strings.Contains(raw, "@") {
		at := strings.IndexByte(raw, '@')
		rest := raw[at+1:]
		colon := strings.IndexByte(rest, ':')
		if colon <= 0 {
			return "", "", "", false
		}
		host := strings.ToLower(rest[:colon])
		path := strings.TrimPrefix(strings.TrimSuffix(rest[colon+1:], ".git"), "/")
		if path == "" || !strings.Contains(path, "/") {
			return "", "", "", false
		}
		return "https", host, path, true
	}
	return "", "", "", false
}

func isGitHubHost(host string) bool {
	return host == "github.com" || strings.HasSuffix(host, ".github.com")
}

func fetchGitHubCommits(ctx context.Context, scheme, host, repoPath, branch string, limit int, token string) ([]GitCommitInfo, bool) {
	apiBase := "https://api.github.com"
	if host != "github.com" {
		if scheme == "" {
			scheme = "https"
		}
		apiBase = scheme + "://" + host + "/api/v3"
	}
	endpoint := fmt.Sprintf("%s/repos/%s/commits?sha=%s&per_page=%d",
		apiBase, repoPath, url.QueryEscape(branch), limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, false
	}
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
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, false
	}
	out := make([]GitCommitInfo, 0, len(payload))
	for _, entry := range payload {
		title := firstLine(entry.Commit.Message)
		info := GitCommitInfo{
			SHA:      entry.SHA,
			ShortSHA: shortSHA(entry.SHA),
			Title:    title,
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false
	}
	if token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, false
	}
	var payload []struct {
		ID           string `json:"id"`
		ShortID      string `json:"short_id"`
		Title        string `json:"title"`
		AuthorName   string `json:"author_name"`
		AuthoredDate string `json:"authored_date"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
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
	apiBase := "https://api.github.com"
	if host != "github.com" {
		if scheme == "" {
			scheme = "https"
		}
		apiBase = scheme + "://" + host + "/api/v3"
	}
	endpoint := fmt.Sprintf("%s/repos/%s/compare/%s...%s",
		apiBase, repoPath, url.PathEscape(base), url.PathEscape(head))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, 0, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, 0, false
	}
	var payload struct {
		AheadBy  int `json:"ahead_by"`
		BehindBy int `json:"behind_by"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false
	}
	if token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false
	}
	var payload struct {
		Commits []json.RawMessage `json:"commits"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload); err != nil {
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

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
