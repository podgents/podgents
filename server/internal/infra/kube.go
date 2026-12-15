package infra

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// CapabilityCheck is a single result of cluster capability verification. state values:
//   - granted: verified with the current identity
//   - denied: explicitly rejected by the cluster; cannot be managed
//   - unknown: cannot be verified (API unavailable/insufficient permission); must not be treated as granted
type CapabilityCheck struct {
	Name      string     `json:"name"`
	Required  bool       `json:"required"`
	State     string     `json:"state"`
	Detail    string     `json:"detail,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

// Connectivity describes whether the platform can connect and authenticate to the cluster,
// separately from cluster health: state=reachable with category=cluster_fault means the
// connection works but the cluster itself is faulty.
type Connectivity struct {
	State      string     `json:"state"`
	Category   string     `json:"category,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	HTTPStatus int        `json:"http_status,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
}

// NodeObservation is a node fact observed from the cluster API; it does not mean the platform machine's Daemon is online.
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

// capabilityRequest is the verification of one product capability: a capability may map to
// multiple real call sites (e.g. terminating a target deletes Deployment, Service and Secret);
// a denial on any one of them counts as missing.
type capabilityRequest struct {
	Name     string
	Checks   []capabilityCheck
	Required bool
	// CreatedOnly means the capability is required only on platform-created clusters: the
	// platform writes the template itself, so a missing one means install/upgrade did not
	// converge. Credentials on managed clusters are user-managed; report missing ones as-is,
	// but do not treat "an existing cluster lacks an optional permission" as unmanageable.
	CreatedOnly bool
}

// requiredCapabilities is the minimal set of capabilities for onboarding, node lifecycle,
// instance observation and termination. Each entry maps to a real call site: logs read
// pods/log, sampling reads metrics.k8s.io, node removal deletes nodes, terminating a target
// deletes the workload, services and secret, and topology features write StatefulSets,
// NetworkPolicies, PodDisruptionBudgets and HorizontalPodAutoscalers.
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
	// Created means a platform-created cluster is being probed: its control-plane identity is
	// written by the platform, so a missing CreatedOnly capability means the cluster is not
	// working, not a user credential limitation.
	Created bool
}

type probeResult struct {
	Connectivity Connectivity
	Version      string
	Minor        int
	Distribution string
	Capabilities map[string]CapabilityCheck
	Nodes        []NodeObservation
	// Failure is nil when connectivity, auth, version and required capabilities all pass; the cluster can be managed.
	Failure *Failure
	// Degraded means reachable and manageable, but the control plane or nodes have a real fault (not a connectivity issue).
	Degraded bool
}

type kubeProber struct {
	client  HTTPDoer
	timeout time.Duration
}

