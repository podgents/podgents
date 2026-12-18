package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/shell"
)

const (
	shellWebPath      = "/api/v1/shell/web"
	shellWebTicketTTL = 60 * time.Second
)

func (s *Server) shellWebUpgrader() websocket.Upgrader {
	return websocket.Upgrader{
		ReadBufferSize:  32 << 10,
		WriteBufferSize: 32 << 10,
		CheckOrigin:     s.checkWebSocketOrigin,
	}
}

// CloseShellWebTerminals closes active browser terminals during shutdown.
func (s *Server) CloseShellWebTerminals() {
	if s == nil || s.shellWeb == nil {
		return
	}
	s.shellWeb.closeAll()
}

// handleCreateShellTicket authorizes the target and returns a short-lived browser WebSocket ticket.
func (s *Server) handleCreateShellTicket(writer http.ResponseWriter, request *http.Request) {
	principal, ok := s.guardPrincipal(writer, request, s.Shell != nil && s.shellWeb != nil)
	if !ok {
		return
	}
	workspaceID := pathParam(request, "workspace_id")
	body, ok := decodeJSON[createShellTicketRequest](s, writer, request)
	if !ok {
		return
	}
	target, err := s.Shell.ResolveTarget(request.Context(), []string{workspaceID}, body.Target)
	if err != nil {
		s.failErr(writer, request, err)
		return
	}
	if err := s.AuthorizeSSH(request.Context(), principal, target); err != nil {
		s.failErr(writer, request, err)
		return
	}
	cols, rows := body.Cols, body.Rows
	if cols <= 0 || cols > 1000 {
		cols = 80
	}
	if rows <= 0 || rows > 1000 {
		rows = 24
	}
	ticket, err := s.signShellWebTicket(shellWebTicket{
		ID: uuid.NewString(), Target: target, UserID: principal.UserID, WorkspaceID: workspaceID,
		Cols: cols, Rows: rows, ExpiresAt: s.now().Add(shellWebTicketTTL).Unix(),
	})
	if err != nil {
		s.fail(writer, request, codeUnavailable, map[string]any{"reason": "shell_ticket_unavailable"})
		return
	}
	s.respondJSON(writer, request, http.StatusOK, map[string]any{
		"ticket":         ticket,
		"websocket_path": shellWebPath,
	})
}

// handleShellWeb upgrades a ticket-authenticated request and bridges the browser terminal to one shell session.
func (s *Server) handleShellWeb(writer http.ResponseWriter, request *http.Request) {
	if !s.ready(writer, request, s.Shell != nil && s.shellWeb != nil) {
		return
	}
	ticket, err := s.verifyShellWebTicket(strings.TrimSpace(request.URL.Query().Get("ticket")))
	if err != nil {
		s.fail(writer, request, codeUnauthorized, map[string]any{"reason": "shell_ticket_invalid"})
		return
	}
	if s.Identity != nil {
		user, meErr := s.Identity.Me(request.Context(), ticket.UserID)
		if meErr != nil {
			s.fail(writer, request, codeUnauthorized, map[string]any{"reason": "user_inactive"})
			return
		}
		memberships, memErr := s.Identity.Memberships(request.Context(), user.ID)
		if memErr != nil {
			s.fail(writer, request, codeUnavailable, nil)
			return
		}
		livePrincipal := auth.Principal{UserID: user.ID, DisplayName: user.DisplayName, Memberships: memberships}
		if authErr := s.AuthorizeSSH(request.Context(), livePrincipal, ticket.Target); authErr != nil {
			s.failErr(writer, request, authErr)
			return
		}
	}
	target, resolveErr := s.Shell.ResolveTarget(request.Context(), []string{ticket.WorkspaceID}, shellTargetLookupRef(ticket.Target))
	if resolveErr != nil {
		s.failErr(writer, request, resolveErr)
		return
	}
	if !s.shellWeb.consumeTicket(ticket.ID, ticket.ExpiresAt, s.now().Unix()) {
		s.fail(writer, request, codeUnauthorized, map[string]any{"reason": "shell_ticket_reused"})
		return
	}
	upgrader := s.shellWebUpgrader()
	connection, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("shell_web_ws_upgrade_failed",
				"host", request.Host, "origin", request.Header.Get("Origin"), "error", err.Error())
		}
		return
	}
	s.shellWeb.add(connection)
	defer s.shellWeb.remove(connection)

	session, err := s.Shell.Create(request.Context(), shell.CreateInput{
		Target: target, Term: "xterm-256color", TTY: true, Cols: ticket.Cols, Rows: ticket.Rows,
		CreatedBy: ticket.UserID, ActorKind: "user", ActorID: ticket.UserID,
		ClientAddr: request.RemoteAddr, Meta: requestMeta(request),
	})
	if err != nil {
		writeShellWebControl(connection, map[string]any{
			"type": "error", "code": "session_create_failed", "detail": describeShellWebError(err),
		})
		_ = connection.Close()
		return
	}
	s.bridgeShellWeb(request.Context(), connection, session)
}

