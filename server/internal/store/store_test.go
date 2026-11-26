package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/migrations"
	"github.com/podgents/podgents/server/internal/pgtest"
)

// TestDatabaseLifecycle is a real PostgreSQL integration test.
// It skips when PODGENTS_TEST_DATABASE_URL is unset and logs the reason.
func TestDatabaseLifecycle(t *testing.T) {
	dsn := pgtest.DSN(t, "store")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := Open(ctx, config.Database{URL: dsn, MaxConns: 4, ConnectTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(db.Close)

	// Start from a clean schema: roll back to 0, then migrate up, verifying both directions.
	if _, err := db.MigrateDown(ctx); err != nil {
		// Having no applied migration on first run is expected.
		if !strings.Contains(err.Error(), "no applied migration") {
			t.Fatalf("rollback before migrate: %v", err)
		}
	}
	applied, err := db.MigrateUp(ctx)
	if err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	if len(applied) == 0 {
		t.Fatal("expected at least one migration to be applied from a clean database")
	}
	statuses, err := db.Status(ctx)
	if err != nil {
		t.Fatalf("migrate status: %v", err)
	}
	for _, status := range statuses {
		if status.AppliedAt == nil {
			t.Errorf("migration %d should be applied", status.Version)
		}
	}

	workspaceID := uuid.New()
	otherWorkspaceID := uuid.New()
	pool := db.pool
	for _, id := range []uuid.UUID{workspaceID, otherWorkspaceID} {
		if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, $2)`, id, "test-"+id.String()[:8]); err != nil {
			t.Fatalf("seed workspace: %v", err)
		}
	}

	first, err := db.AppendEvent(ctx, event(workspaceID))
	if err != nil {
		t.Fatalf("append first: %v", err)
	}
	second, err := db.AppendEvent(ctx, event(workspaceID))
	if err != nil {
		t.Fatalf("append second: %v", err)
	}
	if first.Sequence != 1 || second.Sequence != 2 {
		t.Fatalf("sequences = %d, %d; want 1, 2 (monotonic per workspace)", first.Sequence, second.Sequence)
	}
	other, err := db.AppendEvent(ctx, event(otherWorkspaceID))
	if err != nil {
		t.Fatalf("append other workspace: %v", err)
	}
	if other.Sequence != 1 {
		t.Fatalf("other workspace sequence = %d, want 1 (independent cursor)", other.Sequence)
	}

	events, err := db.EventsAfter(ctx, workspaceID.String(), 0, 10)
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	if events[0].Sequence != 1 || events[1].Sequence != 2 {
		t.Fatalf("events must be ordered by sequence")
	}
	if events[0].WorkspaceID != workspaceID.String() {
		t.Errorf("event workspace = %s", events[0].WorkspaceID)
	}
	var payload v1.RoundSilentPayload
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload.Watermark != 42 {
		t.Errorf("payload watermark = %d", payload.Watermark)
	}

	// Workspace isolation: cursors and events must not mix across workspaces.
	otherEvents, err := db.EventsAfter(ctx, otherWorkspaceID.String(), 0, 10)
	if err != nil {
		t.Fatalf("read other: %v", err)
	}
	if len(otherEvents) != 1 {
		t.Fatalf("other events = %d, want 1", len(otherEvents))
	}

	// An unknown workspace must return a clear error instead of silently writing.
	if _, err := db.AppendEvent(ctx, event(uuid.New())); !errors.Is(err, ErrWorkspaceNotFound) {
		t.Fatalf("expected ErrWorkspaceNotFound, got %v", err)
	}

	// Roll back the latest migration to confirm the down script works.
	if _, err := db.MigrateDown(ctx); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
}

// TestMigrateUpAdoptsConsolidatedBaseline verifies that a database recorded by the pre-consolidation
// chain adopts the baseline record instead of failing the checksum check or replaying DDL.
func TestMigrateUpAdoptsConsolidatedBaseline(t *testing.T) {
	dsn := pgtest.DSN(t, "store_baseline_adoption")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := Open(ctx, config.Database{URL: dsn, MaxConns: 2, ConnectTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(db.Close)

	all, err := migrations.Load()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	// Roll back post-baseline migrations so schema_migrations reflects a pure pre-consolidation state.
	for i := 1; i < len(all); i++ {
		if _, err := db.MigrateDown(ctx); err != nil {
			t.Fatalf("rollback post-baseline migration: %v", err)
		}
	}
	if _, err := db.pool.Exec(ctx, `UPDATE schema_migrations SET name = 'baseline', checksum = 'legacy' WHERE version = 1`); err != nil {
		t.Fatalf("rewrite baseline record: %v", err)
	}
	if _, err := db.pool.Exec(ctx,
		`INSERT INTO schema_migrations (version, name, checksum) SELECT v, 'legacy_' || v, 'legacy' || v FROM generate_series(2, $1) AS v`,
		migrations.ConsolidatedThrough); err != nil {
		t.Fatalf("record legacy chain: %v", err)
	}

	applied, err := db.MigrateUp(ctx)
	if err != nil {
		t.Fatalf("migrate up over a legacy chain: %v", err)
	}
	if len(applied) != len(all)-1 {
		t.Fatalf("adoption must not replay baseline, applied = %v, want %d post-baseline migrations", applied, len(all)-1)
	}
	for _, v := range applied {
		if v == all[0].Version {
			t.Fatalf("adoption replayed baseline migration %d", v)
		}
	}

	var name, checksum string
	if err := db.pool.QueryRow(ctx, `SELECT name, checksum FROM schema_migrations WHERE version = $1`, all[0].Version).Scan(&name, &checksum); err != nil {
		t.Fatalf("read adopted record: %v", err)
	}
	if name != all[0].Name || checksum != all[0].Checksum {
		t.Fatalf("adopted record = %s/%s, want %s/%s", name, checksum, all[0].Name, all[0].Checksum)
	}

	// The adopted record must describe the baseline schema, so rolling everything back removes all tables.
	for range all {
		if _, err := db.MigrateDown(ctx); err != nil {
			t.Fatalf("migrate down after adoption: %v", err)
		}
	}
	var remaining int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name <> 'schema_migrations'`).Scan(&remaining); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("tables left after rollback: %d", remaining)
	}
}

