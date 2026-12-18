package infra

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	gatewayManagedLabel       = "app.kubernetes.io/managed-by"
	gatewayManagedValue       = "podgents"
	gatewayIngressLabel       = "podgents.io/ingress-id"
	gatewayWorkspaceLabel     = "podgents.io/workspace-id"
	gatewayPriorityAnnotation = "podgents.io/priority"
)

var dnsLabelPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// gatewayTarget is a cluster and namespace that receives an ingress.
type gatewayTarget struct {
	ClusterID    string
	ClusterName  string
	Namespace    string
	IngressClass string
}

// deployedGatewayTarget is a persisted record of a cluster where the platform applied an ingress.
type deployedGatewayTarget struct {
	ClusterID string `json:"cluster_id"`
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	Name      string `json:"ingress_name"`
	TLS       bool   `json:"tls,omitempty"`
}

func decodeDeployedTargets(raw []byte) []deployedGatewayTarget {
	if len(raw) == 0 {
		return nil
	}
	var out []deployedGatewayTarget
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func mergeDeployedTargets(existing, applied []deployedGatewayTarget) []deployedGatewayTarget {
	byKey := map[string]deployedGatewayTarget{}
	order := make([]string, 0, len(existing)+len(applied))
	add := func(t deployedGatewayTarget) {
		if t.ClusterID == "" || t.Namespace == "" || t.Name == "" {
			return
		}
		key := t.ClusterID + "|" + t.Namespace + "|" + t.Name
		if _, seen := byKey[key]; !seen {
			order = append(order, key)
		}
		byKey[key] = t
	}
	for _, t := range existing {
		add(t)
	}
	for _, t := range applied {
		add(t)
	}
	out := make([]deployedGatewayTarget, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}

func mergeDeployedTargetsFromRaw(deployedRaw, obsRaw []byte) []deployedGatewayTarget {
	out := decodeDeployedTargets(deployedRaw)
	payload := unmarshalMap(obsRaw)
	if rawTargets, ok := payload["gateway_targets"].([]any); ok {
		extra := make([]deployedGatewayTarget, 0, len(rawTargets))
		for _, raw := range rawTargets {
			entry, _ := raw.(map[string]any)
			extra = append(extra, deployedGatewayTarget{
				ClusterID: stringParam(entry, "cluster_id"),
				Cluster:   stringParam(entry, "cluster"),
				Namespace: stringParam(entry, "namespace"),
				Name:      stringParam(entry, "ingress_name"),
			})
		}
		out = mergeDeployedTargets(extra, out)
	}
	return out
}

// loadDeployedTargets returns the union of persisted deployed_targets and any gateway_targets in observations.
func (s *Service) loadDeployedTargets(ctx context.Context, workspaceID, ingressID string) ([]deployedGatewayTarget, error) {
	var deployedRaw, obsRaw []byte
	if err := s.pool.QueryRow(ctx, `
		SELECT deployed_targets, observations FROM ingress_routes WHERE workspace_id = $1 AND id = $2`,
		workspaceID, ingressID).Scan(&deployedRaw, &obsRaw); err != nil {
		if sqlkit.IsNotFound(err) {
			return nil, nil
		}
		return nil, errUnavailable("")
	}
	return mergeDeployedTargetsFromRaw(deployedRaw, obsRaw), nil
}

// gatewayTargetState is the gateway observation for one cluster.
type gatewayTargetState struct {
	ClusterID string     `json:"cluster_id"`
	Cluster   string     `json:"cluster"`
	Namespace string     `json:"namespace"`
	Name      string     `json:"ingress_name"`
	State     string     `json:"state"`
	Detail    string     `json:"detail,omitempty"`
	Addresses []string   `json:"addresses,omitempty"`
	Backend   string     `json:"backend_state,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

// IngressApplyInput is the ingress apply request.
type IngressApplyInput struct{}

// ApplyIngress pushes the ingress host/path/certificate to every cluster in the environment mapping.
func (s *Service) ApplyIngress(ctx context.Context, workspaceID, ingressID, actorID string, meta RequestMeta) (IngressRoute, Operation, error) {
	if !isUUID(ingressID) {
		return IngressRoute{}, Operation{}, errInvalid("ingress_id", "")
	}
	route, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return IngressRoute{}, Operation{}, err
	}
	targets, err := s.gatewayTargets(ctx, workspaceID, route)
	if err != nil {
		return IngressRoute{}, Operation{}, err
	}
	backend, err := gatewayBackend(route)
	if err != nil {
		return IngressRoute{}, Operation{}, err
	}
	if previousDeployed, loadErr := s.loadDeployedTargets(ctx, workspaceID, ingressID); loadErr == nil && len(previousDeployed) > 0 {
		desired := make(map[string]bool, len(targets))
		for _, t := range targets {
			desired[t.ClusterID+"|"+t.Namespace] = true
		}
		stale := make([]deployedGatewayTarget, 0)
		kept := make([]deployedGatewayTarget, 0, len(previousDeployed))
		for _, prev := range previousDeployed {
			if desired[prev.ClusterID+"|"+prev.Namespace] {
				kept = append(kept, prev)
			} else {
				stale = append(stale, prev)
			}
		}
		if len(stale) > 0 {
			if cleanupErr := s.gatewayCleanupTargets(ctx, workspaceID, stale); cleanupErr != nil {
				return IngressRoute{}, Operation{}, cleanupErr
			}
			_, _ = s.pool.Exec(ctx, `
				UPDATE ingress_routes SET deployed_targets = $3, updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND id = $2`, workspaceID, ingressID, marshaled(kept), s.now())
		}
	}

	steps := make([]stepSpec, 0, len(targets)*2)
	planTargets := make([]map[string]any, 0, len(targets))
	for _, target := range targets {
		params := map[string]any{
			"cluster_id": target.ClusterID, "cluster": target.ClusterName,
			"namespace": target.Namespace, "ingress_id": route.ID,
			"ingress_name": gatewayIngressName(route.ID),
			"host":         route.Host, "path": route.Path, "path_type": route.PathType,
			"service_name": backend.ServiceName, "service_port": backend.ServicePort,
			"tls": route.TLS, "priority": route.Priority, "ingress_class": target.IngressClass,
		}
		if route.CertificateID != nil {
			params["certificate_id"] = *route.CertificateID
		}
		steps = append(steps,
			stepSpec{Name: "apply_gateway", Params: params},
			stepSpec{Name: "observe_gateway", Params: params},
		)
		planTargets = append(planTargets, map[string]any{
			"cluster_id": target.ClusterID, "cluster": target.ClusterName,
			"namespace": target.Namespace, "ingress_name": gatewayIngressName(route.ID),
			"backend_service": backend.ServiceName, "backend_port": backend.ServicePort,
		})
	}

	operationID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		opID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
			Kind:          "ingress.apply",
			State:         v1.InfraOpQueued,
			EnvironmentID: route.EnvironmentID,
			IngressID:     ingressID,
			Target: map[string]any{
				"ingress_id": ingressID, "host": route.Host, "path": route.Path,
				"tls": route.TLS, "targets": planTargets,
			},
			Plan: map[string]any{
				"summary": "把域名/路径/证书写入各目标集群的 Ingress 与 TLS Secret，并回读网关状态",
				"stages": []map[string]any{
					{"name": "apply_gateway", "detail": "确保命名空间与 TLS Secret，创建或更新 Ingress"},
					{"name": "observe_gateway", "detail": "回读 Ingress 是否被控制器接受、后端端点与证书是否就绪"},
				},
				"changes": []string{
					"在环境命名空间内新增/更新平台管理的 Ingress 对象",
					"启用 HTTPS 时新增/更新平台管理的 TLS Secret",
					"不修改用户已有其它 Ingress、Service 与证书",
				},
			},
			Steps: steps,
		}, meta)
		if err != nil {
			return "", err
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.ingress.apply", TargetKind: "ingress_route", TargetID: ingressID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"host": route.Host, "path": route.Path, "targets": planTargets},
		}); err != nil {
			return "", errUnavailable("")
		}
		return opID, nil
	})
	if err != nil {
		return IngressRoute{}, Operation{}, mapTxError(err)
	}
	operation, err := s.runGatewayOperation(ctx, workspaceID, operationID)
	if err != nil {
		return IngressRoute{}, Operation{}, err
	}
	updated, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return IngressRoute{}, Operation{}, err
	}
	return updated, operation, nil
}

type gatewayBackendInfo struct {
	ServiceName string
	ServicePort int
}

func gatewayBackend(route IngressRoute) (gatewayBackendInfo, error) {
	name := ""
	if value, ok := route.Backend["service_name"].(string); ok {
		name = strings.TrimSpace(value)
	}
	if name == "" {
		return gatewayBackendInfo{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "backend_target_missing",
			"detail": "入口后端由应用发布提供（T14）；当前没有部署目标，无法把入口指向任何服务",
		})
	}
	if !dnsLabelPattern.MatchString(name) || len(name) > 63 {
		return gatewayBackendInfo{}, errInvalid("backend.service_name", "must_be_dns1123_label")
	}
	port := route.ServicePort
	if port <= 0 {
		if value, ok := route.Backend["service_port"]; ok {
			number, ok := toInt(value)
			if !ok || number < 1 || number > 65535 {
				return gatewayBackendInfo{}, errInvalid("backend.service_port", "out_of_range")
			}
			port = number
		}
	}
	if port < 1 || port > 65535 {
		return gatewayBackendInfo{}, errInvalid("service_port", "out_of_range")
	}
	return gatewayBackendInfo{ServiceName: name, ServicePort: port}, nil
}

type gatewayClusterRow struct {
	IngressClass string
	APIServer    string
	CredentialID *string
	Detached     *time.Time
	Destroyed    *time.Time
}

// gatewayTargets returns deployable clusters in the environment mapping that match the app's environment scope.
func (s *Service) gatewayTargets(ctx context.Context, workspaceID string, route IngressRoute) ([]gatewayTarget, error) {
	environment, err := s.GetEnvironment(ctx, workspaceID, route.EnvironmentID)
	if err != nil {
		return nil, err
	}
	if len(environment.Clusters) == 0 {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "environment_has_no_cluster",
			"detail": "环境尚未映射集群，入口没有可下发的位置",
		})
	}
	allowedClusters := map[string]bool(nil)
	var scopeClusters []string
	var effectiveRaw []byte
	scopeErr := s.pool.QueryRow(ctx, `
		SELECT cluster_ids, effective FROM app_environment_scopes
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
		workspaceID, route.AppID, route.EnvironmentID).Scan(&scopeClusters, &effectiveRaw)
	if scopeErr == nil {
		allowedClusters = map[string]bool{}
		selected := scopeClusters
		if snap := decodeSnapshot(effectiveRaw); snap != nil && len(snap.ClusterIDs) > 0 {
			selected = snap.ClusterIDs
		}
		for _, id := range selected {
			allowedClusters[id] = true
		}
	} else if !sqlkit.IsNotFound(scopeErr) {
		return nil, errUnavailable("")
	}

	// Batch-load cluster metadata for all active in-scope environment mappings to avoid N+1 queries.
	candidateIDs := make([]string, 0, len(environment.Clusters))
	for _, mapping := range environment.Clusters {
		if mapping.State != "active" {
			continue
		}
		if allowedClusters != nil && !allowedClusters[mapping.ClusterID] {
			continue
		}
		candidateIDs = append(candidateIDs, mapping.ClusterID)
	}
	clusterMap := map[string]gatewayClusterRow{}
	if uniqueIDs := sqlkit.UniqueNonEmpty(candidateIDs); len(uniqueIDs) > 0 {
		clusterMap, err = sqlkit.QueryMap(ctx, s.pool, `
			SELECT id::text, ingress_class, api_server, credential_secret_id, detached_at, destroyed_at
			FROM clusters WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
			func(sc sqlkit.Scanner) (string, gatewayClusterRow, error) {
				var id string
				var row gatewayClusterRow
				err := sc.Scan(&id, &row.IngressClass, &row.APIServer, &row.CredentialID, &row.Detached, &row.Destroyed)
				return id, row, err
			}, workspaceID, uniqueIDs)
		if err != nil {
			return nil, errUnavailable("")
		}
	}

	out := make([]gatewayTarget, 0, len(environment.Clusters))
	unavailable := make([]map[string]any, 0)
	for _, mapping := range environment.Clusters {
		if mapping.State != "active" {
			continue
		}
		if allowedClusters != nil && !allowedClusters[mapping.ClusterID] {
			continue
		}
		row, exists := clusterMap[mapping.ClusterID]
		if !exists || row.Detached != nil || row.Destroyed != nil {
			continue
		}
		if row.APIServer == "" || row.CredentialID == nil {
			unavailable = append(unavailable, map[string]any{
				"cluster_id": mapping.ClusterID, "cluster": mapping.ClusterName,
				"reason": "cluster_credential_missing",
				"detail": "集群没有可用的 API 地址或凭据，无法下发入口",
			})
			continue
		}
		out = append(out, gatewayTarget{
			ClusterID: mapping.ClusterID, ClusterName: mapping.ClusterName,
			Namespace: mapping.Namespace, IngressClass: row.IngressClass,
		})
	}
	if len(unavailable) > 0 {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_not_ready_for_ingress", "clusters": unavailable,
			"detail": "环境映射中有集群缺少 API 地址或凭据；补齐后再下发，避免部分集群没有入口",
		})
	}
	if len(out) == 0 {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "environment_has_no_cluster", "detail": "环境或应用部署范围内没有可下发的集群",
		})
	}
	return out, nil
}
