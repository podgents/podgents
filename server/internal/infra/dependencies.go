package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Dependency is an item that blocks detaching/destroying or removing a mapping.
type Dependency struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// DependencyCheck is the verification result for one dependency category.
// state=ok means verified with no dependencies; blocked means dependencies exist; unavailable means verification failed (never treat as none).
type DependencyCheck struct {
	Name   string       `json:"name"`
	State  string       `json:"state"`
	Detail string       `json:"detail,omitempty"`
	Items  []Dependency `json:"items"`
}

// DependencyReport aggregates all dependency checks.
type DependencyReport struct {
	Checks     []DependencyCheck `json:"checks"`
	Blocked    bool              `json:"blocked"`
	Incomplete bool              `json:"incomplete"`
}

// InFlightRequest is the condition for the release module to check queued/in-flight operations.
type InFlightRequest struct {
	WorkspaceID   string
	ClusterIDs    []string
	AppID         string
	EnvironmentID string
}

// DeployTargets is implemented by the release module: it verifies queued/in-flight releases and infra operations referencing these clusters.
//
// ok=false means the module could not verify; callers must treat it as incomplete evidence, not as no dependencies.
type DeployTargets interface {
	InFlight(ctx context.Context, req InFlightRequest) (items []Dependency, ok bool, err error)
}

func newReport() DependencyReport {
	return DependencyReport{Checks: []DependencyCheck{}}
}

func (r *DependencyReport) add(check DependencyCheck) {
	if check.Items == nil {
		check.Items = []Dependency{}
	}
	if check.State == "blocked" {
		r.Blocked = true
	}
	if check.State == "unavailable" {
		r.Incomplete = true
	}
	r.Checks = append(r.Checks, check)
}

