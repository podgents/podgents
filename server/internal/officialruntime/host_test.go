package officialruntime

import (
	"os"
	"strings"
	"testing"
	"time"
)

func testHost(t *testing.T) *Host {
	t.Helper()
	dir := t.TempDir()
	return New(nil, Options{
		Enabled: true, DataDir: dir, ControlPlaneURL: "http://127.0.0.1:8080", Capacity: 2,
	})
}

// Tokens are the only copy of a machine credential on disk: a control-plane restart must reuse
// them instead of registering the host again.
func TestRegistrationsRoundTrip(t *testing.T) {
	host := testHost(t)
	host.entries["ws-1"] = registration{
		WorkspaceID: "ws-1", MachineID: "machine-1", ControlPlaneURL: "http://127.0.0.1:8080",
		MachineToken: "token-1", EnrolledAt: time.Now().UTC().Add(-time.Minute),
	}
	if err := host.saveRegistrations(); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(host.registrationPath())
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permissions = %o, want 0600", perm)
	}

	reloaded := &Host{entries: map[string]registration{}, opts: host.opts}
	reloaded.loadRegistrations()
	entry, ok := reloaded.entries["ws-1"]
	if !ok || entry.MachineToken != "token-1" || entry.MachineID != "machine-1" {
		t.Fatalf("entry = %+v, want the stored token and machine", entry)
	}
}

// The Daemon writes the same file; a write that drops or rewrites an entry must be detected so the
// host can put its token back.
func TestRegistrationsMatchDiskDetectsDaemonWrites(t *testing.T) {
	host := testHost(t)
	host.entries["ws-1"] = registration{
		WorkspaceID: "ws-1", MachineID: "machine-1", ControlPlaneURL: "http://127.0.0.1:8080",
		MachineToken: "token-1", EnrolledAt: time.Now().UTC(),
	}
	if host.registrationsMatchDisk() {
		t.Fatal("a missing file must not count as matching")
	}
	if err := host.saveRegistrations(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if !host.registrationsMatchDisk() {
		t.Fatal("a freshly written file must match")
	}

	// Heartbeat fields the Daemon maintains are not owned by the host and must not force rewrites.
	updated := host.entries["ws-1"]
	now := time.Now().UTC()
	updated.LastHeartbeatAt = &now
	updated.State = "active"
	host.entries["ws-1"] = updated
	if err := host.saveRegistrations(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if !host.registrationsMatchDisk() {
		t.Fatal("heartbeat-only changes must still match")
	}

	// The Daemon removes a registration after an unauthorized heartbeat: the host must notice.
	if err := os.WriteFile(host.registrationPath(), []byte(`{"version":1,"registrations":[]}`), 0o600); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if host.registrationsMatchDisk() {
		t.Fatal("a removed registration must be detected")
	}
}

// The agent tools run inside the same process tree: the child must not inherit the control
// plane's database URL or envelope key.
func TestChildEnvExcludesControlPlaneSecrets(t *testing.T) {
	t.Setenv("PODGENTS_DATABASE_URL", "postgres://secret")
	t.Setenv("PODGENTS_SECRET_ENCRYPTION_KEY", "super-secret-key")
	host := testHost(t)
	env := strings.Join(host.childEnv(), "\n")
	if strings.Contains(env, "secret") {
		t.Fatalf("child env leaks control-plane secrets: %s", env)
	}
	if !strings.Contains(env, "PODGENTS_DAEMON_OFFICIAL=1") {
		t.Fatalf("child env must mark the host as official: %s", env)
	}
	if !strings.Contains(env, "PODGENTS_DAEMON_DATA_DIR="+host.opts.DataDir) {
		t.Fatalf("child env must point at the runtime data dir: %s", env)
	}
}

func TestCommandMatchesBinaryKind(t *testing.T) {
	host := testHost(t)
	host.opts.Binary = "/app/podgents"
	if binary, args, err := host.command(); err != nil || binary != "/app/podgents" || firstArg(args) != "daemon" {
		t.Fatalf("command = (%q, %v, %v), want the unified CLI with its daemon subcommand", binary, args, err)
	}
	host.opts.Binary = "/app/podgents-daemon"
	if _, args, err := host.command(); err != nil || firstArg(args) != "run" {
		t.Fatalf("args = %v, want the standalone wrapper to run directly", args)
	}
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// A missing binary is reported instead of silently leaving the runtime offline forever.
func TestCommandRequiresBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	host := testHost(t)
	if _, _, err := host.command(); err == nil {
		t.Fatal("expected a missing-binary error")
	}
}
