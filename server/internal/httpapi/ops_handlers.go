package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/ops"
)

func (s *Server) authorizeOpsRead(r *http.Request, objectKind, objectID string) error {
	switch objectKind {
	case ops.ObjectApp:
		return s.authorize(r, v1.PermAppRead, objectID)
	case ops.ObjectProject:
		return s.authorize(r, v1.PermProjectRead, "")
	case ops.ObjectMachine, ops.ObjectCluster, ops.ObjectEnvironment:
		return s.authorize(r, v1.PermInfraRead, "")
	default:
		if err := s.authorize(r, v1.PermInfraRead, ""); err == nil {
			return nil
		}
		if err := s.authorize(r, v1.PermAppRead, ""); err == nil {
			return nil
		}
		return s.authorize(r, v1.PermProjectRead, "")
	}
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
	if err := s.authorizeOpsRead(r, "", ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	out, err := s.Ops.GetOverview(r.Context(), pathParam(r, "workspace_id"))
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
	if err := s.authorizeOpsRead(r, objectKind, objectID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Ops.ListAssignments(r.Context(), pathParam(r, "workspace_id"), ops.AssignmentFilter{
		ObjectKind: objectKind,
		ObjectID:   objectID,
		AgentID:    strings.TrimSpace(q.Get("agent_id")),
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
	if err := s.authorizeOpsRead(r, kind, objectID); err != nil {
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
	if err := s.authorizeOpsRead(r, kind, objectID); err != nil {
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
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	inc, err := s.Ops.TriggerAlertDispatch(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "event_id"), ops.RequestMeta{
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
	if err := s.authorizeOpsRead(r, objectKind, objectID); err != nil {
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
		Limit:        limit,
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
	if err := s.authorizeOpsRead(r, "", ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Ops.GetIncidentDetail(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "incident_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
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
	if err := s.authorizeOpsRead(r, objectKind, objectID); err != nil {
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
	// Expected prefix: workspaces/{workspace_id}/{resource}/{id}/...
	if len(parts) < 4 || parts[0] != "workspaces" {
		return "", ""
	}
	resource, id := parts[2], parts[3]
	switch resource {
	case "machines":
		if id != "connect-tokens" && id != "local-runtime" && id != "update-target" && id != "updates" {
			return ops.ObjectMachine, id
		}
		return ops.ObjectMachine, ""
	case "clusters":
		if id != "prechecks" {
			return ops.ObjectCluster, id
		}
		return ops.ObjectCluster, ""
	case "environments":
		return ops.ObjectEnvironment, id
	case "apps":
		return ops.ObjectApp, id
	case "projects":
		return ops.ObjectProject, id
	case "alerting":
		if len(parts) >= 5 && parts[3] == "events" {
			return "alert", parts[4]
		}
		return "alert", ""
	default:
		return "other", ""
	}
}