// checkClusterDependencies checks dependencies before detach/destroy: environment mappings, live deployment targets, ingress, in-flight operations and releases.
func (s *Service) checkClusterDependencies(ctx context.Context, workspaceID, clusterID, ignoreOperationID string) (DependencyReport, error) {
	report := newReport()

	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.name, ec.namespace
		FROM environment_clusters ec JOIN environments e ON e.id = ec.environment_id
		WHERE ec.workspace_id = $1 AND ec.cluster_id = $2 AND ec.state = 'active'
		ORDER BY e.created_at`, workspaceID, clusterID)
	if err != nil {
		return report, errUnavailable("")
	}
	environments := DependencyCheck{Name: "environments", State: "ok", Items: []Dependency{}}
	for rows.Next() {
		var id, name, namespace string
		if err := rows.Scan(&id, &name, &namespace); err != nil {
			rows.Close()
			return report, errUnavailable("")
		}
		environments.Items = append(environments.Items, Dependency{
			Kind: "environment", ID: id, Name: name, State: "active",
			Detail: "环境仍映射到该集群（命名空间 " + namespace + "）",
		})
	}
	rows.Close()
	if len(environments.Items) > 0 {
		environments.State = "blocked"
		environments.Detail = "移除集群映射后才能解除或销毁集群"
	}
	report.add(environments)

	targets, err := s.targetCheck(ctx, workspaceID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(targets)

	routes, err := s.ingressCheck(ctx, workspaceID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(routes)

	operations, err := s.operationCheck(ctx, workspaceID, clusterID, ignoreOperationID, "")
	if err != nil {
		return report, err
	}
	report.add(operations)

	report.add(s.releaseCheck(ctx, InFlightRequest{WorkspaceID: workspaceID, ClusterIDs: []string{clusterID}}))
	return report, nil
}

func (s *Service) checkEnvironmentDependencies(ctx context.Context, workspaceID, environmentID string) (DependencyReport, error) {
	report := newReport()

	scopes, err := s.scopeCheck(ctx, workspaceID, environmentID, "")
	if err != nil {
		return report, err
	}
	report.add(scopes)

	targets, err := s.environmentTargetCheck(ctx, workspaceID, environmentID)
	if err != nil {
		return report, err
	}
	report.add(targets)

	routes, err := s.environmentRouteCheck(ctx, workspaceID, environmentID)
	if err != nil {
		return report, err
	}
	report.add(routes)

	operations, err := s.operationCheck(ctx, workspaceID, "", "", environmentID)
	if err != nil {
		return report, err
	}
	report.add(operations)
	return report, nil
}

func (s *Service) checkEnvironmentClusterDependencies(ctx context.Context, workspaceID, environmentID, clusterID string) (DependencyReport, error) {
	report := newReport()

	scopes, err := s.scopeCheck(ctx, workspaceID, environmentID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(scopes)

	targets, err := s.targetCheckForEnvironment(ctx, workspaceID, environmentID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(targets)

	routes, err := s.environmentRouteCheck(ctx, workspaceID, environmentID)
	if err != nil {
		return report, err
	}
	report.add(routes)

	operations, err := s.operationCheck(ctx, workspaceID, clusterID, "", environmentID)
	if err != nil {
		return report, err
	}
	report.add(operations)

	report.add(s.releaseCheck(ctx, InFlightRequest{
		WorkspaceID: workspaceID, ClusterIDs: []string{clusterID}, EnvironmentID: environmentID,
	}))
	return report, nil
}

func (s *Service) targetCheck(ctx context.Context, workspaceID, clusterID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}
	rows, err := s.pool.Query(ctx, `
		SELECT t.app_id, t.environment_id, coalesce(e.name, ''), t.state,
		       coalesce((t.workload->>'name'), '')
		FROM deployment_targets t LEFT JOIN environments e ON e.id = t.environment_id
		WHERE t.workspace_id = $1 AND t.cluster_id = $2 AND t.state <> 'exited'
		ORDER BY t.updated_at DESC`, workspaceID, clusterID)
	if err != nil {
		return check, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var appID, environmentID, environmentName, state, workload string
		if err := rows.Scan(&appID, &environmentID, &environmentName, &state, &workload); err != nil {
			return check, errUnavailable("")
		}
		detail := "该集群上仍有本应用环境的负载"
		if workload != "" {
			detail = "工作负载 " + workload + " 仍在该集群"
		}
		check.Items = append(check.Items, Dependency{
			Kind: "deployment_target", ID: appID + ":" + environmentID, Name: environmentName,
			State: state, Detail: detail,
		})
	}
	if err := rows.Err(); err != nil {
		return check, errUnavailable("")
	}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "先通过部署收口退出目标负载与入口后端"
	}
	return check, nil
}

func (s *Service) targetCheckForEnvironment(ctx context.Context, workspaceID, environmentID, clusterID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}
	rows, err := s.pool.Query(ctx, `
		SELECT app_id, state FROM deployment_targets
		WHERE workspace_id = $1 AND environment_id = $2 AND cluster_id = $3 AND state <> 'exited'`,
		workspaceID, environmentID, clusterID)
	if err != nil {
		return check, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var appID, state string
		if err := rows.Scan(&appID, &state); err != nil {
			return check, errUnavailable("")
		}
		check.Items = append(check.Items, Dependency{Kind: "deployment_target", ID: appID, State: state})
	}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "该集群上仍有本环境的部署目标"
	}
	return check, nil
}

func (s *Service) environmentTargetCheck(ctx context.Context, workspaceID, environmentID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}
	var count int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM deployment_targets
		WHERE workspace_id = $1 AND environment_id = $2 AND state <> 'exited'`,
		workspaceID, environmentID).Scan(&count); err != nil {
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
	check := DependencyCheck{Name: "ingress_routes", State: "ok", Items: []Dependency{}}
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.host, r.path, e.name
		FROM ingress_routes r
		JOIN environment_clusters ec ON ec.environment_id = r.environment_id AND ec.cluster_id = $2
		JOIN environments e ON e.id = r.environment_id
		WHERE r.workspace_id = $1`, workspaceID, clusterID)
	if err != nil {
		return check, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var id, host, path, environmentName string
		if err := rows.Scan(&id, &host, &path, &environmentName); err != nil {
			return check, errUnavailable("")
		}
		check.Items = append(check.Items, Dependency{
			Kind: "ingress_route", ID: id, Name: host + path, State: "bound",
			Detail: "环境 " + environmentName + " 的入口指向该集群",
		})
	}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "入口后端仍引用该集群，需先移除入口或退出目标"
	}
	return check, nil
}

func (s *Service) environmentRouteCheck(ctx context.Context, workspaceID, environmentID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "ingress_routes", State: "ok", Items: []Dependency{}}
	var count int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM ingress_routes WHERE workspace_id = $1 AND environment_id = $2`,
		workspaceID, environmentID).Scan(&count); err != nil {
		return check, errUnavailable("")
	}
	if count > 0 {
		check.State = "blocked"
		check.Detail = "环境仍绑定入口域名"
		check.Items = append(check.Items, Dependency{Kind: "ingress_route", Name: "入口绑定", State: "bound"})
	}
	return check, nil
}

