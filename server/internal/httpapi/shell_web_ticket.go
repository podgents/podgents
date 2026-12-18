package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/shell"
)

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

// shellWebHub tracks active browser terminal sockets and consumed one-time ticket IDs.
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
