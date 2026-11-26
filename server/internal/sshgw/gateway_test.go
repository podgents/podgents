package sshgw

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/shell"
)

func TestGatewayInteractiveSession(t *testing.T) {
	broker := newFakeBroker()
	harness := startGateway(t, broker, &fakeAccess{})
	defer harness.stop()

	client := harness.dial(t, "machine/box", "good")
	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if err := session.RequestPty("xterm-256color", 40, 120, ssh.TerminalModes{}); err != nil {
		t.Fatalf("pty: %v", err)
	}
	stdout := &syncBuffer{}
	session.Stdout = stdout
	session.Stderr = stdout
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatalf("stdin: %v", err)
	}
	if err := session.Shell(); err != nil {
		t.Fatalf("shell: %v", err)
	}
	if _, err := io.WriteString(stdin, "echo hi\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	waitFor(t, func() bool { return strings.Contains(stdout.String(), "echo hi") })
	for _, size := range [][2]int{{100, 30}, {110, 40}, {120, 50}} {
		_ = session.WindowChange(size[1], size[0])
	}
	waitFor(t, func() bool { return broker.lastResize() == `{"cols":120,"rows":50}` })

	if _, err := io.WriteString(stdin, "exit\n"); err != nil {
		t.Fatalf("write exit: %v", err)
	}
	if err := session.Wait(); err != nil {
		t.Fatalf("wait: %v", err)
	}
	waitFor(t, func() bool { return strings.Contains(stdout.String(), "bye") })
	if broker.closedReason() != "exited" {
		t.Fatalf("close reason = %q", broker.closedReason())
	}
}

// A command can finish before the gateway's first claim poll; its output and exit status must
// still reach the client instead of collapsing into "session could not start".
func TestGatewayExecFinishingBeforeClaim(t *testing.T) {
	broker := newFakeBroker()
	broker.closeOnCreate = true
	harness := startGateway(t, broker, &fakeAccess{})
	defer harness.stop()

	client := harness.dial(t, "machine/box", "good")
	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	stdout := &syncBuffer{}
	session.Stdout = stdout
	err = session.Run("echo done")
	var exitErr *ssh.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 7 {
		t.Fatalf("run error = %v", err)
	}
	if !strings.Contains(stdout.String(), "done") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

// A session that ends without a process exit reports why instead of a bare status 1.
func TestGatewayReportsCloseReason(t *testing.T) {
	broker := newFakeBroker()
	broker.closeReasonOnly = "expired"
	harness := startGateway(t, broker, &fakeAccess{})
	defer harness.stop()

	client := harness.dial(t, "machine/box", "good")
	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	stderr := &syncBuffer{}
	session.Stderr = stderr
	session.Stdout = &syncBuffer{}
	err = session.Run("sleep 1")
	var exitErr *ssh.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("run error = %v", err)
	}
	if !strings.Contains(stderr.String(), "expired") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestGatewayExecExitStatus(t *testing.T) {
	broker := newFakeBroker()
	harness := startGateway(t, broker, &fakeAccess{})
	defer harness.stop()

	client := harness.dial(t, "machine/box", "good")
	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	stdout := &syncBuffer{}
	session.Stdout = stdout
	err = session.Run("false")
	var exitErr *ssh.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 7 {
		t.Fatalf("run error = %v", err)
	}
	if !strings.Contains(stdout.String(), "done") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestGatewaySurfacesSessionError(t *testing.T) {
	broker := newFakeBroker()
	harness := startGateway(t, broker, &fakeAccess{})
	defer harness.stop()

	client := harness.dial(t, "machine/box", "good")
	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	stderr := &syncBuffer{}
	session.Stderr = stderr
	session.Stdout = &syncBuffer{}
	err = session.Run("fail")
	var exitErr *ssh.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("run error = %v", err)
	}
	if !strings.Contains(stderr.String(), "start_failed: no shell") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestGatewayCloseConnections(t *testing.T) {
	harness := startGateway(t, newFakeBroker(), &fakeAccess{})
	defer harness.stop()
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	connection, _, err := dialer.Dial("ws"+strings.TrimPrefix(harness.url, "http"), nil)
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer func() { _ = connection.Close() }()
	deadline := time.Now().Add(2 * time.Second)
	for harness.activeCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if harness.activeCount() == 0 {
		t.Fatal("the gateway did not track the WebSocket connection")
	}
	harness.gateway.CloseConnections()
	_ = connection.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		_, _, err := connection.ReadMessage()
		if err == nil {
			// The SSH version banner can arrive before the close frame; keep reading.
			continue
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatal("the WebSocket was not closed on shutdown")
		}
		return
	}
}

func TestGatewayRejectsWrongPassword(t *testing.T) {
	broker := newFakeBroker()
	harness := startGateway(t, broker, &fakeAccess{})
	defer harness.stop()
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	connection, _, err := dialer.Dial("ws"+strings.TrimPrefix(harness.url, "http"), nil)
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	stream := newWebSocketStream(connection)
	defer func() { _ = stream.Close() }()
	if clientConn, _, _, err := ssh.NewClientConn(stream, "ws", harness.clientConfig("machine/box", "wrong")); err == nil {
		_ = clientConn.Close()
		t.Fatal("wrong password must not authenticate")
	}
}

func TestGatewayPermissionDeniedBeforeSession(t *testing.T) {
	broker := newFakeBroker()
	harness := startGateway(t, broker, &fakeAccess{deny: true})
	defer harness.stop()
	client := harness.dial(t, "machine/box", "good")
	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	stderr := &syncBuffer{}
	session.Stderr = stderr
	session.Stdout = &syncBuffer{}
	session.Stdin = strings.NewReader("")
	err = session.Run("true")
	var exitErr *ssh.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("run error = %v", err)
	}
	if !strings.Contains(stderr.String(), "permission denied") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if broker.createdCount() != 0 {
		t.Fatal("a denied target must not create a session")
	}
}

