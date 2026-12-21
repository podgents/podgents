package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const testDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func testManifest() Manifest {
	return Manifest{
		Version:          "0.1.3",
		MinDaemonVersion: "0.1.0",
		Targets: []ManifestTarget{
			{OS: "darwin", Arch: "arm64", Size: 10, SHA256: testDigest},
			{OS: "linux", Arch: "amd64", Size: 20, SHA256: testDigest},
			{OS: "linux", Arch: "arm64", Size: 30, SHA256: testDigest},
		},
	}
}

func TestManifestValidateRejectsNonAllowlistAndBadDigest(t *testing.T) {
	if err := testManifest().Validate(DefaultTargets); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	cases := map[string]Manifest{
		"intel mac": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "darwin", Arch: "amd64", Size: 1, SHA256: testDigest},
		}},
		"duplicate": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: testDigest},
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: testDigest},
		}},
		"bad sha": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: "zz"},
		}},
		"zero size": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 0, SHA256: testDigest},
		}},
		"no version": {Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: testDigest},
		}},
	}
	for name, manifest := range cases {
		if err := manifest.Validate(DefaultTargets); err == nil {
			t.Fatalf("%s: invalid manifest must be rejected", name)
		}
	}
}

func TestValidatePublicURLRejectsUnreachableValues(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		environment string
		wantReason  string
	}{
		{"empty", "", "production", "public_url_unconfigured"},
		{"loopback", "https://127.0.0.1:8080", "production", "public_url_loopback"},
		{"localhost", "https://localhost", "production", "public_url_loopback"},
		{"plain http", "http://podgents.example.com", "production", "public_url_requires_https"},
		{"whitespace", "https://podgents.example.com/ path", "production", "public_url_invalid"},
		{"no host", "https://", "production", "public_url_invalid"},
	}
	for _, testCase := range cases {
		err := ValidatePublicURL(testCase.raw, testCase.environment)
		if err == nil {
			t.Fatalf("%s: %q must be rejected", testCase.name, testCase.raw)
		}
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("%s: expected contract error, got %T", testCase.name, err)
		}
		if apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("%s: code = %s, want unavailable", testCase.name, apiErr.Code)
		}
		if apiErr.Details["reason"] != testCase.wantReason {
			t.Fatalf("%s: reason = %v, want %s", testCase.name, apiErr.Details["reason"], testCase.wantReason)
		}
	}
	for _, allowed := range []string{"https://podgents.example.com", "http://localhost:8080/"} {
		environment := "production"
		if strings.HasPrefix(allowed, "http://") {
			environment = "dev"
		}
		if err := ValidatePublicURL(allowed, environment); err != nil {
			t.Fatalf("%q should be accepted in %s: %v", allowed, environment, err)
		}
	}
}

func TestInstallCommandIsSingleLineAndCarriesWorkspace(t *testing.T) {
	service := New(nil, Options{
		PublicURL: "https://podgents.example.com/", Environment: "production",
		Version: "0.1.3", LocalDir: t.TempDir(),
	})
	if !service.Configured() {
		t.Fatal("local artifact directory must count as a configured source")
	}
	command, err := service.InstallCommand("ws-1", "tok-1")
	if err != nil {
		t.Fatalf("install command: %v", err)
	}
	if strings.Contains(command, "\n") {
		t.Fatalf("install command must be single-line: %q", command)
	}
	for _, want := range []string{
		"curl -fsSL https://podgents.example.com/install.sh",
		"--server https://podgents.example.com",
		"--workspace ws-1",
		"--token tok-1",
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("install command missing %q: %s", want, command)
		}
	}
	// No GitHub URL or repository credential is emitted; the installer only talks to the control plane.
	if strings.Contains(command, "github.com") {
		t.Fatalf("install command must not point at GitHub: %s", command)
	}
}

func TestUnconfiguredServiceFailsClosed(t *testing.T) {
	for name, options := range map[string]Options{
		"no version":   {PublicURL: "https://podgents.example.com", LocalDir: t.TempDir()},
		"latest":       {PublicURL: "https://podgents.example.com", Version: "latest", LocalDir: t.TempDir()},
		"no source":    {PublicURL: "https://podgents.example.com", Version: "0.1.3"},
		"empty config": {},
	} {
		service := New(nil, options)
		if service.Configured() {
			t.Fatalf("%s: service must not be configured", name)
		}
		if _, err := service.Manifest(context.Background(), "tok"); err == nil {
			t.Fatalf("%s: manifest must fail closed", name)
		}
	}
}

func TestDeriveSessionStatePriority(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	used := now.Add(-time.Minute)
	reused := StageReusedExisting
	future := now.Add(10 * time.Minute)
	past := now.Add(-time.Minute)
	machineID := "machine-1"

	cases := []struct {
		name      string
		record    tokenRecord
		machineID *string
		revoked   *time.Time
		want      string
	}{
		{"revoked wins", tokenRecord{ExpiresAt: future, UsedAt: &used}, &machineID, &past, StateRevoked},
		{"reused is terminal", tokenRecord{ExpiresAt: past, Stage: &reused}, &machineID, nil, StateReused},
		{"enrolled", tokenRecord{ExpiresAt: past, UsedAt: &used}, &machineID, nil, StateEnrolled},
		{"expired", tokenRecord{ExpiresAt: past}, nil, nil, StateExpired},
		{"pending", tokenRecord{ExpiresAt: future}, nil, nil, StatePending},
	}
	for _, testCase := range cases {
		got := deriveSessionState(testCase.record, testCase.machineID, testCase.revoked, now)
		if got != testCase.want {
			t.Fatalf("%s: state = %s, want %s", testCase.name, got, testCase.want)
		}
	}
}

