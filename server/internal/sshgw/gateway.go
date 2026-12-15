// Package sshgw exposes interactive terminal sessions over the SSH protocol.
//
// The gateway is the platform side of "ssh into a machine or a pod": `podgents ssh` runs the SSH
// client inside an authenticated WebSocket on the platform's HTTPS endpoint and pins the derived
// host key. Authentication happens per connection and authorization is re-checked for every
// channel, so revoking a session or a grant affects the next terminal without restarting the
// gateway.
package sshgw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/shell"
)

// Broker is the session transport the gateway drives; *shell.Service implements it.
type Broker interface {
	ResolveTarget(ctx context.Context, workspaceIDs []string, raw string) (shell.Target, error)
	Create(ctx context.Context, in shell.CreateInput) (shell.Session, error)
	Get(ctx context.Context, sessionID string) (shell.Session, error)
	AppendInput(ctx context.Context, sessionID string, frames []shell.InputFrame) (shell.OutputAck, error)
	ReadOutput(ctx context.Context, sessionID string, after int64) (shell.OutputBatch, error)
	AckOutput(ctx context.Context, sessionID string, upto int64) error
	TouchReader(ctx context.Context, sessionID string) error
	Close(ctx context.Context, sessionID, reason string) error
}

// OutputWaiter is optionally implemented by Broker to block for output frames via signals
// instead of polling at a fixed interval.
type OutputWaiter interface {
	WaitOutput(ctx context.Context, sessionID string, after int64, wait time.Duration) (shell.OutputBatch, error)
}

// Access authenticates a platform token and authorizes one resolved target. The control-plane
// HTTP layer implements it so SSH sessions follow the same permission points as HTTP requests.
type Access interface {
	AuthenticateSSH(ctx context.Context, token string) (auth.Principal, error)
	AuthorizeSSH(ctx context.Context, principal auth.Principal, target shell.Target) error
}

// AgentSessionRecorder is optionally implemented by Access to audit agent-initiated SSH and pod-exec sessions.
type AgentSessionRecorder interface {
	RecordAgentSSH(ctx context.Context, principal auth.Principal, target shell.Target, sessionID, command, remote, outcome string, statusCode int, err error)
}

// Options are gateway runtime limits.
type Options struct {
	Logger *slog.Logger
	// ClaimTimeout is how long a channel waits for the target Daemon to claim the session.
	ClaimTimeout time.Duration
	// OutputPollInterval is the frame read cadence; terminal traffic is small and local.
	OutputPollInterval time.Duration
	// HandshakeTimeout bounds the SSH handshake of one connection.
	HandshakeTimeout time.Duration
}

// Server serves SSH over a WebSocket byte stream and bridges session channels to shell sessions.
type Server struct {
	broker   Broker
	access   Access
	signer   ssh.Signer
	logger   *slog.Logger
	opts     Options
	upgrader websocket.Upgrader
	mu       sync.Mutex
	active   map[*websocket.Conn]struct{}
}

// New constructs a gateway. A nil signer or broker fails closed when serving.
func New(broker Broker, access Access, signer ssh.Signer, opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.ClaimTimeout <= 0 {
		opts.ClaimTimeout = 45 * time.Second
	}
	if opts.OutputPollInterval <= 0 {
		opts.OutputPollInterval = 20 * time.Millisecond
	}
	if opts.HandshakeTimeout <= 0 {
		opts.HandshakeTimeout = 30 * time.Second
	}
	return &Server{
		broker: broker, access: access, signer: signer, logger: opts.Logger, opts: opts,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  32 << 10,
			WriteBufferSize: 32 << 10,
		},
		active: map[*websocket.Conn]struct{}{},
	}
}

// serverConfig builds the SSH handshake rules for one connection. The password is the platform
// token; the username carries the target and is resolved when a channel starts.
func (s *Server) serverConfig(ctx context.Context) *ssh.ServerConfig {
	config := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-PodGents",
		MaxAuthTries:  6,
		PasswordCallback: func(metadata ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if strings.TrimSpace(metadata.User()) == "" {
				return nil, errors.New("username is required")
			}
			principal, err := s.access.AuthenticateSSH(ctx, string(password))
			if err != nil {
				// The reason stays in the server log only; the client sees a generic failure.
				s.logger.Info("ssh_auth_rejected", "remote", metadata.RemoteAddr().String(), "reason", describe(err))
				return nil, errors.New("authentication failed")
			}
			return &ssh.Permissions{Extensions: map[string]string{
				"podgents.token": string(password),
				"podgents.user":  principal.UserID,
			}}, nil
		},
	}
	config.AddHostKey(s.signer)
	return config
}

