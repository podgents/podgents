package shell

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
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

	// Frame limits are transport limits, not product limits: one SSH read or one Daemon write
	// batch must fit in a single request, and the backlog caps how far a slow reader can fall
	// behind before the writer is asked to wait instead of buffering without bound.
	maxFramePayload  = 32 << 10
	maxFramesPerCall = 64
	maxCallBytes     = 256 << 10
)

// ExecCredential is the short-lived cluster credential used by the control plane to proxy a pod
// terminal. It is only held in memory for the session and is never written to session rows,
// audits or logs.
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
	// MaxSessionsPerMachine caps concurrent terminals so one machine cannot be flooded.
	MaxSessionsPerMachine int
	// MaxSessionsPerCluster caps concurrent pod terminals so one cluster cannot be flooded.
	MaxSessionsPerCluster int
	OutputBacklogBytes    int
	InputBacklogBytes     int
	// DaemonSilence is how long a claimed session may go without contact before the reaper
	// closes it as daemon_lost.
	DaemonSilence time.Duration
	// ReaderSilence is how long a claimed session may go without its gateway reading output;
	// a crashed or restarted gateway must not leave the remote process running.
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

// Session is the durable description of one terminal. Command and terminal size are only
// visible to the claiming Daemon and the gateway, not to session listings.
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

// InputFrame is a frame written by the gateway (stdin, resize, eof).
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

