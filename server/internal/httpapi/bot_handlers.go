package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/bot"
)

func (s *Server) botActor(r *http.Request) bot.Actor {
	principal, _ := principalFrom(r.Context())
	if principal.Run != nil {
		return bot.Actor{
			Kind:       "agent",
			ID:         principal.Run.AgentID,
			UserID:     principal.Run.OriginUserID,
			RunID:      principal.Run.RunID,
			ManagesAny: s.agentHasPoint(r.Context(), principal.Run, v1.PermAgentManageAny, ""),
			Provenance: principal.Run.Provenance,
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
			RunID:      principal.Run.RunID,
			ManagesAny: true,
			Provenance: principal.Run.Provenance,
		}
	}
	return bot.UserActor(principal.UserID, s.canManageAgents(r))
}

func resolveBotAgentID(r *http.Request) string {
	agentID := pathParam(r, "agent_id")
	if agentID == "self" {
		if principal, ok := principalFrom(r.Context()); ok && principal.Run != nil && principal.Run.AgentID != "" {
			return principal.Run.AgentID
		}
	}
	return agentID
}

func (s *Server) handleGetBot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	view, err := s.Bots.Get(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.attachBotVirtualDesktop(r, &view)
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
	s.attachBotVirtualDesktop(r, &view)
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
	s.attachBotVirtualDesktop(r, &view)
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
	s.attachBotVirtualDesktop(r, &view)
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
	s.attachBotVirtualDesktop(r, &view)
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
	s.attachBotVirtualDesktop(r, &view)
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
	wakeup, err := s.Bots.Wake(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	mem, err := s.Bots.GetMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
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
	mem, err := s.Bots.SetMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	mem, err := s.Bots.AppendMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	mem, err := s.Bots.ClearMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, mem)
}