func TestDeriveMachineStateUsesServerObservation(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	recent := now.Add(-30 * time.Second)
	stale := now.Add(-5 * time.Minute)
	revoked := now.Add(-time.Hour)
	unknown := "unknown"
	if got := deriveMachineState(&unknown, nil, nil, now, 90*time.Second); got != "unknown" {
		t.Fatalf("no heartbeat yet = %s, want unknown", got)
	}
	if got := deriveMachineState(&unknown, &recent, nil, now, 90*time.Second); got != "online" {
		t.Fatalf("recent heartbeat = %s, want online", got)
	}
	if got := deriveMachineState(&unknown, &stale, nil, now, 90*time.Second); got != "offline" {
		t.Fatalf("stale heartbeat = %s, want offline", got)
	}
	if got := deriveMachineState(&unknown, &recent, &revoked, now, 90*time.Second); got != "offline" {
		t.Fatalf("revoked machine = %s, want offline", got)
	}
}

func TestDirSourceServesManifestAndArtifact(t *testing.T) {
	dir := t.TempDir()
	manifest := testManifest()
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), mustJSON(t, manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	body := []byte("tarball-bytes")
	if err := os.WriteFile(filepath.Join(dir, ArtifactName("0.1.3", "linux", "amd64")), body, 0o600); err != nil {
		t.Fatal(err)
	}
	source := &dirSource{dir: dir, version: "0.1.3"}
	got, err := source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if got.Version != "0.1.3" || len(got.Targets) != 3 {
		t.Fatalf("unexpected manifest: %+v", got)
	}
	reader, err := source.Open(context.Background(), ManifestTarget{OS: "linux", Arch: "amd64", Size: 13, SHA256: testDigest})
	if err != nil {
		t.Fatalf("open artifact: %v", err)
	}
	defer func() { _ = reader.Close() }()
	data, _ := io.ReadAll(reader)
	if string(data) != string(body) {
		t.Fatalf("artifact bytes = %q", data)
	}
	if _, err := source.Open(context.Background(), ManifestTarget{OS: "linux", Arch: "arm64"}); err == nil {
		t.Fatal("missing artifact must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
			t.Fatalf("missing artifact error = %v, want not_found", err)
		}
	}
}

func TestDirSourceMissingManifestFailsClosed(t *testing.T) {
	source := &dirSource{dir: t.TempDir(), version: "0.1.3"}
	_, err := source.Manifest(context.Background())
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
		t.Fatalf("missing manifest error = %v, want not_found(artifact_unavailable)", err)
	}
}

func TestGithubSourceReadsPrivateRelease(t *testing.T) {
	artifactBody := []byte("github-artifact-1234")
	artifactSum := sha256Hex(artifactBody)
	manifest := testManifest()
	manifest.Targets[1] = ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum}
	manifestBody := mustJSON(t, manifest)

	var sawToken string
	var assetHits atomic.Int32
	var api *httptest.Server
	api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token := r.Header.Get("Authorization"); token != "" {
			sawToken = token
		}
		switch r.URL.Path {
		case "/repos/podgents/podgents/releases/tags/v0.1.3":
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.3","assets":[` +
				`{"name":"manifest.json","size":` + itoa(len(manifestBody)) + `,"url":"` + api.URL + `/assets/1"},` +
				`{"name":"podgents-agent-0.1.3-linux-amd64.tar.gz","size":` + itoa(len(artifactBody)) + `,"url":"` + api.URL + `/assets/2"}` +
				`]}`))
		case "/assets/1":
			_, _ = w.Write(manifestBody)
		case "/assets/2":
			assetHits.Add(1)
			_, _ = w.Write(artifactBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	source := &githubSource{
		repo: "podgents/podgents", token: "pat-secret", version: "0.1.3",
		client: api.Client(), apiBase: api.URL, ttl: time.Minute, cacheDir: t.TempDir(),
	}
	defer source.Close()

	gotManifest, err := source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("github manifest: %v", err)
	}
	if gotManifest.Version != "0.1.3" {
		t.Fatalf("manifest version = %s", gotManifest.Version)
	}
	target, ok := gotManifest.Target("linux", "amd64")
	if !ok {
		t.Fatal("linux/amd64 must be in the manifest")
	}
	reader, err := source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("github artifact: %v", err)
	}
	if _, seekable := reader.(io.ReadSeeker); !seekable {
		t.Fatal("cached github artifact reader must support seeking for Range requests")
	}
	data, _ := io.ReadAll(reader)
	_ = reader.Close()
	if string(data) != string(artifactBody) {
		t.Fatalf("artifact bytes = %q", data)
	}
	if sawToken != "Bearer pat-secret" {
		t.Fatalf("repository credential must be sent to GitHub only, saw %q", sawToken)
	}

	// Second Open must hit the local disk cache without requesting GitHub again.
	reader2, err := source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("cached github artifact: %v", err)
	}
	data2, _ := io.ReadAll(reader2)
	_ = reader2.Close()
	if string(data2) != string(artifactBody) {
		t.Fatalf("cached artifact bytes = %q", data2)
	}
	if hits := assetHits.Load(); hits != 1 {
		t.Fatalf("asset download hits = %d, want 1", hits)
	}
}