// Create validates the target, creates a queued session, and starts pod exec when targeting a pod.
func (s *Service) Create(ctx context.Context, in CreateInput) (Session, error) {
	if s == nil || s.pool == nil {
		return Session{}, errUnavailable()
	}
	if strings.TrimSpace(in.CreatedBy) == "" {
		return Session{}, v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	if in.ActorKind != "agent" {
		in.ActorKind = "user"
	}
	if in.Term == "" {
		in.Term = "xterm-256color"
	}
	if in.Cols < 0 || in.Rows < 0 {
		return Session{}, errTargetInvalid("terminal_size_invalid", "")
	}
	if len(in.Command) > 4096 {
		return Session{}, errTargetInvalid("command_too_long", "")
	}

	now := s.now()
	machineID := in.Target.MachineID
	var podCredential ExecCredential
	if in.Target.Kind == KindPod {
		if in.Target.ClusterID == "" {
			return Session{}, errTargetInvalid("cluster_missing", "")
		}
		var err error
		podCredential, err = s.execCredential(ctx, in.Target.WorkspaceID, in.Target.ClusterID)
		if err != nil {
			return Session{}, err
		}
		machineID = ""
	} else if machineID == "" {
		return Session{}, errTargetInvalid("machine_missing", "")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, errUnavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var machineName string
	var machineIDArg *string
	if machineID != "" {
		var hostname, daemonState, machineKind string
		var lastSeen *time.Time
		var revoked *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT name, coalesce(hostname, ''), daemon_state, last_seen_at, revoked_at, kind
			FROM machines
			WHERE workspace_id = $1 AND id = $2
			FOR UPDATE`, in.Target.WorkspaceID, machineID).Scan(
			&machineName, &hostname, &daemonState, &lastSeen, &revoked, &machineKind); err != nil {
			if isNoRows(err) {
				return Session{}, errNotFound("machine_not_found")
			}
			return Session{}, errUnavailable()
		}
		if machineKind != "user" && machineKind != "desktop" {
			// The official runtime runs on the control-plane host; a terminal there would cross the
			// workspace boundary the platform is supposed to enforce.
			return Session{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "official_runtime_host", "machine_id": machineID,
				"detail": "the official runtime host cannot be used as a terminal target",
			})
		}
		if revoked != nil {
			return Session{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "machine_revoked", "machine_id": machineID})
		}
		if lastSeen == nil || lastSeen.Before(now.Add(-s.opts.OfflineAfter)) {
			return Session{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "machine_offline", "machine_id": machineID, "daemon_state": daemonState,
				"detail": "the machine Daemon is not reporting; start it and retry",
			})
		}
		var open int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM shell_sessions
			WHERE machine_id = $1 AND state IN ('queued', 'claimed')`, machineID).Scan(&open); err != nil {
			return Session{}, errUnavailable()
		}
		if open >= s.opts.MaxSessionsPerMachine {
			return Session{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "machine_shell_limit", "limit": s.opts.MaxSessionsPerMachine, "machine_id": machineID,
			})
		}
		machineIDArg = &machineID
	} else {
		// Serialize concurrent creates on the cluster row so the open-session count below cannot race.
		var clusterID string
		if err := tx.QueryRow(ctx, `
			SELECT id FROM clusters
			WHERE workspace_id = $1 AND id = $2
			  AND detached_at IS NULL AND destroyed_at IS NULL
			FOR UPDATE`, in.Target.WorkspaceID, in.Target.ClusterID).Scan(&clusterID); err != nil {
			if isNoRows(err) {
				return Session{}, errNotFound("cluster_not_found")
			}
			return Session{}, errUnavailable()
		}
		var open int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM shell_sessions
			WHERE cluster_id = $1 AND state IN ('queued', 'claimed')`, in.Target.ClusterID).Scan(&open); err != nil {
			return Session{}, errUnavailable()
		}
		if open >= s.opts.MaxSessionsPerCluster {
			return Session{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "cluster_shell_limit", "limit": s.opts.MaxSessionsPerCluster, "cluster_id": in.Target.ClusterID,
			})
		}
	}

	sessionID := uuid.NewString()
	var session Session
	var claimedAt, closedAt *time.Time
	var exitCode *int
	var clusterID, namespace, podName, container *string
	if in.Target.Kind == KindPod {
		clusterID = &in.Target.ClusterID
		namespace = &in.Target.Namespace
		podName = &in.Target.Pod
		if in.Target.Container != "" {
			container = &in.Target.Container
		}
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO shell_sessions (
			id, workspace_id, created_by, actor_kind, actor_id, target_kind, machine_id,
			cluster_id, namespace, pod_name, container, command, term, tty, cols, rows,
			client_addr, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		RETURNING `+sessionColumns,
		sessionID, in.Target.WorkspaceID, in.CreatedBy, in.ActorKind, in.ActorID, in.Target.Kind, machineIDArg,
		clusterID, namespace, podName, container, in.Command, in.Term, in.TTY, in.Cols, in.Rows,
		in.ClientAddr, now.Add(s.opts.SessionTTL)).Scan(
		&session.ID, &session.WorkspaceID, &session.CreatedBy, &session.ActorKind, &session.ActorID,
		&session.Target.Kind, &session.Target.MachineID, &session.Target.ClusterID,
		&session.Target.Namespace, &session.Target.Pod, &session.Target.Container,
		&session.Command, &session.Term, &session.TTY, &session.Cols, &session.Rows,
		&session.State, &session.CloseReason, &exitCode, &session.ErrorCode, &session.ErrorDetail,
		&session.CreatedAt, &claimedAt, &closedAt, &session.ExpiresAt); err != nil {
		return Session{}, errUnavailable()
	}
	session.Target.WorkspaceID = in.Target.WorkspaceID
	session.Target.MachineName = machineName
	session.Target.ClusterName = in.Target.ClusterName
	session.ExitCode = exitCode
	session.ClaimedAt = nowUTC(claimedAt)
	session.ClosedAt = nowUTC(closedAt)
	auditDetails := map[string]any{
		"session_id": sessionID, "target": formatTargetRef(in.Target.Kind, machineName, in.Target.ClusterName, in.Target.Namespace, in.Target.Pod),
		"cluster_id": in.Target.ClusterID,
		"namespace":  in.Target.Namespace, "pod": in.Target.Pod, "container": in.Target.Container,
		"command_given": in.Command != "", "command_bytes": len(in.Command), "client_addr": in.ClientAddr,
	}
	if machineID != "" {
		auditDetails["machine_id"] = machineID
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: in.Target.WorkspaceID, ActorKind: in.ActorKind, ActorID: in.ActorID,
		Action: "shell.open", TargetKind: in.Target.Kind, TargetID: sessionID,
		RequestID: in.Meta.RequestID, TraceID: in.Meta.TraceID,
		Details: auditDetails,
	}); err != nil {
		return Session{}, errUnavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return Session{}, errUnavailable()
	}
	if in.Target.Kind == KindPod {
		s.startPodSession(session, podCredential)
	} else {
		s.hub.publish(claimSignalKey(session.WorkspaceID, machineID))
	}
	return session, nil
}

