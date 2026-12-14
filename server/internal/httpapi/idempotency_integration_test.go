package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

func newIdempotencyTestServer(t *testing.T) *Server {
	t.Helper()
	dsn := pgtest.DSN(t, "httpapi_idempotency")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := store.Open(ctx, config.Database{URL: dsn, ConnectTimeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(db.Close)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}

	cfg := config.Default()
	cfg.HTTP.Compress = true
	srv := New(cfg, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv.Idempotency = idempotency.New(db.Pool(), 24*time.Hour)
	return srv
}

func TestIdempotentDisconnectOnFailureAllowsRetry(t *testing.T) {
	srv := newIdempotencyTestServer(t)
	var calls atomic.Int32

	router := chi.NewRouter()
	router.Use(srv.withRequestContext)
	router.Use(srv.compressJSON)
	router.Use(srv.recoverPanic)
	router.With(srv.idempotent("workspace")).Post("/workspaces/{workspace_id}/items", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			// Simulate client timeout/disconnect canceling r.Context() before the handler returns an error.
			if cancel, ok := r.Context().Value(cancelFuncKey{}).(context.CancelFunc); ok {
				cancel()
			}
			srv.fail(w, r, codeUnavailable, nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"created": true, "attempt": calls.Load()})
	})

	key := "idem-disconnect-fail-" + uuid.NewString()
	body := `{"name":"item-a"}`

	reqCtx, cancel := context.WithCancel(context.Background())
	reqCtx = context.WithValue(reqCtx, cancelFuncKey{}, cancel)
	firstReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body)).WithContext(reqCtx)
	firstReq.Header.Set("Idempotency-Key", key)
	firstRec := httptest.NewRecorder()
	router.ServeHTTP(firstRec, firstReq)
	cancel()
	if firstRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("first status = %d, want 503", firstRec.Code)
	}

	// Retrying with the same key must succeed instead of returning 409 operation_in_progress.
	retryReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body))
	retryReq.Header.Set("Idempotency-Key", key)
	retryRec := httptest.NewRecorder()
	router.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusCreated {
		t.Fatalf("retry status = %d, want 201 (body=%s)", retryRec.Code, retryRec.Body.String())
	}

	// Third submission with the same key replays the cached 201 without executing the handler again.
	replayReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body))
	replayReq.Header.Set("Idempotency-Key", key)
	replayRec := httptest.NewRecorder()
	router.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusCreated || replayRec.Header().Get("Idempotent-Replay") != "true" {
		t.Fatalf("replay status = %d replay=%q, want 201 true", replayRec.Code, replayRec.Header().Get("Idempotent-Replay"))
	}
	if calls.Load() != 2 {
		t.Fatalf("handler calls = %d, want 2", calls.Load())
	}
}

func TestIdempotentDisconnectSilentReturnAllowsRetry(t *testing.T) {
	srv := newIdempotencyTestServer(t)
	var calls atomic.Int32

	router := chi.NewRouter()
	router.Use(srv.withRequestContext)
	router.With(srv.idempotent("workspace")).Post("/workspaces/{workspace_id}/items", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			if cancel, ok := r.Context().Value(cancelFuncKey{}).(context.CancelFunc); ok {
				cancel()
			}
			// Return without writing headers or body after client disconnect.
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true})
	})

	key := "idem-silent-disconnect-" + uuid.NewString()
	body := `{"name":"item-silent"}`

	reqCtx, cancel := context.WithCancel(context.Background())
	reqCtx = context.WithValue(reqCtx, cancelFuncKey{}, cancel)
	firstReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body)).WithContext(reqCtx)
	firstReq.Header.Set("Idempotency-Key", key)
	router.ServeHTTP(httptest.NewRecorder(), firstReq)
	cancel()

	retryReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body))
	retryReq.Header.Set("Idempotency-Key", key)
	retryRec := httptest.NewRecorder()
	router.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusCreated {
		t.Fatalf("retry status = %d, want 201 (body=%s)", retryRec.Code, retryRec.Body.String())
	}
	if retryRec.Header().Get("Idempotent-Replay") != "" {
		t.Fatalf("silent disconnect must abort rather than cache an empty 200")
	}
}