type gatewayHarness struct {
	url     string
	signer  ssh.Signer
	gateway *Server
	stop    func()
}

func (h *gatewayHarness) activeCount() int {
	h.gateway.mu.Lock()
	defer h.gateway.mu.Unlock()
	return len(h.gateway.active)
}

func startGateway(t *testing.T, broker *fakeBroker, access *fakeAccess) *gatewayHarness {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	_ = public
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	gateway := New(broker, access, signer, Options{ClaimTimeout: 2 * time.Second, OutputPollInterval: 2 * time.Millisecond})
	server := httptest.NewServer(http.HandlerFunc(gateway.ServeWebSocket))
	return &gatewayHarness{url: server.URL, signer: signer, gateway: gateway, stop: server.Close}
}

func (h *gatewayHarness) clientConfig(user, password string) *ssh.ClientConfig {
	return &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.FixedHostKey(h.signer.PublicKey()),
		Timeout:         2 * time.Second,
	}
}

func (h *gatewayHarness) dial(t *testing.T, user, password string) *ssh.Client {
	t.Helper()
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	connection, _, err := dialer.Dial("ws"+strings.TrimPrefix(h.url, "http"), nil)
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	stream := newWebSocketStream(connection)
	clientConn, channels, requests, err := ssh.NewClientConn(stream, "ws", h.clientConfig(user, password))
	if err != nil {
		_ = stream.Close()
		t.Fatalf("ssh over websocket: %v", err)
	}
	client := ssh.NewClient(clientConn, channels, requests)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

type fakeAccess struct {
	deny bool
}

func (a *fakeAccess) AuthenticateSSH(_ context.Context, token string) (auth.Principal, error) {
	if token != "good" {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	return auth.Principal{
		UserID:      "user-1",
		DisplayName: "User",
		Memberships: []auth.Membership{{WorkspaceID: "ws", Role: "admin"}},
	}, nil
}

func (a *fakeAccess) AuthorizeSSH(_ context.Context, _ auth.Principal, _ shell.Target) error {
	if a.deny {
		return errors.New("forbidden: test denial")
	}
	return nil
}

type fakeBroker struct {
	mu            sync.Mutex
	state         string
	reason        string
	exitCode      *int
	frames        []shell.Frame
	seq           int64
	resize        string
	created       int
	command       string
	errorCode     string
	errorDetail   string
	readerTouched bool
	// closeOnCreate finishes the session before the first claim poll, like a command that exits at once.
	closeOnCreate bool
	// closeReasonOnly ends the session without a process exit, like an expiry or a lost Daemon.
	closeReasonOnly string
}

func newFakeBroker() *fakeBroker {
	return &fakeBroker{state: "queued"}
}

func (b *fakeBroker) ResolveTarget(_ context.Context, _ []string, raw string) (shell.Target, error) {
	return shell.Target{Kind: shell.KindMachine, WorkspaceID: "ws", MachineID: "machine-1", MachineName: raw}, nil
}

func (b *fakeBroker) Create(_ context.Context, in shell.CreateInput) (shell.Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.created++
	b.state = "claimed"
	b.command = in.Command
	if b.closeOnCreate {
		b.appendLocked("stdout", []byte("done"))
		b.closeLocked("exited", 7)
	}
	if b.closeReasonOnly != "" {
		b.state = "closed"
		b.reason = b.closeReasonOnly
		b.exitCode = nil
	}
	session := shell.Session{
		ID: "session-1", WorkspaceID: "ws", Target: in.Target, Command: in.Command,
		TTY: in.TTY, Cols: in.Cols, Rows: in.Rows, State: "queued",
	}
	return session, nil
}

func (b *fakeBroker) Get(_ context.Context, _ string) (shell.Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	session := shell.Session{ID: "session-1", WorkspaceID: "ws", State: b.state, CloseReason: b.reason}
	return session, nil
}

func (b *fakeBroker) AppendInput(_ context.Context, _ string, frames []shell.InputFrame) (shell.OutputAck, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, frame := range frames {
		switch frame.Stream {
		case "stdin":
			if string(frame.Payload) == "exit\n" {
				b.appendLocked("stdout", []byte("bye"))
				b.closeLocked("exited", 0)
				continue
			}
			b.appendLocked("stdout", frame.Payload)
		case "resize":
			b.resize = string(frame.Payload)
		}
	}
	return shell.OutputAck{Accepted: true, State: b.state}, nil
}

func (b *fakeBroker) ReadOutput(_ context.Context, _ string, after int64) (shell.OutputBatch, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.command != "" && b.state != "closed" && after == 0 {
		if b.command == "fail" {
			b.errorCode = "start_failed"
			b.errorDetail = "no shell"
			b.closeLocked("exited", 1)
		} else {
			b.appendLocked("stdout", []byte("done"))
			b.closeLocked("exited", 7)
		}
	}
	batch := shell.OutputBatch{
		State: b.state, CloseReason: b.reason, ExitCode: b.exitCode,
		ErrorCode: b.errorCode, ErrorDetail: b.errorDetail,
	}
	for _, frame := range b.frames {
		if frame.Seq > after {
			batch.Frames = append(batch.Frames, frame)
		}
	}
	return batch, nil
}

func (b *fakeBroker) AckOutput(_ context.Context, _ string, _ int64) error { return nil }

func (b *fakeBroker) TouchReader(_ context.Context, _ string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.readerTouched = true
	return nil
}

func (b *fakeBroker) Close(_ context.Context, _ string, reason string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeLocked(reason, 1)
	return nil
}

func (b *fakeBroker) appendLocked(stream string, payload []byte) {
	b.seq++
	b.frames = append(b.frames, shell.Frame{Seq: b.seq, Stream: stream, Payload: payload})
}

func (b *fakeBroker) closeLocked(reason string, code int) {
	b.state = "closed"
	b.reason = reason
	b.exitCode = &code
}

func (b *fakeBroker) lastResize() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.resize
}

func (b *fakeBroker) closedReason() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reason
}

func (b *fakeBroker) createdCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.created
}

type syncBuffer struct {
	mu      sync.Mutex
	builder strings.Builder
}

func (b *syncBuffer) Write(payload []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builder.Write(payload)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builder.String()
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition was not met before the deadline")
}
