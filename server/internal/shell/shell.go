package shell

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// RequestMeta carries the request ID used for auditing a session.
type RequestMeta = identity.RequestMeta

const (
	streamStdin  = "stdin"
	streamStdout = "stdout"
	streamStderr = "stderr"
	streamResize = "resize"
	streamEOF    = "eof"

	stateQueued  = "queued"
	stateClaimed = "claimed"
	stateClosed  = "closed"

	maxFramePayload  = 32 << 10
	maxFramesPerCall = 64
	maxCallBytes     = 256 << 10
)

// ExecCredential is the short-lived cluster credential used by the control plane to proxy a pod
// terminal. It is held only in memory and never persisted or logged.
type ExecCredential struct {
	APIServer string
	CAPEM     string
	Token     string
}

// Options tunes session lifetime and transport limits. Zero values fall back to safe defaults.
type Options struct {
	Now          func() time.Time
	Logger       *slog.Logger
	OfflineAfter time.Duration
	SessionTTL   time.Duration
	// MaxSessionsPerMachine caps concurrent terminals per machine.
	MaxSessionsPerMachine int
	// MaxSessionsPerCluster caps concurrent pod terminals per cluster.
	MaxSessionsPerCluster int
	OutputBacklogBytes    int
	InputBacklogBytes     int
	// DaemonSilence is how long a claimed session may go without contact before being closed as daemon_lost.
	DaemonSilence time.Duration
	// ReaderSilence is how long a claimed session may go without its gateway reading output.
	ReaderSilence time.Duration
	// ExecCredential provides pod terminal credentials; nil fails pod sessions explicitly.
	ExecCredential func(ctx context.Context, workspaceID, clusterID string) (ExecCredential, error)
	// PodExec overrides the control-plane Kubernetes WebSocket exec runner in tests.
	PodExec func(ctx context.Context, session Session, credential ExecCredential) (int, string, string)
}

// Service owns terminal session rows and frame transport.
type Service struct {
	pool *pgxpool.Pool
	opts Options
	hub  *signalHub
}

// New constructs the shell service.
func New(pool *pgxpool.Pool, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = 90 * time.Second
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 8 * time.Hour
	}
	if opts.MaxSessionsPerMachine <= 0 {
		opts.MaxSessionsPerMachine = 4
	}
	if opts.MaxSessionsPerCluster <= 0 {
		opts.MaxSessionsPerCluster = 4
	}
	if opts.OutputBacklogBytes <= 0 {
		opts.OutputBacklogBytes = 2 << 20
	}
	if opts.InputBacklogBytes <= 0 {
		opts.InputBacklogBytes = 1 << 20
	}
	if opts.DaemonSilence <= 0 {
		opts.DaemonSilence = 60 * time.Second
	}
	if opts.ReaderSilence <= 0 {
		opts.ReaderSilence = 90 * time.Second
	}
	return &Service{pool: pool, opts: opts, hub: newSignalHub()}
}

