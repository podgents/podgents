package ops

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const incidentSelectBaseSQL = `
	SELECT i.id::text, i.workspace_id::text, coalesce(i.assignment_id::text, ''),
	       i.object_kind, i.object_id::text, i.object_name,
	       i.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
	       i.delegated_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
	       i.trigger_kind, coalesce(i.alert_event_id::text, ''),
	       '', '', '',
	       coalesce(i.topic_id::text, ''), coalesce(i.run_id::text, ''), i.autonomy_mode,
	       i.state, i.title, i.diagnosis, i.resolution, i.actions_count,
	       i.started_at, i.finished_at, i.created_at, i.updated_at
	FROM agent_ops_incidents i
	LEFT JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
	LEFT JOIN users u ON u.id = i.delegated_by`

const incidentSelectWithAlertSQL = `
	SELECT i.id::text, i.workspace_id::text, coalesce(i.assignment_id::text, ''),
	       i.object_kind, i.object_id::text, i.object_name,
	       i.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
	       i.delegated_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
	       i.trigger_kind, coalesce(i.alert_event_id::text, ''),
	       coalesce(ae.rule_name, ''), coalesce(ae.severity, ''), coalesce(ae.state, ''),
	       coalesce(i.topic_id::text, ''), coalesce(i.run_id::text, ''), i.autonomy_mode,
	       i.state, i.title, i.diagnosis, i.resolution, i.actions_count,
	       i.started_at, i.finished_at, i.created_at, i.updated_at
	FROM agent_ops_incidents i
	LEFT JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
	LEFT JOIN users u ON u.id = i.delegated_by
	LEFT JOIN alert_events ae ON ae.id = i.alert_event_id AND ae.workspace_id = i.workspace_id`

func scanIncident(row sqlkit.Scanner) (Incident, error) {
	var inc Incident
	err := row.Scan(
		&inc.ID, &inc.WorkspaceID, &inc.AssignmentID,
		&inc.ObjectKind, &inc.ObjectID, &inc.ObjectName,
		&inc.AgentID, &inc.AgentName, &inc.AgentAvatar,
		&inc.DelegatedBy, &inc.DelegatedByName,
		&inc.TriggerKind, &inc.AlertEventID,
		&inc.AlertRuleName, &inc.AlertSeverity, &inc.AlertState,
		&inc.TopicID, &inc.RunID, &inc.AutonomyMode,
		&inc.State, &inc.Title, &inc.Diagnosis, &inc.Resolution, &inc.ActionsCount,
		&inc.StartedAt, &inc.FinishedAt, &inc.CreatedAt, &inc.UpdatedAt,
	)
	return inc, err
}

