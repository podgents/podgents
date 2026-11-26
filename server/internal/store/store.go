// Package store is the control plane's persistence entry point: PostgreSQL connection pool, migration execution, event journal, and idempotency keys.
//
// The first version uses PostgreSQL only: no Redis or separate message queue; the durable queue and claiming rely on transactions and row locks.
// Every business query must carry workspace_id (WS-02); the event read/write APIs here are the only public capability shared across modules.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/migrations"
)

// ErrWorkspaceNotFound indicates the target workspace does not exist; callers must handle it as workspace_scope_mismatch without leaking details.
var ErrWorkspaceNotFound = errors.New("workspace not found")

// Store wraps the connection pool.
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

// Close releases connections.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping is used by the readiness probe.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("store is not initialized")
	}
	return s.pool.Ping(ctx)
}

// MigrationStatus describes the applied state of a single migration.
type MigrationStatus struct {
	Version   int64      `json:"version"`
	Name      string     `json:"name"`
	AppliedAt *time.Time `json:"applied_at,omitempty"`
	Checksum  string     `json:"checksum"`
}

const advisoryLockKey int64 = 0x74657373657261 // ASCII prefix of "podgents"; avoids sharing a lock with other projects

// MigrateUp applies all pending migrations and returns the versions applied in this run.
func (s *Store) MigrateUp(ctx context.Context) ([]int64, error) {
	all, err := migrations.Load()
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, advisoryLockKey); err != nil {
		return nil, fmt.Errorf("acquire migration lock: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    bigint PRIMARY KEY,
			name       text NOT NULL,
			checksum   text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return nil, fmt.Errorf("create schema_migrations: %w", err)
	}

	applied, err := appliedChecksums(ctx, tx)
	if err != nil {
		return nil, err
	}
	// A database migrated before the baseline consolidation already has the same schema;
	// rewrite its chain record instead of replaying DDL that would collide with it.
	if carriesConsolidatedChain(applied) {
		if err := adoptBaseline(ctx, tx, all[0]); err != nil {
			return nil, err
		}
		applied = map[int64]string{all[0].Version: all[0].Checksum}
	}
	if version, ok := unknownAppliedVersion(applied, all); ok {
		return nil, fmt.Errorf("database records migration %d that this binary does not contain (created by a different release): run the matching release first, or reset the schema to the baseline", version)
	}
	newlyApplied := []int64{}
	for _, migration := range all {
		if checksum, ok := applied[migration.Version]; ok {
			if checksum != migration.Checksum {
				return nil, fmt.Errorf("migration %d checksum mismatch: already applied content differs (published migrations must not be edited)", migration.Version)
			}
			continue
		}
		if _, err := tx.Exec(ctx, migration.UpSQL); err != nil {
			return nil, fmt.Errorf("apply migration %d (%s): %w", migration.Version, migration.Name, err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)`,
			migration.Version, migration.Name, migration.Checksum); err != nil {
			return nil, err
		}
		newlyApplied = append(newlyApplied, migration.Version)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return newlyApplied, nil
}

// MigrateDown rolls back the most recently applied migration.
func (s *Store) MigrateDown(ctx context.Context) (int64, error) {
	all, err := migrations.Load()
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, advisoryLockKey); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    bigint PRIMARY KEY,
			name       text NOT NULL,
			checksum   text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return 0, fmt.Errorf("create schema_migrations: %w", err)
	}
	var last int64
	err = tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&last)
	if err != nil {
		return 0, err
	}
	if last == 0 {
		return 0, errors.New("no applied migration to roll back")
	}
	for _, migration := range all {
		if migration.Version != last {
			continue
		}
		if _, err := tx.Exec(ctx, migration.DownSQL); err != nil {
			return 0, fmt.Errorf("roll back migration %d: %w", migration.Version, err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM schema_migrations WHERE version = $1`, migration.Version); err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return migration.Version, nil
	}
	return 0, fmt.Errorf("applied migration %d has no script in this binary", last)
}

// Status returns the migration list and their applied status.
func (s *Store) Status(ctx context.Context) ([]MigrationStatus, error) {
	all, err := migrations.Load()
	if err != nil {
		return nil, err
	}
	if _, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    bigint PRIMARY KEY,
			name       text NOT NULL,
			checksum   text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT version, applied_at FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	applied := map[int64]time.Time{}
	for rows.Next() {
		var version int64
		var appliedAt time.Time
		if err := rows.Scan(&version, &appliedAt); err != nil {
			return nil, err
		}
		applied[version] = appliedAt
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]MigrationStatus, 0, len(all))
	for _, migration := range all {
		status := MigrationStatus{Version: migration.Version, Name: migration.Name, Checksum: migration.Checksum}
		if appliedAt, ok := applied[migration.Version]; ok {
			status.AppliedAt = &appliedAt
		}
		out = append(out, status)
	}
	return out, nil
}

