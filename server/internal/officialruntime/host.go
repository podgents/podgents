// Package officialruntime runs the platform-provided execution host.
//
// The official runtime is a local Daemon process started by the control plane, using the Daemon
// binary shipped in the same image. It reuses the normal machine protocol end to end: one
// "official" machine row per workspace, the same heartbeat, claims, leases, log streams and
// session continuation.
package officialruntime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/sqlkit"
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
	// executor per registration, so total concurrency is capacity * workspaces using the runtime.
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

type officialMachineState struct {
	machineID    string
	revoked      bool
	activeHashes map[string]struct{}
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

// reconcile provisions every live workspace that uses the official runtime and drops
// registrations for workspaces that were deleted or no longer use it.
func (h *Host) reconcile(ctx context.Context) error {
	targetIDs, err := sqlkit.QueryScalars[string](ctx, h.pool, `
		SELECT DISTINCT a.workspace_id::text
		FROM agents a
		JOIN workspaces w ON w.id = a.workspace_id
		WHERE a.runtime_kind = 'official' AND a.deleted_at IS NULL AND w.deleted_at IS NULL`)
	if err != nil {
		return err
	}
	targets := make(map[string]struct{}, len(targetIDs))
	for _, id := range targetIDs {
		targets[id] = struct{}{}
	}
	preloaded, err := h.preloadOfficialMachines(ctx, targetIDs)
	if err != nil {
		return err
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	// Rewrite the file whenever disk contents diverge from our managed entries.
	if !h.registrationsMatchDisk() {
		h.dirty = true
	}
	for _, workspaceID := range targetIDs {
		if st, ok := preloaded[workspaceID]; ok && !st.revoked {
			if entry, exists := h.entries[workspaceID]; exists && entry.MachineID == st.machineID {
				if entry.ControlPlaneURL != h.opts.ControlPlaneURL {
					entry.ControlPlaneURL = h.opts.ControlPlaneURL
					h.entries[workspaceID] = entry
					h.dirty = true
				}
				if _, active := st.activeHashes[string(hashToken(entry.MachineToken))]; active {
					continue
				}
			}
		}
		if _, err := h.ensureLocked(ctx, workspaceID); err != nil {
			h.opts.Logger.Error("official_runtime_workspace_failed", "workspace_id", workspaceID, "error", err.Error())
		}
	}
	for workspaceID := range h.entries {
		if _, ok := targets[workspaceID]; !ok {
			delete(h.entries, workspaceID)
			h.dirty = true
		}
	}
	if h.dirty {
		return h.saveRegistrations()
	}
	return nil
}

// preloadOfficialMachines fetches official machine rows and active credential hashes in one query
// so steady-state reconciliation avoids per-workspace database lookups.
func (h *Host) preloadOfficialMachines(ctx context.Context, workspaceIDs []string) (map[string]*officialMachineState, error) {
	if len(workspaceIDs) == 0 {
		return nil, nil
	}
	rows, err := h.pool.Query(ctx, `
		SELECT m.workspace_id::text, m.id::text, m.revoked_at, coalesce(c.token_hash, ''::bytea)
		FROM machines m
		LEFT JOIN machine_credentials c
		  ON c.workspace_id = m.workspace_id AND c.machine_id = m.id AND c.revoked_at IS NULL
		WHERE m.workspace_id = ANY($1::uuid[]) AND m.kind = 'official'`, workspaceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]*officialMachineState, len(workspaceIDs))
	for rows.Next() {
		var wsID, machineID string
		var revokedAt *time.Time
		var tokenHash []byte
		if err := rows.Scan(&wsID, &machineID, &revokedAt, &tokenHash); err != nil {
			return nil, err
		}
		st := out[wsID]
		if st == nil {
			st = &officialMachineState{
				machineID:    machineID,
				revoked:      revokedAt != nil,
				activeHashes: make(map[string]struct{}, 1),
			}
			out[wsID] = st
		}
		if len(tokenHash) > 0 {
			st.activeHashes[string(tokenHash)] = struct{}{}
		}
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
	if sqlkit.IsNotFound(err) {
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
	return sqlkit.QueryScalar[string](ctx, h.pool, `
		INSERT INTO machines (workspace_id, name, hostname, os, arch, daemon_state, capacity, kind)
		VALUES ($1, 'official-runtime', 'official-runtime', $2, $3, 'unknown', $4, 'official')
		ON CONFLICT (workspace_id) WHERE kind = 'official' DO UPDATE SET capacity = EXCLUDED.capacity
		RETURNING id::text`, workspaceID, runtime.GOOS, runtime.GOARCH, h.opts.Capacity)
}

// ensureCredential activates the token hash for machineID, retiring any prior active credential
// and reviving an existing revoked hash row if present.
func (h *Host) ensureCredential(ctx context.Context, workspaceID, machineID, token string) error {
	hashed := hashToken(token)
	active, err := sqlkit.QueryScalar[bool](ctx, h.pool, `
		SELECT EXISTS (
			SELECT 1 FROM machine_credentials
			WHERE workspace_id = $1 AND machine_id = $2 AND token_hash = $3 AND revoked_at IS NULL)`,
		workspaceID, machineID, hashed)
	if err != nil || active {
		return err
	}
	return sqlkit.WithTx(ctx, h.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE machine_credentials SET revoked_at = now()
			WHERE workspace_id = $1 AND machine_id = $2 AND revoked_at IS NULL AND token_hash <> $3`,
			workspaceID, machineID, hashed); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE machine_credentials SET revoked_at = NULL, expires_at = NULL
			WHERE workspace_id = $1 AND machine_id = $2 AND token_hash = $3`, workspaceID, machineID, hashed)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			_, err = tx.Exec(ctx, `
				INSERT INTO machine_credentials (workspace_id, machine_id, token_hash)
				VALUES ($1, $2, $3)`, workspaceID, machineID, hashed)
			return err
		}
		return nil
	})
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
