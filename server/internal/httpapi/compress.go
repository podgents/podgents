package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// JSON compression for the API.
//
// Only application/json responses above compressMinBytes are compressed; streams, pre-encoded
// bodies, protocol upgrades, and small error envelopes pass through unchanged. Both gzip.Writer
// instances and wrapper structs are pooled to avoid per-request ~800 KB flate window allocations.

const (
	// compressMinBytes is the payload below which a gzip header and trailer cost more than they save.
	compressMinBytes = 1024
	// maxPooledPendingBytes caps the buffered slice returned to gzipWriterPool.
	maxPooledPendingBytes = 4 * compressMinBytes
)

var gzipEncoderPool = sync.Pool{
	New: func() any {
		w, err := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		if err != nil {
			return gzip.NewWriter(io.Discard)
		}
		return w
	},
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		return &gzipWriter{pending: make([]byte, 0, compressMinBytes)}
	},
}

func acquireGzipEncoder(dst io.Writer) *gzip.Writer {
	gz := gzipEncoderPool.Get().(*gzip.Writer)
	gz.Reset(dst)
	return gz
}

func releaseGzipEncoder(gz *gzip.Writer) {
	if gz == nil {
		return
	}
	gz.Reset(io.Discard)
	gzipEncoderPool.Put(gz)
}

func acquireGzipWriter(w http.ResponseWriter) *gzipWriter {
	gw := gzipWriterPool.Get().(*gzipWriter)
	gw.ResponseWriter = w
	gw.status = http.StatusOK
	gw.headerSent = false
	gw.decided = false
	gw.compressing = false
	gw.pending = gw.pending[:0]
	gw.gzip = nil
	return gw
}

func releaseGzipWriter(gw *gzipWriter) {
	if gw.gzip != nil {
		// Reached only when the handler aborted after commit; detach without flushing a trailer.
		releaseGzipEncoder(gw.gzip)
		gw.gzip = nil
	}
	gw.ResponseWriter = nil
	if cap(gw.pending) > maxPooledPendingBytes {
		gw.pending = nil
	} else {
		gw.pending = gw.pending[:0]
	}
	gzipWriterPool.Put(gw)
}

// compressJSON negotiates gzip per request and wraps the writer. It sits inside logRequests so
// the access log records encoded wire bytes, and outside recoverPanic so handler panics produce a
// 500 error envelope before gzipWriter commits headers.
func (s *Server) compressJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Config.HTTP.Compress {
			next.ServeHTTP(w, r)
			return
		}
		if !acceptsEncoding(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		addVaryAcceptEncoding(w.Header())
		writer := acquireGzipWriter(w)
		defer releaseGzipWriter(writer)
		next.ServeHTTP(writer, r)
		writer.Close()
	})
}

// addVaryAcceptEncoding adds Accept-Encoding to Vary without creating duplicate entries.
func addVaryAcceptEncoding(h http.Header) {
	for _, existing := range h.Values("Vary") {
		if strings.EqualFold(strings.TrimSpace(existing), "Accept-Encoding") {
			return
		}
	}
	h.Add("Vary", "Accept-Encoding")
}

// acceptsGzip reports whether the client accepts gzip; `gzip;q=0` is an explicit refusal.
func acceptsGzip(header string) bool {
	return acceptsEncoding(header, "gzip")
}

// acceptsEncoding reports whether an Accept-Encoding header accepts target with non-zero quality.
// It parses without heap allocations on the common path.
func acceptsEncoding(header, target string) bool {
	if header == "" {
		return false
	}
	for rest := header; rest != ""; {
		var part string
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			part = rest[:idx]
			rest = rest[idx+1:]
		} else {
			part = rest
			rest = ""
		}
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		token := part
		params := ""
		if semi := strings.IndexByte(part, ';'); semi >= 0 {
			token = strings.TrimSpace(part[:semi])
			params = part[semi+1:]
		}
		if !strings.EqualFold(token, target) {
			continue
		}
		if params == "" {
			return true
		}
		for pRest := params; pRest != ""; {
			var param string
			if idx := strings.IndexByte(pRest, ';'); idx >= 0 {
				param = pRest[:idx]
				pRest = pRest[idx+1:]
			} else {
				param = pRest
				pRest = ""
			}
			name, value, found := strings.Cut(strings.TrimSpace(param), "=")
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
// It exposes Unwrap (not Flush) so supportsStreaming and http.ResponseController reach the real writer.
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
			w.start(false)
			return w.ResponseWriter.Write(body)
		}
		// Fast path: a single write already above threshold skips copying into the pending buffer.
		if len(w.pending) == 0 && len(body) >= compressMinBytes {
			w.start(true)
			return w.gzip.Write(body)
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

// Close commits whatever decision is still open and returns any pooled gzip.Writer.
func (w *gzipWriter) Close() {
	if !w.decided {
		w.start(false)
		return
	}
	if w.compressing && w.gzip != nil {
		_ = w.gzip.Close()
		releaseGzipEncoder(w.gzip)
		w.gzip = nil
	}
}

// start commits the response headers and, when asked and allowed, opens the pooled gzip stream.
func (w *gzipWriter) start(wantCompress bool) {
	w.decided = true
	w.compressing = wantCompress && w.compressible()
	if w.compressing {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Del("Content-Length")
		if etag := w.Header().Get("ETag"); strings.HasPrefix(etag, `"`) {
			w.Header().Set("ETag", "W/"+etag)
		}
	}
	w.ResponseWriter.WriteHeader(w.status)
	if w.compressing {
		w.gzip = acquireGzipEncoder(w.ResponseWriter)
	}
	if len(w.pending) > 0 {
		if w.compressing {
			_, _ = w.gzip.Write(w.pending)
		} else {
			_, _ = w.ResponseWriter.Write(w.pending)
		}
		w.pending = w.pending[:0]
	}
}

// compressible reports whether this response may be gzip-encoded.
func (w *gzipWriter) compressible() bool {
	if w.status == http.StatusNoContent || w.status == http.StatusNotModified {
		return false
	}
	if w.Header().Get("Content-Encoding") != "" {
		return false
	}
	contentType := w.Header().Get("Content-Type")
	if strings.HasPrefix(contentType, "text/event-stream") {
		return false
	}
	return strings.HasPrefix(contentType, "application/json")
}

// reset discards buffered state that has not yet been written to the underlying ResponseWriter.
func (w *gzipWriter) reset() {
	w.status = http.StatusOK
	w.headerSent = false
	w.pending = w.pending[:0]
	w.Header().Del("Content-Encoding")
	w.Header().Del("Content-Length")
}

func (w *gzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