func TestGithubSourceSeparatesMetadataAndDownloadTimeouts(t *testing.T) {
	artifactBody := []byte(strings.Repeat("slow-chunk-", 32))
	artifactSum := sha256Hex(artifactBody)
	manifest := testManifest()
	manifest.Targets[1] = ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum}
	manifestBody := mustJSON(t, manifest)

	var delayManifest atomic.Bool
	var api *httptest.Server
	api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/podgents/podgents/releases/tags/v0.1.3":
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.3","assets":[` +
				`{"name":"manifest.json","size":` + itoa(len(manifestBody)) + `,"url":"` + api.URL + `/assets/1"},` +
				`{"name":"podgents-agent-0.1.3-linux-amd64.tar.gz","size":` + itoa(len(artifactBody)) + `,"url":"` + api.URL + `/assets/2"}` +
				`]}`))
		case "/assets/1":
			if delayManifest.Load() {
				time.Sleep(180 * time.Millisecond)
			}
			_, _ = w.Write(manifestBody)
		case "/assets/2":
			flusher, _ := w.(http.Flusher)
			w.WriteHeader(http.StatusOK)
			// Stream slowly in small chunks so total transfer exceeds the metadata timeout.
			const chunk = 64
			for offset := 0; offset < len(artifactBody); offset += chunk {
				end := offset + chunk
				if end > len(artifactBody) {
					end = len(artifactBody)
				}
				_, _ = w.Write(artifactBody[offset:end])
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(35 * time.Millisecond)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	// Verify default New() separates metadata client timeout from download client timeout.
	defaultService := New(nil, Options{Version: "0.1.3", GitHubRepo: "podgents/podgents", CacheDir: t.TempDir()})
	defer defaultService.Close()
	defaultGH, ok := defaultService.source.(*githubSource)
	if !ok {
		t.Fatalf("expected githubSource, got %T", defaultService.source)
	}
	if defaultGH.client.Timeout <= 0 {
		t.Fatalf("metadata client timeout = %v, want > 0", defaultGH.client.Timeout)
	}
	if defaultGH.downloadClient.Timeout != 0 {
		t.Fatalf("download client timeout = %v, want 0", defaultGH.downloadClient.Timeout)
	}

	metaClient := api.Client()
	metaClient.Timeout = 80 * time.Millisecond
	service := New(nil, Options{
		Version:    "0.1.3",
		GitHubRepo: "podgents/podgents",
		CacheDir:   t.TempDir(),
		HTTPClient: metaClient,
	})
	defer service.Close()
	source := service.source.(*githubSource)
	source.apiBase = api.URL
	source.ttl = 0

	// Slow metadata fetch exceeds metadata timeout and fails.
	delayManifest.Store(true)
	if _, err := source.Manifest(context.Background()); err == nil {
		t.Fatal("slow metadata fetch must honor short metadata timeout")
	}

	// Fast metadata succeeds, and slow artifact transfer (>200ms) succeeds despite 80ms metadata timeout.
	delayManifest.Store(false)
	gotManifest, err := source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	target, _ := gotManifest.Target("linux", "amd64")
	reader, err := source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("slow binary download must not hit metadata timeout: %v", err)
	}
	defer func() { _ = reader.Close() }()
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	if string(got) != string(artifactBody) {
		t.Fatalf("artifact bytes mismatch: got %d bytes, want %d", len(got), len(artifactBody))
	}
}

func TestGithubSourceSingleflightAndDetachedCacheFill(t *testing.T) {
	artifactBody := []byte("concurrent-cached-payload-0123456789")
	artifactSum := sha256Hex(artifactBody)
	manifest := testManifest()
	manifest.Targets[1] = ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum}
	manifestBody := mustJSON(t, manifest)

	var assetHits atomic.Int32
	started := make(chan struct{}, 1)
	releaseDownload := make(chan struct{})
	var api *httptest.Server
	api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/podgents/podgents/releases/tags/v0.1.3":
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.3","assets":[` +
				`{"name":"manifest.json","size":` + itoa(len(manifestBody)) + `,"url":"` + api.URL + `/assets/1"},` +
				`{"name":"podgents-agent-0.1.3-linux-amd64.tar.gz","size":` + itoa(len(artifactBody)) + `,"url":"` + api.URL + `/assets/2"}` +
				`]}`))
		case "/assets/1":
			_, _ = w.Write(manifestBody)
		case "/assets/2":
			assetHits.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			<-releaseDownload
			_, _ = w.Write(artifactBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	cacheDir := t.TempDir()
	source := &githubSource{
		repo: "podgents/podgents", version: "0.1.3",
		client: api.Client(), apiBase: api.URL, ttl: time.Minute, cacheDir: cacheDir,
	}
	defer source.Close()
	target := manifest.Targets[1]

	// First caller cancels before upstream finishes; background singleflight must still populate cache.
	ctx1, cancel1 := context.WithCancel(context.Background())
	errCh1 := make(chan error, 1)
	go func() {
		_, err := source.Open(ctx1, target)
		errCh1 <- err
	}()
	<-started
	cancel1()
	if err := <-errCh1; err == nil {
		t.Fatal("canceled caller must fail promptly")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("canceled caller err = %v, want unavailable", err)
		}
	}

	// Multiple concurrent callers attach to the same in-flight download.
	const callers = 6
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reader, err := source.Open(context.Background(), target)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = reader.Close() }()
			data, err := io.ReadAll(reader)
			if err != nil {
				errs <- err
				return
			}
			if string(data) != string(artifactBody) {
				errs <- errors.New("payload mismatch")
			}
		}()
	}
	close(releaseDownload)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent caller failed: %v", err)
	}
	if hits := assetHits.Load(); hits != 1 {
		t.Fatalf("upstream asset hits = %d, want 1", hits)
	}

	// Ensure no leftover temp files exist and cache survives even without upstream access.
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("readdir cache: %v", err)
	}
	if len(entries) != 1 || strings.HasPrefix(entries[0].Name(), ".tmp-") {
		t.Fatalf("unexpected cache entries: %v", entries)
	}
}

