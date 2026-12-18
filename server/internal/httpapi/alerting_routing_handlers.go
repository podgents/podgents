package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/alerting"
)

func (s *Server) handleAlertingSilencesList(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Alerting.ListSilences(r.Context(), wsID, r.URL.Query().Get("active") == "true")
	s.respondOK(w, r, items, err)
}

func (s *Server) handleAlertingSilenceCreate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.SilenceInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	created, err := s.Alerting.CreateSilence(r.Context(), wsID, kind, actor, body, alertingMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleAlertingSilenceDelete(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	err := s.Alerting.ExpireSilence(r.Context(), wsID, pathParam(r, "silence_id"), kind, actor, alertingMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleAlertingSubscriptionsList(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Alerting.ListSubscriptions(r.Context(), wsID, principal.UserID)
	s.respondOK(w, r, items, err)
}

func (s *Server) handleAlertingSubscriptionUpsert(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.SubscriptionInput](s, w, r)
	if !ok {
		return
	}
	saved, err := s.Alerting.UpsertSubscription(r.Context(), wsID, principal.UserID, body)
	s.respondOK(w, r, saved, err)
}

func (s *Server) handleAlertingSubscriptionBatch(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.BatchSubscriptionInput](s, w, r)
	if !ok {
		return
	}
	affected, err := s.Alerting.BatchSubscriptions(r.Context(), wsID, principal.UserID, body)
	s.respondOK(w, r, map[string]any{"affected": affected}, err)
}

func (s *Server) handleAlertingSubscriptionDelete(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	err := s.Alerting.DeleteSubscription(r.Context(), wsID, principal.UserID, pathParam(r, "subscription_id"))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleAlertingChannelsList(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Alerting.ListChannels(r.Context(), wsID)
	s.respondOK(w, r, map[string]any{"channels": items, "catalog": s.Alerting.Channels().Catalog()}, err)
}

func (s *Server) handleAlertingChannelCreate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.ChannelInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	created, err := s.Alerting.CreateChannel(r.Context(), wsID, kind, actor, body, alertingMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleAlertingChannelUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.ChannelInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	updated, err := s.Alerting.UpdateChannel(r.Context(), wsID, pathParam(r, "channel_id"), kind, actor, body, alertingMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleAlertingChannelDelete(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	err := s.Alerting.DeleteChannel(r.Context(), wsID, pathParam(r, "channel_id"), kind, actor, alertingMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleAlertingChannelTest(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	err := s.Alerting.TestChannel(r.Context(), wsID, pathParam(r, "channel_id"), principal.UserID)
	s.respondOK(w, r, map[string]any{"ok": true}, err)
}
