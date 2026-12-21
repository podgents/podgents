package infra

import (
	"context"
	"slices"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) targetCheck(ctx context.Context, workspaceID, clusterID string) (DependencyCheck, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT t.app_id, t.environment_id, coalesce(e.name, ''), t.state,
		       coalesce((t.workload->>'name'), '')
		FROM deployment_targets t LEFT JOIN environments e ON e.id = t.environment_id
		WHERE t.workspace_id = $1 AND t.cluster_id = $2 AND t.state <> 'exited'
		ORDER BY t.updated_at DESC`,
		func(sc sqlkit.Scanner) (Dependency, error) {
			var appID, environmentID, environmentName, state, workload string
			if err := sc.Scan(&appID, &environmentID, &environmentName, &state, &workload); err != nil {
				return Dependency{}, err
			}
			detail := "该集群上仍有本应用环境的负载"
			if workload != "" {
				detail = "工作负载 " + workload + " 仍在该集群"
			}
			return Dependency{
				Kind: "deployment_target", ID: appID + ":" + environmentID, Name: environmentName,
				State: state, Detail: detail,
			}, nil
		}, workspaceID, clusterID)
	if err != nil {
		return DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}, errUnavailable("")
	}
	check := DependencyCheck{Name: "deployment_targets", State: "ok", Items: items}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "先通过部署收口退出目标负载与入口后端"
	}
	return check, nil
}

func (s *Service) targetCheckForEnvironmentWith(ctx context.Context, db querier, workspaceID, environmentID, clusterID string) (DependencyCheck, error) {
	items, err := sqlkit.QueryAll(ctx, db, `
		SELECT app_id, state FROM deployment_targets
		WHERE workspace_id = $1 AND environment_id = $2 AND cluster_id = $3 AND state <> 'exited'`,
		func(sc sqlkit.Scanner) (Dependency, error) {
			var appID, state string
			if err := sc.Scan(&appID, &state); err != nil {
				return Dependency{}, err
			}
			return Dependency{Kind: "deployment_target", ID: appID, State: state}, nil
		}, workspaceID, environmentID, clusterID)
	if err != nil {
		return DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}, errUnavailable("")
	}
	check := DependencyCheck{Name: "deployment_targets", State: "ok", Items: items}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "该集群上仍有本环境的部署目标"
	}
	return check, nil
}

func (s *Service) environmentTargetCheckWith(ctx context.Context, db querier, workspaceID, environmentID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}
	count, err := sqlkit.QueryScalar[int](ctx, db, `
		SELECT count(*) FROM deployment_targets
		WHERE workspace_id = $1 AND environment_id = $2 AND state <> 'exited'`,
		workspaceID, environmentID)
	if err != nil {
		return check, errUnavailable("")
	}
	if count > 0 {
		check.State = "blocked"
		check.Detail = "环境仍有未收口的部署目标"
		check.Items = append(check.Items, Dependency{Kind: "deployment_target", Name: "未收口目标", State: "active"})
	}
	return check, nil
}

func (s *Service) ingressCheck(ctx context.Context, workspaceID, clusterID string) (DependencyCheck, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT r.id, r.host, r.path, e.name
		FROM ingress_routes r
		JOIN environment_clusters ec ON ec.environment_id = r.environment_id AND ec.cluster_id = $2
		JOIN environments e ON e.id = r.environment_id
		WHERE r.workspace_id = $1`,
		func(sc sqlkit.Scanner) (Dependency, error) {
			var id, host, path, environmentName string
			if err := sc.Scan(&id, &host, &path, &environmentName); err != nil {
				return Dependency{}, err
			}
			return Dependency{
				Kind: "ingress_route", ID: id, Name: host + path, State: "bound",
				Detail: "环境 " + environmentName + " 的入口指向该集群",
			}, nil
		}, workspaceID, clusterID)
	if err != nil {
		return DependencyCheck{Name: "ingress_routes", State: "ok", Items: []Dependency{}}, errUnavailable("")
	}
	check := DependencyCheck{Name: "ingress_routes", State: "ok", Items: items}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "入口后端仍引用该集群，需先移除入口或退出目标"
	}
	return check, nil
}

