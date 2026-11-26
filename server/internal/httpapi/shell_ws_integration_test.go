package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/shell"
	"github.com/podgents/podgents/server/internal/sshgw"
)

// TestShellWebSocketRouteUpgradesThroughMiddleware verifies the real route chain: access-log
// middleware wraps the ResponseWriter and must still allow the WebSocket hijack.
func TestShellWebSocketRouteUpgradesThroughMiddleware(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	resolver := auth.NewStaticResolver([]auth.TokenEntry{{
		Token: "ws-token", UserID: "user-1", WorkspaceID: "ws", Role: "admin",
	}})
	server := New(config.Default(), nil, nil, resolver, nil)
	server.SSHHostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	server.SSHGateway = sshgw.New(shellBrokerStub{}, server, signer, sshgw.Options{})
	httpServer := httptest.NewServer(server.Routes())
	defer httpServer.Close()

	header := http.Header{}
	header.Set("Authorization", "Bearer ws-token")
	connection, response, err := websocket.DefaultDialer.Dial(
		"ws"+strings.TrimPrefix(httpServer.URL, "http")+"/api/v1/shell/ssh", header)
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		t.Fatalf("websocket upgrade failed (http %d): %v", status, err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", response.StatusCode)
	}
	_ = connection.Close()
}

// shellBrokerStub satisfies the gateway contract; this test only reaches the HTTP upgrade and
// never opens an SSH channel.
type shellBrokerStub struct{}

func (shellBrokerStub) ResolveTarget(context.Context, []string, string) (shell.Target, error) {
	return shell.Target{}, errors.New("unused")
}

func (shellBrokerStub) Create(context.Context, shell.CreateInput) (shell.Session, error) {
	return shell.Session{}, errors.New("unused")
}

func (shellBrokerStub) Get(context.Context, string) (shell.Session, error) {
	return shell.Session{}, errors.New("unused")
}

func (shellBrokerStub) AppendInput(context.Context, string, []shell.InputFrame) (shell.OutputAck, error) {
	return shell.OutputAck{}, errors.New("unused")
}

func (shellBrokerStub) ReadOutput(context.Context, string, int64) (shell.OutputBatch, error) {
	return shell.OutputBatch{}, errors.New("unused")
}

func (shellBrokerStub) AckOutput(context.Context, string, int64) error { return errors.New("unused") }

func (shellBrokerStub) TouchReader(context.Context, string) error { return errors.New("unused") }

func (shellBrokerStub) Close(context.Context, string, string) error { return errors.New("unused") }
