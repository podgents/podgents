package machine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestRenameMachine is a real PostgreSQL integration test: renaming only changes the display name,
// keeps the hostname, and checks failures for empty, too-long, cross-workspace, revoked, and invalid IDs.
func TestRenameMachine(t *testing.T) {
	const schema = "podgents_machine_rename_it"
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

	workspaceID, otherWorkspaceID := uuid.NewString(), uuid.NewString()
	machineID, revokedMachineID := uuid.NewString(), uuid.NewString()
	actorID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws'), ($2, 'other')`,
		workspaceID, otherWorkspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'admin@example.com', 'admin')`,
		actorID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, hostname, os, arch, daemon_state)
		VALUES ($1, $2, 'build-01', 'build-01.lan', 'linux', 'amd64', 'online')`,
		machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, hostname, os, arch, daemon_state, revoked_at)
		VALUES ($1, $2, 'gone', 'gone.lan', 'linux', 'amd64', 'offline', now())`,
		revokedMachineID, workspaceID); err != nil {
		t.Fatalf("seed revoked machine: %v", err)
	}

	svc := New(pool, Options{})
	// Leading and trailing whitespace is trimmed; hostname is unchanged and the version increments.
	result, err := svc.Rename(ctx, workspaceID, machineID, "  构建机  ", actorID, RequestMeta{})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if result.Name != "构建机" || result.MachineID != machineID || result.Version != 2 {
		t.Fatalf("unexpected rename result: %+v", result)
	}
	var name, hostname string
	var version int
	if err := pool.QueryRow(ctx, `SELECT name, hostname, version FROM machines WHERE id = $1`, machineID).
		Scan(&name, &hostname, &version); err != nil {
		t.Fatalf("read machine: %v", err)
	}
	if name != "构建机" || hostname != "build-01.lan" || version != 2 {
		t.Fatalf("stored machine = %q %q v%d", name, hostname, version)
	}
	var audited int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_log
		WHERE action = 'machine.rename' AND target_id = $1 AND actor_id = $2`, machineID, actorID).Scan(&audited); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if audited != 1 {
		t.Fatalf("audit rows = %d, want 1", audited)
	}

	// List returns both display name and hostname so the UI can show the new name and identify the machine.
	items, err := svc.List(ctx, workspaceID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var listed *Machine
	for i := range items {
		if items[i].ID == machineID {
			listed = &items[i]
		}
	}
	if listed == nil || listed.Name != "构建机" || listed.Hostname != "build-01.lan" {
		t.Fatalf("listed machine = %+v", listed)
	}

	cases := []struct {
		name      string
		workspace string
		machine   string
		input     string
		code      string
		reason    string
	}{
		{"empty name", workspaceID, machineID, "   ", "invalid_argument", "required"},
		{"too long", workspaceID, machineID, strings.Repeat("名", 121), "invalid_argument", "too_long"},
		{"cross workspace", otherWorkspaceID, machineID, "x", "not_found", ""},
		{"revoked machine", workspaceID, revokedMachineID, "x", "conflict", "machine_revoked"},
		{"invalid id", workspaceID, "not-a-uuid", "x", "invalid_argument", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Rename(ctx, tc.workspace, tc.machine, tc.input, actorID, RequestMeta{})
			apiErr, ok := err.(v1.APIError)
			if !ok {
				t.Fatalf("want APIError, got %v", err)
			}
			if string(apiErr.Code) != tc.code {
				t.Fatalf("code = %s, want %s", apiErr.Code, tc.code)
			}
			if tc.reason != "" {
				if got, _ := apiErr.Details["reason"].(string); got != tc.reason {
					t.Fatalf("reason = %q, want %q", got, tc.reason)
				}
			}
			if tc.name != "cross workspace" {
				return
			}
			// Cross-workspace rename must not affect the record in this workspace.
			var unchanged string
			if err := pool.QueryRow(ctx, `SELECT name FROM machines WHERE id = $1`, machineID).Scan(&unchanged); err != nil {
				t.Fatalf("read machine: %v", err)
			}
			if unchanged != "构建机" {
				t.Fatalf("cross-workspace rename changed name to %q", unchanged)
			}
		})
	}
}