func (s *Service) environmentRouteCheckWith(ctx context.Context, db querier, workspaceID, environmentID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "ingress_routes", State: "ok", Items: []Dependency{}}
	count, err := sqlkit.QueryScalar[int](ctx, db, `
		SELECT count(*) FROM ingress_routes WHERE workspace_id = $1 AND environment_id = $2`,
		workspaceID, environmentID)
	if err != nil {
		return check, errUnavailable("")
	}
	if count > 0 {
		check.State = "blocked"
		check.Detail = "环境仍绑定入口域名"
		check.Items = append(check.Items, Dependency{Kind: "ingress_route", Name: "入口绑定", State: "bound"})
	}
	return check, nil
}

// environmentClusterRouteCheckWith checks ingress routes targeting clusterID via deployed targets, app scope, or unscoped fallback.
func (s *Service) environmentClusterRouteCheckWith(ctx context.Context, db querier, workspaceID, environmentID, clusterID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "ingress_routes", State: "ok", Items: []Dependency{}}
	rows, err := db.Query(ctx, `
		SELECT r.id, r.host, r.path, r.deployed_targets, r.observations,
		       s.id IS NOT NULL, coalesce(s.cluster_ids, '{}'::uuid[]), s.pending, s.effective
		FROM ingress_routes r
		LEFT JOIN app_environment_scopes s
		       ON s.workspace_id = r.workspace_id AND s.app_id = r.app_id AND s.environment_id = r.environment_id
		WHERE r.workspace_id = $1 AND r.environment_id = $2`,
		workspaceID, environmentID)
	if err != nil {
		return check, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var id, host, path string
		var deployedRaw, obsRaw, pendingRaw, effectiveRaw []byte
		var hasScope bool
		var scopeClusters []string
		if err := rows.Scan(&id, &host, &path, &deployedRaw, &obsRaw,
			&hasScope, &scopeClusters, &pendingRaw, &effectiveRaw); err != nil {
			return check, errUnavailable("")
		}
		targetsCluster := targetsContainCluster(deployedRaw, obsRaw, clusterID)
		if !targetsCluster {
			if !hasScope {
				targetsCluster = true
			} else {
				targetsCluster = slices.Contains(scopeClusters, clusterID)
				if !targetsCluster {
					if snap := decodeSnapshot(pendingRaw); snap != nil && slices.Contains(snap.ClusterIDs, clusterID) {
						targetsCluster = true
					}
				}
				if !targetsCluster {
					if snap := decodeSnapshot(effectiveRaw); snap != nil && slices.Contains(snap.ClusterIDs, clusterID) {
						targetsCluster = true
					}
				}
			}
		}
		if !targetsCluster {
			continue
		}
		check.Items = append(check.Items, Dependency{
			Kind: "ingress_route", ID: id, Name: host + path, State: "bound",
			Detail: "入口路由仍关联该集群",
		})
	}
	if err := rows.Err(); err != nil {
		return check, errUnavailable("")
	}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "该集群仍被环境入口引用"
	}
	return check, nil
}

func targetsContainCluster(deployedRaw, obsRaw []byte, clusterID string) bool {
	for _, target := range decodeDeployedTargets(deployedRaw) {
		if target.ClusterID == clusterID {
			return true
		}
	}
	payload := unmarshalMap(obsRaw)
	if rawTargets, ok := payload["gateway_targets"].([]any); ok {
		for _, raw := range rawTargets {
			if entry, ok := raw.(map[string]any); ok && stringParam(entry, "cluster_id") == clusterID {
				return true
			}
		}
	}
	return false
}

// environmentInFlightReleaseCheckWith checks both releases and app_deploys in a single UNION ALL query.
func (s *Service) environmentInFlightReleaseCheckWith(ctx context.Context, db querier, workspaceID, environmentID, appID string) (DependencyCheck, error) {
	items, err := sqlkit.QueryAll(ctx, db, `
		SELECT id, state, '发布' AS label FROM releases
		WHERE workspace_id = $1 AND environment_id = $2
		  AND ($3 = '' OR app_id = NULLIF($3,'')::uuid)
		  AND state IN ('created', 'deploying')
		UNION ALL
		SELECT id, state, '部署' AS label FROM app_deploys
		WHERE workspace_id = $1 AND environment_id = $2
		  AND ($3 = '' OR app_id = NULLIF($3,'')::uuid)
		  AND state IN ('building', 'conflict', 'deploying')`,
		func(sc sqlkit.Scanner) (Dependency, error) {
			var id, state, label string
			if err := sc.Scan(&id, &state, &label); err != nil {
				return Dependency{}, err
			}
			return Dependency{Kind: "release", ID: id, Name: label, State: state}, nil
		}, workspaceID, environmentID, appID)
	if err != nil {
		return DependencyCheck{Name: "releases", State: "ok", Items: []Dependency{}}, errUnavailable("")
	}
	check := DependencyCheck{Name: "releases", State: "ok", Items: items}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "仍有排队/在途发布或部署"
	}
	return check, nil
}

