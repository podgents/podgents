package lifecycle

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The registry is writable by every account on the host, so a record path must never follow a
// planted symlink: writing through one would let another account choose the file this daemon writes.
func TestRegisterInstanceReplacesAPlantedSymlink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	record := filepath.Join(dir, instanceFile(dataDir))
	if err := os.Symlink(victim, record); err != nil {
		t.Fatal(err)
	}

	if err := registerInstance(dir, Metadata{PID: 42, DataDir: dataDir}); err != nil {
		t.Fatalf("register: %v", err)
	}
	content, err := os.ReadFile(victim)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "original" {
		t.Fatalf("victim = %q, the record must not be written through a symlink", content)
	}
	info, err := os.Lstat(record)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("record mode = %v, want a regular file replacing the symlink", info.Mode())
	}
	if stored, ok := readInstance(record); !ok || stored.PID != 42 {
		t.Fatalf("record = %+v, want the running instance", stored)
	}
}

// A record of another account's daemon cannot be probed: its data dir is unreadable here, and
// "unknown" must not be reported as gone.
func TestInstanceAliveTreatsAnUnreadableDataDirAsAlive(t *testing.T) {
	parent := t.TempDir()
	locked := filepath.Join(parent, "private")
	if err := os.MkdirAll(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	if _, err := os.Stat(locked); err == nil {
		t.Skip("running with permissions that ignore the directory mode")
	}

	if !instanceAlive(locked) {
		t.Fatal("an unreadable data dir must be reported as alive, not pruned")
	}
}

// A daemon killed while writing a record leaves a temporary file; a scan clears old ones and keeps
// the file another daemon is writing right now.
func TestInspectHostClearsStaleTemporaryRecords(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, instanceTempPrefix+"stale")
	fresh := filepath.Join(dir, instanceTempPrefix+"fresh")
	for _, path := range []string{stale, fresh} {
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	if status := InspectHostDir(dir, ""); status.Held || len(status.Instances) != 0 {
		t.Fatalf("status = %+v, want an idle host", status)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale temporary record still present (%v)", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("a record being written now must stay: %v", err)
	}
}
