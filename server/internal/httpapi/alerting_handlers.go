package httpapi

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/alerting"
)

func alertingMeta(r *http.Request) alerting.RequestMeta {
	return alerting.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}
}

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
	return allApps || slices.Contains(allowedAppIDs, scopeID)
}

func (s *Server) resolveAlertingListScope(w http.ResponseWriter, r *http.Request) (scopeKind, scopeID string, filterAppIDs []string, ok bool) {
	hasInfra, allApps, allowedAppIDs, err := s.alertingReadScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return "", "", nil, false
	}
	q := r.URL.Query()
	scopeKind = strings.TrimSpace(q.Get("scope_kind"))
	scopeID = strings.TrimSpace(q.Get("scope_id"))
	if !hasInfra {
		if scopeKind != "" && scopeKind != "all" && scopeKind != alerting.ScopeApp {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)}))
			return "", "", nil, false
		}
		scopeKind = alerting.ScopeApp
		if scopeID != "" {
			if !canAccessAppScope(false, allApps, allowedAppIDs, alerting.ScopeApp, scopeID) {
				s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermAppRead)}))
				return "", "", nil, false
			}
		} else if !allApps {
			filterAppIDs = allowedAppIDs
		}
	}
	return scopeKind, scopeID, filterAppIDs, true
}

func (s *Server) handleAlertingSummary(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	out, err := s.Alerting.Summary(r.Context(), wsID)
	s.respondOK(w, r, out, err)
}

func (s *Server) handleAlertingPresets(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead); !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, alerting.ListRulePresets())
}

func (s *Server) handleAlertingRulesList(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Alerting != nil) {
		return
	}
	scopeKind, scopeID, filterAppIDs, ok := s.resolveAlertingListScope(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	principal, _ := principalFrom(r.Context())
	items, err := s.Alerting.ListRules(r.Context(), pathParam(r, "workspace_id"), alerting.RuleFilter{
		ScopeKind: scopeKind, ScopeID: scopeID, Builtin: q.Get("builtin"), Severity: q.Get("severity"),
		Enabled: q.Get("enabled"), Query: q.Get("q"), UserID: principal.UserID, AllowedAppIDs: filterAppIDs,
	})
	s.respondOK(w, r, items, err)
}

func (s *Server) handleAlertingRuleGet(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Alerting != nil) {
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
	s.respondJSON(w, r, http.StatusOK, item)
}

func (s *Server) handleAlertingRuleCreate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.RuleInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	created, err := s.Alerting.CreateRule(r.Context(), wsID, kind, actor, body, alertingMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleAlertingRuleUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.RuleInput](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	updated, err := s.Alerting.UpdateRule(r.Context(), wsID, pathParam(r, "rule_id"), kind, actor, body, alertingMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleAlertingRuleToggle(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[struct {
		Enabled bool `json:"enabled"`
	}](s, w, r)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	updated, err := s.Alerting.ToggleRule(r.Context(), wsID, pathParam(r, "rule_id"), kind, actor, body.Enabled, alertingMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleAlertingRuleReset(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	updated, err := s.Alerting.ResetBuiltinRule(r.Context(), wsID, pathParam(r, "rule_id"), kind, actor, alertingMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleAlertingRuleDelete(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertManage)
	if !ok {
		return
	}
	kind, actor := actorIdentity(r)
	err := s.Alerting.DeleteRule(r.Context(), wsID, pathParam(r, "rule_id"), kind, actor, alertingMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleAlertingRulePreview(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	body, ok := decodeJSON[alerting.RuleInput](s, w, r)
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, s.Alerting.PreviewRule(r.Context(), wsID, body))
}

func (s *Server) handleAlertingEventsList(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Alerting != nil) {
		return
	}
	scopeKind, scopeID, filterAppIDs, ok := s.resolveAlertingListScope(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	items, err := s.Alerting.ListEvents(r.Context(), pathParam(r, "workspace_id"), alerting.EventFilter{
		Status: q.Get("status"), Severity: q.Get("severity"), ScopeKind: scopeKind, ScopeID: scopeID,
		RuleID: q.Get("rule_id"), Query: q.Get("q"), Limit: limit, AllowedAppIDs: filterAppIDs,
	})
	s.respondOK(w, r, items, err)
}

func (s *Server) handleAlertingEventGet(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Alerting != nil) {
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
	s.respondJSON(w, r, http.StatusOK, out)
}

func (s *Server) handleAlertingEventMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Alerting != nil) {
		return
	}
	hasInfra, allApps, allowedAppIDs, err := s.alertingReadScope(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	wsID, evID := pathParam(r, "workspace_id"), pathParam(r, "event_id")
	if !hasInfra {
		detail, dErr := s.Alerting.GetEventDetail(r.Context(), wsID, evID)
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
	out, err := s.Alerting.EventDrilldownMetrics(r.Context(), wsID, evID, pad)
	s.respondOK(w, r, out, err)
}

func (s *Server) handleAlertingEventAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		wsID, _, ok := s.guard(w, r, s.Alerting != nil, v1.PermAlertRespond)
		if !ok {
			return
		}
		var body struct {
			Note string `json:"note"`
		}
		if r.Body != nil && r.ContentLength != 0 {
			_ = decodeBody(r, &body)
		}
		kind, actor := actorIdentity(r)
		out, err := s.Alerting.TransitionEvent(r.Context(), wsID, pathParam(r, "event_id"), action, body.Note, kind, actor, alertingMeta(r))
		s.respondOK(w, r, out, err)
	}
}
