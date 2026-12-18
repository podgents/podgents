package officialruntime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gofrs/flock"
)

// registration mirrors the Daemon's own registration file entry.
type registration struct {
	WorkspaceID              string     `json:"workspace_id"`
	MachineID                string     `json:"machine_id"`
	ControlPlaneURL          string     `json:"control_plane_url"`
	MachineToken             string     `json:"machine_token"`
	EnrolledAt               time.Time  `json:"enrolled_at"`
	HeartbeatIntervalSeconds int        `json:"heartbeat_interval_seconds,omitempty"`
	LastHeartbeatAt          *time.Time `json:"last_heartbeat_at,omitempty"`
	LastError                string     `json:"last_error,omitempty"`
	State                    string     `json:"state,omitempty"`
}

type registrationFile struct {
	Version       int            `json:"version"`
	Registrations []registration `json:"registrations"`
}

// loadRegistrations reads the existing file so tokens survive a control-plane restart.
func (h *Host) loadRegistrations() {
	h.mu.Lock()
	defer h.mu.Unlock()
	data, err := os.ReadFile(h.registrationPath())
	if err != nil {
		return
	}
	var payload registrationFile
	if err := json.Unmarshal(data, &payload); err != nil {
		h.opts.Logger.Warn("official_runtime_registrations_unreadable", "error", err.Error())
		return
	}
	for _, item := range payload.Registrations {
		if item.WorkspaceID == "" || item.MachineToken == "" {
			continue
		}
		h.entries[item.WorkspaceID] = item
	}
}

// registrationsMatchDisk reports whether every registration this host owns is still present on
// disk with the same machine, token, and callback URL, ignoring Daemon-owned heartbeat fields.
func (h *Host) registrationsMatchDisk() bool {
	data, err := os.ReadFile(h.registrationPath())
	if err != nil {
		return false
	}
	var payload registrationFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return false
	}
	onDisk := make(map[string]registration, len(payload.Registrations))
	for _, item := range payload.Registrations {
		onDisk[item.WorkspaceID] = item
	}
	if len(onDisk) != len(h.entries) {
		return false
	}
	for workspaceID, entry := range h.entries {
		other, ok := onDisk[workspaceID]
		if !ok || other.MachineID != entry.MachineID || other.MachineToken != entry.MachineToken ||
			other.ControlPlaneURL != entry.ControlPlaneURL {
			return false
		}
	}
	return true
}

func (h *Host) registrationPath() string {
	return filepath.Join(h.opts.DataDir, "registrations.json")
}

// saveRegistrations writes the file atomically with 0600 permissions under a file lock.
func (h *Host) saveRegistrations() error {
	lock := flock.New(h.registrationPath() + ".lock")
	if err := lock.Lock(); err != nil {
		return fmt.Errorf("lock registrations: %w", err)
	}
	defer func() { _ = lock.Unlock() }()

	items := make([]registration, 0, len(h.entries))
	for _, item := range h.entries {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].WorkspaceID < items[j].WorkspaceID })
	data, err := json.MarshalIndent(registrationFile{Version: 1, Registrations: items}, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(h.opts.DataDir, "registrations-*.json")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, h.registrationPath()); err != nil {
		return err
	}
	h.dirty = false
	return nil
}