func (s *Service) operationCheck(ctx context.Context, workspaceID, clusterID, ignoreOperationID, environmentID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "infra_operations", State: "ok", Items: []Dependency{}}
	rows, err := s.pool.Query(ctx, `
		SELECT id, kind, state FROM infra_operations
		WHERE workspace_id = $1
		  AND state IN ('queued', 'running', 'blocked', 'unknown')
		  AND ($2 = '' OR cluster_id = NULLIF($2,'')::uuid)
		  AND ($3 = '' OR environment_id = NULLIF($3,'')::uuid)
		  AND ($4 = '' OR id <> NULLIF($4,'')::uuid)
		ORDER BY created_at`, workspaceID, clusterID, environmentID, ignoreOperationID)
	if err != nil {
		return check, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind, state string
		if err := rows.Scan(&id, &kind, &state); err != nil {
			return check, errUnavailable("")
		}
		check.Items = append(check.Items, Dependency{Kind: "infra_operation", ID: id, Name: kind, State: state})
	}
	if len(check.Items) > 0 {
		check.State = "blocked"
		check.Detail = "仍有排队/在途基础设施操作，需先完成或取消"
	}
	return check, nil
}

func (s *Service) scopeCheck(ctx context.Context, workspaceID, environmentID, clusterID string) (DependencyCheck, error) {
	check := DependencyCheck{Name: "app_scopes", State: "ok", Items: []Dependency{}}
	rows, err := s.pool.Query(ctx, `
		SELECT app_id, cluster_ids, pending, NULL::jsonb
		FROM app_environment_scopes WHERE workspace_id = $1 AND environment_id = $2`,
		workspaceID, environmentID)
	if err != nil {
		return check, errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var appID string
		var clusterIDs []string
		var pending, effective []byte
		if err := rows.Scan(&appID, &clusterIDs, &pending, &effective); err != nil {
			return check, errUnavailable("")
		}
		// Only the saved configuration and the pending configuration count as mapping dependencies.
		// effective is a historical deployment snapshot: whether real load remains is verified by
		// deployment_targets and in-flight operations, so it never permanently blocks removing a mapping or detaching.
		referenced := clusterID == ""
		if clusterID != "" {
			for _, id := range clusterIDs {
				if id == clusterID {
					referenced = true
				}
			}
			if snapshot := decodeSnapshot(pending); snapshot != nil {
				for _, id := range snapshot.ClusterIDs {
					if id == clusterID {
						referenced = true
					}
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

// DetachCluster releases platform bindings only; it does not destroy the real cluster or delete nodes or workloads.
func (s *Service) DetachCluster(ctx context.Context, workspaceID, clusterID, actorID string, meta RequestMeta) (Cluster, Operation, error) {
	if !isUUID(clusterID) {
		return Cluster{}, Operation{}, errInvalid("cluster_id", "")
	}
	cluster, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if v1.IsTerminalCluster(v1.ClusterState(cluster.State)) {
		return Cluster{}, Operation{}, errConflict("cluster_already_closed", map[string]any{"state": cluster.State})
	}
	if cluster.State == string(v1.ClusterInstalling) || cluster.State == string(v1.ClusterDestroying) {
		return Cluster{}, Operation{}, errConflict("cluster_busy", map[string]any{"state": cluster.State})
	}
	report, err := s.checkClusterDependencies(ctx, workspaceID, clusterID, "")
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if report.Blocked {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "dependencies_present", "checks": report.Checks,
			"detail": "解除纳管前必须先处理环境映射、生效负载、入口与在途操作",
		})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := s.now()
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
		Kind:      "cluster.detach",
		State:     v1.InfraOpSucceeded,
		ClusterID: clusterID,
		Target: map[string]any{
			"cluster_id": clusterID, "name": cluster.Name,
			"detail": "只解除平台绑定；真实集群、节点与工作负载保留",
		},
		Steps: []stepSpec{{Name: "release_bindings"}},
	}, meta)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps SET state = 'succeeded', started_at = $2, finished_at = $2,
		       updated_at = $2, result = $3
		WHERE operation_id = $1`, operationID, now,
		marshaled(map[string]any{"detail": "平台绑定已解除；未对真实集群执行任何删除"})); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operations SET progress = 100, finished_at = $2, updated_at = $2 WHERE id = $1`,
		operationID, now); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if err := s.appendLogTx(ctx, tx, operationID, "info", "release_bindings",
		"已解除平台绑定，真实集群未被销毁", map[string]any{"dependencies": report.Checks}); err != nil {
		return Cluster{}, Operation{}, err
	}
	if err := setClusterState(ctx, tx, workspaceID, clusterID, v1.ClusterDetaching, now); err != nil {
		return Cluster{}, Operation{}, err
	}
	if err := setClusterState(ctx, tx, workspaceID, clusterID, v1.ClusterDetached, now); err != nil {
		return Cluster{}, Operation{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET detached_at = $2, updated_at = $2, version = version + 1
		WHERE workspace_id = $1 AND id = $3`, workspaceID, now, clusterID); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = $2
		WHERE workspace_id = $1 AND id IN (
			SELECT credential_secret_id FROM clusters WHERE workspace_id = $1 AND id = $3
			UNION SELECT join_token_secret_id FROM clusters WHERE workspace_id = $1 AND id = $3
		) AND cleared_at IS NULL`, workspaceID, now, clusterID); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.cluster.detach", TargetKind: "cluster", TargetID: clusterID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": cluster.Name, "detail": "解除纳管，不销毁真实集群"},
	}); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	updated, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	return updated, operation, nil
}

