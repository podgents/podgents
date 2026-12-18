package httpapi

import (
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/machine"
)

func (s *Server) requireMachineIdemToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !s.ready(w, r, s.Machines != nil) {
		return "", false
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return "", false
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return "", false
	}
	return token, true
}

// handleMachineEnroll exchanges a one-time connect token for machine credentials.
func (s *Server) handleMachineEnroll(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Machines != nil) {
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	body, ok := decodeJSON[machine.EnrollInput](s, w, r)
	if !ok {
		return
	}
	result, err := s.Machines.Enroll(r.Context(), body, requestMeta(r))
	s.respondCreated(w, r, result, err)
}

// handleMachineHeartbeat receives periodic Daemon reports authenticated by machine token.
func (s *Server) handleMachineHeartbeat(w http.ResponseWriter, r *http.Request) {
	token, ok := s.requireMachineIdemToken(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[machine.HeartbeatInput](s, w, r)
	if !ok {
		return
	}
	result, err := s.Machines.Heartbeat(r.Context(), token, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if s.VDesktopPool != nil {
		if desired, pErr := s.VDesktopPool.ApplyHeartbeat(r.Context(), result.WorkspaceID, result.MachineID, body.VirtualDesktopPool); pErr == nil && desired != nil {
			result.VirtualDesktopPool = desired
		}
	}
	s.respondJSON(w, r, http.StatusOK, result)
}

// handleClaimSkillProbe lets a Daemon claim a runtime skill probe request.
func (s *Server) handleClaimSkillProbe(w http.ResponseWriter, r *http.Request) {
	token, ok := s.requireMachineIdemToken(w, r)
	if !ok {
		return
	}
	result, err := s.Machines.ClaimSkillProbe(r.Context(), token)
	s.respondOK(w, r, result, err)
}

// handleReportSkillProbe stores the skill snapshot reported from an on-demand probe.
func (s *Server) handleReportSkillProbe(w http.ResponseWriter, r *http.Request) {
	token, ok := s.requireMachineIdemToken(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[machine.SkillProbeReport](s, w, r)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Machines.ReportSkillProbe(r.Context(), token, body))
}

// handleListMachines returns the workspace's machine registrations.
func (s *Server) handleListMachines(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Machines != nil, "")
	if !ok {
		return
	}
	items, err := s.Machines.List(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

// handleCreateConnectToken creates a time-limited, workspace-bound connect token.
func (s *Server) handleCreateConnectToken(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermMachineConnect)
	if !ok {
		return
	}
	result, err := s.Machines.CreateConnectToken(r.Context(), wsID, principal.UserID, requestMeta(r))
	s.respondCreated(w, r, result, err)
}

// handleGetLocalRuntimeStatus reports the control-plane enrollment/revocation state of the caller's desktop device.
func (s *Server) handleGetLocalRuntimeStatus(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermLocalRuntime)
	if !ok {
		return
	}
	target := machine.LocalRuntimeTarget{
		MachineID: r.URL.Query().Get("machine_id"),
		DeviceID:  r.URL.Query().Get("device_id"),
	}
	result, err := s.Machines.LocalRuntimeStatusFor(r.Context(), wsID, principal.UserID, target)
	s.respondOK(w, r, result, err)
}

// handleCreateLocalRuntimeToken issues a one-time token for the caller's desktop Daemon.
func (s *Server) handleCreateLocalRuntimeToken(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermLocalRuntime)
	if !ok {
		return
	}
	type localTargetBody struct {
		MachineID string `json:"machine_id"`
		DeviceID  string `json:"device_id"`
	}
	body, ok := decodeOptionalJSON[localTargetBody](s, w, r)
	if !ok {
		return
	}
	target := machine.LocalRuntimeTarget{
		MachineID: firstNonEmpty(strings.TrimSpace(body.MachineID), strings.TrimSpace(r.URL.Query().Get("machine_id"))),
		DeviceID:  firstNonEmpty(strings.TrimSpace(body.DeviceID), strings.TrimSpace(r.URL.Query().Get("device_id"))),
	}
	result, err := s.Machines.CreateLocalRuntimeTokenFor(r.Context(), wsID, principal.UserID, target, requestMeta(r))
	s.respondCreated(w, r, result, err)
}

