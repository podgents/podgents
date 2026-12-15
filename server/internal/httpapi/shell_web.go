package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/shell"
)

// Browser terminals use a short-lived signed ticket instead of the long-lived session token:
// a WebSocket request cannot set an Authorization header, and putting the session token in the
// query string would leak it to proxy logs. The ticket binds one target, user and workspace for
// one minute and is checked again when the socket opens.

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

type shellWebTicket struct {
	ID          string       `json:"jti"`
	Target      shell.Target `json:"target"`
	UserID      string       `json:"user_id"`
	WorkspaceID string       `json:"workspace_id"`
	Cols        int          `json:"cols"`
	Rows        int          `json:"rows"`
	ExpiresAt   int64        `json:"exp"`
}

type createShellTicketRequest struct {
	Target string `json:"target"`
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
}

// shellWebHub tracks browser terminal sockets so server shutdown can close them,
// and records consumed one-time ticket IDs until their expiry.
type shellWebHub struct {
	mu       sync.Mutex
	conns    map[*websocket.Conn]struct{}
	consumed map[string]int64
}

func newShellWebHub() *shellWebHub {
	return &shellWebHub{
		conns:    map[*websocket.Conn]struct{}{},
		consumed: map[string]int64{},
	}
}

func (h *shellWebHub) consumeTicket(id string, expiresAt, now int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.consumed == nil {
		h.consumed = map[string]int64{}
	}
	for k, exp := range h.consumed {
		if exp <= now {
			delete(h.consumed, k)
		}
	}
	if _, exists := h.consumed[id]; exists {
		return false
	}
	h.consumed[id] = expiresAt
	return true
}

func (h *shellWebHub) add(conn *websocket.Conn) {
	h.mu.Lock()
	h.conns[conn] = struct{}{}
	h.mu.Unlock()
}

func (h *shellWebHub) remove(conn *websocket.Conn) {
	h.mu.Lock()
	delete(h.conns, conn)
	h.mu.Unlock()
}

func (h *shellWebHub) closeAll() {
	h.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(h.conns))
	for conn := range h.conns {
		conns = append(conns, conn)
	}
	h.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

// CloseShellWebTerminals closes active browser terminals during shutdown so the Daemon stops
// their shells immediately instead of waiting for the session reaper.
func (s *Server) CloseShellWebTerminals() {
	if s == nil || s.shellWeb == nil {
		return
	}
	s.shellWeb.closeAll()
}

// handleCreateShellTicket authorizes the target and returns a short-lived ticket for the
// browser WebSocket. The shell session itself is created only after the socket is upgraded.
func (s *Server) handleCreateShellTicket(writer http.ResponseWriter, request *http.Request) {
	if s.Shell == nil || s.shellWeb == nil {
		s.failErr(writer, request, s.serviceUnavailable())
		return
	}
	workspaceID := pathParam(request, "workspace_id")
	principal, ok := principalFrom(request.Context())
	if !ok {
		s.fail(writer, request, codeUnauthorized, nil)
		return
	}
	var body createShellTicketRequest
	if err := decodeBody(request, &body); err != nil {
		s.failErr(writer, request, err)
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
	setCorrelationHeaders(writer, request)
	writeJSON(writer, http.StatusOK, map[string]any{
		"ticket":         ticket,
		"websocket_path": shellWebPath,
	})
}

// handleShellWeb upgrades a ticket-authenticated request and bridges the browser terminal to
// one shell session. Ticket verification happens before the upgrade.
func (s *Server) handleShellWeb(writer http.ResponseWriter, request *http.Request) {
	if s.Shell == nil || s.shellWeb == nil {
		s.failErr(writer, request, s.serviceUnavailable())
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
		livePrincipal := auth.Principal{
			UserID:      user.ID,
			DisplayName: user.DisplayName,
			Memberships: memberships,
		}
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
				"host", request.Host,
				"origin", request.Header.Get("Origin"),
				"error", err.Error(),
			)
		}
		return
	}
	s.shellWeb.add(connection)
	defer s.shellWeb.remove(connection)

	meta := requestMeta(request)
	session, err := s.Shell.Create(request.Context(), shell.CreateInput{
		Target: target, Term: "xterm-256color", TTY: true, Cols: ticket.Cols, Rows: ticket.Rows,
		CreatedBy: ticket.UserID, ActorKind: "user", ActorID: ticket.UserID,
		ClientAddr: request.RemoteAddr, Meta: meta,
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
				// Split large pastes into frames the session transport accepts.
				for len(payload) > 0 {
					size := 16 << 10
					if len(payload) < size {
						size = len(payload)
					}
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

	// Keep the proxy and the browser connection alive while the shell is idle; the browser
	// answers pings automatically and a dead peer is detected by the read loop.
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
			// Drain all buffered frames before sending the final exit event.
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
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_ = connection.WriteMessage(websocket.TextMessage, data)
}

func (s *Server) signShellWebTicket(ticket shellWebTicket) (string, error) {
	if ticket.ID == "" {
		ticket.ID = uuid.NewString()
	}
	key := s.shellWebTicketKey()
	if key == nil {
		return "", errors.New("shell ticket key is not configured")
	}
	payload, err := json.Marshal(ticket)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("podgents/shell-web-ticket/v1:"))
	mac.Write([]byte(body))
	return body + "." + hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *Server) verifyShellWebTicket(token string) (shellWebTicket, error) {
	body, signature, ok := strings.Cut(token, ".")
	if !ok || body == "" || signature == "" {
		return shellWebTicket{}, errors.New("invalid ticket")
	}
	key := s.shellWebTicketKey()
	if key == nil {
		return shellWebTicket{}, errors.New("ticket key is not configured")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("podgents/shell-web-ticket/v1:"))
	mac.Write([]byte(body))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
		return shellWebTicket{}, errors.New("invalid ticket signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return shellWebTicket{}, errors.New("invalid ticket payload")
	}
	var ticket shellWebTicket
	if err := json.Unmarshal(payload, &ticket); err != nil {
		return shellWebTicket{}, errors.New("invalid ticket payload")
	}
	if ticket.ID == "" || ticket.UserID == "" || ticket.WorkspaceID == "" || ticket.Target.WorkspaceID != ticket.WorkspaceID {
		return shellWebTicket{}, errors.New("invalid ticket claims")
	}
	if ticket.ExpiresAt <= s.now().Unix() {
		return shellWebTicket{}, errors.New("ticket expired")
	}
	return ticket, nil
}

func (s *Server) shellWebTicketKey() []byte {
	secret := s.runTokenSecret()
	if len(secret) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("podgents/shell-web-ticket/key/v1"))
	return mac.Sum(nil)
}

func shellTargetLookupRef(target shell.Target) string {
	if target.Kind == shell.KindPod {
		ref := "pod/" + target.ClusterID + "/" + target.Namespace + "/" + target.Pod
		if target.Container != "" {
			ref += ":" + target.Container
		}
		return ref
	}
	return "machine/" + target.MachineID
}

func describeShellWebError(err error) string {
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
