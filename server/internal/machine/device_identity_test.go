package machine

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestMachineRecordFollowsTheComputer is a real PostgreSQL integration test: a Daemon that reports
// the same hardware identity keeps one machine record across re-enrollments, and bindings left on a
// revoked record of that computer follow it into the live one.
func TestMachineRecordFollowsTheComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newMachineTestPool(t, "podgents_machine_device_it")

	workspaceID, ownerID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		ownerID, ownerID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	svc := New(pool, Options{})
	const deviceID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	enroll := func(device string) EnrollResult {
		token, err := svc.CreateLocalRuntimeToken(ctx, workspaceID, ownerID, RequestMeta{})
		if err != nil {
			t.Fatalf("create desktop token: %v", err)
		}
		result, err := svc.Enroll(ctx, EnrollInput{
			Token: token.Token, Name: "MacBook", Hostname: "macbook", OS: "darwin", Arch: "arm64",
			DaemonVersion: "1.0.0", Capacity: 1, DeviceID: device,
		}, RequestMeta{})
		if err != nil {
			t.Fatalf("enroll: %v", err)
		}
		return result
	}

	first := enroll(deviceID)
	second := enroll(deviceID)
	if second.MachineID != first.MachineID {
		t.Fatalf("machine = %q, want the record of the same computer %q", second.MachineID, first.MachineID)
	}
	var live int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL`,
		workspaceID, ownerID).Scan(&live); err != nil {
		t.Fatalf("count live devices: %v", err)
	}
	if live != 1 {
		t.Fatalf("live desktop records = %d, want 1", live)
	}
	// Only the credential of the latest enrollment stays usable, so the record never answers to
	// two running Daemons at once.
	var activeCredentials int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM machine_credentials WHERE machine_id = $1 AND revoked_at IS NULL`,
		first.MachineID).Scan(&activeCredentials); err != nil {
		t.Fatalf("count active credentials: %v", err)
	}
	if activeCredentials != 1 {
		t.Fatalf("active credentials = %d, want 1", activeCredentials)
	}

	// A disconnect followed by a reconnect keeps the same record and restores its Agents.
	agentID := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 'desk', 'private', $3, 'pi', $4)`, agentID, workspaceID, first.MachineID, ownerID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_config_versions (workspace_id, agent_id, version, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 1, 'desk', 'private', $3, 'pi', $4)`, workspaceID, agentID, first.MachineID, ownerID); err != nil {
		t.Fatalf("seed agent config: %v", err)
	}
	if _, err := svc.DisconnectLocalRuntime(ctx, workspaceID, ownerID, RequestMeta{}); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	reconnected := enroll(deviceID)
	if reconnected.MachineID != first.MachineID {
		t.Fatalf("machine = %q, want the same record after reconnecting %q", reconnected.MachineID, first.MachineID)
	}
	bound := ""
	if err := pool.QueryRow(ctx, `SELECT coalesce(machine_id::text, '') FROM agents WHERE id = $1`, agentID).Scan(&bound); err != nil {
		t.Fatalf("read agent: %v", err)
	}
	if bound != first.MachineID {
		t.Fatalf("agent machine = %q, want %q", bound, first.MachineID)
	}
}

