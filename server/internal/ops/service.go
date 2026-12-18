package ops

import (
	"context"
	"errors"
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
	"github.com/podgents/podgents/server/internal/sqlkit"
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

	if s.agents != nil {
		grant, gErr := s.agents.PermissionGrant(ctx, workspaceID, agentID, actorID, false)
		if gErr != nil {
			return Assignment{}, gErr
		}
		if !grant.CanUse {
			return Assignment{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"reason": "agent_usage_denied"})
		}
	}
	archivedAt, err := sqlkit.QueryScalar[*time.Time](ctx, s.pool,
		`SELECT archived_at FROM agents WHERE workspace_id = $1 AND id = $2`, workspaceID, agentID)
	if sqlkit.IsNotFound(err) {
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
	note := truncateRunes(strings.TrimSpace(in.Note), 2000)

	now := s.now()
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		id, txErr := sqlkit.QueryScalar[string](ctx, tx, `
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
			autonomyMode, severities, cooldown, notifyOnAction, note, now)
		if txErr != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if txErr := audit.Write(ctx, tx, audit.Entry{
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
		}); txErr != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}); err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			return Assignment{}, apiErr
		}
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

	return sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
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
		return nil
	})
}

// ListAssignments returns enriched responsible-agent assignments matching the filter.
func (s *Service) ListAssignments(ctx context.Context, workspaceID string, filter AssignmentFilter) ([]Assignment, error) {
	if filter.Scope != nil && filter.Scope.IsEmpty() {
		return []Assignment{}, nil
	}
	w := sqlkit.NewWhere()
	w.AndEq("oa.workspace_id", workspaceID)
	w.And("a.deleted_at IS NULL")
	w.And("a.archived_at IS NULL")
	if filter.ObjectKind != "" {
		w.AndEq("oa.object_kind", filter.ObjectKind)
	}
	if filter.ObjectID != "" {
		if _, err := uuid.Parse(filter.ObjectID); err != nil {
			return []Assignment{}, nil
		}
		w.AndEq("oa.object_id", filter.ObjectID)
	}
	if filter.AgentID != "" {
		if _, err := uuid.Parse(filter.AgentID); err != nil {
			return []Assignment{}, nil
		}
		w.AndEq("oa.agent_id", filter.AgentID)
	}
	addReadScopeCond("oa", filter.Scope, w)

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
		` + w.Clause() + `
		ORDER BY oa.updated_at DESC`

	out, err := sqlkit.QueryAll(ctx, s.pool, query, func(sc sqlkit.Scanner) (Assignment, error) {
		var item Assignment
		var granted []string
		if err := sc.Scan(
			&item.ID, &item.WorkspaceID, &item.ObjectKind, &item.ObjectID,
			&item.AgentID, &item.AgentName, &item.AgentAvatar, &item.AgentEnabled,
			&item.AssignedBy, &item.AssignedByName,
			&item.AutonomyMode, &item.AlertSeverities, &item.CooldownSeconds, &item.NotifyOnAction, &item.Note,
			&granted,
			&item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return Assignment{}, err
		}
		if item.AlertSeverities == nil {
			item.AlertSeverities = []string{}
		}
		item.RelevantPermissions = RelevantPermissionsForKind(item.ObjectKind)
		item.GrantedPermissions = filterRelevantPermissions(item.RelevantPermissions, granted)
		return item, nil
	}, w.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(out) == 0 {
		return out, nil
	}

	objectIDs := make([]string, len(out))
	for i := range out {
		objectIDs[i] = out[i].ObjectID
	}
	uniqueObjectIDs := sqlkit.UniqueNonEmpty(objectIDs)

	nameMap := s.loadObjectNameMap(ctx, workspaceID, uniqueObjectIDs)
	activeMap := s.loadActiveIncidentsByObject(ctx, workspaceID, uniqueObjectIDs)
	statsMap := s.loadObjectActivityStats(ctx, workspaceID, uniqueObjectIDs)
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

func (s *Service) verifyObjectExists(ctx context.Context, workspaceID, kind, objectID string) (string, error) {
	var name string
	var err error
	switch kind {
	case ObjectMachine:
		name, err = sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT coalesce(nullif(name, ''), hostname) FROM machines
			WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, objectID)
	case ObjectCluster:
		name, err = sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT name FROM clusters
			WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`, workspaceID, objectID)
	case ObjectEnvironment:
		name, err = sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT name FROM environments
			WHERE workspace_id = $1 AND id = $2`, workspaceID, objectID)
	case ObjectApp:
		name, err = sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT name FROM apps
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, objectID)
	case ObjectProject:
		var archivedAt *time.Time
		err = s.pool.QueryRow(ctx, `
			SELECT name, archived_at FROM projects
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, objectID).Scan(&name, &archivedAt)
		if err == nil && archivedAt != nil {
			return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
		}
	default:
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	if sqlkit.IsNotFound(err) {
		return "", v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": kind})
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return name, nil
}
