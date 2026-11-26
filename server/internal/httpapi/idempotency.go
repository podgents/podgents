package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/idempotency"
)

// maxIdempotentBody is the maximum JSON body size included in the idempotency digest. Larger bodies are rejected to avoid caching large objects.
const maxIdempotentBody = 1 << 20

// idempotent provides idempotency-key semantics for side-effecting endpoints.
func (s *Server) idempotent(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s.Idempotency == nil {
				next.ServeHTTP(w, r)
				return
			}
			// Auth responses may contain one-time session tokens. Caching them would store tokens in plaintext in the idempotency table,
			// widening credential persistence, so auth endpoints only validate the key and do not cache responses.
			if scope == "auth" {
				if _, ok := s.idempotencyKey(r); !ok {
					s.fail(w, r, codeInvalidArgument, map[string]any{
						"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
					})
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			key, ok := s.idempotencyKey(r)
			if !ok {
				s.fail(w, r, codeInvalidArgument, map[string]any{
					"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
				})
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, maxIdempotentBody+1))
			if err != nil {
				s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "unreadable_body"})
				return
			}
			if len(body) > maxIdempotentBody {
				s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "body_too_large"})
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))

			digest := sha256.Sum256([]byte(r.Method + " " + r.URL.Path + "\n" + string(body)))
			key.Digest = hex.EncodeToString(digest[:])
			actorID := ""
			if principal, ok := principalFrom(r.Context()); ok {
				actorID = principal.UserID
			}
			key.ActorID = actorID
			if scope == "user" {
				key.ScopeID = actorID
			}

			stored, err := s.Idempotency.Begin(r.Context(), key)
			switch {
			case errors.Is(err, idempotency.ErrReused):
				s.fail(w, r, codeIdempotencyReuse, nil)
				return
			case errors.Is(err, idempotency.ErrInFlight):
				s.fail(w, r, v1.ErrOperationInFlight, nil)
				return
			case err != nil:
				s.Logger.Error("idempotency_begin", "error", err,
					"request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
				s.fail(w, r, codeInternal, nil)
				return
			}
			if stored.Replay {
				w.Header().Set("Idempotent-Replay", "true")
				if len(stored.Body) > 0 {
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
				}
				setCorrelationHeaders(w, r)
				w.WriteHeader(stored.Status)
				if len(stored.Body) > 0 {
					_, _ = w.Write(stored.Body)
				}
				return
			}

			recorder := newBufferedRecorder(w)
			next.ServeHTTP(recorder, r)
			status := recorder.statusCode()
			if status >= 200 && status < 300 {
				var payload []byte
				if strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
					payload = recorder.body.Bytes()
				}
				if err := s.Idempotency.Complete(r.Context(), key, status, payload); err != nil {
					s.Logger.Error("idempotency_complete", "error", err,
						"request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
				}
				return
			}
			// Failed responses are not cached: clients can fix the request and retry with the same key.
			_ = s.Idempotency.Abort(r.Context(), key)
		})
	}
}

func (s *Server) idempotencyKey(r *http.Request) (idempotency.Key, bool) {
	value := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if len(value) < 8 || len(value) > 128 {
		return idempotency.Key{}, false
	}
	scope := "auth"
	scopeID := ""
	if workspaceID := chi.URLParam(r, "workspace_id"); workspaceID != "" {
		scope = "workspace"
		scopeID = workspaceID
	} else if principal, ok := principalFrom(r.Context()); ok && principal.UserID != "" {
		scope = "user"
		scopeID = principal.UserID
	}
	return idempotency.Key{Scope: scope, ScopeID: scopeID, Key: value}, true
}

// bufferedRecorder records the response status and JSON body for idempotent replay.
type bufferedRecorder struct {
	http.ResponseWriter
	body   bytes.Buffer
	status int
}

func newBufferedRecorder(w http.ResponseWriter) *bufferedRecorder {
	return &bufferedRecorder{ResponseWriter: w}
}

func (r *bufferedRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *bufferedRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if r.body.Len() < 8<<20 {
		r.body.Write(data)
	}
	return r.ResponseWriter.Write(data)
}

func (r *bufferedRecorder) statusCode() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

// Unwrap preserves underlying streaming capability detection.
func (r *bufferedRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// ifMatchVersion parses If-Match; absence means no optimistic concurrency check.
func ifMatchVersion(r *http.Request) (*int, error) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" {
		return nil, nil
	}
	raw = strings.Trim(raw, `"`)
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "If-Match"})
	}
	return &value, nil
}
