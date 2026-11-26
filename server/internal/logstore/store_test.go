package logstore

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

func openTestPGStore(t *testing.T, name string) (*PGStore, *store.Store, string) {
	t.Helper()
	dsn := pgtest.DSN(t, name)
	ctx := context.Background()
	db, err := store.Open(ctx, config.Database{URL: dsn, MaxConns: 4, ConnectTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(db.Close)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	wsID := uuid.NewString()
	if _, err := db.Pool().Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, $2)`, wsID, "log-test-ws"); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	return NewPGStore(db.Pool(), nil), db, wsID
}

func TestPGStoreWriteQuerySubscribeAndPurge(t *testing.T) {
	pgStore, db, wsID := openTestPGStore(t, "logstore_core")
	ctx := context.Background()
	appID := uuid.NewString()
	envID := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Second)

	subCh, cancel := pgStore.Subscribe(StreamFilter{
		WorkspaceID:   wsID,
		Source:        "app",
		ResourceID:    appID,
		EnvironmentID: envID,
		Level:         "error",
	})
	defer cancel()

	entries := []Entry{
		{
			WorkspaceID: wsID, TS: now.Add(-3 * time.Second), Source: "app", ResourceID: appID, EnvironmentID: envID,
			Scope: map[string]any{"pod": "web-1", "container": "app"}, Level: "info", Message: "server listening on :8080",
		},
		{
			WorkspaceID: wsID, TS: now.Add(-2 * time.Second), Source: "app", ResourceID: appID, EnvironmentID: envID,
			Scope: map[string]any{"pod": "web-1", "container": "app"}, Level: "warn", Message: "slow query detected on orders",
		},
		{
			WorkspaceID: wsID, TS: now.Add(-1 * time.Second), Source: "app", ResourceID: appID, EnvironmentID: envID,
			Scope: map[string]any{"pod": "web-2", "container": "app"}, Level: "error", Message: "database connection timeout for checkout",
		},
	}
	if err := pgStore.WriteBatch(ctx, entries); err != nil {
		t.Fatalf("write batch: %v", err)
	}

	select {
	case live := <-subCh:
		if live.Level != "error" || live.Scope["pod"] != "web-2" {
			t.Fatalf("unexpected live entry: %+v", live)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected live error entry on subscriber")
	}

	// Keyword search using pg_trgm index.
	page, err := pgStore.Query(ctx, Query{
		WorkspaceID: wsID, Source: "app", ResourceID: appID, EnvironmentID: envID, Keyword: "checkout",
	})
	if err != nil {
		t.Fatalf("keyword query: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Scope["pod"] != "web-2" {
		t.Fatalf("expected 1 checkout log, got %+v", page.Items)
	}
	if page.RetentionDays != DefaultRetentionDays {
		t.Fatalf("expected default retention %d, got %d", DefaultRetentionDays, page.RetentionDays)
	}

	// Cursor pagination (page size 2 -> first page gets latest 2, cursor loads oldest 1).
	p1, err := pgStore.Query(ctx, Query{
		WorkspaceID: wsID, Source: "app", ResourceID: appID, EnvironmentID: envID, Limit: 2,
	})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if len(p1.Items) != 2 || !p1.HasMore || p1.NextBeforeTS == nil || p1.NextBeforeID == nil {
		t.Fatalf("unexpected page 1: %+v", p1)
	}
	if p1.Items[0].Message != "slow query detected on orders" {
		t.Fatalf("expected chronological order, got %+v", p1.Items)
	}
	p2, err := pgStore.Query(ctx, Query{
		WorkspaceID: wsID, Source: "app", ResourceID: appID, EnvironmentID: envID,
		BeforeTS: p1.NextBeforeTS, BeforeID: p1.NextBeforeID, Limit: 2,
	})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(p2.Items) != 1 || p2.HasMore || p2.Items[0].Message != "server listening on :8080" {
		t.Fatalf("unexpected page 2: %+v", p2)
	}

	// List distinct instances.
	instances, err := pgStore.ListInstances(ctx, wsID, "app", appID, envID, now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("list instances: %v", err)
	}
	if len(instances) != 2 || instances[0] != "web-1" || instances[1] != "web-2" {
		t.Fatalf("unexpected instances: %+v", instances)
	}

	// Retention setting and partition drop for expired day.
	settingsRaw, _ := json.Marshal(map[string]any{"log_retention_days": 3})
	if _, err := db.Pool().Exec(ctx, `UPDATE workspaces SET settings = $2 WHERE id = $1`, wsID, settingsRaw); err != nil {
		t.Fatalf("update retention: %v", err)
	}
	if days := pgStore.WorkspaceRetentionDays(ctx, wsID); days != 3 {
		t.Fatalf("expected retention 3, got %d", days)
	}
	oldTS := now.AddDate(0, 0, -10)
	if err := pgStore.WriteBatch(ctx, []Entry{{
		WorkspaceID: wsID, TS: oldTS, Source: "app", ResourceID: appID, EnvironmentID: envID,
		Level: "info", Message: "ancient entry",
	}}); err != nil {
		t.Fatalf("write old entry: %v", err)
	}
	if err := pgStore.PurgeExpired(ctx, now); err != nil {
		t.Fatalf("purge expired: %v", err)
	}
	afterPurge, err := pgStore.Query(ctx, Query{
		WorkspaceID: wsID, Source: "app", ResourceID: appID, Keyword: "ancient",
	})
	if err != nil {
		t.Fatalf("query after purge: %v", err)
	}
	if len(afterPurge.Items) != 0 {
		t.Fatalf("expected expired partition dropped, still found %d entries", len(afterPurge.Items))
	}
}
