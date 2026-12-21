package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// AddEnvironmentCluster adds a cluster to the environment scope without expanding saved app scopes.
func (s *Service) AddEnvironmentCluster(ctx context.Context, workspaceID, environmentID, actorID string, in EnvironmentClusterInput, meta RequestMeta) (Environment, error) {
	if !isUUID(environmentID) || !isUUID(in.ClusterID) {
		return Environment{}, errInvalid("cluster_id", "")
	}
	environment, err := s.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return Environment{}, err
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.validateClusterForEnvironment(ctx, tx, workspaceID, in.ClusterID); err != nil {
			return err
		}
		namespace := strings.TrimSpace(in.Namespace)
		if namespace == "" {
			namespace = namespaceFor(environment.ID, environment.Name)
		}
		if err := validateNamespace(namespace); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO environment_clusters (workspace_id, environment_id, cluster_id, namespace, updated_at)
			VALUES ($1,$2,$3,$4,$5)`, workspaceID, environmentID, in.ClusterID, namespace, s.now()); err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return errConflict("environment_cluster_exists", map[string]any{"cluster_id": in.ClusterID})
			}
			return errUnavailable("")
		}
		if err := s.appendScopeNote(ctx, tx, workspaceID, environmentID, "cluster_added", in.ClusterID); err != nil {
			return err
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.environment.cluster.add", TargetKind: "environment", TargetID: environmentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"cluster_id": in.ClusterID, "namespace": namespace},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Environment{}, mapTxError(err)
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}

// appendScopeNote records an audit note that adding a cluster does not expand existing app scopes.
func (s *Service) appendScopeNote(ctx context.Context, tx pgx.Tx, workspaceID, environmentID, action, clusterID string) error {
	details := marshaled(map[string]any{"environment_id": environmentID, "cluster_id": clusterID, "action": action})
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (workspace_id, actor_kind, actor_id, action, target_kind, target_id, details)
		VALUES ($1, 'system', 'infra', 'infra.environment.scope_note', 'environment', $2, $3)`,
		workspaceID, environmentID, details); err != nil {
		return errUnavailable("")
	}
	return nil
}

// RemoveEnvironmentCluster removes the mapping between an environment and a cluster once dependencies are cleared.
func (s *Service) RemoveEnvironmentCluster(ctx context.Context, workspaceID, environmentID, clusterID, actorID string, meta RequestMeta) (Environment, error) {
	if !isUUID(environmentID) || !isUUID(clusterID) {
		return Environment{}, errInvalid("cluster_id", "")
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT id FROM environments WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, environmentID); err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		report, err := s.checkEnvironmentClusterDependenciesWith(ctx, tx, workspaceID, environmentID, clusterID)
		if err != nil {
			return err
		}
		if report.Blocked {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "dependencies_present", "checks": report.Checks,
			})
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM environment_clusters
			WHERE workspace_id = $1 AND environment_id = $2 AND cluster_id = $3`,
			workspaceID, environmentID, clusterID)
		if err != nil {
			return errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return errNotFound()
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.environment.cluster.remove", TargetKind: "environment", TargetID: environmentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"cluster_id": clusterID, "detail": "只移除平台映射；集群上的真实命名空间与无关负载不被删除"},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Environment{}, mapTxError(err)
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}

// DeleteEnvironment deletes an environment once all active dependencies are cleared inside one transaction.
func (s *Service) DeleteEnvironment(ctx context.Context, workspaceID, environmentID, actorID string, meta RequestMeta) error {
	if !isUUID(environmentID) {
		return errInvalid("environment_id", "")
	}
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT id FROM environments WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, environmentID); err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		report, err := s.checkEnvironmentDependenciesWith(ctx, tx, workspaceID, environmentID)
		if err != nil {
			return err
		}
		if report.Blocked {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "dependencies_present", "checks": report.Checks,
			})
		}
		var batch pgx.Batch
		batch.Queue(`DELETE FROM object_agent_assignments WHERE workspace_id = $1 AND object_kind = 'environment' AND object_id = $2`, workspaceID, environmentID)
		batch.Queue(`UPDATE infra_operations SET environment_id = NULL WHERE workspace_id = $1 AND environment_id = $2`, workspaceID, environmentID)
		for _, query := range []string{
			`DELETE FROM app_deploys WHERE workspace_id = $1 AND environment_id = $2`,
			`DELETE FROM app_env_changes WHERE workspace_id = $1 AND environment_id = $2`,
			`DELETE FROM app_env_configs WHERE workspace_id = $1 AND environment_id = $2`,
			`DELETE FROM app_env_replica_baselines WHERE workspace_id = $1 AND environment_id = $2`,
			`DELETE FROM deployment_targets WHERE workspace_id = $1 AND environment_id = $2`,
			`DELETE FROM release_targets WHERE workspace_id = $1 AND environment_id = $2`,
			`UPDATE releases SET retry_of_release_id = NULL, rollback_of_release_id = NULL WHERE workspace_id = $1 AND environment_id = $2`,
			`DELETE FROM releases WHERE workspace_id = $1 AND environment_id = $2`,
		} {
			batch.Queue(query, workspaceID, environmentID)
		}
		if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
			return errUnavailable("")
		}
		tag, err := tx.Exec(ctx, `DELETE FROM environments WHERE workspace_id = $1 AND id = $2`, workspaceID, environmentID)
		if err != nil {
			return errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return errNotFound()
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.environment.delete", TargetKind: "environment", TargetID: environmentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"detail": "只删除平台侧环境记录；集群上的命名空间与负载不因此删除"},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	})
	return mapTxError(err)
}

// DeploymentTarget is a target registered by the release module (app environment x cluster).
type DeploymentTarget struct {
	ID            string         `json:"id"`
	AppID         string         `json:"app_id"`
	EnvironmentID string         `json:"environment_id"`
	ClusterID     string         `json:"cluster_id"`
	State         string         `json:"state"`
	Workload      map[string]any `json:"workload"`
	LastReleaseID *string        `json:"last_release_id,omitempty"`
	UpdatedAt     time.Time      `json:"updated_at"`
	ExitedAt      *time.Time     `json:"exited_at,omitempty"`
}

// ListDeploymentTargets returns deployment targets in an environment.
func (s *Service) ListDeploymentTargets(ctx context.Context, workspaceID, environmentID string) ([]DeploymentTarget, error) {
	if !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id, app_id, environment_id, cluster_id, state, workload, last_release_id, updated_at, exited_at
		FROM deployment_targets
		WHERE workspace_id = $1 AND environment_id = $2
		ORDER BY updated_at DESC`,
		func(sc sqlkit.Scanner) (DeploymentTarget, error) {
			var item DeploymentTarget
			var workload []byte
			if err := sc.Scan(&item.ID, &item.AppID, &item.EnvironmentID, &item.ClusterID, &item.State,
				&workload, &item.LastReleaseID, &item.UpdatedAt, &item.ExitedAt); err != nil {
				return DeploymentTarget{}, err
			}
			item.Workload = unmarshalMap(workload)
			item.UpdatedAt = item.UpdatedAt.UTC()
			item.ExitedAt = utcPointer(item.ExitedAt)
			return item, nil
		}, workspaceID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// DeleteScope retires an app's environment deployment scope once workloads, routes, and releases are cleared.
