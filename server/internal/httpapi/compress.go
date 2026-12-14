package httpapi

import (
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
)

// JSON compression for the API.
//
// Why: catalog reads are large JSON documents (a machine list carrying hundreds of probed
// runtime skills, a topic's run history with attempt traces). They are highly repetitive, so
// gzip shrinks them by roughly 5–14x. Without it the browser pays for bytes that the proxy may
// or may not compress: `gzip_types` in a reverse proxy usually omits `application/json`, which
// silently ships a multi-hundred-kilobyte page over a home uplink.
//
// The control plane therefore compresses its own JSON instead of relying on the site config.
// It is deliberately narrow:
//   - only `application/json` (never `text/event-stream`: buffering a stream would freeze the UI),
//   - never a response that already carries `Content-Encoding` (pre-compressed artifacts),
//   - never a protocol upgrade (the shell WebSocket owns the connection),
//   - small bodies are held back, so 4xx/5xx error envelopes do not grow by a gzip header+trailer.
//
// Writers are wrapped lazily: the response is buffered up to `compressMinBytes`, and only then
// is `Content-Encoding` committed and the gzip stream started.

// compressMinBytes is the payload below which a gzip header and trailer cost more than they save.
const compressMinBytes = 1024

// compressJSON negotiates gzip per request and wraps the writer. It sits inside logRequests so
// the access log records encoded wire bytes, and outside recoverPanic so handler panics produce a
// 500 error envelope before gzipWriter commits headers.
func (s *Server) compressJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Config.HTTP.Compress {
			next.ServeHTTP(w, r)
			return
		}
		if !acceptsGzip(r.Header.Get("Accept-Encoding")) || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		// Advertise the negotiation even when this particular body ends up uncompressed (it may be
		// an error envelope); caches must not hand a compressed body to a client that cannot read it.
		w.Header().Add("Vary", "Accept-Encoding")
		writer := &gzipWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(writer, r)
		writer.Close()
	})
}

// acceptsGzip reports whether the client accepts gzip; `gzip;q=0` is an explicit refusal.
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(fields[0]), "gzip") {
			continue
		}
		for _, parameter := range fields[1:] {
			name, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
			if !found || !strings.EqualFold(strings.TrimSpace(name), "q") {
				continue
			}
			if quality, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && quality == 0 {
				return false
			}
		}
		return true
	}
	return false
}

// gzipWriter buffers the first bytes, then either starts a gzip stream or writes the body as-is.
// It exposes Unwrap (not Flush) so `snapshotStreaming`/`http.ResponseController` still reach the
// real writer underneath, exactly like the other middleware in this package.
type gzipWriter struct {
	http.ResponseWriter
	status      int
	headerSent  bool
	decided     bool
	compressing bool
	pending     []byte
	gzip        *gzip.Writer
}

func (w *gzipWriter) WriteHeader(status int) {
	if w.headerSent {
		return
	}
	w.headerSent = true
	w.status = status
}
func (w *gzipWriter) Header() http.Header { return w.ResponseWriter.Header() }

func (w *gzipWriter) Write(body []byte) (int, error) {
	if !w.headerSent {
		w.WriteHeader(http.StatusOK)
	}
	if !w.decided {
		if !w.compressible() {
			// Not a compressible response (event stream, file, upgrade): pass it through immediately.
			// Buffering here would hold back every frame of a stream until the threshold is reached.
			w.start(false)
			return w.ResponseWriter.Write(body)
		}
		w.pending = append(w.pending, body...)
		if len(w.pending) < compressMinBytes {
			return len(body), nil
		}
		w.start(true)
		return len(body), nil
	}
	if !w.compressing {
		return w.ResponseWriter.Write(body)
	}
	return w.gzip.Write(body)
}

// Close commits whatever decision is still open. A body smaller than compressMinBytes is sent
// uncompressed: error envelopes and empty lists stay byte-for-byte as before.
func (w *gzipWriter) Close() {
	if !w.decided {
		w.start(false)
		return
	}
	if w.compressing {
		_ = w.gzip.Close()
	}
}

// start commits the response headers and, when asked and allowed, opens the gzip stream.
func (w *gzipWriter) start(wantCompress bool) {
	w.decided = true
	w.compressing = wantCompress && w.compressible()
	if w.compressing {
		w.Header().Set("Content-Encoding", "gzip")
		// The encoded body length is not known before the stream ends. Only the compressing path may
		// touch it: a pass-through response keeps the length the handler declared, so static files,
		// HEAD responses and 206 ranges stay byte-accurate.
		w.Header().Del("Content-Length")
	}
	w.ResponseWriter.WriteHeader(w.status)
	if w.compressing {
		w.gzip = gzip.NewWriter(w.ResponseWriter)
	}
	if len(w.pending) > 0 {
		if w.compressing {
			_, _ = w.gzip.Write(w.pending)
		} else {
			_, _ = w.ResponseWriter.Write(w.pending)
		}
		w.pending = nil
	}
}

// compressible reports whether this response may be gzip-encoded.
func (w *gzipWriter) compressible() bool {
	if w.status == http.StatusNoContent || w.status == http.StatusNotModified {
		return false
	}
	// Already-encoded bodies (pre-compressed artifacts) must not be encoded twice.
	if w.Header().Get("Content-Encoding") != "" {
		return false
	}
	contentType := w.Header().Get("Content-Type")
	// Event streams are consumed frame by frame; buffering them would stall live updates.
	if strings.HasPrefix(contentType, "text/event-stream") {
		return false
	}
	return strings.HasPrefix(contentType, "application/json")
}

// reset discards buffered state that has not yet been written to the underlying ResponseWriter.
func (w *gzipWriter) reset() {
	w.status = http.StatusOK
	w.headerSent = false
	w.pending = nil
	w.Header().Del("Content-Encoding")
	w.Header().Del("Content-Length")
}

func (w *gzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