// handleDisconnectLocalRuntime disconnects the caller's targeted desktop device from this workspace.
func (s *Server) handleDisconnectLocalRuntime(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermLocalRuntime)
	if !ok {
		return
	}
	target := machine.LocalRuntimeTarget{
		MachineID: r.URL.Query().Get("machine_id"),
		DeviceID:  r.URL.Query().Get("device_id"),
	}
	result, err := s.Machines.DisconnectLocalRuntimeTarget(r.Context(), wsID, principal.UserID, target, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleRequestToolProbe asks the machine to re-detect its tool catalog on its next heartbeat.
func (s *Server) handleRequestToolProbe(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Machines != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	err := s.Machines.RequestToolProbe(r.Context(), wsID, pathParam(r, "machine_id"))
	s.respondAccepted(w, r, map[string]any{"requested": true}, err)
}

// handleRevokeMachine removes the platform binding for a machine in this workspace.
func (s *Server) handleRevokeMachine(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermMachineRevoke)
	if !ok {
		return
	}
	result, err := s.Machines.Revoke(r.Context(), wsID, pathParam(r, "machine_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleRestoreMachine lifts an administrative revocation block on a desktop machine.
func (s *Server) handleRestoreMachine(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermMachineRevoke)
	if !ok {
		return
	}
	result, err := s.Machines.Restore(r.Context(), wsID, pathParam(r, "machine_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleRenameMachine updates the machine's display name only.
func (s *Server) handleRenameMachine(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermMachineRename)
	if !ok {
		return
	}
	type renameBody struct {
		Name string `json:"name"`
	}
	body, ok := decodeJSON[renameBody](s, w, r)
	if !ok {
		return
	}
	result, err := s.Machines.Rename(r.Context(), wsID, pathParam(r, "machine_id"), body.Name, principal.UserID, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleRequestMachineUpdate writes the desired Daemon version for one or more machines.
func (s *Server) handleRequestMachineUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermMachineUpdate)
	if !ok {
		return
	}
	body, ok := decodeJSON[machine.UpdateRequest](s, w, r)
	if !ok {
		return
	}
	result, err := s.Machines.RequestUpdate(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleGetMachineUpdate returns the bulk update operation and per-machine progress.
func (s *Server) handleGetMachineUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Machines != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	result, err := s.Machines.GetUpdateOperation(r.Context(), wsID, pathParam(r, "operation_id"))
	s.respondOK(w, r, result, err)
}

// handleCancelMachineUpdate withdraws targets not yet activated.
func (s *Server) handleCancelMachineUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Machines != nil, v1.PermMachineUpdate)
	if !ok {
		return
	}
	result, err := s.Machines.CancelUpdateOperation(r.Context(), wsID, pathParam(r, "operation_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleMachineArtifact streams the pinned release artifact using machine credentials.
func (s *Server) handleMachineArtifact(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Machines != nil && s.Installs != nil) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	osName, arch := pathParam(r, "os"), pathParam(r, "arch")
	if osName != credential.OS || arch != credential.Arch {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "platform", "reason": "platform_mismatch"})
		return
	}
	artifact, err := s.Installs.ArtifactForUpdate(r.Context(), osName, arch)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	defer func() { _ = artifact.Body.Close() }()
	serveArtifact(w, r, artifact, false)
}

// handleGetMachineUpdateTarget returns this workspace's Daemon convergence target and threshold.
func (s *Server) handleGetMachineUpdateTarget(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.guard(w, r, s.Machines != nil, v1.PermInfraRead); !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, s.Machines.UpdateTargetInfo())
}
