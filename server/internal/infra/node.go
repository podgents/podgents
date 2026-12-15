package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// NodeJoinInput adds a node to the cluster. JoinToken is write-only: stored encrypted, the API only reports whether it is configured.
type NodeJoinInput struct {
	MachineID string `json:"machine_id"`
	Role      string `json:"role"`
	JoinToken string `json:"join_token"`
}

// NodeDrainInput is a drain request. Workload impact must be explicitly acknowledged.
type NodeDrainInput struct {
	AcknowledgeWorkloads bool `json:"acknowledge_workloads"`
	TimeoutSeconds       int  `json:"timeout_seconds"`
}

// NodeRemovalResult is the node removal result.
type NodeRemovalResult struct {
	Node      Node      `json:"node"`
	Operation Operation `json:"operation"`
	External  bool      `json:"external_removed"`
	Detail    string    `json:"detail"`
}

// ListNodes returns cluster nodes; machine daemon state and node readiness are reported separately.
func (s *Service) ListNodes(ctx context.Context, workspaceID, clusterID string) ([]Node, error) {
	if !isUUID(clusterID) {
		return nil, errInvalid("cluster_id", "")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT n.id, n.cluster_id, n.name, n.role, n.state, n.machine_id,
		       coalesce(CASE WHEN m.revoked_at IS NOT NULL THEN 'revoked' ELSE m.daemon_state END, 'not_registered'),
		       n.ready, n.schedulable, coalesce(n.kubelet_version, ''), n.cpu_millicores,
		       n.memory_bytes, n.pods, n.last_observed_at, n.observation,
		       n.created_at, n.updated_at, n.joined_at, n.drained_at, n.removed_at, n.version
		FROM cluster_nodes n
		LEFT JOIN machines m ON m.id = n.machine_id
		WHERE n.workspace_id = $1 AND n.cluster_id = $2
		ORDER BY CASE n.role WHEN 'control_plane' THEN 0 ELSE 1 END, n.created_at`, workspaceID, clusterID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Node, 0)
	for rows.Next() {
		var node Node
		var machineID *string
		var cpu *int
		var memory, pods *int64
		var observed *time.Time
		var observation []byte
		var joined, drained, removed *time.Time
		if err := rows.Scan(&node.ID, &node.ClusterID, &node.Name, &node.Role, &node.State, &machineID,
			&node.MachineDaemonState, &node.Ready, &node.Schedulable, &node.KubeletVersion, &cpu,
			&memory, &pods, &observed, &observation, &node.CreatedAt, &node.UpdatedAt,
			&joined, &drained, &removed, &node.Version); err != nil {
			return nil, errUnavailable("")
		}
		node.MachineID = machineID
		node.CPUMillicores = cpu
		node.MemoryBytes = memory
		if pods != nil {
			value := int(*pods)
			node.Pods = &value
		}
		node.LastObservedAt = utcPointer(observed)
		node.Observation = unmarshalMap(observation)
		node.CreatedAt = node.CreatedAt.UTC()
		node.UpdatedAt = node.UpdatedAt.UTC()
		node.JoinedAt = utcPointer(joined)
		node.DrainedAt = utcPointer(drained)
		node.RemovedAt = utcPointer(removed)
		out = append(out, node)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// JoinNode adds an already-connected Linux machine to the cluster.
//
// Joining is a machine-side action: steps are dispatched to the target machine,
// which the daemon picks up and executes while reporting stage logs.
// Without an executor connected the operation stays queued instead of pretending the node joined.
func (s *Service) JoinNode(ctx context.Context, workspaceID, clusterID, actorID string, in NodeJoinInput, meta RequestMeta) (Node, Operation, error) {
	if !isUUID(clusterID) {
		return Node{}, Operation{}, errInvalid("cluster_id", "")
	}
	if !isUUID(in.MachineID) {
		return Node{}, Operation{}, errInvalid("machine_id", "")
	}
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = "worker"
	}
	if role != "worker" && role != "control_plane" {
		return Node{}, Operation{}, errInvalid("role", "must_be_control_plane_or_worker")
	}
	joinToken := strings.TrimSpace(in.JoinToken)
	if joinToken != "" && s.vault == nil {
		return Node{}, Operation{}, errSecretUnavailable()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Node{}, Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var clusterState, origin, apiServer, caPEM, joinSecretID, kubernetesVersion, distribution, ingressMode string
	var ingressHTTPPort, ingressHTTPSPort *int
	if err := tx.QueryRow(ctx, `
		SELECT state, origin, api_server, coalesce(ca_cert_pem, ''), coalesce(join_token_secret_id::text, ''),
		       kubernetes_version, distribution, coalesce(ingress_mode, ''), ingress_http_port, ingress_https_port
		FROM clusters WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, clusterID).Scan(&clusterState, &origin, &apiServer, &caPEM, &joinSecretID,
		&kubernetesVersion, &distribution, &ingressMode, &ingressHTTPPort, &ingressHTTPSPort); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Node{}, Operation{}, errNotFound()
		}
		return Node{}, Operation{}, errUnavailable("")
	}
	if v1.IsTerminalCluster(v1.ClusterState(clusterState)) ||
		v1.ClusterState(clusterState) == v1.ClusterDetaching ||
		v1.ClusterState(clusterState) == v1.ClusterDestroying ||
		v1.ClusterState(clusterState) == v1.ClusterInstalling {
		return Node{}, Operation{}, errConflict("cluster_not_ready", map[string]any{"state": clusterState})
	}
	if distribution != "k3s" && distribution != "rke2" {
		detail := "节点加入目前仅支持 k3s / rke2 集群，当前集群发行版为 " + distribution
		if distribution == "" {
			detail = "集群发行版尚未识别，请先完成连接核验后再加入节点"
		}
		return Node{}, Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "distribution_not_supported", "distribution": distribution,
			"detail": detail,
		})
	}
	// Load original install parameters for platform-created clusters so joined nodes keep matching CIDRs, ingress mode, and mirror.
	var podCIDR, serviceCIDR, mirror string
	var createStepParams []byte
	if origin == "created" {
		_ = tx.QueryRow(ctx, `
			SELECT st.params
			FROM infra_operation_steps st
			JOIN infra_operations op ON op.id = st.operation_id
			WHERE op.workspace_id = $1 AND op.cluster_id = $2 AND op.kind = 'cluster.create'
			  AND st.name = 'install_control_plane'
			ORDER BY op.created_at DESC LIMIT 1`, workspaceID, clusterID).Scan(&createStepParams)
		if len(createStepParams) > 0 {
			params := unmarshalMap(createStepParams)
			podCIDR, _ = params["pod_cidr"].(string)
			serviceCIDR, _ = params["service_cidr"].(string)
			mirror, _ = params["mirror"].(string)
			if role == "control_plane" && distribution == "k3s" {
				clusterInit, _ := params["cluster_init"].(bool)
				if !clusterInit {
					return Node{}, Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
						"reason": "single_cp_sqlite_ha_unsupported",
						"detail": "单控制面 SQLite 模式的 k3s 集群未启用嵌入式 etcd（--cluster-init），不支持追加控制面节点",
					})
				}
			}
		}
	}
	var machineName, machineOS, machineArch string
	var machineRevoked *time.Time
	if err := tx.QueryRow(ctx, `
		SELECT name, os, arch, revoked_at FROM machines
		WHERE workspace_id = $1 AND id = $2 AND kind IN ('user', 'desktop')`, workspaceID, in.MachineID).Scan(&machineName, &machineOS, &machineArch, &machineRevoked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Node{}, Operation{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "machine_not_found"})
		}
		return Node{}, Operation{}, errUnavailable("")
	}
	if machineRevoked != nil {
		return Node{}, Operation{}, errConflict("machine_revoked", nil)
	}
	if !strings.EqualFold(machineOS, "linux") {
		return Node{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
			"reason": "machine_os_not_supported", "os": machineOS, "detail": "自建集群只使用已接入的 Linux 机器",
		})
	}
	if machineArch != "amd64" && machineArch != "arm64" && machineArch != "unknown" {
		return Node{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
			"reason": "machine_arch_not_supported", "arch": machineArch,
		})
	}
	now := s.now()
	if joinToken != "" {
		secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.join_token", clusterID, joinToken)
		if err != nil {
			return Node{}, Operation{}, err
		}
		if joinSecretID != "" {
			if _, err := tx.Exec(ctx, `UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3`,
				workspaceID, now, joinSecretID); err != nil {
				return Node{}, Operation{}, errUnavailable("")
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET join_token_secret_id = $3, updated_at = $4, version = version + 1
			WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID, secretID, now); err != nil {
			return Node{}, Operation{}, errUnavailable("")
		}
		joinSecretID = secretID
	}
	if joinSecretID == "" {
		return Node{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
			"reason": "join_token_required",
			"detail": "加入节点需要集群的加入令牌；令牌只写，过期后需重新提交",
		})
	}
	var nodeID string
	err = tx.QueryRow(ctx, `
		INSERT INTO cluster_nodes (workspace_id, cluster_id, machine_id, name, role, state, updated_at)
		VALUES ($1,$2,$3,$4,$5,'joining',$6) RETURNING id`,
		workspaceID, clusterID, in.MachineID, machineName, role, now).Scan(&nodeID)
	if err != nil {
		if isUniqueViolation(err) {
			return Node{}, Operation{}, errConflict("node_already_joined", map[string]any{"machine_id": in.MachineID})
		}
		return Node{}, Operation{}, errUnavailable("")
	}
	stepParams := map[string]any{
		"cluster_id": clusterID, "role": role, "api_server": apiServer,
		"ca_cert_pem": caPEM, "join_token_secret_id": joinSecretID,
		"kubernetes_version": kubernetesVersion, "distribution": distribution,
		"mirror": mirror,
	}
	if role == "control_plane" {
		stepParams["pod_cidr"] = podCIDR
		stepParams["service_cidr"] = serviceCIDR
		stepParams["ingress_mode"] = ingressMode
		if ingressHTTPPort != nil {
			stepParams["ingress_http_port"] = *ingressHTTPPort
		}
		if ingressHTTPSPort != nil {
			stepParams["ingress_https_port"] = *ingressHTTPSPort
		}
	}
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
		Kind:      "node.join",
		State:     v1.InfraOpQueued,
		ClusterID: clusterID,
		NodeID:    nodeID,
		Target: map[string]any{
			"machine_id": in.MachineID, "machine_name": machineName,
			"role": role, "api_server": apiServer,
		},
		Steps: []stepSpec{{
			Name:      "join_node",
			MachineID: in.MachineID,
			Params:    stepParams,
		}},
	}, meta)
	if err != nil {
		return Node{}, Operation{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.node.join", TargetKind: "cluster_node", TargetID: nodeID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"cluster_id": clusterID, "machine_id": in.MachineID, "role": role},
	}); err != nil {
		return Node{}, Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Node{}, Operation{}, errUnavailable("")
	}
	node, err := s.getNode(ctx, workspaceID, nodeID)
	if err != nil {
		return Node{}, Operation{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return Node{}, Operation{}, err
	}
	return node, operation, nil
}

