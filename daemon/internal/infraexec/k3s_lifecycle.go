package infraexec

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

func isKubeNotFound(stderr string) bool {
	return strings.Contains(stderr, "NotFound") || strings.Contains(stderr, "not found")
}

func isKubeForbidden(stderr string) bool {
	return strings.Contains(stderr, "Forbidden") || strings.Contains(stderr, "forbidden")
}

func isKubeUnauthorized(stderr string) bool {
	return strings.Contains(stderr, "Unauthorized") || strings.Contains(stderr, "unauthorized")
}

// parseEndpoint parses an explicit control plane address: host, host:port, or
// https://host[:port]. Empty means the installing machine supplies candidate addresses.
func parseEndpoint(raw string) (host string, endpoint string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", nil
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "https://" + trimmed
	}
	parsed, parseErr := url.Parse(trimmed)
	if parseErr != nil || parsed.Host == "" {
		return "", "", errors.New("地址无法解析，应为 host 或 host:port")
	}
	if parsed.User != nil {
		return "", "", errors.New("地址不能包含凭据")
	}
	if parsed.Scheme != "https" {
		return "", "", errors.New("控制面地址必须使用 https")
	}
	host = parsed.Hostname()
	if host == "" {
		return "", "", errors.New("地址缺少主机名")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", "", errors.New("控制面地址不能带路径")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "", errors.New("控制面地址不能带查询参数")
	}
	port := parsed.Port()
	if port == "" {
		port = defaultAPIServerPort
	}
	return host, "https://" + net.JoinHostPort(host, port), nil
}

// tlsSANs returns the candidate subject names for the API certificate: all non-loopback
// local IPv4 addresses (up to maxTLSSANs) plus the explicit address. Covering every
// candidate lets the control plane pass TLS validation using any reachable address.
func tlsSANs(facts SystemFacts, explicitHost string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(facts.IPv4Addresses)+1)
	appendSAN := func(value string) {
		if value == "" || seen[value] || len(out) >= maxTLSSANs {
			return
		}
		seen[value] = true
		out = append(out, value)
	}
	appendSAN(explicitHost)
	for _, ip := range facts.IPv4Addresses {
		appendSAN(ip)
	}
	if len(out) == 0 || (facts.PrimaryIP != "" && facts.PrimaryIP != explicitHost) {
		appendSAN(facts.PrimaryIP)
	}
	return out
}

// apiServerCandidates returns the control plane addresses to try: the explicit address if
// given, otherwise addresses derived from local IPs in order.
func apiServerCandidates(facts SystemFacts, explicit string, stage string) ([]string, string, *Failure) {
	_, explicitEndpoint, err := parseEndpoint(explicit)
	if err != nil {
		return nil, "", &Failure{Stage: stage, Code: "api_server_invalid", Message: "控制面地址无效：" + err.Error()}
	}
	if explicitEndpoint != "" {
		return []string{explicitEndpoint}, "explicit", nil
	}
	addresses := facts.IPv4Addresses
	if len(addresses) == 0 && facts.PrimaryIP != "" {
		addresses = []string{facts.PrimaryIP}
	}
	candidates := make([]string, 0, len(addresses))
	for _, ip := range addresses {
		candidates = append(candidates, "https://"+net.JoinHostPort(ip, defaultAPIServerPort))
	}
	if len(candidates) == 0 {
		return nil, "", &Failure{Stage: stage, Code: "api_server_unknown",
			Message: "无法确定控制面的可达地址（本机没有非回环 IPv4 地址，也没有显式指定）"}
	}
	return candidates, "auto", nil
}