// DestroyInput is a request to destroy a self-created cluster; targets and downtime impact are mandatory.
type DestroyInput struct {
	ConfirmName         string   `json:"confirm_name"`
	AcknowledgeDowntime bool     `json:"acknowledge_downtime"`
	TargetNodeIDs       []string `json:"target_node_ids"`
}

// DestroyCluster destroys a self-created cluster. It is a destructive action separate from detach:
// it requires name confirmation, downtime acknowledgement and target nodes, and dependency checks must be complete (no unavailable).
func (s *Service) DestroyCluster(ctx context.Context, workspaceID, clusterID, actorID string, in DestroyInput, meta RequestMeta) (Cluster, Operation, error) {
	if !isUUID(clusterID) {
		return Cluster{}, Operation{}, errInvalid("cluster_id", "")
	}
	cluster, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if cluster.Origin != "created" {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "adopted_cluster_cannot_be_destroyed",
			"detail": "纳管集群只能解除纳管；平台不销毁用户已有集群",
		})
	}
	if v1.IsTerminalCluster(v1.ClusterState(cluster.State)) {
		return Cluster{}, Operation{}, errConflict("cluster_already_closed", map[string]any{"state": cluster.State})
	}
	if strings.TrimSpace(in.ConfirmName) != cluster.Name {
		return Cluster{}, Operation{}, errInvalid("confirm_name", "cluster_name_mismatch")
	}
	if !in.AcknowledgeDowntime {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "downtime_not_acknowledged",
			"detail": "销毁会停止该集群上的全部负载并卸载节点组件，需明确确认停机影响",
		})
	}
	nodes, err := s.ListNodes(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	active := make([]Node, 0, len(nodes))
	for _, node := range nodes {
		if node.State != string(v1.NodeRemoved) {
			active = append(active, node)
		}
	}
	if len(in.TargetNodeIDs) != len(active) {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason":         "destroy_target_mismatch",
			"detail":         "必须逐个列出现有节点作为销毁目标，避免范围不清",
			"count_expected": len(active), "count_provided": len(in.TargetNodeIDs),
		})
	}
	targetSet := map[string]bool{}
	for _, nodeID := range in.TargetNodeIDs {
		targetSet[nodeID] = true
	}
	machineSet := map[string]bool{}
	steps := make([]stepSpec, 0, len(active))
	for _, node := range active {
		if !targetSet[node.ID] {
			return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "destroy_target_mismatch", "node_id": node.ID,
			})
		}
		if node.MachineID == nil {
			return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "node_without_machine", "node_id": node.ID,
				"detail": "自建集群的节点必须关联已接入机器才能执行销毁",
			})
		}
		if machineSet[*node.MachineID] {
			continue
		}
		machineSet[*node.MachineID] = true
		steps = append(steps, stepSpec{
			Name:      "destroy_cluster",
			MachineID: *node.MachineID,
			Params:    map[string]any{"cluster_id": clusterID, "node_id": node.ID, "node_name": node.Name},
		})
	}
	report, err := s.checkClusterDependencies(ctx, workspaceID, clusterID, "")
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if report.Blocked || report.Incomplete {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "dependencies_not_verified", "checks": report.Checks,
			"detail": "销毁前必须完整核验环境、负载、入口与在途操作；证据不完整时不允许销毁",
		})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
		Kind:      "cluster.destroy",
		State:     v1.InfraOpQueued,
		ClusterID: clusterID,
		Target: map[string]any{
			"cluster_id": clusterID, "name": cluster.Name,
			"nodes":  in.TargetNodeIDs,
			"detail": "停止全部负载、卸载节点组件；不可恢复",
		},
		Steps: steps,
	}, meta)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if err := setClusterState(ctx, tx, workspaceID, clusterID, v1.ClusterDestroying, s.now()); err != nil {
		return Cluster{}, Operation{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.cluster.destroy", TargetKind: "cluster", TargetID: clusterID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": cluster.Name, "nodes": in.TargetNodeIDs},
	}); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	updated, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	return updated, operation, nil
}

// SetDestroyedNodes marks nodes as removed after a successful destroy (whole-cluster destroy, no per-node drain).
func (s *Service) markDestroyedNodes(ctx context.Context, tx pgx.Tx, workspaceID, clusterID string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE cluster_nodes SET state = 'removed', removed_at = coalesce(removed_at, $3),
		       updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND cluster_id = $2 AND state <> 'removed'`,
		workspaceID, clusterID, now); err != nil {
		return errUnavailable("")
	}
	return nil
}