func TestGithubSourceRejectsCorruptOrTruncatedDownload(t *testing.T) {
	goodBody := []byte("expected-artifact-payload")
	goodSum := sha256Hex(goodBody)
	var mode atomic.Int32 // 0=bad sha, 1=truncated, 2=stalled
	var api *httptest.Server
	api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/podgents/podgents/releases/tags/v0.1.3":
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.3","assets":[` +
				`{"name":"podgents-agent-0.1.3-linux-amd64.tar.gz","size":` + itoa(len(goodBody)) + `,"url":"` + api.URL + `/assets/2"}` +
				`]}`))
		case "/assets/2":
			switch mode.Load() {
			case 0:
				_, _ = w.Write([]byte("corrupted-artifact-payloa"))
			case 1:
				_, _ = w.Write(goodBody[:10])
			case 2:
				w.WriteHeader(http.StatusOK)
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				<-r.Context().Done()
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	cacheDir := t.TempDir()
	source := &githubSource{
		repo: "podgents/podgents", version: "0.1.3",
		client: api.Client(), apiBase: api.URL, ttl: time.Minute,
		cacheDir: cacheDir, idleTimeout: 100 * time.Millisecond,
	}
	defer source.Close()
	target := ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(goodBody)), SHA256: goodSum}

	// Bad checksum fails closed with not_found(artifact_unavailable) and leaves no cache files.
	mode.Store(0)
	if _, err := source.Open(context.Background(), target); err == nil {
		t.Fatal("checksum mismatch must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
			t.Fatalf("checksum mismatch err = %v, want not_found", err)
		}
	}

	// Truncated response fails with unavailable(artifact_upstream_failed).
	mode.Store(1)
	if _, err := source.Open(context.Background(), target); err == nil {
		t.Fatal("truncated download must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("truncated err = %v, want unavailable", err)
		}
	}

	// Stalled connection triggers idle timeout and fails with unavailable.
	mode.Store(2)
	if _, err := source.Open(context.Background(), target); err == nil {
		t.Fatal("stalled download must time out")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("stalled err = %v, want unavailable", err)
		}
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("readdir cache: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed downloads must leave cache dir empty, found %d entries", len(entries))
	}
}

func TestGithubSourcePrunesOldCachedVersions(t *testing.T) {
	artifactBody := []byte("current-release-bytes")
	artifactSum := sha256Hex(artifactBody)
	var api *httptest.Server
	api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/podgents/podgents/releases/tags/v0.1.3":
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.3","assets":[` +
				`{"name":"podgents-agent-0.1.3-linux-amd64.tar.gz","size":` + itoa(len(artifactBody)) + `,"url":"` + api.URL + `/assets/2"}` +
				`]}`))
		case "/assets/2":
			_, _ = w.Write(artifactBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cacheDir := t.TempDir()
	writeCached := func(name string, modTime time.Time) string {
		path := filepath.Join(cacheDir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
		return path
	}

	v010 := writeCached("podgents-agent-0.1.0-linux-amd64-"+testDigest+".tar.gz", now.Add(-3*time.Hour))
	v011 := writeCached("podgents-agent-0.1.1-linux-amd64-"+testDigest+".tar.gz", now.Add(-2*time.Hour))
	v012 := writeCached("podgents-agent-0.1.2-linux-amd64-"+testDigest+".tar.gz", now.Add(-1*time.Hour))
	v013Stale := writeCached("podgents-agent-0.1.3-linux-amd64-"+testDigest+".tar.gz", now.Add(-30*time.Minute))
	v013Darwin := writeCached("podgents-agent-0.1.3-darwin-arm64-"+testDigest+".tar.gz", now.Add(-30*time.Minute))
	staleTmp := writeCached(".tmp-podgents-agent-0.1.3-stale", now.Add(-3*time.Hour))
	freshTmp := writeCached(".tmp-podgents-agent-0.1.3-fresh", now.Add(-5*time.Minute))

	source := &githubSource{
		repo: "podgents/podgents", version: "0.1.3",
		client: api.Client(), apiBase: api.URL, ttl: time.Minute,
		cacheDir: cacheDir, maxCacheVersions: 2, staleTempAge: 2 * time.Hour,
		now: func() time.Time { return now },
	}
	defer source.Close()

	reader, err := source.Open(context.Background(), ManifestTarget{
		OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = reader.Close()

	mustExist := []string{
		filepath.Join(cacheDir, "podgents-agent-0.1.3-linux-amd64-"+artifactSum+".tar.gz"),
		v013Darwin,
		v012,
		freshTmp,
	}
	for _, path := range mustExist {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected %s to remain cached: %v", filepath.Base(path), err)
		}
	}
	mustRemove := []string{v010, v011, v013Stale, staleTmp}
	for _, path := range mustRemove {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be pruned, stat err = %v", filepath.Base(path), err)
		}
	}
}

func TestGithubSourceWithoutReleaseIsUnavailable(t *testing.T) {
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer api.Close()
	source := &githubSource{repo: "o/r", version: "0.1.3", client: api.Client(), apiBase: api.URL}
	_, err := source.Manifest(context.Background())
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
		t.Fatalf("missing release error = %v, want not_found", err)
	}
}