// applyControlPlaneRBAC re-applies the control plane identity manifest to an existing
// platform-created cluster.
//
// The permission manifest evolves with Daemon versions and existing clusters do not
// auto-upgrade: this step is issued explicitly by the control plane and is idempotent
// (kubectl apply). It only adds/corrects the platform's own ServiceAccount, ClusterRole,
// and binding, leaves other identities alone, and never exceeds the manifest. Machines
// without an install marker are refused so the platform identity is not written into
// user-managed clusters.
func (e *stepExecutor) applyControlPlaneRBAC(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	clusterID := stringParam(step.Params, "cluster_id")
	if clusterID == "" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "cluster_id_missing", Message: "步骤缺少集群标识"}
	}
	marker, ok := e.findServerMarker(clusterID)
	if !ok {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "not_installed_by_platform",
			Message: "本机没有该集群的控制面安装标记；不会向非平台安装的集群写入控制端身份"}
	}
	progress(step.Name, "应用控制端最小权限清单", map[string]any{"rbac_version": rbacManifestVersion})
	result, err := e.kubectlFor(ctx, marker.Distribution, rbacManifest, "apply", "-f", "-")
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "rbac_apply_failed",
			Message: "应用控制端身份清单失败：" + firstLines(result.Stderr, 400)}
	}
	outcome := StepOutcome{Result: map[string]any{
		"applied": true, "rbac_version": rbacManifestVersion,
		"detail": firstLines(result.Stdout, 400),
	}}
	if boolParam(step.Params, "rotate_token") {
		progress(step.Name, "续期控制端服务账号凭据", nil)
		tokenResult, tokenErr := e.kubectlFor(ctx, marker.Distribution, "", "-n", "kube-system", "create", "token",
			controlPlaneServiceAccount, "--duration=8760h")
		if tokenErr != nil {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "control_plane_token_failed",
				Message: "续期控制端凭据失败：" + firstLines(tokenResult.Stderr, 400)}
		}
		kubeToken := strings.TrimSpace(tokenResult.Stdout)
		if kubeToken == "" {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "control_plane_token_failed",
				Message: "续期控制端凭据为空"}
		}
		now := time.Now().UTC()
		if e.opts.Now != nil {
			now = e.opts.Now().UTC()
		}
		outcome.Result["kube_token_configured"] = true
		outcome.Result["kube_token_expires_at"] = now.Add(8760 * time.Hour).Format(time.RFC3339)
		outcome.Secrets = map[string]string{"kube_token": kubeToken}
		caPath := k3sServerCA
		if marker.Distribution == distroRKE2 {
			caPath = rke2ServerCA
		}
		if caPayload, caErr := e.opts.FS.ReadFile(caPath); caErr == nil && strings.TrimSpace(string(caPayload)) != "" {
			outcome.Result["ca_cert_pem"] = strings.TrimSpace(string(caPayload))
		}
	}
	return outcome, nil
}

// verifyCluster reads node readiness from the cluster API.
func (e *stepExecutor) verifyCluster(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	progress(step.Name, "读取节点就绪状态", nil)
	result, err := e.kubectlFor(ctx, e.stepDistribution(step), "", "get", "nodes", "-o", "json")
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "cluster_query_failed",
			Message: "读取节点失败：" + firstLines(result.Stderr, 400)}
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Status struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &list); err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "cluster_query_failed",
			Message: "节点列表无法解析：" + err.Error()}
	}
	nodes := make([]any, 0, len(list.Items))
	ready := 0
	for _, item := range list.Items {
		isReady := false
		for _, condition := range item.Status.Conditions {
			if condition.Type == "Ready" && condition.Status == "True" {
				isReady = true
			}
		}
		if isReady {
			ready++
		}
		nodes = append(nodes, map[string]any{"name": item.Metadata.Name, "ready": isReady})
	}
	return StepOutcome{Result: map[string]any{
		"nodes": nodes, "node_count": len(nodes), "ready_count": ready,
	}}, nil
}

