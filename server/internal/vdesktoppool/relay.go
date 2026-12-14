// Package vdesktoppool implements dynamic multi-instance Docker virtual desktop scheduling
// across enrolled machines and the low-latency in-memory command/file relay hub between
// Bot runs and outbound machine Daemons.
package vdesktoppool

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// MaxCopyPayloadBytes caps a single copy-in or copy-out transfer buffered in the relay hub.
	MaxCopyPayloadBytes = 16 << 20
	// MaxPendingCommandsPerMachine bounds queued commands awaiting a Daemon claim.
	MaxPendingCommandsPerMachine = 128
	defaultClaimTimeout          = 20 * time.Second
	defaultExecTimeout           = 2 * time.Minute
	defaultStartTimeout          = 10 * time.Minute
)

var (
	errRelayFull       = errors.New("machine virtual desktop relay queue is full")
	errCommandNotFound = errors.New("virtual desktop command not found")
	errCommandExpired  = errors.New("virtual desktop command timed out")
	errPayloadTooLarge = errors.New("virtual desktop file payload exceeds limit")
)

type relayEntry struct {
	cmd           v1.VirtualDesktopCommand
	workspaceID   string
	machineID     string
	inputPayload  []byte
	outputPayload []byte
	claimed       bool
	createdAt     time.Time
	expiresAt     time.Time
	done          chan v1.VirtualDesktopCommandResult
	doneOnce      sync.Once
}

func (e *relayEntry) finish(res v1.VirtualDesktopCommandResult) {
	e.doneOnce.Do(func() {
		e.done <- res
		close(e.done)
	})
}

type machineQueue struct {
	pending []*relayEntry
	notify  chan struct{}
}

// RelayHub coordinates ephemeral in-memory command dispatch to outbound machine Daemons
// without writing per-command rows to PostgreSQL.
type RelayHub struct {
	now func() time.Time

	mu       sync.Mutex
	queues   map[string]*machineQueue
	commands map[string]*relayEntry
}

// NewRelayHub constructs an empty command relay hub.
func NewRelayHub(now func() time.Time) *RelayHub {
	if now == nil {
		now = time.Now
	}
	return &RelayHub{
		now:      now,
		queues:   map[string]*machineQueue{},
		commands: map[string]*relayEntry{},
	}
}

func (h *RelayHub) queueLocked(machineID string) *machineQueue {
	q, ok := h.queues[machineID]
	if !ok {
		q = &machineQueue{notify: make(chan struct{})}
		h.queues[machineID] = q
	}
	return q
}

func (h *RelayHub) wakeLocked(q *machineQueue) {
	close(q.notify)
	q.notify = make(chan struct{})
}

func (h *RelayHub) deleteEmptyQueueLocked(machineID string, q *machineQueue) {
	if len(q.pending) == 0 {
		// A blocked claim must follow the next dispatch to the replacement queue.
		close(q.notify)
		delete(h.queues, machineID)
	}
}

// Dispatch queues cmd for machineID and blocks until the Daemon reports a result,
// claimTimeout expires without claim, or ctx is canceled.
func (h *RelayHub) Dispatch(
	ctx context.Context,
	workspaceID, machineID string,
	cmd v1.VirtualDesktopCommand,
	inputPayload []byte,
	claimTimeout time.Duration,
) (v1.VirtualDesktopCommandResult, []byte, error) {
	if int64(len(inputPayload)) > MaxCopyPayloadBytes {
		return v1.VirtualDesktopCommandResult{}, nil, errPayloadTooLarge
	}
	if claimTimeout <= 0 {
		claimTimeout = defaultClaimTimeout
	}
	now := h.now().UTC()
	id := uuid.NewString()
	cmd.ID = id
	cmd.HasPayload = len(inputPayload) > 0

	ttl := defaultExecTimeout
	if cmd.Action == v1.VirtualDesktopCmdEnsureStarted {
		ttl = defaultStartTimeout
	}
	if cmd.TimeoutSeconds > 0 {
		cand := time.Duration(cmd.TimeoutSeconds)*time.Second + 30*time.Second
		if cand > ttl {
			ttl = cand
		}
	}

	entry := &relayEntry{
		cmd:          cmd,
		workspaceID:  workspaceID,
		machineID:    machineID,
		inputPayload: inputPayload,
		createdAt:    now,
		expiresAt:    now.Add(ttl),
		done:         make(chan v1.VirtualDesktopCommandResult, 1),
	}

	h.mu.Lock()
	q := h.queueLocked(machineID)
	if len(q.pending) >= MaxPendingCommandsPerMachine {
		h.mu.Unlock()
		return v1.VirtualDesktopCommandResult{}, nil, errRelayFull
	}
	q.pending = append(q.pending, entry)
	h.commands[id] = entry
	h.wakeLocked(q)
	h.mu.Unlock()

	defer h.removeCommand(id, machineID, entry)

	claimTimer := time.NewTimer(claimTimeout)
	defer claimTimer.Stop()

	for {
		select {
		case res := <-entry.done:
			h.mu.Lock()
			outPayload := entry.outputPayload
			entry.outputPayload = nil
			entry.inputPayload = nil
			h.mu.Unlock()
			return res, outPayload, nil
		case <-claimTimer.C:
			h.mu.Lock()
			claimed := entry.claimed
			h.mu.Unlock()
			if !claimed {
				return v1.VirtualDesktopCommandResult{}, nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
					"reason":     "vdesktop_daemon_unresponsive",
					"machine_id": machineID,
				})
			}
		case <-ctx.Done():
			return v1.VirtualDesktopCommandResult{}, nil, ctx.Err()
		}
	}
}

