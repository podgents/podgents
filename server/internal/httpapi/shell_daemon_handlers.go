package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/shell"
)

type shellClaimRequest struct {
	WaitSeconds int `json:"wait_seconds,omitempty"`
}

type shellKubeTarget struct {
	APIServer string `json:"api_server"`
	CAPEM     string `json:"ca_pem"`
	Token     string `json:"token"`
	Namespace string `json:"namespace"`
	Pod       string `json:"pod"`
	Container string `json:"container,omitempty"`
}

type shellClaimSession struct {
	ID      string           `json:"id"`
	Command string           `json:"command,omitempty"`
	Term    string           `json:"term,omitempty"`
	TTY     bool             `json:"tty"`
	Cols    int              `json:"cols,omitempty"`
	Rows    int              `json:"rows,omitempty"`
	Target  string           `json:"target"`
	Kube    *shellKubeTarget `json:"kube,omitempty"`
}

type shellClaimResponse struct {
	Session *shellClaimSession `json:"session"`
}

// handleClaimShell lets a Daemon claim a queued terminal assigned to its machine.
func (s *Server) handleClaimShell(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Shell != nil) {
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	machine, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[shellClaimRequest](s, w, r)
	if !ok {
		return
	}
	wait := time.Duration(body.WaitSeconds) * time.Second
	if body.WaitSeconds <= 0 {
		wait = 20 * time.Second
	}
	wait = min(wait, 25*time.Second)
	claim, err := s.Shell.Claim(r.Context(), machine.MachineID, machine.WorkspaceID, wait)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if claim == nil {
		s.respondJSON(w, r, http.StatusOK, shellClaimResponse{})
		return
	}
	item := &shellClaimSession{
		ID: claim.Session.ID, Command: claim.Session.Command, Term: claim.Session.Term,
		TTY: claim.Session.TTY, Cols: claim.Session.Cols, Rows: claim.Session.Rows,
		Target: claim.Session.Target.Kind,
	}
	if claim.Credential != nil {
		item.Kube = &shellKubeTarget{
			APIServer: claim.Credential.APIServer, CAPEM: claim.Credential.CAPEM,
			Token: claim.Credential.Token, Namespace: claim.Session.Target.Namespace,
			Pod: claim.Session.Target.Pod, Container: claim.Session.Target.Container,
		}
	}
	s.respondJSON(w, r, http.StatusOK, shellClaimResponse{Session: item})
}

type shellInputResponse struct {
	Frames      []shell.Frame `json:"frames"`
	State       string        `json:"state"`
	CloseReason string        `json:"close_reason,omitempty"`
}

// handleShellInput returns gateway input for the claimed session and acknowledges consumed frames.
func (s *Server) handleShellInput(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Shell != nil) {
		return
	}
	machine, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	sessionID, ok := s.shellSessionID(w, r)
	if !ok {
		return
	}
	afterRaw := strings.TrimSpace(r.URL.Query().Get("after"))
	after, err := strconv.ParseInt(afterRaw, 10, 64)
	if err != nil && afterRaw != "" {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "after", "reason": "invalid"})
		return
	}
	wait := 20 * time.Second
	if raw := strings.TrimSpace(r.URL.Query().Get("wait")); raw != "" {
		seconds, parseErr := strconv.Atoi(raw)
		if parseErr != nil || seconds < 0 || seconds > 25 {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "wait", "reason": "invalid"})
			return
		}
		wait = time.Duration(seconds) * time.Second
	}
	result, err := s.Shell.Input(r.Context(), machine.MachineID, sessionID, after, wait)
	s.respondOK(w, r, shellInputResponse{Frames: result.Frames, State: result.State, CloseReason: result.CloseReason}, err)
}

type shellOutputRequest struct {
	Frames []struct {
		Stream  string `json:"stream"`
		Payload []byte `json:"payload"`
	} `json:"frames"`
}

type shellOutputResponse struct {
	Accepted     bool   `json:"accepted"`
	PendingBytes int    `json:"pending_bytes,omitempty"`
	RetryAfterMS int    `json:"retry_after_ms,omitempty"`
	State        string `json:"state"`
}

// handleShellOutput stores terminal output from the Daemon, applying backlog backpressure.
func (s *Server) handleShellOutput(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Shell != nil) {
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	machine, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	sessionID, ok := s.shellSessionID(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[shellOutputRequest](s, w, r)
	if !ok {
		return
	}
	frames := make([]shell.InputFrame, 0, len(body.Frames))
	for _, frame := range body.Frames {
		frames = append(frames, shell.InputFrame{Stream: frame.Stream, Payload: frame.Payload})
	}
	ack, err := s.Shell.AppendOutput(r.Context(), machine.MachineID, sessionID, frames)
	s.respondOK(w, r, shellOutputResponse{
		Accepted: ack.Accepted, PendingBytes: ack.PendingBytes,
		RetryAfterMS: int(ack.RetryAfter / time.Millisecond), State: ack.State,
	}, err)
}

type shellExitRequest struct {
	ExitCode    int    `json:"exit_code"`
	ErrorCode   string `json:"error_code,omitempty"`
	ErrorDetail string `json:"error_detail,omitempty"`
}

// handleShellExit records the shell process result; output frames stay for the gateway to drain.
func (s *Server) handleShellExit(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Shell != nil) {
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	machine, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	sessionID, ok := s.shellSessionID(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[shellExitRequest](s, w, r)
	if !ok {
		return
	}
	if body.ExitCode < -1 || body.ExitCode > 255 {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "exit_code", "reason": "invalid"})
		return
	}
	s.respondNoContent(w, r, s.Shell.Exit(r.Context(), machine.MachineID, sessionID, body.ExitCode, body.ErrorCode, body.ErrorDetail))
}

func (s *Server) shellSessionID(w http.ResponseWriter, r *http.Request) (string, bool) {
	value := pathParam(r, "session_id")
	if _, err := uuid.Parse(value); err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "session_id"})
		return "", false
	}
	return value, true
}