func (s *Service) getNode(ctx context.Context, workspaceID, nodeID string) (Node, error) {
	if !isUUID(nodeID) {
		return Node{}, errInvalid("node_id", "")
	}
	var node Node
	var machineID *string
	var cpu *int
	var memory, pods *int64
	var observed, joined, drained, removed *time.Time
	var observation []byte
	err := s.pool.QueryRow(ctx, `
		SELECT n.id, n.cluster_id, n.name, n.role, n.state, n.machine_id,
		       coalesce(CASE WHEN m.revoked_at IS NOT NULL THEN 'revoked' ELSE m.daemon_state END, 'not_registered'),
		       n.ready, n.schedulable, coalesce(n.kubelet_version, ''), n.cpu_millicores,
		       n.memory_bytes, n.pods, n.last_observed_at, n.observation,
		       n.created_at, n.updated_at, n.joined_at, n.drained_at, n.removed_at, n.version
		FROM cluster_nodes n LEFT JOIN machines m ON m.id = n.machine_id
		WHERE n.workspace_id = $1 AND n.id = $2`, workspaceID, nodeID).Scan(
		&node.ID, &node.ClusterID, &node.Name, &node.Role, &node.State, &machineID,
		&node.MachineDaemonState, &node.Ready, &node.Schedulable, &node.KubeletVersion, &cpu,
		&memory, &pods, &observed, &observation, &node.CreatedAt, &node.UpdatedAt,
		&joined, &drained, &removed, &node.Version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Node{}, errNotFound()
		}
		return Node{}, errUnavailable("")
	}
	node.MachineID = machineID
	node.CPUMillicores = cpu
	node.MemoryBytes = memory
	if pods != nil {
		value := int(*pods)
		node.Pods = &value
	}
	node.LastObservedAt = utcPointer(observed)
	node.Observation = unmarshalMap(observation)
	node.CreatedAt = node.CreatedAt.UTC()
	node.UpdatedAt = node.UpdatedAt.UTC()
	node.JoinedAt = utcPointer(joined)
	node.DrainedAt = utcPointer(drained)
	node.RemovedAt = utcPointer(removed)
	return node, nil
}

