// Package lifecycle enforces one instance per data directory.
//
// Different data directories hold independent registrations and run side by side: a desktop
// runtime next to a service install, or Daemons enrolled in different control planes. A duplicate
// start on the same data dir never silently "succeeds": when the lock cannot be taken, the
// holder's metadata is read and ErrAlreadyRunning is returned. The lock is a cross-process file
// lock released automatically when the process exits (including on kill), so no permanently
// blocking deadlock file is left behind.
package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// ErrAlreadyRunning reports that a managed instance already holds the single-instance lock.
var ErrAlreadyRunning = errors.New("another podgents daemon instance is already running")

// Metadata is public information about a running daemon, used for diagnostics and CLI status.
type Metadata struct {
	PID          int       `json:"pid"`
	Version      string    `json:"version"`
	StartedAt    time.Time `json:"started_at"`
	ControlPlane []string  `json:"control_plane"`
	DataDir      string    `json:"data_dir"`
}

// Instance is a held single instance.
type Instance struct {
	Path        string
	lock        *flock.Flock
	metadata    *Metadata
	registryDir string
}

func (i *Instance) Metadata() *Metadata {
	if i == nil {
		return nil
	}
	return i.metadata
}

// Acquire takes the data-dir single-instance lock and registers the instance for host diagnostics.
// On failure it returns the holder's info (possibly nil) instead of silently starting a second instance.
func Acquire(dataDir string, metadata Metadata) (*Instance, *Metadata, error) {
	return AcquireWithRegistry(dataDir, DefaultInstanceDir(), metadata)
}

// AcquireWithRegistry allows injecting the host registry directory; an empty value skips the
// registry (tests only). Only the data-dir lock decides whether an instance may run.
func AcquireWithRegistry(dataDir, registryDir string, metadata Metadata) (*Instance, *Metadata, error) {
	instance, holder, err := acquireDataDir(dataDir, metadata)
	if err != nil {
		return nil, holder, err
	}
	instance.registryDir = registryDir
	if instance.metadata != nil {
		_ = registerInstance(registryDir, *instance.metadata)
	}
	return instance, holder, nil
}

func acquireDataDir(dataDir string, metadata Metadata) (*Instance, *Metadata, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create data dir %s: %w", dataDir, err)
	}
	// The directory may be pre-created by a service manager or install script
	// (e.g. the launchd log path); tighten it to 0700 so registration
	// credentials and the run ledger are not readable by other local users.
	if err := os.Chmod(dataDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("chmod data dir %s: %w", dataDir, err)
	}
	path := filepath.Join(dataDir, "daemon.lock")
	instanceLock := flock.New(path)
	locked, err := instanceLock.TryLock()
	if err != nil {
		return nil, nil, fmt.Errorf("lock %s: %w", path, err)
	}
	if !locked {
		holder, _ := ReadMetadata(dataDir)
		return nil, holder, ErrAlreadyRunning
	}
	metadata.PID = os.Getpid()
	if metadata.StartedAt.IsZero() {
		metadata.StartedAt = time.Now().UTC()
	}
	metadata.DataDir = dataDir
	if err := writeMetadata(path+".json", metadata); err != nil {
		_ = instanceLock.Unlock()
		return nil, nil, err
	}
	return &Instance{Path: path, lock: instanceLock, metadata: &metadata}, &metadata, nil
}

// Release releases the lock and removes the metadata.
func (i *Instance) Release() error {
	if i == nil {
		return nil
	}
	if i.lock != nil {
		_ = os.Remove(i.Path + ".json")
		_ = i.lock.Unlock()
	}
	if i.metadata != nil {
		unregisterInstance(i.registryDir, i.metadata.DataDir)
	}
	return nil
}

// ReadMetadata reads the current holder's metadata; returns nil when absent.
func ReadMetadata(dataDir string) (*Metadata, error) {
	path := filepath.Join(dataDir, "daemon.lock.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var metadata Metadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("parse daemon metadata: %w", err)
	}
	return &metadata, nil
}

// Running reports whether an instance currently holds the lock without changing it.
// Returns false when the data dir or lock file is absent; conservatively returns true when probing fails.
func Running(dataDir string) bool {
	lockPath := filepath.Join(dataDir, "daemon.lock")
	if _, err := os.Stat(lockPath); errors.Is(err, os.ErrNotExist) {
		return false
	}
	probe := flock.New(lockPath)
	locked, err := probe.TryLock()
	if err != nil {
		// Conservatively return true when probing fails, so no instance is assumed absent and started concurrently.
		return true
	}
	if locked {
		_ = probe.Unlock()
		return false
	}
	return true
}

func writeMetadata(path string, metadata Metadata) error {
	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write daemon metadata: %w", err)
	}
	return nil
}