func appliedChecksums(ctx context.Context, tx pgx.Tx) (map[int64]string, error) {
	rows, err := tx.Query(ctx, `SELECT version, checksum FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var version int64
		var checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, err
		}
		out[version] = checksum
	}
	return out, rows.Err()
}

// carriesConsolidatedChain reports whether schema_migrations holds the complete pre-consolidation chain.
func carriesConsolidatedChain(applied map[int64]string) bool {
	if len(applied) != int(migrations.ConsolidatedThrough) {
		return false
	}
	for version := int64(1); version <= migrations.ConsolidatedThrough; version++ {
		if _, ok := applied[version]; !ok {
			return false
		}
	}
	return true
}

// unknownAppliedVersion returns the highest applied version that this binary does not ship.
func unknownAppliedVersion(applied map[int64]string, all []migrations.Migration) (int64, bool) {
	known := make(map[int64]bool, len(all))
	for _, migration := range all {
		known[migration.Version] = true
	}
	var highest int64
	for version := range applied {
		if !known[version] && version > highest {
			highest = version
		}
	}
	return highest, highest > 0
}

// adoptBaseline replaces a pre-consolidation chain record with the consolidated baseline.
func adoptBaseline(ctx context.Context, tx pgx.Tx, baseline migrations.Migration) error {
	if _, err := tx.Exec(ctx, `DELETE FROM schema_migrations WHERE version > $1`, baseline.Version); err != nil {
		return fmt.Errorf("adopt consolidated baseline: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE schema_migrations SET name = $1, checksum = $2 WHERE version = $3`,
		baseline.Name, baseline.Checksum, baseline.Version); err != nil {
		return fmt.Errorf("adopt consolidated baseline: %w", err)
	}
	return nil
}

// AppendEvent assigns a monotonically increasing per-workspace sequence within a transaction and writes the event to the journal.
// Writes to the same workspace are serialized by a row lock, keeping ordering and cursors reliable (event resumption depends on it).
func (s *Store) AppendEvent(ctx context.Context, envelope v1.EventEnvelope) (v1.EventEnvelope, error) {
	if err := envelope.Validate(); err != nil {
		return v1.EventEnvelope{}, err
	}
	subject, err := json.Marshal(envelope.Subject)
	if err != nil {
		return v1.EventEnvelope{}, err
	}
	versions, err := json.Marshal(envelope.Versions)
	if err != nil {
		return v1.EventEnvelope{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.EventEnvelope{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var exists bool
	// FOR NO KEY UPDATE serializes sequence assignment and workspace deletion without deadlocking against child-table FOR KEY SHARE locks.
	if err := tx.QueryRow(ctx, `SELECT true FROM workspaces WHERE id = $1 AND deleted_at IS NULL FOR NO KEY UPDATE`, envelope.WorkspaceID).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.EventEnvelope{}, ErrWorkspaceNotFound
		}
		return v1.EventEnvelope{}, err
	}
	if err := tx.QueryRow(ctx,
		`SELECT coalesce(max(sequence), 0) + 1 FROM event_journal WHERE workspace_id = $1`,
		envelope.WorkspaceID).Scan(&envelope.Sequence); err != nil {
		return v1.EventEnvelope{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO event_journal (
			workspace_id, sequence, event_id, type, schema_version, occurred_at,
			source_kind, source_id, trace_id, correlation_id, subject, versions, payload
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11,$12,$13)`,
		envelope.WorkspaceID, envelope.Sequence, envelope.EventID, string(envelope.Type),
		envelope.SchemaVersion, envelope.OccurredAt.UTC(), string(envelope.Source.Kind),
		envelope.Source.ID, envelope.Causality.TraceID, envelope.Causality.CorrelationID,
		subject, versions, []byte(envelope.Payload)); err != nil {
		return v1.EventEnvelope{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.EventEnvelope{}, err
	}
	envelope.OccurredAt = envelope.OccurredAt.UTC()
	return envelope, nil
}

// EventsAfter reads events after a cursor (sequence > after) in ascending sequence order, up to limit rows.
func (s *Store) EventsAfter(ctx context.Context, workspaceID string, after int64, limit int) ([]v1.EventEnvelope, error) {
	if limit <= 0 || limit > 2000 {
		limit = 2000
	}
	rows, err := s.pool.Query(ctx, `
		SELECT sequence, event_id, type, schema_version, occurred_at, source_kind, source_id,
		       trace_id, coalesce(correlation_id, ''), subject, versions, payload
		FROM event_journal
		WHERE workspace_id = $1 AND sequence > $2
		ORDER BY sequence
		LIMIT $3`, workspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]v1.EventEnvelope, 0)
	for rows.Next() {
		var envelope v1.EventEnvelope
		var subjectJSON, versionsJSON []byte
		var eventType, sourceKind string
		if err := rows.Scan(
			&envelope.Sequence, &envelope.EventID, &eventType, &envelope.SchemaVersion,
			&envelope.OccurredAt, &sourceKind, &envelope.Source.ID,
			&envelope.Causality.TraceID, &envelope.Causality.CorrelationID,
			&subjectJSON, &versionsJSON, &envelope.Payload,
		); err != nil {
			return nil, err
		}
		envelope.WorkspaceID = workspaceID
		envelope.Type = v1.EventType(eventType)
		envelope.Source.Kind = v1.EventSourceKind(sourceKind)
		if err := json.Unmarshal(subjectJSON, &envelope.Subject); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(versionsJSON, &envelope.Versions); err != nil {
			return nil, err
		}
		envelope.OccurredAt = envelope.OccurredAt.UTC()
		out = append(out, envelope)
	}
	return out, rows.Err()
}

// LatestSequence returns the workspace's current maximum event sequence (0 when there are no events).
func (s *Store) LatestSequence(ctx context.Context, workspaceID string) (int64, error) {
	var latest int64
	if err := s.pool.QueryRow(ctx,
		`SELECT coalesce(max(sequence), 0) FROM event_journal WHERE workspace_id = $1`,
		workspaceID).Scan(&latest); err != nil {
		return 0, err
	}
	return latest, nil
}

// Pool returns the connection pool so business modules can run workspace-filtered queries within the same storage boundary.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// New builds a Store from an existing pool so tests or embedded use can share the same storage boundary.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }
