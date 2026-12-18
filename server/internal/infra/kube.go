package infra

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// CapabilityCheck is a single result of cluster capability verification.
type CapabilityCheck struct {
	Name      string     `json:"name"`
	Required  bool       `json:"required"`
	State     string     `json:"state"`
	Detail    string     `json:"detail,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

// Connectivity describes whether the platform can connect and authenticate to the cluster.
type Connectivity struct {
	State      string     `json:"state"`
	Category   string     `json:"category,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	HTTPStatus int        `json:"http_status,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
}

// NodeObservation is a node fact observed from the cluster API.
type NodeObservation struct {
	Name           string `json:"name"`
	Role           string `json:"role"`
	Ready          bool   `json:"ready"`
	Schedulable    bool   `json:"schedulable"`
	KubeletVersion string `json:"kubelet_version,omitempty"`
	CPUMillicores  int    `json:"cpu_millicores,omitempty"`
	MemoryBytes    int64  `json:"memory_bytes,omitempty"`
	PodCount       *int   `json:"pods,omitempty"`
}

// capabilityCheck is a concrete permission attribute (resource + subresource + verb).
type capabilityCheck struct {
	Group       string
	Resource    string
	Subresource string
	Verb        string
}

// capabilityRequest defines one product capability mapped to one or more RBAC checks.
type capabilityRequest struct {
	Name        string
	Checks      []capabilityCheck
	Required    bool
	CreatedOnly bool
}

// requiredCapabilities lists the minimal capabilities checked during onboarding and probing.
var requiredCapabilities = []capabilityRequest{
	{Name: "namespaces", Checks: []capabilityCheck{{Resource: "namespaces", Verb: "create"}}, Required: true},
	{Name: "deployments", Checks: []capabilityCheck{{Group: "apps", Resource: "deployments", Verb: "create"}}, Required: true},
	{Name: "ingresses", Checks: []capabilityCheck{{Group: "networking.k8s.io", Resource: "ingresses", Verb: "create"}}, Required: true},
	{Name: "node_management", Checks: []capabilityCheck{{Resource: "nodes", Verb: "patch"}}, Required: true},
	{Name: "node_removal", Checks: []capabilityCheck{{Resource: "nodes", Verb: "delete"}}, CreatedOnly: true},
	{Name: "pod_eviction", Checks: []capabilityCheck{{Resource: "pods", Subresource: "eviction", Verb: "create"}}, Required: true},
	{Name: "pod_logs", Checks: []capabilityCheck{{Resource: "pods", Subresource: "log", Verb: "get"}}, CreatedOnly: true},
	{Name: "pod_exec", Checks: []capabilityCheck{{Resource: "pods", Subresource: "exec", Verb: "create"}}, CreatedOnly: true},
	{Name: "pod_metrics", Checks: []capabilityCheck{{Group: "metrics.k8s.io", Resource: "pods", Verb: "list"}}, CreatedOnly: true},
	{
		Name: "workload_cleanup",
		Checks: []capabilityCheck{
			{Group: "apps", Resource: "deployments", Verb: "delete"},
			{Group: "apps", Resource: "statefulsets", Verb: "delete"},
			{Group: "networking.k8s.io", Resource: "networkpolicies", Verb: "delete"},
			{Group: "policy", Resource: "poddisruptionbudgets", Verb: "delete"},
			{Group: "autoscaling", Resource: "horizontalpodautoscalers", Verb: "delete"},
			{Resource: "services", Verb: "delete"},
			{Resource: "secrets", Verb: "delete"},
		},
		CreatedOnly: true,
	},
	{
		Name: "cluster_topology",
		Checks: []capabilityCheck{
			{Group: "apps", Resource: "statefulsets", Verb: "create"},
			{Resource: "persistentvolumeclaims", Verb: "update"},
			{Group: "networking.k8s.io", Resource: "networkpolicies", Verb: "create"},
			{Group: "policy", Resource: "poddisruptionbudgets", Verb: "create"},
			{Group: "autoscaling", Resource: "horizontalpodautoscalers", Verb: "create"},
		},
		CreatedOnly: true,
	},
}

