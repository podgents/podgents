package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// runGatewayOperation executes control-plane steps sequentially and aggregates gateway observations.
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

// executeGatewayStep runs one apply/observe step.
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
			return result, gatewayFailureOf(now, step.Name, checkErr)
		}
		return result, nil
	default:
		return nil, s.failure(step.Name, "unsupported_step", "控制端不支持该步骤："+step.Name, "invalid")
	}
}

// applyGatewayStep reconciles the namespace, TLS Secret, and Ingress in the target cluster.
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

// observeGatewayStep reads back Ingress acceptance, backend readiness, and TLS Secret presence.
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

// observeGatewayTarget is the shared gateway-layer observation used by both post-apply and manual checks.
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
	if ingress.Status.ObservedGeneration > 0 && ingress.Metadata.Generation > ingress.Status.ObservedGeneration {
		return StatusCheck{State: "pending", Detail: "入口控制器尚未处理最新配置", CheckedAt: &now}
	}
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

// observeBackend checks the backend Service and ready endpoints, returning missing/pending/ready.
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

func ingressPath(namespace, name string) string {
	return "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/ingresses/" + name
}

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
