package ops

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ResolveResponsibleAgent returns the effective active assignment for an object,
// skipping archived/deleted/disabled agents and walking multi-hop parent scopes
// (machine -> cluster -> environment, cluster -> environment, app -> project).
func (s *Service) ResolveResponsibleAgent(ctx context.Context, workspaceID, kind, objectID string) (ResolvedAssignment, error) {
	return s.resolveResponsibleAgent(ctx, workspaceID, kind, objectID, false)
}

func (s *Service) resolveResponsibleAgent(ctx context.Context, workspaceID, kind, objectID string, fallbackPausedDirect bool) (ResolvedAssignment, error) {
	if !IsValidObjectKind(kind) || objectID == "" {
		return ResolvedAssignment{}, nil
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return ResolvedAssignment{}, nil
	}
	if kind == ObjectProject {
		active, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
			SELECT EXISTS (SELECT 1 FROM projects
			 WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL AND archived_at IS NULL)`,
			workspaceID, objectID)
		if err != nil {
			return ResolvedAssignment{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if !active {
			return ResolvedAssignment{}, nil
		}
	}

	var pausedDirect *Assignment
	direct, err := s.ListAssignments(ctx, workspaceID, AssignmentFilter{ObjectKind: kind, ObjectID: objectID})
	if err != nil {
		return ResolvedAssignment{}, err
	}
	if len(direct) > 0 {
		a := direct[0]
		if a.AgentEnabled {
			return ResolvedAssignment{Assignment: &a, Inherited: false}, nil
		}
		pausedDirect = &a
	}

	resolveParent := func(parentKind, parentID string) (ResolvedAssignment, bool) {
		list, lErr := s.ListAssignments(ctx, workspaceID, AssignmentFilter{ObjectKind: parentKind, ObjectID: parentID})
		if lErr != nil || len(list) == 0 || !list[0].AgentEnabled {
			return ResolvedAssignment{}, false
		}
		a := list[0]
		return ResolvedAssignment{
			Assignment:        &a,
			Inherited:         true,
			InheritedFromKind: parentKind,
			InheritedFromID:   parentID,
			InheritedFromName: a.ObjectName,
		}, true
	}

	switch kind {
	case ObjectMachine:
		clusterID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT cn.cluster_id::text
			FROM cluster_nodes cn
			JOIN clusters c
			  ON c.id = cn.cluster_id AND c.workspace_id = cn.workspace_id
			 AND c.detached_at IS NULL AND c.destroyed_at IS NULL
			JOIN object_agent_assignments oa
			  ON oa.workspace_id = cn.workspace_id AND oa.object_kind = 'cluster' AND oa.object_id = cn.cluster_id
			JOIN agents a
			  ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
			 AND a.deleted_at IS NULL AND a.archived_at IS NULL AND a.enabled = true
			WHERE cn.workspace_id = $1 AND cn.machine_id = $2 AND cn.state <> 'removed'
			ORDER BY oa.updated_at DESC
			LIMIT 1`, workspaceID, objectID)
		if err == nil && clusterID != "" {
			if res, ok := resolveParent(ObjectCluster, clusterID); ok {
				return res, nil
			}
		}
		envID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT ec.environment_id::text
			FROM cluster_nodes cn
			JOIN clusters c
			  ON c.id = cn.cluster_id AND c.workspace_id = cn.workspace_id
			 AND c.detached_at IS NULL AND c.destroyed_at IS NULL
			JOIN environment_clusters ec
			  ON ec.workspace_id = cn.workspace_id AND ec.cluster_id = cn.cluster_id AND ec.state = 'active'
			JOIN object_agent_assignments oa
			  ON oa.workspace_id = ec.workspace_id AND oa.object_kind = 'environment' AND oa.object_id = ec.environment_id
			JOIN agents a
			  ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
			 AND a.deleted_at IS NULL AND a.archived_at IS NULL AND a.enabled = true
			WHERE cn.workspace_id = $1 AND cn.machine_id = $2 AND cn.state <> 'removed'
			ORDER BY oa.updated_at DESC
			LIMIT 1`, workspaceID, objectID)
		if err == nil && envID != "" {
			if res, ok := resolveParent(ObjectEnvironment, envID); ok {
				return res, nil
			}
		}
	case ObjectCluster:
		envID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT ec.environment_id::text
			FROM environment_clusters ec
			JOIN object_agent_assignments oa
			  ON oa.workspace_id = ec.workspace_id AND oa.object_kind = 'environment' AND oa.object_id = ec.environment_id
			JOIN agents a
			  ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
			 AND a.deleted_at IS NULL AND a.archived_at IS NULL AND a.enabled = true
			WHERE ec.workspace_id = $1 AND ec.cluster_id = $2 AND ec.state = 'active'
			ORDER BY oa.updated_at DESC
			LIMIT 1`, workspaceID, objectID)
		if err == nil && envID != "" {
			if res, ok := resolveParent(ObjectEnvironment, envID); ok {
				return res, nil
			}
		}
	case ObjectApp:
		projectID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT pa.project_id::text
			FROM project_apps pa
			JOIN projects p
			  ON p.id = pa.project_id AND p.workspace_id = pa.workspace_id
			 AND p.deleted_at IS NULL AND p.archived_at IS NULL
			JOIN object_agent_assignments oa
			  ON oa.workspace_id = pa.workspace_id AND oa.object_kind = 'project' AND oa.object_id = pa.project_id
			JOIN agents a
			  ON a.id = oa.agent_id AND a.workspace_id = oa.workspace_id
			 AND a.deleted_at IS NULL AND a.archived_at IS NULL AND a.enabled = true
			WHERE pa.workspace_id = $1 AND pa.app_id = $2
			ORDER BY pa.linked_at ASC
			LIMIT 1`, workspaceID, objectID)
		if err == nil && projectID != "" {
			if res, ok := resolveParent(ObjectProject, projectID); ok {
				return res, nil
			}
		}
	}

	if fallbackPausedDirect && pausedDirect != nil {
		return ResolvedAssignment{Assignment: pausedDirect, Inherited: false}, nil
	}
	return ResolvedAssignment{}, nil
}

// loadObjectNameMap resolves display names for the requested object IDs in a single UNION ALL query.
func (s *Service) loadObjectNameMap(ctx context.Context, workspaceID string, objectIDs []string) map[string]string {
	if len(objectIDs) == 0 {
		return map[string]string{}
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT 'machine' AS kind, id::text, coalesce(nullif(name, ''), hostname) FROM machines WHERE workspace_id = $1 AND id = ANY($2::uuid[])
		UNION ALL
		SELECT 'cluster', id::text, name FROM clusters WHERE workspace_id = $1 AND id = ANY($2::uuid[])
		UNION ALL
		SELECT 'environment', id::text, name FROM environments WHERE workspace_id = $1 AND id = ANY($2::uuid[])
		UNION ALL
		SELECT 'app', id::text, name FROM apps WHERE workspace_id = $1 AND id = ANY($2::uuid[])
		UNION ALL
		SELECT 'project', id::text, name FROM projects WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		func(sc sqlkit.Scanner) (string, string, error) {
			var kind, id, name string
			if err := sc.Scan(&kind, &id, &name); err != nil {
				return "", "", err
			}
			return kind + ":" + id, name, nil
		}, workspaceID, objectIDs)
	if err != nil {
		return map[string]string{}
	}
	return out
}

func (s *Service) loadActiveIncidentsByObject(ctx context.Context, workspaceID string, objectIDs []string) map[string]IncidentSummary {
	if len(objectIDs) == 0 {
		return map[string]IncidentSummary{}
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT DISTINCT ON (object_kind, object_id)
		       object_kind, object_id::text, id::text, state, trigger_kind, title,
		       coalesce(topic_id::text, ''), coalesce(run_id::text, ''), actions_count, started_at, updated_at
		FROM agent_ops_incidents
		WHERE workspace_id = $1 AND object_id = ANY($2::uuid[]) AND state IN `+activeIncidentStatesSQL+`
		ORDER BY object_kind, object_id, created_at DESC`,
		func(sc sqlkit.Scanner) (string, IncidentSummary, error) {
			var kind, objID string
			var sum IncidentSummary
			if err := sc.Scan(&kind, &objID, &sum.ID, &sum.State, &sum.TriggerKind, &sum.Title,
				&sum.TopicID, &sum.RunID, &sum.ActionsCount, &sum.StartedAt, &sum.UpdatedAt); err != nil {
				return "", IncidentSummary{}, err
			}
			return kind + ":" + objID, sum, nil
		}, workspaceID, objectIDs)
	if err != nil {
		return map[string]IncidentSummary{}
	}
	return out
}

