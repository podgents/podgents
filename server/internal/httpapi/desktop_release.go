package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	defaultDesktopReleaseTTL     = 5 * time.Minute
	defaultDesktopReleaseTimeout = 10 * time.Second
	defaultGitHubAPIBase         = "https://api.github.com"
)

var desktopAssetVersionPattern = regexp.MustCompile(`(?i)^podgents-(\d+\.\d+\.\d+(?:-\d+)?)-`)

// desktopReleaseResponse describes the latest desktop installers and fallback CLI instructions.
type desktopReleaseResponse struct {
	Version      string           `json:"version,omitempty"`
	Tag          string           `json:"tag,omitempty"`
	PublishedAt  string           `json:"published_at,omitempty"`
	Source       string           `json:"source"`
	Repo         string           `json:"repo,omitempty"`
	CustomURL    string           `json:"custom_url,omitempty"`
	Packages     []desktopPackage `json:"packages"`
	MacOSCommand string           `json:"macos_command,omitempty"`
}

// desktopPackage describes one directly downloadable desktop installer asset.
type desktopPackage struct {
	Platform    string `json:"platform"`
	Arch        string `json:"arch"`
	Format      string `json:"format"`
	Filename    string `json:"filename"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"download_url"`
}

type githubLatestRelease struct {
	TagName     string                     `json:"tag_name"`
	PublishedAt string                     `json:"published_at"`
	Assets      []githubLatestReleaseAsset `json:"assets"`
}

type githubLatestReleaseAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type cachedDesktopRelease struct {
	value     desktopReleaseResponse
	fetchedAt time.Time
}

type desktopReleaseResolver struct {
	apiBase string
	ttl     time.Duration
	client  *http.Client
	getenv  func(string) string
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]cachedDesktopRelease
	group singleflight.Group
}

func newDesktopReleaseResolver(now func() time.Time) *desktopReleaseResolver {
	return &desktopReleaseResolver{
		apiBase: defaultGitHubAPIBase,
		ttl:     defaultDesktopReleaseTTL,
		client:  &http.Client{Timeout: defaultDesktopReleaseTimeout},
		getenv:  os.Getenv,
		now:     now,
		cache:   map[string]cachedDesktopRelease{},
	}
}

func (r *desktopReleaseResolver) nowFn() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now().UTC()
}

func (r *desktopReleaseResolver) httpClient() *http.Client {
	if r.client != nil {
		return r.client
	}
	return &http.Client{Timeout: defaultDesktopReleaseTimeout}
}

func (r *desktopReleaseResolver) resolve(ctx context.Context, downloadURL, tokenEnv string) (desktopReleaseResponse, error) {
	trimmedURL := strings.TrimSpace(downloadURL)
	if trimmedURL == "" {
		return desktopReleaseResponse{}, errDesktopDownloadDisabled
	}

	repo, ok := parseGitHubReleasesRepo(trimmedURL)
	if !ok {
		return desktopReleaseResponse{
			Source:    "custom",
			CustomURL: trimmedURL,
			Packages:  []desktopPackage{},
		}, nil
	}

	if cached, fresh := r.getCached(repo); fresh {
		return cached, nil
	}

	token := ""
	if env := strings.TrimSpace(tokenEnv); env != "" && r.getenv != nil {
		token = strings.TrimSpace(r.getenv(env))
	}

	ch := r.group.DoChan(repo, func() (any, error) {
		if cached, fresh := r.getCached(repo); fresh {
			return cached, nil
		}
		// Detach from the initiating request context so one client disconnect does not abort shared cache fill.
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultDesktopReleaseTimeout)
		defer cancel()
		result, fetchErr := r.fetchLatestFromGitHub(fetchCtx, repo, token)
		if fetchErr != nil {
			// Serve stale cached release data on transient upstream errors.
			if stale, exists := r.getStale(repo); exists {
				return stale, nil
			}
			return desktopReleaseResponse{}, fetchErr
		}
		r.putCached(repo, result)
		return result, nil
	})
	select {
	case <-ctx.Done():
		return desktopReleaseResponse{}, errDesktopReleaseUpstream
	case result := <-ch:
		if result.Err != nil {
			return desktopReleaseResponse{}, result.Err
		}
		return result.Val.(desktopReleaseResponse), nil
	}
}

func (r *desktopReleaseResolver) getCached(repo string) (desktopReleaseResponse, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[repo]
	if !ok {
		return desktopReleaseResponse{}, false
	}
	ttl := r.ttl
	if ttl <= 0 {
		ttl = defaultDesktopReleaseTTL
	}
	if r.nowFn().Sub(entry.fetchedAt) >= ttl {
		return desktopReleaseResponse{}, false
	}
	return cloneDesktopRelease(entry.value), true
}

