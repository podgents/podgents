package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/podgents/podgents/server/internal/config"
)

// JSON responses are compressed, because catalog reads are large and a proxy often leaves
// `application/json` out of `gzip_types`, which silently ships hundreds of kilobytes uncompressed.
func TestCompressJSONNegotiatesGzip(t *testing.T) {
	server := compressServer()
	body := `{"items":[` + strings.Repeat(`{"id":"0000","name":"repeat"},`, 200) + `{}]}`

	handler := server.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}))

	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/x/machines", nil)
	request.Header.Set("Accept-Encoding", "gzip, deflate, br")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	response := recorder.Result()
	defer response.Body.Close()
	if got := response.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q, want gzip", got)
	}
	if got := response.Header.Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("vary = %q, want Accept-Encoding", got)
	}
	reader, err := gzip.NewReader(response.Body)
	if err != nil {
		t.Fatalf("response is not a gzip stream: %v", err)
	}
	decoded, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(decoded) != body {
		t.Fatal("decoded body does not match the handler payload")
	}
	if response.ContentLength >= 0 && response.ContentLength >= int64(len(body)) {
		t.Fatalf("compressed length %d is not smaller than %d", response.ContentLength, len(body))
	}
}

// A client that does not offer gzip must receive the plain document.
func TestCompressJSONKeepsPlainWhenNotAccepted(t *testing.T) {
	server := compressServer()
	body := `{"items":[` + strings.Repeat(`{"id":"0000"},`, 200) + `{}]}`
	handler := server.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}))

	for _, accept := range []string{"", "identity", "gzip;q=0"} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil)
		if accept != "" {
			request.Header.Set("Accept-Encoding", accept)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		response := recorder.Result()
		if got := response.Header.Get("Content-Encoding"); got != "" {
			t.Fatalf("accept-encoding %q: content-encoding = %q, want none", accept, got)
		}
		if recorder.Body.String() != body {
			t.Fatalf("accept-encoding %q: body was altered", accept)
		}
		response.Body.Close()
	}
}

// Error envelopes and empty lists stay uncompressed: a gzip header and trailer would make them bigger.
func TestCompressJSONLeavesSmallBodiesAlone(t *testing.T) {
	server := compressServer()
	body := `{"error":{"code":"not_found"}}`
	handler := server.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, body)
	}))

	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/x/machines", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if got := recorder.Result().Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding = %q, want none for a small error envelope", got)
	}
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	if recorder.Body.String() != body {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), body)
	}
}

// Event streams must pass through frame by frame: buffering them would hold back live updates.
func TestCompressJSONPassesEventStreamThrough(t *testing.T) {
	server := compressServer()
	var written bytes.Buffer
	handler := server.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: heartbeat\ndata: {\"latest_sequence\":1}\n\n")
		// A stream writer must reach the real flusher; wrappers here must not implement Flush.
		if !supportsStreaming(w) {
			t.Fatal("streaming must still be detected through the compression writer")
		}
		if buffered := written.Len(); buffered != 0 {
			t.Fatal("test fixture is broken")
		}
	}))

	recorder := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/x/events/stream", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	handler.ServeHTTP(recorder, request)

	if got := recorder.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding = %q, want none for an event stream", got)
	}
	if !strings.Contains(recorder.Body.String(), "event: heartbeat") {
		t.Fatalf("frame was not written through: %q", recorder.Body.String())
	}
}

// A pre-compressed artifact already carries its own encoding and must not be re-encoded.
func TestCompressJSONSkipsAlreadyEncodedBodies(t *testing.T) {
	server := compressServer()
	handler := server.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, strings.Repeat("x", 4096))
	}))

	request := httptest.NewRequest(http.MethodGet, "/api/v1/install/manifest", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Body.Len() != 4096 {
		t.Fatalf("body length = %d, want the 4096 bytes the handler produced", recorder.Body.Len())
	}
}

// flushRecorder implements http.Flusher like a real server writer, so streaming detection can be asserted.
type flushRecorder struct {
	*httptest.ResponseRecorder
}

func (f *flushRecorder) Flush() { f.ResponseRecorder.Flush() }

// An operator whose proxy already compresses can switch the built-in pass off.
func TestCompressJSONCanBeDisabled(t *testing.T) {
	server := &Server{}
	server.Config.HTTP.Compress = false
	body := `{"items":[` + strings.Repeat(`{"id":"0000"},`, 200) + `{}]}`
	handler := server.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}))

	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/x/machines", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if got := recorder.Result().Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding = %q, want none when http.compress is false", got)
	}
	if recorder.Body.String() != body {
		t.Fatal("body was altered while compression was disabled")
	}
}

// compressServer returns a server with the default configuration, where compression is on.
func compressServer() *Server {
	server := &Server{}
	server.Config.HTTP.Compress = true
	return server
}

// A pass-through response keeps its declared length: static assets, HEAD replies and 206 ranges must stay
// byte-accurate even when the client accepts gzip.
func TestCompressJSONKeepsDeclaredLengthOnPassThrough(t *testing.T) {
	server := compressServer()
	body := "<!doctype html><title>PodGents</title>"
	handler := server.compressJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = io.WriteString(w, body)
	}))

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if got := recorder.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding = %q, want none for HTML", got)
	}
	if got, want := recorder.Header().Get("Content-Length"), strconv.Itoa(len(body)); got != want {
		t.Fatalf("content-length = %q, want %q", got, want)
	}
	if recorder.Body.String() != body {
		t.Fatal("body was altered on the pass-through path")
	}
}

