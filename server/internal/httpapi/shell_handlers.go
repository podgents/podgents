package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/runtoken"
	"github.com/podgents/podgents/server/internal/shell"
)

// AuthenticateSSH resolves an SSH password into the same principals HTTP accepts: an interactive
// or delegated credential, or a run credential issued to an Agent.
func (s *Server) AuthenticateSSH(ctx context.Context, token string) (auth.Principal, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	if strings.HasPrefix(token, runtoken.Prefix) {
		principal, err := s.resolveRunToken(token)
		if err != nil {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		return principal, nil
	}
	principal, err := s.Resolver.Resolve(ctx, token)
	if err != nil {
		return auth.Principal{}, err
	}
	return principal, nil
}

// AuthorizeSSH applies the same permission points as the HTTP layer. Machine shells require
// infra.machine.shell and pod terminals require infra.cluster.pod_exec; both are checked against
// the caller's current role and, for Agents, the initiating user's current grant. A shell cannot
// be elevated interactively, so a missing point is reported instead of starting an approval.
func (s *Server) AuthorizeSSH(ctx context.Context, principal auth.Principal, target shell.Target) error {
	point := v1.PermMachineShell
	if target.Kind == shell.KindPod {
		point = v1.PermPodExec
	}
	if principal.Run != nil {
		if principal.Run.WorkspaceID != target.WorkspaceID {
			return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		if s.Runs == nil || s.Agents == nil {
			if s.ObserveModeCheck != nil {
				if observe, obsErr := s.isObserveModeRun(ctx, principal.Run.WorkspaceID, principal.Run.RunID, ""); obsErr != nil {
					return obsErr
				} else if observe {
					return v1.NewAPIError(v1.ErrForbidden, map[string]any{
						"reason": "ops_observe_mode_read_only",
						"detail": "SSH and PodExec sessions are disabled in observe mode",
					})
				}
			}
			return s.serviceUnavailable()
		}
		subject, err := s.Runs.AuthorizeCredential(ctx, principal.Run.WorkspaceID, principal.Run.RunID, principal.Run.AttemptID)
		if err != nil {
			return err
		}
		observe, obsErr := s.isObserveModeRun(ctx, principal.Run.WorkspaceID, principal.Run.RunID, subject.TopicID)
		if obsErr != nil {
			return obsErr
		}
		if observe {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason": "ops_observe_mode_read_only",
				"detail": "SSH and PodExec sessions are disabled in observe mode",
			})
		}
		if !s.agentHasPoint(ctx, principal.Run, point, "") {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason": "agent_permission_missing", "permission_point": string(point),
				"detail": "this Agent was not granted the terminal permission by the run initiator",
			})
		}
		return nil
	}
	membership, ok := principal.MembershipIn(target.WorkspaceID)
	if !ok {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	if principal.IsAutomation() {
		credential := principal.Credential
		if credential.WorkspaceID != "" && credential.WorkspaceID != target.WorkspaceID {
			return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		// A terminal can both change state and delete data, so a delegated credential needs
		// explicit write and destructive scopes, not just read access.
		if !credential.HasScope(auth.ScopeWrite) || !credential.HasScope(auth.ScopeDestructive) {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason": "scope_required", "required_scope": auth.ScopeDestructive,
			})
		}
	}
	decision := authz.Decide(authz.Actor{
		Kind: authz.ActorUser, ID: principal.UserID, WorkspaceID: membership.WorkspaceID,
		Role: membership.Role, Permissions: membership.Permissions, AppIDs: membership.AppIDs,
	}, authz.Request{WorkspaceID: membership.WorkspaceID, Point: point}, s.now())
	if decision.Allowed {
		return nil
	}
	details := map[string]any{"permission_point": string(point)}
	if decision.Code != "" {
		return v1.NewAPIError(decision.Code, details)
	}
	return v1.NewAPIError(v1.ErrForbidden, details)
}

