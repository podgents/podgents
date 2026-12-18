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
	operationID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		now := s.now()
		opID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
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
			return "", err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps SET state = 'succeeded', started_at = $2, finished_at = $2,
			       updated_at = $2, result = $3
			WHERE operation_id = $1`, opID, now,
			marshaled(map[string]any{"detail": "平台绑定已解除；未对真实集群执行任何删除"})); err != nil {
			return "", errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operations SET progress = 100, finished_at = $2, updated_at = $2 WHERE id = $1`,
			opID, now); err != nil {
			return "", errUnavailable("")
		}
		if err := s.appendLogTx(ctx, tx, opID, "info", "release_bindings",
			"已解除平台绑定，真实集群未被销毁", map[string]any{"dependencies": report.Checks}); err != nil {
			return "", err
		}
		if err := setClusterState(ctx, tx, workspaceID, clusterID, v1.ClusterDetaching, now); err != nil {
			return "", err
		}
		if err := setClusterState(ctx, tx, workspaceID, clusterID, v1.ClusterDetached, now); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET detached_at = $2, updated_at = $2, version = version + 1
			WHERE workspace_id = $1 AND id = $3`, workspaceID, now, clusterID); err != nil {
			return "", errUnavailable("")
		}
		if err := clearClusterSecretsTx(ctx, tx, workspaceID, clusterID, now); err != nil {
			return "", err
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.cluster.detach", TargetKind: "cluster", TargetID: clusterID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": cluster.Name, "detail": "解除纳管，不销毁真实集群"},
		}); err != nil {
			return "", errUnavailable("")
		}
		return opID, nil
	})
	if err != nil {
		return Cluster{}, Operation{}, mapTxError(err)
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

// DestroyCluster destroys a self-created cluster after verifying name confirmation, target nodes, and complete dependency checks.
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
	targetSet := make(map[string]bool, len(in.TargetNodeIDs))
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
			Params: map[string]any{
				"cluster_id": clusterID, "node_id": node.ID, "node_name": node.Name,
				"distribution":      cluster.Distribution,
				"allow_uninstalled": cluster.State == string(v1.ClusterFailed) || cluster.State == string(v1.ClusterInstalling),
			},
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
	operationID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		now := s.now()
		opState := v1.InfraOpQueued
		if len(steps) == 0 {
			opState = v1.InfraOpSucceeded
		}
		opID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
			Kind:      "cluster.destroy",
			State:     opState,
			ClusterID: clusterID,
			Target: map[string]any{
				"cluster_id": clusterID, "name": cluster.Name,
				"nodes":  in.TargetNodeIDs,
				"detail": "停止全部负载、卸载节点组件；不可恢复",
			},
			Steps: steps,
		}, meta)
		if err != nil {
			return "", err
		}
		if err := setClusterState(ctx, tx, workspaceID, clusterID, v1.ClusterDestroying, now); err != nil {
			return "", err
		}
		if len(steps) == 0 {
			if _, err := tx.Exec(ctx, `
				UPDATE infra_operations SET progress = 100, finished_at = $2, updated_at = $2 WHERE id = $1`,
				opID, now); err != nil {
				return "", errUnavailable("")
			}
			if err := setClusterState(ctx, tx, workspaceID, clusterID, v1.ClusterDestroyed, now); err != nil {
				return "", err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET destroyed_at = $2, updated_at = $2, version = version + 1
				WHERE workspace_id = $1 AND id = $3 AND destroyed_at IS NULL`, workspaceID, now, clusterID); err != nil {
				return "", errUnavailable("")
			}
			if err := s.markDestroyedNodes(ctx, tx, workspaceID, clusterID, now); err != nil {
				return "", err
			}
			if err := clearClusterSecretsTx(ctx, tx, workspaceID, clusterID, now); err != nil {
				return "", err
			}
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.cluster.destroy", TargetKind: "cluster", TargetID: clusterID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": cluster.Name, "nodes": in.TargetNodeIDs},
		}); err != nil {
			return "", errUnavailable("")
		}
		return opID, nil
	})
	if err != nil {
		return Cluster{}, Operation{}, mapTxError(err)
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

func clearClusterSecretsTx(ctx context.Context, tx pgx.Tx, workspaceID, clusterID string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = $2
		WHERE workspace_id = $1 AND id IN (
			SELECT credential_secret_id FROM clusters WHERE workspace_id = $1 AND id = $3
			UNION SELECT join_token_secret_id FROM clusters WHERE workspace_id = $1 AND id = $3
		) AND cleared_at IS NULL`, workspaceID, now, clusterID); err != nil {
		return errUnavailable("")
	}
	return nil
}

// markDestroyedNodes marks nodes as removed and releases machine references after a successful destroy.
func (s *Service) markDestroyedNodes(ctx context.Context, tx pgx.Tx, workspaceID, clusterID string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE cluster_nodes SET state = 'removed', ready = false, machine_id = NULL,
		       removed_at = coalesce(removed_at, $3),
		       updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND cluster_id = $2 AND state <> 'removed'`,
		workspaceID, clusterID, now); err != nil {
		return errUnavailable("")
	}
	return nil
}
