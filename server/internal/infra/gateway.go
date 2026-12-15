package infra

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// This file implements the two paths for ingress: pushing to the real gateway and observing state from the cluster (IF-07, IF-08).
//
// Boundaries:
//   - Both push and observation are done by the control plane calling the cluster API with cluster credentials, independent of whether the machine agent is online;
//     self-hosted cluster credentials come from the init_cluster step (restricted ServiceAccount), managed clusters use credentials submitted by the admin.
//   - Only touches namespaces, TLS Secrets and Ingress objects created by the platform (label app.kubernetes.io/managed-by=podgents),
//     never other user resources.
//   - The application workload target (Service name and port) comes from deployment (T14); when missing, fail explicitly and keep a retryable record,
//     never fake success. DNS, certificates, gateway and connectivity are four independent layers; this file only handles the gateway layer.
//   - The certificate private key is decrypted only when building the TLS Secret and written straight to the cluster API; it never reaches logs, output or operation results.

const (
	// gatewayManagedLabel marks objects created by the platform; cleanup and observation only target resources with this label.
	gatewayManagedLabel = "app.kubernetes.io/managed-by"
	gatewayManagedValue = "podgents"
	// gatewayIngressLabel links an Ingress object to the platform ingress record.
	gatewayIngressLabel = "podgents.io/ingress-id"
	// gatewayWorkspaceLabel scopes observation for cross-workspace isolation.
	gatewayWorkspaceLabel = "podgents.io/workspace-id"
	// gatewayPriorityAnnotation keeps the platform-side path priority for manual verification.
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

// deployedGatewayTarget is a persisted record of a cluster where the platform actually applied this ingress.
// Stored separately from ephemeral observations so backend/config updates never lose cleanup targets.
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

// gatewayTargetState is the gateway observation for one cluster, stored per cluster to pinpoint which layer failed.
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

// IngressApplyInput is the ingress apply request. No extra parameters yet: targets come from the environment cluster mapping.
type IngressApplyInput struct{}

// ApplyIngress pushes the ingress host/path/certificate to every cluster in the environment mapping and records a retryable operation.
//
// Steps are separated per cluster: a failure in one cluster does not affect steps that succeeded in others, and retries rerun only unsuccessful steps.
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
	// Clean up clusters that previously received this ingress but are no longer in the current target scope.
	if previousDeployed, loadErr := s.loadDeployedTargets(ctx, workspaceID, ingressID); loadErr == nil && len(previousDeployed) > 0 {
		desired := map[string]bool{}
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IngressRoute{}, Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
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
		return IngressRoute{}, Operation{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.ingress.apply", TargetKind: "ingress_route", TargetID: ingressID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"host": route.Host, "path": route.Path, "targets": planTargets},
	}); err != nil {
		return IngressRoute{}, Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return IngressRoute{}, Operation{}, errUnavailable("")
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

// gatewayBackend resolves the application workload target. Rejects explicitly when deployment (T14) has not provided one; never guesses a service name.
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
	// Respect app_environment_scopes when present so multi-cluster environments only push ingress to clusters hosting the app.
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
	} else if !errors.Is(scopeErr, pgx.ErrNoRows) {
		return nil, errUnavailable("")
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
		var ingressClass, apiServer string
		var credentialID *string
		var detached, destroyed *time.Time
		err := s.pool.QueryRow(ctx, `
			SELECT ingress_class, api_server, credential_secret_id, detached_at, destroyed_at
			FROM clusters WHERE workspace_id = $1 AND id = $2`,
			workspaceID, mapping.ClusterID).Scan(&ingressClass, &apiServer, &credentialID, &detached, &destroyed)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return nil, errUnavailable("")
		}
		if detached != nil || destroyed != nil {
			continue
		}
		if apiServer == "" || credentialID == nil {
			unavailable = append(unavailable, map[string]any{
				"cluster_id": mapping.ClusterID, "cluster": mapping.ClusterName,
				"reason": "cluster_credential_missing",
				"detail": "集群没有可用的 API 地址或凭据，无法下发入口",
			})
			continue
		}
		out = append(out, gatewayTarget{
			ClusterID: mapping.ClusterID, ClusterName: mapping.ClusterName,
			Namespace: mapping.Namespace, IngressClass: ingressClass,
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

// runGatewayOperation executes control-plane steps sequentially (empty machine_id) and aggregates gateway observations.
//
// Steps run serially: an observation only makes sense after the preceding apply succeeded. Execution stops on failure,
// successful steps are kept, and retries continue from the first unsuccessful step.
func (s *Service) runGatewayOperation(ctx context.Context, workspaceID, operationID string) (Operation, error) {
	for {
		step, err := s.beginControlPlaneStep(ctx, workspaceID, operationID)
		if err != nil {
			return Operation{}, err
		}
		if step == nil {
			break
		}
		result, failure := s.executeGatewayStep(ctx, workspaceID, *step)
		state := "succeeded"
		if failure != nil {
			state = "failed"
		}
		if err := s.completeControlPlaneStep(ctx, workspaceID, operationID, step.ID, step.Name, state, result, failure); err != nil {
			return Operation{}, err
		}
		if state != "succeeded" {
			break
		}
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return Operation{}, err
	}
	if err := s.refreshGatewayObservation(ctx, workspaceID, operation); err != nil {
		return Operation{}, err
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

// executeGatewayStep runs one apply/observe step. The returned failure is recorded on both the step and the operation.
func (s *Service) executeGatewayStep(ctx context.Context, workspaceID string, step OperationStep) (map[string]any, *Failure) {
	clusterID, _ := step.Params["cluster_id"].(string)
	if clusterID == "" {
		return nil, s.failure(step.Name, "cluster_id_missing", "步骤缺少目标集群", "invalid")
	}
	endpoint, err := s.kubeEndpointFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, gatewayFailureOf(s.now(), step.Name, err)
	}
	now := s.now()
	stepCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout)
	defer cancel()
	switch step.Name {
	case "apply_gateway":
		result, err := s.applyGatewayStep(stepCtx, workspaceID, endpoint, step.Params)
		if err != nil {
			return nil, gatewayFailureOf(now, step.Name, err)
		}
		return result, nil
	case "observe_gateway":
		result, checkErr := s.observeGatewayStep(stepCtx, workspaceID, endpoint, step.Params)
		if checkErr != nil {
			// Preserve the structured observation result alongside the failure so the operation does not succeed on failed checks.
			return result, gatewayFailureOf(now, step.Name, checkErr)
		}
		return result, nil
	default:
		return nil, s.failure(step.Name, "unsupported_step", "控制端不支持该步骤："+step.Name, "invalid")
	}
}

// applyGatewayStep makes the namespace, TLS Secret and Ingress match the platform record.
func (s *Service) applyGatewayStep(ctx context.Context, workspaceID string, endpoint kubeEndpoint, params map[string]any) (map[string]any, error) {
	namespace, _ := params["namespace"].(string)
	ingressName, _ := params["ingress_name"].(string)
	host, _ := params["host"].(string)
	path, _ := params["path"].(string)
	pathType, _ := params["path_type"].(string)
	serviceName, _ := params["service_name"].(string)
	servicePort, _ := toInt(params["service_port"])
	tlsEnabled, _ := params["tls"].(bool)
	priority, _ := toInt(params["priority"])
	ingressClass, _ := params["ingress_class"].(string)
	ingressID, _ := params["ingress_id"].(string)
	certificateID, _ := params["certificate_id"].(string)

	if namespace == "" || ingressName == "" || host == "" || serviceName == "" {
		return nil, fmt.Errorf("步骤参数不完整，缺少命名空间、入口名称、域名或后端服务")
	}
	if err := ensureNamespace(ctx, endpoint, namespace, workspaceID); err != nil {
		return nil, err
	}
	secretName := ""
	if tlsEnabled {
		secretName = gatewayTLSSecretName(ingressName)
		if err := s.ensureTLSSecretChecked(ctx, endpoint, workspaceID, namespace, secretName, ingressID, certificateID, host, ""); err != nil {
			return nil, err
		}
	} else {
		// Remove any previously pushed TLS Secret when HTTPS is disabled.
		delStatus, delErr := endpoint.do(ctx, http.MethodDelete,
			"/api/v1/namespaces/"+namespace+"/secrets/"+gatewayTLSSecretName(ingressName), nil, nil)
		if delErr != nil {
			return nil, fmt.Errorf("清理旧 TLS Secret 失败：%w", delErr)
		}
		if delStatus != http.StatusNotFound && (delStatus < 200 || delStatus >= 300) {
			return nil, fmt.Errorf("清理旧 TLS Secret 返回 HTTP %d", delStatus)
		}
	}
	if err := s.upsertIngress(ctx, endpoint, gatewayIngressSpec{
		Namespace: namespace, Name: ingressName, Host: host, Path: path, PathType: pathType,
		ServiceName: serviceName, ServicePort: servicePort, TLS: tlsEnabled, TLSSecret: secretName,
		IngressClass: ingressClass, Priority: priority, WorkspaceID: workspaceID,
	}); err != nil {
		return nil, err
	}
	result := map[string]any{
		"namespace": namespace, "ingress_name": ingressName, "service_name": serviceName,
		"service_port": servicePort, "tls": tlsEnabled,
	}
	if secretName != "" {
		result["tls_secret_name"] = secretName
	}
	return result, nil
}

// observeGatewayStep reads back the actual cluster state: whether the controller accepted it, whether the backend has ready endpoints, and whether the certificate Secret exists.
func (s *Service) observeGatewayStep(ctx context.Context, workspaceID string, endpoint kubeEndpoint, params map[string]any) (map[string]any, error) {
	namespace, _ := params["namespace"].(string)
	ingressName, _ := params["ingress_name"].(string)
	serviceName, _ := params["service_name"].(string)
	tlsEnabled, _ := params["tls"].(bool)
	check := s.observeGatewayTarget(ctx, endpoint, namespace, ingressName, serviceName, tlsEnabled)
	result := map[string]any{"state": check.State, "detail": check.Detail}
	if len(check.Addresses) > 0 {
		result["addresses"] = check.Addresses
	}
	if check.HTTPStatus != 0 {
		result["http_status"] = check.HTTPStatus
	}
	if check.State == "failed" {
		detail := check.Detail
		if detail == "" {
			detail = "网关状态核验失败"
		}
		return result, errors.New(detail)
	}
	return result, nil
}

// observeGatewayTarget is the single gateway-layer observation implementation, shared by post-apply and manual checks to avoid two sets of logic.
func (s *Service) observeGatewayTarget(ctx context.Context, endpoint kubeEndpoint, namespace, ingressName, serviceName string, tlsEnabled bool) StatusCheck {
	now := s.now()
	var ingress struct {
		Metadata struct {
			Generation int64 `json:"generation"`
		} `json:"metadata"`
		Status struct {
			ObservedGeneration int64 `json:"observedGeneration"`
			LoadBalancer       struct {
				Ingress []struct {
					IP       string `json:"ip"`
					Hostname string `json:"hostname"`
				} `json:"ingress"`
			} `json:"loadBalancer"`
		} `json:"status"`
	}
	status, err := endpoint.do(ctx, http.MethodGet, ingressPath(namespace, ingressName), nil, &ingress)
	if err != nil {
		return StatusCheck{State: "failed", Detail: "读取入口对象失败：" + err.Error(), CheckedAt: &now}
	}
	if status == http.StatusNotFound {
		return StatusCheck{State: "pending", Detail: "入口对象尚未在集群生效", CheckedAt: &now}
	}
	if status < 200 || status >= 300 {
		return StatusCheck{State: "failed", Detail: fmt.Sprintf("读取入口对象返回 HTTP %d", status), CheckedAt: &now}
	}
	// Some controllers do not write observedGeneration; only treat it as not yet applying the latest config when it is explicitly behind,
	// otherwise a missing field would leave the check pending forever.
	if ingress.Status.ObservedGeneration > 0 && ingress.Metadata.Generation > ingress.Status.ObservedGeneration {
		return StatusCheck{State: "pending", Detail: "入口控制器尚未处理最新配置", CheckedAt: &now}
	}
	// Backend readiness is required for the gateway to actually forward traffic; checking only that the Ingress exists would treat an empty backend as healthy.
	backendState, backendDetail := s.observeBackend(ctx, endpoint, namespace, serviceName)
	switch backendState {
	case "missing":
		return StatusCheck{State: "failed", Detail: backendDetail, CheckedAt: &now}
	case "pending":
		return StatusCheck{State: "pending", Detail: backendDetail, CheckedAt: &now}
	}
	if tlsEnabled {
		secretName := gatewayTLSSecretName(ingressName)
		var secret struct {
			Data map[string]string `json:"data"`
		}
		secretStatus, secretErr := endpoint.do(ctx, http.MethodGet,
			"/api/v1/namespaces/"+namespace+"/secrets/"+secretName, nil, &secret)
		if secretErr != nil {
			return StatusCheck{State: "failed", Detail: "读取 TLS Secret 失败：" + secretErr.Error(), CheckedAt: &now}
		}
		if secretStatus == http.StatusNotFound {
			return StatusCheck{State: "failed", Detail: "TLS Secret 不存在，HTTPS 无法生效", CheckedAt: &now}
		}
		if secretStatus < 200 || secretStatus >= 300 {
			return StatusCheck{State: "failed", Detail: fmt.Sprintf("读取 TLS Secret 返回 HTTP %d", secretStatus), CheckedAt: &now}
		}
		if secret.Data["tls.crt"] == "" || secret.Data["tls.key"] == "" {
			return StatusCheck{State: "failed", Detail: "TLS Secret 缺少证书或私钥", CheckedAt: &now}
		}
	}
	addresses := make([]string, 0, len(ingress.Status.LoadBalancer.Ingress))
	for _, item := range ingress.Status.LoadBalancer.Ingress {
		if item.IP != "" {
			addresses = append(addresses, item.IP)
		}
		if item.Hostname != "" {
			addresses = append(addresses, item.Hostname)
		}
	}
	detail := "入口已被控制器接受，后端有就绪端点"
	if len(addresses) == 0 {
		detail = "入口已被控制器接受，后端有就绪端点；控制器未公布外部地址（自建/NodePort 环境需自行确认访问方式）"
	}
	return StatusCheck{State: "synced", Detail: detail, Addresses: addresses, CheckedAt: &now}
}

// observeBackend checks the backend Service and ready endpoints. Returns missing/pending/ready plus a description.
func (s *Service) observeBackend(ctx context.Context, endpoint kubeEndpoint, namespace, serviceName string) (string, string) {
	if serviceName == "" {
		return "missing", "入口没有后端服务"
	}
	status, err := endpoint.do(ctx, http.MethodGet, "/api/v1/namespaces/"+namespace+"/services/"+serviceName, nil, nil)
	if err != nil {
		return "missing", "读取后端服务失败：" + err.Error()
	}
	if status == http.StatusNotFound {
		return "missing", "后端服务 " + serviceName + " 不存在，发布尚未创建负载"
	}
	if status < 200 || status >= 300 {
		return "missing", fmt.Sprintf("读取后端服务返回 HTTP %d", status)
	}
	var endpoints struct {
		Subsets []struct {
			Addresses []struct {
				IP string `json:"ip"`
			} `json:"addresses"`
		} `json:"subsets"`
	}
	status, err = endpoint.do(ctx, http.MethodGet, "/api/v1/namespaces/"+namespace+"/endpoints/"+serviceName, nil, &endpoints)
	if err != nil {
		return "pending", "读取后端端点失败：" + err.Error()
	}
	if status == http.StatusNotFound {
		return "pending", "后端服务尚无端点"
	}
	if status < 200 || status >= 300 {
		return "pending", fmt.Sprintf("读取后端端点返回 HTTP %d", status)
	}
	ready := 0
	for _, subset := range endpoints.Subsets {
		ready += len(subset.Addresses)
	}
	if ready == 0 {
		return "pending", "后端服务没有就绪端点，流量无法到达应用"
	}
	return "ready", fmt.Sprintf("后端有 %d 个就绪端点", ready)
}

// refreshGatewayObservation rolls the per-cluster observations from the latest apply operation into the gateway-layer state.
func (s *Service) refreshGatewayObservation(ctx context.Context, workspaceID string, operation Operation) error {
	if operation.Kind != "ingress.apply" {
		return nil
	}
	var ingressID string
	if value, ok := operation.Target["ingress_id"].(string); ok {
		ingressID = value
	}
	if ingressID == "" {
		return nil
	}
	applySteps := map[string]OperationStep{}
	for _, step := range operation.Steps {
		if step.Name == "apply_gateway" {
			applySteps[stringParam(step.Params, "cluster_id")] = step
		}
	}
	targets := make([]gatewayTargetState, 0)
	appliedNow := make([]deployedGatewayTarget, 0)
	failed := 0
	pending := 0
	synced := 0
	addresses := make([]string, 0)
	for _, step := range operation.Steps {
		if step.Name != "observe_gateway" {
			continue
		}
		clusterID := stringParam(step.Params, "cluster_id")
		applyStep, hasApply := applySteps[clusterID]
		state, _ := step.Result["state"].(string)
		detail := stringParam(step.Result, "detail")
		if state == "" {
			// Distinguish a failed cluster from later clusters that were never executed because an earlier step failed.
			switch {
			case step.State == "failed" || step.State == "blocked":
				state = "failed"
			case hasApply && (applyStep.State == "failed" || applyStep.State == "blocked"):
				state = "failed"
				if detail == "" && applyStep.Error != nil {
					detail = applyStep.Error.Message
				}
			default:
				state = "pending"
				if detail == "" {
					detail = "前序集群未完成，本集群尚未执行下发"
				}
			}
		}
		if hasApply && applyStep.State == "succeeded" {
			tlsEnabled, _ := step.Params["tls"].(bool)
			appliedNow = append(appliedNow, deployedGatewayTarget{
				ClusterID: clusterID,
				Cluster:   stringParam(step.Params, "cluster"),
				Namespace: stringParam(step.Params, "namespace"),
				Name:      stringParam(step.Params, "ingress_name"),
				TLS:       tlsEnabled,
			})
		}
		entry := gatewayTargetState{
			ClusterID: clusterID,
			Cluster:   stringParam(step.Params, "cluster"),
			Namespace: stringParam(step.Params, "namespace"),
			Name:      stringParam(step.Params, "ingress_name"),
			State:     state,
			Detail:    detail,
			CheckedAt: step.FinishedAt,
		}
		if list, ok := step.Result["addresses"].([]any); ok {
			for _, item := range list {
				if value, ok := item.(string); ok {
					entry.Addresses = append(entry.Addresses, value)
					addresses = appendUnique(addresses, value)
				}
			}
		}
		if entry.Detail == "" && step.Error != nil {
			entry.Detail = step.Error.Message
		}
		switch state {
		case "synced":
			synced++
		case "failed":
			failed++
		default:
			pending++
		}
		targets = append(targets, entry)
	}
	if len(targets) == 0 {
		return nil
	}
	now := s.now()
	check := StatusCheck{State: "pending", CheckedAt: &now}
	switch {
	case failed > 0:
		check.State = "failed"
	case synced == len(targets):
		check.State = "synced"
	default:
		check.State = "pending"
	}
	check.Addresses = addresses
	parts := make([]string, 0, len(targets))
	for _, target := range targets {
		parts = append(parts, fmt.Sprintf("%s: %s", target.Cluster, target.State))
	}
	check.Detail = strings.Join(parts, "；")

	var dnsCheck, connCheck *StatusCheck
	if check.State == "synced" {
		if route, err := s.GetIngress(ctx, workspaceID, ingressID); err == nil {
			dns, conn := s.probeIngressConnectivity(ctx, workspaceID, route, now)
			dnsCheck = &dns
			connCheck = &conn
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var observations, deployedRaw []byte
	if err := tx.QueryRow(ctx, `
		SELECT observations, deployed_targets FROM ingress_routes
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, ingressID).Scan(&observations, &deployedRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return errUnavailable("")
	}
	deployed := mergeDeployedTargets(decodeDeployedTargets(deployedRaw), appliedNow)
	payload := unmarshalMap(observations)
	payload["gateway"] = statusCheckPayload(check)
	payload["gateway_targets"] = targets
	if dnsCheck != nil {
		payload["dns"] = statusCheckPayload(*dnsCheck)
	}
	if connCheck != nil {
		payload["connectivity"] = statusCheckPayload(*connCheck)
	}
	if dnsCheck != nil || connCheck != nil {
		payload["checked_at"] = now.Format(time.RFC3339Nano)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE ingress_routes SET observations = $3, deployed_targets = $4, updated_at = $5, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, ingressID, marshaled(payload), marshaled(deployed), now); err != nil {
		return errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable("")
	}
	return nil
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

// loadDeployedTargets returns the union of persisted deployed_targets and any gateway_targets in observations.
func (s *Service) loadDeployedTargets(ctx context.Context, workspaceID, ingressID string) ([]deployedGatewayTarget, error) {
	var deployedRaw, obsRaw []byte
	if err := s.pool.QueryRow(ctx, `
		SELECT deployed_targets, observations FROM ingress_routes WHERE workspace_id = $1 AND id = $2`,
		workspaceID, ingressID).Scan(&deployedRaw, &obsRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, errUnavailable("")
	}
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
	return out, nil
}

// refreshGatewayLive re-observes a previously applied ingress (manual or background verification path).
func (s *Service) refreshGatewayLive(ctx context.Context, workspaceID string, route IngressRoute) (StatusCheck, []gatewayTargetState, error) {
	deployed, err := s.loadDeployedTargets(ctx, workspaceID, route.ID)
	if err != nil {
		return StatusCheck{}, nil, err
	}
	if len(deployed) == 0 {
		return StatusCheck{}, nil, nil
	}
	now := s.now()
	targets := make([]gatewayTargetState, 0, len(deployed))
	addresses := make([]string, 0)
	failed, synced := 0, 0
	for _, item := range deployed {
		target := gatewayTargetState{
			ClusterID: item.ClusterID, Cluster: item.Cluster,
			Namespace: item.Namespace, Name: item.Name,
		}
		endpoint, err := s.kubeEndpointFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			target.State = "failed"
			target.Detail = "无法连接集群：" + apiReason(err)
			target.CheckedAt = &now
		} else {
			observeCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout)
			check := s.observeGatewayTarget(observeCtx, endpoint, target.Namespace, target.Name,
				gatewayBackendName(route), route.TLS)
			cancel()
			target.State = check.State
			target.Detail = check.Detail
			target.Addresses = check.Addresses
			target.CheckedAt = check.CheckedAt
		}
		switch target.State {
		case "synced":
			synced++
		case "failed":
			failed++
		}
		for _, address := range target.Addresses {
			addresses = appendUnique(addresses, address)
		}
		targets = append(targets, target)
	}
	check := StatusCheck{State: "pending", Addresses: addresses, CheckedAt: &now}
	switch {
	case failed > 0:
		check.State = "failed"
	case synced == len(targets):
		check.State = "synced"
	}
	parts := make([]string, 0, len(targets))
	for _, target := range targets {
		parts = append(parts, fmt.Sprintf("%s: %s", target.Cluster, target.State))
	}
	check.Detail = strings.Join(parts, "；")
	return check, targets, nil
}

// gatewayCleanup deletes all Ingress and dedicated TLS Secret objects the platform applied for this route.
func (s *Service) gatewayCleanup(ctx context.Context, workspaceID string, route IngressRoute) error {
	targets, err := s.loadDeployedTargets(ctx, workspaceID, route.ID)
	if err != nil {
		return err
	}
	return s.gatewayCleanupTargets(ctx, workspaceID, targets)
}

func (s *Service) gatewayCleanupTargets(ctx context.Context, workspaceID string, targets []deployedGatewayTarget) error {
	if len(targets) == 0 {
		return nil
	}
	failures := make([]map[string]any, 0)
	for _, target := range targets {
		if target.ClusterID == "" || target.Namespace == "" || target.Name == "" {
			continue
		}
		endpoint, err := s.kubeEndpointFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			failures = append(failures, map[string]any{"cluster_id": target.ClusterID, "reason": apiReason(err)})
			continue
		}
		cleanupCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout)
		status, err := endpoint.do(cleanupCtx, http.MethodDelete, ingressPath(target.Namespace, target.Name), nil, nil)
		cancel()
		if err != nil {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed", "detail": err.Error(),
			})
			continue
		}
		if status != http.StatusNotFound && (status < 200 || status >= 300) {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": fmt.Sprintf("删除入口对象返回 HTTP %d", status),
			})
			continue
		}
		// Always remove the route's dedicated TLS Secret (404-safe) so disabling TLS before deleting never leaks private keys.
		secretCtx, cancelSecret := context.WithTimeout(ctx, s.opts.GatewayTimeout)
		secretStatus, secretErr := endpoint.do(secretCtx, http.MethodDelete,
			"/api/v1/namespaces/"+target.Namespace+"/secrets/"+gatewayTLSSecretName(target.Name), nil, nil)
		cancelSecret()
		if secretErr != nil {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": "删除 TLS Secret 失败：" + secretErr.Error(),
			})
		} else if secretStatus != http.StatusNotFound && (secretStatus < 200 || secretStatus >= 300) {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": fmt.Sprintf("删除 TLS Secret 返回 HTTP %d", secretStatus),
			})
		}
	}
	if len(failures) > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "gateway_cleanup_failed", "clusters": failures,
			"detail": "入口对象或 TLS Secret 未能从集群移除；删除记录会留下无人管理的路由或私钥，因此拒绝。请先恢复集群连通性后重试",
		})
	}
	return nil
}

// gatewayCleanupTLSSecrets removes only the dedicated TLS Secret for each deployed target when HTTPS is turned off.
func (s *Service) gatewayCleanupTLSSecrets(ctx context.Context, workspaceID string, targets []deployedGatewayTarget) error {
	if len(targets) == 0 {
		return nil
	}
	failures := make([]map[string]any, 0)
	for _, target := range targets {
		if target.ClusterID == "" || target.Namespace == "" || target.Name == "" {
			continue
		}
		endpoint, err := s.kubeEndpointFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			failures = append(failures, map[string]any{"cluster_id": target.ClusterID, "reason": apiReason(err)})
			continue
		}
		secretCtx, cancelSecret := context.WithTimeout(ctx, s.opts.GatewayTimeout)
		status, err := endpoint.do(secretCtx, http.MethodDelete,
			"/api/v1/namespaces/"+target.Namespace+"/secrets/"+gatewayTLSSecretName(target.Name), nil, nil)
		cancelSecret()
		if err != nil {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed", "detail": err.Error(),
			})
		} else if status != http.StatusNotFound && (status < 200 || status >= 300) {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": fmt.Sprintf("删除 TLS Secret 返回 HTTP %d", status),
			})
		}
	}
	if len(failures) > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "gateway_cleanup_failed", "clusters": failures,
			"detail": "关闭 HTTPS 时未能移除集群中的 TLS Secret，请先恢复集群连通性后重试",
		})
	}
	return nil
}

func ensureNamespace(ctx context.Context, endpoint kubeEndpoint, namespace, workspaceID string) error {
	status, err := endpoint.do(ctx, http.MethodGet, "/api/v1/namespaces/"+namespace, nil, nil)
	if err != nil {
		return fmt.Errorf("读取命名空间失败：%w", err)
	}
	if status == http.StatusOK {
		return nil
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("读取命名空间返回 HTTP %d", status)
	}
	body := map[string]any{
		"apiVersion": "v1", "kind": "Namespace",
		"metadata": map[string]any{
			"name": namespace,
			"labels": map[string]string{
				gatewayManagedLabel:   gatewayManagedValue,
				gatewayWorkspaceLabel: workspaceID,
			},
		},
	}
	status, err = endpoint.do(ctx, http.MethodPost, "/api/v1/namespaces", body, nil)
	if err != nil {
		return fmt.Errorf("创建命名空间失败：%w", err)
	}
	if status == http.StatusConflict {
		return nil
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("创建命名空间返回 HTTP %d", status)
	}
	return nil
}

var (
	// errStaleCertificateSync indicates a newer certificate version superseded an in-flight gateway sync.
	errStaleCertificateSync = errors.New("stale certificate sync")
	// errStaleRouteBinding indicates the ingress route was unbound or reassigned to another certificate.
	errStaleRouteBinding = errors.New("stale route certificate binding")
)

func (s *Service) ensureTLSSecret(ctx context.Context, endpoint kubeEndpoint, workspaceID, namespace, name, certificateID, host string) error {
	return s.ensureTLSSecretChecked(ctx, endpoint, workspaceID, namespace, name, "", certificateID, host, "")
}

func (s *Service) ensureTLSSecretChecked(ctx context.Context, endpoint kubeEndpoint, workspaceID, namespace, name, routeID, certificateID, host, expectedFingerprint string) error {
	if certificateID == "" {
		return fmt.Errorf("启用 HTTPS 但入口没有绑定证书")
	}
	for attempt := 0; attempt < 2; attempt++ {
		// Step 1: Read the current K8s Secret (and its resourceVersion) BEFORE verifying DB state.
		// Any newer certificate committed after this GET either fails our DB check below (if committed
		// before step 2) or bumps resourceVersion so our conditional PUT receives 409 and retries.
		var existing struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
		}
		getStatus, err := endpoint.do(ctx, http.MethodGet, "/api/v1/namespaces/"+namespace+"/secrets/"+name, nil, &existing)
		if err != nil {
			return fmt.Errorf("读取 TLS Secret 失败：%w", err)
		}
		if getStatus != http.StatusOK && getStatus != http.StatusNotFound {
			return fmt.Errorf("读取 TLS Secret 返回 HTTP %d", getStatus)
		}

		// Step 2: Verify current route binding and certificate fingerprint AFTER GET so a delayed
		// sync cannot fetch a newer Secret's resourceVersion and overwrite it with older material.
		if routeID != "" {
			var boundTLS bool
			var boundCertID *string
			if err := s.pool.QueryRow(ctx, `
				SELECT tls, certificate_id::text FROM ingress_routes
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, routeID).Scan(&boundTLS, &boundCertID); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return errStaleRouteBinding
				}
				return fmt.Errorf("校验入口证书绑定失败")
			}
			if !boundTLS || boundCertID == nil || *boundCertID != certificateID {
				return errStaleRouteBinding
			}
		}

		certificate, err := s.GetCertificate(ctx, workspaceID, certificateID)
		if err != nil {
			return fmt.Errorf("读取证书失败：%s", apiReason(err))
		}
		if expectedFingerprint != "" && certificate.FingerprintSHA256 != expectedFingerprint {
			return errStaleCertificateSync
		}
		if !certificateCoversHost(certificate.Domains, host) {
			return fmt.Errorf("证书域名不覆盖入口主机 %s", host)
		}
		switch state := s.certificateState(certificate.NotBefore, certificate.NotAfter, certificate.RenewalStatus); state {
		case "pending", "failed":
			return fmt.Errorf("证书尚未签发完成，不能下发到网关")
		case "not_yet_valid":
			return fmt.Errorf("证书尚未生效，不能下发到网关")
		case "expired":
			return fmt.Errorf("证书已过期，不能下发到网关")
		}
		var certificatePEM, fingerprint string
		var keySecretID *string
		if err := s.pool.QueryRow(ctx, `
			SELECT certificate_pem, key_secret_id::text, fingerprint_sha256 FROM certificates
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, certificateID).Scan(&certificatePEM, &keySecretID, &fingerprint); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("证书不存在")
			}
			return fmt.Errorf("读取证书失败")
		}
		if expectedFingerprint != "" && fingerprint != expectedFingerprint {
			return errStaleCertificateSync
		}
		if strings.TrimSpace(certificatePEM) == "" || keySecretID == nil || *keySecretID == "" {
			return fmt.Errorf("证书内容或私钥尚未就绪")
		}
		privateKey, err := s.openSecret(ctx, workspaceID, *keySecretID)
		if err != nil {
			return fmt.Errorf("证书私钥不可用")
		}
		body := map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/tls",
			"metadata": map[string]any{
				"name": name, "namespace": namespace,
				"labels": map[string]string{
					gatewayManagedLabel:   gatewayManagedValue,
					gatewayWorkspaceLabel: workspaceID,
				},
			},
			"data": map[string]string{
				"tls.crt": base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(certificatePEM))),
				"tls.key": base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(privateKey))),
			},
		}

		// Step 3: Conditionally create or update the Secret using the resourceVersion from Step 1.
		switch getStatus {
		case http.StatusNotFound:
			delete(body["metadata"].(map[string]any), "resourceVersion")
			status, err := endpoint.do(ctx, http.MethodPost, "/api/v1/namespaces/"+namespace+"/secrets", body, nil)
			if err != nil {
				return fmt.Errorf("创建 TLS Secret 失败：%w", err)
			}
			if status == http.StatusConflict && attempt == 0 {
				continue
			}
			if status < 200 || status >= 300 {
				return fmt.Errorf("创建 TLS Secret 返回 HTTP %d", status)
			}
			return nil
		case http.StatusOK:
			metadata := body["metadata"].(map[string]any)
			metadata["resourceVersion"] = existing.Metadata.ResourceVersion
			status, err := endpoint.do(ctx, http.MethodPut, "/api/v1/namespaces/"+namespace+"/secrets/"+name, body, nil)
			if err != nil {
				return fmt.Errorf("更新 TLS Secret 失败：%w", err)
			}
			if status == http.StatusConflict && attempt == 0 {
				continue
			}
			if status < 200 || status >= 300 {
				return fmt.Errorf("更新 TLS Secret 返回 HTTP %d", status)
			}
			return nil
		}
	}
	return nil
}

type gatewayIngressSpec struct {
	Namespace    string
	Name         string
	Host         string
	Path         string
	PathType     string
	ServiceName  string
	ServicePort  int
	TLS          bool
	TLSSecret    string
	IngressClass string
	Priority     int
	WorkspaceID  string
}

func (s *Service) upsertIngress(ctx context.Context, endpoint kubeEndpoint, spec gatewayIngressSpec) error {
	pathType := "Prefix"
	if strings.EqualFold(spec.PathType, "exact") {
		pathType = "Exact"
	}
	path := spec.Path
	if path == "" {
		path = "/"
	}
	metadata := map[string]any{
		"name": spec.Name, "namespace": spec.Namespace,
		"labels": map[string]string{
			gatewayManagedLabel:   gatewayManagedValue,
			gatewayWorkspaceLabel: spec.WorkspaceID,
			gatewayIngressLabel:   spec.Name,
		},
		"annotations": map[string]string{
			gatewayPriorityAnnotation: fmt.Sprintf("%d", spec.Priority),
		},
	}
	body := map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "Ingress",
		"metadata":   metadata,
		"spec": map[string]any{
			"rules": []any{map[string]any{
				"host": spec.Host,
				"http": map[string]any{"paths": []any{map[string]any{
					"path":     path,
					"pathType": pathType,
					"backend": map[string]any{"service": map[string]any{
						"name": spec.ServiceName,
						"port": map[string]any{"number": spec.ServicePort},
					}},
				}}},
			}},
		},
	}
	specPayload := body["spec"].(map[string]any)
	if strings.TrimSpace(spec.IngressClass) != "" {
		specPayload["ingressClassName"] = spec.IngressClass
	}
	if spec.TLS && spec.TLSSecret != "" {
		specPayload["tls"] = []any{map[string]any{
			"hosts": []string{spec.Host}, "secretName": spec.TLSSecret,
		}}
	}
	var existing struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
	}
	status, err := endpoint.do(ctx, http.MethodGet, ingressPath(spec.Namespace, spec.Name), nil, &existing)
	if err != nil {
		return fmt.Errorf("读取入口对象失败：%w", err)
	}
	switch {
	case status == http.StatusNotFound:
		status, err = endpoint.do(ctx, http.MethodPost,
			"/apis/networking.k8s.io/v1/namespaces/"+spec.Namespace+"/ingresses", body, nil)
		if err != nil {
			return fmt.Errorf("创建入口对象失败：%w", err)
		}
		if status < 200 || status >= 300 {
			return fmt.Errorf("创建入口对象返回 HTTP %d", status)
		}
	case status == http.StatusOK:
		metadata["resourceVersion"] = existing.Metadata.ResourceVersion
		status, err = endpoint.do(ctx, http.MethodPut, ingressPath(spec.Namespace, spec.Name), body, nil)
		if err != nil {
			return fmt.Errorf("更新入口对象失败：%w", err)
		}
		if status < 200 || status >= 300 {
			return fmt.Errorf("更新入口对象返回 HTTP %d", status)
		}
	default:
		return fmt.Errorf("读取入口对象返回 HTTP %d", status)
	}
	return nil
}

// kubeEndpoint is the REST entry point for one cluster; credentials come from secrets and are used only in memory.
//
// client has a whole-request timeout (probes/one-shot requests); stream is for streaming reads only,
// where connecting and waiting for headers are bounded but body reads are not limited by the whole-request timeout (N8).
type kubeEndpoint struct {
	client HTTPDoer
	// Falls back to client when stream is nil (custom HTTPDoer/test doubles).
	stream HTTPDoer
	base   string
	token  string
}

func (s *Service) kubeEndpointFor(ctx context.Context, workspaceID, clusterID string) (kubeEndpoint, error) {
	var apiServer, caPEM string
	var credentialID *string
	if err := s.pool.QueryRow(ctx, `
		SELECT api_server, coalesce(ca_cert_pem, ''), credential_secret_id
		FROM clusters WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`,
		workspaceID, clusterID).Scan(&apiServer, &caPEM, &credentialID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return kubeEndpoint{}, errNotFound()
		}
		return kubeEndpoint{}, errUnavailable("")
	}
	if strings.TrimSpace(apiServer) == "" || credentialID == nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_credential_missing", "cluster_id": clusterID,
			"detail": "集群缺少 API 地址或凭据，无法下发入口",
		})
	}
	token, err := s.openSecret(ctx, workspaceID, *credentialID)
	if err != nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_credential_unavailable", "cluster_id": clusterID,
			"detail": "集群凭据不可用，请重新提交凭据后重试",
		})
	}
	client, err := s.probe.clientFor(caPEM)
	if err != nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_ca_invalid", "cluster_id": clusterID,
			"detail": "集群 CA 证书无法解析",
		})
	}
	stream, err := s.probe.streamClientFor(caPEM)
	if err != nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_ca_invalid", "cluster_id": clusterID,
			"detail": "集群 CA 证书无法解析",
		})
	}
	return kubeEndpoint{client: client, stream: stream, base: strings.TrimRight(apiServer, "/"), token: token}, nil
}

func (k kubeEndpoint) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, k.base+path, reader)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if k.token != "" {
		request.Header.Set("Authorization", "Bearer "+k.token)
	}
	response, err := k.client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	payload, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if readErr != nil {
		return response.StatusCode, readErr
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, nil
	}
	if out != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, out); err != nil {
			return response.StatusCode, err
		}
	}
	return response.StatusCode, nil
}

func ingressPath(namespace, name string) string {
	return "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/ingresses/" + name
}

// gatewayIngressName derives a stable name from the ingress ID: re-applying the same ingress updates the same object with no duplicates.
func gatewayIngressName(ingressID string) string {
	return "podgents-ingress-" + shortID(ingressID)
}

func gatewayTLSSecretName(ingressName string) string {
	if strings.HasPrefix(ingressName, "podgents-ingress-") {
		return "podgents-tls-" + strings.TrimPrefix(ingressName, "podgents-ingress-")
	}
	return "podgents-tls-" + ingressName
}

func gatewayBackendName(route IngressRoute) string {
	value, _ := route.Backend["service_name"].(string)
	return strings.TrimSpace(value)
}

func shortID(id string) string {
	trimmed := strings.ReplaceAll(id, "-", "")
	if len(trimmed) > 8 {
		return trimmed[:8]
	}
	return trimmed
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func stringParam(values map[string]any, key string) string {
	if values == nil {
		return ""
	}
	value, _ := values[key].(string)
	return value
}

func toInt(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int32:
		return int(typed), true
	case int64:
		return int(typed), true
	case float64:
		return int(typed), true
	case json.Number:
		number, err := typed.Int64()
		return int(number), err == nil
	default:
		return 0, false
	}
}

// apiReason turns a contract error into a displayable one-liner so internal details do not leak into step results.
func apiReason(err error) string {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			return reason
		}
		return string(apiErr.Code)
	}
	return "unavailable"
}

func gatewayFailureOf(now time.Time, stage string, err error) *Failure {
	failure := &Failure{Stage: stage, Code: "gateway_apply_failed", Message: err.Error(), Category: "gateway", At: now}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			failure.Code = reason
		}
		if detail, ok := apiErr.Details["detail"].(string); ok && detail != "" {
			failure.Message = detail
		}
	}
	return failure
}
