package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/ops"
)

func (s *Server) opsReadScope(r *http.Request) (ops.ReadScope, error) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		return ops.ReadScope{}, v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	if principal.Run != nil {
		run := principal.Run
		scope := ops.ReadScope{
			AllowInfra:   s.agentHasPoint(r.Context(), run, v1.PermInfraRead, ""),
			AllowProject: s.agentHasPoint(r.Context(), run, v1.PermProjectRead, ""),
		}
		if s.Agents != nil {
			if allowed, allApps, appIDs, err := s.Agents.AppScopeForPoint(r.Context(), run.WorkspaceID, run.AgentID, run.OriginUserID, v1.PermAppRead); err == nil && allowed {
				scope.AllowAllApps = allApps
				scope.AllowedAppIDs = appIDs
			}
		}
		return scope, nil
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return ops.ReadScope{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	scope := ops.ReadScope{
		AllowInfra:   s.can(r, v1.PermInfraRead, ""),
		AllowProject: s.can(r, v1.PermProjectRead, ""),
	}
	if v1.HasPermission(membership.Permissions, v1.PermAppRead) {
		if membership.Role != v1.RoleMember {
			scope.AllowAllApps = true
		} else if len(membership.AppIDs) > 0 {
			scope.AllowedAppIDs = append([]string(nil), membership.AppIDs...)
		}
	}
	return scope, nil
}

func (s *Server) authorizeOpsRead(r *http.Request, objectKind, objectID string) (ops.ReadScope, error) {
	scope, err := s.opsReadScope(r)
	if err != nil {
		return ops.ReadScope{}, err
	}
	kind := strings.TrimSpace(objectKind)
	id := strings.TrimSpace(objectID)
	if kind == "" {
		if scope.IsEmpty() {
			return ops.ReadScope{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
		}
		return scope, nil
	}
	switch kind {
	case ops.ObjectApp:
		if !scope.Allows(ops.ObjectApp, id) {
			return ops.ReadScope{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermAppRead)})
		}
	case ops.ObjectProject:
		if !scope.Allows(ops.ObjectProject, id) {
			return ops.ReadScope{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermProjectRead)})
		}
	case ops.ObjectMachine, ops.ObjectCluster, ops.ObjectEnvironment, ops.ObjectIngress, ops.ObjectCertificate, "alert", "other":
		if !scope.Allows(kind, id) {
			return ops.ReadScope{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)})
		}
	default:
		return ops.ReadScope{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	return scope, nil
}