// destroyCluster uninstalls platform-installed components. It refuses to run without an
// install marker so user clusters are never deleted by mistake.
func (e *stepExecutor) destroyCluster(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	clusterID := stringParam(step.Params, "cluster_id")
	if clusterID == "" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "cluster_id_missing", Message: "步骤缺少集群标识"}
	}
	role := ""
	version := ""
	distribution := distroK3s
	if marker, ok := e.readMarker(clusterID, "server"); ok {
		role, version, distribution = "server", marker.Version, marker.Distribution
	} else if marker, ok := e.readMarker(clusterID, "agent"); ok {
		role, version, distribution = "agent", marker.Version, marker.Distribution
	}
	if role == "" {
		// Partially failed installs may leave nodes that never finished setup and have no Kubernetes binaries on disk.
		if boolParam(step.Params, "allow_uninstalled") && !e.hasExistingComponents() {
			_ = e.opts.FS.Remove(rke2ConfigPath)
			_ = e.opts.FS.Remove(sharedIngressManifestPath(distroRKE2))
			_ = e.opts.FS.Remove(sharedIngressManifestPath(distroK3s))
			return StepOutcome{Result: map[string]any{
				"uninstalled": false, "not_installed": true, "uninstall_script_ran": false,
				"node_name": stringParam(step.Params, "node_name"),
			}}, nil
		}
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "not_managed_by_platform",
			Message: "本机没有该集群的安装标记；平台只卸载自己安装的组件"}
	}
	if distribution == "" {
		distribution = normalizeDistribution(stringParam(step.Params, "distribution"))
	}
	uninstall := k3sUninstall
	binPath := k3sBinary
	kubePath := k3sKubeconfig
	leftovers := k3sLeftovers
	if distribution == distroRKE2 {
		// RKE2 ships a single /usr/local/bin/rke2-uninstall.sh script for both server and agent nodes.
		uninstall = rke2Uninstall
		binPath = rke2Binary
		kubePath = rke2Kubeconfig
		leftovers = rke2Leftovers
	} else if role == "agent" {
		uninstall = k3sAgentUninstall
	}
	progress(step.Name, "卸载集群组件", map[string]any{"role": role, "version": version, "distribution": distribution})
	// Idempotent: if a previous uninstall already removed the components (e.g. retrying
	// after cleanup failed), there is no script to run; continue with leftover and marker
	// cleanup instead of getting stuck on "uninstall script not found".
	uninstalled := false
	if !e.opts.FS.Exists(uninstall) {
		if e.opts.FS.Exists(binPath) || e.opts.FS.Exists(kubePath) {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "uninstall_script_missing",
				Message: "找不到卸载脚本 " + uninstall + "，但组件仍在；请人工确认机器状态后重试"}
		}
		progress(step.Name, "组件已卸载，跳过卸载脚本", map[string]any{"role": role})
	} else {
		result, err := e.opts.Runner.Run(ctx, Command{
			Name: uninstall, Timeout: e.opts.CommandTimeout,
		})
		if err != nil {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "uninstall_failed",
				Message: "卸载失败：" + firstLines(result.Stderr, 400)}
		}
		uninstalled = true
	}
	// The official uninstall script leaves directories such as /var/lib/kubelet; if
	// they are not removed, the same machine can never pass preflight ("existing Kubernetes
	// components") again, so destroy could not rebuild it through the product path.
	cleaned := make([]string, 0, len(leftovers))
	// After uninstall, tmpfs mounts for projected volumes often linger under the
	// kubelet directory; unmount them lazily before removal.
	unmounted, unmountFailures := unmountUnder("/var/lib/kubelet")
	for _, path := range leftovers {
		if !e.opts.FS.Exists(path) {
			continue
		}
		if err := removeAllWithRetry(e.opts.FS.RemoveAll, path); err != nil {
			detail := err.Error()
			if len(unmountFailures) > 0 {
				detail += "；残留挂载卸载失败：" + firstLines(strings.Join(unmountFailures, "；"), 300)
			}
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "cleanup_incomplete",
				Message: "组件已卸载，但残留目录清理失败（" + path + "）：" + detail}
		}
		cleaned = append(cleaned, path)
	}
	// Delete the install marker last: if leftover cleanup fails the marker remains, so a
	// retry can continue cleanup instead of being rejected as "not installed by the platform".
	if err := e.opts.FS.Remove(e.markerPath(clusterID, role)); err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "marker_cleanup_failed",
			Message: "卸载完成但无法清理安装标记：" + err.Error()}
	}
	return StepOutcome{Result: map[string]any{
		"uninstalled": true, "uninstall_script_ran": uninstalled, "role": role, "version": version,
		"node_name": stringParam(step.Params, "node_name"), "cleaned_paths": cleaned,
		"unmounted": unmounted,
	}}, nil
}

// firstLines keeps only the leading characters of output so step results do not carry the
// full command output.
func firstLines(output string, limit int) string {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return "命令没有输出"
	}
	if index := strings.IndexByte(trimmed, '\n'); index >= 0 {
		trimmed = trimmed[:index]
	}
	if len(trimmed) > limit {
		return trimmed[:limit] + "…"
	}
	return trimmed
}

// uninstallNode removes platform-installed node components when a single node is removed from a cluster.
func (e *stepExecutor) uninstallNode(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	params := map[string]any{}
	for key, value := range step.Params {
		params[key] = value
	}
	params["allow_uninstalled"] = true
	clone := *step
	clone.Params = params
	return e.destroyCluster(ctx, &clone, progress)
}
