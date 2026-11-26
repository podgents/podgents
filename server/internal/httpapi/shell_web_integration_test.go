package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/shell"
	"github.com/podgents/podgents/server/internal/store"
)

// TestShellWebTerminalFlow covers the browser path end to end: ticket creation, WebSocket
// upgrade, session creation at the socket, output and exit control frames.
func TestShellWebTerminalFlow(t *testing.T) {
	const schema = "podgents_shell_web_it"
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	workspaceID, userID, machineID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id,name) VALUES ($1,'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id,email,display_name) VALUES ($1,$2,'user')`,
		userID, userID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at)
		VALUES ($1,$2,'box','linux','arm64','online',now())`, machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	shellService := shell.New(pool, shell.Options{
		OfflineAfter: time.Minute,
		ExecCredential: func(context.Context, string, string) (shell.ExecCredential, error) {
			return shell.ExecCredential{APIServer: "https://kube.example.test:6443", Token: "exec"}, nil
		},
	})
	const token = "web-terminal-token"
	resolver := auth.NewStaticResolver([]auth.TokenEntry{{
		Token: token, UserID: userID, WorkspaceID: workspaceID, Role: "admin",
	}})
	server := New(config.Default(), nil, nil, resolver, nil)
	server.Shell = shellService
	httpServer := httptest.NewServer(server.Routes())
	defer httpServer.Close()

	body, _ := json.Marshal(map[string]any{"target": "machine/box", "cols": 100, "rows": 30})
	request, _ := http.NewRequest(http.MethodPost,
		httpServer.URL+"/api/v1/workspaces/"+workspaceID+"/shell/tickets", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", uuid.NewString())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		var failure map[string]any
		_ = json.NewDecoder(response.Body).Decode(&failure)
		t.Fatalf("ticket status = %d: %v", response.StatusCode, failure)
	}
	var ticket struct {
		Ticket        string `json:"ticket"`
		WebSocketPath string `json:"websocket_path"`
	}
	if err := json.NewDecoder(response.Body).Decode(&ticket); err != nil {
		t.Fatalf("decode ticket: %v", err)
	}
	if ticket.Ticket == "" || ticket.WebSocketPath != "/api/v1/shell/web" {
		t.Fatalf("ticket = %+v", ticket)
	}

	claimCh := make(chan *shell.Claim, 1)
	go func() {
		for {
			claim, claimErr := shellService.Claim(ctx, machineID, workspaceID, 500*time.Millisecond)
			if claimErr == nil && claim != nil {
				claimCh <- claim
				return
			}
			if ctx.Err() != nil {
				return
			}
		}
	}()
	connection, _, err := websocket.DefaultDialer.Dial(
		"ws"+strings.TrimPrefix(httpServer.URL, "http")+ticket.WebSocketPath+"?ticket="+ticket.Ticket, nil)
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer func() { _ = connection.Close() }()

	var claim *shell.Claim
	select {
	case claim = <-claimCh:
	case <-time.After(5 * time.Second):
		t.Fatal("Daemon did not claim the browser session")
	}
	if claim.Session.CreatedBy != userID || claim.Session.Target.MachineID != machineID {
		t.Fatalf("session = %+v", claim.Session)
	}
	if _, err := shellService.AppendOutput(ctx, machineID, claim.Session.ID, []shell.InputFrame{
		{Stream: "stdout", Payload: []byte("hello\n")},
	}); err != nil {
		t.Fatalf("append output: %v", err)
	}
	if err := shellService.Exit(ctx, machineID, claim.Session.ID, 0, "", ""); err != nil {
		t.Fatalf("exit: %v", err)
	}
	_ = connection.SetReadDeadline(time.Now().Add(5 * time.Second))
	messageType, payload, err := connection.ReadMessage()
	if err != nil || messageType != websocket.BinaryMessage || string(payload) != "hello\n" {
		t.Fatalf("output frame = %d %q %v", messageType, payload, err)
	}
	messageType, payload, err = connection.ReadMessage()
	if err != nil || messageType != websocket.TextMessage {
		t.Fatalf("exit frame = %d %q %v", messageType, payload, err)
	}
	var exit map[string]any
	if err := json.Unmarshal(payload, &exit); err != nil || exit["type"] != "exit" {
		t.Fatalf("exit payload = %s", payload)
	}
}

func TestShellWebTicketExpires(t *testing.T) {
	server := New(config.Default(), nil, nil, auth.NewStaticResolver(nil), nil)
	server.Shell = shell.New(nil, shell.Options{})
	expired, err := server.signShellWebTicket(shellWebTicket{
		Target: shell.Target{Kind: shell.KindMachine, WorkspaceID: "ws", MachineID: "machine-1"},
		UserID: "user-1", WorkspaceID: "ws", ExpiresAt: server.now().Add(-time.Second).Unix(),
	})
	if err != nil {
		t.Fatalf("sign expired ticket: %v", err)
	}
	if _, err := server.verifyShellWebTicket(expired); err == nil {
		t.Fatal("an expired ticket must be rejected")
	}
	valid, err := server.signShellWebTicket(shellWebTicket{
		Target: shell.Target{Kind: shell.KindMachine, WorkspaceID: "ws", MachineID: "machine-1"},
		UserID: "user-1", WorkspaceID: "ws", ExpiresAt: server.now().Add(shellWebTicketTTL).Unix(),
	})
	if err != nil {
		t.Fatalf("sign ticket: %v", err)
	}
	if _, err := server.verifyShellWebTicket(valid); err != nil {
		t.Fatalf("valid ticket rejected: %v", err)
	}
}

func TestShellWebRejectsMissingTicket(t *testing.T) {
	server := New(config.Default(), nil, nil, auth.NewStaticResolver(nil), nil)
	server.Shell = shell.New(nil, shell.Options{})
	recorder := httptest.NewRecorder()
	server.handleShellWeb(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/shell/web", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", recorder.Code)
	}
}
