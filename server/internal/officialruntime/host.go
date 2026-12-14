// Package officialruntime runs the platform-provided execution host.
//
// The official runtime is a local Daemon process started by the control plane, using the Daemon
// binary shipped in the same image. It reuses the normal machine protocol end to end: one
// "official" machine row per workspace, the same heartbeat, claims, leases, log streams and
// session continuation. Nothing about scheduling is duplicated here.
//
// Rules:
//   - The registration file is the only place a machine token exists on disk (0600); the database
//     keeps only its hash, exactly like a machine enrolled by a user.
//   - The child process gets a minimal environment: the control-plane secrets (database URL,
//     encryption key, platform tokens) are never inherited by the agent tool processes.
//   - The runtime is restarted with backoff when it exits; the control plane keeps serving and
//     agents report an explicit blocker instead of silently running elsewhere.
package officialruntime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options configures the official runtime host.
type Options struct {
	Enabled bool
	// Binary is the Daemon executable. The unified `podgents` entry point and the standalone
	// `podgents-daemon` wrapper are both accepted.
	Binary string
	// DataDir holds the registration file, sessions, ledgers and work directories.
	DataDir string
	// ControlPlaneURL is the address the child Daemon calls back on.
	ControlPlaneURL string
	// Capacity is the number of concurrent runs per workspace: the child Daemon runs one
	// executor per registration, so total concurrency is capacity × workspaces using the runtime.
	Capacity int
	Logger   *slog.Logger
	// SyncInterval is how often workspaces are reconciled with registrations.
	SyncInterval time.Duration
	// RestartDelay is the backoff floor after the child process exits.
	RestartDelay time.Duration
}

// Host owns the official Daemon process and its registrations.
type Host struct {
	pool *pgxpool.Pool
	opts Options

	mu      sync.Mutex
	entries map[string]registration
	dirty   bool
	running bool
	lastErr string
	binPath string
}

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

