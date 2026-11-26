package lifecycle_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/daemon/internal/lifecycle"
)

func TestSingleInstance(t *testing.T) {
	dataDir := t.TempDir()

	first, _, err := lifecycle.AcquireWithRegistry(dataDir, "", lifecycle.Metadata{Version: "test"})
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if !lifecycle.Running(dataDir) {
		t.Fatal("Running should report true while the lock is held")
	}

	// A second instance must get explicit diagnostics instead of starting concurrently.
	second, holder, err := lifecycle.AcquireWithRegistry(dataDir, "", lifecycle.Metadata{Version: "test"})
	if !errors.Is(err, lifecycle.ErrAlreadyRunning) {
		t.Fatalf("second acquire err = %v, want ErrAlreadyRunning", err)
	}
	if second != nil {
		t.Fatal("second acquire must not return an instance")
	}
	if holder == nil || holder.PID == 0 {
		t.Fatal("holder metadata should be readable for diagnostics")
	}

	if err := first.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if lifecycle.Running(dataDir) {
		t.Fatal("Running should report false after release")
	}

	third, _, err := lifecycle.AcquireWithRegistry(dataDir, "", lifecycle.Metadata{Version: "test"})
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	if err := third.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestSeparateDataDirsRunSideBySide(t *testing.T) {
	registry := t.TempDir()
	firstDir := t.TempDir()
	secondDir := t.TempDir()

	first, _, err := lifecycle.AcquireWithRegistry(firstDir, registry, lifecycle.Metadata{Version: "first"})
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if own := lifecycle.InspectHostDir(registry, firstDir); own.Held || len(own.Instances) != 1 {
		t.Fatalf("a daemon must not see itself as the blocker: %+v", own)
	}
	// A desktop runtime and a service install keep separate data dirs; both may run.
	second, holder, err := lifecycle.AcquireWithRegistry(secondDir, registry, lifecycle.Metadata{Version: "second"})
	if err != nil {
		t.Fatalf("second data dir must run too, got %v", err)
	}
	if holder == nil || holder.DataDir != secondDir {
		t.Fatalf("holder should describe the second instance, got %+v", holder)
	}

	// The host registry names both for diagnostics; the other one is the blocker, never the caller itself.
	status := lifecycle.InspectHostDir(registry, "")
	if len(status.Instances) != 2 {
		t.Fatalf("instances = %+v, want both running daemons", status.Instances)
	}
	fromFirst := lifecycle.InspectHostDir(registry, firstDir)
	if !fromFirst.Held || fromFirst.Holder == nil || fromFirst.Holder.DataDir != secondDir {
		t.Fatalf("blocker for the first daemon = %+v, want the second instance", fromFirst.Holder)
	}

	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if status := lifecycle.InspectHostDir(registry, ""); len(status.Instances) != 1 {
		t.Fatalf("instances = %+v, want only the remaining daemon", status.Instances)
	}
	_ = second.Release()
	if status := lifecycle.InspectHostDir(registry, ""); status.Held || len(status.Instances) != 0 {
		t.Fatalf("status = %+v, want an idle host after release", status)
	}
}

func TestInspectHostPrunesRecordsOfStoppedDaemons(t *testing.T) {
	registry := t.TempDir()
	dataDir := t.TempDir()
	instance, _, err := lifecycle.AcquireWithRegistry(dataDir, registry, lifecycle.Metadata{Version: "test"})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	recordDir, err := os.ReadDir(registry)
	if err != nil || len(recordDir) != 1 {
		t.Fatalf("registry = %v (%v), want one record", recordDir, err)
	}
	// Simulate a daemon that was killed: its lock is gone, the record stays behind.
	if err := instance.Release(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(registry, recordDir[0].Name()), []byte(`{"pid":424242,"data_dir":"`+dataDir+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if status := lifecycle.InspectHostDir(registry, ""); status.Held || len(status.Instances) != 0 {
		t.Fatalf("status = %+v, want the stale record pruned", status)
	}
	if entries, err := os.ReadDir(registry); err != nil || len(entries) != 0 {
		t.Fatalf("registry = %v (%v), want the stale record removed", entries, err)
	}
}

func TestReadMetadataWhenAbsent(t *testing.T) {
	metadata, err := lifecycle.ReadMetadata(t.TempDir())
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	if metadata != nil {
		t.Fatalf("expected nil metadata, got %+v", metadata)
	}
}

