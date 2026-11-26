package skill

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestImportManyRuntimeSkills is a real PostgreSQL integration test: batch import returns per-item results,
// and content is fetched from the machine in batches (the injected probe callback simulates Daemon reports).
func TestImportManyRuntimeSkills(t *testing.T) {
	const schema = "podgents_skill_import_batch_it"
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
		t.Fatalf("drop schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+schema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	workspaceID, machineID, userID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		userID, userID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state)
		VALUES ($1, $2, 'mac', 'darwin', 'arm64', 'online')`, machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}

	// Seed two snapshot entries with metadata and content, simulating results reported by the Daemon.
	snapshot, _ := json.Marshal([]map[string]any{
		{"tool": "pi", "name": "review", "path": "/skills/review", "hash": "h1", "content": "审查步骤"},
		{"tool": "pi", "name": "deploy", "path": "/skills/deploy", "hash": "h2", "content": "部署步骤"},
	})
	if _, err := pool.Exec(ctx,
		`UPDATE machines SET runtime_skills = $2, runtime_skills_probed_at = now() WHERE id = $1`,
		machineID, snapshot); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}

	svc := New(pool)
	var probed [][]string
	svc.SetRuntimeSkillProbe(func(_ context.Context, _, _ string, paths []string) error {
		probed = append(probed, paths)
		return nil
	})

	batch, err := svc.ImportMany(ctx, workspaceID, userID, machineID, ImportRequest{
		Source: SourceRuntime, OnConflict: OnConflictFail,
	}, []string{"/skills/review", "/skills/deploy", "/skills/missing"}, RequestMeta{})
	if err != nil {
		t.Fatalf("import many: %v", err)
	}
	if len(batch.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(batch.Items))
	}
	if len(probed) != 1 || len(probed[0]) != 3 {
		t.Fatalf("正文应一次按批取: %#v", probed)
	}
	statuses := map[string]string{}
	for _, item := range batch.Items {
		statuses[item.Path] = item.Result.Status
	}
	if statuses["/skills/review"] != ImportCreated || statuses["/skills/deploy"] != ImportCreated {
		t.Fatalf("两条都应新建: %#v", statuses)
	}
	// Not in the snapshot: this item fails without affecting others in the batch.
	if statuses["/skills/missing"] != ImportFailed {
		t.Fatalf("缺失路径应单条失败: %#v", statuses)
	}

	// Import again: same-name conflicts follow the conflict policy and do not silently overwrite.
	again, err := svc.ImportMany(ctx, workspaceID, userID, machineID, ImportRequest{
		Source: SourceRuntime, OnConflict: OnConflictFail,
	}, []string{"/skills/review"}, RequestMeta{})
	if err != nil {
		t.Fatalf("import again: %v", err)
	}
	if again.Items[0].Result.Status != ImportConflict {
		t.Fatalf("同名默认不覆盖: %#v", again.Items[0].Result)
	}
}