func (s *Server) authorizeOpsManage(r *http.Request, objectKind, objectID string) error {
	switch objectKind {
	case ops.ObjectApp:
		return s.authorize(r, v1.PermAppConfigSave, objectID)
	case ops.ObjectProject:
		return s.authorize(r, v1.PermProjectManage, "")
	case ops.ObjectMachine:
		return s.authorize(r, v1.PermMachineCollector, "")
	case ops.ObjectCluster:
		return s.authorize(r, v1.PermNodeManage, "")
	case ops.ObjectEnvironment:
		return s.authorize(r, v1.PermEnvManage, "")
	default:
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
}

func (s *Server) handleOpsOverview(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	scope, err := s.authorizeOpsRead(r, "", "")
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.Ops.GetOverviewScoped(r.Context(), pathParam(r, "workspace_id"), &scope)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleOpsAssignmentsList(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	objectKind := strings.TrimSpace(q.Get("object_kind"))
	objectID := strings.TrimSpace(q.Get("object_id"))
	scope, err := s.authorizeOpsRead(r, objectKind, objectID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Ops.ListAssignments(r.Context(), pathParam(r, "workspace_id"), ops.AssignmentFilter{
		ObjectKind: objectKind,
		ObjectID:   objectID,
		AgentID:    strings.TrimSpace(q.Get("agent_id")),
		Scope:      &scope,
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleOpsAssignmentUpsert(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var in ops.AssignmentInput
	if err := decodeBody(r, &in); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorizeOpsManage(r, strings.TrimSpace(in.ObjectKind), strings.TrimSpace(in.ObjectID)); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Ops.UpsertAssignment(r.Context(), pathParam(r, "workspace_id"), principal.UserID, in, ops.RequestMeta{
		RequestID: requestID(r.Context()),
		TraceID:   traceID(r.Context()),
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleOpsAssignmentDelete(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	kind := pathParam(r, "object_kind")
	objectID := pathParam(r, "object_id")
	if err := s.authorizeOpsManage(r, kind, objectID); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Ops.DeleteAssignment(r.Context(), pathParam(r, "workspace_id"), principal.UserID, kind, objectID, ops.RequestMeta{
		RequestID: requestID(r.Context()),
		TraceID:   traceID(r.Context()),
	}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleOpsObjectDetail(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	kind := pathParam(r, "object_kind")
	objectID := pathParam(r, "object_id")
	if _, err := s.authorizeOpsRead(r, kind, objectID); err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.Ops.GetObjectDetail(r.Context(), pathParam(r, "workspace_id"), kind, objectID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleOpsTriggerPatrol(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	kind := pathParam(r, "object_kind")
	objectID := pathParam(r, "object_id")
	if err := s.authorizeOpsManage(r, kind, objectID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if r.Body != nil {
		_ = decodeBody(r, &body)
	}
	principal, _ := principalFrom(r.Context())
	inc, err := s.Ops.TriggerPatrol(r.Context(), pathParam(r, "workspace_id"), principal.UserID, kind, objectID, body.Note, ops.RequestMeta{
		RequestID: requestID(r.Context()),
		TraceID:   traceID(r.Context()),
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, inc)
}

func (s *Server) handleOpsDispatchAlert(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAlertRespond, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ws := pathParam(r, "workspace_id")
	eventID := pathParam(r, "event_id")
	if s.Alerting != nil && !s.can(r, v1.PermInfraRead, "") {
		detail, err := s.Alerting.GetEventDetail(r.Context(), ws, eventID)
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		if _, err := s.authorizeOpsRead(r, detail.Event.ScopeKind, detail.Event.ScopeID); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	principal, _ := principalFrom(r.Context())
	inc, err := s.Ops.TriggerAlertDispatch(r.Context(), ws, principal.UserID, eventID, ops.RequestMeta{
		RequestID: requestID(r.Context()),
		TraceID:   traceID(r.Context()),
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, inc)
}

func (s *Server) handleOpsIncidentsList(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	objectKind := strings.TrimSpace(q.Get("object_kind"))
	objectID := strings.TrimSpace(q.Get("object_id"))
	scope, err := s.authorizeOpsRead(r, objectKind, objectID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, err := s.Ops.ListIncidents(r.Context(), pathParam(r, "workspace_id"), ops.IncidentFilter{
		ObjectKind:   objectKind,
		ObjectID:     objectID,
		AgentID:      strings.TrimSpace(q.Get("agent_id")),
		AlertEventID: strings.TrimSpace(q.Get("alert_event_id")),
		State:        strings.TrimSpace(q.Get("state")),
		Query:        strings.TrimSpace(q.Get("q")),
		Limit:        limit,
		Scope:        &scope,
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleOpsIncidentGet(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	scope, err := s.authorizeOpsRead(r, "", "")
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Ops.GetIncidentDetail(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "incident_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !scope.Allows(item.ObjectKind, item.ObjectID) {
		s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"permission_point": string(v1.PermInfraRead)}))
		return
	}
	if len(item.Actions) > 0 {
		visible := make([]ops.ActionRecord, 0, len(item.Actions))
		for _, act := range item.Actions {
			if scope.Allows(act.ObjectKind, act.ObjectID) {
				visible = append(visible, act)
			}
		}
		item.Actions = visible
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleOpsActionsList(w http.ResponseWriter, r *http.Request) {
	if s.Ops == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	q := r.URL.Query()
	objectKind := strings.TrimSpace(q.Get("object_kind"))
	objectID := strings.TrimSpace(q.Get("object_id"))
	scope, err := s.authorizeOpsRead(r, objectKind, objectID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, err := s.Ops.ListActions(r.Context(), pathParam(r, "workspace_id"), ops.ActionFilter{
		AgentID:    strings.TrimSpace(q.Get("agent_id")),
		ObjectKind: objectKind,
		ObjectID:   objectID,
		IncidentID: strings.TrimSpace(q.Get("incident_id")),
		AuthMode:   strings.TrimSpace(q.Get("auth_mode")),
		Outcome:    strings.TrimSpace(q.Get("outcome")),
		Limit:      limit,
		Scope:      &scope,
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// inferOpsTarget extracts the managed object kind and ID from a workspace API path.
func inferOpsTarget(path string) (string, string) {
	clean := strings.TrimPrefix(path, "/api/v1")
	parts := strings.Split(strings.Trim(clean, "/"), "/")
	// Expected prefix: workspaces/{workspace_id}/{resource}[/{id}/...]
	if len(parts) < 3 || parts[0] != "workspaces" {
		return "", ""
	}
	resource := parts[2]
	id := ""
	if len(parts) >= 4 {
		id = parts[3]
	}
	switch resource {
	case "machines":
		if id != "" && id != "connect-tokens" && id != "local-runtime" && id != "update-target" && id != "updates" {
			return ops.ObjectMachine, id
		}
		return ops.ObjectMachine, ""
	case "clusters":
		if id != "" && id != "prechecks" {
			return ops.ObjectCluster, id
		}
		return ops.ObjectCluster, ""
	case "environments":
		return ops.ObjectEnvironment, id
	case "apps":
		return ops.ObjectApp, id
	case "projects":
		return ops.ObjectProject, id
	case "ingresses":
		return ops.ObjectIngress, id
	case "certificates":
		return ops.ObjectCertificate, id
	case "alerting":
		if len(parts) >= 5 && parts[3] == "events" {
			return "alert", parts[4]
		}
		return "alert", ""
	default:
		return "other", ""
	}
}