// DrainNode drains a node through the cluster API: cordon first, then evict regular pods;
// a PDB block is kept as a blocker and fails the operation.
//
// This is a real external action: on failure the node is not marked drained and the node
// object is not deleted. Without cluster credentials or when the cluster is unreachable it
// fails outright rather than substituting local state that "looks successful".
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := setNodeState(ctx, tx, workspaceID, nodeID, v1.NodeDraining, s.now()); err != nil {
		return Operation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, errUnavailable("")
	}

	// 1) cordon: prevent new pods from being scheduled onto the node.
	if err := client.patchUnschedulable(ctx, nodeName, true); err != nil {
		return s.finishFailedControlPlane(ctx, workspaceID, operationID, "cordon_node", "cluster_unreachable",
			"节点 cordon 失败，未能修改集群状态："+err.Error())
	}
	s.finishControlPlaneStep(ctx, workspaceID, operationID, "cordon_node", "节点已标记为不可调度", nil)
	if err := s.appendLog(ctx, workspaceID, operationID, "info", "cordon_node", "cordon 完成", map[string]any{"node": nodeName}); err != nil {
		return Operation{}, err
	}

	// 2) Evict non-DaemonSet, non-static, non-terminal pods; aggregate blockers on PDB rejection.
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
			// Already removed by another controller; treat as done.
		case status >= 500:
			// Cluster API failure: an execution failure, not a workload blocker.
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
	operation, err := s.completeControlPlaneOperation(ctx, workspaceID, operationID)
	if err != nil {
		return Operation{}, err
	}
	return operation, nil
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return NodeRemovalResult{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
		Kind:      "node.remove",
		State:     v1.InfraOpRunning,
		ClusterID: clusterID,
		NodeID:    nodeID,
		Target:    map[string]any{"node_id": nodeID, "node_name": node.Name, "detail": "从集群移除节点对象并卸载节点组件；不销毁真实机器"},
		Steps:     steps,
	}, meta)
	if err != nil {
		return NodeRemovalResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return NodeRemovalResult{}, errUnavailable("")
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
		// Transition node to removing while the daemon uninstalls the local agent; machine_id is released upon completion.
		stateTx, stateErr := s.pool.Begin(ctx)
		if stateErr != nil {
			return NodeRemovalResult{}, errUnavailable("")
		}
		defer func() { _ = stateTx.Rollback(ctx) }()
		_ = setNodeState(ctx, stateTx, workspaceID, nodeID, v1.NodeRemoving, s.now())
		_, _ = s.refreshOperation(ctx, stateTx, operationID)
		if err := stateTx.Commit(ctx); err != nil {
			return NodeRemovalResult{}, errUnavailable("")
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

// --- Control-plane step recording ---

func (s *Service) beginControlPlaneOperation(ctx context.Context, workspaceID, clusterID, actorID, kind, nodeID string, target map[string]any, stepNames []string, meta RequestMeta) (string, Operation, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	steps := make([]stepSpec, 0, len(stepNames))
	for _, name := range stepNames {
		steps = append(steps, stepSpec{Name: name})
	}
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
		Kind:      kind,
		State:     v1.InfraOpRunning,
		ClusterID: clusterID,
		NodeID:    nodeID,
		Target:    target,
		Steps:     steps,
	}, meta)
	if err != nil {
		return "", Operation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", Operation{}, errUnavailable("")
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return "", Operation{}, err
	}
	return operationID, operation, nil
}