func (r *desktopReleaseResolver) getStale(repo string) (desktopReleaseResponse, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[repo]
	if !ok {
		return desktopReleaseResponse{}, false
	}
	return cloneDesktopRelease(entry.value), true
}

func (r *desktopReleaseResolver) putCached(repo string, value desktopReleaseResponse) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cache == nil {
		r.cache = map[string]cachedDesktopRelease{}
	}
	r.cache[repo] = cachedDesktopRelease{
		value:     cloneDesktopRelease(value),
		fetchedAt: r.nowFn(),
	}
}

func cloneDesktopRelease(in desktopReleaseResponse) desktopReleaseResponse {
	if len(in.Packages) > 0 {
		pkgs := make([]desktopPackage, len(in.Packages))
		copy(pkgs, in.Packages)
		in.Packages = pkgs
	} else {
		in.Packages = []desktopPackage{}
	}
	return in
}

func (r *desktopReleaseResolver) fetchLatestFromGitHub(ctx context.Context, repo, token string) (desktopReleaseResponse, error) {
	base := strings.TrimRight(r.apiBase, "/")
	if base == "" {
		base = defaultGitHubAPIBase
	}
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", base, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return desktopReleaseResponse{}, errDesktopReleaseUpstream
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "podgents-controlplane")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := r.httpClient().Do(req)
	if err != nil {
		return desktopReleaseResponse{}, errDesktopReleaseUpstream
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return desktopReleaseResponse{}, errDesktopReleaseUpstream
	}

	var release githubLatestRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&release); err != nil {
		return desktopReleaseResponse{}, errDesktopReleaseUpstream
	}

	return buildDesktopReleaseResponse(repo, release), nil
}

// buildDesktopReleaseResponse extracts directly downloadable desktop packages from a GitHub release.
func buildDesktopReleaseResponse(repo string, release githubLatestRelease) desktopReleaseResponse {
	type candidate struct {
		pkg      desktopPackage
		priority int
	}
	bestByKey := map[string]candidate{}
	detectedVersion := ""

	for _, asset := range release.Assets {
		pkg, priority, ok := classifyDesktopAsset(asset)
		if !ok {
			continue
		}
		if detectedVersion == "" {
			if m := desktopAssetVersionPattern.FindStringSubmatch(asset.Name); len(m) == 2 {
				detectedVersion = m[1]
			}
		}
		key := pkg.Platform + "/" + pkg.Arch
		prev, exists := bestByKey[key]
		if !exists || priority > prev.priority {
			bestByKey[key] = candidate{pkg: pkg, priority: priority}
		}
	}

	packages := make([]desktopPackage, 0, len(bestByKey))
	hasMacOS := false
	for _, item := range bestByKey {
		if item.pkg.Platform == "macos" {
			hasMacOS = true
		}
		packages = append(packages, item.pkg)
	}

	sort.Slice(packages, func(i, j int) bool {
		pi, pj := platformRank(packages[i].Platform), platformRank(packages[j].Platform)
		if pi != pj {
			return pi < pj
		}
		ai, aj := archRank(packages[i].Platform, packages[i].Arch), archRank(packages[j].Platform, packages[j].Arch)
		if ai != aj {
			return ai < aj
		}
		return packages[i].Filename < packages[j].Filename
	})

	version := detectedVersion
	if version == "" {
		version = strings.TrimPrefix(strings.TrimSpace(release.TagName), "v")
	}

	result := desktopReleaseResponse{
		Version:     version,
		Tag:         strings.TrimSpace(release.TagName),
		PublishedAt: strings.TrimSpace(release.PublishedAt),
		Source:      "github",
		Repo:        repo,
		Packages:    packages,
	}
	if !hasMacOS {
		result.MacOSCommand = buildMacOSSourceInstallCommand(repo)
	}
	return result
}

