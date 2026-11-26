package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// maxAttempts caps consecutive failed readiness checks, counted once per
// process start; the maxAttempts-th start triggers a rollback.
// Retrying covers transient failures such as slow disks or probe timeouts
// without leaving a machine permanently unable to boot.
const maxAttempts = 3

// PendingTarget is the target of the current activation.
type PendingTarget struct {
	Version string `json:"version"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
}

// State is the persisted version selector, retained across restarts.
//
// It lives in state.json rather than the unit file: the unit is installed by
// root and upgrades must not depend on editing it, while the daemon writes the
// selector under its own service account, keeping the permission boundary intact.
type State struct {
	Current           string         `json:"current"`
	Previous          string         `json:"previous,omitempty"`
	Pending           *PendingTarget `json:"pending,omitempty"`
	Attempts          int            `json:"attempts"`
	Blocked           []string       `json:"blocked,omitempty"`
	RolledBack        bool           `json:"rolled_back,omitempty"`
	RolledBackVersion string         `json:"rolled_back_version,omitempty"`
	RolledBackError   string         `json:"rolled_back_error,omitempty"`
}

// ErrRollbackUnavailable means no previous version is recorded; the current
// version is kept and reported rather than leaving the machine down.
var ErrRollbackUnavailable = errors.New("rollback unavailable: no previous version recorded")

// LoadState reads the selector; a missing file returns an empty state, not an error.
func LoadState(path string) (State, error) {
	var state State
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("parse update state %s: %w", path, err)
	}
	return state, nil
}

// SaveState writes the selector atomically (temp file, rename, directory fsync).
func SaveState(path string, state State) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create update state dir: %w", err)
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return err
	}
	if directory, err := os.Open(dir); err == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return nil
}

// InitializeState records the current version on first install or migration;
// existing state is left untouched so rollback information is preserved.
func InitializeState(path, currentBinary string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !isExecutable(currentBinary) {
		return fmt.Errorf("update state init: %s is not an executable file", currentBinary)
	}
	return SaveState(path, State{Current: currentBinary})
}

// Next decides which binary to run at startup and handles rollback when the
// previous activation failed its readiness check.
//
// Every start increments attempts: a process that starts but fails readiness
// (registration failure, version probe mismatch) is counted too, since that is
// how a startup-stage hang manifests.
func Next(path string) (State, string, error) {
	state, err := LoadState(path)
	if err != nil {
		return State{}, "", err
	}
	if state.Current == "" {
		return State{}, "", fmt.Errorf("update state %s has no current binary", path)
	}
	if state.Pending != nil {
		if !isExecutable(state.Pending.Path) {
			state.Attempts = maxAttempts
		}
		if state.Attempts+1 >= maxAttempts {
			if state.Previous == "" || !isExecutable(state.Previous) {
				// No rollback target: keep the current version and leave the
				// failure recorded in state for the control plane to handle;
				// never leave the machine unable to start.
				state.Pending = nil
				state.Attempts = 0
				state.RolledBack = false
				state.RolledBackError = CodeReadinessFailed
				if err := SaveState(path, state); err != nil {
					return State{}, "", err
				}
				return state, state.Current, nil
			}
			// Only quarantine the artifact when the binary never ran; a process
			// that starts but fails readiness (registration, unreachable
			// platform) is an environment issue, so roll back without
			// permanently quarantining a valid artifact.
			blocked := state.Pending.SHA256
			if !startedMarker(path, state.Pending.Version) {
				state.Blocked = appendUnique(state.Blocked, blocked)
			}
			state.RolledBack = true
			state.RolledBackVersion = state.Pending.Version
			state.RolledBackError = CodeReadinessFailed
			state.Current, state.Previous = state.Previous, ""
			state.Pending = nil
			state.Attempts = 0
			if err := SaveState(path, state); err != nil {
				return State{}, "", err
			}
			return state, state.Current, nil
		}
		state.Attempts++
		if err := SaveState(path, state); err != nil {
			return State{}, "", err
		}
	}
	if !isExecutable(state.Current) {
		// Current binary is broken but a pending target exists: try pending,
		// which may be intact.
		if state.Pending != nil && isExecutable(state.Pending.Path) {
			return state, state.Pending.Path, nil
		}
		return State{}, "", fmt.Errorf("update state: current binary %s is not executable", state.Current)
	}
	return state, state.Current, nil
}

// PrepareActivation persists the activation target before exit.
func PrepareActivation(path, version, targetPath, sha string) error {
	state, err := LoadState(path)
	if err != nil {
		return err
	}
	if !isExecutable(targetPath) {
		return fmt.Errorf("update activation: %s is not executable", targetPath)
	}
	for _, blocked := range state.Blocked {
		if blocked == sha {
			return fmt.Errorf("update activation: artifact %s is quarantined", sha)
		}
	}
	if state.Pending != nil {
		return errors.New("update activation: a previous activation has not passed readiness")
	}
	previous := state.Current
	state.Previous = previous
	state.Current = targetPath
	state.Pending = &PendingTarget{Version: version, Path: targetPath, SHA256: sha}
	state.Attempts = 0
	state.RolledBack = false
	state.RolledBackVersion = ""
	state.RolledBackError = ""
	return SaveState(path, state)
}

// MarkReady commits the activation once ready: pending is cleared and the
// rollback counter is reset.
func MarkReady(path, runningVersion string) error {
	state, err := LoadState(path)
	if err != nil {
		return err
	}
	if state.Pending == nil {
		return nil
	}
	if state.Pending.Version != runningVersion {
		// Late notification from an old process: leave state unchanged.
		return nil
	}
	state.Pending = nil
	state.Attempts = 0
	state.RolledBack = false
	return SaveState(path, state)
}

// Block adds a failed artifact to the quarantine list; the same hash is no
// longer downloaded or activated automatically.
//
// The daemon and the root executor each keep a selector, but the artifact is
// shared, so failed hashes must be shared too; otherwise one side rolls back
// while the other activates the same bad artifact. The quarantine list is
// therefore stored in a separate shared file.
func Block(path, sha string) error {
	if sha == "" {
		return nil
	}
	if err := blockShared(path, sha); err != nil {
		return err
	}
	state, err := LoadState(path)
	if err != nil {
		return err
	}
	state.Blocked = appendUnique(state.Blocked, sha)
	return SaveState(path, state)
}

// IsBlocked reports whether the artifact is quarantined by this selector or the
// shared list in the same directory.
func IsBlocked(path, sha string) bool {
	if sha == "" {
		return false
	}
	if sharedBlocked(path, sha) {
		return true
	}
	state, err := LoadState(path)
	if err != nil {
		return false
	}
	for _, blocked := range state.Blocked {
		if blocked == sha {
			return true
		}
	}
	return false
}

// sharedBlockedPath is the quarantine list shared by the main unit and the
// privileged executor in the same bin directory.
func sharedBlockedPath(statePath string) string {
	return filepath.Join(filepath.Dir(statePath), "blocked.json")
}

type sharedBlockedFile struct {
	SHA256 []string `json:"sha256"`
}

func blockShared(statePath, sha string) error {
	path := sharedBlockedPath(statePath)
	var payload sharedBlockedFile
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &payload)
	}
	payload.SHA256 = appendUnique(payload.SHA256, sha)
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func sharedBlocked(statePath, sha string) bool {
	data, err := os.ReadFile(sharedBlockedPath(statePath))
	if err != nil {
		return false
	}
	var payload sharedBlockedFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return false
	}
	for _, blocked := range payload.SHA256 {
		if blocked == sha {
			return true
		}
	}
	return false
}

func appendUnique(items []string, item string) []string {
	if item == "" {
		return items
	}
	for _, existing := range items {
		if existing == item {
			return items
		}
	}
	return append(items, item)
}

func isExecutable(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// MarkStarted records that this version actually ran. It distinguishes two
// failure modes:
//   - no marker: binary missing, not executable, or crashing on start — the
//     artifact is bad, so quarantine its hash on rollback;
//   - marker present: it ran but registration failed or the platform was
//     unreachable — an environment issue, so roll back without quarantining.
//
// Without this distinction, one control-plane network blip would permanently
// quarantine a good artifact.
func MarkStarted(statePath, version string) error {
	if strings.TrimSpace(version) == "" {
		return nil
	}
	path := startedMarkerPath(statePath, version)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(version), 0o600)
}

func startedMarkerPath(statePath, version string) string {
	return filepath.Join(filepath.Dir(statePath), "started-"+NormalizeVersionName(version))
}

func startedMarker(statePath, version string) bool {
	if strings.TrimSpace(version) == "" {
		return false
	}
	_, err := os.Stat(startedMarkerPath(statePath, version))
	return err == nil
}

// ClearStartedMarker removes the marker after an activation is committed,
// keeping the directory from accumulating stale files.
func ClearStartedMarker(statePath, version string) {
	if strings.TrimSpace(version) == "" {
		return
	}
	_ = os.Remove(startedMarkerPath(statePath, version))
}
