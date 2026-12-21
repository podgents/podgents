package infra

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// DrainNode drains a node through the cluster API: cordon first, then evict regular pods.
func (s *Service) DrainNode(ctx context.Context, workspaceID, clusterID, nodeID, actorID string, in NodeDrainInput, meta RequestMeta) (Operation, error) {
	if !in.AcknowledgeWorkloads {
		return Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "workload_impact_not_acknowledged",
			"detail": "排空会驱逐节点上的普通 Pod，需先确认工作负载影响",
		})
	}
	node, err := s.getNode(ctx, workspaceID, nodeID)
	if err != nil {
		return Operation{}, err
	}
	if node.ClusterID != clusterID {
		return Operation{}, errNotFound()
	}
	if node.State == string(v1.NodeRemoved) || node.State == string(v1.NodeDraining) || node.State == string(v1.NodeDrained) {
		return Operation{}, errConflict("node_not_drainable", map[string]any{"state": node.State})
	}
	client, err := s.kubeClient(ctx, workspaceID, clusterID)
	if err != nil {
		return Operation{}, err
	}
	timeout := in.TimeoutSeconds
	if timeout <= 0 || timeout > 300 {
		timeout = 30
	}
	operationID, _, err := s.beginControlPlaneOperation(ctx, workspaceID, clusterID, actorID, "node.drain", nodeID,
		map[string]any{"node_id": nodeID, "node_name": node.Name, "timeout_seconds": timeout},
		[]string{"cordon_node", "evict_pods"}, meta)
	if err != nil {
		return Operation{}, err
	}
	return s.executeDrainOperationWithClient(ctx, client, workspaceID, operationID, clusterID, nodeID, node.Name, timeout)
}

func (s *Service) executeDrainOperation(ctx context.Context, workspaceID, operationID, clusterID, nodeID string, timeout int) (Operation, error) {
	node, err := s.getNode(ctx, workspaceID, nodeID)
	if err != nil {
		return s.finishFailedControlPlane(ctx, workspaceID, operationID, "cordon_node", "node_not_found", "节点不存在，无法排空")
	}
	if node.State == string(v1.NodeRemoved) || node.State == string(v1.NodeDrained) {
		return s.finishFailedControlPlane(ctx, workspaceID, operationID, "cordon_node", "node_not_drainable", "节点当前状态不允许排空："+node.State)
	}
	client, err := s.kubeClient(ctx, workspaceID, clusterID)
	if err != nil {
		return s.finishFailedControlPlane(ctx, workspaceID, operationID, "cordon_node", "cluster_unreachable", "无法连接集群执行排空")
	}
	if timeout <= 0 || timeout > 300 {
		timeout = 30
	}
	return s.executeDrainOperationWithClient(ctx, client, workspaceID, operationID, clusterID, nodeID, node.Name, timeout)
}

