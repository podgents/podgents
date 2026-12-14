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

// Upsert adds or replaces one workspace registration. Re-enrolling the same workspace replaces it without touching other workspaces.
func (s *Store) Upsert(registration Registration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.load()
	if err != nil {
		return err
	}
	replaced := false
	for index := range items {
		if items[index].WorkspaceID == registration.WorkspaceID {
			items[index] = registration
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, registration)
	}
	return s.save(items)
}

// Remove deletes one workspace registration; other registrations are unchanged. A missing entry counts as success.
func (s *Store) Remove(workspaceID string) error {
	_, err := s.remove(workspaceID, nil)
	return err
}

// RemoveIfCurrent ignores a late revocation response for an older registration.
func (s *Store) RemoveIfCurrent(expected Registration) (bool, error) {
	return s.remove(expected.WorkspaceID, &expected)
}

func (s *Store) remove(workspaceID string, expected *Registration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.load()
	if err != nil {
		return false, err
	}
	for i, item := range items {
		if item.WorkspaceID == workspaceID && (expected == nil || item.Fingerprint() == expected.Fingerprint()) {
			err := s.save(append(items[:i], items[i+1:]...))
			return err == nil, err
		}
	}
	return false, nil
}

// Update mutates the state fields of a single registration; credential fields are left unchanged.
func (s *Store) Update(workspaceID string, mutate func(*Registration)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.load()
	if err != nil {
		return err
	}
	for index := range items {
		if items[index].WorkspaceID == workspaceID && mutate != nil {
			mutate(&items[index])
			return s.save(items)
		}
	}
	return nil
}

func (s *Store) save(items []Registration) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create registration dir: %w", err)
	}
	if err := os.Chmod(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("chmod registration dir: %w", err)
	}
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