// Session is the durable description of one terminal.
type Session struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	CreatedBy   string     `json:"created_by"`
	ActorKind   string     `json:"actor_kind"`
	ActorID     string     `json:"actor_id"`
	Target      Target     `json:"target"`
	Command     string     `json:"command,omitempty"`
	Term        string     `json:"term,omitempty"`
	TTY         bool       `json:"tty"`
	Cols        int        `json:"cols,omitempty"`
	Rows        int        `json:"rows,omitempty"`
	State       string     `json:"state"`
	CloseReason string     `json:"close_reason,omitempty"`
	ExitCode    *int       `json:"exit_code,omitempty"`
	ErrorCode   string     `json:"error_code,omitempty"`
	ErrorDetail string     `json:"error_detail,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	ClaimedAt   *time.Time `json:"claimed_at,omitempty"`
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
	ExpiresAt   time.Time  `json:"expires_at"`
}

// Frame is one terminal frame. Seq is assigned by the server and is monotonic within a direction.
type Frame struct {
	Seq     int64  `json:"seq"`
	Stream  string `json:"stream"`
	Payload []byte `json:"payload"`
}

// InputFrame is a frame written by the gateway (stdin, resize, eof) or runner (stdout, stderr).
type InputFrame struct {
	Stream  string
	Payload []byte
}

// CreateInput describes one new session. Target must come from ResolveTarget.
type CreateInput struct {
	Target     Target
	Command    string
	Term       string
	TTY        bool
	Cols       int
	Rows       int
	CreatedBy  string
	ActorKind  string
	ActorID    string
	ClientAddr string
	Meta       RequestMeta
}

// Claim is one claimed session plus any cluster credential needed to run it.
type Claim struct {
	Session    Session
	Credential *ExecCredential
}

// InputResult is one poll result for the Daemon: pending gateway frames plus the live state.
type InputResult struct {
	Frames      []Frame
	State       string
	CloseReason string
}

// OutputAck reports whether a frame batch was stored; rejected batches must retry after RetryAfter.
type OutputAck struct {
	Accepted     bool
	PendingBytes int
	RetryAfter   time.Duration
	State        string
}

// OutputBatch is one output read for the gateway.
type OutputBatch struct {
	Frames      []Frame
	State       string
	CloseReason string
	ExitCode    *int
	ErrorCode   string
	ErrorDetail string
}

// Get returns one session by id.
func (s *Service) Get(ctx context.Context, sessionID string) (Session, error) {
	return s.querySession(ctx, `SELECT `+sessionColumns+` FROM shell_sessions WHERE id = $1`, sessionID)
}

func (s *Service) querySession(ctx context.Context, query string, args ...any) (Session, error) {
	session, err := sqlkit.QueryOne(ctx, s.pool, query, scanSession, args...)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return Session{}, errNotFound("shell_session_not_found")
		}
		return Session{}, errUnavailable()
	}
	return session, nil
}

func scanSession(row sqlkit.Scanner) (Session, error) {
	var session Session
	var claimedAt, closedAt *time.Time
	if err := row.Scan(
		&session.ID, &session.WorkspaceID, &session.CreatedBy, &session.ActorKind, &session.ActorID,
		&session.Target.Kind, &session.Target.MachineID, &session.Target.ClusterID,
		&session.Target.Namespace, &session.Target.Pod, &session.Target.Container,
		&session.Command, &session.Term, &session.TTY, &session.Cols, &session.Rows,
		&session.State, &session.CloseReason, &session.ExitCode, &session.ErrorCode, &session.ErrorDetail,
		&session.CreatedAt, &claimedAt, &closedAt, &session.ExpiresAt); err != nil {
		return Session{}, err
	}
	session.Target.WorkspaceID = session.WorkspaceID
	session.ClaimedAt = nowUTC(claimedAt)
	session.ClosedAt = nowUTC(closedAt)
	return session, nil
}

func (s *Service) runTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	var fnErr error
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		fnErr = fn(tx)
		return fnErr
	})
	if fnErr != nil {
		return fnErr
	}
	if err != nil {
		return errUnavailable()
	}
	return nil
}

func runTxValue[T any](ctx context.Context, s *Service, fn func(tx pgx.Tx) (T, error)) (T, error) {
	var fnErr error
	val, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (T, error) {
		out, err := fn(tx)
		fnErr = err
		return out, err
	})
	if fnErr != nil {
		var zero T
		return zero, fnErr
	}
	if err != nil {
		var zero T
		return zero, errUnavailable()
	}
	return val, nil
}

func (s *Service) now() time.Time { return s.opts.Now().UTC() }

const sessionColumns = `id, workspace_id, created_by, actor_kind, actor_id, target_kind, coalesce(machine_id::text, ''),
	coalesce(cluster_id::text, ''), coalesce(namespace, ''), coalesce(pod_name, ''), coalesce(container, ''),
	command, term, tty, cols, rows, state, coalesce(close_reason, ''), exit_code, coalesce(error_code, ''),
	coalesce(error_detail, ''), created_at, claimed_at, closed_at, expires_at`

const sessionColumnsAliased = `s.id, s.workspace_id, s.created_by, s.actor_kind, s.actor_id, s.target_kind, coalesce(s.machine_id::text, ''),
	coalesce(s.cluster_id::text, ''), coalesce(s.namespace, ''), coalesce(s.pod_name, ''), coalesce(s.container, ''),
	s.command, s.term, s.tty, s.cols, s.rows, s.state, coalesce(s.close_reason, ''), s.exit_code, coalesce(s.error_code, ''),
	coalesce(s.error_detail, ''), s.created_at, s.claimed_at, s.closed_at, s.expires_at`

func truncate(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
