package httpapi

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/machine"
)

// handleMachineEnroll exchanges a one-time connect token for machine credentials. This is the Daemon bootstrap endpoint:
// it only accepts workspace-bound connect tokens, not user sessions; machine credentials appear only once in the response.
func (s *Server) handleMachineEnroll(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	// The bootstrap endpoint also requires an idempotency key so transport retries are recognizable;
	// responses containing machine credentials are not cached, so a replay returns conflict instead of reissuing them.
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	var body machine.EnrollInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Machines.Enroll(r.Context(), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, result)
}

// handleMachineHeartbeat receives periodic Daemon reports. The credential is a machine token, which is not interchangeable with a user session.
func (s *Server) handleMachineHeartbeat(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return
	}
	var body machine.HeartbeatInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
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
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleClaimSkillProbe lets a Daemon claim a runtime skill probe request; requested=false when there is none.
func (s *Server) handleClaimSkillProbe(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return
	}
	result, err := s.Machines.ClaimSkillProbe(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleReportSkillProbe stores the skill snapshot a Daemon reports from an on-demand probe.
func (s *Server) handleReportSkillProbe(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return
	}
	var body machine.SkillProbeReport
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.Machines.ReportSkillProbe(r.Context(), token, body); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleListMachines returns the workspace's machine registrations; readable by any member, credentials are never echoed.
func (s *Server) handleListMachines(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Machines.List(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

// handleCreateConnectToken creates a time-limited, workspace-bound connect token (admin permission).
func (s *Server) handleCreateConnectToken(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineConnect, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Machines.CreateConnectToken(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, result)
}

// handleGetLocalRuntimeStatus reports the control-plane enrollment/revocation state of the caller's desktop device.
func (s *Server) handleGetLocalRuntimeStatus(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermLocalRuntime, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	target := machine.LocalRuntimeTarget{
		MachineID: r.URL.Query().Get("machine_id"),
		DeviceID:  r.URL.Query().Get("device_id"),
	}
	result, err := s.Machines.LocalRuntimeStatusFor(r.Context(), pathParam(r, "workspace_id"), principal.UserID, target)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleCreateLocalRuntimeToken issues a one-time token for the Daemon bundled with the desktop app.
// Any member with the local-runtime permission can turn on their own computer; it never reveals
// another user's device and only binds the caller.
func (s *Server) handleCreateLocalRuntimeToken(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermLocalRuntime, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		MachineID string `json:"machine_id"`
		DeviceID  string `json:"device_id"`
	}
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	target := machine.LocalRuntimeTarget{
		MachineID: strings.TrimSpace(body.MachineID),
		DeviceID:  strings.TrimSpace(body.DeviceID),
	}
	if target.MachineID == "" {
		target.MachineID = strings.TrimSpace(r.URL.Query().Get("machine_id"))
	}
	if target.DeviceID == "" {
		target.DeviceID = strings.TrimSpace(r.URL.Query().Get("device_id"))
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Machines.CreateLocalRuntimeTokenFor(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, target, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, result)
}

// handleDisconnectLocalRuntime disconnects the caller's targeted desktop device from this workspace.
func (s *Server) handleDisconnectLocalRuntime(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermLocalRuntime, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	target := machine.LocalRuntimeTarget{
		MachineID: r.URL.Query().Get("machine_id"),
		DeviceID:  r.URL.Query().Get("device_id"),
	}
	result, err := s.Machines.DisconnectLocalRuntimeTarget(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, target, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRequestToolProbe asks the machine to re-detect its tool catalog (the model picker refresh button).
// It only marks the request; the result still arrives with the Daemon's next heartbeat.
func (s *Server) handleRequestToolProbe(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.Machines.RequestToolProbe(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "machine_id")); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"requested": true})
}

// handleRevokeMachine removes the platform binding; it does not destroy the real machine or affect other workspaces' registrations on it.
func (s *Server) handleRevokeMachine(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineRevoke, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Machines.Revoke(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "machine_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRestoreMachine lifts an administrative revocation block on a desktop machine so its owner can reconnect.
func (s *Server) handleRestoreMachine(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineRevoke, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Machines.Restore(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "machine_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRenameMachine changes the machine's display name only; the hostname and real machine are unchanged.
func (s *Server) handleRenameMachine(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineRename, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Machines.Rename(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "machine_id"), body.Name, principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRequestMachineUpdate writes the desired Daemon version (bulk or single machine).
//
// Requires infra.machine.update (admin) because it restarts the daemon on target machines.
// Results are returned per machine with accept/skip reasons, not a vague overall success.
func (s *Server) handleRequestMachineUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineUpdate, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	var body machine.UpdateRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Machines.RequestUpdate(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleGetMachineUpdate returns the bulk operation and per-machine progress; member-readable, same level as the machine list.
func (s *Server) handleGetMachineUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Machines.GetUpdateOperation(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "operation_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleCancelMachineUpdate withdraws targets not yet activated; activated machines can only be recovered by rollback, so cancellation is not faked.
func (s *Server) handleCancelMachineUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineUpdate, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Machines.CancelUpdateOperation(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "operation_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleMachineArtifact streams the artifact for the current pinned release using machine credentials.
//
// Separate from /install/artifacts: that path accepts one-time connect tokens, this one registered machines;
// both share the same pinned version and allowlist, there is no second artifact source.
func (s *Server) handleMachineArtifact(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil || s.Installs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	osName := pathParam(r, "os")
	arch := pathParam(r, "arch")
	if osName != credential.OS || arch != credential.Arch {
		// A machine may only fetch its own platform's artifact: cross-platform downloads would mask registration errors.
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "platform", "reason": "platform_mismatch",
		})
		return
	}
	artifact, err := s.Installs.ArtifactForUpdate(r.Context(), osName, arch)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	defer func() { _ = artifact.Body.Close() }()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", "attachment; filename="+artifact.Name)
	w.Header().Set("Content-Length", strconv.FormatInt(artifact.Size, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-PodGents-Artifact-Version", artifact.Version)
	w.Header().Set("X-PodGents-Artifact-Sha256", artifact.SHA256)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, artifact.Body)
}

// handleGetMachineUpdateTarget returns this workspace's Daemon convergence target and threshold (member-readable).
func (s *Server) handleGetMachineUpdateTarget(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, s.Machines.UpdateTargetInfo())
}
