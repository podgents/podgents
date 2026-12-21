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

// NodeJoinInput adds a node to the cluster. JoinToken is write-only.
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

const nodeSelectColumns = `
		SELECT n.id, n.cluster_id, n.name, n.role, n.state, n.machine_id,
		       coalesce(CASE WHEN m.revoked_at IS NOT NULL THEN 'revoked' ELSE m.daemon_state END, 'not_registered'),
		       n.ready, n.schedulable, coalesce(n.kubelet_version, ''), n.cpu_millicores,
		       n.memory_bytes, n.pods, n.last_observed_at, n.observation,
		       n.created_at, n.updated_at, n.joined_at, n.drained_at, n.removed_at, n.version
		FROM cluster_nodes n
		LEFT JOIN machines m ON m.id = n.machine_id`

func scanNode(sc sqlkit.Scanner) (Node, error) {
	var node Node
	var machineID *string
	var cpu *int
	var memory, pods *int64
	var observed, joined, drained, removed *time.Time
	var observation []byte
	if err := sc.Scan(&node.ID, &node.ClusterID, &node.Name, &node.Role, &node.State, &machineID,
		&node.MachineDaemonState, &node.Ready, &node.Schedulable, &node.KubeletVersion, &cpu,
		&memory, &pods, &observed, &observation, &node.CreatedAt, &node.UpdatedAt,
		&joined, &drained, &removed, &node.Version); err != nil {
		return Node{}, err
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

// ListNodes returns cluster nodes; machine daemon state and node readiness are reported separately.
func (s *Service) ListNodes(ctx context.Context, workspaceID, clusterID string) ([]Node, error) {
	if !isUUID(clusterID) {
		return nil, errInvalid("cluster_id", "")
	}
	out, err := sqlkit.QueryAll(ctx, s.pool, nodeSelectColumns+`
		WHERE n.workspace_id = $1 AND n.cluster_id = $2
		ORDER BY CASE n.role WHEN 'control_plane' THEN 0 ELSE 1 END, n.created_at`,
		scanNode, workspaceID, clusterID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

func (s *Service) getNode(ctx context.Context, workspaceID, nodeID string) (Node, error) {
	if !isUUID(nodeID) {
		return Node{}, errInvalid("node_id", "")
	}
	node, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(), nodeSelectColumns+`
		WHERE n.workspace_id = $1 AND n.id = $2`,
		scanNode, workspaceID, nodeID)
	if err != nil {
		return Node{}, mapTxError(err)
	}
	return node, nil
}

// JoinNode adds an already-connected Linux machine to the cluster.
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

	type joinResult struct {
		nodeID      string
		operationID string
	}
	joined, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (joinResult, error) {
		var clusterState, origin, apiServer, caPEM, joinSecretID, kubernetesVersion, distribution, ingressMode string
		var ingressHTTPPort, ingressHTTPSPort *int
		if err := tx.QueryRow(ctx, `
			SELECT state, origin, api_server, coalesce(ca_cert_pem, ''), coalesce(join_token_secret_id::text, ''),
			       kubernetes_version, distribution, coalesce(ingress_mode, ''), ingress_http_port, ingress_https_port
			FROM clusters WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, clusterID).Scan(&clusterState, &origin, &apiServer, &caPEM, &joinSecretID,
			&kubernetesVersion, &distribution, &ingressMode, &ingressHTTPPort, &ingressHTTPSPort); err != nil {
			if sqlkit.IsNotFound(err) {
				return joinResult{}, errNotFound()
			}
			return joinResult{}, errUnavailable("")
		}
		if v1.IsTerminalCluster(v1.ClusterState(clusterState)) ||
			v1.ClusterState(clusterState) == v1.ClusterDetaching ||
			v1.ClusterState(clusterState) == v1.ClusterDestroying ||
			v1.ClusterState(clusterState) == v1.ClusterInstalling {
			return joinResult{}, errConflict("cluster_not_ready", map[string]any{"state": clusterState})
		}
		if distribution != "k3s" && distribution != "rke2" {
			detail := "节点加入目前仅支持 k3s / rke2 集群，当前集群发行版为 " + distribution
			if distribution == "" {
				detail = "集群发行版尚未识别，请先完成连接核验后再加入节点"
			}
			return joinResult{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "distribution_not_supported", "distribution": distribution,
				"detail": detail,
			})
		}
		var podCIDR, serviceCIDR, mirror string
		if origin == "created" {
			createStepParams, _ := sqlkit.QueryScalar[[]byte](ctx, tx, `
				SELECT st.params
				FROM infra_operation_steps st
				JOIN infra_operations op ON op.id = st.operation_id
				WHERE op.workspace_id = $1 AND op.cluster_id = $2 AND op.kind = 'cluster.create'
				  AND st.name = 'install_control_plane'
				ORDER BY op.created_at DESC LIMIT 1`, workspaceID, clusterID)
			if len(createStepParams) > 0 {
				params := unmarshalMap(createStepParams)
				podCIDR, _ = params["pod_cidr"].(string)
				serviceCIDR, _ = params["service_cidr"].(string)
				mirror, _ = params["mirror"].(string)
				if role == "control_plane" && distribution == "k3s" {
					clusterInit, _ := params["cluster_init"].(bool)
					if !clusterInit {
						return joinResult{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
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
			if sqlkit.IsNotFound(err) {
				return joinResult{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "machine_not_found"})
			}
			return joinResult{}, errUnavailable("")
		}
		if machineRevoked != nil {
			return joinResult{}, errConflict("machine_revoked", nil)
		}
		if !strings.EqualFold(machineOS, "linux") {
			return joinResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_os_not_supported", "os": machineOS, "detail": "自建集群只使用已接入的 Linux 机器",
			})
		}
		if machineArch != "amd64" && machineArch != "arm64" && machineArch != "unknown" {
			return joinResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_arch_not_supported", "arch": machineArch,
			})
		}
		now := s.now()
		if joinToken != "" {
			secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.join_token", clusterID, joinToken)
			if err != nil {
				return joinResult{}, err
			}
			if joinSecretID != "" {
				if _, err := tx.Exec(ctx, `UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3`,
					workspaceID, now, joinSecretID); err != nil {
					return joinResult{}, errUnavailable("")
				}
			}
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET join_token_secret_id = $3, updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID, secretID, now); err != nil {
				return joinResult{}, errUnavailable("")
			}
			joinSecretID = secretID
		}
		if joinSecretID == "" {
			return joinResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "join_token_required",
				"detail": "加入节点需要集群的加入令牌；令牌只写，过期后需重新提交",
			})
		}
		nodeID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO cluster_nodes (workspace_id, cluster_id, machine_id, name, role, state, updated_at)
			VALUES ($1,$2,$3,$4,$5,'joining',$6) RETURNING id`,
			workspaceID, clusterID, in.MachineID, machineName, role, now)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return joinResult{}, errConflict("node_already_joined", map[string]any{"machine_id": in.MachineID})
			}
			return joinResult{}, errUnavailable("")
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
			return joinResult{}, err
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.node.join", TargetKind: "cluster_node", TargetID: nodeID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"cluster_id": clusterID, "machine_id": in.MachineID, "role": role},
		}); err != nil {
			return joinResult{}, errUnavailable("")
		}
		return joinResult{nodeID: nodeID, operationID: operationID}, nil
	})
	if err != nil {
		return Node{}, Operation{}, mapTxError(err)
	}
	node, err := s.getNode(ctx, workspaceID, joined.nodeID)
	if err != nil {
		return Node{}, Operation{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, joined.operationID)
	if err != nil {
		return Node{}, Operation{}, err
	}
	return node, operation, nil
}
