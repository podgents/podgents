// Package ledger is the Daemon's local run ledger.
//
// It records registration changes, heartbeat failures, and tool run summaries for
// reconnect reconciliation and local diagnostics. Only structured summaries and
// usage are stored, never full tool output; raw output lives in 0600 log files.
// Entries are appended as JSONL, so a crash loses at most the last line and never
// corrupts existing records.
package ledger

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/logrotate"
	"github.com/podgents/podgents/daemon/internal/toolchain"
)

// Ledger entry kinds.
const (
	KindRegistrationEnrolled   = "registration.enrolled"
	KindRegistrationRevoked    = "registration.revoked"
	KindRegistrationUnenrolled = "registration.unenrolled"
	KindHeartbeatFailed        = "registration.heartbeat_failed"
	KindRunStarted             = "tool.run.started"
	KindRunFinished            = "tool.run.finished"
	KindRunFailed              = "tool.run.failed"
)

// Entry is one run ledger record.
type Entry struct {
	ID          string           `json:"id"`
	At          time.Time        `json:"at"`
	Kind        string           `json:"kind"`
	WorkspaceID string           `json:"workspace_id,omitempty"`
	MachineID   string           `json:"machine_id,omitempty"`
	RunID       string           `json:"run_id,omitempty"`
	SessionID   string           `json:"session_id,omitempty"`
	Tool        string           `json:"tool,omitempty"`
	Dir         string           `json:"dir,omitempty"`
	LogPath     string           `json:"log_path,omitempty"`
	State       string           `json:"state,omitempty"`
	Error       string           `json:"error,omitempty"`
	Usage       *toolchain.Usage `json:"usage,omitempty"`
	Detail      map[string]any   `json:"detail,omitempty"`
}

// Ledger is a JSONL ledger.
//
// The ledger rotates by size (64 MiB per file, 3 backups kept): it is diagnostic
// material, not an unbounded audit log, so a long offline retry should not fill
// the disk.
type Ledger struct {
	path string
	mu   sync.Mutex
	// writer is initialized lazily on first Append. If opening or writing fails,
	// Append returns the error so the caller can log and retry instead of
	// silently dropping records.
	writer *logrotate.Writer
}

// Ledger rotation policy.
const (
	ledgerMaxSize    int64 = 64 << 20
	ledgerMaxBackups       = 3
)

// New creates a ledger stored at data_dir/runs.jsonl.
func New(dataDir string) *Ledger {
	return &Ledger{path: filepath.Join(dataDir, "runs.jsonl")}
}

// Path returns the ledger path.
func (l *Ledger) Path() string { return l.path }

// Append appends a record and fsyncs it so process exit does not lose entries.
func (l *Ledger) Append(entry Entry) error {
	if entry.At.IsZero() {
		entry.At = time.Now().UTC()
	}
	if entry.ID == "" {
		buffer := make([]byte, 12)
		if _, err := rand.Read(buffer); err == nil {
			entry.ID = hex.EncodeToString(buffer)
		}
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.writer == nil {
		writer, err := logrotate.New(l.path, ledgerMaxSize, ledgerMaxBackups)
		if err != nil {
			return fmt.Errorf("open ledger: %w", err)
		}
		l.writer = writer
	}
	if _, err := l.writer.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write ledger: %w", err)
	}
	if err := l.writer.Sync(); err != nil {
		return fmt.Errorf("sync ledger: %w", err)
	}
	return nil
}

// Read returns entries in write order; limit<=0 means all. Corrupt lines are skipped.
func (l *Ledger) Read(limit int) ([]Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	file, err := os.Open(l.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Entry{}, nil
		}
		return nil, err
	}
	defer func() { _ = file.Close() }()

	entries := make([]Entry, 0)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var entry Entry
		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if limit > 0 && len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	return entries, nil
}