func TestSourcePrecedenceAndBaseURLValidation(t *testing.T) {
	// local_dir wins over base_url and github_repo.
	localSvc := New(nil, Options{
		Version: "0.1.3", LocalDir: t.TempDir(), BaseURL: "https://dl.podgents.com/releases", GitHubRepo: "podgents/podgents",
	})
	if _, ok := localSvc.source.(*dirSource); !ok {
		t.Fatalf("expected dirSource when local_dir is set, got %T", localSvc.source)
	}

	// base_url wins over default github_repo.
	mirrorSvc := New(nil, Options{
		Version: "0.1.3", BaseURL: "https://dl.podgents.com/releases/", GitHubRepo: "podgents/podgents", CacheDir: t.TempDir(),
	})
	defer mirrorSvc.Close()
	mirror, ok := mirrorSvc.source.(*httpMirrorSource)
	if !ok {
		t.Fatalf("expected httpMirrorSource when base_url is set, got %T", mirrorSvc.source)
	}
	if mirror.baseURL != "https://dl.podgents.com/releases" {
		t.Fatalf("trimmed baseURL = %q", mirror.baseURL)
	}
	if mirror.client.Timeout <= 0 {
		t.Fatalf("metadata client timeout = %v, want > 0", mirror.client.Timeout)
	}
	if mirror.downloadClient.Timeout != 0 {
		t.Fatalf("download client timeout = %v, want 0", mirror.downloadClient.Timeout)
	}

	// Invalid base_url fails closed instead of falling back to GitHub.
	badSvc := New(nil, Options{
		Version: "0.1.3", BaseURL: "ftp://invalid.example.com/releases", GitHubRepo: "podgents/podgents",
	})
	if badSvc.Configured() {
		t.Fatal("invalid base_url must fail closed")
	}
}

func TestHTTPMirrorSourceVersionedLayoutVerifyAndCache(t *testing.T) {
	artifactBody := []byte("mirror-versioned-artifact-payload")
	artifactSum := sha256Hex(artifactBody)
	manifest := testManifest()
	manifest.Targets[1] = ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum}
	manifestBody := mustJSON(t, manifest)

	var manifestHits, artifactHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("mirror source must not send Authorization header")
		}
		switch r.URL.Path {
		case "/releases/v0.1.3/manifest.json":
			manifestHits.Add(1)
			_, _ = w.Write(manifestBody)
		case "/releases/v0.1.3/podgents-agent-0.1.3-linux-amd64.tar.gz":
			artifactHits.Add(1)
			_, _ = w.Write(artifactBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	svc := New(nil, Options{
		Version:    "0.1.3",
		BaseURL:    srv.URL + "/releases/",
		CacheDir:   cacheDir,
		HTTPClient: srv.Client(),
	})
	defer svc.Close()

	gotManifest, err := svc.source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("mirror manifest: %v", err)
	}
	if gotManifest.Version != "0.1.3" {
		t.Fatalf("manifest version = %q", gotManifest.Version)
	}
	// Cached manifest avoids duplicate upstream hit.
	if _, err := svc.source.Manifest(context.Background()); err != nil {
		t.Fatalf("cached mirror manifest: %v", err)
	}
	if hits := manifestHits.Load(); hits != 1 {
		t.Fatalf("manifest hits = %d, want 1", hits)
	}

	target, _ := gotManifest.Target("linux", "amd64")
	reader, err := svc.source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("mirror open: %v", err)
	}
	if _, seekable := reader.(io.ReadSeeker); !seekable {
		t.Fatal("cached mirror artifact reader must support seeking")
	}
	gotBytes, _ := io.ReadAll(reader)
	_ = reader.Close()
	if string(gotBytes) != string(artifactBody) {
		t.Fatalf("artifact bytes = %q, want %q", gotBytes, artifactBody)
	}

	// Second Open serves from local disk cache without re-downloading.
	reader2, err := svc.source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("cached mirror open: %v", err)
	}
	gotBytes2, _ := io.ReadAll(reader2)
	_ = reader2.Close()
	if string(gotBytes2) != string(artifactBody) {
		t.Fatalf("cached artifact bytes = %q", gotBytes2)
	}
	if hits := artifactHits.Load(); hits != 1 {
		t.Fatalf("artifact hits = %d, want 1", hits)
	}
}

