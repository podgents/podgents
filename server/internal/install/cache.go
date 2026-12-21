package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

// artifactCacheSpec encapsulates verified on-disk artifact caching, singleflight download
// coalescing, idle timeouts, and version pruning shared by remote artifact sources.
type artifactCacheSpec struct {
	version          string
	cacheDir         string
	logger           *slog.Logger
	now              func() time.Time
	idleTimeout      time.Duration
	downloadTimeout  time.Duration
	maxCacheVersions int
	staleTempAge     time.Duration
}

func (c artifactCacheSpec) log() *slog.Logger {
	if c.logger != nil {
		return c.logger
	}
	return slog.Default()
}

func (c artifactCacheSpec) effectiveIdleTimeout() time.Duration {
	if c.idleTimeout > 0 {
		return c.idleTimeout
	}
	return defaultDownloadIdleTimeout
}

func (c artifactCacheSpec) effectiveDownloadTimeout() time.Duration {
	if c.downloadTimeout > 0 {
		return c.downloadTimeout
	}
	return defaultDownloadMaxDuration
}

func (c artifactCacheSpec) effectiveMaxCacheVersions() int {
	if c.maxCacheVersions > 0 {
		return c.maxCacheVersions
	}
	return defaultCacheMaxVersions
}

func (c artifactCacheSpec) effectiveStaleTempAge() time.Duration {
	if c.staleTempAge > 0 {
		return c.staleTempAge
	}
	return defaultStaleTempAge
}

func (c artifactCacheSpec) openOrDownload(
	ctx context.Context,
	lifecycleCtx context.Context,
	downloads *singleflight.Group,
	target ManifestTarget,
	openStream func(ctx context.Context) (io.ReadCloser, error),
) (io.ReadCloser, error) {
	cacheName, sha, err := cacheArtifactKey(c.version, target)
	if err != nil {
		return nil, err
	}
	if target.Size > maxArtifactBytes {
		return nil, errArtifactUnavailable()
	}
	cacheDir := defaultCacheDir(c.cacheDir)
	cachePath := filepath.Join(cacheDir, cacheName)
	if file, ok := c.openCached(cachePath, target.Size); ok {
		return file, nil
	}

	// Singleflight coalesces concurrent requests for the same artifact and detaches the
	// upstream fetch from individual caller contexts so client disconnects do not abort cache fill.
	ch := downloads.DoChan(cacheName, func() (any, error) {
		return nil, c.ensureCached(lifecycleCtx, target, sha, cacheDir, cacheName, cachePath, openStream)
	})
	select {
	case <-ctx.Done():
		return nil, errUpstream
	case result := <-ch:
		if result.Err != nil {
			return nil, result.Err
		}
	}
	file, ok := c.openCached(cachePath, target.Size)
	if !ok {
		return nil, errUpstream
	}
	return file, nil
}

func (c artifactCacheSpec) ensureCached(
	lifecycleCtx context.Context,
	target ManifestTarget,
	sha, cacheDir, cacheName, cachePath string,
	openStream func(ctx context.Context) (io.ReadCloser, error),
) error {
	if file, ok := c.openCached(cachePath, target.Size); ok {
		_ = file.Close()
		return nil
	}

	dlCtx, dlCancel := context.WithTimeout(lifecycleCtx, c.effectiveDownloadTimeout())
	defer dlCancel()

	reqCtx, reqCancel := context.WithCancel(dlCtx)
	defer reqCancel()

	body, err := openStream(reqCtx)
	if err != nil {
		return err
	}
	guardedBody := newIdleTimeoutReader(body, c.effectiveIdleTimeout(), reqCancel)
	defer func() { _ = guardedBody.Close() }()

	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		c.log().Warn("install_artifact_cache_dir_failed", "error", err.Error())
		return errUpstream
	}

	tmpFile, err := os.CreateTemp(cacheDir, ".tmp-"+cacheName+".*")
	if err != nil {
		c.log().Warn("install_artifact_cache_temp_failed", "error", err.Error())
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

	hasher := sha256.New()
	limit := int64(maxArtifactBytes) + 1
	if target.Size > 0 {
		limit = target.Size + 1
	}
	written, err := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(guardedBody, limit))
	if err != nil {
		c.log().Warn("install_artifact_upstream_copy_failed",
			"version", c.version, "os", target.OS, "arch", target.Arch, "written", written, "error", err.Error())
		return errUpstream
	}
	if target.Size > 0 && written != target.Size {
		c.log().Warn("install_artifact_size_mismatch",
			"version", c.version, "os", target.OS, "arch", target.Arch, "written", written, "expected", target.Size)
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
		c.log().Warn("install_artifact_checksum_mismatch",
			"version", c.version, "os", target.OS, "arch", target.Arch)
		return errArtifactUnavailable()
	}

	if err := tmpFile.Sync(); err != nil {
		c.log().Warn("install_artifact_cache_sync_failed", "error", err.Error())
		return errUpstream
	}
	if err := tmpFile.Close(); err != nil {
		c.log().Warn("install_artifact_cache_close_failed", "error", err.Error())
		return errUpstream
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		c.log().Warn("install_artifact_cache_chmod_failed", "error", err.Error())
		return errUpstream
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		c.log().Warn("install_artifact_cache_rename_failed", "error", err.Error())
		return errUpstream
	}
	committed = true
	c.pruneCache(cacheDir, target, cacheName)
	return nil
}

func (c artifactCacheSpec) openCached(cachePath string, expectedSize int64) (*os.File, bool) {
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

func (c artifactCacheSpec) pruneCache(cacheDir string, keepTarget ManifestTarget, keepFileName string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	now := resolveNow(c.now)
	staleTempAge := c.effectiveStaleTempAge()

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
		if version == c.version {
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

	keepOld := c.effectiveMaxCacheVersions() - 1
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
	if !safeCacheSegment(version) || !safeCacheSegment(target.OS) || !safeCacheSegment(target.Arch) || !isValidSHA256(sha) {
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
	if !isValidSHA256(sha) {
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