func (s *Service) executeDrainOperationWithClient(ctx context.Context, client *kubeClient, workspaceID, operationID, clusterID, nodeID, nodeName string, timeout int) (Operation, error) {
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		return setNodeState(ctx, tx, workspaceID, nodeID, v1.NodeDraining, s.now())
	}); err != nil {
		return Operation{}, mapTxError(err)
	}

	// 1) Cordon: prevent new pods from being scheduled onto the node.
	if err := client.patchUnschedulable(ctx, nodeName, true); err != nil {
		return s.finishFailedControlPlane(ctx, workspaceID, operationID, "cordon_node", "cluster_unreachable",
			"节点 cordon 失败，未能修改集群状态："+err.Error())
	}
	s.finishControlPlaneStep(ctx, workspaceID, operationID, "cordon_node", "节点已标记为不可调度", nil)
	if err := s.appendLog(ctx, workspaceID, operationID, "info", "cordon_node", "cordon 完成", map[string]any{"node": nodeName}); err != nil {
		return Operation{}, err
	}

	// 2) Evict non-exempt pods; aggregate blockers on PDB rejection.
	pods, err := client.listPodsOnNode(ctx, nodeName)
	if err != nil {
		return s.finishFailedControlPlane(ctx, workspaceID, operationID, "evict_pods", "cluster_unreachable",
			"读取节点 Pod 失败："+err.Error())
	}
	blockers := make([]map[string]any, 0)
	evicted := 0
	for _, pod := range pods {
		if pod.isDrainExempt() || pod.Terminating {
			continue
		}
		status, evictErr := client.evictPod(ctx, pod.Namespace, pod.Name)
		switch {
		case evictErr != nil:
			return s.finishFailedControlPlane(ctx, workspaceID, operationID, "evict_pods", "eviction_failed",
				"驱逐 Pod 失败："+pod.Namespace+"/"+pod.Name+"："+evictErr.Error())
		case status == http.StatusTooManyRequests:
			blockers = append(blockers, map[string]any{
				"namespace": pod.Namespace, "pod": pod.Name, "reason": "disruption_budget_blocked",
				"detail": "PodDisruptionBudget 拒绝驱逐",
			})
		case status == http.StatusNotFound:
		case status >= 500:
			return s.finishFailedControlPlane(ctx, workspaceID, operationID, "evict_pods", "eviction_failed",
				fmt.Sprintf("驱逐 Pod %s/%s 时集群返回 %d", pod.Namespace, pod.Name, status))
		case status < 200 || status >= 300:
			blockers = append(blockers, map[string]any{
				"namespace": pod.Namespace, "pod": pod.Name, "reason": "eviction_rejected",
				"detail": fmt.Sprintf("驱逐返回 %d", status),
			})
		default:
			evicted++
		}
	}
	if len(blockers) > 0 {
		return s.finishFailedControlPlane(ctx, workspaceID, operationID, "evict_pods", "drain_blocked",
			"节点上仍有无法排空的工作负载", blockers...)
	}
	deadline := s.now().Add(time.Duration(timeout) * time.Second)
	for {
		remaining, err := client.listPodsOnNode(ctx, nodeName)
		if err != nil {
			if ctx.Err() != nil {
				cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancelCleanup()
				_, _ = s.finishFailedControlPlane(cleanupCtx, workspaceID, operationID, "evict_pods", "drain_cancelled",
					"请求中断，排空未完成，节点状态已回退为排空失败")
				return Operation{}, ctx.Err()
			}
			return s.finishFailedControlPlane(ctx, workspaceID, operationID, "evict_pods", "cluster_unreachable",
				"等待 Pod 退出时读取节点失败："+err.Error())
		}
		active := 0
		for _, pod := range remaining {
			if !pod.isDrainExempt() {
				active++
			}
		}
		if active == 0 {
			break
		}
		if !s.now().Before(deadline) {
			return s.finishFailedControlPlane(ctx, workspaceID, operationID, "evict_pods", "drain_timeout",
				fmt.Sprintf("等待工作负载退出超时，仍有 %d 个非 DaemonSet Pod", active))
		}
		select {
		case <-ctx.Done():
			cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancelCleanup()
			_, _ = s.finishFailedControlPlane(cleanupCtx, workspaceID, operationID, "evict_pods", "drain_cancelled",
				"请求中断，排空未完成，节点状态已回退为排空失败")
			return Operation{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	s.finishControlPlaneStep(ctx, workspaceID, operationID, "evict_pods", "普通 Pod 已被驱逐", map[string]any{"evicted": evicted})
	if _, err := s.pool.Exec(ctx, `
		UPDATE cluster_nodes SET pods = 0, schedulable = false, updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, nodeID, s.now()); err != nil {
		return Operation{}, errUnavailable("")
	}
	return s.completeControlPlaneOperation(ctx, workspaceID, operationID)
}

// RemoveNode removes a drained node from the cluster and schedules agent uninstall on platform-managed machines.
func (s *Service) RemoveNode(ctx context.Context, workspaceID, clusterID, nodeID, actorID string, meta RequestMeta) (NodeRemovalResult, error) {
	node, err := s.getNode(ctx, workspaceID, nodeID)
	if err != nil {
		return NodeRemovalResult{}, err
	}
	if node.ClusterID != clusterID {
		return NodeRemovalResult{}, errNotFound()
	}
	if node.State == string(v1.NodeRemoved) {
		return NodeRemovalResult{}, errConflict("node_already_removed", nil)
	}
	client, err := s.kubeClient(ctx, workspaceID, clusterID)
	if err != nil {
		return NodeRemovalResult{}, err
	}
	if node.State != string(v1.NodeDrained) {
		pods, listErr := client.listPodsOnNode(ctx, node.Name)
		if listErr != nil {
			return NodeRemovalResult{}, nodeOperationError(listErr, "读取节点上的工作负载")
		}
		blocking := make([]map[string]any, 0)
		for _, pod := range pods {
			if pod.isDrainExempt() {
				continue
			}
			blocking = append(blocking, map[string]any{"namespace": pod.Namespace, "pod": pod.Name})
		}
		if len(blocking) > 0 || node.State == string(v1.NodeDraining) {
			return NodeRemovalResult{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":  "node_not_drained",
				"detail":  "移出节点前必须先完成排空；当前节点仍有工作负载",
				"node_id": node.ID, "workloads": blocking,
			})
		}
	}

	var origin, distribution string
	_ = s.pool.QueryRow(ctx, `
		SELECT origin, distribution FROM clusters WHERE workspace_id = $1 AND id = $2`,
		workspaceID, clusterID).Scan(&origin, &distribution)
	needsAgentUninstall := origin == "created" && node.MachineID != nil && *node.MachineID != "" && node.MachineDaemonState != "revoked"
	steps := []stepSpec{{Name: "delete_node"}}
	if needsAgentUninstall {
		steps = append(steps, stepSpec{
			Name:      "uninstall_node",
			MachineID: *node.MachineID,
			Params: map[string]any{
				"cluster_id": clusterID, "node_id": nodeID, "node_name": node.Name,
				"role": node.Role, "distribution": distribution,
			},
		})
	}
	operationID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		return s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
			Kind:      "node.remove",
			State:     v1.InfraOpRunning,
			ClusterID: clusterID,
			NodeID:    nodeID,
			Target:    map[string]any{"node_id": nodeID, "node_name": node.Name, "detail": "从集群移除节点对象并卸载节点组件；不销毁真实机器"},
			Steps:     steps,
		}, meta)
	})
	if err != nil {
		return NodeRemovalResult{}, mapTxError(err)
	}
	if err := client.deleteNode(ctx, node.Name); err != nil {
		var statusErr *kubeStatusError
		if errors.As(err, &statusErr) && statusErr.Status == http.StatusForbidden {
			_, _ = s.finishFailedControlPlane(ctx, workspaceID, operationID, "delete_node", "node_delete_forbidden",
				"集群拒绝删除节点对象（HTTP 403）：控制端身份缺少 nodes delete 权限")
			return NodeRemovalResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"operation_id": operationID, "reason": "node_delete_forbidden",
				"detail": "控制端身份缺少 nodes delete 权限，节点对象未删除、节点状态保持未移出；" +
					"请先在集群维护入口更新控制端最小权限后重试",
			})
		}
		_, _ = s.finishFailedControlPlane(ctx, workspaceID, operationID, "delete_node", "cluster_unreachable",
			"删除节点对象失败："+err.Error())
		return NodeRemovalResult{}, v1.NewAPIError(v1.ErrClusterUnreachable, map[string]any{
			"operation_id": operationID, "detail": "无法从集群删除节点对象；节点状态保持未移出",
			"cause": err.Error(),
		})
	}
	s.finishControlPlaneStep(ctx, workspaceID, operationID, "delete_node", "节点对象已从集群删除", nil)
	if needsAgentUninstall {
		if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
			_ = setNodeState(ctx, tx, workspaceID, nodeID, v1.NodeRemoving, s.now())
			_, _ = s.refreshOperation(ctx, tx, operationID)
			return nil
		}); err != nil {
			return NodeRemovalResult{}, mapTxError(err)
		}
		operation, err := s.GetOperation(ctx, workspaceID, operationID)
		if err != nil {
			return NodeRemovalResult{}, err
		}
		updated, err := s.getNode(ctx, workspaceID, nodeID)
		if err != nil {
			return NodeRemovalResult{}, err
		}
		return NodeRemovalResult{
			Node:      updated,
			Operation: operation,
			External:  true,
			Detail:    "节点对象已删除，正在机器端卸载节点组件并释放机器关联",
		}, nil
	}
	operation, err := s.completeControlPlaneOperation(ctx, workspaceID, operationID)
	if err != nil {
		return NodeRemovalResult{}, err
	}
	updated, err := s.getNode(ctx, workspaceID, nodeID)
	if err != nil {
		return NodeRemovalResult{}, err
	}
	return NodeRemovalResult{
		Node:      updated,
		Operation: operation,
		External:  true,
		Detail:    "节点已从集群移出；真实机器与 Daemon 不受影响",
	}, nil
}

func (s *Service) retryRemoveNodeOperation(ctx context.Context, workspaceID, operationID, clusterID, nodeID string) (Operation, error) {
	op, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return Operation{}, err
	}
	deleteQueued := false
	hasUninstallStep := false
	for _, step := range op.Steps {
		if step.Name == "delete_node" && step.State == "queued" {
			deleteQueued = true
		}
		if step.Name == "uninstall_node" {
			hasUninstallStep = true
		}
	}
	if deleteQueued {
		node, err := s.getNode(ctx, workspaceID, nodeID)
		if err != nil {
			return s.finishFailedControlPlane(ctx, workspaceID, operationID, "delete_node", "node_not_found", "节点不存在")
		}
		client, err := s.kubeClient(ctx, workspaceID, clusterID)
		if err != nil {
			return s.finishFailedControlPlane(ctx, workspaceID, operationID, "delete_node", "cluster_unreachable", "无法连接集群")
		}
		if err := client.deleteNode(ctx, node.Name); err != nil {
			return s.finishFailedControlPlane(ctx, workspaceID, operationID, "delete_node", "cluster_unreachable", "删除节点对象失败："+err.Error())
		}
		s.finishControlPlaneStep(ctx, workspaceID, operationID, "delete_node", "节点对象已从集群删除", nil)
	}
	if !hasUninstallStep {
		return s.completeControlPlaneOperation(ctx, workspaceID, operationID)
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

// nodeOperationError maps Kubernetes API responses during node operations to stable API errors.
func nodeOperationError(err error, action string) error {
	var statusErr *kubeStatusError
	switch {
	case errors.As(err, &statusErr) && statusErr.Status == http.StatusForbidden:
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason": "node_operation_forbidden",
			"detail": action + "被集群拒绝（HTTP 403）：控制端身份缺少对应权限",
		})
	case errors.As(err, &statusErr) && statusErr.Status == http.StatusUnauthorized:
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason": "node_operation_unauthorized",
			"detail": action + "被集群拒绝（HTTP 401）：控制端凭据无效或已过期",
		})
	}
	return v1.NewAPIError(v1.ErrClusterUnreachable, map[string]any{
		"detail": action + "失败：无法连接集群",
		"cause":  err.Error(),
	})
}
