package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
)

// --- Bot Webhooks ---

func (s *Server) handleListBotWebhooks(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	items, err := s.Bots.ListWebhooks(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r), s.botActor(r))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleCreateBotWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeJSON[bot.WebhookCreateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Bots.CreateWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		s.botActorForManage(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.respondJSON(w, r, http.StatusCreated, item)
}

func (s *Server) handleUpdateBotWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[bot.WebhookUpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	item, err := s.Bots.UpdateWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleDeleteBotWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	err := s.Bots.DeleteWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), requestMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleRotateBotWebhookSecret(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	item, err := s.Bots.RotateWebhookSecret(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.respondJSON(w, r, http.StatusOK, item)
}

func (s *Server) handleTestBotWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeOptionalJSON[bot.WebhookTestInput](s, w, r)
	if !ok {
		return
	}
	res, err := s.Bots.TestWebhook(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "webhook_id"), s.botActorForManage(r), body, requestMeta(r))
	s.respondAccepted(w, r, res, err)
}

func (s *Server) handleReceiveBotWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, bot.MaxWebhookBodyBytes+1))
	if err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "unreadable_body"})
		return
	}
	if len(body) > bot.MaxWebhookBodyBytes {
		apiErr := v1.NewAPIError(codeInvalidArgument, map[string]any{
			"reason": "webhook_body_too_large", "limit_bytes": bot.MaxWebhookBodyBytes,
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
	s.respondAccepted(w, r, res, err)
}

// --- Bot Takeovers ---

func (s *Server) handleListBotTakeovers(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListTakeovers(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), bot.TakeoverFilter{
			Status:  strings.TrimSpace(q.Get("status")),
			TopicID: strings.TrimSpace(q.Get("topic_id")),
			Limit:   queryLimit(q.Get("limit")),
		})
	s.respondOK(w, r, items, err)
}

func (s *Server) handleListTopicTakeovers(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	q := r.URL.Query()
	items, err := s.Bots.ListTopicTakeovers(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "topic_id"),
		s.botActor(r), bot.TakeoverFilter{
			Status: strings.TrimSpace(q.Get("status")),
			Limit:  queryLimit(q.Get("limit")),
		})
	s.respondOK(w, r, items, err)
}

func (s *Server) handleRequestBotTakeover(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeJSON[bot.TakeoverCreateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Bots.RequestTakeover(r.Context(), pathParam(r, "workspace_id"), resolveBotAgentID(r),
		s.botActor(r), body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleStartBotTakeover(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	item, err := s.Bots.StartTakeover(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		pathParam(r, "takeover_id"), s.botActor(r), requestMeta(r))
	s.respondOK(w, r, item, err)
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
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	wsID, agentID, takeoverID := pathParam(r, "workspace_id"), pathParam(r, "agent_id"), pathParam(r, "takeover_id")
	item, err := s.Bots.ReleaseTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.releaseStageForTakeover(r, wsID, agentID, takeoverID, "takeover_released")
	s.respondJSON(w, r, http.StatusOK, item)
}

func (s *Server) handleCompleteBotTakeover(w http.ResponseWriter, r *http.Request) {
	s.handleResolveTakeover(w, r, pathParam(r, "agent_id"), "complete")
}

func (s *Server) handleSkipBotTakeover(w http.ResponseWriter, r *http.Request) {
	s.handleResolveTakeover(w, r, pathParam(r, "agent_id"), "skip")
}

func (s *Server) handleCancelBotTakeover(w http.ResponseWriter, r *http.Request) {
	s.handleResolveTakeover(w, r, resolveBotAgentID(r), "cancel")
}

func (s *Server) handleResolveTakeover(w http.ResponseWriter, r *http.Request, agentID, action string) {
	if !s.ready(w, r, s.Bots != nil) {
		return
	}
	body, ok := decodeOptionalJSON[bot.TakeoverResolveInput](s, w, r)
	if !ok {
		return
	}
	wsID, takeoverID := pathParam(r, "workspace_id"), pathParam(r, "takeover_id")
	var (
		item   bot.Takeover
		err    error
		reason string
	)
	switch action {
	case "complete":
		item, err = s.Bots.CompleteTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), body, requestMeta(r))
		reason = "takeover_completed"
	case "skip":
		item, err = s.Bots.SkipTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), body, requestMeta(r))
		reason = "takeover_skipped"
	default:
		item, err = s.Bots.CancelTakeover(r.Context(), wsID, agentID, takeoverID, s.botActor(r), body, requestMeta(r))
		reason = "takeover_cancelled"
	}
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.releaseStageForTakeover(r, wsID, agentID, takeoverID, reason)
	s.respondJSON(w, r, http.StatusOK, item)
}
