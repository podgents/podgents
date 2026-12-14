// Package registration manages this host's Daemon workspace enrollment credentials and last known state.
//
// Rules:
//   - Each workspace has its own enrollment; credentials live only in a local 0600 file, so unbinding one workspace leaves the others untouched.
//   - Tokens never appear in logs, status output, or error messages; the CLI reports only token_configured.
//   - Writes use a temporary file plus rename so an interrupted process cannot leave half-written JSON.
package registration

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
)

// Registration is the local enrollment for one workspace.
type Registration struct {
	WorkspaceID              string     `json:"workspace_id"`
	MachineID                string     `json:"machine_id"`
	ControlPlaneURL          string     `json:"control_plane_url"`
	MachineToken             string     `json:"machine_token"`
	EnrolledAt               time.Time  `json:"enrolled_at"`
	HeartbeatIntervalSeconds int        `json:"heartbeat_interval_seconds,omitempty"`
	LastHeartbeatAt          *time.Time `json:"last_heartbeat_at,omitempty"`
	LastError                string     `json:"last_error,omitempty"`
	// State is the locally observed state: active, unreachable, or revoked.
	State string `json:"state,omitempty"`
}

// Fingerprint identifies the client binding, excluding mutable heartbeat state.
func (r Registration) Fingerprint() [32]byte {
	return sha256.Sum256([]byte(r.MachineID + "\x00" + r.ControlPlaneURL + "\x00" + r.MachineToken))
}

// Public returns a summary safe to print, without the token.
func (r Registration) Public() map[string]any {
	result := map[string]any{
		"workspace_id":       r.WorkspaceID,
		"machine_id":         r.MachineID,
		"control_plane_url":  r.ControlPlaneURL,
		"enrolled_at":        r.EnrolledAt.UTC(),
		"token_configured":   r.MachineToken != "",
		"heartbeat_interval": r.HeartbeatIntervalSeconds,
		"state":              r.State,
		"last_error":         r.LastError,
	}
	if r.LastHeartbeatAt != nil {
		result["last_heartbeat_at"] = r.LastHeartbeatAt.UTC()
	}
	return result
}

type fileFormat struct {
	Version       int            `json:"version"`
	Registrations []Registration `json:"registrations"`
}

// Store is the registration file.
type Store struct {
	path string
	mu   sync.Mutex
}

// New creates a registration store backed by data_dir/registrations.json.
func New(dataDir string) *Store {
	return &Store{path: filepath.Join(dataDir, "registrations.json")}
}

// Path returns the registration file path for diagnostics; contents are not read.
func (s *Store) Path() string { return s.path }

// Load reads all registrations; a missing file yields an empty list.
func (s *Store) Load() ([]Registration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() ([]Registration, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Registration{}, nil
		}
		return nil, fmt.Errorf("read registrations: %w", err)
	}
	var payload fileFormat
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("parse registrations: %w", err)
	}
	items := payload.Registrations
	if items == nil {
		items = []Registration{}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].WorkspaceID < items[j].WorkspaceID })
	return items, nil
}

// change serializes the entire read-modify-rename across daemon and CLI processes.
// The sidecar stays in place when the JSON file is atomically replaced.
func (s *Store) change(apply func([]Registration) ([]Registration, bool)) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, fmt.Errorf("create registration dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return false, fmt.Errorf("chmod registration dir: %w", err)
	}
	lock := flock.New(s.path + ".lock")
	if err := lock.Lock(); err != nil {
		return false, fmt.Errorf("lock registrations: %w", err)
	}
	defer func() { _ = lock.Unlock() }()
	items, err := s.load()
	if err != nil {
		return false, err
	}
	items, changed := apply(items)
	if !changed {
		return false, nil
	}
	err = s.save(items)
	return err == nil, err
}

// Upsert adds or replaces one workspace registration.
func (s *Store) Upsert(registration Registration) error {
	_, err := s.change(func(items []Registration) ([]Registration, bool) {
		for i := range items {
			if items[i].WorkspaceID == registration.WorkspaceID {
				items[i] = registration
				return items, true
			}
		}
		return append(items, registration), true
	})
	return err
}

// Remove deletes one workspace registration; a missing entry counts as success.
func (s *Store) Remove(workspaceID string) error {
	_, err := s.remove(workspaceID, nil)
	return err
}

// RemoveIfCurrent ignores a late revocation response for an older registration.
func (s *Store) RemoveIfCurrent(expected Registration) (bool, error) {
	return s.remove(expected.WorkspaceID, &expected)
}

func (s *Store) remove(workspaceID string, expected *Registration) (bool, error) {
	return s.change(func(items []Registration) ([]Registration, bool) {
		for i, item := range items {
			if item.WorkspaceID == workspaceID && (expected == nil || item.Fingerprint() == expected.Fingerprint()) {
				return append(items[:i], items[i+1:]...), true
			}
		}
		return items, false
	})
}

// Update mutates the state fields of a single registration.
func (s *Store) Update(workspaceID string, mutate func(*Registration)) error {
	return s.update(workspaceID, nil, mutate)
}

// UpdateIfCurrent discards heartbeat state from a superseded client.
func (s *Store) UpdateIfCurrent(expected Registration, mutate func(*Registration)) error {
	return s.update(expected.WorkspaceID, &expected, mutate)
}

func (s *Store) update(workspaceID string, expected *Registration, mutate func(*Registration)) error {
	_, err := s.change(func(items []Registration) ([]Registration, bool) {
		for i, item := range items {
			if item.WorkspaceID == workspaceID && mutate != nil && (expected == nil || item.Fingerprint() == expected.Fingerprint()) {
				mutate(&items[i])
				return items, true
			}
		}
		return items, false
	})
	return err
}

func (s *Store) save(items []Registration) error {
	payload := fileFormat{Version: 1, Registrations: items}
	if payload.Registrations == nil {
		payload.Registrations = []Registration{}
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary := s.path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return fmt.Errorf("write registrations: %w", err)
	}
	if err := os.Rename(temporary, s.path); err != nil {
		return fmt.Errorf("replace registrations: %w", err)
	}
	return os.Chmod(s.path, 0o600)
}

// Redacted returns token-free registration summaries for status output.
func Redacted(items []Registration) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, item.Public())
	}
	return out
}

// SanitizeError strips any token fragment that may appear in an error message.
func SanitizeError(message string, token string) string {
	trimmed := strings.TrimSpace(message)
	if token != "" && trimmed != "" {
		trimmed = strings.ReplaceAll(trimmed, token, "[redacted]")
	}
	return trimmed
}