func (h *RelayHub) removeCommand(id, machineID string, target *relayEntry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cur, ok := h.commands[id]; ok && cur == target {
		delete(h.commands, id)
	}
	if q, ok := h.queues[machineID]; ok {
		for i, item := range q.pending {
			if item == target {
				q.pending = append(q.pending[:i], q.pending[i+1:]...)
				break
			}
		}
		h.deleteEmptyQueueLocked(machineID, q)
	}
	target.inputPayload = nil
	target.outputPayload = nil
}

// Claim blocks up to wait for one queued command targeting (workspaceID, machineID).
// Returns (nil, nil) when wait elapses with no pending work.
func (h *RelayHub) Claim(ctx context.Context, workspaceID, machineID string, wait time.Duration) (*v1.VirtualDesktopCommand, error) {
	if wait <= 0 {
		wait = 25 * time.Second
	}
	if wait > 30*time.Second {
		wait = 30 * time.Second
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()

	for {
		h.mu.Lock()
		q := h.queueLocked(machineID)
		now := h.now().UTC()
		for len(q.pending) > 0 {
			entry := q.pending[0]
			q.pending = q.pending[1:]
			if entry.workspaceID != workspaceID || now.After(entry.expiresAt) {
				if now.After(entry.expiresAt) {
					delete(h.commands, entry.cmd.ID)
					entry.finish(v1.VirtualDesktopCommandResult{
						OK:          false,
						ExitCode:    1,
						ErrorCode:   "command_expired",
						ErrorDetail: errCommandExpired.Error(),
					})
				}
				continue
			}
			entry.claimed = true
			cmdCopy := entry.cmd
			h.mu.Unlock()
			return &cmdCopy, nil
		}
		notify := q.notify
		h.mu.Unlock()

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, nil
		case <-notify:
		}
	}
}

// InputPayload returns the buffered copy_in bytes for a claimed command belonging to machineID.
func (h *RelayHub) InputPayload(workspaceID, machineID, commandID string) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.commands[commandID]
	if !ok || entry.workspaceID != workspaceID || entry.machineID != machineID || !entry.claimed {
		return nil, errCommandNotFound
	}
	return entry.inputPayload, nil
}

// SetOutputPayload stores the extracted copy_out bytes uploaded by the Daemon before Complete.
func (h *RelayHub) SetOutputPayload(workspaceID, machineID, commandID string, data []byte) error {
	if int64(len(data)) > MaxCopyPayloadBytes {
		return errPayloadTooLarge
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.commands[commandID]
	if !ok || entry.workspaceID != workspaceID || entry.machineID != machineID || !entry.claimed {
		return errCommandNotFound
	}
	entry.outputPayload = append([]byte(nil), data...)
	return nil
}

// Complete resolves a claimed command and wakes the waiting caller.
func (h *RelayHub) Complete(workspaceID, machineID, commandID string, res v1.VirtualDesktopCommandResult) error {
	h.mu.Lock()
	entry, ok := h.commands[commandID]
	if !ok || entry.workspaceID != workspaceID || entry.machineID != machineID || !entry.claimed {
		h.mu.Unlock()
		return errCommandNotFound
	}
	delete(h.commands, commandID)
	h.mu.Unlock()
	entry.finish(res)
	return nil
}

// SweepExpired fails and evicts any command whose deadline has passed.
func (h *RelayHub) SweepExpired() {
	now := h.now().UTC()
	h.mu.Lock()
	var expired []*relayEntry
	for id, entry := range h.commands {
		if now.After(entry.expiresAt) {
			delete(h.commands, id)
			expired = append(expired, entry)
		}
	}
	for machineID, q := range h.queues {
		kept := q.pending[:0]
		for _, entry := range q.pending {
			if !now.After(entry.expiresAt) {
				kept = append(kept, entry)
			}
		}
		q.pending = kept
		h.deleteEmptyQueueLocked(machineID, q)
	}
	h.mu.Unlock()
	for _, entry := range expired {
		entry.finish(v1.VirtualDesktopCommandResult{
			OK:          false,
			ExitCode:    1,
			ErrorCode:   "command_expired",
			ErrorDetail: errCommandExpired.Error(),
		})
	}
}
