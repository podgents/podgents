package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
)

func (s *Server) authenticateVDesktopMachine(w http.ResponseWriter, r *http.Request, requireIdem bool) (string, string, bool) {
	if s.Machines == nil || s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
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
	var body struct {
		WaitSeconds *int `json:"wait_seconds"`
	}
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	wait := 25 * time.Second
	if body.WaitSeconds != nil {
		wait = time.Duration(*body.WaitSeconds) * time.Second
		if wait < 0 {
			wait = 0
		}
	}
	cmd, err := s.VDesktopPool.Relay().Claim(r.Context(), wsID, machineID, wait)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"command": cmd})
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
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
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
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "size_bytes": len(raw)})
}

func (s *Server) handlePostVDesktopResult(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateVDesktopMachine(w, r, true)
	if !ok {
		return
	}
	var res v1.VirtualDesktopCommandResult
	if err := decodeBody(r, &res); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.VDesktopPool.Relay().Complete(wsID, machineID, pathParam(r, "command_id"), res); err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetMachineVirtualDesktopPool(w http.ResponseWriter, r *http.Request) {
	if s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.VDesktopPool.GetMachinePool(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "machine_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSaveMachineVirtualDesktopPool(w http.ResponseWriter, r *http.Request) {
	if s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineVirtualDesktop, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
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
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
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
	settings := v1.VirtualDesktopPoolSettings{
		Enabled:             *body.Enabled,
		MaxInstances:        body.MaxInstances,
		CPUsPerDesktop:      body.CPUsPerDesktop,
		MemoryMiBPerDesktop: body.MemoryMiBPerDesktop,
		ShmSizeMiB:          body.ShmSizeMiB,
		PidsLimit:           body.PidsLimit,
		Resolution:          body.Resolution,
		Image:               body.Image,
		IdleSleepMinutes:    idle,
	}
	principal, _ := principalFrom(r.Context())
	actorKind, actorID := "user", principal.UserID
	if principal.Run != nil {
		actorKind, actorID = "agent", principal.Run.AgentID
	}
	out, err := s.VDesktopPool.SaveMachinePool(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "machine_id"),
		actorKind, actorID, settings, *body.Revision, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListVirtualDesktops(w http.ResponseWriter, r *http.Request) {
	if s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	machineID := strings.TrimSpace(r.URL.Query().Get("machine_id"))
	out, err := s.VDesktopPool.ListWorkspacePool(r.Context(), pathParam(r, "workspace_id"), machineID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleStopVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	if s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineVirtualDesktop, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	actorKind, actorID := "user", principal.UserID
	if principal.Run != nil {
		actorKind, actorID = "agent", principal.Run.AgentID
	}
	inst, err := s.VDesktopPool.StopInstance(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "desktop_id"), actorKind, actorID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleResetVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	if s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineVirtualDesktop, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	actorKind, actorID := "user", principal.UserID
	if principal.Run != nil {
		actorKind, actorID = "agent", principal.Run.AgentID
	}
	inst, err := s.VDesktopPool.ResetInstance(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "desktop_id"), actorKind, actorID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleUpgradeVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	if s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineVirtualDesktop, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Image     string `json:"image"`
		ForcePull bool   `json:"force_pull"`
	}
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	actorKind, actorID := "user", principal.UserID
	if principal.Run != nil {
		actorKind, actorID = "agent", principal.Run.AgentID
	}
	inst, err := s.VDesktopPool.UpgradeInstance(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "desktop_id"),
		actorKind,
		actorID,
		body.Image,
		body.ForcePull,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleReleaseVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	if s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermMachineVirtualDesktop, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	actorKind, actorID := "user", principal.UserID
	if principal.Run != nil {
		actorKind, actorID = "agent", principal.Run.AgentID
	}
	if err := s.VDesktopPool.ReleaseInstance(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "desktop_id"), actorKind, actorID, "admin_release", requestMeta(r)); err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"released": true})
}

func (s *Server) authorizeBotVDesktopSelfRun(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	if s.Bots == nil || s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return "", "", false
	}
	principal, ok := principalFrom(r.Context())
	if !ok || principal.Run == nil {
		s.fail(w, r, codeForbidden, map[string]any{"reason": "bot_run_only"})
		return "", "", false
	}
	wsID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	if principal.Run.AgentID != agentID {
		s.fail(w, r, codeForbidden, map[string]any{"reason": "bot_self_only"})
		return "", "", false
	}
	if _, err := s.Bots.AuthorizeVirtualDesktop(r.Context(), wsID, agentID, s.botActor(r), true); err != nil {
		s.failErr(w, r, err)
		return "", "", false
	}
	return wsID, agentID, true
}