// execCredential loads short-lived exec credentials for a pod session. Missing configuration
// fails explicitly; the platform never falls back to a cluster-admin credential of its own.
func (s *Service) execCredential(ctx context.Context, workspaceID, clusterID string) (ExecCredential, error) {
	if s.opts.ExecCredential == nil {
		return ExecCredential{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "pod_exec_unavailable", "detail": "cluster exec credentials are not configured",
		})
	}
	credential, err := s.opts.ExecCredential(ctx, workspaceID, clusterID)
	if err != nil {
		return ExecCredential{}, err
	}
	if credential.APIServer == "" || credential.Token == "" {
		return ExecCredential{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "pod_exec_credential_unavailable", "cluster_id": clusterID,
			"detail": "the cluster credential cannot be used to exec into pods",
		})
	}
	return credential, nil
}

// Claim is one claimed session plus any cluster credential needed to run it.
type Claim struct {
	Session    Session
	Credential *ExecCredential
}

// Claim claims the oldest queued session for the machine, waiting up to wait for one. A nil
// claim means the wait expired without work.
func (s *Service) Claim(ctx context.Context, machineID, workspaceID string, wait time.Duration) (*Claim, error) {
	if s == nil || s.pool == nil {
		return nil, errUnavailable()
	}
	if wait <= 0 {
		wait = 15 * time.Second
	}
	if wait > 25*time.Second {
		wait = 25 * time.Second
	}
	deadline := time.Now().Add(wait)
	// Subscribe before querying so a concurrent commit cannot fall between the query and wait.
	signal, stop := s.hub.subscribe(claimSignalKey(workspaceID, machineID))
	defer stop()
	for {
		now := s.now()
		var session Session
		var exitCode *int
		var claimedAt, closedAt *time.Time
		err := s.pool.QueryRow(ctx, `
			UPDATE shell_sessions s
			SET state = 'claimed', claimed_at = $3, last_seen_at = $3, version = s.version + 1
			FROM (
				SELECT id FROM shell_sessions
				WHERE workspace_id = $1 AND machine_id = $2 AND state = 'queued' AND expires_at > $3
				ORDER BY created_at
				LIMIT 1
				FOR UPDATE SKIP LOCKED
			) queued
			WHERE s.id = queued.id
			RETURNING `+sessionColumnsAliased,
			workspaceID, machineID, now).Scan(
			&session.ID, &session.WorkspaceID, &session.CreatedBy, &session.ActorKind, &session.ActorID,
			&session.Target.Kind, &session.Target.MachineID, &session.Target.ClusterID,
			&session.Target.Namespace, &session.Target.Pod, &session.Target.Container,
			&session.Command, &session.Term, &session.TTY, &session.Cols, &session.Rows,
			&session.State, &session.CloseReason, &exitCode, &session.ErrorCode, &session.ErrorDetail,
			&session.CreatedAt, &claimedAt, &closedAt, &session.ExpiresAt)
		if err == nil {
			session.Target.WorkspaceID = workspaceID
			session.ExitCode = exitCode
			session.ClaimedAt = nowUTC(claimedAt)
			session.ClosedAt = nowUTC(closedAt)
			claim := &Claim{Session: session}
			if session.Target.Kind == KindPod {
				credential, credentialErr := s.execCredential(ctx, workspaceID, session.Target.ClusterID)
				if credentialErr != nil {
					// The session cannot run without credentials; close it so the waiting gateway
					// reports the real reason instead of hanging until the queue expires.
					_ = s.Close(ctx, session.ID, "credential_unavailable")
					return nil, credentialErr
				}
				claim.Credential = &credential
			}
			s.publishBoth(session.ID)
			return claim, nil
		}
		if !isNoRows(err) {
			if ctx.Err() != nil {
				return nil, nil
			}
			s.opts.Logger.Warn("shell_claim_failed", "error", err.Error())
			return nil, errUnavailable()
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, nil
		}
		// Periodically recheck for sessions created on another control-plane instance.
		timer := time.NewTimer(min(remaining, 2*time.Second))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil
		case <-signal:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// InputResult is one poll result for the Daemon: pending gateway frames plus the live state.
type InputResult struct {
	Frames      []Frame
	State       string
	CloseReason string
}

// Input returns gateway frames after the given sequence and acknowledges everything before it.
// It waits up to wait for new input so a keystroke reaches the shell without an extra poll.
func (s *Service) Input(ctx context.Context, machineID, sessionID string, after int64, wait time.Duration) (InputResult, error) {
	session, err := s.sessionForMachine(ctx, machineID, sessionID)
	if err != nil {
		return InputResult{}, err
	}
	return s.pollInput(ctx, session, after, wait)
}

func (s *Service) pollInput(ctx context.Context, session Session, after int64, wait time.Duration) (InputResult, error) {
	if wait <= 0 {
		wait = 20 * time.Second
	}
	if wait > 25*time.Second {
		wait = 25 * time.Second
	}
	// Every poll is also the runner keepalive: an idle shell with a live runner must not be reaped.
	if session.State == stateClaimed {
		_, _ = s.pool.Exec(ctx, `UPDATE shell_sessions SET last_seen_at = $2 WHERE id = $1`, session.ID, s.now())
	}
	if after > 0 {
		// Acknowledge frames only when asking for the next sequence, so a lost response is redelivered.
		if _, err := s.pool.Exec(ctx, `
			DELETE FROM shell_frames
			WHERE session_id = $1 AND direction = 'in' AND seq <= $2`, session.ID, after); err != nil {
			return InputResult{}, errUnavailable()
		}
	}
	deadline := time.Now().Add(wait)
	// Subscribe before the first read: input written between the read and the wait must wake us.
	signalKey := inputSignalKey(session.ID)
	signal, stop := s.hub.subscribe(signalKey)
	defer func() { stop() }()
	for {
		frames, err := s.readFrames(ctx, session.ID, "in", after, maxFramesPerCall)
		if err != nil {
			return InputResult{}, err
		}
		if len(frames) > 0 {
			_, _ = s.pool.Exec(ctx, `
				UPDATE shell_sessions SET last_seen_at = $2 WHERE id = $1`, session.ID, s.now())
			return InputResult{Frames: frames, State: session.State, CloseReason: session.CloseReason}, nil
		}
		// State can change while waiting (client close, expiry); read it after the frames.
		session, err = s.Get(ctx, session.ID)
		if err != nil {
			return InputResult{}, err
		}
		if session.State == stateClosed {
			return InputResult{State: session.State, CloseReason: session.CloseReason}, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return InputResult{State: session.State, CloseReason: session.CloseReason}, nil
		}
		pause := 250 * time.Millisecond
		if remaining < pause {
			pause = remaining
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return InputResult{State: session.State, CloseReason: session.CloseReason}, nil
		case <-signal:
			timer.Stop()
			signal, stop = s.resubscribe(signalKey, stop)
		case <-timer.C:
		}
	}
}

// resubscribe replaces a fired signal channel with a fresh one, keeping the subscription alive.
func (s *Service) resubscribe(key string, stop func()) (<-chan struct{}, func()) {
	stop()
	return s.hub.subscribe(key)
}

func claimSignalKey(workspaceID, machineID string) string {
	return "claim:" + workspaceID + ":" + machineID
}

func inputSignalKey(sessionID string) string  { return "in:" + sessionID }
func outputSignalKey(sessionID string) string { return "out:" + sessionID }

func (s *Service) publishBoth(sessionID string) {
	s.hub.publish(inputSignalKey(sessionID))
	s.hub.publish(outputSignalKey(sessionID))
}

// OutputAck reports whether a Daemon output batch was stored; rejected batches must retry after RetryAfter.
type OutputAck struct {
	Accepted     bool
	PendingBytes int
	RetryAfter   time.Duration
	State        string
}

// AppendOutput stores output frames unless the unread backlog would exceed the cap.
func (s *Service) AppendOutput(ctx context.Context, machineID, sessionID string, frames []InputFrame) (OutputAck, error) {
	session, err := s.sessionForMachine(ctx, machineID, sessionID)
	if err != nil {
		return OutputAck{}, err
	}
	return s.appendOutputForSession(ctx, session, frames)
}

func (s *Service) appendOutputForSession(ctx context.Context, session Session, frames []InputFrame) (OutputAck, error) {
	if session.State == stateClosed {
		return OutputAck{State: session.State}, nil
	}
	total := 0
	for _, frame := range frames {
		if frame.Stream != streamStdout && frame.Stream != streamStderr {
			return OutputAck{}, errTargetInvalid("frame_stream_invalid", "")
		}
		if len(frame.Payload) > maxFramePayload {
			return OutputAck{}, errTargetInvalid("frame_too_large", "")
		}
		total += len(frame.Payload)
	}
	if len(frames) > maxFramesPerCall || total > maxCallBytes {
		return OutputAck{}, errTargetInvalid("frame_batch_too_large", "")
	}
	if len(frames) == 0 {
		return OutputAck{Accepted: true, State: session.State}, nil
	}
	var pending int
	if err := s.pool.QueryRow(ctx, `
		SELECT coalesce(sum(length(payload)), 0)
		FROM shell_frames
		WHERE session_id = $1 AND direction = 'out'`, session.ID).Scan(&pending); err != nil {
		return OutputAck{}, errUnavailable()
	}
	if pending+total > s.opts.OutputBacklogBytes {
		return OutputAck{PendingBytes: pending, RetryAfter: 50 * time.Millisecond, State: session.State}, nil
	}
	if err := s.insertFrames(ctx, session.ID, "out", frames); err != nil {
		return OutputAck{}, err
	}
	s.hub.publish(outputSignalKey(session.ID))
	_, _ = s.pool.Exec(ctx, `UPDATE shell_sessions SET last_seen_at = $2 WHERE id = $1`, session.ID, s.now())
	return OutputAck{Accepted: true, PendingBytes: pending + total, State: session.State}, nil
}

// OutputBatch is one read for the gateway.
type OutputBatch struct {
	Frames      []Frame
	State       string
	CloseReason string
	ExitCode    *int
	ErrorCode   string
	ErrorDetail string
}

// TouchReader records that the gateway is still reading this session; the reaper closes
// sessions whose reader disappeared (for example after a gateway restart).
func (s *Service) TouchReader(ctx context.Context, sessionID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE shell_sessions SET reader_seen_at = $2 WHERE id = $1 AND state = 'claimed'`, sessionID, s.now())
	if err != nil {
		return errUnavailable()
	}
	return nil
}

// ReadOutput returns the next output frames for the gateway.
func (s *Service) ReadOutput(ctx context.Context, sessionID string, after int64) (OutputBatch, error) {
	session, err := s.Get(ctx, sessionID)
	if err != nil {
		return OutputBatch{}, err
	}
	frames, err := s.readFrames(ctx, sessionID, "out", after, maxFramesPerCall)
	if err != nil {
		return OutputBatch{}, err
	}
	return OutputBatch{
		Frames: frames, State: session.State, CloseReason: session.CloseReason,
		ExitCode: session.ExitCode, ErrorCode: session.ErrorCode, ErrorDetail: session.ErrorDetail,
	}, nil
}

// WaitOutput returns pending output frames or waits up to wait for new output or session close.
// It uses the in-process signal hub for immediate local wakeups and falls back to a low-frequency
// database check so cross-replica sessions still deliver frames without tight polling.
func (s *Service) WaitOutput(ctx context.Context, sessionID string, after int64, wait time.Duration) (OutputBatch, error) {
	if wait <= 0 {
		wait = 5 * time.Second
	}
	if wait > 15*time.Second {
		wait = 15 * time.Second
	}
	deadline := time.Now().Add(wait)
	signalKey := outputSignalKey(sessionID)
	signal, stop := s.hub.subscribe(signalKey)
	defer func() { stop() }()
	for {
		batch, err := s.ReadOutput(ctx, sessionID, after)
		if err != nil {
			return OutputBatch{}, err
		}
		if len(batch.Frames) > 0 || batch.State == stateClosed {
			return batch, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return batch, nil
		}
		pause := time.Second
		if remaining < pause {
			pause = remaining
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return OutputBatch{}, ctx.Err()
		case <-signal:
			timer.Stop()
			signal, stop = s.resubscribe(signalKey, stop)
		case <-timer.C:
		}
	}
}

// AckOutput drops output frames the gateway has written to the SSH client.
func (s *Service) AckOutput(ctx context.Context, sessionID string, upto int64) error {
	if upto <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		DELETE FROM shell_frames
		WHERE session_id = $1 AND direction = 'out' AND seq <= $2`, sessionID, upto)
	if err != nil {
		return errUnavailable()
	}
	return nil
}

// AppendInput stores gateway frames for the Daemon. The returned Accepted=false asks the
// gateway to wait and retry instead of growing the inbound backlog.
func (s *Service) AppendInput(ctx context.Context, sessionID string, frames []InputFrame) (OutputAck, error) {
	session, err := s.Get(ctx, sessionID)
	if err != nil {
		return OutputAck{}, err
	}
	if session.State == stateClosed {
		return OutputAck{State: session.State}, nil
	}
	if session.State != stateClaimed {
		return OutputAck{State: session.State, RetryAfter: 30 * time.Millisecond}, nil
	}
	total := 0
	for _, frame := range frames {
		switch frame.Stream {
		case streamStdin, streamResize, streamEOF:
		default:
			return OutputAck{}, errTargetInvalid("frame_stream_invalid", "")
		}
		if len(frame.Payload) > maxFramePayload {
			return OutputAck{}, errTargetInvalid("frame_too_large", "")
		}
		if frame.Stream == streamResize && len(frame.Payload) == 0 {
			return OutputAck{}, errTargetInvalid("resize_payload_missing", "")
		}
		total += len(frame.Payload)
	}
	if len(frames) > maxFramesPerCall || total > maxCallBytes {
		return OutputAck{}, errTargetInvalid("frame_batch_too_large", "")
	}
	if len(frames) == 0 {
		return OutputAck{Accepted: true, State: session.State}, nil
	}
	var pending int
	if err := s.pool.QueryRow(ctx, `
		SELECT coalesce(sum(length(payload)), 0)
		FROM shell_frames
		WHERE session_id = $1 AND direction = 'in'`, sessionID).Scan(&pending); err != nil {
		return OutputAck{}, errUnavailable()
	}
	if pending+total > s.opts.InputBacklogBytes {
		return OutputAck{PendingBytes: pending, RetryAfter: 30 * time.Millisecond, State: session.State}, nil
	}
	if err := s.insertFrames(ctx, sessionID, "in", frames); err != nil {
		return OutputAck{}, err
	}
	s.hub.publish(inputSignalKey(sessionID))
	return OutputAck{Accepted: true, PendingBytes: pending + total, State: session.State}, nil
}

// Exit records the shell process result and closes the session. Output frames stay until the
// gateway has read them, so the last lines of a command are not lost.
func (s *Service) Exit(ctx context.Context, machineID, sessionID string, exitCode int, errorCode, detail string) error {
	existing, err := s.sessionForMachine(ctx, machineID, sessionID)
	if err != nil {
		return err
	}
	return s.exitSession(ctx, existing, exitCode, errorCode, detail)
}

func (s *Service) exitSession(ctx context.Context, existing Session, exitCode int, errorCode, detail string) error {
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var state string
	if err := tx.QueryRow(ctx, `
		SELECT state FROM shell_sessions WHERE id = $1 FOR UPDATE`, existing.ID).Scan(&state); err != nil {
		if isNoRows(err) {
			return errNotFound("shell_session_not_found")
		}
		return errUnavailable()
	}
	if state == stateClosed {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE shell_sessions
		SET state = 'closed', close_reason = 'exited',
		    exit_code = $3, error_code = NULLIF($4, ''), error_detail = NULLIF($5, ''),
		    command = '',
		    closed_at = coalesce(closed_at, $2), last_seen_at = $2, version = version + 1
		WHERE id = $1`,
		existing.ID, now, exitCode, truncate(errorCode, 64), truncate(detail, 500)); err != nil {
		return errUnavailable()
	}
	if err := s.writeCloseAudit(ctx, tx, existing.ID, "exited", &exitCode, errorCode); err != nil {
		return errUnavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable()
	}
	s.publishBoth(existing.ID)
	return nil
}

// Close closes a session and drops its transport frames. Closing an already closed session is a no-op.
func (s *Service) Close(ctx context.Context, sessionID, reason string) error {
	reason = truncate(reason, 64)
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var state, closeReason string
	err = tx.QueryRow(ctx, `
		SELECT state, coalesce(close_reason, '')
		FROM shell_sessions WHERE id = $1 FOR UPDATE`, sessionID).Scan(&state, &closeReason)
	if err != nil {
		if isNoRows(err) {
			return errNotFound("shell_session_not_found")
		}
		return errUnavailable()
	}
	if state != stateClosed {
		if _, err := tx.Exec(ctx, `
			UPDATE shell_sessions
			SET state = 'closed', close_reason = $2, command = '', closed_at = $3, version = version + 1
			WHERE id = $1`, sessionID, reason, now); err != nil {
			return errUnavailable()
		}
		if err := s.writeCloseAudit(ctx, tx, sessionID, reason, nil, ""); err != nil {
			return errUnavailable()
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM shell_frames WHERE session_id = $1`, sessionID); err != nil {
		return errUnavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable()
	}
	s.publishBoth(sessionID)
	return nil
}

// sessionAuditDB is satisfied by both pgx.Tx and *pgxpool.Pool: normal closes write inside the
// closing transaction, while the reaper writes one audit per session outside a transaction.
type sessionAuditDB interface {
	audit.Execer
	QueryRow(ctx context.Context, query string, args ...any) pgx.Row
}

func (s *Service) writeCloseAudit(ctx context.Context, db sessionAuditDB, sessionID, reason string, exitCode *int, errorCode string) error {
	var workspaceID, actorKind, actorID, targetKind, machineName, clusterName, namespace, pod string
	if err := db.QueryRow(ctx, `
		SELECT s.workspace_id, s.actor_kind, s.actor_id, s.target_kind,
		       coalesce(m.name, ''), coalesce(c.name, ''), coalesce(s.namespace, ''), coalesce(s.pod_name, '')
		FROM shell_sessions s
		LEFT JOIN machines m ON m.id = s.machine_id
		LEFT JOIN clusters c ON c.id = s.cluster_id
		WHERE s.id = $1`, sessionID).Scan(&workspaceID, &actorKind, &actorID, &targetKind,
		&machineName, &clusterName, &namespace, &pod); err != nil {
		return err
	}
	details := map[string]any{
		"session_id": sessionID, "reason": reason, "error_code": errorCode,
		"target": formatTargetRef(targetKind, machineName, clusterName, namespace, pod),
	}
	if exitCode != nil {
		details["exit_code"] = *exitCode
	}
	return audit.Write(ctx, db, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "shell.close", TargetKind: targetKind, TargetID: sessionID,
		Details: details,
	})
}

