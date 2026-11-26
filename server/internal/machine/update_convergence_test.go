package machine

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestHeartbeatClearsReachedDesiredVersion is a real PostgreSQL integration test: an explicit push only covers the
// interval before convergence, so a policy auto machine that has reached it must clear it and follow the release again.
func TestHeartbeatClearsReachedDesiredVersion(t *testing.T) {
	const schema = "podgents_update_converge_it"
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

	workspaceID, machineID, token := uuid.NewString(), uuid.NewString(), "update-converge-token"
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	// Pushed once to 0.1.21 and already running it: the stale desired value used to pin the machine here for good.
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, daemon_version,
		    desired_daemon_version, update_target_version, update_state, update_capabilities, update_policy)
		VALUES ($1, $2, 'mac', 'darwin', 'arm64', 'online', '0.1.21',
		    '0.1.21', '0.1.21', 'idle', ARRAY['update-v1'], 'auto')`, machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_credentials (workspace_id, machine_id, token_hash)
		VALUES ($1, $2, $3)`, workspaceID, machineID, hashToken(token)); err != nil {
		t.Fatalf("seed credential: %v", err)
	}

	svc := New(pool, Options{
		TargetVersion: "0.1.31",
		UpdateArtifacts: fakeArtifacts{ref: ArtifactRef{
			Version: "0.1.31", SHA256: "sha", URL: "https://control/artifact",
		}},
	})
	beat := HeartbeatInput{
		DaemonVersion: "0.1.21", DaemonState: "online",
		UpdateCapabilities: []string{CapabilityUpdateV1},
		UpdatePolicy:       UpdatePolicyAuto,
	}

	// The release target is newer and the desired version has been observed: converge to the release immediately.
	result, err := svc.Heartbeat(ctx, token, beat, RequestMeta{})
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if result.Update == nil || result.Update.TargetVersion != "0.1.31" || result.Update.Reason != UpdateReasonTargetNewer {
		t.Fatalf("auto machine must follow the release once its push converged: %+v", result.Update)
	}
	var desired string
	if err := pool.QueryRow(ctx, `
		SELECT coalesce(desired_daemon_version, '') FROM machines WHERE id = $1`, machineID).Scan(&desired); err != nil {
		t.Fatalf("read machine: %v", err)
	}
	if desired != "" {
		t.Fatalf("reached desired version must be cleared, got %q", desired)
	}

	// Once at the release target nothing is pushed again and the cleared value stays empty.
	beat.DaemonVersion = "0.1.31"
	result, err = svc.Heartbeat(ctx, token, beat, RequestMeta{})
	if err != nil {
		t.Fatalf("heartbeat at target: %v", err)
	}
	if result.Update != nil {
		t.Fatalf("a machine at the release target must not be pushed again: %+v", result.Update)
	}
	if err := pool.QueryRow(ctx, `
		SELECT coalesce(desired_daemon_version, '') FROM machines WHERE id = $1`, machineID).Scan(&desired); err != nil {
		t.Fatalf("read machine: %v", err)
	}
	if desired != "" {
		t.Fatalf("desired version must stay cleared at the target, got %q", desired)
	}
}