// ServeWebSocket runs the SSH transport inside one upgraded WebSocket. The HTTP caller must
// authenticate the platform token before upgrading; the SSH handshake still verifies it again.
func (s *Server) ServeWebSocket(writer http.ResponseWriter, request *http.Request) {
	if s == nil || s.broker == nil || s.access == nil || s.signer == nil {
		http.Error(writer, "ssh gateway is not configured", http.StatusServiceUnavailable)
		return
	}
	connection, err := s.upgrader.Upgrade(writer, request, nil)
	if err != nil {
		// Upgrade already wrote the HTTP error.
		return
	}
	s.track(connection)
	defer s.untrack(connection)
	stream := newWebSocketStream(connection)
	s.handleConn(request.Context(), stream)
}

// CloseConnections closes active WebSocket terminals; the platform calls it while shutting down
// so remote shells stop immediately instead of waiting for the session reaper.
func (s *Server) CloseConnections() {
	if s == nil {
		return
	}
	s.mu.Lock()
	connections := make([]*websocket.Conn, 0, len(s.active))
	for connection := range s.active {
		connections = append(connections, connection)
	}
	s.mu.Unlock()
	for _, connection := range connections {
		_ = connection.Close()
	}
}

func (s *Server) track(connection *websocket.Conn) {
	if s.active == nil {
		s.active = map[*websocket.Conn]struct{}{}
	}
	s.mu.Lock()
	s.active[connection] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrack(connection *websocket.Conn) {
	s.mu.Lock()
	delete(s.active, connection)
	s.mu.Unlock()
}

func (s *Server) handleConn(ctx context.Context, raw net.Conn) {
	if s.broker == nil || s.access == nil || s.signer == nil {
		_ = raw.Close()
		return
	}
	defer func() { _ = raw.Close() }()
	if tcp, ok := raw.(*net.TCPConn); ok {
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetKeepAlivePeriod(30 * time.Second)
	}
	_ = raw.SetDeadline(time.Now().Add(s.opts.HandshakeTimeout))
	connection, channels, requests, err := ssh.NewServerConn(raw, s.serverConfig(ctx))
	if err != nil {
		s.logger.Info("ssh_handshake_failed", "remote", raw.RemoteAddr().String(), "error", err.Error())
		return
	}
	_ = raw.SetDeadline(time.Time{})
	defer func() { _ = connection.Close() }()
	go ssh.DiscardRequests(requests)
	// SSH transports do not detect a silently dead peer on their own; a reply-less keepalive
	// closes the connection so the terminal session is not left running for hours.
	keepaliveDone := make(chan struct{})
	defer close(keepaliveDone)
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-keepaliveDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, _, keepaliveErr := connection.SendRequest("keepalive@podgents", true, nil); keepaliveErr != nil {
					_ = connection.Close()
					return
				}
			}
		}
	}()

	token := ""
	if permissions := connection.Permissions; permissions != nil {
		token = permissions.Extensions["podgents.token"]
	}
	username := connection.User()
	remote := raw.RemoteAddr().String()
	for newChannel := range channels {
		go s.handleChannel(ctx, newChannel, username, token, remote)
	}
}

type startRequest struct {
	command string
	tty     bool
	term    string
	cols    int
	rows    int
}