// TestMigrateUpRejectsPartialLegacyChain verifies that a database stopped before the
// consolidation point fails with the recorded version, not a misleading checksum error.
func TestMigrateUpRejectsPartialLegacyChain(t *testing.T) {
	dsn := pgtest.DSN(t, "store_partial_legacy_chain")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := Open(ctx, config.Database{URL: dsn, MaxConns: 2, ConnectTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(db.Close)

	all, err := migrations.Load()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	for i := 1; i < len(all); i++ {
		if _, err := db.MigrateDown(ctx); err != nil {
			t.Fatalf("rollback post-baseline migration: %v", err)
		}
	}
	if _, err := db.pool.Exec(ctx, `UPDATE schema_migrations SET checksum = 'legacy' WHERE version = 1`); err != nil {
		t.Fatalf("rewrite baseline record: %v", err)
	}
	if _, err := db.pool.Exec(ctx,
		`INSERT INTO schema_migrations (version, name, checksum) SELECT v, 'legacy_' || v, 'legacy' || v FROM generate_series(2, $1) AS v`,
		migrations.ConsolidatedThrough-1); err != nil {
		t.Fatalf("record partial legacy chain: %v", err)
	}

	_, err = db.MigrateUp(ctx)
	if err == nil {
		t.Fatal("migrate up must reject a partial legacy chain")
	}
	if strings.Contains(err.Error(), "checksum") {
		t.Fatalf("error must name the recorded version, got %v", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("%d", migrations.ConsolidatedThrough-1)) {
		t.Fatalf("error must report the last recorded version, got %v", err)
	}
}

func event(workspaceID uuid.UUID) v1.EventEnvelope {
	return v1.EventEnvelope{
		EventID:       uuid.NewString(),
		Type:          v1.EventRoundSilent,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   workspaceID.String(),
		OccurredAt:    time.Now().UTC(),
		Source:        v1.EventSource{Kind: v1.SourceKindSystem, ID: "system"},
		Subject:       v1.Subject{TopicID: "topic-1", RoundID: "round-1"},
		Causality:     v1.Causality{TraceID: "trace-1"},
		Payload:       json.RawMessage(`{"watermark":42}`),
	}
}
