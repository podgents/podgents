package httpapi

import (
	"net/http"
	"strconv"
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

func (s *Server) respondBotView(w http.ResponseWriter, r *http.Request, view bot.View, err error) {
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.attachBotVirtualDesktop(r, &view)
	s.respondJSON(w, r, http.StatusOK, view)
}

func (s *Server) handleGetBot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	view, err := s.Bots.Get(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
	s.respondBotView(w, r, view, err)
}

func (s *Server) handleUpdateBot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[bot.UpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	view, err := s.Bots.UpdateConfig(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	s.respondBotView(w, r, view, err)
}

func (s *Server) handleEnableBot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeOptionalJSON[bot.UpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	view, err := s.Bots.Enable(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	s.respondBotView(w, r, view, err)
}

func (s *Server) handleDisableBot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	view, err := s.Bots.Disable(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), ifMatch, requestMeta(r))
	s.respondBotView(w, r, view, err)
}

func (s *Server) handlePauseBot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	view, err := s.Bots.Pause(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), ifMatch, requestMeta(r))
	s.respondBotView(w, r, view, err)
}

func (s *Server) handleResumeBot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	view, err := s.Bots.Resume(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), ifMatch, requestMeta(r))
	s.respondBotView(w, r, view, err)
}

func (s *Server) handleWakeBot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeOptionalJSON[bot.WakeInput](s, w, r)
	if !ok {
		return
	}
	wakeup, err := s.Bots.Wake(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	s.respondAccepted(w, r, wakeup, err)
}

func (s *Server) handleGetBotMemory(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	mem, err := s.Bots.GetMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
	s.respondOK(w, r, mem, err)
}

func (s *Server) handleSetBotMemory(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[struct {
		Content string `json:"content"`
	}](s, w, r)
	if !ok {
		return
	}
	mem, err := s.Bots.SetMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body.Content, ifMatch, requestMeta(r))
	s.respondOK(w, r, mem, err)
}

func (s *Server) handleAppendBotMemory(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[struct {
		Content string `json:"content"`
	}](s, w, r)
	if !ok {
		return
	}
	mem, err := s.Bots.AppendMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body.Content, ifMatch, requestMeta(r))
	s.respondOK(w, r, mem, err)
}

func (s *Server) handleClearBotMemory(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	mem, err := s.Bots.ClearMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), ifMatch, requestMeta(r))
	s.respondOK(w, r, mem, err)
}

func (s *Server) handleListBotMemoryEntries(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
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
	s.respondOK(w, r, items, err)
}

func (s *Server) handleCreateBotMemoryEntry(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeJSON[bot.MemoryEntryCreateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Bots.CreateMemoryEntry(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleUpdateBotMemoryEntry(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[bot.MemoryEntryUpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateMemoryEntry(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		pathParam(r, "entry_id"), s.botActor(r), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleDeleteBotMemoryEntry(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	err := s.Bots.DeleteMemoryEntry(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		pathParam(r, "entry_id"), s.botActor(r), requestMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleRecallBotMemory(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeOptionalJSON[bot.MemoryRecallInput](s, w, r)
	if !ok {
		return
	}
	result, err := s.Bots.RecallMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r), body)
	s.respondOK(w, r, result, err)
}

func (s *Server) handleConsolidateBotMemory(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeOptionalJSON[bot.MemoryConsolidateInput](s, w, r)
	if !ok {
		return
	}
	result, err := s.Bots.ConsolidateMemory(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	s.respondOK(w, r, result, err)
}
