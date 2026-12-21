package install

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// httpMirrorSource reads release manifests and tarballs from a static HTTP(S) directory
// ({base_url}/v{releaseVersion}/, {base_url}/v{version}/, or flat {base_url}/) and caches verified binaries locally.
type httpMirrorSource struct {
	baseURL        string
	version        string
	releaseVersion string
	client         *http.Client
	downloadClient *http.Client
	ttl            time.Duration
	cacheDir       string
	logger         *slog.Logger
	now            func() time.Time

	idleTimeout      time.Duration
	downloadTimeout  time.Duration
	maxCacheVersions int
	staleTempAge     time.Duration

	mu          sync.Mutex
	resolvedDir string

	lifecycleState
	manifests manifestCache
	downloads singleflight.Group
}

func (s *httpMirrorSource) cacheSpec() artifactCacheSpec {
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

func (s *httpMirrorSource) candidateDirs() []string {
	base := strings.TrimRight(strings.TrimSpace(s.baseURL), "/")
	if base == "" {
		return nil
	}
	releaseVer := strings.TrimSpace(s.releaseVersion)
	if releaseVer == "" {
		releaseVer = strings.TrimSpace(s.version)
	}
	releaseSuffix := "/v" + url.PathEscape(releaseVer)
	daemonVer := strings.TrimSpace(s.version)
	daemonSuffix := "/v" + url.PathEscape(daemonVer)
	if strings.HasSuffix(base, releaseSuffix) || (daemonVer != "" && strings.HasSuffix(base, daemonSuffix)) {
		return []string{base}
	}
	dirs := []string{base + releaseSuffix}
	if daemonVer != "" && daemonVer != releaseVer {
		dirs = append(dirs, base+daemonSuffix)
	}
	return append(dirs, base)
}

func (s *httpMirrorSource) Manifest(ctx context.Context) (Manifest, error) {
	return s.manifests.getOrFetch(ctx, s.lifecycleContext(), s.ttl, s.now, true, func(metaCtx context.Context) (Manifest, error) {
		manifest, dir, err := s.fetchManifest(metaCtx)
		if err != nil {
			return Manifest{}, err
		}
		s.mu.Lock()
		s.resolvedDir = dir
		s.mu.Unlock()
		return manifest, nil
	})
}

func (s *httpMirrorSource) fetchManifest(ctx context.Context) (Manifest, string, error) {
	dirs := s.candidateDirs()
	if len(dirs) == 0 {
		return Manifest{}, "", errSourceUnconfigured
	}
	client := resolveHTTPClient(s.client)
	for _, dir := range dirs {
		endpoint := dir + "/manifest.json"
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return Manifest{}, "", errUpstream
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("User-Agent", "podgents-controlplane")
		response, err := client.Do(request)
		if err != nil {
			if s.logger != nil {
				s.logger.Warn("install_mirror_manifest_failed", "endpoint", endpoint, "error", err.Error())
			}
			return Manifest{}, "", errUpstream
		}
		if response.StatusCode == http.StatusNotFound {
			_ = response.Body.Close()
			continue
		}
		if response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			if s.logger != nil {
				s.logger.Warn("install_mirror_manifest_failed", "endpoint", endpoint, "status", response.StatusCode)
			}
			return Manifest{}, "", errUpstream
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		_ = response.Body.Close()
		if err != nil {
			if s.logger != nil {
				s.logger.Warn("install_mirror_manifest_failed", "endpoint", endpoint, "error", err.Error())
			}
			return Manifest{}, "", errUpstream
		}
		manifest, err := ParseManifest(data)
		if err != nil {
			if s.logger != nil {
				s.logger.Warn("install_mirror_manifest_invalid", "endpoint", endpoint, "error", err.Error())
			}
			return Manifest{}, "", errArtifactUnavailable()
		}
		return manifest, dir, nil
	}
	if s.logger != nil {
		s.logger.Warn("install_mirror_manifest_not_found", "dirs", dirs)
	}
	return Manifest{}, "", errArtifactUnavailable()
}

func (s *httpMirrorSource) artifactDirs() []string {
	s.mu.Lock()
	resolved := s.resolvedDir
	s.mu.Unlock()
	if resolved != "" {
		return []string{resolved}
	}
	return s.candidateDirs()
}

func (s *httpMirrorSource) Open(ctx context.Context, target ManifestTarget) (io.ReadCloser, error) {
	spec := s.cacheSpec()
	return spec.openOrDownload(ctx, s.lifecycleContext(), &s.downloads, target, func(reqCtx context.Context) (io.ReadCloser, error) {
		dirs := s.artifactDirs()
		if len(dirs) == 0 {
			return nil, errSourceUnconfigured
		}
		artifactName := url.PathEscape(ArtifactName(s.version, target.OS, target.Arch))
		client := resolveDownloadClient(s.downloadClient, s.client)
		for _, dir := range dirs {
			endpoint := dir + "/" + artifactName
			request, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
			if err != nil {
				return nil, errUpstream
			}
			request.Header.Set("Accept", "application/octet-stream")
			request.Header.Set("User-Agent", "podgents-controlplane")
			response, err := client.Do(request)
			if err != nil {
				return nil, errUpstream
			}
			if response.StatusCode == http.StatusNotFound {
				_ = response.Body.Close()
				continue
			}
			if response.StatusCode != http.StatusOK {
				_ = response.Body.Close()
				return nil, errUpstream
			}
			if response.ContentLength > 0 && ((target.Size > 0 && response.ContentLength > target.Size) || response.ContentLength > maxArtifactBytes) {
				_ = response.Body.Close()
				return nil, errArtifactUnavailable()
			}
			return response.Body, nil
		}
		return nil, errArtifactUnavailable()
	})
}