func (s *Service) DeleteScope(ctx context.Context, workspaceID, appID, environmentID, actorID string, meta RequestMeta) error {
	if !isUUID(appID) {
		return errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return errInvalid("environment_id", "")
	}
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		scopeID, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT id FROM app_environment_scopes
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 FOR UPDATE`,
			workspaceID, appID, environmentID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		report := newReport()
		activeTargets, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*) FROM deployment_targets
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND state <> 'exited'`,
			workspaceID, appID, environmentID)
		if err != nil {
			return errUnavailable("")
		}
		targetCheck := DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}
		if activeTargets > 0 {
			targetCheck.State = "blocked"
			targetCheck.Detail = "应用在该环境仍有未退出的部署目标"
			targetCheck.Items = append(targetCheck.Items, Dependency{Kind: "deployment_target", ID: appID + ":" + environmentID, State: "active"})
		}
		report.add(targetCheck)

		routeCount, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*) FROM ingress_routes
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
			workspaceID, appID, environmentID)
		if err != nil {
			return errUnavailable("")
		}
		routeCheck := DependencyCheck{Name: "ingress_routes", State: "ok", Items: []Dependency{}}
		if routeCount > 0 {
			routeCheck.State = "blocked"
			routeCheck.Detail = "应用在该环境仍绑定入口路由"
			routeCheck.Items = append(routeCheck.Items, Dependency{Kind: "ingress_route", ID: appID + ":" + environmentID, State: "bound"})
		}
		report.add(routeCheck)

		releaseDBCheck, err := s.environmentInFlightReleaseCheckWith(ctx, tx, workspaceID, environmentID, appID)
		if err != nil {
			return err
		}
		if releaseDBCheck.State == "blocked" {
			report.add(releaseDBCheck)
		} else {
			report.add(s.releaseCheck(ctx, InFlightRequest{WorkspaceID: workspaceID, AppID: appID, EnvironmentID: environmentID}))
		}
		if report.Blocked {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "dependencies_present", "checks": report.Checks,
				"detail": "请先退出该应用在当前环境的部署目标、删除入口路由并等待在途发布完成",
			})
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM app_environment_scopes WHERE workspace_id = $1 AND id = $2`,
			workspaceID, scopeID); err != nil {
			return errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.scope.delete", TargetKind: "app_environment", TargetID: appID + ":" + environmentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"app_id": appID, "environment_id": environmentID},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	})
	return mapTxError(err)
}

// ListEnvironmentScopes returns all app scopes in an environment with target deltas.
func (s *Service) ListEnvironmentScopes(ctx context.Context, workspaceID, environmentID string) ([]ScopeView, error) {
	if !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	if _, err := s.GetEnvironment(ctx, workspaceID, environmentID); err != nil {
		return nil, err
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id, app_id::text, environment_id::text, mode, cluster_ids, pending, effective, version, updated_at
		FROM app_environment_scopes
		WHERE workspace_id = $1 AND environment_id = $2
		ORDER BY created_at`,
		scanScopeView, workspaceID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}
