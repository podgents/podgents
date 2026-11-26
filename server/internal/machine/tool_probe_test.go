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

// TestToolProbeRoundTrip is a real PostgreSQL integration test: after a re-detection is requested,
// heartbeats keep carrying the request until the Daemon says its catalog came from a fresh probe.
func TestToolProbeRoundTrip(t *testing.T) {
	const schema = "podgents_tool_probe_it"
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

	workspaceID, machineID, token := uuid.NewString(), uuid.NewString(), "tool-probe-token"
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state)
		VALUES ($1, $2, 'mac', 'darwin', 'arm64', 'online')`, machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_credentials (workspace_id, machine_id, token_hash)
		VALUES ($1, $2, $3)`, workspaceID, machineID, hashToken(token)); err != nil {
		t.Fatalf("seed credential: %v", err)
	}

	svc := New(pool, Options{})
	reported := []Tool{{
		Tool:         "pi",
		Installed:    true,
		Version:      "1.0.0",
		Capabilities: []Capability{{Name: "model_select", Status: "supported"}},
		Models:       []ModelOption{{ID: "magpie/opencode-go/glm-5.2"}},
	}}

	// 1) Without a request, heartbeats ask for nothing and no probe time is recorded.
	result, err := svc.Heartbeat(ctx, token, HeartbeatInput{Tools: reported, DaemonState: "online"}, RequestMeta{})
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if result.ToolProbe {
		t.Fatal("an unrequested heartbeat must not ask for a re-detection")
	}
	machines, err := svc.List(ctx, workspaceID)
	if err != nil || len(machines) != 1 {
		t.Fatalf("list machines: %#v %v", machines, err)
	}
	if machines[0].ToolsProbedAt != nil {
		t.Fatalf("probe time must stay empty before any request: %v", machines[0].ToolsProbedAt)
	}

	// 2) After a request the heartbeat keeps asking until the Daemon reports a fresh result.
	if err := svc.RequestToolProbe(ctx, workspaceID, machineID); err != nil {
		t.Fatalf("request probe: %v", err)
	}
	result, err = svc.Heartbeat(ctx, token, HeartbeatInput{Tools: reported, DaemonState: "online"}, RequestMeta{})
	if err != nil {
		t.Fatalf("heartbeat after request: %v", err)
	}
	if !result.ToolProbe {
		t.Fatal("a request must be delivered on the next heartbeat")
	}
	// Asking again while the result is outstanding keeps the same semantics.
	if err := svc.RequestToolProbe(ctx, workspaceID, machineID); err != nil {
		t.Fatalf("repeat request: %v", err)
	}

	// 3) The Daemon brings the fresh catalog back: the request is cleared and the probe time recorded.
	result, err = svc.Heartbeat(ctx, token, HeartbeatInput{
		Tools: reported, DaemonState: "online", ToolProbeServed: true,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("served heartbeat: %v", err)
	}
	if result.ToolProbe {
		t.Fatal("a served request must not be delivered again")
	}
	machines, err = svc.List(ctx, workspaceID)
	if err != nil || len(machines) != 1 {
		t.Fatalf("list machines: %#v %v", machines, err)
	}
	if machines[0].ToolsProbedAt == nil {
		t.Fatal("a served request must record the probe time")
	}
	tools := machines[0].Tools
	if len(tools) != 1 || len(tools[0].Models) != 1 || tools[0].Models[0].ID != "magpie/opencode-go/glm-5.2" {
		t.Fatalf("tool catalog should be stored from the heartbeat: %#v", tools)
	}

	// 4) Cleared: the following heartbeat asks for nothing.
	result, err = svc.Heartbeat(ctx, token, HeartbeatInput{Tools: reported, DaemonState: "online"}, RequestMeta{})
	if err != nil {
		t.Fatalf("heartbeat after served: %v", err)
	}
	if result.ToolProbe {
		t.Fatal("a consumed request must not be delivered again")
	}
}
