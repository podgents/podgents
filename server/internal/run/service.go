package run

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelquota"
	"github.com/podgents/podgents/server/internal/topic"
)

// RequestMeta is the audit context produced by the run protocol (shared with the identity module).
type RequestMeta = identity.RequestMeta

// Options holds run service settings from limits.* (docs/CONFIGURATION.md).
type Options struct {
	Logger *slog.Logger
	// Now lets tests pin the time.
	Now func() time.Time
	// RetryMaxAttempts caps failed retries (limits.run_retry_max_attempts).
	RetryMaxAttempts int
	// HeartbeatTimeout is the heartbeat/lease threshold (limits.run_heartbeat_timeout).
	HeartbeatTimeout time.Duration
	// ReconcileTimeout is the longest wait for executor reconciliation (limits.run_reconcile_timeout):
	// past it the run closes as result-unknown and requeues, freeing this machine's capacity.
	// It measures whether the executor can still return, so its scale is hours, not seconds.
	ReconcileTimeout time.Duration
	// ResultSubmitWindow is the result late-submission window (limits.result_submit_window).
	ResultSubmitWindow time.Duration
	// AutomationWorkExpiry drops pending automation work that waited longer than this
	// (limits.automation_work_expiry); zero or negative keeps queued automation work indefinitely.
	AutomationWorkExpiry time.Duration
	// ContextBudgetTokens is the context budget in estimated tokens (see context.go).
	ContextBudgetTokens int
	// RetryBackoffBase is the base for exponential retry backoff.
	RetryBackoffBase time.Duration
	// MinDaemonVersion is the hard minimum Daemon version (support.min_daemon_version);
	// machines below it stop taking new work.
	MinDaemonVersion string
	// Quota caps official model usage: a new official-runtime run is refused when its initiator
	// already used the workspace limit in the current window. nil disables the check.
	Quota *modelquota.Service
	// LLM is an optional helper model client used to asynchronously summarize archived bot sessions.
	LLM TextGenerator
}

const (
	defaultRetryMaxAttempts    = 5
	defaultHeartbeatTimeout    = 45 * time.Second
	defaultReconcileTimeout    = 60 * time.Minute
	defaultResultSubmitWindow  = 7 * 24 * time.Hour
	defaultContextBudgetTokens = 12000
	defaultRetryBackoffBase    = 5 * time.Second
	// maxRetryBackoff caps backoff: bounded recovery must not back off into "effectively no retry".
	maxRetryBackoff = 5 * time.Minute
)

// Service is the single entry point for execution scheduling, context assembly, and recovery.
type Service struct {
	pool      *pgxpool.Pool
	topics    *topic.Service
	agents    *agent.Service
	pub       *events.Publisher
	opts      Options
	now       func() time.Time
	botMemory BotMemoryRecaller
	llm       TextGenerator
	// logStream is the in-process live broadcast of runtime logs (see logstream.go).
	logStream *LogStream
}

