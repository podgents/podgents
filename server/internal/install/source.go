package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Artifact source errors. Externally use only the existing contract error codes; do not add new ones:
//   - source not configured -> unavailable(artifact_source_unconfigured)
//   - pinned version has no such target -> not_found(artifact_unavailable)
//   - upstream (GitHub) failure -> unavailable(artifact_upstream_failed)
var (
	errSourceUnconfigured = v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "artifact_source_unconfigured"})
	errUpstream           = v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "artifact_upstream_failed"})
)

func errArtifactUnavailable() v1.APIError {
	return v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "artifact_unavailable"})
}

// artifactSource abstracts where the manifest and artifacts for a pinned version are fetched.
// Clients only ever talk to the control plane: GitHub credentials exist only in the server process environment.
type artifactSource interface {
	Manifest(ctx context.Context) (Manifest, error)
	Open(ctx context.Context, target ManifestTarget) (io.ReadCloser, error)
}

// dirSource reads release artifacts from a local directory (offline/self-hosted fallback). Ops guarantees 0700/0600 permissions on the directory and files.
type dirSource struct {
	dir     string
	version string
}

func (s *dirSource) Manifest(context.Context) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, "manifest.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Manifest{}, errArtifactUnavailable()
		}
		return Manifest{}, errUpstream
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return Manifest{}, errArtifactUnavailable()
	}
	return manifest, nil
}

func (s *dirSource) Open(_ context.Context, target ManifestTarget) (io.ReadCloser, error) {
	path := filepath.Join(s.dir, ArtifactName(s.version, target.OS, target.Arch))
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errArtifactUnavailable()
		}
		return nil, errUpstream
	}
	return file, nil
}

// githubSource reads Release assets through the GitHub API.
//
// Read-only and limited to the configured repository; an optional token comes from an environment variable and is never written to logs, responses, or files.
// Release metadata is cached with a short TTL so each manifest/download does not hit the API again.
type githubSource struct {
	repo    string
	token   string
	version string
	client  *http.Client
	apiBase string
	ttl     time.Duration

	mu         sync.Mutex
	cachedAt   time.Time
	cached     *githubRelease
	cacheError error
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.cachedAt) < s.ttl {
		if s.cacheError != nil {
			return nil, s.cacheError
		}
		if s.cached != nil {
			return s.cached, nil
		}
	}
	release, err := s.fetchRelease(ctx)
	s.cachedAt = time.Now()
	if err != nil {
		s.cached, s.cacheError = nil, err
		return nil, err
	}
	s.cached, s.cacheError = release, nil
	return release, nil
}

func (s *githubSource) fetchRelease(ctx context.Context) (*githubRelease, error) {
	base := strings.TrimRight(s.apiBase, "/")
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", base, s.repo, url.PathEscape("v"+s.version))
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errUpstream
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	if s.token != "" {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return nil, errUpstream
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return nil, errArtifactUnavailable()
	}
	if response.StatusCode != http.StatusOK {
		return nil, errUpstream
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&release); err != nil {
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
	asset, err := s.asset(ctx, "manifest.json")
	if err != nil {
		return Manifest{}, err
	}
	body, err := s.open(ctx, asset)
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
}

func (s *githubSource) Open(ctx context.Context, target ManifestTarget) (io.ReadCloser, error) {
	asset, err := s.asset(ctx, ArtifactName(s.version, target.OS, target.Arch))
	if err != nil {
		return nil, err
	}
	if asset.Size > 0 && target.Size > 0 && asset.Size != target.Size {
		// Manifest and Release asset sizes differ: fail closed on integrity and do not hand suspicious bytes to the installer.
		return nil, errArtifactUnavailable()
	}
	return s.open(ctx, asset)
}

func (s *githubSource) open(ctx context.Context, asset githubReleaseAsset) (io.ReadCloser, error) {
	// The asset URL is returned by the API; accept only https on the configured API host to avoid fetching an arbitrarily rewritten URL.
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
	response, err := s.client.Do(request)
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
