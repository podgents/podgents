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

// TestCreateRunPinsDefinition verifies a queued run stores the workflow version
// and definition, and that both survive loading for execution.
func TestCreateRunPinsDefinition(t *testing.T) {
	dsn := pgtest.DSN(t, "workflow_run_pin")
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
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'Pin')`,
		userID, "pin-"+userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'Pin')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workflows (id, workspace_id, name, steps, hide_topic, created_by)
		VALUES ($1, $2, 'Pinned', '[{"id":"s1","kind":"agent","target":"fixed","instruction":"整理"}]'::jsonb, true, $3)`,
		workflowID, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	service := New(pool, nil, nil, Options{})
	created, err := service.createRun(ctx, workspaceID, workflowID, "manual", userID)
	if err != nil {
		t.Fatal(err)
	}
	if created.DefinitionVersion != 1 || len(created.Definition) == 0 {
		t.Fatalf("created run definition = version %d, %s", created.DefinitionVersion, created.Definition)
	}
	loaded, err := service.loadRun(ctx, workspaceID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DefinitionVersion != 1 || len(loaded.Definition) == 0 || loaded.TopicID != "" {
		t.Fatalf("loaded run = %+v", loaded)
	}
	// Editing the workflow after queueing must not change this run's steps or its topic visibility.
	if _, err := pool.Exec(ctx, `UPDATE workflows SET steps = '[]'::jsonb, hide_topic = false WHERE id = $1`, workflowID); err != nil {
		t.Fatal(err)
	}
	pinned, err := service.workflowForRun(ctx, workspaceID, workflowID, loaded)
	if err != nil {
		t.Fatal(err)
	}
	if len(pinned.Steps) != 1 || pinned.Steps[0].Instruction != "整理" || !pinned.HideTopic {
		t.Fatalf("pinned workflow = %+v %+v", pinned.Steps, pinned.HideTopic)
	}
}
