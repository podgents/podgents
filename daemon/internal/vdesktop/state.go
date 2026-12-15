package vdesktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// State captures local runtime metadata persisted to <dataDir>/vdesktop/state.json (mode 0600).
// StreamToken and host paths must never be forwarded to the control plane or written to logs.
type State struct {
	Enabled           bool       `json:"enabled"`
	State             string     `json:"state"`
	Backend           string     `json:"backend,omitempty"`
	PreferredBackend  string     `json:"preferred_backend,omitempty"`
	SupportedBackends []string   `json:"supported_backends,omitempty"`
	Resolution        string     `json:"resolution,omitempty"`
	Profile           string     `json:"profile,omitempty"`
	CPUs              int        `json:"cpus,omitempty"`
	MemoryMiB         int        `json:"memory_mib,omitempty"`
	ShmSizeMiB        int        `json:"shm_size_mib,omitempty"`
	PidsLimit         int        `json:"pids_limit,omitempty"`
	IdleSleepMinutes  int        `json:"idle_sleep_minutes"`
	MountWorkspace    bool       `json:"mount_workspace"`
	Image             string     `json:"image,omitempty"`
	RunningImage      string     `json:"running_image,omitempty"`
	ImageDigest       string     `json:"image_digest,omitempty"`
	Progress          int        `json:"progress,omitempty"`
	ProgressPhase     string     `json:"progress_phase,omitempty"`
	CanSetup          bool       `json:"can_setup,omitempty"`
	ErrorReason       string     `json:"error_reason,omitempty"`
	ErrorDetail       string     `json:"error_detail,omitempty"`
	StreamPort        int        `json:"stream_port,omitempty"`
	StreamToken       string     `json:"stream_token,omitempty"`
	Display           string     `json:"display,omitempty"`
	PID               int        `json:"pid,omitempty"`
	PreparingPID      int        `json:"preparing_pid,omitempty"`
	AuxPIDs           []int      `json:"aux_pids,omitempty"`
	DBusAddress       string     `json:"dbus_address,omitempty"`
	ATSPIAddress      string     `json:"atspi_address,omitempty"`
	HomeDir           string     `json:"home_dir,omitempty"`
	RuntimeDir        string     `json:"runtime_dir,omitempty"`
	InstanceID        string     `json:"instance_id,omitempty"`
	WorkspaceMount    string     `json:"workspace_mount,omitempty"`
	StartedAt         *time.Time `json:"started_at,omitempty"`
	LastActivityAt    *time.Time `json:"last_activity_at,omitempty"`
	LastTopicID       string     `json:"last_topic_id,omitempty"`
	LastTopicTitle    string     `json:"last_topic_title,omitempty"`
	LastAgentID       string     `json:"last_agent_id,omitempty"`
	LastAgentName     string     `json:"last_agent_name,omitempty"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// PublicStatus returns a redacted control-plane snapshot without tokens or host paths.
func (s State) PublicStatus() v1.VirtualDesktopStatus {
	progress := s.Progress
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	var supported []string
	if len(s.SupportedBackends) > 0 {
		supported = append([]string(nil), s.SupportedBackends...)
	}
	return v1.VirtualDesktopStatus{
		Enabled:           s.Enabled,
		State:             s.State,
		Backend:           s.Backend,
		PreferredBackend:  s.PreferredBackend,
		SupportedBackends: supported,
		Resolution:        s.Resolution,
		Profile:           s.Profile,
		IdleSleepMinutes:  s.IdleSleepMinutes,
		MountWorkspace:    s.MountWorkspace,
		Image:             s.Image,
		RunningImage:      s.RunningImage,
		ImageDigest:       s.ImageDigest,
		Progress:          progress,
		ProgressPhase:     s.ProgressPhase,
		CanSetup:          s.CanSetup,
		ErrorReason:       s.ErrorReason,
	}
}

// RootDir returns the daemon's virtual desktop state directory (<dataDir>/vdesktop).
func RootDir(dataDir string) string {
	return filepath.Join(strings.TrimSpace(dataDir), "vdesktop")
}

// StatePath returns the absolute path to state.json under dataDir.
func StatePath(dataDir string) string {
	return filepath.Join(RootDir(dataDir), "state.json")
}

// PoolRootDir returns the root directory holding multi-instance pool state (<dataDir>/vdesktop/pool).
func PoolRootDir(dataDir string) string {
	return filepath.Join(RootDir(dataDir), "pool")
}

// IsSafePoolID verifies an identifier contains only ASCII alphanumerics and hyphens without traversal.
func IsSafePoolID(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// PoolWorkspaceDir returns the workspace-scoped pool directory.
func PoolWorkspaceDir(dataDir, workspaceID string) (string, error) {
	if strings.TrimSpace(dataDir) == "" || !IsSafePoolID(workspaceID) {
		return "", fmt.Errorf("invalid pool workspace id %q", workspaceID)
	}
	return filepath.Join(PoolRootDir(dataDir), strings.TrimSpace(workspaceID)), nil
}

// PoolInstanceDir returns the isolated state directory for one pooled virtual desktop instance.
func PoolInstanceDir(dataDir, workspaceID, desktopID string) (string, error) {
	wsDir, err := PoolWorkspaceDir(dataDir, workspaceID)
	if err != nil {
		return "", err
	}
	if !IsSafePoolID(desktopID) {
		return "", fmt.Errorf("invalid pool desktop id %q", desktopID)
	}
	return filepath.Join(wsDir, strings.TrimSpace(desktopID)), nil
}

// PoolStatePath returns the state.json path for one pooled virtual desktop instance.
func PoolStatePath(dataDir, workspaceID, desktopID string) (string, error) {
	dir, err := PoolInstanceDir(dataDir, workspaceID, desktopID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "state.json"), nil
}

// FindPoolInstanceByCompactID locates a workspace's pooled virtual desktop matching a hyphen-stripped ID.
func FindPoolInstanceByCompactID(dataDir, workspaceID, compactID string) (string, State, bool) {
	wsDir, err := PoolWorkspaceDir(dataDir, workspaceID)
	if err != nil {
		return "", State{}, false
	}
	want := strings.ToLower(strings.TrimSpace(compactID))
	if want == "" {
		return "", State{}, false
	}
	entries, err := os.ReadDir(wsDir)
	if err != nil {
		return "", State{}, false
	}
	for _, entry := range entries {
		if !entry.IsDir() || !IsSafePoolID(entry.Name()) {
			continue
		}
		got := strings.ReplaceAll(strings.ToLower(entry.Name()), "-", "")
		if len(got) > 48 {
			got = got[:48]
		}
		if got != want {
			continue
		}
		st, ok := ReadStateFile(filepath.Join(wsDir, entry.Name(), "state.json"))
		if !ok {
			return "", State{}, false
		}
		return entry.Name(), st, true
	}
	return "", State{}, false
}

// ReadState reads the persisted local state file, returning false when absent or unreadable.
func ReadState(dataDir string) (State, bool) {
	if strings.TrimSpace(dataDir) == "" {
		return State{}, false
	}
	return ReadStateFile(StatePath(dataDir))
}

// ReadStateFile reads a persisted state JSON file at target, returning false when absent or unreadable.
func ReadStateFile(target string) (State, bool) {
	if strings.TrimSpace(target) == "" {
		return State{}, false
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return State{}, false
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, false
	}
	return st, true
}

// WriteState persists state atomically with 0600 permissions inside a 0700 directory.
func WriteState(dataDir string, st State) error {
	return WriteStateFile(StatePath(dataDir), st)
}

// WriteStateFile atomically persists state JSON with 0600 permissions inside a 0700 parent directory.
func WriteStateFile(target string, st State) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create vdesktop dir: %w", err)
	}
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now().UTC()
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, "state.*.tmp")
	if err != nil {
		return fmt.Errorf("create vdesktop state temp: %w", err)
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write vdesktop state temp: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close vdesktop state temp: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return fmt.Errorf("activate vdesktop state: %w", err)
	}
	cleanup = false
	return nil
}

// GenerateStreamToken creates a 256-bit cryptographically random bearer token.
func GenerateStreamToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate stream token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// StreamHealth describes the loopback x11stage /health response.
type StreamHealth struct {
	OK      bool `json:"ok"`
	Viewers int  `json:"viewers"`
}

// ProbeStreamHealth checks whether the loopback x11stage HTTP server responds.
func ProbeStreamHealth(ctx context.Context, port int) (StreamHealth, bool) {
	if port <= 0 || port > 65535 {
		return StreamHealth{}, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/health", port), nil)
	if err != nil {
		return StreamHealth{}, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return StreamHealth{}, false
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return StreamHealth{}, false
	}
	var out StreamHealth
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || !out.OK {
		return StreamHealth{}, false
	}
	return out, true
}