func (s *Service) operationCheck(ctx context.Context, workspaceID, clusterID, ignoreOperationID, environmentID string) (DependencyCheck, error) {
	return s.operationCheckWith(ctx, s.pool, workspaceID, clusterID, ignoreOperationID, environmentID)
}

func (s *Service) operationCheckWith(ctx context.Context, db querier, workspaceID, clusterID, ignoreOperationID, environmentID string) (DependencyCheck, error) {
	items, err := sqlkit.QueryAll(ctx, db, `
		SELECT id, kind, state FROM infra_operations
		WHERE workspace_id = $1
		  AND state IN ('queued', 'running', 'blocked', 'unknown')
		  AND ($2 = '' OR cluster_id = NULLIF($2,'')::uuid)
		  AND ($3 = '' OR environment_id = NULLIF($3,'')::uuid)
		  AND ($4 = '' OR id <> NULLIF($4,'')::uuid)
		ORDER BY created_at`,
		func(sc sqlkit.Scanner) (Dependency, error) {
			var id, kind, state string
			if err := sc.Scan(&id, &kind, &state); err != nil {
				return Dependency{}, err
			}
			return Dependency{Kind: "infra_operation", ID: id, Name: kind, State: state}, nil
		}, workspaceID, clusterID, environmentID, ignoreOperationID)
	if err != nil {
		return DependencyCheck{Name: "infra_operations", State: "ok", Items: []Dependency{}}, errUnavailable("")
	}
	check := DependencyCheck{Name: "infra_operations", State: "ok", Items: items}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "仍有排队/在途基础设施操作，需先完成或取消"
	}
	return check, nil
}

func (s *Service) scopeCheckWith(ctx context.Context, db querier, workspaceID, environmentID, clusterID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "app_scopes", State: "ok", Items: []Dependency{}}
	rows, err := db.Query(ctx, `
		SELECT app_id, cluster_ids, pending
		FROM app_environment_scopes WHERE workspace_id = $1 AND environment_id = $2`,
		workspaceID, environmentID)
	if err != nil {
		return check, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var appID string
		var clusterIDs []string
		var pending []byte
		if err := rows.Scan(&appID, &clusterIDs, &pending); err != nil {
			return check, errUnavailable("")
		}
		// Only saved and pending configurations count as mapping dependencies; effective is a historical snapshot.
		referenced := clusterID == ""
		if clusterID != "" {
			if slices.Contains(clusterIDs, clusterID) {
				referenced = true
			}
			if !referenced {
				if snapshot := decodeSnapshot(pending); snapshot != nil && slices.Contains(snapshot.ClusterIDs, clusterID) {
					referenced = true
				}
			}
		}
		if !referenced {
			continue
		}
		check.Items = append(check.Items, Dependency{
			Kind: "app_scope", ID: appID, Name: "应用环境范围", State: "active",
			Detail: "应用已保存的范围引用该环境/集群",
		})
	}
	if err := rows.Err(); err != nil {
		return check, errUnavailable("")
	}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "先调整应用范围并部署收口，再移除环境或集群映射"
	}
	return check, nil
}

func (s *Service) releaseCheck(ctx context.Context, req InFlightRequest) DependencyCheck {
	check := DependencyCheck{Name: "releases", State: "ok", Items: []Dependency{}}
	if s.release == nil {
		check.State = "unavailable"
		check.Detail = "发布模块未接入（T14），无法核实排队/在途发布；解除纳管可继续，销毁必须等核验能力就绪"
		return check
	}
	items, ok, err := s.release.InFlight(ctx, req)
	if err != nil || !ok {
		check.State = "unavailable"
		check.Detail = "发布模块核验失败，不能当作没有在途发布"
		return check
	}
	check.Items = append(check.Items, items...)
	if len(items) > 0 {
		check.State = "blocked"
		check.Detail = "仍有排队/在途发布引用这些集群"
	}
	return check
}
