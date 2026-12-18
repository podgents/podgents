package sshgw

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/shell"
)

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
	// Keep only the newest terminal size when resize events burst.
	resizes := make(chan startRequest, 1)
	closed := make(chan struct{})
	go pumpChannelRequests(requests, start, resizes, closed)

	var request startRequest
	select {
	case request = <-start:
	case <-closed:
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

func pumpChannelRequests(requests <-chan *ssh.Request, start chan<- startRequest, resizes chan startRequest, closed chan<- struct{}) {
	defer close(closed)
	started := false
	state := startRequest{term: "xterm-256color"}
	for request := range requests {
		switch request.Type {
		case "pty-req":
			if started {
				_ = request.Reply(false, nil)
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
				_ = request.Reply(false, nil)
				continue
			}
			state.tty = true
			state.term = payload.Term
			if state.term == "" {
				state.term = "xterm-256color"
			}
			state.cols = int(payload.Cols)
			state.rows = int(payload.Rows)
			_ = request.Reply(true, nil)
		case "window-change":
			var payload struct {
				Cols   uint32
				Rows   uint32
				Width  uint32
				Height uint32
			}
			if err := ssh.Unmarshal(request.Payload, &payload); err != nil {
				_ = request.Reply(false, nil)
				continue
			}
			state.cols = int(payload.Cols)
			state.rows = int(payload.Rows)
			if started {
				pushLatestResize(resizes, startRequest{cols: state.cols, rows: state.rows})
			}
			_ = request.Reply(true, nil)
		case "shell":
			if started {
				_ = request.Reply(false, nil)
				continue
			}
			started = true
			start <- state
			_ = request.Reply(true, nil)
		case "exec":
			if started {
				_ = request.Reply(false, nil)
				continue
			}
			var payload struct{ Command string }
			if err := ssh.Unmarshal(request.Payload, &payload); err != nil || strings.TrimSpace(payload.Command) == "" {
				_ = request.Reply(false, nil)
				continue
			}
			started = true
			req := state
			req.command = payload.Command
			start <- req
			_ = request.Reply(true, nil)
		default:
			_ = request.Reply(false, nil)
		}
	}
}

func pushLatestResize(resizes chan startRequest, latest startRequest) {
	select {
	case resizes <- latest:
		return
	default:
	}
	select {
	case <-resizes:
	default:
	}
	select {
	case resizes <- latest:
	default:
	}
}

// openSession authorizes the target, creates a shell session, and waits for it to be claimed.
// Already-closed sessions are returned so the bridge can still flush buffered output and exit status.
func (s *Server) openSession(ctx context.Context, channel ssh.Channel, username, token, remote string, request startRequest) *shell.Session {
	principal, err := s.access.AuthenticateSSH(ctx, token)
	if err != nil {
		failChannel(channel, "authentication expired, reconnect and retry")
		return nil
	}
	target, err := s.broker.ResolveTarget(ctx, workspaceIDs(principal), username)
	if err != nil {
		failChannel(channel, describe(err))
		return nil
	}
	if err := s.access.AuthorizeSSH(ctx, principal, target); err != nil {
		s.recordAgentSSH(ctx, principal, target, "", request.command, remote, "denied", http.StatusForbidden, err)
		failChannel(channel, "permission denied: "+describe(err))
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
		failChannel(channel, describe(err))
		return nil
	}
	s.recordAgentSSH(ctx, principal, target, session.ID, request.command, remote, "succeeded", http.StatusOK, nil)
	s.logger.Info("ssh_session_opened", "session_id", session.ID, "workspace_id", session.WorkspaceID,
		"actor_kind", actorKind, "target_kind", session.Target.Kind, "remote", remote)

	return s.waitForClaim(ctx, channel, session.ID)
}

func (s *Server) waitForClaim(ctx context.Context, channel ssh.Channel, sessionID string) *shell.Session {
	deadline := time.Now().Add(s.opts.ClaimTimeout)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		current, err := s.broker.Get(ctx, sessionID)
		if err != nil {
			_ = s.broker.Close(ctx, sessionID, "lookup_failed")
			failChannel(channel, describe(err))
			return nil
		}
		if current.State == "claimed" || current.State == "closed" {
			return &current
		}
		if time.Now().After(deadline) {
			_ = s.broker.Close(ctx, sessionID, "claim_timeout")
			failChannel(channel, "the machine did not pick up the session; check that its Daemon is running")
			return nil
		}
		select {
		case <-ctx.Done():
			_ = s.broker.Close(ctx, sessionID, "client_closed")
			return nil
		case <-ticker.C:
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

func failChannel(channel ssh.Channel, message string) {
	_, _ = fmt.Fprintf(channel.Stderr(), "podgents: %s\r\n", message)
	sendExit(channel, 1)
}

func sendExit(channel ssh.Channel, code int) {
	if code < 0 || code > 255 {
		code = 1
	}
	_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: uint32(code)}))
	_ = channel.CloseWrite()
}

func workspaceIDs(principal auth.Principal) []string {
	seen := make(map[string]struct{}, len(principal.Memberships)+1)
	ids := make([]string, 0, len(principal.Memberships)+1)
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == "" {
			continue
		}
		if _, ok := seen[membership.WorkspaceID]; !ok {
			seen[membership.WorkspaceID] = struct{}{}
			ids = append(ids, membership.WorkspaceID)
		}
	}
	if principal.Run != nil && principal.Run.WorkspaceID != "" {
		if _, ok := seen[principal.Run.WorkspaceID]; !ok {
			ids = append(ids, principal.Run.WorkspaceID)
		}
	}
	return ids
}

// describe renders a contract error into a single line without leaking secrets.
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
