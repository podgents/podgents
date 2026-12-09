package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	defaultMetadataTimeout     = 30 * time.Second
	defaultReleaseTimeout      = 15 * time.Second
	defaultDownloadIdleTimeout = 2 * time.Minute
	defaultDownloadMaxDuration = 2 * time.Hour
	defaultCacheMaxVersions    = 2
	defaultStaleTempAge        = 2 * time.Hour
	maxArtifactBytes           = 512 << 20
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

func defaultHTTPTransport() *http.Transport {
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}
	transport.DialContext = (&net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.TLSHandshakeTimeout = 30 * time.Second
	return transport
}

func newMetadataHTTPClient() *http.Client {
	transport := defaultHTTPTransport()
	transport.ResponseHeaderTimeout = 20 * time.Second
	return &http.Client{
		Transport: transport,
		Timeout:   defaultMetadataTimeout,
	}
}

func newDownloadHTTPClient(base *http.Client) *http.Client {
	if base != nil {
		clone := *base
		clone.Timeout = 0
		return &clone
	}
	transport := defaultHTTPTransport()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{
		Transport: transport,
		Timeout:   0,
	}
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

// githubSource reads Release assets through the GitHub API and caches verified binaries locally.
//
// Read-only and limited to the configured repository; an optional token comes from an environment variable
// and is never written to logs, responses, or files. Release metadata and manifests are cached with a short
// TTL; binary artifacts are cached on disk by (version, os, arch, sha256) with singleflight deduplication.
type githubSource struct {
	repo           string
	token          string
	version        string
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

	mu             sync.Mutex
	cachedAt       time.Time
	cached         *githubRelease
	cacheError     error
	manifestAt     time.Time
	cachedManifest *Manifest

	baseOnce   sync.Once
	baseCtx    context.Context
	baseCancel context.CancelFunc

	metaGroup singleflight.Group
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

func (s *githubSource) lifecycleContext() context.Context {
	s.baseOnce.Do(func() {
		s.baseCtx, s.baseCancel = context.WithCancel(context.Background())
	})
	return s.baseCtx
}

// Close cancels any in-flight background downloads started by this source.
func (s *githubSource) Close() {
	s.baseOnce.Do(func() {
		s.baseCtx, s.baseCancel = context.WithCancel(context.Background())
	})
	s.baseCancel()
}

func (s *githubSource) nowFn() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now().UTC()
}

func (s *githubSource) log() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

func (s *githubSource) apiHTTPClient() *http.Client {
	if s.client != nil {
		return s.client
	}
	return newMetadataHTTPClient()
}

func (s *githubSource) downloadHTTPClient() *http.Client {
	if s.downloadClient != nil {
		return s.downloadClient
	}
	return newDownloadHTTPClient(s.client)
}

func (s *githubSource) effectiveCacheDir() string {
	if dir := strings.TrimSpace(s.cacheDir); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "podgents-artifacts-cache")
}

func (s *githubSource) effectiveIdleTimeout() time.Duration {
	if s.idleTimeout > 0 {
		return s.idleTimeout
	}
	return defaultDownloadIdleTimeout
}

func (s *githubSource) effectiveDownloadTimeout() time.Duration {
	if s.downloadTimeout > 0 {
		return s.downloadTimeout
	}
	return defaultDownloadMaxDuration
}

func (s *githubSource) effectiveMaxCacheVersions() int {
	if s.maxCacheVersions > 0 {
		return s.maxCacheVersions
	}
	return defaultCacheMaxVersions
}

func (s *githubSource) effectiveStaleTempAge() time.Duration {
	if s.staleTempAge > 0 {
		return s.staleTempAge
	}
	return defaultStaleTempAge
}