func (s *Service) loadLatestIncidentsByAgent(ctx context.Context, workspaceID string, scope *ReadScope) map[string]IncidentSummary {
	if scope != nil && scope.IsEmpty() {
		return map[string]IncidentSummary{}
	}
	w := sqlkit.NewWhere()
	w.AndEq("i.workspace_id", workspaceID)
	orderBy := "ORDER BY i.agent_id, CASE WHEN i.state IN " + activeIncidentStatesSQL + " THEN 0 ELSE 1 END, i.created_at DESC"
	if scope != nil {
		w.And("i.state IN " + activeIncidentStatesSQL)
		addReadScopeCond("i", scope, w)
		orderBy = "ORDER BY i.agent_id, i.created_at DESC"
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT DISTINCT ON (i.agent_id)
		       i.agent_id::text, i.id::text, i.state, i.trigger_kind, i.title,
		       coalesce(i.topic_id::text, ''), coalesce(i.run_id::text, ''),
		       i.actions_count, i.started_at, i.updated_at
		FROM agent_ops_incidents i
		`+w.Clause()+`
		`+orderBy,
		func(sc sqlkit.Scanner) (string, IncidentSummary, error) {
			var agentID string
			var sum IncidentSummary
			err := sc.Scan(&agentID, &sum.ID, &sum.State, &sum.TriggerKind, &sum.Title,
				&sum.TopicID, &sum.RunID, &sum.ActionsCount, &sum.StartedAt, &sum.UpdatedAt)
			return agentID, sum, err
		}, w.Args()...)
	if err != nil {
		return map[string]IncidentSummary{}
	}
	return out
}

type objActivityStats struct {
	incidents int
	actions   int
	lastAt    *time.Time
}

func (s *Service) loadObjectActivityStats(ctx context.Context, workspaceID string, objectIDs []string) map[string]objActivityStats {
	out := map[string]objActivityStats{}
	if len(objectIDs) == 0 {
		return out
	}
	since := s.now().Add(-7 * 24 * time.Hour)
	type statRow struct {
		key  string
		cnt  int
		last time.Time
	}
	scanStat := func(sc sqlkit.Scanner) (statRow, error) {
		var kind, id string
		var r statRow
		err := sc.Scan(&kind, &id, &r.cnt, &r.last)
		r.key = kind + ":" + id
		return r, err
	}
	if incRows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT object_kind, object_id::text, count(*), max(updated_at)
		FROM agent_ops_incidents
		WHERE workspace_id = $1 AND object_id = ANY($2::uuid[]) AND created_at >= $3
		GROUP BY object_kind, object_id`, scanStat, workspaceID, objectIDs, since); err == nil {
		for _, r := range incRows {
			st := out[r.key]
			st.incidents = r.cnt
			t := r.last
			st.lastAt = &t
			out[r.key] = st
		}
	}
	if actRows, err := sqlkit.QueryAll(ctx, s.pool, fmt.Sprintf(`
		SELECT object_kind, object_id::text, count(*), max(created_at)
		FROM agent_action_records
		WHERE workspace_id = $1 AND object_id = ANY($2::uuid[]) AND created_at >= $3
		  AND %s
		GROUP BY object_kind, object_id`, opsPointSQL("agent_action_records")), scanStat, workspaceID, objectIDs, since); err == nil {
		for _, r := range actRows {
			st := out[r.key]
			st.actions = r.cnt
			if st.lastAt == nil || r.last.After(*st.lastAt) {
				t := r.last
				st.lastAt = &t
			}
			out[r.key] = st
		}
	}
	return out
}
