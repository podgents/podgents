package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/repository"
	"github.com/podgents/podgents/server/internal/store"
)

func TestReportCachesAndList(t *testing.T) {
	url := pgtest.DSN(t, "repository")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// This test uses no separate schema: run migrations on the isolated database, then read tables under public directly.
	db, err := store.Open(ctx, config.Database{URL: url, MaxConns: 2, ConnectTimeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MigrateUp(ctx); err != nil {
		db.Close()
		t.Fatalf("migrate isolated database: %v", err)
	}
	db.Close()

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	workspaceID := uuid.NewString()
	machineID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'repo-test')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO machines (id, workspace_id, name, os, arch) VALUES ($1, $2, 'test-machine', 'linux', 'amd64')`,
		machineID, workspaceID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace_repo_caches WHERE workspace_id = $1`, workspaceID)
		_, _ = pool.Exec(ctx, `DELETE FROM workspace_repos WHERE workspace_id = $1`, workspaceID)
		_, _ = pool.Exec(ctx, `DELETE FROM machines WHERE workspace_id = $1`, workspaceID)
		_, _ = pool.Exec(ctx, `DELETE FROM workspaces WHERE id = $1`, workspaceID)
	}()

	service := repository.New(pool)
	now := time.Now().UTC()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ReportCaches(ctx, tx, workspaceID, machineID, []repository.Report{{
		URL: "https://github.com/podgents/podgents", Name: "podgents",
		DefaultBranch: "main", WorktreeCount: 2, LastUsedAt: &now,
	}}, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	items, err := service.List(ctx, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("repositories = %d, want 1", len(items))
	}
	if items[0].Name != "podgents" || items[0].WorktreeCount != 2 || items[0].MachineCount != 1 {
		t.Fatalf("repository = %+v", items[0])
	}

	// An empty array explicitly reports no caches on this machine: the list should be cleared.
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ReportCaches(ctx, tx, workspaceID, machineID, []repository.Report{}, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	items, err = service.List(ctx, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("repositories after empty report = %d, want 0", len(items))
	}
}