func (s *Server) handleChannel(ctx context.Context, newChannel ssh.NewChannel, username, token, remote string) {
	if newChannel.ChannelType() != "session" {
		_ = newChannel.Reject(ssh.UnknownChannelType, "only session channels are supported")
		return
	}
	channel, requests, err := newChannel.Accept()
	if err != nil {
		return
	}
	defer func() { _ = channel.Close() }()

	start := make(chan startRequest, 1)
	// A single slot keeps only the newest size: terminal resizes can burst, and the final size
	// matters more than intermediate ones.
	resizes := make(chan startRequest, 1)
	closed := make(chan struct{})
	started := false
	state := startRequest{term: "xterm-256color"}
	// The request pump stays alive for the whole channel: window changes arrive after the shell starts.
	go func() {
		defer close(closed)
		for request := range requests {
			switch request.Type {
			case "pty-req":
				if started {
					request.Reply(false, nil)
					continue
				}
				var payload struct {
					Term   string
					Cols   uint32
					Rows   uint32
					Width  uint32
					Height uint32
					Modes  string
				}
				if err := ssh.Unmarshal(request.Payload, &payload); err != nil {
					request.Reply(false, nil)
					continue
				}
				state.tty = true
				state.term = payload.Term
				if state.term == "" {
					state.term = "xterm-256color"
				}
				state.cols = int(payload.Cols)
				state.rows = int(payload.Rows)
				request.Reply(true, nil)
			case "window-change":
				var payload struct {
					Cols   uint32
					Rows   uint32
					Width  uint32
					Height uint32
				}
				if err := ssh.Unmarshal(request.Payload, &payload); err != nil {
					request.Reply(false, nil)
					continue
				}
				state.cols = int(payload.Cols)
				state.rows = int(payload.Rows)
				if started {
					latest := startRequest{cols: state.cols, rows: state.rows}
					select {
					case resizes <- latest:
					default:
						// Replace the pending size so the client never ends on a stale width.
						select {
						case <-resizes:
						default:
						}
						select {
						case resizes <- latest:
						default:
						}
					}
				}
				request.Reply(true, nil)
			case "shell":
				if started {
					request.Reply(false, nil)
					continue
				}
				started = true
				start <- startRequest{tty: state.tty, term: state.term, cols: state.cols, rows: state.rows}
				request.Reply(true, nil)
			case "exec":
				if started {
					request.Reply(false, nil)
					continue
				}
				var payload struct{ Command string }
				if err := ssh.Unmarshal(request.Payload, &payload); err != nil || strings.TrimSpace(payload.Command) == "" {
					request.Reply(false, nil)
					continue
				}
				started = true
				start <- startRequest{
					command: payload.Command, tty: state.tty, term: state.term,
					cols: state.cols, rows: state.rows,
				}
				request.Reply(true, nil)
			default:
				request.Reply(false, nil)
			}
		}
	}()

	var request startRequest
	select {
	case request = <-start:
	case <-closed:
		// The client hung up before starting a shell; nothing to create.
		return
	case <-ctx.Done():
		return
	}
	session := s.openSession(ctx, channel, username, token, remote, request)
	if session == nil {
		return
	}
	s.bridge(ctx, channel, *session, request, resizes)
}

