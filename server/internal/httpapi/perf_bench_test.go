package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/config"
)

func TestSPAHandlerPrecompressedNegotiationAndETag(t *testing.T) {
	dir := t.TempDir()
	assetsDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	indexHTML := []byte("<!doctype html><html><body>podgents</body></html>")
	rawJS := []byte(strings.Repeat("export const answer = 42;\n", 400))
	brBytes := []byte("brotli-precompressed-payload")
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(rawJS)
	_ = gzw.Close()
	gzBytes := gzBuf.Bytes()

	if err := os.WriteFile(filepath.Join(dir, "index.html"), indexHTML, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.js"), rawJS, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.js.br"), brBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.js.gz"), gzBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	h := newSPAHandler(dir)

	// Prefers Brotli when both br and gzip are accepted.
	req := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	req.Header.Set("Accept-Encoding", "gzip, br")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("br status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("Content-Encoding = %q, want br", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Fatalf("Content-Type = %q, want javascript", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", got)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("Cache-Control = %q, want immutable", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), brBytes) {
		t.Fatalf("br body mismatch")
	}
	brETag := rec.Header().Get("ETag")
	if brETag == "" {
		t.Fatal("expected ETag header for br variant")
	}

	// Matching If-None-Match returns 304 Not Modified with empty body.
	req304 := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	req304.Header.Set("Accept-Encoding", "gzip, br")
	req304.Header.Set("If-None-Match", brETag)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("304 response = (%d, %d bytes), want (304, 0)", rec304.Code, rec304.Body.Len())
	}

	// Respects br;q=0 and falls back to gzip with distinct variant ETag.
	reqGZ := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	reqGZ.Header.Set("Accept-Encoding", "br;q=0, gzip")
	recGZ := httptest.NewRecorder()
	h.ServeHTTP(recGZ, reqGZ)
	if recGZ.Code != http.StatusOK || recGZ.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("gz response = (%d, %q), want (200, gzip)", recGZ.Code, recGZ.Header().Get("Content-Encoding"))
	}
	if !bytes.Equal(recGZ.Body.Bytes(), gzBytes) {
		t.Fatalf("gz body mismatch")
	}
	if gzETag := recGZ.Header().Get("ETag"); gzETag == "" || gzETag == brETag {
		t.Fatalf("gz ETag = %q, want distinct from br ETag %q", gzETag, brETag)
	}

	// Falls back to raw asset when no encoding is accepted.
	reqRaw := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	recRaw := httptest.NewRecorder()
	h.ServeHTTP(recRaw, reqRaw)
	if recRaw.Code != http.StatusOK || recRaw.Header().Get("Content-Encoding") != "" || !bytes.Equal(recRaw.Body.Bytes(), rawJS) {
		t.Fatalf("raw response = (%d, %q, %d bytes)", recRaw.Code, recRaw.Header().Get("Content-Encoding"), recRaw.Body.Len())
	}

	// HEAD returns headers with empty body.
	reqHead := httptest.NewRequest(http.MethodHead, "/assets/app-abc123.js", nil)
	reqHead.Header.Set("Accept-Encoding", "br")
	recHead := httptest.NewRecorder()
	h.ServeHTTP(recHead, reqHead)
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 || recHead.Header().Get("Content-Encoding") != "br" {
		t.Fatalf("HEAD response = (%d, %d bytes, %q)", recHead.Code, recHead.Body.Len(), recHead.Header().Get("Content-Encoding"))
	}
}

func TestMetaETagConditional(t *testing.T) {
	srv := New(config.Config{}, nil, nil, nil, nil)
	handler := srv.Routes()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d, want 200", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on /api/v1/meta")
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", rec.Header().Get("Cache-Control"))
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil)
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified || rec2.Body.Len() != 0 {
		t.Fatalf("conditional meta = (%d, %d bytes), want (304, 0)", rec2.Code, rec2.Body.Len())
	}
}

type flakyTopicVisibility struct {
	fail bool
}

func (f *flakyTopicVisibility) CanViewTopic(_ context.Context, _, _, _ string) (bool, error) {
	if f.fail {
		return false, errors.New("transient db timeout")
	}
	return true, nil
}

