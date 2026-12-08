package vdesktop

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func buildFakeBoxLiteTarGz(t *testing.T, entryName string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name: entryName,
		Mode: 0o755,
		Size: int64(len(body)),
	}); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestEnsureBoxLiteChecksumVerifiedAndMismatchRejected(t *testing.T) {
	payload := []byte("#!/bin/sh\necho ok\n")
	archive := buildFakeBoxLiteTarGz(t, "bin/boxlite", payload)
	sum := sha256.Sum256(archive)
	goodSHA := hex.EncodeToString(sum[:])
	badSHA := strings.Repeat("0", 64)

	serveBad := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0.16.2/boxlite-cli-v0.16.2-x86_64-unknown-linux-gnu.tar.gz":
			_, _ = w.Write(archive)
		case "/v0.16.2/boxlite-cli-v0.16.2-x86_64-unknown-linux-gnu.tar.gz.sha256":
			if serveBad {
				_, _ = w.Write([]byte(badSHA + "  boxlite.tar.gz\n"))
			} else {
				_, _ = w.Write([]byte(goodSHA + "  boxlite.tar.gz\n"))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	noLook := func(string) (string, error) { return "", os.ErrNotExist }

	// Reject mismatched checksum.
	serveBad = true
	_, err := EnsureBoxLite(context.Background(), BoxLiteProvisionConfig{
		DataDir:  t.TempDir(),
		Version:  "0.16.2",
		GOOS:     "linux",
		GOARCH:   "amd64",
		BaseURL:  ts.URL,
		LookPath: noLook,
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}

	// Accept verified checksum and cache binary across calls.
	serveBad = false
	dir := t.TempDir()
	binPath, err := EnsureBoxLite(context.Background(), BoxLiteProvisionConfig{
		DataDir:  dir,
		Version:  "0.16.2",
		GOOS:     "linux",
		GOARCH:   "amd64",
		BaseURL:  ts.URL,
		LookPath: noLook,
	}, nil)
	if err != nil {
		t.Fatalf("EnsureBoxLite verified download failed: %v", err)
	}
	got, err := os.ReadFile(binPath)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("unexpected extracted binary content")
	}
}
