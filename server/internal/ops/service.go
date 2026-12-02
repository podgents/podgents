package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/topic"
)

// Service manages responsible-agent assignments, autonomous alert triage, patrol runs, and action audit logs.
type Service struct {
	pool     *pgxpool.Pool
	topics   *topic.Service
	agents   *agent.Service
	notifier *notification.Service
	logger   *slog.Logger
	now      func() time.Time
}

// New constructs an autonomous ops service.
func New(pool *pgxpool.Pool, topics *topic.Service, agents *agent.Service, notifier *notification.Service, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool:     pool,
		topics:   topics,
		agents:   agents,
		notifier: notifier,
		logger:   logger,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the service clock for deterministic tests.
func (s *Service) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// UpsertAssignment assigns or updates the responsible agent for a workspace object.
func (s *Service) UpsertAssignment(ctx context.Context, workspaceID, actorID string, in AssignmentInput, meta RequestMeta) (Assignment, error) {
	kind := strings.TrimSpace(in.ObjectKind)
	if !IsValidObjectKind(kind) {
		return Assignment{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	objectID := strings.TrimSpace(in.ObjectID)
	if _, err := uuid.Parse(objectID); err != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_id"})
	}
	agentID := strings.TrimSpace(in.AgentID)
	if _, err := uuid.Parse(agentID); err != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "agent_id"})
	}

	objectName, err := s.verifyObjectExists(ctx, workspaceID, kind, objectID)
	if err != nil {
		return Assignment{}, err
	}

	// Verify agent exists, is not archived, and the assigning user is eligible to delegate to it.
	if s.agents != nil {
		grant, gErr := s.agents.PermissionGrant(ctx, workspaceID, agentID, actorID, false)
		if gErr != nil {
			return Assignment{}, gErr
		}
		if !grant.CanUse {
			return Assignment{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"reason": "agent_usage_denied"})
		}
	}
	var archivedAt *time.Time
	err = s.pool.QueryRow(ctx, `
		SELECT archived_at FROM agents WHERE workspace_id = $1 AND id = $2`,
		workspaceID, agentID).Scan(&archivedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Assignment{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "agent"})
	}
	if err != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if archivedAt != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "agent_archived"})
	}

	autonomyMode := strings.TrimSpace(in.AutonomyMode)
	if autonomyMode == "" {
		autonomyMode = AutonomyAuto
	}
	if autonomyMode != AutonomyAuto && autonomyMode != AutonomyObserve {
		return Assignment{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "autonomy_mode"})
	}

	severities := normalizeSeverities(in.AlertSeverities)
	cooldown := 300
	if in.CooldownSeconds != nil {
		if *in.CooldownSeconds < 0 || *in.CooldownSeconds > 86400 {
			return Assignment{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "cooldown_seconds"})
		}
		cooldown = *in.CooldownSeconds
	}
	notifyOnAction := true
	if in.NotifyOnAction != nil {
		notifyOnAction = *in.NotifyOnAction
	}
	note := strings.TrimSpace(in.Note)
	if len(note) > 2000 {
		note = note[:2000]
	}

	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO object_agent_assignments (
			workspace_id, object_kind, object_id, agent_id, assigned_by,
			autonomy_mode, alert_severities, cooldown_seconds, notify_on_action, note,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)
		ON CONFLICT (workspace_id, object_kind, object_id) DO UPDATE
		SET agent_id = EXCLUDED.agent_id,
		    assigned_by = EXCLUDED.assigned_by,
		    autonomy_mode = EXCLUDED.autonomy_mode,
		    alert_severities = EXCLUDED.alert_severities,
		    cooldown_seconds = EXCLUDED.cooldown_seconds,
		    notify_on_action = EXCLUDED.notify_on_action,
		    note = EXCLUDED.note,
		    updated_at = EXCLUDED.updated_at
		RETURNING id::text`,
		workspaceID, kind, objectID, agentID, actorID,
		autonomyMode, severities, cooldown, notifyOnAction, note, now).Scan(&id)
	if err != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   "user",
		ActorID:     actorID,
		Action:      "ops.assignment.upsert",
		TargetKind:  kind,
		TargetID:    objectID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"assignment_id":    id,
			"object_name":      objectName,
			"agent_id":         agentID,
			"autonomy_mode":    autonomyMode,
			"alert_severities": severities,
			"notify_on_action": notifyOnAction,
		},
	}); err != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := tx.Commit(ctx); err != nil {
		return Assignment{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	list, err := s.ListAssignments(ctx, workspaceID, AssignmentFilter{ObjectKind: kind, ObjectID: objectID})
	if err != nil || len(list) == 0 {
		return Assignment{}, err
	}
	return list[0], nil
}

// DeleteAssignment removes the responsible agent assignment from a workspace object.
func (s *Service) DeleteAssignment(ctx context.Context, workspaceID, actorID, kind, objectID string, meta RequestMeta) error {
	kind = strings.TrimSpace(kind)
	objectID = strings.TrimSpace(objectID)
	if !IsValidObjectKind(kind) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_id"})
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		DELETE FROM object_agent_assignments
		WHERE workspace_id = $1 AND object_kind = $2 AND object_id = $3`,
		workspaceID, kind, objectID)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   "user",
		ActorID:     actorID,
		Action:      "ops.assignment.delete",
		TargetKind:  kind,
		TargetID:    objectID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return tx.Commit(ctx)
}