func (s *Server) bridgeShellWeb(ctx context.Context, connection *websocket.Conn, session shell.Session) {
	bridgeCtx, cancelBridge := context.WithCancel(ctx)
	defer func() {
		cancelBridge()
		_ = s.Shell.Close(context.Background(), session.ID, "client_closed")
		_ = connection.Close()
	}()
	readDone := make(chan struct{})
	go func() {
		defer func() {
			close(readDone)
			cancelBridge()
		}()
		for {
			messageType, payload, err := connection.ReadMessage()
			if err != nil {
				return
			}
			switch messageType {
			case websocket.BinaryMessage:
				for len(payload) > 0 {
					size := min(16<<10, len(payload))
					if !s.appendShellWebInput(bridgeCtx, session.ID, shell.InputFrame{Stream: "stdin", Payload: payload[:size]}) {
						return
					}
					payload = payload[size:]
				}
			case websocket.TextMessage:
				var control struct {
					Type string `json:"type"`
					Cols int    `json:"cols"`
					Rows int    `json:"rows"`
				}
				if json.Unmarshal(payload, &control) != nil || control.Type != "resize" {
					continue
				}
				if control.Cols <= 0 || control.Rows <= 0 || control.Cols > 1000 || control.Rows > 1000 {
					continue
				}
				resize, _ := json.Marshal(map[string]int{"cols": control.Cols, "rows": control.Rows})
				if !s.appendShellWebInput(bridgeCtx, session.ID, shell.InputFrame{Stream: "resize", Payload: resize}) {
					return
				}
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-bridgeCtx.Done():
				return
			case <-readDone:
				return
			case <-ticker.C:
				_ = connection.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
			}
		}
	}()

	var after int64
	var lastTouch time.Time
	for {
		if time.Since(lastTouch) >= 10*time.Second {
			_ = s.Shell.TouchReader(bridgeCtx, session.ID)
			lastTouch = time.Now()
		}
		batch, err := s.Shell.WaitOutput(bridgeCtx, session.ID, after, 10*time.Second)
		if err != nil {
			return
		}
		for _, frame := range batch.Frames {
			if err := connection.WriteMessage(websocket.BinaryMessage, frame.Payload); err != nil {
				return
			}
			after = frame.Seq
		}
		if len(batch.Frames) > 0 {
			_ = s.Shell.AckOutput(bridgeCtx, session.ID, after)
		}
		if batch.State == "closed" {
			if len(batch.Frames) > 0 {
				continue
			}
			if batch.ErrorCode != "" {
				writeShellWebControl(connection, map[string]any{
					"type": "error", "code": batch.ErrorCode, "detail": batch.ErrorDetail,
				})
			}
			control := map[string]any{"type": "exit"}
			if batch.ExitCode != nil {
				control["code"] = *batch.ExitCode
			}
			writeShellWebControl(connection, control)
			return
		}
		select {
		case <-bridgeCtx.Done():
			return
		case <-readDone:
			return
		default:
		}
	}
}

func (s *Server) appendShellWebInput(ctx context.Context, sessionID string, frame shell.InputFrame) bool {
	for {
		ack, err := s.Shell.AppendInput(ctx, sessionID, []shell.InputFrame{frame})
		if err != nil || ack.Accepted || ack.State == "closed" {
			return err == nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func writeShellWebControl(connection *websocket.Conn, payload map[string]any) {
	if data, err := json.Marshal(payload); err == nil {
		_ = connection.WriteMessage(websocket.TextMessage, data)
	}
}
