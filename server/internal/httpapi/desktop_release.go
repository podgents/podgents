package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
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
		return desktopReleaseResponse{Source: "custom", CustomURL: trimmedURL, Packages: []desktopPackage{}}, nil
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
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultDesktopReleaseTimeout)
		defer cancel()
		result, fetchErr := r.fetchLatestFromGitHub(fetchCtx, repo, token)
		if fetchErr != nil {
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/repos/%s/releases/latest", base, repo), nil)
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

type desktopReleaseError struct {
	code   v1.ErrorCode
	reason string
}

func (e desktopReleaseError) Error() string { return e.reason }

var (
	errDesktopDownloadDisabled = desktopReleaseError{code: codeNotFound, reason: "desktop_download_disabled"}
	errDesktopReleaseUpstream  = desktopReleaseError{code: codeUnavailable, reason: "desktop_release_unavailable"}
)

// handleDesktopRelease resolves direct installer links for the latest desktop release.
func (s *Server) handleDesktopRelease(w http.ResponseWriter, r *http.Request) {
	s.desktopReleasesOnce.Do(func() {
		if s.desktopReleases == nil {
			s.desktopReleases = newDesktopReleaseResolver(s.now)
		}
	})
	result, err := s.desktopReleases.resolve(r.Context(), s.Config.Desktop.DownloadURL, s.Config.Artifacts.GitHubTokenEnv)
	if err != nil {
		if de, ok := err.(desktopReleaseError); ok {
			s.fail(w, r, de.code, map[string]any{"reason": de.reason})
			return
		}
		s.fail(w, r, codeUnavailable, map[string]any{"reason": "desktop_release_unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	s.respondJSON(w, r, http.StatusOK, result)
}
