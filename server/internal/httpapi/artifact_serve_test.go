package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/install"
)

func TestServeArtifactSupportsRangeRequests(t *testing.T) {
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])

	path := filepath.Join(t.TempDir(), "podgents-agent-0.1.3-linux-amd64.tar.gz")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	modTime := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	openArtifact := func(t *testing.T) install.Artifact {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return install.Artifact{
			Body:    file,
			Size:    int64(len(payload)),
			SHA256:  shaHex,
			Version: "0.1.3",
			Name:    "podgents-agent-0.1.3-linux-amd64.tar.gz",
			ModTime: modTime,
		}
	}

	// Full GET advertises Accept-Ranges, ETag, Digest, and returns full body.
	art := openArtifact(t)
	defer func() { _ = art.Body.Close() }()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/install/artifacts/linux/amd64", nil)
	serveArtifact(rec, req, art, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("full GET status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("Accept-Ranges = %q, want bytes", rec.Header().Get("Accept-Ranges"))
	}
	if rec.Header().Get("ETag") != `"`+shaHex+`"` {
		t.Fatalf("ETag = %q, want %q", rec.Header().Get("ETag"), `"`+shaHex+`"`)
	}
	if rec.Header().Get("Digest") == "" {
		t.Fatal("Digest header must be set for install artifact")
	}
	if !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("full body mismatch: got %q", rec.Body.String())
	}

	// Range GET returns 206 Partial Content with the requested byte slice.
	art2 := openArtifact(t)
	defer func() { _ = art2.Body.Close() }()
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/machines/artifacts/linux/amd64", nil)
	req2.Header.Set("Range", "bytes=10-19")
	req2.Header.Set("If-Range", `"`+shaHex+`"`)
	serveArtifact(rec2, req2, art2, false)
	if rec2.Code != http.StatusPartialContent {
		t.Fatalf("range GET status = %d, want 206", rec2.Code)
	}
	if rec2.Header().Get("Content-Range") != "bytes 10-19/36" {
		t.Fatalf("Content-Range = %q, want bytes 10-19/36", rec2.Header().Get("Content-Range"))
	}
	if rec2.Header().Get("Digest") != "" {
		t.Fatalf("machine artifact should not include Digest, got %q", rec2.Header().Get("Digest"))
	}
	if rec2.Body.String() != string(payload[10:20]) {
		t.Fatalf("range body = %q, want %q", rec2.Body.String(), string(payload[10:20]))
	}

	// Non-seekable reader still falls back to streaming with Content-Length.
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/machines/artifacts/linux/amd64", nil)
	serveArtifact(rec3, req3, install.Artifact{
		Body:    io.NopCloser(bytes.NewReader(payload)),
		Size:    int64(len(payload)),
		SHA256:  shaHex,
		Version: "0.1.3",
		Name:    "podgents-agent-0.1.3-linux-amd64.tar.gz",
	}, false)
	if rec3.Code != http.StatusOK || !bytes.Equal(rec3.Body.Bytes(), payload) {
		t.Fatalf("streaming fallback failed: status=%d len=%d", rec3.Code, rec3.Body.Len())
	}
}