// TestEnrollmentAdoptsBindingsFromRevokedDuplicates covers a Daemon replaced on the same computer:
// the previous record was revoked without its identity known, and the Agents bound to it belong to
// the live record of that computer instead of looking unbound.
func TestEnrollmentAdoptsBindingsFromRevokedDuplicates(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newMachineTestPool(t, "podgents_machine_adopt_it")

	workspaceID, ownerID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		ownerID, ownerID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	revokedID, agentID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, hostname, os, arch, kind, owner_user_id, daemon_state, revoked_at)
		VALUES ($1, $2, 'MacBook', 'macbook', 'darwin', 'arm64', 'desktop', $3, 'offline', now())`,
		revokedID, workspaceID, ownerID); err != nil {
		t.Fatalf("seed revoked machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 'desk', 'private', $3, 'pi', $4)`, agentID, workspaceID, revokedID, ownerID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_config_versions (workspace_id, agent_id, version, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 1, 'desk', 'private', $3, 'pi', $4)`, workspaceID, agentID, revokedID, ownerID); err != nil {
		t.Fatalf("seed agent config: %v", err)
	}

	// Another computer with the same hostname must keep its own bindings.
	otherID, otherAgentID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, hostname, os, arch, kind, daemon_state, revoked_at, device_id)
		VALUES ($1, $2, 'MacBook', 'macbook', 'darwin', 'arm64', 'user', 'offline', now(), 'othercomputer')`,
		otherID, workspaceID); err != nil {
		t.Fatalf("seed other machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 'elsewhere', 'private', $3, 'pi', $4)`, otherAgentID, workspaceID, otherID, ownerID); err != nil {
		t.Fatalf("seed other agent: %v", err)
	}

	svc := New(pool, Options{})
	token, err := svc.CreateLocalRuntimeToken(ctx, workspaceID, ownerID, RequestMeta{})
	if err != nil {
		t.Fatalf("create desktop token: %v", err)
	}
	result, err := svc.Enroll(ctx, EnrollInput{
		Token: token.Token, Name: "MacBook", Hostname: "macbook", OS: "darwin", Arch: "arm64",
		DaemonVersion: "1.0.0", Capacity: 1,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	otherBound := ""
	if err := pool.QueryRow(ctx, `SELECT coalesce(machine_id::text, '') FROM agents WHERE id = $1`, otherAgentID).Scan(&otherBound); err != nil {
		t.Fatalf("read other agent: %v", err)
	}
	if otherBound != otherID {
		t.Fatalf("agent of another computer = %q, want %q", otherBound, otherID)
	}
	for _, query := range []string{
		`SELECT coalesce(machine_id::text, '') FROM agents WHERE id = $1`,
		`SELECT coalesce(machine_id::text, '') FROM agent_config_versions WHERE agent_id = $1 AND version = 1`,
	} {
		bound := ""
		if err := pool.QueryRow(ctx, query, agentID).Scan(&bound); err != nil {
			t.Fatalf("read binding: %v", err)
		}
		if bound != result.MachineID {
			t.Fatalf("binding = %q, want the live machine %q", bound, result.MachineID)
		}
	}
}

// TestHeartbeatRepairsBindingsOfAnOlderRecord covers a Daemon that is still running an older build:
// heartbeats adopt the bindings stranded on the unbind-revoked duplicates of the same computer, with
// or without a hardware identity, so the repair does not wait for an upgrade.
func TestHeartbeatLearnsTheComputerOfAnOlderRecord(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newMachineTestPool(t, "podgents_machine_heartbeat_it")

	workspaceID, ownerID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		ownerID, ownerID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	svc := New(pool, Options{})
	token, err := svc.CreateLocalRuntimeToken(ctx, workspaceID, ownerID, RequestMeta{})
	if err != nil {
		t.Fatalf("create desktop token: %v", err)
	}
	enrolled, err := svc.Enroll(ctx, EnrollInput{
		Token: token.Token, Name: "MacBook", Hostname: "macbook", OS: "darwin", Arch: "arm64",
		DaemonVersion: "1.0.0", Capacity: 1,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}

	revokedID, agentID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, hostname, os, arch, kind, owner_user_id, daemon_state, revoked_at)
		VALUES ($1, $2, 'MacBook', 'macbook', 'darwin', 'arm64', 'desktop', $3, 'offline', now())`,
		revokedID, workspaceID, ownerID); err != nil {
		t.Fatalf("seed revoked machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 'desk', 'private', $3, 'pi', $4)`, agentID, workspaceID, revokedID, ownerID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	// An older Daemon reports no hardware identity at all and must still repair the bindings.
	if _, err := svc.Heartbeat(ctx, enrolled.MachineToken, HeartbeatInput{
		DaemonVersion: "1.0.0", DaemonState: "online", Capacity: 1,
	}, RequestMeta{}); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	bound := ""
	if err := pool.QueryRow(ctx, `SELECT coalesce(machine_id::text, '') FROM agents WHERE id = $1`, agentID).Scan(&bound); err != nil {
		t.Fatalf("read agent: %v", err)
	}
	if bound != enrolled.MachineID {
		t.Fatalf("agent machine = %q, want %q", bound, enrolled.MachineID)
	}

	// A later beat still learns and keeps the hardware identity.
	const deviceID = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	if _, err := svc.Heartbeat(ctx, enrolled.MachineToken, HeartbeatInput{
		DaemonVersion: "1.1.0", DaemonState: "online", Capacity: 1, DeviceID: deviceID,
	}, RequestMeta{}); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	stored := ""
	if err := pool.QueryRow(ctx, `SELECT coalesce(device_id, '') FROM machines WHERE id = $1`, enrolled.MachineID).Scan(&stored); err != nil {
		t.Fatalf("read machine: %v", err)
	}
	if stored != deviceID {
		t.Fatalf("device id = %q, want %q", stored, deviceID)
	}
}

// TestAdoptionMatchesRecordsWithoutHostname covers enrolment that stored no hostname: the record is
// recognised by the name it enrolled with, which is the hostname by default.
func TestAdoptionMatchesRecordsWithoutHostname(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newMachineTestPool(t, "podgents_machine_nohost_it")

	workspaceID, actorID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'admin')`,
		actorID, actorID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	revokedID, agentID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, kind, daemon_state, revoked_at)
		VALUES ($1, $2, 'build-01', 'linux', 'amd64', 'user', 'offline', now())`,
		revokedID, workspaceID); err != nil {
		t.Fatalf("seed revoked machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 'builder', 'private', $3, 'claude-code', $4)`, agentID, workspaceID, revokedID, actorID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	svc := New(pool, Options{Installer: fakeInstaller{configured: true}})
	token, err := svc.CreateConnectToken(ctx, workspaceID, actorID, RequestMeta{})
	if err != nil {
		t.Fatalf("create connect token: %v", err)
	}
	enrolled, err := svc.Enroll(ctx, EnrollInput{
		Token: token.Token, Name: "build-01", Hostname: "build-01", OS: "linux", Arch: "amd64",
		DaemonVersion: "0.1.2", Capacity: 1,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	bound := ""
	if err := pool.QueryRow(ctx, `SELECT coalesce(machine_id::text, '') FROM agents WHERE id = $1`, agentID).Scan(&bound); err != nil {
		t.Fatalf("read agent: %v", err)
	}
	if bound != enrolled.MachineID {
		t.Fatalf("agent machine = %q, want %q", bound, enrolled.MachineID)
	}
}

// TestHeartbeatKeepsDeliberateUnbinds covers the records an owner unbound on purpose: their bindings
// stay where they are instead of following a live machine on the same host.
func TestHeartbeatKeepsDeliberateUnbinds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newMachineTestPool(t, "podgents_machine_deliberate_it")

	workspaceID, ownerID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		ownerID, ownerID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	svc := New(pool, Options{})
	token, err := svc.CreateLocalRuntimeToken(ctx, workspaceID, ownerID, RequestMeta{})
	if err != nil {
		t.Fatalf("create desktop token: %v", err)
	}
	enrolled, err := svc.Enroll(ctx, EnrollInput{
		Token: token.Token, Name: "MacBook", Hostname: "macbook", OS: "darwin", Arch: "arm64",
		DaemonVersion: "1.0.0", Capacity: 1,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}

	revokedID, agentID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, hostname, os, arch, kind, owner_user_id, daemon_state, revoked_at, revocation_reason)
		VALUES ($1, $2, 'MacBook', 'macbook', 'darwin', 'arm64', 'desktop', $3, 'offline', now(), 'admin_revoked')`,
		revokedID, workspaceID, ownerID); err != nil {
		t.Fatalf("seed revoked machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1, $2, 'desk', 'private', $3, 'pi', $4)`, agentID, workspaceID, revokedID, ownerID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := svc.Heartbeat(ctx, enrolled.MachineToken, HeartbeatInput{
		DaemonVersion: "1.0.0", DaemonState: "online", Capacity: 1,
	}, RequestMeta{}); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	bound := ""
	if err := pool.QueryRow(ctx, `SELECT coalesce(machine_id::text, '') FROM agents WHERE id = $1`, agentID).Scan(&bound); err != nil {
		t.Fatalf("read agent: %v", err)
	}
	if bound != revokedID {
		t.Fatalf("agent machine = %q, want the unbound record %q", bound, revokedID)
	}
}