// New builds the host. It performs no I/O until Run or Ensure is called.
func New(pool *pgxpool.Pool, opts Options) *Host {
	if opts.SyncInterval <= 0 {
		opts.SyncInterval = 20 * time.Second
	}
	if opts.RestartDelay <= 0 {
		opts.RestartDelay = 5 * time.Second
	}
	if opts.Capacity <= 0 {
		opts.Capacity = 1
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Host{pool: pool, opts: opts, entries: map[string]registration{}}
}

// Enabled reports whether the platform should offer the official runtime.
func (h *Host) Enabled() bool { return h != nil && h.opts.Enabled }

// Run reconciles registrations and supervises the child Daemon until ctx is cancelled.
func (h *Host) Run(ctx context.Context) error {
	if !h.Enabled() {
		return nil
	}
	if err := os.MkdirAll(h.opts.DataDir, 0o700); err != nil {
		return fmt.Errorf("official runtime data dir: %w", err)
	}
	h.loadRegistrations()
	go h.supervise(ctx)
	ticker := time.NewTicker(h.opts.SyncInterval)
	defer ticker.Stop()
	for {
		if err := h.reconcile(ctx); err != nil {
			h.opts.Logger.Error("official_runtime_sync_failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Ensure makes sure a workspace has an official machine and a live registration, and returns the
// machine id Agents on the official runtime bind to.
func (h *Host) Ensure(ctx context.Context, workspaceID string) (string, error) {
	if !h.Enabled() {
		return "", errors.New("official runtime is disabled")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, err := h.ensureLocked(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	if err := h.saveRegistrations(); err != nil {
		return "", err
	}
	return entry.MachineID, nil
}

// reconcile provisions every workspace that uses the official runtime and drops registrations for
// workspaces that no longer exist or no longer use it.
func (h *Host) reconcile(ctx context.Context) error {
	rows, err := h.pool.Query(ctx, `
		SELECT DISTINCT workspace_id::text FROM agents
		WHERE runtime_kind = 'official' AND deleted_at IS NULL`)
	if err != nil {
		return err
	}
	targets := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		targets[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// A workspace that was deleted or whose only official Agent is gone must not keep a live
	// registration: the child Daemon would keep claiming under a binding nobody can use.
	deleted, err := h.deletedWorkspaces(ctx, targets)
	if err != nil {
		return err
	}
	for id := range deleted {
		delete(targets, id)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	// The Daemon also writes this file (heartbeat state, removal after an unauthorized response).
	// Rewrite it whenever our entries no longer match, so a concurrent write cannot strand the
	// host with a token that no longer exists on disk.
	if !h.registrationsMatchDisk() {
		h.dirty = true
	}
	for workspaceID := range targets {
		if _, err := h.ensureLocked(ctx, workspaceID); err != nil {
			h.opts.Logger.Error("official_runtime_workspace_failed", "workspace_id", workspaceID, "error", err.Error())
			continue
		}
	}
	for workspaceID := range h.entries {
		if !targets[workspaceID] {
			delete(h.entries, workspaceID)
			h.dirty = true
		}
	}
	if h.dirty {
		return h.saveRegistrations()
	}
	return nil
}

func (h *Host) deletedWorkspaces(ctx context.Context, ids map[string]bool) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	rows, err := h.pool.Query(ctx, `
		SELECT id::text FROM workspaces WHERE deleted_at IS NOT NULL AND id = ANY($1::uuid[])`, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ensureLocked returns the registration for a workspace, creating the machine row and credential
// when missing. Callers must hold h.mu.
func (h *Host) ensureLocked(ctx context.Context, workspaceID string) (registration, error) {
	var machineID string
	var revokedAt *time.Time
	err := h.pool.QueryRow(ctx, `
		SELECT id::text, revoked_at FROM machines
		WHERE workspace_id = $1 AND kind = 'official'`, workspaceID).Scan(&machineID, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		machineID, err = h.createMachine(ctx, workspaceID)
		if err != nil {
			return registration{}, err
		}
	} else if err != nil {
		return registration{}, err
	} else if revokedAt != nil {
		return registration{}, errors.New("official machine is revoked")
	}

	entry, ok := h.entries[workspaceID]
	if !ok || entry.MachineID != machineID {
		token, err := randomToken()
		if err != nil {
			return registration{}, err
		}
		entry = registration{
			WorkspaceID: workspaceID, MachineID: machineID,
			ControlPlaneURL: h.opts.ControlPlaneURL,
			MachineToken:    token,
			EnrolledAt:      time.Now().UTC(),
		}
		h.dirty = true
	}
	if entry.ControlPlaneURL != h.opts.ControlPlaneURL {
		entry.ControlPlaneURL = h.opts.ControlPlaneURL
		h.dirty = true
	}
	if err := h.ensureCredential(ctx, workspaceID, machineID, entry.MachineToken); err != nil {
		return registration{}, err
	}
	h.entries[workspaceID] = entry
	return entry, nil
}

func (h *Host) createMachine(ctx context.Context, workspaceID string) (string, error) {
	var machineID string
	err := h.pool.QueryRow(ctx, `
		INSERT INTO machines (workspace_id, name, hostname, os, arch, daemon_state, capacity, kind)
		VALUES ($1, 'official-runtime', 'official-runtime', $2, $3, 'unknown', $4, 'official')
		ON CONFLICT (workspace_id) WHERE kind = 'official' DO UPDATE SET capacity = EXCLUDED.capacity
		RETURNING id::text`, workspaceID, runtime.GOOS, runtime.GOARCH, h.opts.Capacity).Scan(&machineID)
	if err != nil {
		return "", err
	}
	return machineID, nil
}

// ensureCredential makes the token on disk usable again after a database restore or a lost
// registration file.
//
// A machine may hold only one active credential, so the previous one is revoked in the same
// transaction before the new one is inserted; replacing it in place is what lets the host recover
// instead of failing every heartbeat forever.
func (h *Host) ensureCredential(ctx context.Context, workspaceID, machineID, token string) error {
	hashed := hashToken(token)
	var active bool
	if err := h.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM machine_credentials
			WHERE workspace_id = $1 AND machine_id = $2 AND token_hash = $3 AND revoked_at IS NULL)`,
		workspaceID, machineID, hashed).Scan(&active); err != nil {
		return err
	}
	if active {
		return nil
	}
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One active credential per machine: retire the others before this token becomes active.
	if _, err := tx.Exec(ctx, `
		UPDATE machine_credentials SET revoked_at = now()
		WHERE workspace_id = $1 AND machine_id = $2 AND revoked_at IS NULL AND token_hash <> $3`,
		workspaceID, machineID, hashed); err != nil {
		return err
	}
	// The hash is unique across all rows, so a restored token may already exist as a revoked
	// record: revive that row instead of inserting a duplicate.
	tag, err := tx.Exec(ctx, `
		UPDATE machine_credentials SET revoked_at = NULL, expires_at = NULL
		WHERE workspace_id = $1 AND machine_id = $2 AND token_hash = $3`, workspaceID, machineID, hashed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO machine_credentials (workspace_id, machine_id, token_hash)
			VALUES ($1, $2, $3)`, workspaceID, machineID, hashed); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// loadRegistrations reads the existing file so tokens survive a control-plane restart: the
// database keeps only hashes and cannot reproduce them.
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
// disk with the same machine, token and callback URL. Heartbeat fields written by the Daemon are
// ignored: they are not ours to manage and must not cause a rewrite every cycle.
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

// saveRegistrations writes the file atomically with 0600 so the Daemon never reads a partial file.
func (h *Host) saveRegistrations() error {
	// Serialize with the child daemon's heartbeat and revocation writes.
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
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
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

// supervise starts the child Daemon and restarts it with backoff after an exit.
func (h *Host) supervise(ctx context.Context) {
	backoff := h.opts.RestartDelay
	for {
		if ctx.Err() != nil {
			return
		}
		startedAt, err := h.runProcess(ctx)
		if ctx.Err() != nil {
			return
		}
		h.setRunning(false)
		if err != nil {
			h.setError(err.Error())
			h.opts.Logger.Error("official_runtime_exited", "error", err.Error())
		} else {
			h.setError("official runtime exited")
			h.opts.Logger.Warn("official_runtime_exited_cleanly")
		}
		// A process that stayed up for a while is treated as healthy and restarts immediately.
		if time.Since(startedAt) > 2*time.Minute {
			backoff = h.opts.RestartDelay
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
}

func (h *Host) runProcess(ctx context.Context) (time.Time, error) {
	binary, args, err := h.command()
	if err != nil {
		return time.Time{}, err
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = h.opts.DataDir
	cmd.Env = h.childEnv()
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return time.Time{}, fmt.Errorf("start %s: %w", binary, err)
	}
	startedAt := time.Now()
	h.setRunning(true)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		return startedAt, nil
	case err := <-done:
		if err != nil {
			return startedAt, err
		}
		return startedAt, nil
	}
}

// command resolves the Daemon executable and its arguments.
func (h *Host) command() (string, []string, error) {
	binary := strings.TrimSpace(h.opts.Binary)
	if binary == "" {
		binary = h.resolveBinary()
	}
	if binary == "" {
		return "", nil, errors.New("daemon binary not found")
	}
	args := []string{"daemon", "run", "--data-dir", h.opts.DataDir}
	if strings.Contains(filepath.Base(binary), "daemon") {
		// The standalone wrapper already is the Daemon entry point.
		args = []string{"run", "--data-dir", h.opts.DataDir}
	}
	return binary, args, nil
}

// resolveBinary looks for the Daemon next to the running control plane, matching how the image is
// laid out, and falls back to the unified CLI on PATH.
func (h *Host) resolveBinary() string {
	if h.binPath != "" {
		return h.binPath
	}
	candidates := []string{"podgents-daemon", "podgents"}
	dirs := []string{}
	if self, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(self))
	}
	for _, dir := range dirs {
		for _, name := range candidates {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				h.binPath = path
				return path
			}
		}
	}
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			h.binPath = path
			return path
		}
	}
	return ""
}

// childEnv builds a whitelist environment. Control-plane secrets must not reach agent tools, so
// nothing is inherited except the values the Daemon itself needs to run.
func (h *Host) childEnv() []string {
	env := []string{
		"HOME=" + h.opts.DataDir,
		"TMPDIR=" + filepath.Join(h.opts.DataDir, "tmp"),
		"PODGENTS_DAEMON_DATA_DIR=" + h.opts.DataDir,
		"PODGENTS_DAEMON_CAPACITY=" + strconv.Itoa(h.opts.Capacity),
		"PODGENTS_DAEMON_OFFICIAL=1",
	}
	if path := os.Getenv("PATH"); path != "" {
		env = append(env, "PATH="+path)
	}
	for _, name := range []string{"LANG", "LC_ALL", "TZ", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	_ = os.MkdirAll(filepath.Join(h.opts.DataDir, "tmp"), 0o700)
	return env
}

func (h *Host) setRunning(running bool) {
	h.mu.Lock()
	h.running = running
	h.mu.Unlock()
}

func (h *Host) setError(message string) {
	h.mu.Lock()
	h.lastErr = message
	h.mu.Unlock()
}

// Status reports the host's observed state for diagnostics.
func (h *Host) Status() (running bool, lastError string) {
	if h == nil {
		return false, "official runtime is disabled"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running, h.lastErr
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func randomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
