package install

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// githubSource reads Release assets through the GitHub API and caches verified binaries locally.
type githubSource struct {
	repo           string
	token          string
	version        string
	releaseVersion string
	client         *http.Client
	downloadClient *http.Client
	apiBase        string
	ttl            time.Duration
	cacheDir       string
	logger         *slog.Logger
	now            func() time.Time

	idleTimeout      time.Duration
	downloadTimeout  time.Duration
	maxCacheVersions int
	staleTempAge     time.Duration

	mu         sync.Mutex
	cachedAt   time.Time
	cached     *githubRelease
	cacheError error

	lifecycleState
	manifests manifestCache
	downloads singleflight.Group
}

type githubRelease struct {
	TagName string               `json:"tag_name"`
	Assets  []githubReleaseAsset `json:"assets"`
}

type githubReleaseAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"url"` // API asset URL (not the browser download URL)
}

func (s *githubSource) release(ctx context.Context) (*githubRelease, error) {
	if rel, err, ok := s.cachedRelease(); ok {
		return rel, err
	}
	ch := s.manifests.metaGroup.DoChan("release", func() (any, error) {
		if rel, err, ok := s.cachedRelease(); ok {
			return rel, err
		}
		metaCtx, cancel := context.WithTimeout(s.lifecycleContext(), defaultReleaseTimeout)
		defer cancel()
		release, err := s.fetchRelease(metaCtx)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.ttl > 0 {
			if err == nil {
				s.cachedAt = resolveNow(s.now)
				s.cached, s.cacheError = release, nil
			} else if isNotFoundAPIError(err) {
				s.cachedAt = resolveNow(s.now)
				s.cached, s.cacheError = nil, err
			}
		}
		return release, err
	})
	select {
	case <-ctx.Done():
		return nil, errUpstream
	case result := <-ch:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.(*githubRelease), nil
	}
}

func (s *githubSource) cachedRelease() (*githubRelease, error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ttl <= 0 || s.cachedAt.IsZero() || resolveNow(s.now).Sub(s.cachedAt) >= s.ttl {
		return nil, nil, false
	}
	if s.cacheError != nil {
		return nil, s.cacheError, true
	}
	if s.cached != nil {
		return s.cached, nil, true
	}
	return nil, nil, false
}

func (s *githubSource) tagVersion() string {
	if tag := strings.TrimSpace(s.releaseVersion); tag != "" {
		return tag
	}
	return strings.TrimSpace(s.version)
}

func (s *githubSource) fetchRelease(ctx context.Context) (*githubRelease, error) {
	base := strings.TrimRight(s.apiBase, "/")
	tag := "v" + s.tagVersion()
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", base, s.repo, url.PathEscape(tag))
	ctx, cancel := context.WithTimeout(ctx, defaultReleaseTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errUpstream
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	if s.token != "" {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	response, err := resolveHTTPClient(s.client).Do(request)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("install_github_release_failed", "repo", s.repo, "tag", tag, "error", err.Error())
		}
		return nil, errUpstream
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		if s.logger != nil {
			s.logger.Warn("install_github_release_not_found", "repo", s.repo, "tag", tag)
		}
		return nil, errArtifactUnavailable()
	}
	if response.StatusCode != http.StatusOK {
		if s.logger != nil {
			s.logger.Warn("install_github_release_failed", "repo", s.repo, "tag", tag, "status", response.StatusCode)
		}
		return nil, errUpstream
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&release); err != nil {
		if s.logger != nil {
			s.logger.Warn("install_github_release_invalid", "repo", s.repo, "tag", tag, "error", err.Error())
		}
		return nil, errUpstream
	}
	return &release, nil
}

func (s *githubSource) asset(ctx context.Context, name string) (githubReleaseAsset, error) {
	release, err := s.release(ctx)
	if err != nil {
		return githubReleaseAsset{}, err
	}
	for _, asset := range release.Assets {
		if asset.Name == name {
			return asset, nil
		}
	}
	return githubReleaseAsset{}, errArtifactUnavailable()
}

func (s *githubSource) Manifest(ctx context.Context) (Manifest, error) {
	return s.manifests.getOrFetch(ctx, s.lifecycleContext(), s.ttl, s.now, false, func(metaCtx context.Context) (Manifest, error) {
		asset, err := s.asset(metaCtx, "manifest.json")
		if err != nil {
			return Manifest{}, err
		}
		body, err := s.openWithClient(metaCtx, resolveHTTPClient(s.client), asset)
		if err != nil {
			return Manifest{}, err
		}
		defer func() { _ = body.Close() }()
		data, err := io.ReadAll(io.LimitReader(body, 1<<20))
		if err != nil {
			return Manifest{}, errUpstream
		}
		manifest, err := ParseManifest(data)
		if err != nil {
			return Manifest{}, errArtifactUnavailable()
		}
		return manifest, nil
	})
}

func (s *githubSource) cacheSpec() artifactCacheSpec {
	return artifactCacheSpec{
		version:          s.version,
		cacheDir:         s.cacheDir,
		logger:           s.logger,
		now:              s.now,
		idleTimeout:      s.idleTimeout,
		downloadTimeout:  s.downloadTimeout,
		maxCacheVersions: s.maxCacheVersions,
		staleTempAge:     s.staleTempAge,
	}
}

func (s *githubSource) Open(ctx context.Context, target ManifestTarget) (io.ReadCloser, error) {
	spec := s.cacheSpec()
	return spec.openOrDownload(ctx, s.lifecycleContext(), &s.downloads, target, func(reqCtx context.Context) (io.ReadCloser, error) {
		asset, err := s.asset(reqCtx, ArtifactName(s.version, target.OS, target.Arch))
		if err != nil {
			return nil, err
		}
		if asset.Size > 0 && target.Size > 0 && asset.Size != target.Size {
			return nil, errArtifactUnavailable()
		}
		return s.openWithClient(reqCtx, resolveDownloadClient(s.downloadClient, s.client), asset)
	})
}

func (s *githubSource) openWithClient(ctx context.Context, client *http.Client, asset githubReleaseAsset) (io.ReadCloser, error) {
	parsed, err := url.Parse(asset.URL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errUpstream
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return nil, errUpstream
	}
	request.Header.Set("Accept", "application/octet-stream")
	if s.token != "" {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, errUpstream
	}
	if response.StatusCode == http.StatusNotFound {
		_ = response.Body.Close()
		return nil, errArtifactUnavailable()
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, errUpstream
	}
	return response.Body, nil
}