// New constructs the run service. publisher may be nil (tests write no events).
func New(pool *pgxpool.Pool, topics *topic.Service, agents *agent.Service, publisher *events.Publisher, opts Options) *Service {
	if opts.RetryMaxAttempts <= 0 {
		opts.RetryMaxAttempts = defaultRetryMaxAttempts
	}
	if opts.HeartbeatTimeout <= 0 {
		opts.HeartbeatTimeout = defaultHeartbeatTimeout
	}
	if opts.ReconcileTimeout <= 0 {
		opts.ReconcileTimeout = defaultReconcileTimeout
	}
	if opts.ResultSubmitWindow <= 0 {
		opts.ResultSubmitWindow = defaultResultSubmitWindow
	}
	if opts.ContextBudgetTokens <= 0 {
		opts.ContextBudgetTokens = defaultContextBudgetTokens
	}
	if opts.RetryBackoffBase <= 0 {
		opts.RetryBackoffBase = defaultRetryBackoffBase
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Service{
		pool: pool, topics: topics, agents: agents, pub: publisher,
		opts: opts, now: opts.Now, llm: opts.LLM, logStream: NewLogStream(),
	}
}

// SetClock lets tests pin the time.
func (s *Service) SetClock(now func() time.Time) { s.now = now; s.opts.Now = now }

// SetBotMemoryRecaller registers the associative long-term memory recaller for bot runs.
func (s *Service) SetBotMemoryRecaller(r BotMemoryRecaller) { s.botMemory = r }

// SetLLM registers an optional helper LLM client for asynchronous bot session archive summaries.
func (s *Service) SetLLM(gen TextGenerator) { s.llm = gen; s.opts.LLM = gen }

// Options returns the effective settings (for tests and doc checks).
func (s *Service) Options() Options { return s.opts }

func (s *Service) logger() *slog.Logger { return s.opts.Logger }

func (s *Service) emit(ctx context.Context, envelope v1.EventEnvelope) {
	if s.pub == nil {
		return
	}
	envelope.EventID = uuid.NewString()
	envelope.SchemaVersion = v1.SchemaVersion
	envelope.OccurredAt = s.now().UTC()
	if envelope.Source.Kind == "" || envelope.Source.ID == "" {
		envelope.Source = v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"}
	}
	if envelope.Causality.TraceID == "" {
		envelope.Causality.TraceID = uuid.NewString()
	}
	if _, err := s.pub.Append(ctx, envelope); err != nil {
		// Business state is committed, so an event write failure does not roll back:
		// the run row remains authoritative and clients can refetch.
		s.logger().Error("run_event_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "type", string(envelope.Type))
	}
}

func invalid(field, reason string) error {
	return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": reason})
}

func notFound() error { return v1.NewAPIError(v1.ErrNotFound, nil) }

func unavailable() error { return v1.NewAPIError(v1.ErrUnavailable, nil) }

// requireMachine checks the registration is still valid (credentials already verified by machine.Authenticate).
func (s *Service) requireMachine(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, m machine.Credential) error {
	var exists bool
	if err := db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM machines
		 WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL)`,
		m.WorkspaceID, m.MachineID).Scan(&exists); err != nil {
		return unavailable()
	}
	if !exists {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "machine_revoked"})
	}
	return nil
}

// loadRun loads a run and checks workspace ownership. forUpdate adds a row lock,
// serializing concurrent reports for the same run.
func (s *Service) loadRun(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, workspaceID, runID string, forUpdate bool) (Run, error) {
	if _, err := uuid.Parse(runID); err != nil {
		return Run{}, notFound()
	}
	query := `SELECT ` + runColumns + ` FROM runs WHERE workspace_id = $1 AND id = $2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	item, err := scanRun(q.QueryRow(ctx, query, workspaceID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, notFound()
	}
	if err != nil {
		return Run{}, unavailable()
	}
	return item, nil
}

// requireOwnedRun loads a run and checks it belongs to the current machine;
// cross-machine or cross-workspace runs are treated as missing.
func (s *Service) requireOwnedRun(ctx context.Context, tx pgx.Tx, m machine.Credential, runID string, forUpdate bool) (Run, error) {
	item, err := s.loadRun(ctx, tx, m.WorkspaceID, runID, forUpdate)
	if err != nil {
		return Run{}, err
	}
	if item.MachineID != m.MachineID {
		return Run{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason": "run_machine_mismatch", "run_id": runID,
		})
	}
	return item, nil
}

// loadAttempt loads an attempt; missing or foreign to the run is treated as missing.
func (s *Service) loadAttempt(ctx context.Context, tx pgx.Tx, workspaceID, runID, attemptID string) (Attempt, error) {
	if _, err := uuid.Parse(attemptID); err != nil {
		return Attempt{}, notFound()
	}
	item, err := scanAttempt(tx.QueryRow(ctx, `SELECT `+attemptColumns+`
		FROM run_attempts WHERE workspace_id = $1 AND run_id = $2 AND id = $3`,
		workspaceID, runID, attemptID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Attempt{}, notFound()
	}
	if err != nil {
		return Attempt{}, unavailable()
	}
	return item, nil
}

// requireCurrentAttempt checks the report comes from the current attempt with a matching executor.
//
// Late reports (old attempts) do not change run state: record late_reports evidence and
// return attempt_superseded; they must not overwrite the new attempt's result or reopen
// a round (EX-10).
func (s *Service) requireCurrentAttempt(ctx context.Context, tx pgx.Tx, run Run,
	attemptID, daemonInstance string) (Attempt, error) {
	attempt, err := s.loadAttempt(ctx, tx, run.WorkspaceID, run.ID, attemptID)
	if err != nil {
		return Attempt{}, err
	}
	if attempt.DaemonInstance != strings.TrimSpace(daemonInstance) {
		return Attempt{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason": "attempt_executor_mismatch", "attempt_id": attempt.ID,
		})
	}
	if run.CurrentAttemptID == "" || attemptID != run.CurrentAttemptID {
		// The late-report caller rolls back its transaction, so the evidence must be
		// committed separately or it is rolled back too.
		if _, err := s.pool.Exec(ctx, `
			UPDATE run_attempts SET late_reports = late_reports + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2`, run.WorkspaceID, attempt.ID); err != nil {
			return Attempt{}, unavailable()
		}
		return Attempt{}, v1.NewAPIError(v1.ErrAttemptSuperseded, map[string]any{
			"attempt_id": attemptID, "current_attempt_id": run.CurrentAttemptID,
			"reason": "attempt_superseded",
		})
	}
	return attempt, nil
}

// leaseLost means the lease expired: the executor must stop advancing and report,
// and must not keep writing results (RECOVERY §4).
func leaseLost(runID string) error {
	return v1.NewAPIError(v1.ErrLeaseLost, map[string]any{
		"reason": "lease_expired", "run_id": runID,
	})
}

func mustPayload(value any) json.RawMessage {
	payload, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return payload
}

func traceOr(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return uuid.NewString()
}