func TestHTTPMirrorSourceFlatLayoutAndPinnedBaseURL(t *testing.T) {
	artifactBody := []byte("mirror-flat-artifact-payload")
	artifactSum := sha256Hex(artifactBody)
	manifest := testManifest()
	manifest.Targets[1] = ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum}
	manifestBody := mustJSON(t, manifest)

	var versionedProbes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/flat/manifest.json", "/pinned/v0.1.3/manifest.json":
			_, _ = w.Write(manifestBody)
		case "/flat/podgents-agent-0.1.3-linux-amd64.tar.gz", "/pinned/v0.1.3/podgents-agent-0.1.3-linux-amd64.tar.gz":
			_, _ = w.Write(artifactBody)
		case "/pinned/v0.1.3/v0.1.3/manifest.json":
			versionedProbes.Add(1)
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Flat directory fallback ({base_url}/v{version}/manifest.json 404 -> {base_url}/manifest.json).
	flatSrc := &httpMirrorSource{
		baseURL: srv.URL + "/flat", version: "0.1.3",
		client: srv.Client(), ttl: time.Minute, cacheDir: t.TempDir(),
	}
	defer flatSrc.Close()
	gotManifest, err := flatSrc.Manifest(context.Background())
	if err != nil {
		t.Fatalf("flat manifest: %v", err)
	}
	target, _ := gotManifest.Target("linux", "amd64")
	reader, err := flatSrc.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("flat artifact: %v", err)
	}
	data, _ := io.ReadAll(reader)
	_ = reader.Close()
	if string(data) != string(artifactBody) {
		t.Fatalf("flat artifact bytes = %q", data)
	}

	// Base URL already pinned to /v{version} skips nested /v{version}/v{version}.
	pinnedSrc := &httpMirrorSource{
		baseURL: srv.URL + "/pinned/v0.1.3", version: "0.1.3",
		client: srv.Client(), ttl: time.Minute, cacheDir: t.TempDir(),
	}
	defer pinnedSrc.Close()
	if _, err := pinnedSrc.Manifest(context.Background()); err != nil {
		t.Fatalf("pinned manifest: %v", err)
	}
	if versionedProbes.Load() != 0 {
		t.Fatalf("expected 0 nested /v{version}/v{version} probes, got %d", versionedProbes.Load())
	}
}

func TestHTTPMirrorSourceRejectsCorruptTruncatedOversizedAndStalled(t *testing.T) {
	goodBody := []byte("expected-mirror-artifact-payload")
	goodSum := sha256Hex(goodBody)
	var mode atomic.Int32 // 0=bad sha, 1=truncated, 2=oversized, 3=stalled
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/v0.1.3/podgents-agent-0.1.3-linux-amd64.tar.gz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch mode.Load() {
		case 0:
			_, _ = w.Write([]byte("corrupted-mirror-artifact-payloa"))
		case 1:
			_, _ = w.Write(goodBody[:10])
		case 2:
			_, _ = w.Write(append(append([]byte(nil), goodBody...), []byte("-extra")...))
		case 3:
			w.WriteHeader(http.StatusOK)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			<-r.Context().Done()
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	source := &httpMirrorSource{
		baseURL: srv.URL + "/releases", version: "0.1.3",
		client: srv.Client(), ttl: time.Minute, cacheDir: cacheDir,
		idleTimeout: 100 * time.Millisecond,
	}
	defer source.Close()
	target := ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(goodBody)), SHA256: goodSum}

	// Bad checksum fails closed with not_found(artifact_unavailable).
	mode.Store(0)
	if _, err := source.Open(context.Background(), target); err == nil {
		t.Fatal("checksum mismatch must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
			t.Fatalf("checksum mismatch err = %v, want not_found", err)
		}
	}

	// Truncated response fails with unavailable(artifact_upstream_failed).
	mode.Store(1)
	if _, err := source.Open(context.Background(), target); err == nil {
		t.Fatal("truncated download must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("truncated err = %v, want unavailable", err)
		}
	}

	// Oversized response fails closed with not_found(artifact_unavailable).
	mode.Store(2)
	if _, err := source.Open(context.Background(), target); err == nil {
		t.Fatal("oversized download must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
			t.Fatalf("oversized err = %v, want not_found", err)
		}
	}

	// Stalled connection triggers idle timeout and fails with unavailable.
	mode.Store(3)
	if _, err := source.Open(context.Background(), target); err == nil {
		t.Fatal("stalled download must time out")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("stalled err = %v, want unavailable", err)
		}
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("readdir cache: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed downloads must leave cache dir empty, found %d entries", len(entries))
	}
}

func TestHTTPMirrorSourceSingleflightAndUpstreamErrors(t *testing.T) {
	artifactBody := []byte("mirror-concurrent-payload-0123456789")
	artifactSum := sha256Hex(artifactBody)
	manifest := testManifest()
	manifest.Targets[1] = ManifestTarget{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum}
	manifestBody := mustJSON(t, manifest)

	var manifestStatus atomic.Int32
	manifestStatus.Store(http.StatusBadGateway)
	var artifactHits atomic.Int32
	started := make(chan struct{}, 1)
	releaseDownload := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/v0.1.3/manifest.json":
			code := int(manifestStatus.Load())
			if code != http.StatusOK {
				w.WriteHeader(code)
				return
			}
			_, _ = w.Write(manifestBody)
		case "/releases/v0.1.3/podgents-agent-0.1.3-linux-amd64.tar.gz":
			artifactHits.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			<-releaseDownload
			_, _ = w.Write(artifactBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	source := &httpMirrorSource{
		baseURL: srv.URL + "/releases", version: "0.1.3",
		client: srv.Client(), ttl: time.Minute, cacheDir: cacheDir,
	}
	defer source.Close()

	// Transient 502 returns unavailable and is not cached, so recovery succeeds immediately.
	if _, err := source.Manifest(context.Background()); err == nil {
		t.Fatal("502 manifest must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("502 manifest err = %v, want unavailable", err)
		}
	}
	manifestStatus.Store(http.StatusOK)
	if _, err := source.Manifest(context.Background()); err != nil {
		t.Fatalf("recovered manifest: %v", err)
	}

	target := manifest.Targets[1]
	ctx1, cancel1 := context.WithCancel(context.Background())
	errCh1 := make(chan error, 1)
	go func() {
		_, err := source.Open(ctx1, target)
		errCh1 <- err
	}()
	<-started
	cancel1()
	if err := <-errCh1; err == nil {
		t.Fatal("canceled caller must fail promptly")
	}

	const callers = 4
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reader, err := source.Open(context.Background(), target)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = reader.Close() }()
			data, err := io.ReadAll(reader)
			if err != nil {
				errs <- err
				return
			}
			if string(data) != string(artifactBody) {
				errs <- errors.New("payload mismatch")
			}
		}()
	}
	close(releaseDownload)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent mirror caller failed: %v", err)
	}
	if hits := artifactHits.Load(); hits != 1 {
		t.Fatalf("mirror artifact hits = %d, want 1", hits)
	}
}