func (s *Server) handleListBotMemoryEntries(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	filter := bot.MemoryEntryFilter{
		Kind:   strings.TrimSpace(q.Get("kind")),
		Status: strings.TrimSpace(q.Get("status")),
		Tag:    strings.TrimSpace(q.Get("tag")),
		Query:  strings.TrimSpace(q.Get("q")),
	}
	if rawPinned := strings.TrimSpace(q.Get("pinned")); rawPinned != "" {
		b, err := strconv.ParseBool(rawPinned)
		if err != nil {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "pinned", "reason": "invalid_bool"}))
			return
		}
		filter.Pinned = &b
	}
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil || limit < 1 {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "limit", "reason": "invalid_limit"}))
			return
		}
		filter.Limit = limit
	}
	items, err := s.Bots.ListMemoryEntries(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r), filter)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateBotMemoryEntry(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.MemoryEntryCreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Bots.CreateMemoryEntry(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdateBotMemoryEntry(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body bot.MemoryEntryUpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateMemoryEntry(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		pathParam(r, "entry_id"), s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteBotMemoryEntry(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.Bots.DeleteMemoryEntry(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		pathParam(r, "entry_id"), s.botActor(r), requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRecallBotMemory(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.MemoryRecallInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Bots.RecallMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleConsolidateBotMemory(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.MemoryConsolidateInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Bots.ConsolidateMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleListBotTodos(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Bots.ListTodos(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	item, err := s.Bots.CreateTodo(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	item, err := s.Bots.UpdateTodo(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	if err := s.Bots.DeleteTodo(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	items, err := s.Bots.ListFollowups(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	item, err := s.Bots.CreateFollowup(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	item, err := s.Bots.CancelFollowup(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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
	items, err := s.Bots.ListWakeups(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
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

func (s *Server) handleListBotWatchers(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Bots.ListWatchers(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateBotWatcher(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.WatcherCreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Bots.CreateWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdateBotWatcher(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body bot.WatcherUpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "watcher_id"), s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteBotWatcher(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.Bots.DeleteWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "watcher_id"), s.botActorForManage(r), requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunBotWatcher(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	res, async, err := s.Bots.RunWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "watcher_id"), s.botActorForManage(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	status := http.StatusOK
	if async {
		status = http.StatusAccepted
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, status, res)
}

func (s *Server) handleListBotWebhooks(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Bots.ListWebhooks(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateBotWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.WebhookCreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Bots.CreateWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdateBotWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body bot.WebhookUpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteBotWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.Bots.DeleteWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRotateBotWebhookSecret(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	item, err := s.Bots.RotateWebhookSecret(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleTestBotWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.WebhookTestInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	res, err := s.Bots.TestWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, res)
}

func (s *Server) handleReceiveBotWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, bot.MaxWebhookBodyBytes+1))
	if err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "unreadable_body"})
		return
	}
	if len(body) > bot.MaxWebhookBodyBytes {
		apiErr := v1.NewAPIError(codeInvalidArgument, map[string]any{
			"reason":      "webhook_body_too_large",
			"limit_bytes": bot.MaxWebhookBodyBytes,
		})
		apiErr.RequestID = requestID(r.Context())
		apiErr.TraceID = traceID(r.Context())
		setCorrelationHeaders(w, r)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_ = json.NewEncoder(w).Encode(errorEnvelope{Error: apiErr})
		return
	}
	res, err := s.Bots.ReceiveWebhook(r.Context(), pathParam(r, "path_token"), r.Header, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, res)
}

func (s *Server) handleClaimBotWatcher(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil || s.Bots == nil {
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
	cred, err := s.Machines.Authenticate(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	claim, err := s.Bots.ClaimDaemonWatcher(r.Context(), cred.WorkspaceID, cred.MachineID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, claim)
}

func (s *Server) handleReportBotWatcher(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil || s.Bots == nil {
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
	cred, err := s.Machines.Authenticate(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body bot.DaemonWatcherReport
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	res, err := s.Bots.ReportDaemonWatcher(r.Context(), cred.WorkspaceID, cred.MachineID,
		pathParam(r, "watcher_id"), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListBotTakeovers(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListTakeovers(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), bot.TakeoverFilter{
			Status:  strings.TrimSpace(q.Get("status")),
			TopicID: strings.TrimSpace(q.Get("topic_id")),
			Limit:   queryLimit(q.Get("limit")),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleListTopicTakeovers(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListTopicTakeovers(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "topic_id"),
		s.botActor(r), bot.TakeoverFilter{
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

func (s *Server) handleRequestBotTakeover(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.TakeoverCreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Bots.RequestTakeover(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleStartBotTakeover(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	item, err := s.Bots.StartTakeover(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "takeover_id"), s.botActor(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) releaseStageForTakeover(r *http.Request, wsID, agentID, takeoverID, reason string) {
	if s.BotStage == nil {
		return
	}
	if released := s.BotStage.ReleaseControlForTakeover(wsID, agentID, takeoverID, reason); released != nil && s.Bots != nil {
		actor := s.botActor(r)
		s.Bots.WriteStageAudit(r.Context(), wsID, actor.Kind, actor.ID, agentID,
			"bot.stage.control_released", map[string]any{
				"session_id":         released.SessionID,
				"session_name":       released.SessionName,
				"takeover_id":        takeoverID,
				"controller_user_id": released.UserID,
				"reason":             reason,
				"input_count":        released.InputCount,
				"duration_ms":        released.Duration.Milliseconds(),
			}, requestMeta(r))
	}
}

func (s *Server) handleReleaseBotTakeover(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	wsID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	takeoverID := pathParam(r, "takeover_id")
	item, err := s.Bots.ReleaseTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.releaseStageForTakeover(r, wsID, agentID, takeoverID, "takeover_released")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCompleteBotTakeover(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.TakeoverResolveInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	wsID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	takeoverID := pathParam(r, "takeover_id")
	item, err := s.Bots.CompleteTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.releaseStageForTakeover(r, wsID, agentID, takeoverID, "takeover_completed")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleSkipBotTakeover(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.TakeoverResolveInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	wsID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	takeoverID := pathParam(r, "takeover_id")
	item, err := s.Bots.SkipTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.releaseStageForTakeover(r, wsID, agentID, takeoverID, "takeover_skipped")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCancelBotTakeover(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body bot.TakeoverResolveInput
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	wsID := pathParam(r, "workspace_id")
	agentID := resolveBotAgentID(r)
	takeoverID := pathParam(r, "takeover_id")
	item, err := s.Bots.CancelTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.releaseStageForTakeover(r, wsID, agentID, takeoverID, "takeover_cancelled")
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleListBotArchives(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListSessionArchives(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), strings.TrimSpace(q.Get("query")), queryLimit(q.Get("limit")))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleListBotArchiveMessages(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	epoch, err := strconv.Atoi(strings.TrimSpace(pathParam(r, "epoch")))
	if err != nil || epoch < 1 {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "epoch", "reason": "invalid_value"}))
		return
	}
	q := r.URL.Query()
	after, _ := strconv.ParseInt(strings.TrimSpace(q.Get("after_sequence")), 10, 64)
	result, err := s.Bots.ListSessionArchiveMessages(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), epoch, strings.TrimSpace(q.Get("tool")), after, strings.TrimSpace(q.Get("query")), queryLimit(q.Get("limit")))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}
