package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// The host registry names the Daemons running on one machine. It is diagnostics, not a mutex:
// mutual exclusion is per data directory (see acquireDataDir), so a desktop runtime, a service
// install and a Daemon for another control plane can run side by side. Records hold only public
// information (pid/version/data dir), never credentials, and are pruned once their instance exits.

const (
	// instanceTempPrefix marks a record being written; inspectHost clears the ones left by a crash.
	instanceTempPrefix = ".instance-"
	instanceTempGrace  = time.Minute
)

// DefaultInstanceDir returns the host-level directory that lists running Daemons.
func DefaultInstanceDir() string {
	if runtime.GOOS == "windows" {
		base := os.Getenv("ProgramData")
		if base == "" {
			base = os.TempDir()
		}
		return filepath.Join(base, "PodGents", "instances")
	}
	return filepath.Join("/var/tmp", "podgents-daemon.instances")
}

// HostStatus is the host-level view of running Daemons, as reported for diagnostics.
type HostStatus struct {
	Path string `json:"path"`
	// Held reports another Daemon (different data dir) running on this host.
	Held bool `json:"held"`
	// Accessible is false when the registry cannot be read; the list is then unknown, not empty.
	Accessible bool `json:"accessible"`
	// Holder is the first other instance, kept for callers that want one name to show.
	Holder *Metadata `json:"holder,omitempty"`
	// Instances lists every live Daemon on this host, including the caller's own.
	Instances []Metadata `json:"instances,omitempty"`
}

// InspectHost lists the Daemons running on this host. dataDir identifies the calling Daemon: its
// own record never counts as "held", so a repeat start or install of the same data dir stays
// idempotent. An empty dataDir means "no exclusions".
func InspectHost(dataDir string) HostStatus {
	return inspectHost(DefaultInstanceDir(), dataDir)
}

// InspectHostDir reads the registry at dir instead of the default one.
func InspectHostDir(dir, dataDir string) HostStatus {
	return inspectHost(dir, dataDir)
}

func inspectHost(dir, dataDir string) HostStatus {
	status := HostStatus{Path: dir, Accessible: true}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			// Unreadable registry: report it instead of claiming the host is idle.
			status.Accessible = false
			status.Held = true
		}
		return status
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, instanceTempPrefix) {
			// A writer killed between creating its temporary file and renaming it leaves this behind.
			if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > instanceTempGrace {
				_ = os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		if filepath.Ext(name) != ".json" {
			continue
		}
		path := filepath.Join(dir, name)
		record, ok := readInstance(path)
		if !ok || !instanceAlive(record.DataDir) {
			// The instance exited without releasing: its own data-dir lock is free.
			_ = os.Remove(path)
			continue
		}
		status.Instances = append(status.Instances, record)
	}
	sort.Slice(status.Instances, func(i, j int) bool {
		if status.Instances[i].StartedAt.Equal(status.Instances[j].StartedAt) {
			return status.Instances[i].DataDir < status.Instances[j].DataDir
		}
		return status.Instances[i].StartedAt.Before(status.Instances[j].StartedAt)
	})
	for index := range status.Instances {
		if sameDataDir(status.Instances[index].DataDir, dataDir) {
			continue
		}
		status.Held = true
		status.Holder = &status.Instances[index]
		break
	}
	return status
}

// registerInstance records the running Daemon under its own data dir, overwriting the record left
// by a previous run of the same data dir.
func registerInstance(dir string, metadata Metadata) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	// 01777: every account writes its own record, and no account may replace another's (sticky).
	_ = os.Chmod(dir, 0o1777)
	data, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, instanceFile(metadata.DataDir))
	// Write a temporary file and rename it into place: the record is never left half-written, and a
	// symlink planted under this name is replaced rather than written through. A record owned by
	// another account cannot be replaced (the directory is sticky); the Daemon keeps running, it just
	// stays out of the registry.
	temp, err := os.CreateTemp(dir, instanceTempPrefix+"*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if _, err := temp.Write(append(data, '\n')); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	// 0644: the record holds no secrets, other accounts only read it.
	if err := os.Chmod(tempPath, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		// Windows cannot replace an existing target; drop it and retry once.
		_ = os.Remove(path)
		if retry := os.Rename(tempPath, path); retry != nil {
			return retry
		}
	}
	return nil
}

// unregisterInstance removes the record of a data dir that is shutting down.
func unregisterInstance(dir, dataDir string) {
	if dir == "" || dataDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(dir, instanceFile(dataDir)))
}

// instanceFile names a data dir's record without embedding its path in a file name.
func instanceFile(dataDir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dataDir)))
	return hex.EncodeToString(sum[:8]) + ".json"
}

func readInstance(path string) (Metadata, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Metadata{}, false
	}
	var record Metadata
	if err := json.Unmarshal(data, &record); err != nil || record.PID == 0 || record.DataDir == "" {
		return Metadata{}, false
	}
	return record, true
}

// instanceAlive reports whether the daemon of a data dir still holds its per-directory lock.
// A data dir this account cannot read is treated as alive: an unknown owner must not be reported
// as gone, or its record would be deleted while it keeps running.
func instanceAlive(dataDir string) bool {
	if _, err := os.Stat(dataDir); err != nil {
		return !os.IsNotExist(err)
	}
	probe := flock.New(filepath.Join(dataDir, "daemon.lock"))
	locked, err := probe.TryLock()
	if err != nil {
		return true
	}
	if locked {
		_ = probe.Unlock()
		return false
	}
	return true
}

func sameDataDir(left, right string) bool {
	if right == "" {
		return false
	}
	leftClean := filepath.Clean(left)
	rightClean := filepath.Clean(right)
	if leftClean == rightClean {
		return true
	}
	// Comparing resolved paths keeps symlinked spellings (e.g. /tmp vs /private/tmp) together.
	leftReal, leftErr := filepath.EvalSymlinks(leftClean)
	rightReal, rightErr := filepath.EvalSymlinks(rightClean)
	return leftErr == nil && rightErr == nil && leftReal == rightReal
}
