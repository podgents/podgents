package workflow

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestWorkflowSummaryMatchesRunHistory verifies that Get and List derive last_run_status,
// last_run_at, and run_count consistently from workflow_runs, matching ListRuns.
func TestWorkflowSummaryMatchesRunHistory(t *testing.T) {
	dsn := pgtest.DSN(t, "workflow_summary")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatal(err)
	}

	userID, workspaceID, workflowID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'Summary')`,
		userID, "summary-"+userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'Summary')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`,
		workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	staleRunAt := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	if _, err := pool.Exec(ctx, `
		INSERT INTO workflows (id, workspace_id, name, steps, enabled, trigger, next_run_at, last_run_at, created_by)
		VALUES ($1, $2, 'Daily Cleanup', '[{"id":"s1","kind":"agent","target":"fixed","instruction":"Check disk"}]'::jsonb,
		        true, '{"kind":"schedule","mode":"interval","interval_minutes":60,"timezone":"UTC"}'::jsonb,
		        now() + interval '1 hour', $3, $4)`,
		workflowID, workspaceID, staleRunAt, userID); err != nil {
		t.Fatal(err)
	}

	service := New(pool, nil, nil, Options{})

	assertMatches := func(stage string, wantStatus string, wantCount int, wantAt *time.Time) {
		t.Helper()
		got, err := service.Get(ctx, workspaceID, workflowID, userID)
		if err != nil {
			t.Fatalf("%s: Get failed: %v", stage, err)
		}
		listed, err := service.List(ctx, workspaceID, userID, "", false)
		if err != nil {
			t.Fatalf("%s: List failed: %v", stage, err)
		}
		if len(listed) != 1 {
			t.Fatalf("%s: List len = %d, want 1", stage, len(listed))
		}
		for label, item := range map[string]Workflow{"Get": got, "List": listed[0]} {
			if item.LastRunStatus != wantStatus {
				t.Fatalf("%s (%s): last_run_status = %q, want %q", stage, label, item.LastRunStatus, wantStatus)
			}
			if item.RunCount != wantCount {
				t.Fatalf("%s (%s): run_count = %d, want %d", stage, label, item.RunCount, wantCount)
			}
			if wantAt == nil {
				if item.LastRunAt != nil {
					t.Fatalf("%s (%s): last_run_at = %v, want nil", stage, label, item.LastRunAt)
				}
			} else if item.LastRunAt == nil || !item.LastRunAt.Equal(*wantAt) {
				t.Fatalf("%s (%s): last_run_at = %v, want %v", stage, label, item.LastRunAt, wantAt)
			}
		}
	}

	// No rows in workflow_runs must report never-run with zero count and nil timestamp,
	// even if the denormalized workflows.last_run_at column holds a stale value.
	assertMatches("empty runs", "", 0, nil)

	// Insert an older failed run and a newer succeeded run; summary must match the latest run.
	t1 := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	t2Created := time.Now().UTC().Add(-61 * time.Minute).Truncate(time.Microsecond)
	t2Started := time.Now().UTC().Add(-60 * time.Minute).Truncate(time.Microsecond)
	if _, err := pool.Exec(ctx, `
		INSERT INTO workflow_runs (workspace_id, workflow_id, status, trigger, created_at, started_at, finished_at)
		VALUES ($1, $2, 'failed', 'schedule', $3, $3, $3::timestamptz + interval '1 minute'),
		       ($1, $2, 'succeeded', 'schedule', $4, $5, $5::timestamptz + interval '1 minute')`,
		workspaceID, workflowID, t1, t2Created, t2Started); err != nil {
		t.Fatal(err)
	}
	assertMatches("two completed runs", StatusSucceeded, 2, &t2Started)

	// A newer queued run without started_at falls back to created_at and updates status and count.
	t3Created := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	if _, err := pool.Exec(ctx, `
		INSERT INTO workflow_runs (workspace_id, workflow_id, status, trigger, created_at)
		VALUES ($1, $2, 'queued', 'manual', $3)`,
		workspaceID, workflowID, t3Created); err != nil {
		t.Fatal(err)
	}
	assertMatches("active queued run", StatusQueued, 3, &t3Created)

	// Verify scanDue skips bumping last_run_at when an active run already exists.
	if _, err := pool.Exec(ctx, `UPDATE workflows SET next_run_at = now() - interval '1 minute', last_run_at = $2 WHERE id = $1`,
		workflowID, t2Started); err != nil {
		t.Fatal(err)
	}
	if err := service.scanDue(ctx); err != nil {
		t.Fatalf("scanDue failed: %v", err)
	}
	var storedLastRunAt time.Time
	if err := pool.QueryRow(ctx, `SELECT last_run_at FROM workflows WHERE id = $1`, workflowID).Scan(&storedLastRunAt); err != nil {
		t.Fatal(err)
	}
	if !storedLastRunAt.UTC().Equal(t2Started) {
		t.Fatalf("scanDue overwrote last_run_at while run was active: got %v, want %v", storedLastRunAt.UTC(), t2Started)
	}
}
