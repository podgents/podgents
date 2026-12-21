package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
)

func (s *Server) handleListBotTodos(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	items, err := s.Bots.ListTodos(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), strings.TrimSpace(r.URL.Query().Get("status")))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleCreateBotTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeJSON[bot.TodoCreateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Bots.CreateTodo(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleUpdateBotTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[bot.TodoUpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateTodo(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		pathParam(r, "todo_id"), s.botActor(r), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleDeleteBotTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	err := s.Bots.DeleteTodo(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		pathParam(r, "todo_id"), s.botActor(r), requestMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleListBotFollowups(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListFollowups(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), strings.TrimSpace(q.Get("status")), queryLimit(q.Get("limit")))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleCreateBotFollowup(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeJSON[bot.FollowupCreateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Bots.CreateFollowup(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleCancelBotFollowup(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	item, err := s.Bots.CancelFollowup(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		pathParam(r, "wakeup_id"), s.botActor(r), requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleListBotWakeups(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListWakeups(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), bot.WakeupFilter{
			Source: strings.TrimSpace(q.Get("source")),
			Status: strings.TrimSpace(q.Get("status")),
			Limit:  queryLimit(q.Get("limit")),
		})
	s.respondOK(w, r, items, err)
}

func (s *Server) handleListBotWatchers(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	items, err := s.Bots.ListWatchers(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleCreateBotWatcher(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeJSON[bot.WatcherCreateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Bots.CreateWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleUpdateBotWatcher(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[bot.WatcherUpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "watcher_id"), s.botActorForManage(r), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleDeleteBotWatcher(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	err := s.Bots.DeleteWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "watcher_id"), s.botActorForManage(r), requestMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleRunBotWatcher(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	res, async, err := s.Bots.RunWatcher(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "watcher_id"), s.botActorForManage(r), requestMeta(r))
	status := http.StatusOK
	if async {
		status = http.StatusAccepted
	}
	s.respond(w, r, status, res, err)
}

func (s *Server) handleClaimBotWatcher(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Machines != nil && s.Bots != nil) {
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key"})
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	claim, err := s.Bots.ClaimDaemonWatcher(r.Context(), cred.WorkspaceID, cred.MachineID)
	s.respondOK(w, r, claim, err)
}

func (s *Server) handleReportBotWatcher(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Machines != nil && s.Bots != nil) {
		return
	}
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key"})
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[bot.DaemonWatcherReport](s, w, r)
	if !ok {
		return
	}
	res, err := s.Bots.ReportDaemonWatcher(r.Context(), cred.WorkspaceID, cred.MachineID, pathParam(r, "watcher_id"), body, requestMeta(r))
	s.respondOK(w, r, res, err)
}

func (s *Server) handleListBotArchives(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListSessionArchives(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), strings.TrimSpace(q.Get("query")), queryLimit(q.Get("limit")))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleListBotArchiveMessages(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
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
	s.respondOK(w, r, result, err)
}