func TestUnsetComponentVersionsReportsManifestOnlyVersions(t *testing.T) {
	dir := t.TempDir()
	manifest := testManifest()
	manifest.ControlplaneVersion = "0.1.3.1"
	manifest.WebVersion = "0.1.3.1"
	manifest.DesktopVersion = "0.1.3-1"
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// A component the config names is reported only when the manifest disagrees, which
	// verifyComponentVersions already fails closed on; the report covers the silent case.
	unset := unsetComponentVersions(Options{LocalDir: dir, WebVersion: "0.1.3.1"})
	want := []string{"controlplane", "desktop"}
	if len(unset) != len(want) {
		t.Fatalf("unset versions = %v, want %v", unset, want)
	}
	for index, component := range want {
		if unset[index] != component {
			t.Fatalf("unset versions = %v, want %v", unset, want)
		}
	}

	// Without a local artifact directory there is no manifest to compare against.
	if got := unsetComponentVersions(Options{}); len(got) != 0 {
		t.Fatalf("no local dir must report nothing: %v", got)
	}
	// A directory without a manifest stays quiet; the request path reports it when it matters.
	if got := unsetComponentVersions(Options{LocalDir: t.TempDir()}); len(got) != 0 {
		t.Fatalf("missing manifest must report nothing: %v", got)
	}
}

func TestVerifyComponentVersionsRejectsPartialRelease(t *testing.T) {
	manifest := testManifest()
	manifest.ControlplaneVersion = "0.1.2.0"
	manifest.WebVersion = "0.1.2.0"
	manifest.DesktopVersion = "0.1.2-0"
	opts := Options{
		Version:             manifest.Version,
		ControlplaneVersion: manifest.ControlplaneVersion,
		WebVersion:          manifest.WebVersion,
		DesktopVersion:      manifest.DesktopVersion,
	}
	if err := verifyComponentVersions(manifest, opts); err != nil {
		t.Fatalf("matching versions rejected: %v", err)
	}
	// An empty configured version skips the check for that artifact.
	if err := verifyComponentVersions(manifest, Options{}); err != nil {
		t.Fatalf("unconfigured checks must pass: %v", err)
	}

	stale := opts
	stale.WebVersion = "0.1.2.1"
	err := verifyComponentVersions(manifest, stale)
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
		t.Fatalf("mismatch error = %v, want unavailable", err)
	}
	if apiErr.Details["reason"] != "artifact_manifest_component_mismatch" ||
		apiErr.Details["component"] != "web" {
		t.Fatalf("unexpected mismatch details: %+v", apiErr.Details)
	}
}

func TestManifestValidateAcceptsComponentVersionShapes(t *testing.T) {
	for name, version := range map[string]string{
		"daemon":       "0.1.2.4",
		"controlplane": "0.1.2.3",
		"web":          "0.1.2.5",
		"desktop":      "0.1.2-2",
	} {
		manifest := testManifest()
		switch name {
		case "daemon":
			manifest.Version = version
		case "controlplane":
			manifest.ControlplaneVersion = version
		case "web":
			manifest.WebVersion = version
		case "desktop":
			manifest.DesktopVersion = version
		}
		if err := manifest.Validate(DefaultTargets); err != nil {
			t.Fatalf("%s version %q rejected: %v", name, version, err)
		}
	}
	bad := testManifest()
	bad.ControlplaneVersion = "0.1.2.x"
	if err := bad.Validate(DefaultTargets); err == nil {
		t.Fatal("malformed component version must be rejected")
	}
}