func TestIdempotentDisconnectAfter2xxStillCompletesReplay(t *testing.T) {
	srv := newIdempotencyTestServer(t)
	var calls atomic.Int32

	router := chi.NewRouter()
	router.Use(srv.withRequestContext)
	router.With(srv.idempotent("workspace")).Post("/workspaces/{workspace_id}/items", func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		writeJSON(w, http.StatusCreated, map[string]any{"id": "item-1", "attempt": n})
		if cancel, ok := r.Context().Value(cancelFuncKey{}).(context.CancelFunc); ok {
			cancel()
		}
	})

	key := "idem-disconnect-2xx-" + uuid.NewString()
	body := `{"name":"item-b"}`

	reqCtx, cancel := context.WithCancel(context.Background())
	reqCtx = context.WithValue(reqCtx, cancelFuncKey{}, cancel)
	firstReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body)).WithContext(reqCtx)
	firstReq.Header.Set("Idempotency-Key", key)
	firstRec := httptest.NewRecorder()
	router.ServeHTTP(firstRec, firstReq)
	cancel()
	if firstRec.Code != http.StatusCreated {
		t.Fatalf("first status = %d, want 201", firstRec.Code)
	}

	// Retry after disconnect must replay the completed 201 response, not return 409 or re-execute.
	retryReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body))
	retryReq.Header.Set("Idempotency-Key", key)
	retryRec := httptest.NewRecorder()
	router.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusCreated {
		t.Fatalf("retry status = %d, want 201 (body=%s)", retryRec.Code, retryRec.Body.String())
	}
	if retryRec.Header().Get("Idempotent-Replay") != "true" {
		t.Fatalf("expected Idempotent-Replay=true, got %q", retryRec.Header().Get("Idempotent-Replay"))
	}
	if calls.Load() != 1 {
		t.Fatalf("handler calls = %d, want 1 (must replay, not re-execute)", calls.Load())
	}
	var payload map[string]any
	if err := json.Unmarshal(retryRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode replay body: %v", err)
	}
	if payload["id"] != "item-1" {
		t.Fatalf("replayed body = %v, want id=item-1", payload)
	}
}

func TestIdempotentPanicAbortsKeyAndReturns500(t *testing.T) {
	srv := newIdempotencyTestServer(t)
	var calls atomic.Int32

	router := chi.NewRouter()
	router.Use(srv.withRequestContext)
	router.Use(srv.logRequests)
	router.Use(srv.compressJSON)
	router.Use(srv.recoverPanic)
	router.With(srv.idempotent("workspace")).Post("/workspaces/{workspace_id}/items", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			panic("unexpected nil dereference")
		}
		writeJSON(w, http.StatusCreated, map[string]any{"recovered": true})
	})

	key := "idem-panic-" + uuid.NewString()
	body := `{"name":"item-c"}`

	firstReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body))
	firstReq.Header.Set("Idempotency-Key", key)
	firstReq.Header.Set("Accept-Encoding", "gzip")
	firstRec := httptest.NewRecorder()
	router.ServeHTTP(firstRec, firstReq)
	if firstRec.Code != http.StatusInternalServerError {
		t.Fatalf("first status = %d, want 500 (body=%s)", firstRec.Code, firstRec.Body.String())
	}

	// Retry with the same key after a panic must succeed instead of being locked for 24h.
	retryReq := httptest.NewRequest(http.MethodPost, "/workspaces/ws-1/items", bytes.NewBufferString(body))
	retryReq.Header.Set("Idempotency-Key", key)
	retryReq.Header.Set("Accept-Encoding", "gzip")
	retryRec := httptest.NewRecorder()
	router.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusCreated {
		t.Fatalf("retry status = %d, want 201 (body=%s)", retryRec.Code, retryRec.Body.String())
	}
	if calls.Load() != 2 {
		t.Fatalf("handler calls = %d, want 2", calls.Load())
	}
}

type cancelFuncKey struct{}