// ListAssignments returns enriched responsible-agent assignments matching the filter.
func (s *Service) ListAssignments(ctx context.Context, workspaceID string, filter AssignmentFilter) ([]Assignment, error) {
	args := []any{workspaceID}
	conds := []string{"oa.workspace_id = $1"}
	if filter.ObjectKind != "" {
		args = append(args, filter.ObjectKind)
		conds = append(conds, fmt.Sprintf("oa.object_kind = $%d", len(args)))
	}
	if filter.ObjectID != "" {
		if _, err := uuid.Parse(filter.ObjectID); err != nil {
			return []Assignment{}, nil
		}
		args = append(args, filter.ObjectID)
		conds = append(conds, fmt.Sprintf("oa.object_id = $%d", len(args)))
	}
	if filter.AgentID != "" {
		if _, err := uuid.Parse(filter.AgentID); err != nil {
			return []Assignment{}, nil
		}
		args = append(args, filter.AgentID)
		conds = append(conds, fmt.Sprintf("oa.agent_id = $%d", len(args)))
	}

	query := `
		SELECT oa.id::text, oa.workspace_id::text, oa.object_kind, oa.object_id::text,
		       oa.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''), coalesce(a.enabled, false),
		       oa.assigned_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
		       oa.autonomy_mode, oa.alert_severities, oa.cooldown_seconds, oa.notify_on_action, oa.note,
		       coalesce(apg.permission_points, '{}'::text[]),
		       oa.created_at, oa.updated_at
		FROM object_agent_assignments oa
		JOIN agents a ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
		LEFT JOIN users u ON u.id = oa.assigned_by
		LEFT JOIN agent_permission_grants apg
		  ON apg.workspace_id = oa.workspace_id AND apg.agent_id = oa.agent_id AND apg.user_id = oa.assigned_by
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY oa.updated_at DESC`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]Assignment, 0)
	for rows.Next() {
		var item Assignment
		var granted []string
		if err := rows.Scan(
			&item.ID, &item.WorkspaceID, &item.ObjectKind, &item.ObjectID,
			&item.AgentID, &item.AgentName, &item.AgentAvatar, &item.AgentEnabled,
			&item.AssignedBy, &item.AssignedByName,
			&item.AutonomyMode, &item.AlertSeverities, &item.CooldownSeconds, &item.NotifyOnAction, &item.Note,
			&granted,
			&item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if item.AlertSeverities == nil {
			item.AlertSeverities = []string{}
		}
		item.RelevantPermissions = RelevantPermissionsForKind(item.ObjectKind)
		item.GrantedPermissions = filterRelevantPermissions(item.RelevantPermissions, granted)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if len(out) == 0 {
		return out, nil
	}

	nameMap := s.loadObjectNameMap(ctx, workspaceID)
	activeMap := s.loadActiveIncidentsByObject(ctx, workspaceID)
	statsMap := s.loadObjectActivityStats(ctx, workspaceID)
	for i := range out {
		key := out[i].ObjectKind + ":" + out[i].ObjectID
		out[i].ObjectName = nameMap[key]
		if active, ok := activeMap[key]; ok {
			copyInc := active
			out[i].ActiveIncident = &copyInc
		}
		if st, ok := statsMap[key]; ok {
			out[i].RecentIncidentsCount = st.incidents
			out[i].RecentActionsCount = st.actions
			out[i].LastActivityAt = st.lastAt
		}
	}
	return out, nil
}

// ResolveResponsibleAgent returns the effective assignment for an object, falling back
// to parent scopes (machine -> cluster, cluster -> environment, app -> project) when unassigned.
func (s *Service) ResolveResponsibleAgent(ctx context.Context, workspaceID, kind, objectID string) (ResolvedAssignment, error) {
	if !IsValidObjectKind(kind) || objectID == "" {
		return ResolvedAssignment{}, nil
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return ResolvedAssignment{}, nil
	}

	direct, err := s.ListAssignments(ctx, workspaceID, AssignmentFilter{ObjectKind: kind, ObjectID: objectID})
	if err != nil {
		return ResolvedAssignment{}, err
	}
	if len(direct) > 0 {
		a := direct[0]
		return ResolvedAssignment{Assignment: &a, Inherited: false}, nil
	}

	// Fallback hierarchy: machine -> cluster, cluster -> environment, app -> project.
	switch kind {
	case ObjectMachine:
		var clusterID string
		err := s.pool.QueryRow(ctx, `
			SELECT cn.cluster_id::text
			FROM cluster_nodes cn
			JOIN object_agent_assignments oa
			  ON oa.workspace_id = cn.workspace_id AND oa.object_kind = 'cluster' AND oa.object_id = cn.cluster_id
			WHERE cn.workspace_id = $1 AND cn.machine_id = $2
			ORDER BY oa.updated_at DESC
			LIMIT 1`, workspaceID, objectID).Scan(&clusterID)
		if err == nil && clusterID != "" {
			if list, lErr := s.ListAssignments(ctx, workspaceID, AssignmentFilter{ObjectKind: ObjectCluster, ObjectID: clusterID}); lErr == nil && len(list) > 0 {
				a := list[0]
				return ResolvedAssignment{
					Assignment:        &a,
					Inherited:         true,
					InheritedFromKind: ObjectCluster,
					InheritedFromID:   clusterID,
					InheritedFromName: a.ObjectName,
				}, nil
			}
		}
	case ObjectCluster:
		var envID string
		err := s.pool.QueryRow(ctx, `
			SELECT ec.environment_id::text
			FROM environment_clusters ec
			JOIN object_agent_assignments oa
			  ON oa.workspace_id = ec.workspace_id AND oa.object_kind = 'environment' AND oa.object_id = ec.environment_id
			WHERE ec.workspace_id = $1 AND ec.cluster_id = $2
			ORDER BY oa.updated_at DESC
			LIMIT 1`, workspaceID, objectID).Scan(&envID)
		if err == nil && envID != "" {
			if list, lErr := s.ListAssignments(ctx, workspaceID, AssignmentFilter{ObjectKind: ObjectEnvironment, ObjectID: envID}); lErr == nil && len(list) > 0 {
				a := list[0]
				return ResolvedAssignment{
					Assignment:        &a,
					Inherited:         true,
					InheritedFromKind: ObjectEnvironment,
					InheritedFromID:   envID,
					InheritedFromName: a.ObjectName,
				}, nil
			}
		}
	case ObjectApp:
		var projectID string
		err := s.pool.QueryRow(ctx, `
			SELECT pa.project_id::text
			FROM project_apps pa
			JOIN object_agent_assignments oa
			  ON oa.workspace_id = pa.workspace_id AND oa.object_kind = 'project' AND oa.object_id = pa.project_id
			WHERE pa.workspace_id = $1 AND pa.app_id = $2
			ORDER BY pa.linked_at ASC
			LIMIT 1`, workspaceID, objectID).Scan(&projectID)
		if err == nil && projectID != "" {
			if list, lErr := s.ListAssignments(ctx, workspaceID, AssignmentFilter{ObjectKind: ObjectProject, ObjectID: projectID}); lErr == nil && len(list) > 0 {
				a := list[0]
				return ResolvedAssignment{
					Assignment:        &a,
					Inherited:         true,
					InheritedFromKind: ObjectProject,
					InheritedFromID:   projectID,
					InheritedFromName: a.ObjectName,
				}, nil
			}
		}
	}

	return ResolvedAssignment{}, nil
}

// GetObjectDetail returns an object's effective responsible agent along with recent incidents and actions.
func (s *Service) GetObjectDetail(ctx context.Context, workspaceID, kind, objectID string) (ObjectDetailPayload, error) {
	if !IsValidObjectKind(kind) {
		return ObjectDetailPayload{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return ObjectDetailPayload{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_id"})
	}
	resolved, err := s.ResolveResponsibleAgent(ctx, workspaceID, kind, objectID)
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
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args := []any{workspaceID}
	conds := []string{"i.workspace_id = $1"}
	if filter.ObjectKind != "" {
		args = append(args, filter.ObjectKind)
		conds = append(conds, fmt.Sprintf("i.object_kind = $%d", len(args)))
	}
	if filter.ObjectID != "" {
		if _, err := uuid.Parse(filter.ObjectID); err != nil {
			return []Incident{}, nil
		}
		args = append(args, filter.ObjectID)
		conds = append(conds, fmt.Sprintf("i.object_id = $%d", len(args)))
	}
	if filter.AgentID != "" {
		if _, err := uuid.Parse(filter.AgentID); err != nil {
			return []Incident{}, nil
		}
		args = append(args, filter.AgentID)
		conds = append(conds, fmt.Sprintf("i.agent_id = $%d", len(args)))
	}
	if filter.AlertEventID != "" {
		if _, err := uuid.Parse(filter.AlertEventID); err != nil {
			return []Incident{}, nil
		}
		args = append(args, filter.AlertEventID)
		conds = append(conds, fmt.Sprintf("i.alert_event_id = $%d", len(args)))
	}
	if filter.State != "" {
		if filter.State == "active" {
			conds = append(conds, "i.state IN ('queued', 'investigating', 'acting', 'awaiting_approval')")
		} else {
			args = append(args, filter.State)
			conds = append(conds, fmt.Sprintf("i.state = $%d", len(args)))
		}
	}
	for _, token := range strings.Fields(filter.Query) {
		args = append(args, "%"+token+"%")
		idx := len(args)
		conds = append(conds, fmt.Sprintf("(i.title ILIKE $%d OR i.object_name ILIKE $%d OR i.object_kind ILIKE $%d OR coalesce(ae.rule_name, '') ILIKE $%d OR coalesce(a.name, '') ILIKE $%d OR i.id::text ILIKE $%d)", idx, idx, idx, idx, idx, idx))
	}
	args = append(args, limit)

	query := fmt.Sprintf(`
		SELECT i.id::text, i.workspace_id::text, coalesce(i.assignment_id::text, ''),
		       i.object_kind, i.object_id::text, i.object_name,
		       i.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
		       i.delegated_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
		       i.trigger_kind, coalesce(i.alert_event_id::text, ''),
		       coalesce(ae.rule_name, ''), coalesce(ae.severity, ''), coalesce(ae.state, ''),
		       coalesce(i.topic_id::text, ''), coalesce(i.run_id::text, ''),
		       i.state, i.title, i.diagnosis, i.resolution, i.actions_count,
		       i.started_at, i.finished_at, i.created_at, i.updated_at
		FROM agent_ops_incidents i
		LEFT JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		LEFT JOIN users u ON u.id = i.delegated_by
		LEFT JOIN alert_events ae ON ae.id = i.alert_event_id AND ae.workspace_id = i.workspace_id
		WHERE %s
		ORDER BY i.created_at DESC
		LIMIT $%d`, strings.Join(conds, " AND "), len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]Incident, 0)
	for rows.Next() {
		inc, scanErr := scanIncident(rows)
		if scanErr != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, inc)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// GetIncidentDetail returns one incident along with all recorded agent actions in chronological order.
func (s *Service) GetIncidentDetail(ctx context.Context, workspaceID, incidentID string) (Incident, error) {
	if _, err := uuid.Parse(incidentID); err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	row := s.pool.QueryRow(ctx, `
		SELECT i.id::text, i.workspace_id::text, coalesce(i.assignment_id::text, ''),
		       i.object_kind, i.object_id::text, i.object_name,
		       i.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
		       i.delegated_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
		       i.trigger_kind, coalesce(i.alert_event_id::text, ''),
		       coalesce(ae.rule_name, ''), coalesce(ae.severity, ''), coalesce(ae.state, ''),
		       coalesce(i.topic_id::text, ''), coalesce(i.run_id::text, ''),
		       i.state, i.title, i.diagnosis, i.resolution, i.actions_count,
		       i.started_at, i.finished_at, i.created_at, i.updated_at
		FROM agent_ops_incidents i
		LEFT JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		LEFT JOIN users u ON u.id = i.delegated_by
		LEFT JOIN alert_events ae ON ae.id = i.alert_event_id AND ae.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.id = $2`, workspaceID, incidentID)
	inc, err := scanIncident(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Incident{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	actions, err := s.ListActions(ctx, workspaceID, ActionFilter{IncidentID: incidentID, Limit: 200})
	if err != nil {
		return Incident{}, err
	}
	// Chronological order for replay timeline.
	for i, j := 0, len(actions)-1; i < j; i, j = i+1, j-1 {
		actions[i], actions[j] = actions[j], actions[i]
	}
	inc.Actions = actions
	return inc, nil
}

// opsPointSQL narrows a query to the ops permission points declared in model.go.
func opsPointSQL(alias string) string {
	conds := make([]string, 0, len(opsPermissionPrefixes)+len(opsPermissionPoints))
	for _, prefix := range opsPermissionPrefixes {
		conds = append(conds, fmt.Sprintf("%s.permission_point LIKE '%s%%'", alias, prefix))
	}
	for _, point := range opsPermissionPoints {
		conds = append(conds, fmt.Sprintf("%s.permission_point = '%s'", alias, point))
	}
	return "(" + strings.Join(conds, " OR ") + ")"
}

// ListActions returns ops action records matching the filter, newest first.
func (s *Service) ListActions(ctx context.Context, workspaceID string, filter ActionFilter) ([]ActionRecord, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args := []any{workspaceID}
	// Ops records cover operations on guarded objects; collaboration chatter is still recorded
	// for audit but never shows up as an executed ops action.
	conds := []string{"r.workspace_id = $1", opsPointSQL("r")}
	if filter.AgentID != "" {
		if _, err := uuid.Parse(filter.AgentID); err != nil {
			return []ActionRecord{}, nil
		}
		args = append(args, filter.AgentID)
		conds = append(conds, fmt.Sprintf("r.agent_id = $%d", len(args)))
	}
	if filter.ObjectKind != "" {
		args = append(args, filter.ObjectKind)
		conds = append(conds, fmt.Sprintf("r.object_kind = $%d", len(args)))
	}
	if filter.ObjectID != "" {
		if _, err := uuid.Parse(filter.ObjectID); err != nil {
			return []ActionRecord{}, nil
		}
		args = append(args, filter.ObjectID)
		conds = append(conds, fmt.Sprintf("r.object_id = $%d", len(args)))
	}
	if filter.IncidentID != "" {
		if _, err := uuid.Parse(filter.IncidentID); err != nil {
			return []ActionRecord{}, nil
		}
		args = append(args, filter.IncidentID)
		conds = append(conds, fmt.Sprintf("r.incident_id = $%d", len(args)))
	}
	if filter.AuthMode != "" {
		args = append(args, filter.AuthMode)
		conds = append(conds, fmt.Sprintf("r.auth_mode = $%d", len(args)))
	}
	if filter.Outcome != "" {
		args = append(args, filter.Outcome)
		conds = append(conds, fmt.Sprintf("r.outcome = $%d", len(args)))
	}
	args = append(args, limit)

	query := fmt.Sprintf(`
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
		WHERE %s
		ORDER BY r.created_at DESC
		LIMIT $%d`, strings.Join(conds, " AND "), len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]ActionRecord, 0)
	for rows.Next() {
		var rec ActionRecord
		var reqJSON, respJSON []byte
		if err := rows.Scan(
			&rec.ID, &rec.WorkspaceID,
			&rec.AgentID, &rec.AgentName, &rec.AgentAvatar,
			&rec.RunID, &rec.TopicID, &rec.IncidentID,
			&rec.DelegatedBy, &rec.DelegatedByName,
			&rec.PermissionPoint, &rec.HTTPMethod, &rec.TargetPath,
			&rec.ObjectKind, &rec.ObjectID, &rec.ObjectName, &rec.ActionLabel,
			&rec.AuthMode, &rec.OperationID, &rec.StatusCode, &rec.Outcome,
			&reqJSON, &respJSON, &rec.DurationMS, &rec.Notified, &rec.CreatedAt,
		); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if len(reqJSON) > 0 {
			_ = json.Unmarshal(reqJSON, &rec.RequestSummary)
		}
		if len(respJSON) > 0 {
			_ = json.Unmarshal(respJSON, &rec.ResponseSummary)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// GetOverview summarizes workspace autonomous ops activity and the live roster of on-duty agents.
func (s *Service) GetOverview(ctx context.Context, workspaceID string) (Overview, error) {
	since := s.now().Add(-24 * time.Hour)
	var ov Overview
	ov.OnDutyAgents = []OnDutyAgent{}

	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM object_agent_assignments WHERE workspace_id = $1`, workspaceID).Scan(&ov.AssignedObjects)
	_ = s.pool.QueryRow(ctx, `SELECT count(DISTINCT agent_id) FROM object_agent_assignments WHERE workspace_id = $1`, workspaceID).Scan(&ov.ActiveAgents)
	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FROM agent_ops_incidents
		WHERE workspace_id = $1 AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')`, workspaceID).Scan(&ov.ActiveIncidents)
	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FROM agent_ops_incidents
		WHERE workspace_id = $1 AND state = 'resolved' AND updated_at >= $2`, workspaceID, since).Scan(&ov.ResolvedIncidents24h)
	_ = s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT count(*) FROM agent_action_records
		WHERE workspace_id = $1 AND outcome = 'succeeded' AND created_at >= $2
		  AND %s`, opsPointSQL("agent_action_records")), workspaceID, since).Scan(&ov.AutonomousActions24h)
	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FROM agent_ops_incidents
		WHERE workspace_id = $1 AND state = 'awaiting_approval'`, workspaceID).Scan(&ov.AwaitingApprovals)

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT a.id::text, a.name, coalesce(a.avatar, ''), a.enabled,
		       count(DISTINCT oa.id) AS guarded_count,
		       coalesce((
		           SELECT count(*) FROM agent_ops_incidents i
		           WHERE i.workspace_id = $1 AND i.agent_id = a.id
		             AND i.state IN ('queued', 'investigating', 'acting', 'awaiting_approval')
		       ), 0) AS active_incidents,
		       coalesce((
		           SELECT count(*) FROM agent_action_records r
		           WHERE r.workspace_id = $1 AND r.agent_id = a.id AND r.created_at >= $2
		             AND %s
		       ), 0) AS actions_24h
		FROM object_agent_assignments oa
		JOIN agents a ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
		WHERE oa.workspace_id = $1
		GROUP BY a.id, a.name, a.avatar, a.enabled
		ORDER BY active_incidents DESC, guarded_count DESC, a.name ASC`, opsPointSQL("r")), workspaceID, since)
	if err != nil {
		return ov, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	latestByAgent := s.loadLatestIncidentsByAgent(ctx, workspaceID)
	for rows.Next() {
		var item OnDutyAgent
		if err := rows.Scan(
			&item.AgentID, &item.AgentName, &item.AgentAvatar, &item.AgentEnabled,
			&item.GuardedCount, &item.ActiveIncidents, &item.Actions24h,
		); err != nil {
			continue
		}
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
		ov.OnDutyAgents = append(ov.OnDutyAgents, item)
	}
	return ov, nil
}

func (s *Service) verifyObjectExists(ctx context.Context, workspaceID, kind, objectID string) (string, error) {
	var name string
	var err error
	switch kind {
	case ObjectMachine:
		err = s.pool.QueryRow(ctx, `
			SELECT coalesce(nullif(name, ''), hostname) FROM machines
			WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, objectID).Scan(&name)
	case ObjectCluster:
		err = s.pool.QueryRow(ctx, `
			SELECT name FROM clusters
			WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`, workspaceID, objectID).Scan(&name)
	case ObjectEnvironment:
		err = s.pool.QueryRow(ctx, `
			SELECT name FROM environments
			WHERE workspace_id = $1 AND id = $2`, workspaceID, objectID).Scan(&name)
	case ObjectApp:
		err = s.pool.QueryRow(ctx, `
			SELECT name FROM apps
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, objectID).Scan(&name)
	case ObjectProject:
		err = s.pool.QueryRow(ctx, `
			SELECT name FROM projects
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, objectID).Scan(&name)
	default:
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": kind})
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return name, nil
}

func (s *Service) loadObjectNameMap(ctx context.Context, workspaceID string) map[string]string {
	out := map[string]string{}
	load := func(prefix, q string) {
		rows, err := s.pool.Query(ctx, q, workspaceID)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				out[prefix+":"+id] = name
			}
		}
	}
	load(ObjectMachine, `SELECT id::text, coalesce(nullif(name, ''), hostname) FROM machines WHERE workspace_id = $1`)
	load(ObjectCluster, `SELECT id::text, name FROM clusters WHERE workspace_id = $1`)
	load(ObjectEnvironment, `SELECT id::text, name FROM environments WHERE workspace_id = $1`)
	load(ObjectApp, `SELECT id::text, name FROM apps WHERE workspace_id = $1`)
	load(ObjectProject, `SELECT id::text, name FROM projects WHERE workspace_id = $1`)
	return out
}

func (s *Service) loadActiveIncidentsByObject(ctx context.Context, workspaceID string) map[string]IncidentSummary {
	out := map[string]IncidentSummary{}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (object_kind, object_id)
		       object_kind, object_id::text, id::text, state, trigger_kind, title,
		       coalesce(topic_id::text, ''), coalesce(run_id::text, ''), actions_count, started_at, updated_at
		FROM agent_ops_incidents
		WHERE workspace_id = $1 AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')
		ORDER BY object_kind, object_id, created_at DESC`, workspaceID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var kind, objID string
		var sum IncidentSummary
		if rows.Scan(&kind, &objID, &sum.ID, &sum.State, &sum.TriggerKind, &sum.Title,
			&sum.TopicID, &sum.RunID, &sum.ActionsCount, &sum.StartedAt, &sum.UpdatedAt) == nil {
			out[kind+":"+objID] = sum
		}
	}
	return out
}

func (s *Service) loadLatestIncidentsByAgent(ctx context.Context, workspaceID string) map[string]IncidentSummary {
	out := map[string]IncidentSummary{}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (agent_id)
		       agent_id::text, id::text, state, trigger_kind, title,
		       coalesce(topic_id::text, ''), coalesce(run_id::text, ''), actions_count, started_at, updated_at
		FROM agent_ops_incidents
		WHERE workspace_id = $1
		ORDER BY agent_id,
		         CASE WHEN state IN ('queued', 'investigating', 'acting', 'awaiting_approval') THEN 0 ELSE 1 END,
		         created_at DESC`, workspaceID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var agentID string
		var sum IncidentSummary
		if rows.Scan(&agentID, &sum.ID, &sum.State, &sum.TriggerKind, &sum.Title,
			&sum.TopicID, &sum.RunID, &sum.ActionsCount, &sum.StartedAt, &sum.UpdatedAt) == nil {
			out[agentID] = sum
		}
	}
	return out
}

type objActivityStats struct {
	incidents int
	actions   int
	lastAt    *time.Time
}

func (s *Service) loadObjectActivityStats(ctx context.Context, workspaceID string) map[string]objActivityStats {
	out := map[string]objActivityStats{}
	since := s.now().Add(-7 * 24 * time.Hour)
	if rows, err := s.pool.Query(ctx, `
		SELECT object_kind, object_id::text, count(*), max(updated_at)
		FROM agent_ops_incidents
		WHERE workspace_id = $1 AND created_at >= $2
		GROUP BY object_kind, object_id`, workspaceID, since); err == nil {
		for rows.Next() {
			var kind, id string
			var cnt int
			var last time.Time
			if rows.Scan(&kind, &id, &cnt, &last) == nil {
				key := kind + ":" + id
				st := out[key]
				st.incidents = cnt
				t := last
				st.lastAt = &t
				out[key] = st
			}
		}
		rows.Close()
	}
	if rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT object_kind, object_id::text, count(*), max(created_at)
		FROM agent_action_records
		WHERE workspace_id = $1 AND object_id IS NOT NULL AND created_at >= $2
		  AND %s
		GROUP BY object_kind, object_id`, opsPointSQL("agent_action_records")), workspaceID, since); err == nil {
		for rows.Next() {
			var kind, id string
			var cnt int
			var last time.Time
			if rows.Scan(&kind, &id, &cnt, &last) == nil {
				key := kind + ":" + id
				st := out[key]
				st.actions = cnt
				if st.lastAt == nil || last.After(*st.lastAt) {
					t := last
					st.lastAt = &t
				}
				out[key] = st
			}
		}
		rows.Close()
	}
	return out
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanIncident(row rowScanner) (Incident, error) {
	var inc Incident
	err := row.Scan(
		&inc.ID, &inc.WorkspaceID, &inc.AssignmentID,
		&inc.ObjectKind, &inc.ObjectID, &inc.ObjectName,
		&inc.AgentID, &inc.AgentName, &inc.AgentAvatar,
		&inc.DelegatedBy, &inc.DelegatedByName,
		&inc.TriggerKind, &inc.AlertEventID,
		&inc.AlertRuleName, &inc.AlertSeverity, &inc.AlertState,
		&inc.TopicID, &inc.RunID,
		&inc.State, &inc.Title, &inc.Diagnosis, &inc.Resolution, &inc.ActionsCount,
		&inc.StartedAt, &inc.FinishedAt, &inc.CreatedAt, &inc.UpdatedAt,
	)
	return inc, err
}

func normalizeSeverities(in []string) []string {
	if len(in) == 0 {
		return []string{"critical", "warning"}
	}
	allowed := map[string]bool{"critical": true, "warning": true, "info": true}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if allowed[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{"critical", "warning"}
	}
	return out
}

func filterRelevantPermissions(relevant, granted []string) []string {
	if len(relevant) == 0 || len(granted) == 0 {
		return []string{}
	}
	set := make(map[string]bool, len(granted))
	for _, p := range granted {
		set[p] = true
	}
	out := make([]string, 0, len(relevant))
	for _, p := range relevant {
		if set[p] {
			out = append(out, p)
		}
	}
	return out
}
