// Package sshgw exposes interactive terminal sessions over the SSH protocol.
//
// Clients run SSH inside an authenticated WebSocket on the platform's HTTPS endpoint and pin
// the derived host key. Authentication runs per connection and authorization is re-checked on
// every channel so revoking a session or grant takes effect immediately.
package sshgw

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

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

// Access authenticates a platform token and authorizes one resolved target.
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
	// OutputPollInterval is the frame read cadence when Broker does not implement OutputWaiter.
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

// serverConfig builds the SSH handshake rules for one connection.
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

// ServeWebSocket runs the SSH transport inside one upgraded WebSocket.
func (s *Server) ServeWebSocket(writer http.ResponseWriter, request *http.Request) {
	if s == nil || s.broker == nil || s.access == nil || s.signer == nil {
		http.Error(writer, "ssh gateway is not configured", http.StatusServiceUnavailable)
		return
	}
	connection, err := s.upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	s.track(connection)
	defer s.untrack(connection)
	s.handleConn(request.Context(), newWebSocketStream(connection))
}

// CloseConnections closes active WebSocket terminals during graceful shutdown.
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
	s.mu.Lock()
	if s.active == nil {
		s.active = map[*websocket.Conn]struct{}{}
	}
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

	// Send periodic keepalives so silently dropped clients terminate promptly.
	keepaliveDone := make(chan struct{})
	defer close(keepaliveDone)
	go runKeepalive(ctx, connection, keepaliveDone)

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

func runKeepalive(ctx context.Context, connection *ssh.ServerConn, done <-chan struct{}) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, _, err := connection.SendRequest("keepalive@podgents", true, nil); err != nil {
				_ = connection.Close()
				return
			}
		}
	}
}
