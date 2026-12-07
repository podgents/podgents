package httpapi

import (
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
)

func (s *Server) botActor(r *http.Request) bot.Actor {
	principal, _ := principalFrom(r.Context())
	if principal.Run != nil {
		return bot.Actor{
			Kind:       "agent",
			ID:         principal.Run.AgentID,
			UserID:     principal.Run.OriginUserID,
			ManagesAny: s.agentHasPoint(r.Context(), principal.Run, v1.PermAgentManageAny, ""),
		}
	}
	return bot.UserActor(principal.UserID, s.canManageAgents(r))
}

func (s *Server) botActorForManage(r *http.Request) bot.Actor {
	principal, _ := principalFrom(r.Context())
	if principal.Run != nil {
		// Manage routes already passed workspace.agent.manage_any (pre-grant or single-use elevation).
		return bot.Actor{
			Kind:       "agent",
			ID:         principal.Run.AgentID,
			UserID:     principal.Run.OriginUserID,
			ManagesAny: true,
		}
	}
	return bot.UserActor(principal.UserID, s.canManageAgents(r))
}

func (s *Server) handleGetBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	view, err := s.Bots.Get(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"), s.botActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleUpdateBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body bot.UpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	view, err := s.Bots.UpdateConfig(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleEnableBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body bot.UpdateInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	view, err := s.Bots.Enable(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleDisableBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	view, err := s.Bots.Disable(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handlePauseBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	view, err := s.Bots.Pause(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleResumeBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	view, err := s.Bots.Resume(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleWakeBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.WakeInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	wakeup, err := s.Bots.Wake(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, wakeup)
}

func (s *Server) handleGetBotMemory(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	mem, err := s.Bots.GetMemory(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"), s.botActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, mem)
}

func (s *Server) handleSetBotMemory(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	mem, err := s.Bots.SetMemory(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), body.Content, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, mem)
}

func (s *Server) handleAppendBotMemory(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	mem, err := s.Bots.AppendMemory(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), body.Content, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, mem)
}

func (s *Server) handleClearBotMemory(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	mem, err := s.Bots.ClearMemory(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, mem)
}

func (s *Server) handleListBotTodos(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Bots.ListTodos(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), strings.TrimSpace(r.URL.Query().Get("status")))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateBotTodo(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.TodoCreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Bots.CreateTodo(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdateBotTodo(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body bot.TodoUpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateTodo(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "todo_id"), s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteBotTodo(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.Bots.DeleteTodo(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "todo_id"), s.botActor(r), requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListBotFollowups(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListFollowups(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), strings.TrimSpace(q.Get("status")), queryLimit(q.Get("limit")))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateBotFollowup(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.FollowupCreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Bots.CreateFollowup(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleCancelBotFollowup(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	item, err := s.Bots.CancelFollowup(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "wakeup_id"), s.botActor(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleListBotWakeups(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListWakeups(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActor(r), bot.WakeupFilter{
			Source: strings.TrimSpace(q.Get("source")),
			Status: strings.TrimSpace(q.Get("status")),
			Limit:  queryLimit(q.Get("limit")),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}