func (s *Service) finishControlPlaneStep(ctx context.Context, workspaceID, operationID, stepName, detail string, result map[string]any) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps SET state = 'succeeded', result = $3, finished_at = $4, updated_at = $4,
		       started_at = coalesce(started_at, $4)
		WHERE operation_id = $1 AND name = $2 AND state = 'queued'`,
		operationID, stepName, marshaled(result), now); err != nil {
		return
	}
	if err := s.appendLogTx(ctx, tx, operationID, "info", stepName, detail, map[string]any{"state": "succeeded"}); err != nil {
		return
	}
	_ = tx.Commit(ctx)
}

// finishFailedControlPlane records the failure on the step and operation and syncs cluster/node state by operation kind.
func (s *Service) finishFailedControlPlane(ctx context.Context, workspaceID, operationID, stepName, code, detail string, blockers ...map[string]any) (Operation, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := s.now()
	failure := Failure{Stage: stepName, Code: code, Message: detail, At: now}
	result := map[string]any{}
	if len(blockers) > 0 {
		result["blockers"] = blockers
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps SET state = 'failed', error = $3, result = $4,
		       finished_at = $5, updated_at = $5
		WHERE operation_id = $1 AND name = $2`, operationID, stepName,
		marshaled(failure), marshaled(result), now); err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := s.appendLogTx(ctx, tx, operationID, "error", stepName, detail, result); err != nil {
		return Operation{}, errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps SET state = 'skipped', finished_at = $2, updated_at = $2
		WHERE operation_id = $1 AND state = 'queued'`, operationID, now); err != nil {
		return Operation{}, errUnavailable("")
	}
	state, err := s.refreshOperation(ctx, tx, operationID)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := s.applyOperationOutcome(ctx, tx, workspaceID, operationID, state); err != nil {
		return Operation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, errUnavailable("")
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

func (s *Service) completeControlPlaneOperation(ctx context.Context, workspaceID, operationID string) (Operation, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	state, err := s.refreshOperation(ctx, tx, operationID)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := s.applyOperationOutcome(ctx, tx, workspaceID, operationID, state); err != nil {
		return Operation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, errUnavailable("")
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

func (s *Service) appendLog(ctx context.Context, workspaceID, operationID, level, stage, message string, attributes map[string]any) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := s.appendLogTx(ctx, tx, operationID, level, stage, message, attributes); err != nil {
		return errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable("")
	}
	return nil
}

// nodeOperationError maps cluster responses in node operations to stable errors:
// auth failures are permanent and must identify the missing permission; network/gateway
// problems keep "unreachable" and remain retryable.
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

// --- Kubernetes node operations ---

type kubeClient struct {
	base   string
	token  string
	client HTTPDoer
}

func (s *Service) kubeClient(ctx context.Context, workspaceID, clusterID string) (*kubeClient, error) {
	var apiServer, caPEM, secretID, state string
	err := s.pool.QueryRow(ctx, `
		SELECT api_server, coalesce(ca_cert_pem, ''), coalesce(credential_secret_id::text, ''), state
		FROM clusters WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID).Scan(&apiServer, &caPEM, &secretID, &state)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotFound()
		}
		return nil, errUnavailable("")
	}
	if v1.ClusterState(state) == v1.ClusterDetached || v1.ClusterState(state) == v1.ClusterDestroyed {
		return nil, errConflict("cluster_not_active", map[string]any{"state": state})
	}
	token, err := s.openSecret(ctx, workspaceID, secretID)
	if err != nil {
		return nil, err
	}
	prober := &kubeProber{client: s.opts.HTTPClient, timeout: s.opts.VerifyTimeout}
	client, err := prober.clientFor(caPEM)
	if err != nil {
		return nil, errConflict("cluster_ca_invalid", nil)
	}
	return &kubeClient{base: strings.TrimRight(apiServer, "/"), token: token, client: client}, nil
}