// RecordAgentSSH records an agent-initiated SSH or pod-exec attempt into the ops action log.
func (s *Server) RecordAgentSSH(ctx context.Context, principal auth.Principal, target shell.Target, sessionID, command, remote, outcome string, statusCode int, actionErr error) {
	if s == nil || s.Ops == nil || principal.Run == nil {
		return
	}
	run := principal.Run
	point := v1.PermMachineShell
	objKind := ops.ObjectMachine
	objID := target.MachineID
	if target.Kind == shell.KindPod {
		point = v1.PermPodExec
		objKind = ops.ObjectCluster
		objID = target.ClusterID
	}
	topicID := ""
	if s.Runs != nil {
		if subject, err := s.Runs.AuthorizeCredential(ctx, run.WorkspaceID, run.RunID, run.AttemptID); err == nil {
			topicID = subject.TopicID
		}
	}
	reqSummary := map[string]any{
		"target_kind": target.Kind,
		"target":      target.Ref(),
		"remote":      remote,
		"has_command": strings.TrimSpace(command) != "",
	}
	if target.Kind == shell.KindPod {
		reqSummary["namespace"] = target.Namespace
		reqSummary["pod"] = target.Pod
		if target.Container != "" {
			reqSummary["container"] = target.Container
		}
	}
	respSummary := map[string]any{"status_code": statusCode}
	if sessionID != "" {
		respSummary["session_id"] = sessionID
	}
	if actionErr != nil {
		respSummary["error"] = describeShellWebError(actionErr)
	}
	s.Ops.RecordAgentAction(context.WithoutCancel(ctx), ops.RecordActionInput{
		WorkspaceID:     run.WorkspaceID,
		AgentID:         run.AgentID,
		RunID:           run.RunID,
		TopicID:         topicID,
		DelegatedBy:     run.OriginUserID,
		PermissionPoint: string(point),
		HTTPMethod:      "SSH",
		TargetPath:      target.Ref(),
		ObjectKind:      objKind,
		ObjectID:        objID,
		AuthMode:        ops.AuthPregranted,
		StatusCode:      statusCode,
		Outcome:         outcome,
		RequestSummary:  reqSummary,
		ResponseSummary: respSummary,
	})
}

// shellSSHPath is the WebSocket endpoint carrying the SSH transport on the normal HTTPS listener.
const shellSSHPath = "/api/v1/shell/ssh"

// handleShellGateway reports the WebSocket transport and the public host key clients pin.
func (s *Server) handleShellGateway(w http.ResponseWriter, r *http.Request) {
	if s.SSHGateway == nil || s.SSHHostKey == "" {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":        true,
		"transport":      "websocket",
		"websocket_path": shellSSHPath,
		"host_key":       s.SSHHostKey,
		"fingerprint":    s.SSHFingerprint,
	})
}

// handleShellSSH authenticates the bearer token and upgrades the request to a WebSocket carrying
// the SSH transport. Target authorization still happens per SSH channel.
func (s *Server) handleShellSSH(w http.ResponseWriter, r *http.Request) {
	if s.SSHGateway == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "token_missing"})
		return
	}
	principal, err := s.AuthenticateSSH(r.Context(), token)
	if err != nil {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	if principal.Run != nil {
		topicID := ""
		if s.Runs != nil {
			subject, authErr := s.Runs.AuthorizeCredential(r.Context(), principal.Run.WorkspaceID, principal.Run.RunID, principal.Run.AttemptID)
			if authErr != nil {
				s.failErr(w, r, authErr)
				return
			}
			topicID = subject.TopicID
		}
		observe, obsErr := s.isObserveModeRun(r.Context(), principal.Run.WorkspaceID, principal.Run.RunID, topicID)
		if obsErr != nil {
			s.failErr(w, r, obsErr)
			return
		}
		if observe {
			if s.Ops != nil {
				s.Ops.RecordAgentAction(r.Context(), ops.RecordActionInput{
					WorkspaceID:     principal.Run.WorkspaceID,
					AgentID:         principal.Run.AgentID,
					RunID:           principal.Run.RunID,
					TopicID:         topicID,
					DelegatedBy:     principal.Run.OriginUserID,
					PermissionPoint: string(v1.PermMachineShell),
					HTTPMethod:      "SSH",
					TargetPath:      shellSSHPath,
					AuthMode:        ops.AuthPregranted,
					StatusCode:      http.StatusForbidden,
					Outcome:         ops.OutcomeDenied,
					RequestSummary:  map[string]any{"path": shellSSHPath},
					ResponseSummary: map[string]any{"reason": "ops_observe_mode_read_only"},
					RequestID:       requestID(r.Context()),
					TraceID:         traceID(r.Context()),
				})
			}
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason": "ops_observe_mode_read_only",
				"detail": "SSH and PodExec sessions are disabled in observe mode",
			}))
			return
		}
	}
	s.SSHGateway.ServeWebSocket(w, r)
}

