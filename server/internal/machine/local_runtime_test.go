package machine

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestDesktopLocalRuntimeEnrollment is a real PostgreSQL integration test: multiple desktop
// devices owned by the same member stay active concurrently, keep their own Agent bindings,
// and enforce disconnect / admin revoke / restore independently per device.
func TestDesktopLocalRuntimeEnrollment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newMachineTestPool(t, "podgents_local_runtime_it")

	workspaceID, userID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		userID, userID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	svc := New(pool, Options{})
	const macDevice = "1111111111111111111111111111111111111111111111111111111111111111"
	const winDevice = "2222222222222222222222222222222222222222222222222222222222222222"
	enroll := func(name, osName, arch, deviceID string) string {
		token, err := svc.CreateLocalRuntimeTokenFor(ctx, workspaceID, userID, LocalRuntimeTarget{DeviceID: deviceID}, RequestMeta{})
		if err != nil {
			t.Fatalf("create desktop token: %v", err)
		}
		result, err := svc.Enroll(ctx, EnrollInput{
			Token: token.Token, Name: name, Hostname: name, OS: osName, Arch: arch,
			DaemonVersion: "1.0.0", Capacity: 1, DeviceID: deviceID,
		}, RequestMeta{})
		if err != nil {
			t.Fatalf("enroll: %v", err)
		}
		return result.MachineID
	}

	macID := enroll("MacBook", "darwin", "arm64", macDevice)
	var kind, owner string
	var revokedAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT kind, owner_user_id::text, revoked_at FROM machines WHERE id = $1`, macID,
	).Scan(&kind, &owner, &revokedAt); err != nil {
		t.Fatalf("read machine: %v", err)
	}
	if kind != "desktop" || owner != userID || revokedAt != nil {
		t.Fatalf("machine = kind %q owner %q revoked %v, want an active desktop device of the caller", kind, owner, revokedAt)
	}

	// Enrolling a second computer keeps both desktop devices active concurrently.
	winID := enroll("Windows-PC", "windows", "amd64", winDevice)
	if winID == macID {
		t.Fatal("a different computer must get its own machine row")
	}
	if err := pool.QueryRow(ctx, `SELECT revoked_at FROM machines WHERE id = $1`, macID).Scan(&revokedAt); err != nil {
		t.Fatalf("read mac machine: %v", err)
	}
	if revokedAt != nil {
		t.Fatal("enrolling a second device must not revoke the first desktop device")
	}
	var active int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL`,
		workspaceID, userID).Scan(&active); err != nil {
		t.Fatalf("count active devices: %v", err)
	}
	if active != 2 {
		t.Fatalf("active desktop devices = %d, want 2", active)
	}

	// Agents bound to MacBook stay bound to MacBook when Windows-PC connects or reconnects.
	macAgentID := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, machine_id, runtime_kind, tool, created_by)
		VALUES ($1, $2, 'mac-desk', 'private', $3, 'local', 'pi', $4)`, macAgentID, workspaceID, macID, userID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_config_versions (workspace_id, agent_id, version, name, visibility, machine_id, runtime_kind, tool, created_by)
		VALUES ($1, $2, 1, 'mac-desk', 'private', $3, 'local', 'pi', $4)`, workspaceID, macAgentID, macID, userID); err != nil {
		t.Fatalf("seed agent config: %v", err)
	}
	if reWin := enroll("Windows-PC", "windows", "amd64", winDevice); reWin != winID {
		t.Fatalf("re-enrolled windows = %q, want %q", reWin, winID)
	}
	var boundMachine string
	if err := pool.QueryRow(ctx, `SELECT machine_id::text FROM agents WHERE id = $1`, macAgentID).Scan(&boundMachine); err != nil {
		t.Fatalf("read agent machine: %v", err)
	}
	if boundMachine != macID {
		t.Fatalf("mac agent machine = %q, want %q", boundMachine, macID)
	}

	items, err := svc.List(ctx, workspaceID)
	if err != nil {
		t.Fatalf("list machines: %v", err)
	}
	listed := 0
	for _, item := range items {
		if item.Kind == "desktop" && (item.ID == macID || item.ID == winID) {
			listed++
		}
	}
	if listed != 2 {
		t.Fatalf("machine list = %+v, want both desktop devices listed", items)
	}

	// Admin revoke blocks only the revoked computer; the user's other computer stays active.
	if _, err := svc.Revoke(ctx, workspaceID, macID, userID, RequestMeta{}); err != nil {
		t.Fatalf("revoke desktop device: %v", err)
	}
	macStatus, err := svc.LocalRuntimeStatusFor(ctx, workspaceID, userID, LocalRuntimeTarget{DeviceID: macDevice})
	if err != nil {
		t.Fatalf("status after revoke: %v", err)
	}
	if macStatus.State != "admin_revoked" || macStatus.MachineID != macID {
		t.Fatalf("mac status after revoke = %+v, want admin_revoked for %q", macStatus, macID)
	}
	winStatus, err := svc.LocalRuntimeStatusFor(ctx, workspaceID, userID, LocalRuntimeTarget{DeviceID: winDevice})
	if err != nil {
		t.Fatalf("windows status after mac revoke: %v", err)
	}
	if winStatus.State != "active" || winStatus.MachineID != winID {
		t.Fatalf("windows status = %+v, want active for %q", winStatus, winID)
	}
	if _, err := svc.CreateLocalRuntimeTokenFor(ctx, workspaceID, userID, LocalRuntimeTarget{DeviceID: macDevice}, RequestMeta{}); err == nil {
		t.Fatal("CreateLocalRuntimeTokenFor must fail for an admin_revoked device")
	}
	// Windows can still request a token while MacBook is admin_revoked.
	if _, err := svc.CreateLocalRuntimeTokenFor(ctx, workspaceID, userID, LocalRuntimeTarget{DeviceID: winDevice}, RequestMeta{}); err != nil {
		t.Fatalf("windows token should still succeed: %v", err)
	}

	// Restoring MacBook lifts the block for MacBook only and re-enrollment keeps its machine ID.
	if _, err := svc.Restore(ctx, workspaceID, macID, userID, RequestMeta{}); err != nil {
		t.Fatalf("restore desktop device: %v", err)
	}
	macStatus, err = svc.LocalRuntimeStatusFor(ctx, workspaceID, userID, LocalRuntimeTarget{DeviceID: macDevice})
	if err != nil {
		t.Fatalf("status after restore: %v", err)
	}
	if macStatus.State != "restored" {
		t.Fatalf("status after restore = %+v, want restored", macStatus)
	}
	if reMac := enroll("MacBook", "darwin", "arm64", macDevice); reMac != macID {
		t.Fatalf("restored mac = %q, want same machine %q", reMac, macID)
	}

	// Self-service disconnect targets one device without disconnecting the other.
	winStatus, err = svc.DisconnectLocalRuntimeFor(ctx, workspaceID, userID, winID, RequestMeta{})
	if err != nil {
		t.Fatalf("disconnect windows runtime: %v", err)
	}
	if winStatus.State != "disconnected" || winStatus.MachineID != winID {
		t.Fatalf("windows status after disconnect = %+v, want disconnected for %q", winStatus, winID)
	}
	macStatus, err = svc.LocalRuntimeStatusFor(ctx, workspaceID, userID, LocalRuntimeTarget{DeviceID: macDevice})
	if err != nil {
		t.Fatalf("mac status after windows disconnect: %v", err)
	}
	if macStatus.State != "active" || macStatus.MachineID != macID {
		t.Fatalf("mac status after windows disconnect = %+v, want active", macStatus)
	}
	if reWin := enroll("Windows-PC", "windows", "amd64", winDevice); reWin != winID {
		t.Fatalf("reconnected windows = %q, want %q", reWin, winID)
	}
}

