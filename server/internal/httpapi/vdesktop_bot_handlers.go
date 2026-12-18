package httpapi

import (
	"io"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
)

func (s *Server) authorizeBotVDesktopSelfRun(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	if !s.ready(w, r, s.Bots != nil && s.VDesktopPool != nil) {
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
	if !s.ready(w, r, s.Bots != nil && s.VDesktopPool != nil) {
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
	s.respondOK(w, r, summary, err)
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
		s.respondJSON(w, r, http.StatusOK, map[string]any{"instance": inst})
		return
	}
	s.respondJSON(w, r, http.StatusOK, summary)
}

func (s *Server) handleExecBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, ok := s.authorizeBotVDesktopSelfRun(w, r)
	if !ok {
		return
	}
	type execBody struct {
		Argv           []string `json:"argv"`
		WorkDir        string   `json:"work_dir"`
		Env            []string `json:"env"`
		StdinBase64    string   `json:"stdin_base64"`
		TimeoutSeconds int      `json:"timeout_seconds"`
	}
	body, ok := decodeJSON[execBody](s, w, r)
	if !ok {
		return
	}
	res, inst, err := s.VDesktopPool.ExecForBot(r.Context(), wsID, agentID, body.Argv, body.WorkDir, body.Env, body.StdinBase64, body.TimeoutSeconds)
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{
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
	raw, err := io.ReadAll(io.LimitReader(r.Body, vdesktoppool.MaxCopyPayloadBytes+1))
	if err != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "body"}))
		return
	}
	written, inst, err := s.VDesktopPool.CopyInForBot(r.Context(), wsID, agentID, strings.TrimSpace(r.URL.Query().Get("guest_path")), raw)
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{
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
	data, _, err := s.VDesktopPool.CopyOutForBot(r.Context(), wsID, agentID, strings.TrimSpace(r.URL.Query().Get("guest_path")))
	if err != nil {
		s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
		return
	}
	writeOctetStream(w, r, data)
}

func (s *Server) mutateBotVirtualDesktop(w http.ResponseWriter, r *http.Request, action func(wsID, leaseID string, actor bot.Actor) error) {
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
		if err := action(wsID, lease.ID, actor); err != nil {
			s.failErr(w, r, vdesktoppool.ErrorToAPI(err))
			return
		}
	}
	summary, err := s.VDesktopPool.BotSummary(r.Context(), wsID, agentID)
	s.respondOK(w, r, summary, err)
}

func (s *Server) handleStopBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	s.mutateBotVirtualDesktop(w, r, func(wsID, leaseID string, actor bot.Actor) error {
		_, err := s.VDesktopPool.StopInstance(r.Context(), wsID, leaseID, actor.Kind, actor.ID, requestMeta(r))
		return err
	})
}

func (s *Server) handleResetBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	s.mutateBotVirtualDesktop(w, r, func(wsID, leaseID string, actor bot.Actor) error {
		_, err := s.VDesktopPool.ResetInstance(r.Context(), wsID, leaseID, actor.Kind, actor.ID, requestMeta(r))
		return err
	})
}

func (s *Server) handleReleaseBotVirtualDesktop(w http.ResponseWriter, r *http.Request) {
	s.mutateBotVirtualDesktop(w, r, func(wsID, leaseID string, actor bot.Actor) error {
		return s.VDesktopPool.ReleaseInstance(r.Context(), wsID, leaseID, actor.Kind, actor.ID, "bot_release", requestMeta(r))
	})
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
