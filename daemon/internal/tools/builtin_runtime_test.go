package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestTarGz(t *testing.T, files map[string]string) ([]byte, string, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("write tar body: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gz: %v", err)
	}
	raw := buf.Bytes()
	s1 := sha1.Sum(raw)
	s512 := sha512.Sum512(raw)
	return raw, hex.EncodeToString(s1[:]), "sha512-" + base64.StdEncoding.EncodeToString(s512[:])
}

func TestNeededBuiltinCLIs(t *testing.T) {
	got := NeededBuiltinCLIs([]string{"custom", "AGENT-BROWSER", "agent-desktop", "agent-browser"})
	if len(got) != 2 || got[0] != "agent-browser" || got[1] != "agent-desktop" {
		t.Fatalf("NeededBuiltinCLIs = %v", got)
	}
	if got := NeededBuiltinCLIs([]string{"other"}); len(got) != 0 {
		t.Fatalf("expected empty, got %v", got)
	}
}

func TestEnsureBuiltinCLIsDownloadsAndCaches(t *testing.T) {
	t.Setenv("AGENT_BROWSER_SKILLS_DIR", "")
	dataDir := t.TempDir()

	cliPkg, cliShasum, cliIntegrity := buildTestTarGz(t, map[string]string{
		"package/bin/agent-browser": "fake-browser-bin",
	})
	basePkg, baseShasum, baseIntegrity := buildTestTarGz(t, map[string]string{
		"package/skill-data/core/SKILL.md": "# core skill",
	})
	desktopPkg, desktopShasum, desktopIntegrity := buildTestTarGz(t, map[string]string{
		"package/bin/agent-desktop-linux-x64":                       "fake-desktop-bin",
		"package/bin/agent-desktop-linux-clipboard-owner-linux-x64": "fake-helper-bin",
	})

	var server *httptest.Server
	var fetches int
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		switch r.URL.Path {
		case "/@agent-browser/cli-linux-x64-gnu/0.45.0":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dist": map[string]any{
					"tarball":   server.URL + "/tar/cli.tgz",
					"shasum":    cliShasum,
					"integrity": cliIntegrity,
				},
			})
		case "/agent-browser/0.45.0":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dist": map[string]any{
					"tarball":   server.URL + "/tar/base.tgz",
					"shasum":    baseShasum,
					"integrity": baseIntegrity,
				},
			})
		case "/agent-desktop/1.4.0":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dist": map[string]any{
					"tarball":   server.URL + "/tar/desktop.tgz",
					"shasum":    desktopShasum,
					"integrity": desktopIntegrity,
				},
			})
		case "/tar/cli.tgz":
			_, _ = w.Write(cliPkg)
		case "/tar/base.tgz":
			_, _ = w.Write(basePkg)
		case "/tar/desktop.tgz":
			_, _ = w.Write(desktopPkg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cfg := BuiltinCLIConfig{
		DataDir:     dataDir,
		GOOS:        "linux",
		GOARCH:      "amd64",
		RegistryURL: server.URL,
		HTTPClient:  server.Client(),
		LookPath:    func(string) (string, error) { return "", errors.New("not found") },
	}
	res, err := EnsureBuiltinCLIs(context.Background(), cfg, []string{"agent-browser", "agent-desktop"})
	if err != nil {
		t.Fatalf("EnsureBuiltinCLIs failed: %v", err)
	}
	wantBinDir := filepath.Join(dataDir, "tools", "bin")
	if res.BinDir != wantBinDir {
		t.Fatalf("BinDir = %q, want %q", res.BinDir, wantBinDir)
	}
	for _, file := range []string{
		filepath.Join(wantBinDir, "agent-browser"),
		filepath.Join(wantBinDir, "agent-desktop"),
		filepath.Join(wantBinDir, "agent-desktop-linux-clipboard-owner"),
		filepath.Join(dataDir, "tools", "agent-browser", "skill-data", "core", "SKILL.md"),
	} {
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("missing extracted file %s: %v", file, err)
		}
	}
	if !strings.Contains(strings.Join(res.Env, "\n"), "AGENT_BROWSER_SKILLS_DIR=") {
		t.Fatalf("missing AGENT_BROWSER_SKILLS_DIR in env: %v", res.Env)
	}

	// Second call must reuse the cached version without network fetches.
	before := fetches
	res2, err := EnsureBuiltinCLIs(context.Background(), cfg, []string{"agent-browser", "agent-desktop"})
	if err != nil {
		t.Fatalf("cached EnsureBuiltinCLIs failed: %v", err)
	}
	if fetches != before || res2.BinDir != wantBinDir {
		t.Fatalf("expected cached hit without fetches (%d vs %d), BinDir=%q", fetches, before, res2.BinDir)
	}
}

func TestEnsureBuiltinCLIsSkipsDownloadWhenPresentOnPath(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "unexpected network", http.StatusInternalServerError)
	}))
	defer server.Close()

	res, err := EnsureBuiltinCLIs(context.Background(), BuiltinCLIConfig{
		DataDir:     t.TempDir(),
		RegistryURL: server.URL,
		LookPath:    func(name string) (string, error) { return "/usr/local/bin/" + name, nil },
	}, []string{"agent-browser", "agent-desktop"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 0 || res.BinDir != "" {
		t.Fatalf("expected zero downloads and empty BinDir, got calls=%d res=%+v", calls, res)
	}
}

func TestVerifyTarballDigestRequiresDigest(t *testing.T) {
	if err := verifyTarballDigest(npmDistMeta{}, []byte{1}, []byte{2}); err == nil {
		t.Fatal("expected error when both integrity and shasum are missing")
	}
	if err := verifyTarballDigest(npmDistMeta{Integrity: "sha256-invalid"}, []byte{1}, []byte{2}); err == nil {
		t.Fatal("expected error when integrity lacks sha512 and shasum is empty")
	}
}
