package httpapi

import (
	"context"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/runtoken"
	"github.com/podgents/podgents/server/internal/shell"
)

// AuthenticateSSH resolves an SSH password into an interactive, delegated, or agent run principal.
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
	return s.Resolver.Resolve(ctx, token)
}

// AuthorizeSSH applies HTTP permission points to machine shell and pod terminal sessions.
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
	objKind, objID := ops.ObjectMachine, target.MachineID
	if target.Kind == shell.KindPod {
		point = v1.PermPodExec
		objKind, objID = ops.ObjectCluster, target.ClusterID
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

const shellSSHPath = "/api/v1/shell/ssh"

// handleShellGateway reports the WebSocket transport and public host key clients pin.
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

// handleShellSSH authenticates the bearer token and upgrades the request to a WebSocket SSH transport.
func (s *Server) handleShellSSH(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.SSHGateway != nil) {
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