// Get returns one session by id.
func (s *Service) Get(ctx context.Context, sessionID string) (Session, error) {
	return s.querySession(ctx, `
		SELECT `+sessionColumns+` FROM shell_sessions WHERE id = $1`, sessionID)
}

func (s *Service) sessionForMachine(ctx context.Context, machineID, sessionID string) (Session, error) {
	return s.querySession(ctx, `
		SELECT `+sessionColumns+` FROM shell_sessions
		WHERE id = $1 AND machine_id = $2`, sessionID, machineID)
}

func (s *Service) querySession(ctx context.Context, query string, args ...any) (Session, error) {
	var session Session
	var exitCode *int
	var claimedAt, closedAt *time.Time
	err := s.pool.QueryRow(ctx, query, args...).Scan(
		&session.ID, &session.WorkspaceID, &session.CreatedBy, &session.ActorKind, &session.ActorID,
		&session.Target.Kind, &session.Target.MachineID, &session.Target.ClusterID,
		&session.Target.Namespace, &session.Target.Pod, &session.Target.Container,
		&session.Command, &session.Term, &session.TTY, &session.Cols, &session.Rows,
		&session.State, &session.CloseReason, &exitCode, &session.ErrorCode, &session.ErrorDetail,
		&session.CreatedAt, &claimedAt, &closedAt, &session.ExpiresAt)
	if err != nil {
		if isNoRows(err) {
			return Session{}, errNotFound("shell_session_not_found")
		}
		return Session{}, errUnavailable()
	}
	session.Target.WorkspaceID = session.WorkspaceID
	session.ExitCode = exitCode
	session.ClaimedAt = nowUTC(claimedAt)
	session.ClosedAt = nowUTC(closedAt)
	return session, nil
}