func (c *kubeClient) do(ctx context.Context, method, path string, body []byte, contentType string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	return c.client.Do(request)
}

func (c *kubeClient) patchUnschedulable(ctx context.Context, nodeName string, unschedulable bool) error {
	payload := fmt.Sprintf(`{"spec":{"unschedulable":%t}}`, unschedulable)
	response, err := c.do(ctx, http.MethodPatch, "/api/v1/nodes/"+url.PathEscape(nodeName), []byte(payload), "application/merge-patch+json")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("patch node returned %d", response.StatusCode)
	}
	return nil
}

func (c *kubeClient) deleteNode(ctx context.Context, nodeName string) error {
	response, err := c.do(ctx, http.MethodDelete, "/api/v1/nodes/"+url.PathEscape(nodeName), nil, "")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode == http.StatusNotFound {
		// Node object already gone (historical placeholder row / deleted by an admin): nothing to delete, return as done.
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &kubeStatusError{Operation: "delete node", Status: response.StatusCode}
	}
	return nil
}

// kubeStatusError preserves the real HTTP status returned by the cluster: permission (403),
// not found (404) and unreachable are three distinct facts, so callers can return different
// error codes and retry semantics instead of lumping them all into "cluster unreachable".
type kubeStatusError struct {
	Operation string
	Status    int
}