// probe verifies connectivity, version, capabilities and nodes using the current identity.
// Any failure is classified into a stable category: connect_failed (network/certificate),
// auth_failed (identity), version_unsupported, capability_missing, cluster_fault (reachable
// but the cluster itself is faulty).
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
		// Connection failures still need an actionable stable reason: certificate SAN/CA
		// mismatch and an unreachable network are distinct problems.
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

	// Control-plane health: a non-2xx /readyz means the cluster itself is faulty, not a connection failure.
	readyStatus, readyErr := p.getStatus(ctx, client, base+"/readyz", in.Token)
	switch {
	case readyErr != nil:
		// Health endpoint unreachable but /version works: treat as unknown, not healthy.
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

	// Capability check: submit a real SelfSubjectAccessReview with the current identity instead of inferring from the version.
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

// classifyConnectError splits connection failures into stable reasons: TLS SAN mismatch, CA
// mismatch, invalid certificate, network unreachable. It keeps the real error for the UI and
// retries instead of asserting environment-specific fixes.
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

func (p *kubeProber) checkCapabilityForInput(ctx context.Context, client HTTPDoer, base string, in probeInput,
	request capabilityRequest, required bool, now time.Time) CapabilityCheck {
	token := in.Token
	if request.Name == "pod_exec" && in.Created {
		// Created clusters isolate pods/exec on podgents-shell rather than podgents-controlplane.
		execToken, detail := p.requestShellToken(ctx, client, base, in.Token)
		if execToken == "" {
			checkedAt := now
			return CapabilityCheck{Name: request.Name, Required: required, State: "denied", Detail: detail, CheckedAt: &checkedAt}
		}
		token = execToken
	}
	return p.checkCapability(ctx, client, base, token, request, required, now)
}

func (p *kubeProber) requestShellToken(ctx context.Context, client HTTPDoer, base, token string) (string, string) {
	payload, _ := json.Marshal(map[string]any{
		"apiVersion": "authentication.k8s.io/v1",
		"kind":       "TokenRequest",
		"spec":       map[string]any{"expirationSeconds": shellTokenTTLSeconds},
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+shellServiceAccountPath, bytes.NewReader(payload))
	if err != nil {
		return "", "构造 podgents-shell 凭据请求失败"
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return "", "请求 podgents-shell 凭据失败"
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return "", fmt.Sprintf("签发 podgents-shell 凭据失败（%d）", response.StatusCode)
	}
	var decoded struct {
		Status struct {
			Token string `json:"token"`
		} `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&decoded); err != nil || strings.TrimSpace(decoded.Status.Token) == "" {
		return "", "podgents-shell 凭据响应无效"
	}
	return strings.TrimSpace(decoded.Status.Token), ""
}

func (p *kubeProber) checkCapability(ctx context.Context, client HTTPDoer, base, token string,
	request capabilityRequest, required bool, now time.Time) CapabilityCheck {
	checkedAt := now
	check := CapabilityCheck{Name: request.Name, Required: required, State: "granted", CheckedAt: &checkedAt}
	denied := make([]string, 0, len(request.Checks))
	unknown := make([]string, 0, len(request.Checks))
	allowedReasons := make([]string, 0, len(request.Checks))
	for _, attributes := range request.Checks {
		state, detail := p.checkAccess(ctx, client, base, token, attributes)
		switch state {
		case "denied":
			denied = append(denied, describeCheck(attributes)+"："+detail)
		case "unknown":
			unknown = append(unknown, describeCheck(attributes)+"："+detail)
		default:
			allowedReasons = append(allowedReasons, detail)
		}
	}
	switch {
	case len(denied) > 0:
		check.State = "denied"
		check.Detail = strings.Join(denied, "；")
	case len(unknown) > 0:
		check.State = "unknown"
		check.Detail = strings.Join(unknown, "；")
	case len(allowedReasons) > 0:
		check.Detail = allowedReasons[0]
	}
	return check
}

// describeCheck renders a human-readable permission description (apps/deployments, pods/log, etc.).
func describeCheck(attributes capabilityCheck) string {
	resource := attributes.Resource
	if attributes.Group != "" {
		resource = attributes.Group + "/" + resource
	}
	if attributes.Subresource != "" {
		resource += "/" + attributes.Subresource
	}
	return attributes.Verb + " " + resource
}

// checkAccess tests one permission with SelfSubjectAccessReview; returns granted/denied/unknown.
func (p *kubeProber) checkAccess(ctx context.Context, client HTTPDoer, base, token string,
	attributes capabilityCheck) (string, string) {
	body := map[string]any{
		"apiVersion": "authorization.k8s.io/v1",
		"kind":       "SelfSubjectAccessReview",
		"spec": map[string]any{
			"resourceAttributes": map[string]any{
				"group":       attributes.Group,
				"resource":    attributes.Resource,
				"subresource": attributes.Subresource,
				"verb":        attributes.Verb,
			},
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "unknown", "请求编码失败"
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", bytes.NewReader(payload))
	if err != nil {
		return "unknown", "请求构造失败"
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	if token != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(httpRequest)
	if err != nil {
		return "unknown", "能力检查请求失败"
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return "unknown", "集群未提供可用的权限检查接口"
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "unknown", fmt.Sprintf("权限检查返回 %d", response.StatusCode)
	}
	var decoded ssarResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&decoded); err != nil {
		return "unknown", "权限检查响应无法解析"
	}
	if decoded.Status.Allowed {
		return "granted", decoded.Status.Reason
	}
	detail := decoded.Status.Reason
	if detail == "" {
		detail = "当前身份没有该操作权限"
	}
	return "denied", detail
}

func (p *kubeProber) listNodes(ctx context.Context, client HTTPDoer, base, token string) ([]NodeObservation, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/nodes", nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("nodes status %d", response.StatusCode)
	}
	var decoded kubeNodeList
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	nodes := make([]NodeObservation, 0, len(decoded.Items))
	for _, item := range decoded.Items {
		node := NodeObservation{
			Name:           item.Metadata.Name,
			Role:           "worker",
			Schedulable:    true,
			KubeletVersion: item.Status.NodeInfo.KubeletVersion,
			CPUMillicores:  parseCPU(item.Status.Capacity["cpu"]),
			MemoryBytes:    parseMemory(item.Status.Capacity["memory"]),
		}
		if _, ok := item.Metadata.Labels["node-role.kubernetes.io/control-plane"]; ok {
			node.Role = "control_plane"
		} else if _, ok := item.Metadata.Labels["node-role.kubernetes.io/master"]; ok {
			node.Role = "control_plane"
		}
		for _, condition := range item.Status.Conditions {
			if condition.Type == "Ready" {
				node.Ready = condition.Status == "True"
			}
		}
		if item.Spec.Unschedulable {
			node.Schedulable = false
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

func (p *kubeProber) getJSON(ctx context.Context, client HTTPDoer, url, token string, out any) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return response.StatusCode, nil
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return response.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out); err != nil {
		return response.StatusCode, err
	}
	return response.StatusCode, nil
}

func (p *kubeProber) getStatus(ctx context.Context, client HTTPDoer, url, token string) (int, error) {
	return p.getJSON(ctx, client, url, token, nil)
}

// clientFor builds a client trusting only the given CA when one is provided, otherwise reuses
// the instance client. It sets a whole-request Timeout and is only for probes and one-shot
// requests, not streaming reads.
func (p *kubeProber) clientFor(caPEM string) (HTTPDoer, error) {
	if strings.TrimSpace(caPEM) == "" {
		return p.client, nil
	}
	transport, err := p.transportFor(caPEM)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: transport, Timeout: p.timeout}, nil
}

// transportFor clones the instance transport and tightens the trust chain to the CA (non-streaming path).
func (p *kubeProber) transportFor(caPEM string) (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if base, ok := p.client.(*http.Client); ok {
		if existing, ok := base.Transport.(*http.Transport); ok {
			transport = existing.Clone()
		}
	}
	if strings.TrimSpace(caPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, errors.New("invalid CA PEM")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return transport, nil
}

// streamClientFor builds a client dedicated to streaming reads: connect/handshake/response
// header waits stay bounded, but there is no whole-request Timeout -- http.Client.Timeout
// includes reading the body, which would cut log following off. Body reads are controlled by
// the caller's ctx.
//
// A custom HTTPDoer that is not *http.Client (test double) is returned as-is without changing
// its behavior; a custom RoundTripper is also preserved rather than replaced with different
// transport semantics.
func (p *kubeProber) streamClientFor(caPEM string) (HTTPDoer, error) {
	base, ok := p.client.(*http.Client)
	if !ok {
		return p.client, nil
	}
	var roundTripper http.RoundTripper
	switch existing := base.Transport.(type) {
	case *http.Transport:
		roundTripper = existing.Clone()
	case nil:
		roundTripper = http.DefaultTransport.(*http.Transport).Clone()
	default:
		roundTripper = existing
	}
	if transport, ok := roundTripper.(*http.Transport); ok {
		if err := p.applyStreamTransport(transport, caPEM); err != nil {
			return nil, err
		}
	}
	return &http.Client{
		Transport:     roundTripper,
		CheckRedirect: base.CheckRedirect,
		Jar:           base.Jar,
		// Timeout is intentionally 0: no whole-request deadline for streaming response bodies.
	}, nil
}

// applyStreamTransport tightens the trust chain and bounds the response-header wait: without a
// whole-request Timeout, reads hang forever if the API server never sends headers after the
// handshake.
func (p *kubeProber) applyStreamTransport(transport *http.Transport, caPEM string) error {
	if strings.TrimSpace(caPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return errors.New("invalid CA PEM")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	if transport.ResponseHeaderTimeout <= 0 {
		transport.ResponseHeaderTimeout = p.timeout
	}
	return nil
}

type kubeVersionResponse struct {
	GitVersion string `json:"gitVersion"`
}

type kubeNodeList struct {
	Items []struct {
		Metadata struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
		Spec struct {
			Unschedulable bool `json:"unschedulable"`
		} `json:"spec"`
		Status struct {
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
			} `json:"conditions"`
			Capacity map[string]string `json:"capacity"`
			NodeInfo struct {
				KubeletVersion string `json:"kubeletVersion"`
			} `json:"nodeInfo"`
		} `json:"status"`
	} `json:"items"`
}

type ssarResponse struct {
	Status struct {
		Allowed bool   `json:"allowed"`
		Reason  string `json:"reason"`
	} `json:"status"`
}

func parseMinor(version string) int {
	trimmed := strings.TrimPrefix(strings.TrimSpace(version), "v")
	parts := strings.SplitN(trimmed, ".", 3)
	if len(parts) < 2 {
		return 0
	}
	minor, err := strconv.Atoi(strings.TrimFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	if err != nil {
		return 0
	}
	return minor
}

func distributionOf(version string) string {
	lower := strings.ToLower(version)
	switch {
	case strings.Contains(lower, "+k3s"):
		return "k3s"
	case strings.Contains(lower, "+rke2"):
		return "rke2"
	case strings.Contains(lower, "+eks"):
		return "eks"
	case strings.Contains(lower, "+gke"):
		return "gke"
	case strings.Contains(lower, "+aks"):
		return "aks"
	case strings.Contains(lower, "-eks"):
		return "eks"
	default:
		return "kubernetes"
	}
}

// parseCPU converts a Kubernetes CPU quantity to millicores.
func parseCPU(value string) int {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0
	}
	if strings.HasSuffix(trimmed, "m") {
		if millis, err := strconv.Atoi(strings.TrimSuffix(trimmed, "m")); err == nil {
			return millis
		}
		return 0
	}
	cores, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return 0
	}
	return int(cores * 1000)
}

// parseMemory converts a Kubernetes memory quantity to bytes, supporting binary/decimal suffixes and scientific notation.
func parseMemory(value string) int64 {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0
	}
	multipliers := []struct {
		suffix string
		factor float64
	}{
		{"Ki", 1024},
		{"Mi", 1024 * 1024},
		{"Gi", 1024 * 1024 * 1024},
		{"Ti", 1024 * 1024 * 1024 * 1024},
		{"Pi", 1024 * 1024 * 1024 * 1024 * 1024},
		{"Ei", 1024 * 1024 * 1024 * 1024 * 1024 * 1024},
		{"k", 1e3}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"P", 1e15}, {"E", 1e18},
	}
	for _, item := range multipliers {
		if strings.HasSuffix(trimmed, item.suffix) {
			number, err := strconv.ParseFloat(strings.TrimSuffix(trimmed, item.suffix), 64)
			if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
				return 0
			}
			scaled := number * item.factor
			if scaled >= float64(math.MaxInt64) {
				return math.MaxInt64
			}
			return int64(scaled)
		}
	}
	if bytes, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if bytes < 0 {
			return 0
		}
		return bytes
	}
	if number, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) && number >= 0 {
		if number >= float64(math.MaxInt64) {
			return math.MaxInt64
		}
		return int64(number)
	}
	return 0
}