func (s *Service) readFrames(ctx context.Context, sessionID, direction string, after int64, limit int) ([]Frame, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT seq, stream, payload
		FROM shell_frames
		WHERE session_id = $1 AND direction = $2 AND seq > $3
		ORDER BY seq
		LIMIT $4`, sessionID, direction, after, limit)
	if err != nil {
		return nil, errUnavailable()
	}
	defer rows.Close()
	frames := make([]Frame, 0, limit)
	for rows.Next() {
		var frame Frame
		if err := rows.Scan(&frame.Seq, &frame.Stream, &frame.Payload); err != nil {
			return nil, errUnavailable()
		}
		frames = append(frames, frame)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable()
	}
	return frames, nil
}

func (s *Service) insertFrames(ctx context.Context, sessionID, direction string, frames []InputFrame) error {
	if len(frames) == 0 {
		return nil
	}
	values := make([]string, 0, len(frames))
	args := make([]any, 0, 2+len(frames)*2)
	args = append(args, sessionID, direction)
	for index, frame := range frames {
		values = append(values, fmt.Sprintf("($1,$2,$%d,$%d)", 3+index*2, 4+index*2))
		args = append(args, frame.Stream, frame.Payload)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO shell_frames (session_id, direction, stream, payload)
		VALUES `+strings.Join(values, ","), args...)
	if err != nil {
		return errUnavailable()
	}
	return nil
}

