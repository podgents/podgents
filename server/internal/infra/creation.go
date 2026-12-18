package infra

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// CreateCluster creates a cluster from a passed precheck. Refuses when the precheck did not succeed.
func (s *Service) CreateCluster(ctx context.Context, workspaceID, actorID string, in CreateClusterInput, meta RequestMeta) (Cluster, Operation, error) {
	name, err := normalizeClusterName(in.Name)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if !isUUID(in.PrecheckID) {
		return Cluster{}, Operation{}, errInvalid("precheck_id", "")
	}
	precheck, err := s.GetOperation(ctx, workspaceID, in.PrecheckID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if precheck.Kind != "cluster.precheck" {
		return Cluster{}, Operation{}, errConflict("not_a_precheck_operation", map[string]any{"kind": precheck.Kind})
	}
	if precheck.State != string(v1.InfraOpSucceeded) {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
			"reason": "precheck_not_succeeded", "state": precheck.State,
			"detail": "预检未成功，不能在未通过预检的机器上开始安装",
		})
	}
	machines := make([]map[string]any, 0, len(precheck.Steps))
	for _, step := range precheck.Steps {
		if step.MachineID == nil {
			continue
		}
		if step.State != "succeeded" {
			return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "precheck_step_not_succeeded", "step": step.Name,
			})
		}
		supported, ok := step.Result["supported"].(bool)
		if !ok || !supported {
			return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_not_supported", "machine_id": *step.MachineID,
				"detail": "机器端预检未通过，不开始安装",
			})
		}
		role, _ := step.Params["role"].(string)
		if role == "" {
			role = "worker"
		}
		machines = append(machines, map[string]any{"machine_id": *step.MachineID, "role": role})
	}
	if len(machines) == 0 {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
			"reason": "precheck_has_no_machines",
		})
	}
	distribution := precheckString(precheck.Target, "distribution", "k3s")
	mirror := precheckString(precheck.Target, "mirror", "")
	version := precheckString(precheck.Target, "kubernetes_version", s.opts.DefaultKubernetesVersion)
	apiServer, err := normalizeControlPlaneEndpoint(in.APIServer)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	apiServerSource := "auto"
	if apiServer != "" {
		apiServerSource = "explicit"
	}
	podCIDR, _ := precheck.Target["pod_cidr"].(string)
	serviceCIDR, _ := precheck.Target["service_cidr"].(string)
	ingressMode := precheckString(precheck.Target, "ingress_mode", "exclusive")
	ingressHTTPPort, _ := toInt(precheck.Target["ingress_http_port"])
	ingressHTTPSPort, _ := toInt(precheck.Target["ingress_https_port"])
	defaultIngress := "traefik"
	if distribution == "rke2" {
		defaultIngress = "nginx"
	}
	ingressClass := ""
	if ingressMode == "external" {
		ingressClass, _ = precheck.Target["ingress_class"].(string)
	} else {
		ingressClass = precheckString(precheck.Target, "ingress_class", defaultIngress)
	}
	var nullableHTTPPort, nullableHTTPSPort *int
	if ingressMode == "shared" {
		if ingressHTTPPort > 0 {
			nullableHTTPPort = &ingressHTTPPort
		}
		if ingressHTTPSPort > 0 {
			nullableHTTPSPort = &ingressHTTPSPort
		}
	}

	type createResult struct {
		clusterID   string
		operationID string
	}
	created, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (createResult, error) {
		consumed, err := sqlkit.QueryScalar[int](ctx, tx, `SELECT count(*) FROM clusters WHERE precheck_operation_id = $1`, in.PrecheckID)
		if err != nil {
			return createResult{}, errUnavailable("")
		}
		if consumed > 0 {
			return createResult{}, errConflict("precheck_already_consumed", nil)
		}
		now := s.now()
		clusterID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO clusters (workspace_id, name, origin, state, kubernetes_version, distribution,
			                      api_server, ingress_class, ingress_mode, ingress_http_port, ingress_https_port,
			                      precheck_operation_id, created_by, updated_at)
			VALUES ($1,$2,'created','installing',$3,$4,coalesce($5,''),$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
			workspaceID, name, version, distribution, apiServer, ingressClass, ingressMode,
			nullableHTTPPort, nullableHTTPSPort, in.PrecheckID, actorID, now)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return createResult{}, errConflict("cluster_name_taken", map[string]any{"name": name})
			}
			return createResult{}, errUnavailable("")
		}
		controlPlane := ""
		controlPlaneJoins := make([]stepSpec, 0)
		workerJoins := make([]stepSpec, 0)
		for _, machine := range machines {
			machineID, _ := machine["machine_id"].(string)
			role, _ := machine["role"].(string)
			if _, err := tx.Exec(ctx, `
				INSERT INTO cluster_nodes (workspace_id, cluster_id, machine_id, name, role, state, updated_at)
				SELECT $1,$2,$3,name,$4,'joining',$5 FROM machines WHERE workspace_id = $1 AND id = $3`,
				workspaceID, clusterID, machineID, role, now); err != nil {
				if sqlkit.IsUniqueViolation(err) {
					return createResult{}, errConflict("machine_already_joined", map[string]any{"machine_id": machineID})
				}
				return createResult{}, errUnavailable("")
			}
			if role == "control_plane" && controlPlane == "" {
				controlPlane = machineID
				continue
			}
			joinParams := map[string]any{
				"cluster_id": clusterID, "role": role, "api_server": "",
				"join_token_secret_id": "", "kubernetes_version": version,
				"distribution": distribution, "mirror": mirror,
			}
			if role == "control_plane" {
				joinParams["pod_cidr"] = podCIDR
				joinParams["service_cidr"] = serviceCIDR
				joinParams["ingress_mode"] = ingressMode
				joinParams["ingress_http_port"] = ingressHTTPPort
				joinParams["ingress_https_port"] = ingressHTTPSPort
			}
			joinStep := stepSpec{Name: "join_node", MachineID: machineID, Params: joinParams}
			if role == "control_plane" {
				controlPlaneJoins = append(controlPlaneJoins, joinStep)
			} else {
				workerJoins = append(workerJoins, joinStep)
			}
		}
		if controlPlane == "" {
			return createResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{"reason": "control_plane_required"})
		}
		steps := make([]stepSpec, 0, len(machines)+4)
		steps = append(steps,
			stepSpec{Name: "install_control_plane", MachineID: controlPlane, Params: map[string]any{
				"cluster_id": clusterID, "distribution": distribution, "kubernetes_version": version,
				"pod_cidr": podCIDR, "service_cidr": serviceCIDR,
				"api_server": apiServer, "mirror": mirror,
				"ingress_mode": ingressMode, "ingress_http_port": ingressHTTPPort, "ingress_https_port": ingressHTTPSPort,
				"cluster_init": len(controlPlaneJoins) > 0,
				"note":         "控制面机器不得覆盖已有 Kubernetes 组件",
			}},
			stepSpec{Name: "init_cluster", MachineID: controlPlane, Params: map[string]any{
				"cluster_id": clusterID, "distribution": distribution, "kubernetes_version": version,
				"api_server": apiServer,
			}},
		)
		steps = append(steps, controlPlaneJoins...)
		steps = append(steps, workerJoins...)
		steps = append(steps,
			stepSpec{Name: "install_ingress", MachineID: controlPlane, Params: map[string]any{
				"cluster_id": clusterID, "distribution": distribution,
				"ingress_class": ingressClass, "ingress_mode": ingressMode,
				"ingress_http_port": ingressHTTPPort, "ingress_https_port": ingressHTTPSPort,
			}},
			stepSpec{Name: "verify_cluster", MachineID: controlPlane, Params: map[string]any{
				"cluster_id": clusterID, "distribution": distribution,
			}},
			stepSpec{Name: "verify_reachability", Params: map[string]any{
				"cluster_id": clusterID, "api_server_source": apiServerSource,
			}},
		)
		operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
			Kind:      "cluster.create",
			State:     v1.InfraOpQueued,
			ClusterID: clusterID,
			Target: map[string]any{
				"machines": machines, "distribution": distribution, "kubernetes_version": version,
				"name": name, "api_server": apiServer, "api_server_source": apiServerSource, "mirror": mirror,
			},
			Plan:  precheck.Plan,
			Steps: steps,
		}, meta)
		if err != nil {
			return createResult{}, err
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.cluster.create", TargetKind: "cluster", TargetID: clusterID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"precheck_id": in.PrecheckID, "machines": machines, "version": version},
		}); err != nil {
			return createResult{}, errUnavailable("")
		}
		return createResult{clusterID: clusterID, operationID: operationID}, nil
	})
	if err != nil {
		return Cluster{}, Operation{}, mapTxError(err)
	}
	if s.alertProvisioner != nil {
		_ = s.alertProvisioner(ctx, workspaceID, "cluster", created.clusterID, name, actorID)
	}
	cluster, err := s.GetCluster(ctx, workspaceID, created.clusterID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, created.operationID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	return cluster, operation, nil
}

func precheckString(target map[string]any, key, fallback string) string {
	if value, ok := target[key].(string); ok && strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