// shellClaimRequest is the Daemon claim poll; wait_seconds keeps the request open for work.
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
	if s.Shell == nil {
		s.failErr(w, r, s.serviceUnavailable())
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
	var body shellClaimRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	wait := time.Duration(body.WaitSeconds) * time.Second
	if body.WaitSeconds <= 0 {
		wait = 20 * time.Second
	}
	if wait > 25*time.Second {
		wait = 25 * time.Second
	}
	claim, err := s.Shell.Claim(r.Context(), machine.MachineID, machine.WorkspaceID, wait)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	if claim == nil {
		writeJSON(w, http.StatusOK, shellClaimResponse{})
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
	writeJSON(w, http.StatusOK, shellClaimResponse{Session: item})
}

type shellInputResponse struct {
	Frames      []shell.Frame `json:"frames"`
	State       string        `json:"state"`
	CloseReason string        `json:"close_reason,omitempty"`
}

// handleShellInput returns gateway input for the claimed session and acknowledges consumed frames.
func (s *Server) handleShellInput(w http.ResponseWriter, r *http.Request) {
	if s.Shell == nil {
		s.failErr(w, r, s.serviceUnavailable())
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
	after, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("after")), 10, 64)
	if err != nil && strings.TrimSpace(r.URL.Query().Get("after")) != "" {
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
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, shellInputResponse{Frames: result.Frames, State: result.State, CloseReason: result.CloseReason})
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
	if s.Shell == nil {
		s.failErr(w, r, s.serviceUnavailable())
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
	var body shellOutputRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	frames := make([]shell.InputFrame, 0, len(body.Frames))
	for _, frame := range body.Frames {
		frames = append(frames, shell.InputFrame{Stream: frame.Stream, Payload: frame.Payload})
	}
	ack, err := s.Shell.AppendOutput(r.Context(), machine.MachineID, sessionID, frames)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, shellOutputResponse{
		Accepted: ack.Accepted, PendingBytes: ack.PendingBytes,
		RetryAfterMS: int(ack.RetryAfter / time.Millisecond), State: ack.State,
	})
}

type shellExitRequest struct {
	ExitCode    int    `json:"exit_code"`
	ErrorCode   string `json:"error_code,omitempty"`
	ErrorDetail string `json:"error_detail,omitempty"`
}

// handleShellExit records the shell process result; output frames stay for the gateway to drain.
func (s *Server) handleShellExit(w http.ResponseWriter, r *http.Request) {
	if s.Shell == nil {
		s.failErr(w, r, s.serviceUnavailable())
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
	var body shellExitRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if body.ExitCode < -1 || body.ExitCode > 255 {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "exit_code", "reason": "invalid"})
		return
	}
	if err := s.Shell.Exit(r.Context(), machine.MachineID, sessionID, body.ExitCode, body.ErrorCode, body.ErrorDetail); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) shellSessionID(w http.ResponseWriter, r *http.Request) (string, bool) {
	value := pathParam(r, "session_id")
	if _, err := uuid.Parse(value); err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "session_id"})
		return "", false
	}
	return value, true
}