// StartReaper closes expired or abandoned sessions until ctx ends.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reap(ctx)
		}
	}
}

// ReapOnce runs one reaper pass; exported for tests and graceful shutdown checks.
func (s *Service) ReapOnce(ctx context.Context) {
	s.reap(ctx)
}

func (s *Service) reap(ctx context.Context) {
	now := s.now()
	// Expired sessions are closed first; frames are dropped because nobody will read them.
	s.closeAbandoned(ctx, "expired",
		`state IN ('queued', 'claimed') AND expires_at <= $3`, now, now)
	// A claimed session whose Daemon stopped polling is abandoned: no process will report an exit.
	s.closeAbandoned(ctx, "daemon_lost",
		`state = 'claimed' AND machine_id IS NOT NULL AND coalesce(last_seen_at, claimed_at, created_at) < $3`,
		now, now.Add(-s.opts.DaemonSilence))
	// A control-plane pod session that stopped updating heartbeats is abandoned (for example after a crash).
	s.closeAbandoned(ctx, "pod_exec_lost",
		`state = 'claimed' AND machine_id IS NULL AND coalesce(last_seen_at, claimed_at, created_at) < $3`,
		now, now.Add(-s.opts.DaemonSilence))
	// A claimed session whose gateway stopped reading has nobody to show output to.
	s.closeAbandoned(ctx, "client_lost",
		`state = 'claimed' AND coalesce(reader_seen_at, claimed_at, created_at) < $3`,
		now, now.Add(-s.opts.ReaderSilence))
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM shell_frames
		WHERE session_id IN (
			SELECT id FROM shell_sessions WHERE state = 'closed' AND closed_at < $1
		)`, now.Add(-time.Hour)); err != nil {
		s.opts.Logger.Warn("shell_reaper_failed", "stage", "frames", "error", err.Error())
	}
}

// closeAbandoned closes sessions matching condition and writes one close audit per session, so an
// abnormal ending (expiry, lost Daemon, lost gateway) is as traceable as a normal exit.
func (s *Service) closeAbandoned(ctx context.Context, reason, condition string, now, cutoff time.Time) {
	rows, err := s.pool.Query(ctx, `
		UPDATE shell_sessions
		SET state = 'closed', close_reason = $1, command = '', closed_at = $2, version = version + 1
		WHERE `+condition+`
		RETURNING id`, reason, now, cutoff)
	if err != nil {
		s.opts.Logger.Warn("shell_reaper_failed", "stage", reason, "error", err.Error())
		return
	}
	ids := make([]string, 0, 4)
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			rows.Close()
			s.opts.Logger.Warn("shell_reaper_failed", "stage", reason, "error", scanErr.Error())
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		s.opts.Logger.Warn("shell_reaper_failed", "stage", reason, "error", err.Error())
		return
	}
	for _, id := range ids {
		s.publishBoth(id)
		if _, err := s.pool.Exec(ctx, `DELETE FROM shell_frames WHERE session_id = $1`, id); err != nil {
			s.opts.Logger.Warn("shell_reaper_failed", "stage", "frames", "session_id", id, "error", err.Error())
		}
		if err := s.writeCloseAudit(ctx, s.pool, id, reason, nil, ""); err != nil {
			s.opts.Logger.Warn("shell_reaper_audit_failed", "session_id", id, "error", err.Error())
		}
	}
}

func (s *Service) now() time.Time { return s.opts.Now().UTC() }

// sessionColumns is the shared projection for session scans; the order must match scanSession callers.
const sessionColumns = `id, workspace_id, created_by, actor_kind, actor_id, target_kind, coalesce(machine_id::text, ''),
	coalesce(cluster_id::text, ''), coalesce(namespace, ''), coalesce(pod_name, ''), coalesce(container, ''),
	command, term, tty, cols, rows, state, coalesce(close_reason, ''), exit_code, coalesce(error_code, ''),
	coalesce(error_detail, ''), created_at, claimed_at, closed_at, expires_at`

// sessionColumnsAliased qualifies the projection for the claim UPDATE, where the target table and
// the queued subquery both expose an id column.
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