// GetObjectDetail returns an object's effective responsible agent along with recent incidents and actions.
func (s *Service) GetObjectDetail(ctx context.Context, workspaceID, kind, objectID string) (ObjectDetailPayload, error) {
	if !IsValidObjectKind(kind) {
		return ObjectDetailPayload{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return ObjectDetailPayload{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_id"})
	}
	resolved, err := s.resolveResponsibleAgent(ctx, workspaceID, kind, objectID, true)
	if err != nil {
		return ObjectDetailPayload{}, err
	}
	incidents, err := s.ListIncidents(ctx, workspaceID, IncidentFilter{ObjectKind: kind, ObjectID: objectID, Limit: 12})
	if err != nil {
		return ObjectDetailPayload{}, err
	}
	actions, err := s.ListActions(ctx, workspaceID, ActionFilter{ObjectKind: kind, ObjectID: objectID, Limit: 20})
	if err != nil {
		return ObjectDetailPayload{}, err
	}
	return ObjectDetailPayload{
		Resolved:        resolved,
		RelevantPoints:  RelevantPermissionsForKind(kind),
		RecentIncidents: incidents,
		RecentActions:   actions,
	}, nil
}

// ListIncidents lists autonomous ops incidents matching the filter.
func (s *Service) ListIncidents(ctx context.Context, workspaceID string, filter IncidentFilter) ([]Incident, error) {
	if filter.Scope != nil && filter.Scope.IsEmpty() {
		return []Incident{}, nil
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	w := sqlkit.NewWhere()
	w.AndEq("i.workspace_id", workspaceID)
	addReadScopeCond("i", filter.Scope, w)
	if filter.ObjectKind != "" {
		w.AndEq("i.object_kind", filter.ObjectKind)
	}
	if filter.ObjectID != "" {
		if _, err := uuid.Parse(filter.ObjectID); err != nil {
			return []Incident{}, nil
		}
		w.AndEq("i.object_id", filter.ObjectID)
	}
	if filter.AgentID != "" {
		if _, err := uuid.Parse(filter.AgentID); err != nil {
			return []Incident{}, nil
		}
		w.AndEq("i.agent_id", filter.AgentID)
	}
	if filter.AlertEventID != "" {
		if _, err := uuid.Parse(filter.AlertEventID); err != nil {
			return []Incident{}, nil
		}
		w.AndEq("i.alert_event_id", filter.AlertEventID)
	}
	if filter.State != "" {
		if filter.State == "active" {
			w.And("i.state IN " + activeIncidentStatesSQL)
		} else {
			w.AndEq("i.state", filter.State)
		}
	}
	for _, token := range strings.Fields(filter.Query) {
		p := w.AddArg("%" + token + "%")
		w.And(fmt.Sprintf("(i.title ILIKE %s OR i.object_name ILIKE %s OR i.object_kind ILIKE %s OR coalesce(ae.rule_name, '') ILIKE %s OR coalesce(a.name, '') ILIKE %s OR i.id::text ILIKE %s)", p, p, p, p, p, p))
	}
	limitParam := w.AddArg(limit)

	query := incidentSelectWithAlertSQL + " " + w.Clause() + " ORDER BY i.created_at DESC LIMIT " + limitParam
	out, err := sqlkit.QueryAll(ctx, s.pool, query, scanIncident, w.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// GetIncidentDetail returns one incident along with all recorded agent actions in chronological order.
func (s *Service) GetIncidentDetail(ctx context.Context, workspaceID, incidentID string) (Incident, error) {
	if _, err := uuid.Parse(incidentID); err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	inc, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil),
		incidentSelectWithAlertSQL+` WHERE i.workspace_id = $1 AND i.id = $2`,
		scanIncident, workspaceID, incidentID)
	if err != nil {
		if _, ok := err.(v1.APIError); ok {
			return Incident{}, err
		}
		return Incident{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	actions, err := s.ListActions(ctx, workspaceID, ActionFilter{IncidentID: incidentID, Limit: 200})
	if err != nil {
		return Incident{}, err
	}
	slices.Reverse(actions)
	inc.Actions = actions
	return inc, nil
}

// ListActions returns ops action records matching the filter, newest first.
func (s *Service) ListActions(ctx context.Context, workspaceID string, filter ActionFilter) ([]ActionRecord, error) {
	if filter.Scope != nil && filter.Scope.IsEmpty() {
		return []ActionRecord{}, nil
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	w := sqlkit.NewWhere()
	w.AndEq("r.workspace_id", workspaceID)
	w.And(opsPointSQL("r"))
	addReadScopeCond("r", filter.Scope, w)
	if filter.AgentID != "" {
		if _, err := uuid.Parse(filter.AgentID); err != nil {
			return []ActionRecord{}, nil
		}
		w.AndEq("r.agent_id", filter.AgentID)
	}
	if filter.ObjectKind != "" {
		w.AndEq("r.object_kind", filter.ObjectKind)
	}
	if filter.ObjectID != "" {
		if _, err := uuid.Parse(filter.ObjectID); err != nil {
			return []ActionRecord{}, nil
		}
		w.AndEq("r.object_id", filter.ObjectID)
	}
	if filter.IncidentID != "" {
		if _, err := uuid.Parse(filter.IncidentID); err != nil {
			return []ActionRecord{}, nil
		}
		w.AndEq("r.incident_id", filter.IncidentID)
	}
	if filter.AuthMode != "" {
		w.AndEq("r.auth_mode", filter.AuthMode)
	}
	if filter.Outcome != "" {
		w.AndEq("r.outcome", filter.Outcome)
	}
	limitParam := w.AddArg(limit)

	query := `
		SELECT r.id::text, r.workspace_id::text,
		       r.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
		       coalesce(r.run_id::text, ''), coalesce(r.topic_id::text, ''), coalesce(r.incident_id::text, ''),
		       coalesce(r.delegated_by::text, ''), coalesce(nullif(u.display_name, ''), u.email, ''),
		       r.permission_point, r.http_method, r.target_path,
		       r.object_kind, coalesce(r.object_id::text, ''), r.object_name, r.action_label,
		       r.auth_mode, coalesce(r.operation_id::text, ''), r.status_code, r.outcome,
		       r.request_summary, r.response_summary, r.duration_ms, r.notified, r.created_at
		FROM agent_action_records r
		LEFT JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		LEFT JOIN users u ON u.id = r.delegated_by
		` + w.Clause() + `
		ORDER BY r.created_at DESC
		LIMIT ` + limitParam

	out, err := sqlkit.QueryAll(ctx, s.pool, query, func(sc sqlkit.Scanner) (ActionRecord, error) {
		var rec ActionRecord
		var reqJSON, respJSON []byte
		if err := sc.Scan(
			&rec.ID, &rec.WorkspaceID,
			&rec.AgentID, &rec.AgentName, &rec.AgentAvatar,
			&rec.RunID, &rec.TopicID, &rec.IncidentID,
			&rec.DelegatedBy, &rec.DelegatedByName,
			&rec.PermissionPoint, &rec.HTTPMethod, &rec.TargetPath,
			&rec.ObjectKind, &rec.ObjectID, &rec.ObjectName, &rec.ActionLabel,
			&rec.AuthMode, &rec.OperationID, &rec.StatusCode, &rec.Outcome,
			&reqJSON, &respJSON, &rec.DurationMS, &rec.Notified, &rec.CreatedAt,
		); err != nil {
			return ActionRecord{}, err
		}
		if len(reqJSON) > 0 {
			rec.RequestSummary = sqlkit.UnmarshalJSONOr[map[string]any](reqJSON, nil)
		}
		if len(respJSON) > 0 {
			rec.ResponseSummary = sqlkit.UnmarshalJSONOr[map[string]any](respJSON, nil)
		}
		return rec, nil
	}, w.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// GetOverview summarizes workspace autonomous ops activity and the live roster of on-duty agents.
func (s *Service) GetOverview(ctx context.Context, workspaceID string) (Overview, error) {
	return s.GetOverviewScoped(ctx, workspaceID, nil)
}

// GetOverviewScoped summarizes autonomous ops activity filtered by the caller's ReadScope.
func (s *Service) GetOverviewScoped(ctx context.Context, workspaceID string, scope *ReadScope) (Overview, error) {
	since := s.now().Add(-24 * time.Hour)
	ov := Overview{OnDutyAgents: []OnDutyAgent{}}
	if scope != nil && scope.IsEmpty() {
		return ov, nil
	}

	oaW := sqlkit.NewWhere()
	oaW.AndEq("oa.workspace_id", workspaceID)
	oaW.And("a.deleted_at IS NULL")
	oaW.And("a.archived_at IS NULL")
	addReadScopeCond("oa", scope, oaW)
	_ = s.pool.QueryRow(ctx, `
		SELECT count(*), count(DISTINCT oa.agent_id) FILTER (WHERE a.enabled = true)
		FROM object_agent_assignments oa
		JOIN agents a ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
		`+oaW.Clause(), oaW.Args()...).Scan(&ov.AssignedObjects, &ov.ActiveAgents)

	incW := sqlkit.NewWhere(workspaceID, since)
	incW.And("i.workspace_id = $1")
	addReadScopeCond("i", scope, incW)
	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE i.state IN `+activeIncidentStatesSQL+`),
		       count(*) FILTER (WHERE i.state = 'resolved' AND i.updated_at >= $2),
		       count(*) FILTER (WHERE i.state = 'awaiting_approval')
		FROM agent_ops_incidents i
		`+incW.Clause(), incW.Args()...).Scan(&ov.ActiveIncidents, &ov.ResolvedIncidents24h, &ov.AwaitingApprovals)

	actW := sqlkit.NewWhere(workspaceID, since)
	actW.And("r.workspace_id = $1")
	actW.And("r.outcome = 'succeeded'")
	actW.And("r.created_at >= $2")
	actW.And(opsPointSQL("r"))
	addReadScopeCond("r", scope, actW)
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM agent_action_records r `+actW.Clause(), actW.Args()...).Scan(&ov.AutonomousActions24h)

	rosterW := sqlkit.NewWhere(workspaceID, since)
	oaFilter := "oa.workspace_id = $1 AND a.deleted_at IS NULL AND a.archived_at IS NULL"
	if sc := readScopeExpr("oa", scope, rosterW); sc != "" {
		oaFilter += " AND " + sc
	}
	incFilter := "i.workspace_id = $1 AND i.agent_id = a.id AND i.state IN " + activeIncidentStatesSQL
	if sc := readScopeExpr("i", scope, rosterW); sc != "" {
		incFilter += " AND " + sc
	}
	actFilter := "r.workspace_id = $1 AND r.agent_id = a.id AND r.created_at >= $2 AND " + opsPointSQL("r")
	if sc := readScopeExpr("r", scope, rosterW); sc != "" {
		actFilter += " AND " + sc
	}

	agents, err := sqlkit.QueryAll(ctx, s.pool, fmt.Sprintf(`
		SELECT a.id::text, a.name, coalesce(a.avatar, ''), a.enabled,
		       count(DISTINCT oa.id) AS guarded_count,
		       coalesce((SELECT count(*) FROM agent_ops_incidents i WHERE %s), 0) AS active_incidents,
		       coalesce((SELECT count(*) FROM agent_action_records r WHERE %s), 0) AS actions_24h
		FROM object_agent_assignments oa
		JOIN agents a ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
		WHERE %s
		GROUP BY a.id, a.name, a.avatar, a.enabled
		ORDER BY active_incidents DESC, guarded_count DESC, a.name ASC`, incFilter, actFilter, oaFilter),
		func(sc sqlkit.Scanner) (OnDutyAgent, error) {
			var item OnDutyAgent
			err := sc.Scan(
				&item.AgentID, &item.AgentName, &item.AgentAvatar, &item.AgentEnabled,
				&item.GuardedCount, &item.ActiveIncidents, &item.Actions24h,
			)
			return item, err
		}, rosterW.Args()...)
	if err != nil {
		return ov, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	latestByAgent := s.loadLatestIncidentsByAgent(ctx, workspaceID, scope)
	for i := range agents {
		item := &agents[i]
		item.LiveState = "guarding"
		if latest, ok := latestByAgent[item.AgentID]; ok {
			copyLatest := latest
			item.LatestIncident = &copyLatest
			switch latest.State {
			case IncidentQueued, IncidentInvestigating:
				item.LiveState = "investigating"
			case IncidentActing:
				item.LiveState = "acting"
			case IncidentAwaitingApproval:
				item.LiveState = "awaiting_approval"
			}
		}
		if !item.AgentEnabled {
			item.LiveState = "paused"
		}
	}
	ov.OnDutyAgents = agents
	return ov, nil
}