func TestEventVisibilityErrorNotNegativelyCached(t *testing.T) {
	vis := &flakyTopicVisibility{fail: true}
	srv := New(config.Config{}, nil, nil, nil, nil)
	srv.TopicVisibility = vis
	cache := newStreamVisibilityCache(10 * time.Second)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/ws-1/events", nil)
	env := v1.EventEnvelope{
		Type:    v1.EventMessageCreated,
		Subject: v1.Subject{TopicID: "topic-1"},
	}

	if srv.canViewEvent(context.Background(), req, "ws-1", "user-1", env, cache) {
		t.Fatal("expected false on transient visibility error")
	}
	vis.fail = false
	if !srv.canViewEvent(context.Background(), req, "ws-1", "user-1", env, cache) {
		t.Fatal("transient visibility error must not be negatively cached")
	}
}

func TestCompressJSONPooledWritersConcurrent(t *testing.T) {
	var cfg config.Config
	cfg.HTTP.Compress = true
	srv := New(cfg, nil, nil, nil, nil)
	handler := srv.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		payload := map[string]any{
			"id":   id,
			"body": strings.Repeat("payload-"+id+"-", 128),
		}
		writeJSON(w, http.StatusOK, payload)
	}))

	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := string(rune('a' + idx%26))
			req := httptest.NewRequest(http.MethodGet, "/test?id="+id, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
				t.Errorf("unexpected response: %d %q", rec.Code, rec.Header().Get("Content-Encoding"))
				return
			}
			gr, err := gzip.NewReader(rec.Body)
			if err != nil {
				t.Errorf("gzip reader: %v", err)
				return
			}
			defer func() { _ = gr.Close() }()
			var got map[string]any
			if err := json.NewDecoder(gr).Decode(&got); err != nil {
				t.Errorf("decode: %v", err)
				return
			}
			if got["id"] != id {
				t.Errorf("got id=%v, want %v", got["id"], id)
			}
		}(i)
	}
	wg.Wait()
}

type discardResponseWriter struct {
	header http.Header
	status int
}

func (d *discardResponseWriter) Header() http.Header         { return d.header }
func (d *discardResponseWriter) Write(p []byte) (int, error) { return io.Discard.Write(p) }
func (d *discardResponseWriter) WriteHeader(code int)        { d.status = code }

func BenchmarkCompressJSON(b *testing.B) {
	items := make([]map[string]any, 100)
	for i := range items {
		items[i] = map[string]any{
			"id":          "topic-00000000-0000-0000-0000-000000000000",
			"title":       "Control plane hot path optimization topic entry",
			"status":      "in_progress",
			"visibility":  "public",
			"description": strings.Repeat("compressible json field content ", 4),
		}
	}
	payload, _ := json.Marshal(map[string]any{"items": items})

	var cfg config.Config
	cfg.HTTP.Compress = true
	srv := New(cfg, nil, nil, nil, nil)
	h := srv.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/ws/topics", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rw := &discardResponseWriter{header: make(http.Header, 8)}

	h.ServeHTTP(rw, req)
	if rw.header.Get("Content-Encoding") != "gzip" {
		b.Fatalf("expected gzip compression, got %q", rw.header.Get("Content-Encoding"))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(rw.header)
		h.ServeHTTP(rw, req)
	}
}

func BenchmarkSPAHandler(b *testing.B) {
	dir := b.TempDir()
	assetsDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		b.Fatal(err)
	}
	rawJS := []byte(strings.Repeat("export function renderWidget(n){return n*2+1;}\n", 480))
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(rawJS)
	_ = gzw.Close()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><div id=app></div>"), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-hash1234.js"), rawJS, 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-hash1234.js.br"), gzBuf.Bytes(), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-hash1234.js.gz"), gzBuf.Bytes(), 0o644); err != nil {
		b.Fatal(err)
	}

	h := newSPAHandler(dir)
	req := httptest.NewRequest(http.MethodGet, "/assets/app-hash1234.js", nil)
	req.Header.Set("Accept-Encoding", "gzip, br")
	rw := &discardResponseWriter{header: make(http.Header, 8)}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(rw.header)
		h.ServeHTTP(rw, req)
	}
}