type probeInput struct {
	APIServer string
	CACertPEM string
	Token     string
	MinMinor  int
	MaxMinor  int
	Created   bool
}

type probeResult struct {
	Connectivity Connectivity
	Version      string
	Minor        int
	Distribution string
	Capabilities map[string]CapabilityCheck
	Nodes        []NodeObservation
	Failure      *Failure
	Degraded     bool
}

type kubeProber struct {
	client  HTTPDoer
	timeout time.Duration
}

// probe verifies connectivity, version, capabilities, and nodes using the current identity.
func (p *kubeProber) probe(ctx context.Context, in probeInput, now time.Time) probeResult {
	result := probeResult{
		Capabilities: map[string]CapabilityCheck{},
		Connectivity: Connectivity{State: "unknown"},
	}
	base := strings.TrimRight(strings.TrimSpace(in.APIServer), "/")
	if base == "" {
		result.Failure = &Failure{Stage: "connect", Code: "connect_failed", Message: "缺少集群 API 地址", Category: "connect_failed", At: now}
		result.Connectivity = Connectivity{State: "unreachable", Category: "connect_failed", Detail: "缺少集群 API 地址", CheckedAt: &now}
		return result
	}
	client, err := p.clientFor(in.CACertPEM)
	if err != nil {
		result.Failure = &Failure{Stage: "connect", Code: "connect_failed", Message: "集群 CA 证书无法解析", Category: "connect_failed", At: now}
		result.Connectivity = Connectivity{State: "unreachable", Category: "connect_failed", Detail: "集群 CA 证书无法解析", CheckedAt: &now}
		return result
	}

	var version kubeVersionResponse
	status, err := p.getJSON(ctx, client, base+"/version", in.Token, &version)
	if err != nil {
		code, message := classifyConnectError(err, base)
		result.Connectivity = Connectivity{State: "unreachable", Category: "connect_failed", Detail: message, CheckedAt: &now}
		result.Failure = &Failure{Stage: "connect", Code: code, Message: message, Category: "connect_failed", At: now}
		return result
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		result.Connectivity = Connectivity{State: "unreachable", Category: "auth_failed", HTTPStatus: status, Detail: "集群身份校验未通过", CheckedAt: &now}
		result.Failure = &Failure{Stage: "identity", Code: "auth_failed", Message: "集群身份校验未通过", Category: "auth_failed", At: now}
		return result
	}
	if status < 200 || status >= 300 {
		result.Connectivity = Connectivity{State: "reachable", Category: "cluster_fault", HTTPStatus: status, Detail: "集群 API 返回异常状态", CheckedAt: &now}
		result.Failure = &Failure{Stage: "identity", Code: "cluster_fault", Message: fmt.Sprintf("集群 API 返回 %d", status), Category: "cluster_fault", At: now}
		return result
	}
	result.Version = strings.TrimSpace(version.GitVersion)
	result.Minor = parseMinor(result.Version)
	result.Distribution = distributionOf(result.Version)
	result.Connectivity = Connectivity{State: "reachable", HTTPStatus: status, CheckedAt: &now}

	if result.Minor == 0 {
		result.Failure = &Failure{Stage: "version", Code: "version_unsupported", Message: "无法识别集群版本", Category: "version_unsupported", At: now}
		return result
	}
	if result.Minor < in.MinMinor || result.Minor > in.MaxMinor {
		message := fmt.Sprintf("集群版本 %s 不在支持范围 1.%d–1.%d", result.Version, in.MinMinor, in.MaxMinor)
		result.Failure = &Failure{Stage: "version", Code: "version_unsupported", Message: message, Category: "version_unsupported", At: now}
		result.Connectivity.Category = "version_unsupported"
		result.Connectivity.Detail = message
		return result
	}

	// Control-plane health check via /readyz.
	readyStatus, readyErr := p.getStatus(ctx, client, base+"/readyz", in.Token)
	switch {
	case readyErr != nil:
		result.Connectivity.Category = "health_unknown"
		result.Connectivity.Detail = "控制面健康端点不可达，健康状态未知"
		result.Degraded = true
	case readyStatus == http.StatusUnauthorized || readyStatus == http.StatusForbidden:
		result.Connectivity.Category = "health_unknown"
		result.Connectivity.Detail = "控制面健康端点需授权，健康状态未知"
		result.Degraded = true
	case readyStatus < 200 || readyStatus >= 300:
		result.Connectivity.Category = "cluster_fault"
		result.Connectivity.Detail = fmt.Sprintf("控制面健康检查返回 %d", readyStatus)
		result.Degraded = true
	}

	// Verify capabilities with SelfSubjectAccessReview.
	missing := make([]string, 0)
	unknown := make([]string, 0)
	for _, request := range requiredCapabilities {
		required := request.Required || (request.CreatedOnly && in.Created)
		check := p.checkCapabilityForInput(ctx, client, base, in, request, required, now)
		result.Capabilities[request.Name] = check
		switch check.State {
		case "denied":
			if required {
				missing = append(missing, request.Name)
			}
		case "unknown":
			if required {
				unknown = append(unknown, request.Name)
			}
		}
	}
	if len(missing) > 0 || len(unknown) > 0 {
		detail := "集群缺少必需能力：" + strings.Join(append(missing, unknown...), ", ")
		if len(unknown) > 0 && len(missing) == 0 {
			detail = "无法确认集群能力：" + strings.Join(unknown, ", ")
		}
		result.Failure = &Failure{Stage: "capabilities", Code: "capability_missing", Message: detail, Category: "capability_missing", At: now}
		result.Connectivity.Category = "capability_missing"
		result.Connectivity.Detail = detail
		return result
	}

	nodes, nodesErr := p.listNodes(ctx, client, base, in.Token)
	if nodesErr != nil {
		result.Failure = &Failure{Stage: "nodes", Code: "cluster_fault", Message: "读取节点列表失败", Category: "cluster_fault", At: now}
		result.Connectivity.Category = "cluster_fault"
		result.Connectivity.Detail = "读取节点列表失败"
		return result
	}
	result.Nodes = nodes
	if len(nodes) == 0 {
		result.Failure = &Failure{Stage: "nodes", Code: "cluster_fault", Message: "集群没有任何节点", Category: "cluster_fault", At: now}
		result.Connectivity.Category = "cluster_fault"
		result.Connectivity.Detail = "集群没有任何节点"
		return result
	}
	readyNodes := 0
	for _, node := range nodes {
		if node.Ready {
			readyNodes++
		}
	}
	if readyNodes < len(nodes) {
		result.Degraded = true
		result.Connectivity.Category = "cluster_fault"
		if readyNodes == 0 {
			result.Connectivity.Detail = "没有就绪节点"
		} else {
			result.Connectivity.Detail = fmt.Sprintf("部分节点未就绪（%d/%d）", readyNodes, len(nodes))
		}
	}
	return result
}

// classifyConnectError categorizes TLS and network connection failures into stable error codes.
func classifyConnectError(err error, endpoint string) (string, string) {
	var hostnameError x509.HostnameError
	var unknownAuthority x509.UnknownAuthorityError
	var invalidCertificate x509.CertificateInvalidError
	switch {
	case errors.As(err, &hostnameError):
		return "tls_san_mismatch", "集群证书不包含该地址（" + endpoint +
			"）：TLS 主题名（SAN）不匹配，控制端无法安全连接"
	case errors.As(err, &unknownAuthority):
		return "tls_ca_mismatch", "集群证书不由记录的 CA 签发（" + endpoint + "）：CA 不匹配"
	case errors.As(err, &invalidCertificate):
		return "tls_invalid", "集群证书无效（" + endpoint + "）：" + invalidCertificate.Error()
	}
	detail := strings.TrimSpace(err.Error())
	if len(detail) > 240 {
		detail = detail[:240] + "…"
	}
	if detail == "" {
		detail = "没有更多错误信息"
	}
	return "connect_failed", "无法连接集群 API（" + endpoint + "）：" + detail
}
