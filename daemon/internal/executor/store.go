// Package executor is the daemon-side run executor.
//
// Responsibilities:
//   - Execute only leases issued by the control plane: claim, start, renew, append input, report results, and reconcile.
//   - Persist locally only the session/directory references needed for execution and results pending submission; never accept prompts or tools not issued by the control plane.
//   - Write results to the local ledger before submitting; retry failed submissions with exponential backoff; repeated submissions of the same attempt are idempotent.
//   - Never rerun after a disconnection: when the control plane is unreachable, keep going and retry lease renewal with backoff, stopping only when reconciliation confirms this attempt no longer belongs to this host; reconcile before resuming after a restart, and never start a second execution in parallel.
package executor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// AttemptRecord is the local record of one attempt. It is used for reconciliation after a restart and does not replace the control plane's run record.
type AttemptRecord struct {
	RunID       string `json:"run_id"`
	AttemptID   string `json:"attempt_id"`
	WorkspaceID string `json:"workspace_id"`
	TopicID     string `json:"topic_id"`
	AgentID     string `json:"agent_id"`
	Tool        string `json:"tool"`
	Dir         string `json:"dir"`
	SessionID   string `json:"session_id,omitempty"`
	PID         int    `json:"pid,omitempty"`
	// PIDToken is the start identifier recorded when the process was launched (Linux: starttime in /proc/<pid>/stat; macOS: p_starttime). After a restart, reconciliation only sees a historical PID, so this must first confirm it is still the same process; otherwise PID reuse would kill an unrelated process group as an orphaned tool process.
	PIDToken  string    `json:"pid_token,omitempty"`
	StartedAt time.Time `json:"started_at"`
	// Finished is true once the executor has exited, regardless of whether the result was submitted.
	Finished bool                 `json:"finished"`
	Result   *v1.RunResultRequest `json:"result,omitempty"`
	// ResultAt is when the result was produced: the late-submission window starts here, not from the last failure, otherwise every retry would reset the window and it would never expire.
	ResultAt  time.Time `json:"result_at,omitempty"`
	Submitted bool      `json:"submitted"`
	// NextSubmitAt is the next time to resubmit this result (exponential backoff); zero means it may be tried immediately.
	NextSubmitAt time.Time `json:"next_submit_at,omitempty"`
	// Rejections/FirstRejectedAt track accumulated deterministic rejections: a single 4xx may be a transient result of a deployment in progress or of parameter validation, so it must not cause the result to be dropped.
	Rejections      int       `json:"rejections,omitempty"`
	FirstRejectedAt time.Time `json:"first_rejected_at,omitempty"`
	SubmitTries     int       `json:"submit_tries,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// SessionRecord is the session/directory continuation point for a given topic + agent + tool.
type SessionRecord struct {
	SessionID      string    `json:"session_id"`
	Dir            string    `json:"dir"`
	SessionUpdated time.Time `json:"session_updated_at"`
	DirUpdated     time.Time `json:"dir_updated_at"`
}

type stateFile struct {
	// Attempts is keyed by attempt_id; older attempts of the same run are kept until cleaned up, for reconciliation.
	Attempts map[string]AttemptRecord `json:"attempts"`
	Sessions map[string]SessionRecord `json:"sessions"`
}

// Store is the local JSON state file (0600, written via atomic replacement).
type Store struct {
	path string
	mu   sync.Mutex
	data stateFile
}

// NewStore reads or initializes local state.
func NewStore(dataDir string) (*Store, error) {
	store := &Store{
		path: filepath.Join(dataDir, "executor-state.json"),
		data: stateFile{Attempts: map[string]AttemptRecord{}, Sessions: map[string]SessionRecord{}},
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create executor state dir: %w", err)
	}
	payload, err := os.ReadFile(store.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store, nil
		}
		return nil, fmt.Errorf("read executor state: %w", err)
	}
	if len(payload) == 0 {
		return store, nil
	}
	if err := json.Unmarshal(payload, &store.data); err != nil {
		// A corrupted state file must not silently be treated as empty: that would make a restart wrongly conclude there are no in-flight attempts.
		return nil, fmt.Errorf("parse executor state: %w", err)
	}
	if store.data.Attempts == nil {
		store.data.Attempts = map[string]AttemptRecord{}
	}
	if store.data.Sessions == nil {
		store.data.Sessions = map[string]SessionRecord{}
	}
	return store, nil
}

func (s *Store) persistLocked() error {
	payload, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	temp := s.path + ".tmp"
	if err := os.WriteFile(temp, payload, 0o600); err != nil {
		return fmt.Errorf("write executor state: %w", err)
	}
	if err := os.Rename(temp, s.path); err != nil {
		return fmt.Errorf("replace executor state: %w", err)
	}
	return nil
}

// SaveAttempt writes or updates an attempt record.
func (s *Store) SaveAttempt(record AttemptRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record.UpdatedAt = time.Now().UTC()
	s.data.Attempts[record.AttemptID] = record
	return s.persistLocked()
}

// Attempt reads an attempt record.
func (s *Store) Attempt(attemptID string) (AttemptRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.data.Attempts[attemptID]
	return record, ok
}

// PendingAttempts returns all attempts whose submission is unconfirmed, including unfinished ones and finished but unsubmitted ones.
func (s *Store) PendingAttempts() []AttemptRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AttemptRecord, 0)
	for _, record := range s.data.Attempts {
		if !record.Submitted && record.Result != nil {
			out = append(out, record)
		} else if !record.Submitted && !record.Finished {
			out = append(out, record)
		}
	}
	return out
}

// RunningAttempts returns attempts believed locally to still be running, but which may have been lost across a process restart.
func (s *Store) RunningAttempts() []AttemptRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AttemptRecord, 0)
	for _, record := range s.data.Attempts {
		if !record.Finished && !record.Submitted {
			out = append(out, record)
		}
	}
	return out
}

// FinishAttempt records that the executor exited and stores the final result; the record is kept until submission succeeds.
func (s *Store) FinishAttempt(attemptID string, result v1.RunResultRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.data.Attempts[attemptID]
	if !ok {
		return fmt.Errorf("unknown attempt %s", attemptID)
	}
	record.Finished = true
	record.Result = &result
	record.ResultAt = time.Now().UTC()
	record.UpdatedAt = record.ResultAt
	s.data.Attempts[attemptID] = record
	return s.persistLocked()
}

const maxRetainedSubmittedAttempts = 32

// MarkSubmitted marks the result as accepted by the control plane; no further resubmission is attempted.
// The large result payload is cleared and old submitted records are pruned to bound memory and state-file size.
func (s *Store) MarkSubmitted(attemptID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.data.Attempts[attemptID]
	if !ok {
		return nil
	}
	record.Submitted = true
	record.Result = nil
	record.SubmitTries = 0
	record.LastError = ""
	record.NextSubmitAt = time.Time{}
	record.UpdatedAt = time.Now().UTC()
	s.data.Attempts[attemptID] = record
	s.pruneSubmittedAttemptsLocked()
	return s.persistLocked()
}

func (s *Store) pruneSubmittedAttemptsLocked() {
	type submittedEntry struct {
		id        string
		updatedAt time.Time
	}
	var submitted []submittedEntry
	for id, rec := range s.data.Attempts {
		if rec.Submitted {
			submitted = append(submitted, submittedEntry{id: id, updatedAt: rec.UpdatedAt})
		}
	}
	if len(submitted) <= maxRetainedSubmittedAttempts {
		return
	}
	sort.Slice(submitted, func(i, j int) bool {
		return submitted[i].updatedAt.Before(submitted[j].updatedAt)
	})
	excess := len(submitted) - maxRetainedSubmittedAttempts
	for i := 0; i < excess; i++ {
		delete(s.data.Attempts, submitted[i].id)
	}
}

// MarkSubmitFailure records a failed submission and schedules the next retry for the attempt.
func (s *Store) MarkSubmitFailure(attemptID string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.data.Attempts[attemptID]
	if !ok {
		return
	}
	record.SubmitTries++
	if err != nil {
		record.LastError = err.Error()
	}
	now := time.Now().UTC()
	record.NextSubmitAt = now.Add(retryDelay(resultSubmitBaseDelay, record.SubmitTries, maxResultSubmitBackoff))
	record.UpdatedAt = now
	s.data.Attempts[attemptID] = record
	_ = s.persistLocked()
}

// Backoff parameters for result resubmission.
const (
	resultSubmitBaseDelay  = 2 * time.Second
	maxResultSubmitBackoff = 5 * time.Minute
)

// MarkRejected records a deterministic rejection and reports whether the result may be given up.
//
// Rule: give up only after 3 consecutive rejections spanning at least 10 minutes, which filters out a spurious rejection during a proxy/deployment change and prevents a few rapid attempts after a restart or network recovery from being treated as a permanent rejection.
func (s *Store) MarkRejected(attemptID string) (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.data.Attempts[attemptID]
	if !ok {
		return false, 0
	}
	now := time.Now().UTC()
	if record.FirstRejectedAt.IsZero() {
		record.FirstRejectedAt = now
	}
	record.Rejections++
	record.NextSubmitAt = now.Add(retryDelay(rejectionRetryBase, record.Rejections, maxRejectionBackoff))
	record.UpdatedAt = now
	giveUp := record.Rejections >= rejectionGiveUpCount &&
		now.Sub(record.FirstRejectedAt) >= rejectionGiveUpAge
	if giveUp {
		record.Submitted = true
		record.NextSubmitAt = time.Time{}
	}
	s.data.Attempts[attemptID] = record
	_ = s.persistLocked()
	return giveUp, record.Rejections
}

// Give-up thresholds for deterministic rejections.
const (
	rejectionGiveUpCount = 3
	rejectionGiveUpAge   = 10 * time.Minute
	rejectionRetryBase   = time.Minute
	maxRejectionBackoff  = 10 * time.Minute
)

// DropAttempt removes a submitted attempt so the state file does not grow without bound.
func (s *Store) DropAttempt(attemptID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Attempts, attemptID)
	return s.persistLocked()
}

// Session reads the continuation point for a topic + agent + tool.
func (s *Store) Session(workspaceID, topicID, agentID, tool string) (SessionRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.data.Sessions[sessionKey(workspaceID, topicID, agentID, tool)]
	return record, ok
}

// SaveSession records new session/directory references; empty values do not overwrite existing records (directory and session update independently).
func (s *Store) SaveSession(workspaceID, topicID, agentID, tool, sessionID, dir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionKey(workspaceID, topicID, agentID, tool)
	record := s.data.Sessions[key]
	now := time.Now().UTC()
	if sessionID != "" && sessionID != record.SessionID {
		record.SessionID = sessionID
		record.SessionUpdated = now
	}
	if dir != "" && dir != record.Dir {
		record.Dir = dir
		record.DirUpdated = now
	}
	s.data.Sessions[key] = record
	return s.persistLocked()
}

// ClearSession removes the cached tool session ID for a topic + agent + tool while keeping the directory record.
func (s *Store) ClearSession(workspaceID, topicID, agentID, tool string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionKey(workspaceID, topicID, agentID, tool)
	record, ok := s.data.Sessions[key]
	if !ok || record.SessionID == "" {
		return nil
	}
	record.SessionID = ""
	record.SessionUpdated = time.Now().UTC()
	s.data.Sessions[key] = record
	return s.persistLocked()
}

func sessionKey(workspaceID, topicID, agentID, tool string) string {
	return workspaceID + "|" + topicID + "|" + agentID + "|" + tool
}