func (s *githubSource) release(ctx context.Context) (*githubRelease, error) {
	if rel, err, ok := s.cachedRelease(); ok {
		return rel, err
	}
	ch := s.metaGroup.DoChan("release", func() (any, error) {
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
				s.cachedAt = s.nowFn()
				s.cached, s.cacheError = release, nil
			} else if isNotFoundAPIError(err) {
				s.cachedAt = s.nowFn()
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
	if s.ttl <= 0 || s.cachedAt.IsZero() || s.nowFn().Sub(s.cachedAt) >= s.ttl {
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

func (s *githubSource) fetchRelease(ctx context.Context) (*githubRelease, error) {
	base := strings.TrimRight(s.apiBase, "/")
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", base, s.repo, url.PathEscape("v"+s.version))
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
	response, err := s.apiHTTPClient().Do(request)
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
	if manifest, ok := s.cachedManifestCopy(); ok {
		return manifest, nil
	}
	ch := s.metaGroup.DoChan("manifest", func() (any, error) {
		if manifest, ok := s.cachedManifestCopy(); ok {
			return manifest, nil
		}
		metaCtx, cancel := context.WithTimeout(s.lifecycleContext(), defaultMetadataTimeout)
		defer cancel()
		asset, err := s.asset(metaCtx, "manifest.json")
		if err != nil {
			return Manifest{}, err
		}
		body, err := s.openWithClient(metaCtx, s.apiHTTPClient(), asset)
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
		if s.ttl > 0 {
			copy := cloneManifest(manifest)
			s.mu.Lock()
			s.cachedManifest = &copy
			s.manifestAt = s.nowFn()
			s.mu.Unlock()
		}
		return manifest, nil
	})
	select {
	case <-ctx.Done():
		return Manifest{}, errUpstream
	case result := <-ch:
		if result.Err != nil {
			return Manifest{}, result.Err
		}
		return cloneManifest(result.Val.(Manifest)), nil
	}
}

func (s *githubSource) cachedManifestCopy() (Manifest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ttl <= 0 || s.manifestAt.IsZero() || s.cachedManifest == nil || s.nowFn().Sub(s.manifestAt) >= s.ttl {
		return Manifest{}, false
	}
	return cloneManifest(*s.cachedManifest), true
}

func cloneManifest(manifest Manifest) Manifest {
	if len(manifest.Targets) > 0 {
		targets := make([]ManifestTarget, len(manifest.Targets))
		copy(targets, manifest.Targets)
		manifest.Targets = targets
	}
	return manifest
}

func (s *githubSource) Open(ctx context.Context, target ManifestTarget) (io.ReadCloser, error) {
	cacheName, sha, err := cacheArtifactKey(s.version, target)
	if err != nil {
		return nil, err
	}
	if target.Size > maxArtifactBytes {
		return nil, errArtifactUnavailable()
	}
	cacheDir := s.effectiveCacheDir()
	cachePath := filepath.Join(cacheDir, cacheName)
	if file, ok := s.openCached(cachePath, target.Size); ok {
		return file, nil
	}

	// Singleflight coalesces concurrent requests for the same artifact and detaches the
	// upstream fetch from individual caller contexts so client disconnects do not abort cache fill.
	ch := s.downloads.DoChan(cacheName, func() (any, error) {
		return nil, s.ensureCached(target, sha, cacheDir, cacheName, cachePath)
	})
	select {
	case <-ctx.Done():
		return nil, errUpstream
	case result := <-ch:
		if result.Err != nil {
			return nil, result.Err
		}
	}
	file, ok := s.openCached(cachePath, target.Size)
	if !ok {
		return nil, errUpstream
	}
	return file, nil
}

func (s *githubSource) ensureCached(target ManifestTarget, sha, cacheDir, cacheName, cachePath string) error {
	if file, ok := s.openCached(cachePath, target.Size); ok {
		_ = file.Close()
		return nil
	}

	dlCtx, dlCancel := context.WithTimeout(s.lifecycleContext(), s.effectiveDownloadTimeout())
	defer dlCancel()

	asset, err := s.asset(dlCtx, ArtifactName(s.version, target.OS, target.Arch))
	if err != nil {
		return err
	}
	if asset.Size > 0 && target.Size > 0 && asset.Size != target.Size {
		// Manifest and Release asset sizes differ: fail closed on integrity and do not hand suspicious bytes to the installer.
		return errArtifactUnavailable()
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		s.log().Warn("install_artifact_cache_dir_failed", "error", err.Error())
		return errUpstream
	}

	tmpFile, err := os.CreateTemp(cacheDir, ".tmp-"+cacheName+".*")
	if err != nil {
		s.log().Warn("install_artifact_cache_temp_failed", "error", err.Error())
		return errUpstream
	}
	tmpPath := tmpFile.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	reqCtx, reqCancel := context.WithCancel(dlCtx)
	defer reqCancel()

	body, err := s.openWithClient(reqCtx, s.downloadHTTPClient(), asset)
	if err != nil {
		return err
	}
	guardedBody := newIdleTimeoutReader(body, s.effectiveIdleTimeout(), reqCancel)
	defer func() { _ = guardedBody.Close() }()

	hasher := sha256.New()
	limit := int64(maxArtifactBytes) + 1
	if target.Size > 0 {
		limit = target.Size + 1
	}
	written, err := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(guardedBody, limit))
	if err != nil {
		s.log().Warn("install_artifact_upstream_copy_failed",
			"version", s.version, "os", target.OS, "arch", target.Arch, "written", written, "error", err.Error())
		return errUpstream
	}
	if target.Size > 0 && written != target.Size {
		s.log().Warn("install_artifact_size_mismatch",
			"version", s.version, "os", target.OS, "arch", target.Arch, "written", written, "expected", target.Size)
		if written > target.Size {
			return errArtifactUnavailable()
		}
		return errUpstream
	}
	if target.Size <= 0 && written > maxArtifactBytes {
		return errArtifactUnavailable()
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualSHA, sha) {
		s.log().Warn("install_artifact_checksum_mismatch",
			"version", s.version, "os", target.OS, "arch", target.Arch)
		return errArtifactUnavailable()
	}

	if err := tmpFile.Sync(); err != nil {
		s.log().Warn("install_artifact_cache_sync_failed", "error", err.Error())
		return errUpstream
	}
	if err := tmpFile.Close(); err != nil {
		s.log().Warn("install_artifact_cache_close_failed", "error", err.Error())
		return errUpstream
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		s.log().Warn("install_artifact_cache_chmod_failed", "error", err.Error())
		return errUpstream
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		s.log().Warn("install_artifact_cache_rename_failed", "error", err.Error())
		return errUpstream
	}
	committed = true
	s.pruneCache(cacheDir, target, cacheName)
	return nil
}

func (s *githubSource) openCached(cachePath string, expectedSize int64) (*os.File, bool) {
	file, err := os.Open(cachePath)
	if err != nil {
		return nil, false
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, false
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		_ = file.Close()
		_ = os.Remove(cachePath)
		return nil, false
	}
	return file, true
}

func (s *githubSource) openWithClient(ctx context.Context, client *http.Client, asset githubReleaseAsset) (io.ReadCloser, error) {
	// The asset URL is returned by the API; accept only https on a non-empty host to avoid fetching an arbitrarily rewritten URL.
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

func (s *githubSource) pruneCache(cacheDir string, keepTarget ManifestTarget, keepFileName string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	now := s.nowFn()
	staleTempAge := s.effectiveStaleTempAge()

	type versionBucket struct {
		version string
		newest  time.Time
		files   []string
	}
	oldBuckets := map[string]*versionBucket{}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		fullPath := filepath.Join(cacheDir, name)
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if strings.HasPrefix(name, ".tmp-") {
			if now.Sub(info.ModTime()) >= staleTempAge {
				_ = os.Remove(fullPath)
			}
			continue
		}
		version, osName, arch, _, ok := parseCacheFileName(name)
		if !ok {
			continue
		}
		if version == s.version {
			if osName == keepTarget.OS && arch == keepTarget.Arch && name != keepFileName {
				_ = os.Remove(fullPath)
			}
			continue
		}
		bucket, exists := oldBuckets[version]
		if !exists {
			bucket = &versionBucket{version: version, newest: info.ModTime()}
			oldBuckets[version] = bucket
		}
		if info.ModTime().After(bucket.newest) {
			bucket.newest = info.ModTime()
		}
		bucket.files = append(bucket.files, fullPath)
	}

	if len(oldBuckets) == 0 {
		return
	}
	buckets := make([]*versionBucket, 0, len(oldBuckets))
	for _, bucket := range oldBuckets {
		buckets = append(buckets, bucket)
	}
	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].newest.Equal(buckets[j].newest) {
			return buckets[i].version > buckets[j].version
		}
		return buckets[i].newest.After(buckets[j].newest)
	})

	keepOld := s.effectiveMaxCacheVersions() - 1
	if keepOld < 0 {
		keepOld = 0
	}
	for index, bucket := range buckets {
		if index < keepOld {
			continue
		}
		for _, path := range bucket.files {
			_ = os.Remove(path)
		}
	}
}

