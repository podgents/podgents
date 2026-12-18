package install

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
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

// Artifact source errors mapped to existing contract error codes.
var (
	errSourceUnconfigured = v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "artifact_source_unconfigured"})
	errUpstream           = v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "artifact_upstream_failed"})
)

func errArtifactUnavailable() v1.APIError {
	return v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "artifact_unavailable"})
}

func isNotFoundAPIError(err error) bool {
	var apiErr v1.APIError
	return errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound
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

func resolveHTTPClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return newMetadataHTTPClient()
}

func resolveDownloadClient(downloadClient, baseClient *http.Client) *http.Client {
	if downloadClient != nil {
		return downloadClient
	}
	return newDownloadHTTPClient(baseClient)
}

func resolveNow(now func() time.Time) time.Time {
	if now != nil {
		return now()
	}
	return time.Now().UTC()
}

// artifactSource abstracts where the manifest and artifacts for a pinned version are fetched.
type artifactSource interface {
	Manifest(ctx context.Context) (Manifest, error)
	Open(ctx context.Context, target ManifestTarget) (io.ReadCloser, error)
}

// dirSource reads release artifacts from a local directory.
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

// lifecycleState manages a lazily initialized background context shared across remote fetches.
type lifecycleState struct {
	baseOnce   sync.Once
	baseCtx    context.Context
	baseCancel context.CancelFunc
}

func (l *lifecycleState) lifecycleContext() context.Context {
	l.baseOnce.Do(func() {
		l.baseCtx, l.baseCancel = context.WithCancel(context.Background())
	})
	return l.baseCtx
}

// Close cancels any in-flight background downloads started by this source.
func (l *lifecycleState) Close() {
	l.baseOnce.Do(func() {
		l.baseCtx, l.baseCancel = context.WithCancel(context.Background())
	})
	l.baseCancel()
}

// manifestCache deduplicates and caches manifest fetches with TTL expiry.
type manifestCache struct {
	mu             sync.Mutex
	manifestAt     time.Time
	cachedManifest *Manifest
	manifestError  error
	metaGroup      singleflight.Group
}

func (c *manifestCache) getCached(ttl time.Duration, now func() time.Time) (Manifest, error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ttl <= 0 || c.manifestAt.IsZero() || resolveNow(now).Sub(c.manifestAt) >= ttl {
		return Manifest{}, nil, false
	}
	if c.manifestError != nil {
		return Manifest{}, c.manifestError, true
	}
	if c.cachedManifest != nil {
		return cloneManifest(*c.cachedManifest), nil, true
	}
	return Manifest{}, nil, false
}

func (c *manifestCache) getOrFetch(
	ctx context.Context,
	lifecycleCtx context.Context,
	ttl time.Duration,
	now func() time.Time,
	cacheNotFound bool,
	fetch func(metaCtx context.Context) (Manifest, error),
) (Manifest, error) {
	if manifest, err, ok := c.getCached(ttl, now); ok {
		return manifest, err
	}
	ch := c.metaGroup.DoChan("manifest", func() (any, error) {
		if manifest, err, ok := c.getCached(ttl, now); ok {
			return manifest, err
		}
		metaCtx, cancel := context.WithTimeout(lifecycleCtx, defaultMetadataTimeout)
		defer cancel()
		manifest, err := fetch(metaCtx)
		if ttl > 0 {
			c.mu.Lock()
			if err == nil {
				copied := cloneManifest(manifest)
				c.cachedManifest = &copied
				c.manifestError = nil
				c.manifestAt = resolveNow(now)
			} else if cacheNotFound && isNotFoundAPIError(err) {
				c.cachedManifest = nil
				c.manifestError = err
				c.manifestAt = resolveNow(now)
			}
			c.mu.Unlock()
		}
		if err != nil {
			return Manifest{}, err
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

func cloneManifest(manifest Manifest) Manifest {
	if len(manifest.Targets) > 0 {
		targets := make([]ManifestTarget, len(manifest.Targets))
		copy(targets, manifest.Targets)
		manifest.Targets = targets
	}
	return manifest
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
