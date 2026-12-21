// Package store is the control plane's persistence entry point: PostgreSQL connection pool, migration execution, and event journal.
//
// The first version uses PostgreSQL only: no Redis or separate message queue; durable queues and claiming rely on transactions and row locks.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/config"
)

// ErrWorkspaceNotFound indicates the target workspace does not exist; callers must handle it as workspace_scope_mismatch without leaking details.
var ErrWorkspaceNotFound = errors.New("workspace not found")

// Store wraps the PostgreSQL connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// Open creates the connection pool and performs a connectivity check.
func Open(ctx context.Context, cfg config.Database) (*Store, error) {
	if cfg.URL == "" {
		return nil, errors.New("database url is required")
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if cfg.MaxConns > 0 {
		poolCfg.MaxConns = cfg.MaxConns
	}
	if cfg.ConnectTimeout > 0 {
		poolCfg.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Store{pool: pool}, nil
}

// New builds a Store from an existing pool so tests or embedded use share the same storage boundary.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Close releases pooled database connections.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping verifies database connectivity for readiness probes.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("store is not initialized")
	}
	return s.pool.Ping(ctx)
}

// Pool returns the underlying connection pool for workspace-filtered queries.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }
