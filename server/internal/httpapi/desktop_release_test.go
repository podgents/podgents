package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/config"
)

func TestHandleDesktopReleaseParsesAssetsAndFallbackCommand(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/repos/podgents/podgents/releases/latest" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret-token" {
			t.Errorf("Authorization = %q, want Bearer secret-token", got)
		}
		_ = json.NewEncoder(w).Encode(githubLatestRelease{
			TagName:     "v0.1.0.6",
			PublishedAt: "2026-12-10T07:26:09Z",
			Assets: []githubLatestReleaseAsset{
				{
					Name:               "PodGents-0.1.0-6-win-x64.exe",
					Size:               145693612,
					BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-win-x64.exe",
				},
				{
					Name:               "PodGents-0.1.0-6-win-x64.exe.blockmap",
					Size:               152586,
					BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-win-x64.exe.blockmap",
				},
				{
					Name:               "PodGents-0.1.0-6-linux-x86_64.AppImage",
					Size:               159801444,
					BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-linux-x86_64.AppImage",
				},
				{
					Name:               "PodGents-0.1.0-6-linux-arm64.AppImage",
					Size:               158854702,
					BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-linux-arm64.AppImage",
				},
				{
					Name:               "podgents-0.1.0.6-darwin-arm64.tar.gz",
					Size:               10449816,
					BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/podgents-0.1.0.6-darwin-arm64.tar.gz",
				},
				{
					Name:               "latest.yml",
					Size:               355,
					BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/latest.yml",
				},
			},
		})
	}))
	defer upstream.Close()

	cfg := config.Default()
	cfg.Artifacts.GitHubTokenEnv = "TEST_GH_TOKEN"
	srv := New(cfg, nil, nil, nil, nil)
	srv.desktopReleases = &desktopReleaseResolver{
		apiBase: upstream.URL,
		ttl:     5 * time.Minute,
		client:  upstream.Client(),
		getenv:  func(key string) string { return "secret-token" },
		now:     func() time.Time { return time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC) },
		cache:   map[string]cachedDesktopRelease{},
	}

	router := srv.Routes()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/release", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body desktopReleaseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Version != "0.1.0-6" || body.Tag != "v0.1.0.6" || body.Source != "github" {
		t.Fatalf("unexpected header fields: %+v", body)
	}
	if len(body.Packages) != 3 {
		t.Fatalf("packages = %d, want 3: %+v", len(body.Packages), body.Packages)
	}
	if body.Packages[0].Platform != "windows" || body.Packages[0].Arch != "x64" || body.Packages[0].Format != "exe" {
		t.Fatalf("packages[0] = %+v, want windows/x64 exe", body.Packages[0])
	}
	if body.Packages[1].Platform != "linux" || body.Packages[1].Arch != "x64" {
		t.Fatalf("packages[1] = %+v, want linux/x64", body.Packages[1])
	}
	if body.Packages[2].Platform != "linux" || body.Packages[2].Arch != "arm64" {
		t.Fatalf("packages[2] = %+v, want linux/arm64", body.Packages[2])
	}
	if !strings.Contains(body.MacOSCommand, "./scripts/update-desktop.sh --no-pull") {
		t.Fatalf("macos_command = %q, want local build command", body.MacOSCommand)
	}

	// Second request hits the in-memory cache without calling GitHub again.
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/desktop/release", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("cached status = %d, want 200", rec2.Code)
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1", hits.Load())
	}
}

func TestHandleDesktopReleasePrefersDMGOverZipForMacOS(t *testing.T) {
	release := githubLatestRelease{
		TagName: "v0.2.0.1",
		Assets: []githubLatestReleaseAsset{
			{
				Name:               "PodGents-0.2.0-1-mac-arm64.zip",
				Size:               120000000,
				BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.2.0.1/PodGents-0.2.0-1-mac-arm64.zip",
			},
			{
				Name:               "PodGents-0.2.0-1-mac-arm64.dmg",
				Size:               125000000,
				BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.2.0.1/PodGents-0.2.0-1-mac-arm64.dmg",
			},
		},
	}

	resp := buildDesktopReleaseResponse("podgents/podgents", release)
	if len(resp.Packages) != 1 {
		t.Fatalf("packages = %d, want 1: %+v", len(resp.Packages), resp.Packages)
	}
	if resp.Packages[0].Platform != "macos" || resp.Packages[0].Format != "dmg" {
		t.Fatalf("package = %+v, want macos dmg", resp.Packages[0])
	}
	if resp.MacOSCommand != "" {
		t.Fatalf("macos_command = %q, want empty when macOS package exists", resp.MacOSCommand)
	}
}

func TestHandleDesktopReleaseCustomURLAndDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.Desktop.DownloadURL = "https://downloads.example.com/desktop"
	srv := New(cfg, nil, nil, nil, nil)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/desktop/release", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("custom status = %d, want 200", rec.Code)
	}
	var body desktopReleaseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Source != "custom" || body.CustomURL != "https://downloads.example.com/desktop" {
		t.Fatalf("custom response = %+v", body)
	}

	cfg.Desktop.DownloadURL = ""
	disabledSrv := New(cfg, nil, nil, nil, nil)
	recDisabled := httptest.NewRecorder()
	disabledSrv.Routes().ServeHTTP(recDisabled, httptest.NewRequest(http.MethodGet, "/api/v1/desktop/release", nil))
	if recDisabled.Code != http.StatusNotFound {
		t.Fatalf("disabled status = %d, want 404", recDisabled.Code)
	}
}

func TestHandleDesktopReleaseServesStaleOnUpstreamError(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	var fail atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(githubLatestRelease{
			TagName: "v0.1.0.6",
			Assets: []githubLatestReleaseAsset{
				{
					Name:               "PodGents-0.1.0-6-win-x64.exe",
					Size:               1000,
					BrowserDownloadURL: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-win-x64.exe",
				},
			},
		})
	}))
	defer upstream.Close()

	cfg := config.Default()
	srv := New(cfg, nil, nil, nil, nil)
	srv.desktopReleases = &desktopReleaseResolver{
		apiBase: upstream.URL,
		ttl:     time.Minute,
		client:  upstream.Client(),
		now:     func() time.Time { return now },
		cache:   map[string]cachedDesktopRelease{},
	}
	router := srv.Routes()

	// Warm cache.
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/v1/desktop/release", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("initial status = %d, want 200", rec1.Code)
	}

	// Expire cache and simulate upstream error.
	now = now.Add(2 * time.Minute)
	fail.Store(true)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/desktop/release", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("stale fallback status = %d, want 200", rec2.Code)
	}
}