func TestCompressJSONAndRecoverPanicReturns500WithStackLog(t *testing.T) {
	var logBuf bytes.Buffer
	server := compressServer()
	server.Logger = slog.New(slog.NewTextHandler(&logBuf, nil))

	router := chi.NewRouter()
	router.Use(server.withRequestContext)
	router.Use(server.logRequests)
	router.Use(server.compressJSON)
	router.Use(server.recoverPanic)
	router.Get("/boom", func(w http.ResponseWriter, r *http.Request) {
		panic("handler exploded")
	})

	request := httptest.NewRequest(http.MethodGet, "/boom", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body=%q)", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding = %q, want uncompressed error envelope", got)
	}
	var env errorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v (raw=%q)", err, recorder.Body.String())
	}
	if env.Error.Code != codeInternal {
		t.Fatalf("error code = %q, want %q", env.Error.Code, codeInternal)
	}
	logged := logBuf.String()
	for _, want := range []string{"msg=panic", "handler exploded", "stack=", "TestCompressJSONAndRecoverPanicReturns500WithStackLog", "msg=http_request", "status=500"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log output missing %q:\n%s", want, logged)
		}
	}
}

func TestCompressJSONAndRecoverPanicAfterBufferedWriteReturnsClean500(t *testing.T) {
	server := compressServer()
	server.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	router := chi.NewRouter()
	router.Use(server.withRequestContext)
	router.Use(server.compressJSON)
	router.Use(server.recoverPanic)
	router.Get("/partial", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"partial":`)
		panic("mid-buffer panic")
	})

	request := httptest.NewRequest(http.MethodGet, "/partial", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body=%q)", recorder.Code, recorder.Body.String())
	}
	var env errorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &env); err != nil {
		t.Fatalf("expected clean JSON error envelope, got %q: %v", recorder.Body.String(), err)
	}
	if env.Error.Code != codeInternal {
		t.Fatalf("error code = %q, want %q", env.Error.Code, codeInternal)
	}
}

func TestRoutesMiddlewareOrderPanicWithGzipReturns500(t *testing.T) {
	var logBuf bytes.Buffer
	cfg := config.Default()
	cfg.HTTP.Compress = true
	server := New(cfg, nil, nil, nil, slog.New(slog.NewTextHandler(&logBuf, nil)))
	server.Ready = func(context.Context) error {
		panic("ready probe panic")
	}

	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	server.Routes().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body=%q)", recorder.Code, recorder.Body.String())
	}
	var env errorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v (raw=%q)", err, recorder.Body.String())
	}
	if env.Error.Code != codeInternal {
		t.Fatalf("error code = %q, want %q", env.Error.Code, codeInternal)
	}
	if !strings.Contains(logBuf.String(), "ready probe panic") || !strings.Contains(logBuf.String(), "stack=") {
		t.Fatalf("expected panic value and stack in logs:\n%s", logBuf.String())
	}
}

func TestRecoverPanicRePanicsErrAbortHandler(t *testing.T) {
	server := compressServer()
	server.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	handler := server.compressJSON(server.recoverPanic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	})))

	request := httptest.NewRequest(http.MethodGet, "/abort", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()

	var caught any
	func() {
		defer func() { caught = recover() }()
		handler.ServeHTTP(recorder, request)
	}()

	if caught != http.ErrAbortHandler {
		t.Fatalf("recovered = %v, want http.ErrAbortHandler", caught)
	}
	if recorder.Flushed || recorder.Body.Len() != 0 {
		t.Fatalf("aborted handler must not flush body, got len=%d", recorder.Body.Len())
	}
}

func TestCompressJSONAndRecoverPanicAfterCommitAbortsStream(t *testing.T) {
	var logBuf bytes.Buffer
	server := compressServer()
	server.Logger = slog.New(slog.NewTextHandler(&logBuf, nil))

	router := chi.NewRouter()
	router.Use(server.withRequestContext)
	router.Use(server.compressJSON)
	router.Use(server.recoverPanic)
	router.Get("/committed-panic", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		// Exceed compressMinBytes so gzipWriter commits the 200 header and starts compressing.
		_, _ = io.WriteString(w, `{"items":[`+strings.Repeat(`{"id":"0000"},`, 200))
		panic("late boom after commit")
	})

	request := httptest.NewRequest(http.MethodGet, "/committed-panic", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()

	var caught any
	func() {
		defer func() { caught = recover() }()
		router.ServeHTTP(recorder, request)
	}()

	if caught != http.ErrAbortHandler {
		t.Fatalf("recovered = %v, want http.ErrAbortHandler", caught)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, "late boom after commit") || !strings.Contains(logged, "stack=") {
		t.Fatalf("expected panic value and stack in logs:\n%s", logged)
	}
	if strings.Contains(recorder.Body.String(), "internal_error") {
		t.Fatal("error envelope must not be appended after response headers are committed")
	}
	// Because gzipWriter.Close did not run on abort, reading the gzip stream must fail with unexpected EOF
	// instead of presenting a cleanly terminated 200 response.
	if reader, err := gzip.NewReader(bytes.NewReader(recorder.Body.Bytes())); err == nil {
		decoded, readErr := io.ReadAll(reader)
		if readErr == nil {
			t.Fatalf("expected truncated gzip stream on abort, got clean decode (%d bytes)", len(decoded))
		}
		if strings.Contains(string(decoded), "internal_error") {
			t.Fatal("decoded stream must not contain an appended internal_error envelope")
		}
	}
}