// openSession creates the session and waits for the Daemon to claim it. A session that is
// already closed is still returned: short commands finish before the first poll, and the bridge
// streams their buffered output and exit status instead of the caller losing both.
func (s *Server) openSession(ctx context.Context, channel ssh.Channel, username, token, remote string, request startRequest) *shell.Session {
	principal, err := s.access.AuthenticateSSH(ctx, token)
	if err != nil {
		_, _ = fmt.Fprintf(channel.Stderr(), "podgents: authentication expired, reconnect and retry\r\n")
		sendExit(channel, 1)
		return nil
	}
	target, err := s.broker.ResolveTarget(ctx, workspaceIDs(principal), username)
	if err != nil {
		_, _ = fmt.Fprintf(channel.Stderr(), "podgents: %s\r\n", describe(err))
		sendExit(channel, 1)
		return nil
	}
	if err := s.access.AuthorizeSSH(ctx, principal, target); err != nil {
		s.recordAgentSSH(ctx, principal, target, "", request.command, remote, "denied", http.StatusForbidden, err)
		_, _ = fmt.Fprintf(channel.Stderr(), "podgents: permission denied: %s\r\n", describe(err))
		sendExit(channel, 1)
		return nil
	}
	actorKind, actorID := "user", principal.UserID
	if principal.Run != nil {
		actorKind, actorID = "agent", principal.Run.AgentID
	}
	session, err := s.broker.Create(ctx, shell.CreateInput{
		Target: target, Command: request.command, Term: request.term,
		TTY: request.tty, Cols: request.cols, Rows: request.rows,
		CreatedBy: principal.UserID, ActorKind: actorKind, ActorID: actorID,
		ClientAddr: remote,
	})
	if err != nil {
		s.recordAgentSSH(ctx, principal, target, "", request.command, remote, "failed", http.StatusInternalServerError, err)
		_, _ = fmt.Fprintf(channel.Stderr(), "podgents: %s\r\n", describe(err))
		sendExit(channel, 1)
		return nil
	}
	s.recordAgentSSH(ctx, principal, target, session.ID, request.command, remote, "succeeded", http.StatusOK, nil)
	s.logger.Info("ssh_session_opened", "session_id", session.ID, "workspace_id", session.WorkspaceID,
		"actor_kind", actorKind, "target_kind", session.Target.Kind, "remote", remote)

	deadline := time.Now().Add(s.opts.ClaimTimeout)
	for {
		current, err := s.broker.Get(ctx, session.ID)
		if err != nil {
			_ = s.broker.Close(ctx, session.ID, "lookup_failed")
			_, _ = fmt.Fprintf(channel.Stderr(), "podgents: %s\r\n", describe(err))
			sendExit(channel, 1)
			return nil
		}
		if current.State == "claimed" {
			return &current
		}
		if current.State == "closed" {
			return &current
		}
		if time.Now().After(deadline) {
			_ = s.broker.Close(ctx, session.ID, "claim_timeout")
			_, _ = fmt.Fprintf(channel.Stderr(), "podgents: the machine did not pick up the session; check that its Daemon is running\r\n")
			sendExit(channel, 1)
			return nil
		}
		select {
		case <-ctx.Done():
			_ = s.broker.Close(ctx, session.ID, "client_closed")
			return nil
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// bridge streams one terminal until the remote process exits or the client goes away.
func (s *Server) bridge(ctx context.Context, channel ssh.Channel, session shell.Session, request startRequest, resizes <-chan startRequest) {
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Only a broken channel means the client is gone; a plain EOF is half-close and the
	// command may still be producing output.
	clientGone := make(chan struct{})
	go func() {
		buffer := make([]byte, 4096)
		for {
			count, err := channel.Read(buffer)
			if count > 0 {
				s.appendInput(sessionCtx, session.ID, shell.InputFrame{Stream: "stdin", Payload: append([]byte(nil), buffer[:count]...)})
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					s.appendInput(sessionCtx, session.ID, shell.InputFrame{Stream: "eof"})
				} else {
					close(clientGone)
				}
				return
			}
		}
	}()
	go func() {
		last := startRequest{cols: request.cols, rows: request.rows}
		for {
			select {
			case <-sessionCtx.Done():
				return
			case size := <-resizes:
				if size.cols == last.cols && size.rows == last.rows {
					continue
				}
				last = size
				payload, _ := json.Marshal(map[string]int{"cols": size.cols, "rows": size.rows})
				s.appendInput(sessionCtx, session.ID, shell.InputFrame{Stream: "resize", Payload: payload})
			}
		}
	}()

	exitCode := 0
	sessionEnded := false
	sessionDone := make(chan struct{})
	go func() {
		defer close(sessionDone)
		exitCode, sessionEnded = s.streamOutput(sessionCtx, channel, session.ID)
	}()

	select {
	case <-ctx.Done():
		_ = s.broker.Close(context.Background(), session.ID, "client_closed")
		return
	case <-clientGone:
		// The client closed the channel without waiting for the exit status (terminal window
		// closed, network drop); stop the remote process instead of leaving it running.
		_ = s.broker.Close(context.Background(), session.ID, "client_closed")
		cancel()
		return
	case <-sessionDone:
	}
	if !sessionEnded {
		// The channel ended before the remote shell did (client dropped while the shell was
		// silently running); close the session so the Daemon terminates the process.
		_ = s.broker.Close(context.Background(), session.ID, "client_closed")
	}
	sendExit(channel, exitCode)
	s.logger.Info("ssh_session_closed", "session_id", session.ID, "exit_code", exitCode)
}

// streamOutput writes frames to the channel until the session closes. It returns the process
// exit status, or 1 when the session ended without one (daemon lost, expiry).
func (s *Server) streamOutput(ctx context.Context, channel ssh.Channel, sessionID string) (int, bool) {
	var after int64
	var exitCode *int
	lastTouch := time.Time{}
	waiter, hasWaiter := s.broker.(OutputWaiter)
	for {
		if time.Since(lastTouch) >= 10*time.Second {
			_ = s.broker.TouchReader(ctx, sessionID)
			lastTouch = time.Now()
		}
		var (
			batch shell.OutputBatch
			err   error
		)
		if hasWaiter {
			batch, err = waiter.WaitOutput(ctx, sessionID, after, 10*time.Second)
		} else {
			batch, err = s.broker.ReadOutput(ctx, sessionID, after)
		}
		if err != nil {
			return 1, false
		}
		for _, frame := range batch.Frames {
			var target io.Writer = channel
			if frame.Stream == "stderr" {
				target = channel.Stderr()
			}
			if _, writeErr := target.Write(frame.Payload); writeErr != nil {
				return 1, false
			}
			after = frame.Seq
		}
		if len(batch.Frames) > 0 {
			_ = s.broker.AckOutput(ctx, sessionID, after)
		}
		switch batch.State {
		case "closed":
			if batch.ExitCode != nil {
				exitCode = batch.ExitCode
			}
			if len(batch.Frames) == 0 {
				// A session can end without a process exit (launch failure, expiry, missing kubectl):
				// surface the Daemon's stable reason instead of only a generic status 1.
				reason := batch.ErrorCode
				if reason != "" && batch.ErrorDetail != "" {
					reason += ": " + batch.ErrorDetail
				}
				if reason == "" && exitCode == nil {
					reason = batch.CloseReason
				}
				if reason != "" {
					_, _ = fmt.Fprintf(channel.Stderr(), "podgents: %s\r\n", reason)
				}
				if exitCode != nil {
					return *exitCode, true
				}
				return 1, true
			}
		default:
			if hasWaiter {
				if ctx.Err() != nil {
					return 1, false
				}
				continue
			}
			pause := s.opts.OutputPollInterval
			if len(batch.Frames) > 0 {
				pause = time.Millisecond
			}
			select {
			case <-ctx.Done():
				return 1, false
			case <-time.After(pause):
			}
		}
	}
}

func (s *Server) recordAgentSSH(ctx context.Context, principal auth.Principal, target shell.Target, sessionID, command, remote, outcome string, statusCode int, err error) {
	if principal.Run == nil {
		return
	}
	recorder, ok := s.access.(AgentSessionRecorder)
	if !ok {
		return
	}
	recorder.RecordAgentSSH(ctx, principal, target, sessionID, command, remote, outcome, statusCode, err)
}

// appendInput writes one frame, waiting for backlog instead of dropping terminal input.
func (s *Server) appendInput(ctx context.Context, sessionID string, frame shell.InputFrame) {
	for {
		ack, err := s.broker.AppendInput(ctx, sessionID, []shell.InputFrame{frame})
		if err != nil || ack.Accepted || ack.State == "closed" {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Millisecond):
		}
	}
}

func sendExit(channel ssh.Channel, code int) {
	if code < 0 || code > 255 {
		code = 1
	}
	_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: uint32(code)}))
	_ = channel.CloseWrite()
}

func workspaceIDs(principal auth.Principal) []string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(principal.Memberships))
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID != "" && !seen[membership.WorkspaceID] {
			seen[membership.WorkspaceID] = true
			ids = append(ids, membership.WorkspaceID)
		}
	}
	if principal.Run != nil && !seen[principal.Run.WorkspaceID] {
		ids = append(ids, principal.Run.WorkspaceID)
	}
	return ids
}

// describe turns a contract error into one line without secrets; unexpected errors keep their message.
func describe(err error) string {
	var contractErr v1.APIError
	if errors.As(err, &contractErr) {
		reason, _ := contractErr.Details["reason"].(string)
		detail, _ := contractErr.Details["detail"].(string)
		message := string(contractErr.Code)
		if reason != "" {
			message += ": " + reason
		}
		if detail != "" {
			message += " (" + detail + ")"
		}
		return message
	}
	return err.Error()
}