func (s *Server) authorizeBotVDesktopAccess(w http.ResponseWriter, r *http.Request, manageRequired bool) (string, string, bot.Actor, bool) {
	if s.Bots == nil || s.VDesktopPool == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return "", "", bot.Actor{}, false
	}
	wsID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	actor := s.botActor(r)
	if manageRequired && actor.Kind == "user" && s.authorize(r, v1.PermMachineVirtualDesktop, "") == nil {
		actor.ManagesAny = true
	}
	if _, err := s.Bots.AuthorizeVirtualDesktop(r.Context(), wsID, agentID, actor, manageRequired); err != nil {
		s.failErr(w, r, err)
		return "", "", bot.Actor{}, false
	}
	return wsID, agentID, actor, true
}

func (s *Server) handleGetBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, _, ok := s.authorizeBotVDesktopAccess(w, r, false)
	if !ok {
		return
	}
	summary, err := s.VDesktopPool.BotSummary(r.Context(), wsID, agentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleAcquireBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, _, ok := s.authorizeBotVDesktopAccess(w, r, true)
	if !ok {
		return
	}
	inst, err := s.VDesktopPool.AcquireForBot(r.Context(), wsID, agentID, true)
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	summary, sErr := s.VDesktopPool.BotSummary(r.Context(), wsID, agentID)
	if sErr != nil {
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, map[string]any{"instance": inst})
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleExecBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, ok := s.authorizeBotVDesktopSelfRun(w, r)
	if !ok {
		return
	}
	var body struct {
		Argv           []string `json:"argv"`
		WorkDir        string   `json:"work_dir"`
		Env            []string `json:"env"`
		StdinBase64    string   `json:"stdin_base64"`
		TimeoutSeconds int      `json:"timeout_seconds"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	res, inst, err := s.VDesktopPool.ExecForBot(r.Context(), wsID, agentID, body.Argv, body.WorkDir, body.Env, body.StdinBase64, body.TimeoutSeconds)
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"desktop_id":    inst.ID,
		"machine_id":    inst.MachineID,
		"ok":            res.OK,
		"exit_code":     res.ExitCode,
		"stdout_base64": res.StdoutBase64,
		"stderr_base64": res.StderrBase64,
		"truncated":     res.Truncated,
		"error_code":    res.ErrorCode,
		"error_detail":  res.ErrorDetail,
	})
}

func (s *Server) handleCopyInBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, ok := s.authorizeBotVDesktopSelfRun(w, r)
	if !ok {
		return
	}
	guestPath := strings.TrimSpace(r.URL.Query().Get("guest_path"))
	raw, err := io.ReadAll(io.LimitReader(r.Body, vdesktoppool.MaxCopyPayloadBytes+1))
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "body"}))
		return
	}
	written, inst, err := s.VDesktopPool.CopyInForBot(r.Context(), wsID, agentID, guestPath, raw)
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"desktop_id": inst.ID,
		"size_bytes": written,
	})
}

func (s *Server) handleCopyOutBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, ok := s.authorizeBotVDesktopSelfRun(w, r)
	if !ok {
		return
	}
	guestPath := strings.TrimSpace(r.URL.Query().Get("guest_path"))
	data, _, err := s.VDesktopPool.CopyOutForBot(r.Context(), wsID, agentID, guestPath)
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleStopBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, actor, ok := s.authorizeBotVDesktopAccess(w, r, true)
	if !ok {
		return
	}
	lease, err := s.VDesktopPool.ActiveLeaseForBot(r.Context(), wsID, agentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if lease != nil {
		if _, err := s.VDesktopPool.StopInstance(r.Context(), wsID, lease.ID, actor.Kind, actor.ID, requestMeta(r)); err != nil {
			s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
			return
		}
	}
	summary, err := s.VDesktopPool.BotSummary(r.Context(), wsID, agentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleResetBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, actor, ok := s.authorizeBotVDesktopAccess(w, r, true)
	if !ok {
		return
	}
	lease, err := s.VDesktopPool.ActiveLeaseForBot(r.Context(), wsID, agentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if lease != nil {
		if _, err := s.VDesktopPool.ResetInstance(r.Context(), wsID, lease.ID, actor.Kind, actor.ID, requestMeta(r)); err != nil {
			s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
			return
		}
	}
	summary, err := s.VDesktopPool.BotSummary(r.Context(), wsID, agentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleReleaseBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, actor, ok := s.authorizeBotVDesktopAccess(w, r, true)
	if !ok {
		return
	}
	lease, err := s.VDesktopPool.ActiveLeaseForBot(r.Context(), wsID, agentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if lease != nil {
		if err := s.VDesktopPool.ReleaseInstance(r.Context(), wsID, lease.ID, actor.Kind, actor.ID, "bot_release", requestMeta(r)); err != nil {
			s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
			return
		}
	}
	summary, err := s.VDesktopPool.BotSummary(r.Context(), wsID, agentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) attachBotVirtualDesktop(r *http.Request, view *bot.View) {
	if s == nil || s.VDesktopPool == nil || view == nil {
		return
	}
	summary, err := s.VDesktopPool.BotSummary(r.Context(), view.WorkspaceID, view.AgentID)
	if err == nil {
		view.Status.VirtualDesktop = &summary
	}
}
