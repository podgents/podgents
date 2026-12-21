package httpapi_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/server/internal/config"
)

// TestWebAssetsServedSameOrigin verifies the release layout: with http.web_dir configured, the control plane serves
// frontend assets from the same origin, frontend routes fall back to index.html, missing static assets are not
// disguised as pages, and API paths are unaffected.
func TestWebAssetsServedSameOrigin(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "index.html"), "<!doctype html><title>podgents</title>")
	writeFile(t, filepath.Join(dir, "robots.txt"), "User-agent: *")
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "assets", "index-abc123.js"), "console.log('podgents')")

	cfg := config.Default()
	cfg.HTTP.WebDir = dir
	server, _ := newTestServerWithConfig(t, cfg, newFakeJournal())

	index := get(t, server.URL+"/")
	if !strings.Contains(index.body, "podgents") || index.cacheControl != "no-cache" {
		t.Fatalf("index: body=%q cache=%q", index.body, index.cacheControl)
	}
	if !strings.Contains(index.csp, "script-src 'self'") || strings.Contains(index.csp, "unsafe-inline'") && strings.Contains(strings.Split(index.csp, "style-src")[0], "unsafe-inline") {
		t.Fatalf("unexpected csp = %q", index.csp)
	}
	if index.nosniff != "nosniff" || index.frameOptions != "DENY" || index.referrerPolicy == "" || index.permissionsPolicy == "" {
		t.Fatalf("missing security headers on index: %+v", index)
	}

	httpsReq, _ := http.NewRequest(http.MethodGet, server.URL+"/", nil)
	httpsReq.Header.Set("X-Forwarded-Proto", "https")
	httpsResp, err := http.DefaultClient.Do(httpsReq)
	if err != nil {
		t.Fatal(err)
	}
	httpsResp.Body.Close()
	if got := httpsResp.Header.Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=") {
		t.Fatalf("expected HSTS header on forwarded https request, got %q", got)
	}

	// Direct /index.html requests must carry the same strict CSP header.
	directIndex := get(t, server.URL+"/index.html")
	if !strings.Contains(directIndex.csp, "script-src 'self'") || directIndex.cacheControl != "no-cache" {
		t.Fatalf("direct index.html: csp=%q cache=%q", directIndex.csp, directIndex.cacheControl)
	}

	// Frontend routes (no extension) fall back to index.html.
	spaRoute := get(t, server.URL+"/workspaces/ws-1/topics/abc")
	if !strings.Contains(spaRoute.body, "podgents") {
		t.Fatalf("spa fallback body = %q", spaRoute.body)
	}

	asset := get(t, server.URL+"/assets/index-abc123.js")
	if !strings.Contains(asset.body, "console.log") {
		t.Fatalf("asset body = %q", asset.body)
	}
	if !strings.Contains(asset.cacheControl, "immutable") {
		t.Fatalf("hashed asset cache-control = %q", asset.cacheControl)
	}

	// Missing static assets return 404 instead of falling back to index.html.
	missing := get(t, server.URL+"/assets/missing-xyz.js")
	if missing.status != http.StatusNotFound || strings.Contains(missing.body, "podgents") {
		t.Fatalf("missing asset: status=%d body=%q", missing.status, missing.body)
	}

	// API and probes keep their existing behavior.
	if meta := get(t, server.URL+"/api/v1/meta"); !strings.Contains(meta.body, "\"product\"") {
		t.Fatalf("meta body = %q", meta.body)
	}
	unknownAPI := get(t, server.URL+"/api/v1/not-a-route")
	if unknownAPI.status != http.StatusNotFound || strings.Contains(unknownAPI.body, "podgents</title>") {
		t.Fatalf("unknown api: status=%d body=%q", unknownAPI.status, unknownAPI.body)
	}
	if health := get(t, server.URL+"/healthz"); health.status != http.StatusOK {
		t.Fatalf("healthz status = %d", health.status)
	}
}

// TestWebAssetsServedThroughSymlink verifies that configuring http.web_dir as a symlink directory
// indexes and serves index.html, SPA routes, and static assets.
func TestWebAssetsServedThroughSymlink(t *testing.T) {
	realDir := t.TempDir()
	writeFile(t, filepath.Join(realDir, "index.html"), "<!doctype html><title>podgents-symlink</title>")
	if err := os.MkdirAll(filepath.Join(realDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(realDir, "assets", "app-xyz.js"), "console.log('symlink')")

	linkParent := t.TempDir()
	linkDir := filepath.Join(linkParent, "current")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	cfg := config.Default()
	cfg.HTTP.WebDir = linkDir
	if err := cfg.Validate(); err != nil {
		t.Fatalf("symlink web dir validation failed: %v", err)
	}
	server, _ := newTestServerWithConfig(t, cfg, newFakeJournal())

	index := get(t, server.URL+"/")
	if index.status != http.StatusOK || !strings.Contains(index.body, "podgents-symlink") {
		t.Fatalf("symlink index: status=%d body=%q", index.status, index.body)
	}
	spaRoute := get(t, server.URL+"/workspaces/ws-1")
	if spaRoute.status != http.StatusOK || !strings.Contains(spaRoute.body, "podgents-symlink") {
		t.Fatalf("symlink spa route: status=%d body=%q", spaRoute.status, spaRoute.body)
	}
	asset := get(t, server.URL+"/assets/app-xyz.js")
	if asset.status != http.StatusOK || !strings.Contains(asset.body, "symlink") {
		t.Fatalf("symlink asset: status=%d body=%q", asset.status, asset.body)
	}
}

// TestWebDirConfigValidated verifies that release configuration errors are caught before startup rather than as
// runtime 404s.
func TestWebDirConfigValidated(t *testing.T) {
	cfg := config.Default()
	cfg.HTTP.WebDir = filepath.Join(t.TempDir(), "not-there")
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "http.web_dir") {
		t.Fatalf("missing dir validation error = %v", err)
	}

	dir := t.TempDir()
	cfg.HTTP.WebDir = dir
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("missing index validation error = %v", err)
	}

	writeFile(t, filepath.Join(dir, "index.html"), "<!doctype html>")
	cfg.HTTP.WebDir = dir
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid web dir rejected: %v", err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type fetched struct {
	status            int
	body              string
	cacheControl      string
	csp               string
	nosniff           string
	frameOptions      string
	referrerPolicy    string
	permissionsPolicy string
}

func get(t *testing.T, url string) fetched {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return fetched{
		status:            response.StatusCode,
		body:              string(body),
		cacheControl:      response.Header.Get("Cache-Control"),
		csp:               response.Header.Get("Content-Security-Policy"),
		nosniff:           response.Header.Get("X-Content-Type-Options"),
		frameOptions:      response.Header.Get("X-Frame-Options"),
		referrerPolicy:    response.Header.Get("Referrer-Policy"),
		permissionsPolicy: response.Header.Get("Permissions-Policy"),
	}
}
