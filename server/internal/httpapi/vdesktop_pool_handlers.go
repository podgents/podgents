package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
)

func vdesktopActor(principal auth.Principal) (string, string) {
	if principal.Run != nil {
		return "agent", principal.Run.AgentID
	}
	return "user", principal.UserID
}

func (s *Server) authenticateVDesktopMachine(w http.ResponseWriter, r *http.Request, requireIdem bool) (string, string, bool) {
	if !s.ready(w, r, s.Machines != nil && s.VDesktopPool != nil) {
		return "", "", false
	}
	if requireIdem {
		if _, ok := s.idempotencyKey(r); !ok {
			s.fail(w, r, codeInvalidArgument, map[string]any{
				"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
			})
			return "", "", false
		}
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return "", "", false
	}
	cred, err := s.Machines.Authenticate(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
		return "", "", false
	}
	return cred.WorkspaceID, cred.MachineID, true
}

func (s *Server) handleClaimVDesktopCommand(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateVDesktopMachine(w, r, true)
	if !ok {
		return
	}
	type claimBody struct {
		WaitSeconds *int `json:"wait_seconds"`
	}
	body, ok := decodeOptionalJSON[claimBody](s, w, r)
	if !ok {
		return
	}
	wait := 25 * time.Second
	if body.WaitSeconds != nil {
		wait = max(0, time.Duration(*body.WaitSeconds)*time.Second)
	}
	cmd, err := s.VDesktopPool.Relay().Claim(r.Context(), wsID, machineID, wait)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"command": cmd})
}

func (s *Server) handleDownloadVDesktopPayload(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateVDesktopMachine(w, r, false)
	if !ok {
		return
	}
	data, err := s.VDesktopPool.Relay().InputPayload(wsID, machineID, pathParam(r, "command_id"))
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	writeOctetStream(w, r, data)
}

func (s *Server) handleUploadVDesktopPayload(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateVDesktopMachine(w, r, false)
	if !ok {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, vdesktoppool.MaxCopyPayloadBytes+1))
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "body"}))
		return
	}
	if int64(len(raw)) > vdesktoppool.MaxCopyPayloadBytes {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "body", "reason": "file_too_large", "max_bytes": vdesktoppool.MaxCopyPayloadBytes,
		}))
		return
	}
	if err := s.VDesktopPool.Relay().SetOutputPayload(wsID, machineID, pathParam(r, "command_id"), raw); err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"ok": true, "size_bytes": len(raw)})
}

func (s *Server) handlePostVDesktopResult(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateVDesktopMachine(w, r, true)
	if !ok {
		return
	}
	res, ok := decodeJSON[v1.VirtualDesktopCommandResult](s, w, r)
	if !ok {
		return
	}
	if err := s.VDesktopPool.Relay().Complete(wsID, machineID, pathParam(r, "command_id"), res); err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetMachineVirtualDesktopPool(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.VDesktopPool != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	out, err := s.VDesktopPool.GetMachinePool(r.Context(), wsID, pathParam(r, "machine_id"))
	s.respondOK(w, r, out, err)
}

func (s *Server) handleSaveMachineVirtualDesktopPool(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.VDesktopPool != nil, v1.PermMachineVirtualDesktop)
	if !ok {
		return
	}
	type poolBody struct {
		Enabled             *bool  `json:"enabled"`
		MaxInstances        int    `json:"max_instances"`
		CPUsPerDesktop      int    `json:"cpus_per_desktop"`
		MemoryMiBPerDesktop int    `json:"memory_mib_per_desktop"`
		ShmSizeMiB          int    `json:"shm_size_mib"`
		PidsLimit           int    `json:"pids_limit"`
		Resolution          string `json:"resolution"`
		Image               string `json:"image"`
		IdleSleepMinutes    *int   `json:"idle_sleep_minutes"`
		Revision            *int64 `json:"revision"`
	}
	body, ok := decodeJSON[poolBody](s, w, r)
	if !ok {
		return
	}
	if body.Enabled == nil || body.Revision == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "virtual_desktop_pool"}))
		return
	}
	idle := v1.DefaultVirtualDesktopIdleSleepMinutes
	if body.IdleSleepMinutes != nil {
		idle = *body.IdleSleepMinutes
	}
	actorKind, actorID := vdesktopActor(principal)
	out, err := s.VDesktopPool.SaveMachinePool(r.Context(), wsID, pathParam(r, "machine_id"),
		actorKind, actorID, v1.VirtualDesktopPoolSettings{
			Enabled:             *body.Enabled,
			MaxInstances:        body.MaxInstances,
			CPUsPerDesktop:      body.CPUsPerDesktop,
			MemoryMiBPerDesktop: body.MemoryMiBPerDesktop,
			ShmSizeMiB:          body.ShmSizeMiB,
			PidsLimit:           body.PidsLimit,
			Resolution:          body.Resolution,
			Image:               body.Image,
			IdleSleepMinutes:    idle,
		}, *body.Revision, requestMeta(r))
	s.respondOK(w, r, out, err)
}

func (s *Server) handleListVirtualDesktops(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.VDesktopPool != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	out, err := s.VDesktopPool.ListWorkspacePool(r.Context(), wsID, strings.TrimSpace(r.URL.Query().Get("machine_id")))
	s.respondOK(w, r, out, err)
}

func (s *Server) handleStopVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.VDesktopPool != nil, v1.PermMachineVirtualDesktop)
	if !ok {
		return
	}
	actorKind, actorID := vdesktopActor(principal)
	inst, err := s.VDesktopPool.StopInstance(r.Context(), wsID, pathParam(r, "desktop_id"), actorKind, actorID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, inst)
}

func (s *Server) handleResetVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.VDesktopPool != nil, v1.PermMachineVirtualDesktop)
	if !ok {
		return
	}
	actorKind, actorID := vdesktopActor(principal)
	inst, err := s.VDesktopPool.ResetInstance(r.Context(), wsID, pathParam(r, "desktop_id"), actorKind, actorID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, inst)
}

func (s *Server) handleUpgradeVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.VDesktopPool != nil, v1.PermMachineVirtualDesktop)
	if !ok {
		return
	}
	type upgradeBody struct {
		Image     string `json:"image"`
		ForcePull bool   `json:"force_pull"`
	}
	body, ok := decodeOptionalJSON[upgradeBody](s, w, r)
	if !ok {
		return
	}
	actorKind, actorID := vdesktopActor(principal)
	inst, err := s.VDesktopPool.UpgradeInstance(r.Context(), wsID, pathParam(r, "desktop_id"),
		actorKind, actorID, body.Image, body.ForcePull, requestMeta(r))
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, inst)
}

func (s *Server) handleReleaseVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.VDesktopPool != nil, v1.PermMachineVirtualDesktop)
	if !ok {
		return
	}
	actorKind, actorID := vdesktopActor(principal)
	if err := s.VDesktopPool.ReleaseInstance(r.Context(), wsID, pathParam(r, "desktop_id"), actorKind, actorID, "admin_release", requestMeta(r)); err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"released": true})
}

func writeOctetStream(w http.ResponseWriter, r *http.Request, data []byte) {
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
