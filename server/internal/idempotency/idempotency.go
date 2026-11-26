// Package idempotency implements idempotency keys for requests with side effects.
//
// Behavior (contracts/CONTRACTS.md §4):
//   - Same key, same body: return the first response and mark it Idempotent-Replay.
//   - Same key, different body: idempotency_key_reused; do not execute a second time.
//   - First request still in flight: operation_in_progress (retryable); do not run the same operation in parallel.
//
// The scope is (scope, scope_id): auth endpoints have no workspace, so they use scope=auth; workspace endpoints use workspace_id,
// keeping same-named keys from different workspaces or users from colliding.
package idempotency

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrReused means the same idempotency key was used with a different request body.
var ErrReused = errors.New("idempotency key reused with a different request")

// ErrInFlight means the first request with the same idempotency key is still in flight.
var ErrInFlight = errors.New("idempotency request is still in flight")

// Key identifies an idempotent request.
type Key struct {
	Scope   string
	ScopeID string
	Key     string
	ActorID string
	Digest  string
}

// Stored is the first response of a completed request.
type Stored struct {
	Status int
	Body   []byte
	Replay bool
}

// Service is the single entry point for idempotency keys.
type Service struct {
	pool *pgxpool.Pool
	ttl  time.Duration
}

// New constructs an idempotency service. ttl controls the duplicate-submission window.
func New(pool *pgxpool.Pool, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &Service{pool: pool, ttl: ttl}
}

// Begin reserves the key or returns an existing response. The caller must Complete or Abort when done.
func (s *Service) Begin(ctx context.Context, key Key) (Stored, error) {
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM idempotency_keys
		WHERE scope = $1 AND scope_id = $2 AND idempotency_key = $3 AND expires_at < now()`,
		key.Scope, key.ScopeID, key.Key); err != nil {
		return Stored{}, err
	}
	expires := time.Now().UTC().Add(s.ttl)
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO idempotency_keys
			(scope, scope_id, idempotency_key, actor_id, request_digest, response_status, expires_at)
		VALUES ($1,$2,$3,$4,$5,0,$6)
		ON CONFLICT (scope, scope_id, idempotency_key) DO NOTHING`,
		key.Scope, key.ScopeID, key.Key, key.ActorID, key.Digest, expires)
	if err != nil {
		return Stored{}, err
	}
	if tag.RowsAffected() == 1 {
		return Stored{Replay: false}, nil
	}

	var digest string
	var status int
	var body []byte
	err = s.pool.QueryRow(ctx, `
		SELECT request_digest, response_status, coalesce(response_body::text, '')
		FROM idempotency_keys
		WHERE scope = $1 AND scope_id = $2 AND idempotency_key = $3`,
		key.Scope, key.ScopeID, key.Key).Scan(&digest, &status, &body)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The first insert was concurrently deleted (e.g. expiry cleanup); treat as a new request.
			return Stored{Replay: false}, nil
		}
		return Stored{}, err
	}
	if digest != key.Digest {
		return Stored{}, ErrReused
	}
	if status == 0 {
		return Stored{}, ErrInFlight
	}
	return Stored{Status: status, Body: body, Replay: true}, nil
}

// Complete stores the first response for replay by later same-key, same-body requests.
func (s *Service) Complete(ctx context.Context, key Key, status int, body []byte) error {
	var payload any
	if len(body) > 0 {
		payload = body
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE idempotency_keys
		SET response_status = $4, response_body = $5
		WHERE scope = $1 AND scope_id = $2 AND idempotency_key = $3 AND request_digest = $6`,
		key.Scope, key.ScopeID, key.Key, status, payload, key.Digest)
	return err
}

// Abort removes the reservation so a failed request can be retried safely.
func (s *Service) Abort(ctx context.Context, key Key) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM idempotency_keys
		WHERE scope = $1 AND scope_id = $2 AND idempotency_key = $3 AND response_status = 0`,
		key.Scope, key.ScopeID, key.Key)
	return err
}
