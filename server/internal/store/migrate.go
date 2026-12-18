package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/migrations"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// MigrationStatus describes the applied state of a single migration.
type MigrationStatus struct {
	Version   int64      `json:"version"`
	Name      string     `json:"name"`
	AppliedAt *time.Time `json:"applied_at,omitempty"`
	Checksum  string     `json:"checksum"`
}

const advisoryLockKey int64 = 0x74657373657261

const createSchemaMigrationsSQL = `
	CREATE TABLE IF NOT EXISTS schema_migrations (
		version    bigint PRIMARY KEY,
		name       text NOT NULL,
		checksum   text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`

func ensureSchemaMigrations(ctx context.Context, q sqlkit.Querier) error {
	if _, err := q.Exec(ctx, createSchemaMigrationsSQL); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	return nil
}

// MigrateUp applies all pending migrations and returns the versions applied in this run.
func (s *Store) MigrateUp(ctx context.Context) ([]int64, error) {
	all, err := migrations.Load()
	if err != nil {
		return nil, err
	}
	return sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) ([]int64, error) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, advisoryLockKey); err != nil {
			return nil, fmt.Errorf("acquire migration lock: %w", err)
		}
		if err := ensureSchemaMigrations(ctx, tx); err != nil {
			return nil, err
		}

		applied, err := appliedChecksums(ctx, tx)
		if err != nil {
			return nil, err
		}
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
		return newlyApplied, nil
	})
}

// MigrateDown rolls back the most recently applied migration.
func (s *Store) MigrateDown(ctx context.Context) (int64, error) {
	all, err := migrations.Load()
	if err != nil {
		return 0, err
	}
	return sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (int64, error) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, advisoryLockKey); err != nil {
			return 0, err
		}
		if err := ensureSchemaMigrations(ctx, tx); err != nil {
			return 0, err
		}
		last, err := sqlkit.QueryScalar[int64](ctx, tx, `SELECT coalesce(max(version), 0) FROM schema_migrations`)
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
			return migration.Version, nil
		}
		return 0, fmt.Errorf("applied migration %d has no script in this binary", last)
	})
}

// Status returns the migration list and their applied status.
func (s *Store) Status(ctx context.Context) ([]MigrationStatus, error) {
	all, err := migrations.Load()
	if err != nil {
		return nil, err
	}
	if _, err := s.pool.Exec(ctx, createSchemaMigrationsSQL); err != nil {
		return nil, err
	}
	applied, err := sqlkit.QueryMap(ctx, s.pool, `SELECT version, applied_at FROM schema_migrations`,
		func(sc sqlkit.Scanner) (int64, time.Time, error) {
			var version int64
			var appliedAt time.Time
			err := sc.Scan(&version, &appliedAt)
			return version, appliedAt, err
		})
	if err != nil {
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
	return sqlkit.QueryMap(ctx, tx, `SELECT version, checksum FROM schema_migrations`,
		func(sc sqlkit.Scanner) (int64, string, error) {
			var version int64
			var checksum string
			err := sc.Scan(&version, &checksum)
			return version, checksum, err
		})
}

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
