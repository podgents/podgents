package httpapi

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/alerting"
)

// alertingReadScope resolves whether the caller has workspace-wide infra.read or app-scoped read permissions.
func (s *Server) alertingReadScope(r *http.Request) (hasInfra bool, allApps bool, allowedAppIDs []string, err error) {
	if s.can(r, v1.PermInfraRead, "") {
		return true, true, nil, nil
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		return false, false, nil, v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	if principal.Run != nil {
		if s.Agents == nil {
			return false, false, nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
		}
		run := principal.Run
		seen := map[string]bool{}
		for _, pt := range []v1.PermissionPoint{v1.PermAppRead, v1.PermAppMetrics} {
			allowed, all, ids, checkErr := s.Agents.AppScopeForPoint(r.Context(), run.WorkspaceID, run.AgentID, run.OriginUserID, pt)
			if checkErr != nil || !allowed {
				continue
			}
			if all {
				return false, true, nil, nil
			}
			for _, id := range ids {
				if !seen[id] {
					seen[id] = true
					allowedAppIDs = append(allowedAppIDs, id)
				}
			}
		}
		if len(allowedAppIDs) > 0 {
			return false, false, allowedAppIDs, nil
		}
		return false, false, nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return false, false, nil, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	hasAppPerm := v1.HasPermission(membership.Permissions, v1.PermAppRead) || v1.HasPermission(membership.Permissions, v1.PermAppMetrics)
	if hasAppPerm {
		if membership.Role != v1.RoleMember {
			return false, true, nil, nil
		}
		if len(membership.AppIDs) > 0 {
			return false, false, append([]string(nil), membership.AppIDs...), nil
		}
	}
	return false, false, nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
}

func canAccessAppScope(hasInfra, allApps bool, allowedAppIDs []string, scopeKind, scopeID string) bool {
	if hasInfra {
		return true
	}
	if scopeKind != alerting.ScopeApp || strings.TrimSpace(scopeID) == "" {
		return false
	}
	if allApps {
		return true
	}
	return slices.Contains(allowedAppIDs, scopeID)
}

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
	hasInfra, allApps, allowedAppIDs, err := s.alertingReadScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	scopeKind := strings.TrimSpace(q.Get("scope_kind"))
	scopeID := strings.TrimSpace(q.Get("scope_id"))
	var filterAppIDs []string
	if !hasInfra {
		if scopeKind != "" && scopeKind != "all" && scopeKind != alerting.ScopeApp {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)}))
			return
		}
		scopeKind = alerting.ScopeApp
		if scopeID != "" {
			if !canAccessAppScope(false, allApps, allowedAppIDs, alerting.ScopeApp, scopeID) {
				s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermAppRead)}))
				return
			}
		} else if !allApps {
			filterAppIDs = allowedAppIDs
		}
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Alerting.ListRules(r.Context(), pathParam(r, "workspace_id"), alerting.RuleFilter{
		ScopeKind:     scopeKind,
		ScopeID:       scopeID,
		Builtin:       q.Get("builtin"),
		Severity:      q.Get("severity"),
		Enabled:       q.Get("enabled"),
		Query:         q.Get("q"),
		UserID:        principal.UserID,
		AllowedAppIDs: filterAppIDs,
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
	hasInfra, allApps, allowedAppIDs, err := s.alertingReadScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Alerting.GetRule(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "rule_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !canAccessAppScope(hasInfra, allApps, allowedAppIDs, item.ScopeKind, item.ScopeID) {
		s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)}))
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
	hasInfra, allApps, allowedAppIDs, err := s.alertingReadScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	scopeKind := strings.TrimSpace(q.Get("scope_kind"))
	scopeID := strings.TrimSpace(q.Get("scope_id"))
	var filterAppIDs []string
	if !hasInfra {
		if scopeKind != "" && scopeKind != "all" && scopeKind != alerting.ScopeApp {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)}))
			return
		}
		scopeKind = alerting.ScopeApp
		if scopeID != "" {
			if !canAccessAppScope(false, allApps, allowedAppIDs, alerting.ScopeApp, scopeID) {
				s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermAppRead)}))
				return
			}
		} else if !allApps {
			filterAppIDs = allowedAppIDs
		}
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	items, err := s.Alerting.ListEvents(r.Context(), pathParam(r, "workspace_id"), alerting.EventFilter{
		Status:        q.Get("status"),
		Severity:      q.Get("severity"),
		ScopeKind:     scopeKind,
		ScopeID:       scopeID,
		RuleID:        q.Get("rule_id"),
		Query:         q.Get("q"),
		Limit:         limit,
		AllowedAppIDs: filterAppIDs,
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
	hasInfra, allApps, allowedAppIDs, err := s.alertingReadScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.Alerting.GetEventDetail(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "event_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !canAccessAppScope(hasInfra, allApps, allowedAppIDs, out.Event.ScopeKind, out.Event.ScopeID) {
		s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)}))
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
	hasInfra, allApps, allowedAppIDs, err := s.alertingReadScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	ws := pathParam(r, "workspace_id")
	evID := pathParam(r, "event_id")
	if !hasInfra {
		detail, dErr := s.Alerting.GetEventDetail(r.Context(), ws, evID)
		if dErr != nil {
			s.failErr(w, r, dErr)
			return
		}
		if !canAccessAppScope(false, allApps, allowedAppIDs, detail.Event.ScopeKind, detail.Event.ScopeID) {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermAppMetrics)}))
			return
		}
	}
	pad, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("pad_minutes")))
	out, err := s.Alerting.EventDrilldownMetrics(r.Context(), ws, evID, pad)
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
