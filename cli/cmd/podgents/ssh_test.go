package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestSSHTargetNormalization(t *testing.T) {
	cases := []struct {
		raw       string
		container string
		want      string
		wantError bool
	}{
		{raw: "build-01", want: "workspace/ws-1/machine/build-01"},
		{raw: "machine/build-01", want: "workspace/ws-1/machine/build-01"},
		{raw: "pod/prod/apps/api", container: "web", want: "workspace/ws-1/pod/prod/apps/api:web"},
		{raw: "pod/prod/apps/api:web", want: "workspace/ws-1/pod/prod/apps/api:web"},
		{raw: "workspace/other/machine/x", want: "workspace/other/machine/x"},
		{raw: "build-01", container: "web", wantError: true},
		{raw: "", wantError: true},
	}
	for _, item := range cases {
		got, err := sshTarget("ws-1", item.raw, item.container)
		if item.wantError {
			if err == nil {
				t.Fatalf("%q: expected an error", item.raw)
			}
			continue
		}
		if err != nil || got != item.want {
			t.Fatalf("%q: got %q, %v; want %q", item.raw, got, err, item.want)
		}
	}
}

func TestShellWebSocketURL(t *testing.T) {
	cases := []struct {
		server string
		want   string
	}{
		{server: "https://podgents.example.test", want: "wss://podgents.example.test/api/v1/shell/ssh"},
		{server: "http://127.0.0.1:8080", want: "ws://127.0.0.1:8080/api/v1/shell/ssh"},
		{server: "https://podgents.example.test/prefix/", want: "wss://podgents.example.test/prefix/api/v1/shell/ssh"},
	}
	for _, item := range cases {
		got, err := shellWebSocketURL(item.server, "/api/v1/shell/ssh")
		if err != nil || got != item.want {
			t.Fatalf("%q: got %q, %v; want %q", item.server, got, err, item.want)
		}
	}
	if _, err := shellWebSocketURL("ftp://example.test", "/api/v1/shell/ssh"); err == nil {
		t.Fatal("non-http control-plane URL must be rejected")
	}
}

// TestSSHCommandThroughGateway runs the real client path over WebSocket: gateway metadata ->
// pinned host key -> password auth -> exec -> remote exit status.
func TestSSHCommandThroughGateway(t *testing.T) {
	state := startFakeSSHGateway(t)
	defer state.stop()
	configPath := writeConfig(t, state.url, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{"ssh", "machine/box", "--command", "printf hi",
		"--config", configPath, "--workspace", "ws-1"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if stdout != "hi" {
		t.Fatalf("stdout = %q", stdout)
	}
	state.mu.Lock()
	user, command, authorized := state.user, state.command, state.authorized
	state.mu.Unlock()
	if !authorized {
		t.Fatal("the WebSocket upgrade must carry the platform token")
	}
	if user != "workspace/ws-1/machine/box" {
		t.Fatalf("ssh user = %q", user)
	}
	if command != "printf hi" {
		t.Fatalf("remote command = %q", command)
	}
}

func TestSSHRemoteExitStatus(t *testing.T) {
	state := startFakeSSHGateway(t)
	defer state.stop()
	configPath := writeConfig(t, state.url, "ts_sess_test")
	_, _, code := runCapture(t, []string{"ssh", "pod/prod/apps/api", "--container", "web",
		"--command", "exit 5", "--config", configPath, "--workspace", "ws-1"})
	if code != 5 {
		t.Fatalf("exit = %d, want the remote status 5", code)
	}
}

func TestSSHGatewayDisabled(t *testing.T) {
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"enabled":false}`))
	}))
	defer httpServer.Close()
	configPath := writeConfig(t, httpServer.URL, "ts_sess_test")
	_, stderr, code := runCapture(t, []string{"ssh", "machine/box", "--config", configPath, "--workspace", "ws-1"})
	if code != cli.ExitLocal {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.Contains(stderr, "not available") {
		t.Fatalf("stderr = %q", stderr)
	}
}

type fakeGateway struct {
	url        string
	hostKey    string
	stop       func()
	mu         sync.Mutex
	user       string
	command    string
	authorized bool
}

func startFakeSSHGateway(t *testing.T) *fakeGateway {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	state := &fakeGateway{
		hostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))),
	}
	config := &ssh.ServerConfig{PasswordCallback: func(metadata ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if string(password) != "ts_sess_test" {
			return nil, errors.New("invalid password")
		}
		state.mu.Lock()
		state.user = metadata.User()
		state.mu.Unlock()
		return nil, nil
	}}
	config.AddHostKey(signer)
	upgrader := websocket.Upgrader{ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/shell/gateway", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"enabled": true, "transport": "websocket",
			"websocket_path": "/api/v1/shell/ssh",
			"host_key":       state.hostKey,
			"fingerprint":    "SHA256:test",
		})
	})
	mux.HandleFunc("/api/v1/shell/ssh", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ts_sess_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		state.mu.Lock()
		state.authorized = true
		state.mu.Unlock()
		connection, upgradeErr := upgrader.Upgrade(w, r, nil)
		if upgradeErr != nil {
			return
		}
		serveFakeSSH(newWebSocketConn(connection), config, state)
	})
	server := httptest.NewServer(mux)
	state.url = server.URL
	state.stop = server.Close
	return state
}

func serveFakeSSH(connection net.Conn, config *ssh.ServerConfig, state *fakeGateway) {
	defer func() { _ = connection.Close() }()
	serverConn, channels, requests, err := ssh.NewServerConn(connection, config)
	if err != nil {
		return
	}
	defer func() { _ = serverConn.Close() }()
	go ssh.DiscardRequests(requests)
	for newChannel := range channels {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		channel, channelRequests, acceptErr := newChannel.Accept()
		if acceptErr != nil {
			continue
		}
		for request := range channelRequests {
			if request.Type != "exec" {
				request.Reply(false, nil)
				continue
			}
			var payload struct{ Command string }
			_ = ssh.Unmarshal(request.Payload, &payload)
			state.mu.Lock()
			state.command = payload.Command
			state.mu.Unlock()
			request.Reply(true, nil)
			status := uint32(0)
			if strings.HasPrefix(strings.TrimSpace(payload.Command), "exit ") {
				if strings.TrimSpace(payload.Command) == "exit 5" {
					status = 5
				}
			} else {
				_, _ = channel.Write([]byte("hi"))
			}
			_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: status}))
			_ = channel.Close()
		}
	}
}