func (e *kubeStatusError) Error() string {
	return fmt.Sprintf("%s returned %d", e.Operation, e.Status)
}

type podOnNode struct {
	Namespace   string
	Name        string
	DaemonSet   bool
	Static      bool
	Terminal    bool
	Terminating bool
}

// isDrainExempt reports whether a pod should be skipped during drain eviction and live workload checks.
func (p podOnNode) isDrainExempt() bool {
	return p.DaemonSet || p.Static || p.Terminal
}

func (c *kubeClient) listPodsOnNode(ctx context.Context, nodeName string) ([]podOnNode, error) {
	path := "/api/v1/pods?fieldSelector=" + url.QueryEscape("spec.nodeName="+nodeName)
	response, err := c.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, &kubeStatusError{Operation: "list pods", Status: response.StatusCode}
	}
	var decoded struct {
		Items []struct {
			Metadata struct {
				Name              string            `json:"name"`
				Namespace         string            `json:"namespace"`
				DeletionTimestamp *string           `json:"deletionTimestamp"`
				Annotations       map[string]string `json:"annotations"`
				OwnerReferences   []struct {
					Kind string `json:"kind"`
				} `json:"ownerReferences"`
			} `json:"metadata"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	pods := make([]podOnNode, 0, len(decoded.Items))
	for _, item := range decoded.Items {
		pod := podOnNode{
			Namespace:   item.Metadata.Namespace,
			Name:        item.Metadata.Name,
			Static:      strings.TrimSpace(item.Metadata.Annotations["kubernetes.io/config.mirror"]) != "",
			Terminal:    item.Status.Phase == "Succeeded" || item.Status.Phase == "Failed",
			Terminating: item.Metadata.DeletionTimestamp != nil,
		}
		for _, owner := range item.Metadata.OwnerReferences {
			if owner.Kind == "DaemonSet" {
				pod.DaemonSet = true
			}
		}
		pods = append(pods, pod)
	}
	return pods, nil
}

// evictPod evicts a pod through the Eviction API; returns the status code, 429 means blocked by a PDB.
func (c *kubeClient) evictPod(ctx context.Context, namespace, name string) (int, error) {
	payload, err := json.Marshal(map[string]any{
		"apiVersion": "policy/v1",
		"kind":       "Eviction",
		"metadata":   map[string]any{"name": name, "namespace": namespace},
	})
	if err != nil {
		return 0, err
	}
	response, err := c.do(ctx, http.MethodPost,
		"/api/v1/namespaces/"+url.PathEscape(namespace)+"/pods/"+url.PathEscape(name)+"/eviction",
		payload, "application/json")
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	return response.StatusCode, nil
}