func cacheArtifactKey(version string, target ManifestTarget) (string, string, error) {
	sha := strings.ToLower(strings.TrimSpace(target.SHA256))
	if !safeCacheSegment(version) || !safeCacheSegment(target.OS) || !safeCacheSegment(target.Arch) {
		return "", "", errArtifactUnavailable()
	}
	if len(sha) != 64 {
		return "", "", errArtifactUnavailable()
	}
	if _, err := hex.DecodeString(sha); err != nil {
		return "", "", errArtifactUnavailable()
	}
	name := fmt.Sprintf("podgents-agent-%s-%s-%s-%s.tar.gz", version, target.OS, target.Arch, sha)
	return name, sha, nil
}

func parseCacheFileName(name string) (version, osName, arch, sha string, ok bool) {
	const prefix = "podgents-agent-"
	const suffix = ".tar.gz"
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return "", "", "", "", false
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
	// Parse from the right so versions containing prerelease hyphens remain intact.
	idx := strings.LastIndexByte(trimmed, '-')
	if idx <= 0 {
		return "", "", "", "", false
	}
	sha = trimmed[idx+1:]
	if len(sha) != 64 {
		return "", "", "", "", false
	}
	if _, err := hex.DecodeString(sha); err != nil {
		return "", "", "", "", false
	}
	trimmed = trimmed[:idx]

	idx = strings.LastIndexByte(trimmed, '-')
	if idx <= 0 {
		return "", "", "", "", false
	}
	arch = trimmed[idx+1:]
	trimmed = trimmed[:idx]

	idx = strings.LastIndexByte(trimmed, '-')
	if idx <= 0 {
		return "", "", "", "", false
	}
	osName = trimmed[idx+1:]
	version = trimmed[:idx]
	if version == "" || osName == "" || arch == "" {
		return "", "", "", "", false
	}
	return version, osName, arch, sha, true
}

func safeCacheSegment(value string) bool {
	if value == "" || strings.Contains(value, "..") || strings.ContainsAny(value, `/\`) {
		return false
	}
	for _, r := range value {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func isNotFoundAPIError(err error) bool {
	var apiErr v1.APIError
	return errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound
}

// idleTimeoutReader triggers onTimeout if no bytes are read within timeout,
// letting slow active downloads complete while aborting stalled connections.
type idleTimeoutReader struct {
	reader  io.ReadCloser
	timeout time.Duration

	mu     sync.Mutex
	timer  *time.Timer
	closed bool
}

func newIdleTimeoutReader(reader io.ReadCloser, timeout time.Duration, onTimeout func()) io.ReadCloser {
	if timeout <= 0 || onTimeout == nil {
		return reader
	}
	return &idleTimeoutReader{
		reader:  reader,
		timeout: timeout,
		timer:   time.AfterFunc(timeout, onTimeout),
	}
}

func (r *idleTimeoutReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.mu.Lock()
		if !r.closed && r.timer != nil {
			r.timer.Reset(r.timeout)
		}
		r.mu.Unlock()
	}
	return n, err
}

func (r *idleTimeoutReader) Close() error {
	r.mu.Lock()
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()
	return r.reader.Close()
}