func classifyDesktopAsset(asset githubLatestReleaseAsset) (desktopPackage, int, bool) {
	name := strings.TrimSpace(asset.Name)
	downloadURL := strings.TrimSpace(asset.BrowserDownloadURL)
	if name == "" || downloadURL == "" {
		return desktopPackage{}, 0, false
	}
	parsed, err := url.Parse(downloadURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return desktopPackage{}, 0, false
	}

	lower := strings.ToLower(name)
	// Skip updater metadata, checksums, scripts, and server/daemon tarballs.
	for _, ignoredSuffix := range []string{".blockmap", ".yml", ".yaml", ".json", ".txt", ".sig", ".asc", ".sha256", ".tar.gz", ".sh"} {
		if strings.HasSuffix(lower, ignoredSuffix) {
			return desktopPackage{}, 0, false
		}
	}

	var platform, format string
	var priority int
	switch {
	case strings.HasSuffix(lower, ".dmg"):
		platform, format, priority = "macos", "dmg", 2
	case strings.HasSuffix(lower, ".zip") && (strings.Contains(lower, "-mac-") || strings.Contains(lower, "-darwin-")):
		platform, format, priority = "macos", "zip", 1
	case strings.HasSuffix(lower, ".exe"):
		platform, format, priority = "windows", "exe", 2
	case strings.HasSuffix(lower, ".msi"):
		platform, format, priority = "windows", "msi", 1
	case strings.HasSuffix(lower, ".appimage"):
		platform, format, priority = "linux", "AppImage", 3
	case strings.HasSuffix(lower, ".deb"):
		platform, format, priority = "linux", "deb", 2
	case strings.HasSuffix(lower, ".rpm"):
		platform, format, priority = "linux", "rpm", 1
	default:
		return desktopPackage{}, 0, false
	}

	arch := detectAssetArch(lower, platform)
	return desktopPackage{
		Platform:    platform,
		Arch:        arch,
		Format:      format,
		Filename:    name,
		Size:        asset.Size,
		DownloadURL: downloadURL,
	}, priority, true
}

func detectAssetArch(lowerName, platform string) string {
	switch {
	case strings.Contains(lowerName, "universal"):
		return "universal"
	case strings.Contains(lowerName, "arm64") || strings.Contains(lowerName, "aarch64"):
		return "arm64"
	case strings.Contains(lowerName, "x86_64") || strings.Contains(lowerName, "amd64") || strings.Contains(lowerName, "x64"):
		return "x64"
	case platform == "macos":
		return "arm64"
	default:
		return "x64"
	}
}

func platformRank(platform string) int {
	switch platform {
	case "macos":
		return 0
	case "windows":
		return 1
	case "linux":
		return 2
	default:
		return 3
	}
}

func archRank(platform, arch string) int {
	if platform == "macos" {
		switch arch {
		case "arm64":
			return 0
		case "universal":
			return 1
		case "x64":
			return 2
		default:
			return 3
		}
	}
	switch arch {
	case "x64":
		return 0
	case "arm64":
		return 1
	default:
		return 2
	}
}

// parseGitHubReleasesRepo extracts "owner/repo" from a GitHub releases URL.
func parseGitHubReleasesRepo(rawURL string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	if !strings.EqualFold(parsed.Host, "github.com") {
		return "", false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 3 || !strings.EqualFold(parts[2], "releases") {
		return "", false
	}
	owner, repo := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if owner == "" || repo == "" || strings.Contains(owner, "..") || strings.Contains(repo, "..") {
		return "", false
	}
	return owner + "/" + repo, true
}

// buildMacOSSourceInstallCommand returns the local build-and-install command for macOS when no packaged binary is published.
func buildMacOSSourceInstallCommand(repo string) string {
	parts := strings.Split(strings.TrimSpace(repo), "/")
	dir := "podgents"
	if len(parts) == 2 && parts[1] != "" {
		dir = parts[1]
	}
	return fmt.Sprintf("git clone https://github.com/%s.git\ncd %s\n./scripts/update-desktop.sh --no-pull", repo, dir)
}

type desktopReleaseError struct {
	code   v1.ErrorCode
	reason string
}

func (e desktopReleaseError) Error() string { return e.reason }

var (
	errDesktopDownloadDisabled = desktopReleaseError{code: codeNotFound, reason: "desktop_download_disabled"}
	errDesktopReleaseUpstream  = desktopReleaseError{code: codeUnavailable, reason: "desktop_release_unavailable"}
)

// handleDesktopRelease resolves direct installer links for the latest desktop release without redirecting users to GitHub Releases.
func (s *Server) handleDesktopRelease(w http.ResponseWriter, r *http.Request) {
	s.desktopReleasesOnce.Do(func() {
		if s.desktopReleases == nil {
			s.desktopReleases = newDesktopReleaseResolver(s.now)
		}
	})
	resolver := s.desktopReleases
	result, err := resolver.resolve(r.Context(), s.Config.Desktop.DownloadURL, s.Config.Artifacts.GitHubTokenEnv)
	if err != nil {
		if de, ok := err.(desktopReleaseError); ok {
			s.fail(w, r, de.code, map[string]any{"reason": de.reason})
			return
		}
		s.fail(w, r, codeUnavailable, map[string]any{"reason": "desktop_release_unavailable"})
		return
	}
	setCorrelationHeaders(w, r)
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, result)
}
