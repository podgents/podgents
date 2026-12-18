package release

import (
	"context"
	"sort"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ChangeFilter holds change history query filters.
type ChangeFilter struct {
	EnvironmentID string
	Limit         int
}

type selectedTarget struct {
	ClusterID string
	Cluster   string
	Namespace string
}

// ListChanges returns the change history for an app environment, newest first.
func (s *Service) ListChanges(ctx context.Context, workspaceID, appID string, filter ChangeFilter) ([]Change, error) {
	if !isUUID(appID) {
		return nil, errInvalid("app_id", "")
	}
	limit := sqlkit.ClampLimit(filter.Limit, 50, listWindowMax)
	out, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT id::text, app_id::text, environment_id::text, kind, state,
		       coalesce(release_id::text, ''), actor_kind, actor_id::text,
		       coalesce(agent_run_id::text, ''), target, result, trace_id, started_at, finished_at
		FROM app_env_changes
		WHERE workspace_id = $1 AND app_id = $2
		  AND ($3 = '' OR environment_id = NULLIF($3,'')::uuid)
		ORDER BY started_at DESC LIMIT $4`,
		scanChange, workspaceID, appID, filter.EnvironmentID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

func (s *Service) loadChange(ctx context.Context, workspaceID, appID, changeID string) (Change, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound("change_not_found"), `
		SELECT id::text, app_id::text, environment_id::text, kind, state,
		       coalesce(release_id::text, ''), actor_kind, actor_id::text,
		       coalesce(agent_run_id::text, ''), target, result, trace_id, started_at, finished_at
		FROM app_env_changes WHERE workspace_id = $1 AND app_id = $2 AND id = $3`,
		scanChange, workspaceID, appID, changeID)
	if err != nil {
		if _, ok := err.(v1.APIError); ok {
			return Change{}, err
		}
		return Change{}, errUnavailable("")
	}
	return item, nil
}

func scanChange(row sqlkit.Scanner) (Change, error) {
	var item Change
	var target, result []byte
	if err := row.Scan(&item.ID, &item.AppID, &item.EnvironmentID, &item.Kind, &item.State,
		&item.ReleaseID, &item.Actor.Kind, &item.Actor.ID, &item.Actor.RunID,
		&target, &result, &item.TraceID, &item.StartedAt, &item.FinishedAt); err != nil {
		return Change{}, err
	}
	item.Target = unmarshaledMap(target)
	item.Result = unmarshaledMap(result)
	// Receipt signals are only exposed through the permission-filtered release view.
	delete(item.Result, "health_receipt")
	delete(item.Result, "health_pending")
	delete(item.Result, "health_retry")
	item.StartedAt = item.StartedAt.UTC()
	item.FinishedAt = utcPointer(item.FinishedAt)
	return item, nil
}

// selectTargets resolves the target clusters for an ops action within current effective targets.
func (s *Service) selectTargets(ctx context.Context, workspaceID, appID, environmentID string,
	clusterIDs []string) ([]selectedTarget, error) {
	if !isUUID(appID) {
		return nil, errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	environment, err := s.infra.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return nil, err
	}
	namespaces := make(map[string]string, len(environment.Clusters))
	names := make(map[string]string, len(environment.Clusters))
	for _, item := range environment.Clusters {
		namespaces[item.ClusterID] = item.Namespace
		names[item.ClusterID] = item.ClusterName
	}
	effective, err := s.effectiveTargets(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, clusterID := range clusterIDs {
		if !isUUID(clusterID) {
			return nil, errInvalid("cluster_ids", "invalid_uuid")
		}
		if !effective[clusterID] {
			return nil, errConflict("cluster_not_a_target", map[string]any{
				"cluster_id": clusterID, "detail": "该集群不是本应用环境当前生效的部署目标",
			})
		}
		wanted[clusterID] = true
	}
	ids := make([]string, 0, len(effective))
	for clusterID := range effective {
		ids = append(ids, clusterID)
	}
	sort.Strings(ids)
	out := make([]selectedTarget, 0, len(ids))
	for _, clusterID := range ids {
		if len(wanted) > 0 && !wanted[clusterID] {
			continue
		}
		namespace := namespaces[clusterID]
		if namespace == "" {
			return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "namespace_missing", "cluster_id": clusterID,
				"detail": "环境映射中没有该集群的命名空间",
			})
		}
		out = append(out, selectedTarget{ClusterID: clusterID, Cluster: names[clusterID], Namespace: namespace})
	}
	if len(out) == 0 {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "no_effective_target",
			"detail": "该应用环境还没有生效的部署目标；先完成一次发布",
		})
	}
	return out, nil
}

func clusterIDsOfSelected(targets []selectedTarget) []string {
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		out = append(out, target.ClusterID)
	}
	return out
}

func workloadNamesFromRecord(appID string, workload map[string]any) []string {
	primary := namesForApp(appID).Deployment
	names := []string{primary}
	rawComps, _ := workload["components"].([]any)
	for _, raw := range rawComps {
		comp, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if wkName, _ := comp["workload_name"].(string); wkName != "" && wkName != primary {
			names = append(names, wkName)
		}
	}
	return names
}

// InFlight returns queued/in-flight releases and ops changes referencing the requested clusters.
func (s *Service) InFlight(ctx context.Context, req infra.InFlightRequest) ([]infra.Dependency, bool, error) {
	if s.pool == nil {
		return nil, false, nil
	}
	releases, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT DISTINCT r.id::text, r.state, r.app_id::text
		FROM releases r JOIN release_targets t ON t.release_id = r.id
		WHERE r.workspace_id = $1 AND r.state IN ('created', 'deploying')
		  AND ($2 = '' OR r.environment_id = NULLIF($2,'')::uuid)
		  AND (coalesce(cardinality($3::uuid[]), 0) = 0 OR t.cluster_id = ANY($3::uuid[]))`,
		func(row sqlkit.Scanner) (infra.Dependency, error) {
			var id, state, appID string
			if err := row.Scan(&id, &state, &appID); err != nil {
				return infra.Dependency{}, err
			}
			return infra.Dependency{
				Kind: "release", ID: id, Name: appID, State: state,
				Detail: "在途发布引用目标集群，需等待其结束后再解除/销毁",
			}, nil
		}, req.WorkspaceID, req.EnvironmentID, req.ClusterIDs)
	if err != nil {
		return nil, false, err
	}
	changes, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, kind, state, app_id::text
		FROM app_env_changes
		WHERE workspace_id = $1 AND state = 'running'
		  AND ($2 = '' OR environment_id = NULLIF($2,'')::uuid)`,
		func(row sqlkit.Scanner) (infra.Dependency, error) {
			var id, kind, state, appID string
			if err := row.Scan(&id, &kind, &state, &appID); err != nil {
				return infra.Dependency{}, err
			}
			return infra.Dependency{
				Kind: "change", ID: id, Name: appID, State: state,
				Detail: "在途应用环境变更（" + kind + "），需等待其结束",
			}, nil
		}, req.WorkspaceID, req.EnvironmentID)
	if err != nil {
		return nil, false, err
	}
	return append(releases, changes...), true, nil
}