func TestHTTPMirrorSourceUsesControlplaneVersionAsReleaseDir(t *testing.T) {
	artifactBody := []byte("daemon-0.1.0.12-under-release-0.1.0.14")
	artifactSum := sha256Hex(artifactBody)
	manifest := Manifest{
		Version:             "0.1.0.12",
		ControlplaneVersion: "0.1.0.14",
		Targets: []ManifestTarget{
			{OS: "darwin", Arch: "arm64", Size: int64(len(artifactBody)), SHA256: artifactSum},
			{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum},
			{OS: "linux", Arch: "arm64", Size: int64(len(artifactBody)), SHA256: artifactSum},
		},
	}
	manifestBody := mustJSON(t, manifest)

	var daemonPathHits, nestedPathHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/v0.1.0.14/manifest.json", "/pinned/v0.1.0.14/manifest.json":
			_, _ = w.Write(manifestBody)
		case "/releases/v0.1.0.14/podgents-agent-0.1.0.12-linux-amd64.tar.gz":
			_, _ = w.Write(artifactBody)
		case "/releases/v0.1.0.12/manifest.json":
			daemonPathHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		case "/pinned/v0.1.0.14/v0.1.0.14/manifest.json":
			nestedPathHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := New(nil, Options{
		Version:             "0.1.0.12",
		ControlplaneVersion: "0.1.0.14",
		BaseURL:             srv.URL + "/releases",
		CacheDir:            t.TempDir(),
		HTTPClient:          srv.Client(),
	})
	defer svc.Close()

	gotManifest, err := svc.source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("manifest from release tag dir: %v", err)
	}
	if gotManifest.Version != "0.1.0.12" || gotManifest.ControlplaneVersion != "0.1.0.14" {
		t.Fatalf("manifest versions = (%q, %q)", gotManifest.Version, gotManifest.ControlplaneVersion)
	}
	target, _ := gotManifest.Target("linux", "amd64")
	reader, err := svc.source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("artifact open from release tag dir: %v", err)
	}
	got, _ := io.ReadAll(reader)
	_ = reader.Close()
	if string(got) != string(artifactBody) {
		t.Fatalf("artifact bytes = %q, want %q", got, artifactBody)
	}
	if daemonPathHits.Load() != 0 {
		t.Fatalf("expected 0 daemon-version dir probes, got %d", daemonPathHits.Load())
	}

	pinnedSvc := New(nil, Options{
		Version:             "0.1.0.12",
		ControlplaneVersion: "0.1.0.14",
		BaseURL:             srv.URL + "/pinned/v0.1.0.14",
		CacheDir:            t.TempDir(),
		HTTPClient:          srv.Client(),
	})
	defer pinnedSvc.Close()
	if _, err := pinnedSvc.source.Manifest(context.Background()); err != nil {
		t.Fatalf("pinned release tag manifest: %v", err)
	}
	if nestedPathHits.Load() != 0 {
		t.Fatalf("expected 0 nested release tag probes, got %d", nestedPathHits.Load())
	}
}

func TestGithubSourceUsesControlplaneVersionAsReleaseTag(t *testing.T) {
	artifactBody := []byte("github-daemon-0.1.0.12-under-release-0.1.0.14")
	artifactSum := sha256Hex(artifactBody)
	manifest := Manifest{
		Version:             "0.1.0.12",
		ControlplaneVersion: "0.1.0.14",
		Targets: []ManifestTarget{
			{OS: "darwin", Arch: "arm64", Size: int64(len(artifactBody)), SHA256: artifactSum},
			{OS: "linux", Arch: "amd64", Size: int64(len(artifactBody)), SHA256: artifactSum},
			{OS: "linux", Arch: "arm64", Size: int64(len(artifactBody)), SHA256: artifactSum},
		},
	}
	manifestBody := mustJSON(t, manifest)

	var daemonTagHits atomic.Int32
	var api *httptest.Server
	api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/podgents/podgents/releases/tags/v0.1.0.14":
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.0.14","assets":[` +
				`{"name":"manifest.json","size":` + itoa(len(manifestBody)) + `,"url":"` + api.URL + `/assets/1"},` +
				`{"name":"podgents-agent-0.1.0.12-linux-amd64.tar.gz","size":` + itoa(len(artifactBody)) + `,"url":"` + api.URL + `/assets/2"}` +
				`]}`))
		case "/repos/podgents/podgents/releases/tags/v0.1.0.12":
			daemonTagHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		case "/assets/1":
			_, _ = w.Write(manifestBody)
		case "/assets/2":
			_, _ = w.Write(artifactBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	svc := New(nil, Options{
		Version:             "0.1.0.12",
		ControlplaneVersion: "0.1.0.14",
		GitHubRepo:          "podgents/podgents",
		CacheDir:            t.TempDir(),
		HTTPClient:          api.Client(),
	})
	defer svc.Close()
	source := svc.source.(*githubSource)
	source.apiBase = api.URL

	gotManifest, err := source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("github manifest from release tag: %v", err)
	}
	if gotManifest.Version != "0.1.0.12" || gotManifest.ControlplaneVersion != "0.1.0.14" {
		t.Fatalf("manifest versions = (%q, %q)", gotManifest.Version, gotManifest.ControlplaneVersion)
	}
	target, _ := gotManifest.Target("linux", "amd64")
	reader, err := source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("github artifact open: %v", err)
	}
	got, _ := io.ReadAll(reader)
	_ = reader.Close()
	if string(got) != string(artifactBody) {
		t.Fatalf("artifact bytes = %q, want %q", got, artifactBody)
	}
	if daemonTagHits.Load() != 0 {
		t.Fatalf("expected 0 daemon-version tag probes, got %d", daemonTagHits.Load())
	}
}

func TestInstallScriptIsSelfContained(t *testing.T) {
	script, err := InstallScript()
	if err != nil {
		t.Fatalf("read installer: %v", err)
	}
	text := string(script)
	if !strings.HasPrefix(text, "#!/bin/sh") {
		t.Fatal("installer must be a POSIX sh script")
	}
	for _, want := range []string{"set -eu", "umask 077", "trap cleanup", "/api/v1/install/manifest", "/api/v1/install/progress"} {
		if !strings.Contains(text, want) {
			t.Fatalf("installer missing %q", want)
		}
	}
	// The script must not reference any repository credential variable; credentials live only in the server process environment.
	for _, forbidden := range []string{"GITHUB_TOKEN", "github_token", "PODGENTS_ARTIFACT_GITHUB_TOKEN"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("installer must not reference repository credentials (%q)", forbidden)
		}
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func itoa(value int) string { return strconv.Itoa(value) }

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