// TestLocalRuntimeReportsStandaloneMachineInSameWorkspace verifies that LocalRuntimeStatusFor
// reports an active standalone Daemon sharing the same hardware identity only in the same
// workspace, and clears it once the desktop runtime takes over or the standalone machine is revoked.
func TestLocalRuntimeReportsStandaloneMachineInSameWorkspace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newMachineTestPool(t, "podgents_local_runtime_standalone_it")

	wsA, wsB, userID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, id := range []string{wsA, wsB} {
		if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, id); err != nil {
			t.Fatalf("seed workspace %s: %v", id, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		userID, userID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	svc := New(pool, Options{Installer: fakeInstaller{configured: true}})
	const deviceID = "3333333333333333333333333333333333333333333333333333333333333333"

	connectToken, err := svc.CreateConnectToken(ctx, wsA, userID, RequestMeta{})
	if err != nil {
		t.Fatalf("create standalone connect token: %v", err)
	}
	standalone, err := svc.Enroll(ctx, EnrollInput{
		Token: connectToken.Token, Name: "dev-mac", Hostname: "dev-mac.local", OS: "darwin", Arch: "arm64",
		DaemonVersion: "0.2.0", Capacity: 2, DeviceID: deviceID,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("enroll standalone daemon: %v", err)
	}
	if _, err := svc.Heartbeat(ctx, standalone.MachineToken, HeartbeatInput{
		DaemonVersion: "0.2.0", DaemonState: "online", Capacity: 2, DeviceID: deviceID,
	}, RequestMeta{}); err != nil {
		t.Fatalf("heartbeat standalone daemon: %v", err)
	}

	// Same workspace sees the active standalone machine on this computer.
	statusA, err := svc.LocalRuntimeStatusFor(ctx, wsA, userID, LocalRuntimeTarget{DeviceID: deviceID})
	if err != nil {
		t.Fatalf("status wsA: %v", err)
	}
	if statusA.State != "none" || statusA.StandaloneMachine == nil {
		t.Fatalf("wsA status = %+v, want state=none with standalone_machine", statusA)
	}
	if statusA.StandaloneMachine.ID != standalone.MachineID ||
		statusA.StandaloneMachine.Name != "dev-mac" ||
		statusA.StandaloneMachine.DaemonVersion != "0.2.0" ||
		statusA.StandaloneMachine.DaemonState != "online" {
		t.Fatalf("standalone_machine = %+v, want dev-mac v0.2.0 online (%q)", statusA.StandaloneMachine, standalone.MachineID)
	}

	// Different workspace on the same computer has no standalone conflict.
	statusB, err := svc.LocalRuntimeStatusFor(ctx, wsB, userID, LocalRuntimeTarget{DeviceID: deviceID})
	if err != nil {
		t.Fatalf("status wsB: %v", err)
	}
	if statusB.State != "none" || statusB.StandaloneMachine != nil {
		t.Fatalf("wsB status = %+v, want state=none and no standalone_machine", statusB)
	}

	// Switching wsA to desktop runtime reuses the machine record and clears standalone_machine.
	desktopToken, err := svc.CreateLocalRuntimeTokenFor(ctx, wsA, userID, LocalRuntimeTarget{DeviceID: deviceID}, RequestMeta{})
	if err != nil {
		t.Fatalf("create desktop token: %v", err)
	}
	switched, err := svc.Enroll(ctx, EnrollInput{
		Token: desktopToken.Token, Name: "dev-mac", Hostname: "dev-mac.local", OS: "darwin", Arch: "arm64",
		DaemonVersion: "0.2.1", Capacity: 1, DeviceID: deviceID,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("enroll desktop runtime: %v", err)
	}
	if switched.MachineID != standalone.MachineID {
		t.Fatalf("switched machine = %q, want reused %q", switched.MachineID, standalone.MachineID)
	}
	statusAfterSwitch, err := svc.LocalRuntimeStatusFor(ctx, wsA, userID, LocalRuntimeTarget{DeviceID: deviceID})
	if err != nil {
		t.Fatalf("status after switch: %v", err)
	}
	if statusAfterSwitch.State != "active" || statusAfterSwitch.StandaloneMachine != nil {
		t.Fatalf("status after switch = %+v, want active with no standalone_machine", statusAfterSwitch)
	}

	// A revoked standalone machine does not trigger a conflict.
	revokedToken, err := svc.CreateConnectToken(ctx, wsB, userID, RequestMeta{})
	if err != nil {
		t.Fatalf("create wsB connect token: %v", err)
	}
	standaloneB, err := svc.Enroll(ctx, EnrollInput{
		Token: revokedToken.Token, Name: "dev-mac", Hostname: "dev-mac.local", OS: "darwin", Arch: "arm64",
		DaemonVersion: "0.2.0", Capacity: 2, DeviceID: deviceID,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("enroll wsB standalone: %v", err)
	}
	if _, err := svc.Revoke(ctx, wsB, standaloneB.MachineID, userID, RequestMeta{}); err != nil {
		t.Fatalf("revoke wsB standalone: %v", err)
	}
	statusRevoked, err := svc.LocalRuntimeStatusFor(ctx, wsB, userID, LocalRuntimeTarget{DeviceID: deviceID})
	if err != nil {
		t.Fatalf("status wsB after revoke: %v", err)
	}
	if statusRevoked.StandaloneMachine != nil {
		t.Fatalf("revoked standalone should not be reported: %+v", statusRevoked)
	}
}
