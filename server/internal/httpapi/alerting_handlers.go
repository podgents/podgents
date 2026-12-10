package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/alerting"
)

func (s *Server) handleAlertingSummary(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.Alerting.Summary(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAlertingPresets(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, alerting.ListRulePresets())
}

func (s *Server) handleAlertingRulesList(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	principal, _ := principalFrom(r.Context())
	items, err := s.Alerting.ListRules(r.Context(), pathParam(r, "workspace_id"), alerting.RuleFilter{
		ScopeKind: q.Get("scope_kind"),
		ScopeID:   q.Get("scope_id"),
		Builtin:   q.Get("builtin"),
		Severity:  q.Get("severity"),
		Enabled:   q.Get("enabled"),
		Query:     q.Get("q"),
		UserID:    principal.UserID,
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleAlertingRuleGet(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Alerting.GetRule(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "rule_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleAlertingRuleCreate(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.RuleInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	created, err := s.Alerting.CreateRule(r.Context(), pathParam(r, "workspace_id"), kind, actor, body, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAlertingRuleUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.RuleInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	updated, err := s.Alerting.UpdateRule(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "rule_id"), kind, actor, body, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAlertingRuleToggle(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	updated, err := s.Alerting.ToggleRule(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "rule_id"), kind, actor, body.Enabled, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAlertingRuleReset(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	updated, err := s.Alerting.ResetBuiltinRule(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "rule_id"), kind, actor, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAlertingRuleDelete(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	if err := s.Alerting.DeleteRule(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "rule_id"), kind, actor, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAlertingRulePreview(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.RuleInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	out := s.Alerting.PreviewRule(r.Context(), pathParam(r, "workspace_id"), body)
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAlertingEventsList(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	items, err := s.Alerting.ListEvents(r.Context(), pathParam(r, "workspace_id"), alerting.EventFilter{
		Status:    q.Get("status"),
		Severity:  q.Get("severity"),
		ScopeKind: q.Get("scope_kind"),
		ScopeID:   q.Get("scope_id"),
		RuleID:    q.Get("rule_id"),
		Query:     q.Get("q"),
		Limit:     limit,
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleAlertingEventGet(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.Alerting.GetEventDetail(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "event_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAlertingEventMetrics(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	pad, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("pad_minutes")))
	out, err := s.Alerting.EventDrilldownMetrics(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "event_id"), pad)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAlertingEventAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Alerting == nil {
			s.failErr(w, r, s.serviceUnavailable())
			return
		}
		if err := s.authorize(r, v1.PermAlertRespond, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		var body struct {
			Note string `json:"note"`
		}
		if r.Body != nil && r.ContentLength != 0 {
			_ = decodeBody(r, &body)
		}
		kind, actor := actorIdentity(r)
		meta := requestMeta(r)
		out, err := s.Alerting.TransitionEvent(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "event_id"), action, body.Note, kind, actor, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) handleAlertingSilencesList(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	activeOnly := r.URL.Query().Get("active") == "true"
	items, err := s.Alerting.ListSilences(r.Context(), pathParam(r, "workspace_id"), activeOnly)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleAlertingSilenceCreate(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.SilenceInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	created, err := s.Alerting.CreateSilence(r.Context(), pathParam(r, "workspace_id"), kind, actor, body, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAlertingSilenceDelete(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	if err := s.Alerting.ExpireSilence(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "silence_id"), kind, actor, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAlertingSubscriptionsList(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Alerting.ListSubscriptions(r.Context(), pathParam(r, "workspace_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleAlertingSubscriptionUpsert(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.SubscriptionInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	saved, err := s.Alerting.UpsertSubscription(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleAlertingSubscriptionBatch(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.BatchSubscriptionInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	affected, err := s.Alerting.BatchSubscriptions(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"affected": affected})
}

func (s *Server) handleAlertingSubscriptionDelete(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Alerting.DeleteSubscription(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "subscription_id")); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAlertingChannelsList(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Alerting.ListChannels(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"channels": items,
		"catalog":  s.Alerting.Channels().Catalog(),
	})
}

func (s *Server) handleAlertingChannelCreate(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.ChannelInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	created, err := s.Alerting.CreateChannel(r.Context(), pathParam(r, "workspace_id"), kind, actor, body, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAlertingChannelUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body alerting.ChannelInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	updated, err := s.Alerting.UpdateChannel(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "channel_id"), kind, actor, body, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAlertingChannelDelete(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	kind, actor := actorIdentity(r)
	meta := requestMeta(r)
	if err := s.Alerting.DeleteChannel(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "channel_id"), kind, actor, alerting.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAlertingChannelTest(w http.ResponseWriter, r *http.Request) {
	if s.Alerting == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Alerting.TestChannel(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "channel_id"), principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
