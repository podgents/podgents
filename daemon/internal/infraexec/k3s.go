package infraexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// Self-hosted clusters support k3s and RKE2: install/uninstall scripts and built-in
// ingress controllers come from the selected distribution. Unlisted minor versions fail
// preflight instead of being half-installed.
const (
	k3sBinary         = "/usr/local/bin/k3s"
	k3sKubeconfig     = "/etc/rancher/k3s/k3s.yaml"
	k3sNodeToken      = "/var/lib/rancher/k3s/server/node-token"
	k3sServerCA       = "/var/lib/rancher/k3s/server/tls/server-ca.crt"
	k3sUninstall      = "/usr/local/bin/k3s-uninstall.sh"
	k3sAgentUninstall = "/usr/local/bin/k3s-agent-uninstall.sh"
	// controlPlaneServiceAccount is the restricted identity used by the control plane for ingress.
	controlPlaneServiceAccount = "podgents-controlplane"
	// defaultAPIServerPort is the default control plane API port.
	defaultAPIServerPort = "6443"
	// maxTLSSANs caps how many local addresses are written into the certificate so
	// certificates and arguments do not grow without bound on many-NIC hosts.
	maxTLSSANs = 8
	// ingressReadyWait bounds how long we wait for the built-in ingress controller to
	// become ready. A cold start must pull k3s component images, which can be slow.
	// Missing resources within the window are retried; the window stays bounded, and on
	// timeout we keep the last observation and allow a manual retry.
	ingressReadyWait = 15 * time.Minute
	// ingressHelmChartGrace is the confirmation window for "neither Deployment nor HelmChart exists":
	// past it the built-in ingress controller is treated as disabled on this k3s, not slow to pull.
	ingressHelmChartGrace = 30 * time.Second
	// rbacManifestVersion identifies the version of the control plane identity manifest.
	// Re-applying via apply_control_plane_rbac reports it so audit records show which
	// permission set was written.
	rbacManifestVersion = "2026-12-01.1"
)

// k3sLeftovers are directories the official uninstall script leaves behind that would
// make the next preflight report existing components. They are cleaned only when a
// platform install marker exists, so other clusters are never touched.
var k3sLeftovers = []string{"/var/lib/kubelet", "/etc/cni", "/opt/cni", "/var/lib/cni", "/etc/rancher/k3s"}

// rbacManifest is the minimal permission set used by the control plane, aligned item by
// item with requiredCapabilities in server/internal/infra/kube.go: namespaces, workloads,
// ingress, node lifecycle (including removal), pod eviction, instance logs, and
// metrics.k8s.io sampling. It also creates the exec identity used by pod terminals:
// that identity can create pods/exec, and the control plane can only mint tokens for it.
// Permissions are scoped to real call sites; no cluster-admin, wildcard resources, or unused verbs.
const rbacManifest = `apiVersion: v1
kind: ServiceAccount
metadata:
  name: podgents-controlplane
  namespace: kube-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: podgents-controlplane
rules:
  - apiGroups: [""]
    resources: ["namespaces"]
    verbs: ["get", "list", "create", "update", "patch", "delete"]
  - apiGroups: [""]
    resources: ["services", "endpoints", "secrets", "pods", "configmaps", "persistentvolumeclaims"]
    verbs: ["get", "list", "watch", "create", "update", "patch"]
  - apiGroups: [""]
    resources: ["events"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["pods/eviction"]
    verbs: ["create"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
  - apiGroups: [""]
    resources: ["serviceaccounts/token"]
    resourceNames: ["podgents-shell"]
    verbs: ["create"]
  - apiGroups: [""]
    resources: ["nodes"]
    verbs: ["get", "list", "patch", "delete"]
  - apiGroups: [""]
    resources: ["nodes"]
    verbs: ["update"]
  - apiGroups: ["metrics.k8s.io"]
    resources: ["pods", "nodes"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["services", "secrets"]
    verbs: ["delete"]
  - apiGroups: [""]
    resources: ["pods", "configmaps", "persistentvolumeclaims"]
    verbs: ["delete"]
  - apiGroups: ["apps"]
    resources: ["deployments", "statefulsets", "daemonsets", "replicasets"]
    verbs: ["get", "list", "watch", "create", "update", "patch"]
  - apiGroups: ["apps"]
    resources: ["deployments"]
    verbs: ["delete"]
  - apiGroups: ["apps"]
    resources: ["statefulsets", "daemonsets"]
    verbs: ["delete"]
  - apiGroups: ["batch"]
    resources: ["jobs", "cronjobs"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: ["networking.k8s.io"]
    resources: ["ingresses"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: ["networking.k8s.io"]
    resources: ["networkpolicies"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: ["policy"]
    resources: ["poddisruptionbudgets"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: ["autoscaling"]
    resources: ["horizontalpodautoscalers"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: podgents-controlplane
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: podgents-controlplane
subjects:
  - kind: ServiceAccount
    name: podgents-controlplane
    namespace: kube-system
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: podgents-shell
  namespace: kube-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: podgents-shell
rules:
  - apiGroups: [""]
    resources: ["pods/exec"]
    verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: podgents-shell
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: podgents-shell
subjects:
  - kind: ServiceAccount
    name: podgents-shell
    namespace: kube-system
`

// installMarker records that this machine's components were installed by the platform;
// destroy only uninstalls marked components.
type installMarker struct {
	ClusterID    string `json:"cluster_id"`
	Distribution string `json:"distribution,omitempty"`
	Role         string `json:"role"`
	Version      string `json:"version"`
	InstalledAt  string `json:"installed_at"`
}

func (e *stepExecutor) markerPath(clusterID, role string) string {
	return filepath.Join(e.opts.DataDir, "infra", clusterID+"."+role+".json")
}

func (e *stepExecutor) writeMarker(clusterID, role, version string) error {
	return e.writeMarkerDistro(clusterID, distroK3s, role, version)
}

func (e *stepExecutor) writeMarkerDistro(clusterID, distribution, role, version string) error {
	marker := installMarker{
		ClusterID:    clusterID,
		Distribution: normalizeDistribution(distribution),
		Role:         role,
		Version:      version,
		InstalledAt:  e.opts.Now().Format(time.RFC3339),
	}
	payload, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	return e.opts.FS.WriteFile(e.markerPath(clusterID, role), payload, 0o600)
}

func (e *stepExecutor) readMarker(clusterID, role string) (installMarker, bool) {
	payload, err := e.opts.FS.ReadFile(e.markerPath(clusterID, role))
	if err != nil {
		return installMarker{}, false
	}
	var marker installMarker
	if err := json.Unmarshal(payload, &marker); err != nil {
		return installMarker{}, false
	}
	if marker.Distribution == "" {
		marker.Distribution = distroK3s
	}
	return marker, true
}

// downloadInstaller fetches and persists the install script for a distribution. Script content is never logged.
func (e *stepExecutor) downloadInstaller(ctx context.Context, clusterID string) (string, error) {
	return e.downloadInstallerDistro(ctx, clusterID, distroK3s, "")
}

func (e *stepExecutor) downloadInstallerDistro(ctx context.Context, clusterID, distribution, mirror string) (string, error) {
	scriptURL := e.resolveInstallScriptURL(distribution, mirror)
	payload, err := e.opts.Downloader.Download(ctx, scriptURL)
	if err != nil {
		return "", err
	}
	if len(payload) < 512 {
		return "", errors.New("安装脚本内容异常（过短）")
	}
	path := e.scriptPath(clusterID, distribution)
	if err := e.opts.FS.WriteFile(path, payload, 0o700); err != nil {
		return "", err
	}
	return path, nil
}

// kubectl invokes the bundled kubectl on the control plane machine with an explicit
// KUBECONFIG, independent of the current user environment.
func (e *stepExecutor) kubectl(ctx context.Context, stdin string, args ...string) (CommandResult, error) {
	return e.kubectlFor(ctx, distroK3s, stdin, args...)
}

func (e *stepExecutor) kubectlFor(ctx context.Context, distribution, stdin string, args ...string) (CommandResult, error) {
	binary, prefix, kubeconfig := kubectlCommandFor(distribution)
	fullArgs := append(prefix, args...)
	return e.opts.Runner.Run(ctx, Command{
		Name:    binary,
		Args:    fullArgs,
		Env:     []string{"KUBECONFIG=" + kubeconfig},
		Stdin:   stdin,
		Timeout: e.opts.CommandTimeout,
	})
}

// installControlPlane installs the control plane. It refuses to run if components already
// exist and never overwrites or reinstalls.
func (e *stepExecutor) installControlPlane(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	clusterID := stringParam(step.Params, "cluster_id")
	if clusterID == "" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "cluster_id_missing", Message: "步骤缺少集群标识"}
	}
	if e.hasExistingComponents() {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "existing_kubernetes_component",
			Message: "本机已存在 Kubernetes 组件；平台不覆盖、不重装，请使用空机器或纳管已有集群"}
	}
	if _, ok := e.readMarker(clusterID, "server"); ok {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "already_installed",
			Message: "该集群已在本机安装过控制面；如需重装请先销毁"}
	}
	distribution := normalizeDistribution(stringParam(step.Params, "distribution"))
	if !isSupportedDistribution(distribution) {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "distribution_not_supported",
			Message: "本机执行器不支持集群发行版 " + distribution}
	}
	version, ok := resolveDistroVersion(distribution, stringParam(step.Params, "kubernetes_version"))
	if !ok {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "kubernetes_version_not_available",
			Message: fmt.Sprintf("本机执行器没有 %s 的 Kubernetes %s 固定发行版", distribution, stringParam(step.Params, "kubernetes_version"))}
	}
	facts, err := e.opts.Probe()
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "probe_failed", Message: "无法采集本机信息：" + err.Error()}
	}
	if facts.EffectiveUID != 0 {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "privilege_required",
			Message: "安装控制面需要 root 权限"}
	}
	mirror := strings.ToLower(stringParam(step.Params, "mirror"))
	progress(step.Name, "下载 "+distribution+" 安装脚本", map[string]any{"distribution": distribution, "version": version})
	script, err := e.downloadInstallerDistro(ctx, clusterID, distribution, mirror)
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "installer_download_failed",
			Message: "下载安装脚本失败：" + err.Error()}
	}
	explicitHost, _, err := parseEndpoint(stringParam(step.Params, "api_server"))
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "api_server_invalid",
			Message: "控制面地址无效：" + err.Error()}
	}
	sans := tlsSANs(facts, explicitHost)
	podCIDR := stringParam(step.Params, "pod_cidr")
	serviceCIDR := stringParam(step.Params, "service_cidr")
	ingressMode := strings.ToLower(stringParam(step.Params, "ingress_mode"))
	if ingressMode == "" {
		ingressMode = "exclusive"
	}
	httpPort, _ := intParam(step.Params, "ingress_http_port")
	if httpPort == 0 {
		httpPort = 30080
	}
	httpsPort, _ := intParam(step.Params, "ingress_https_port")
	if httpsPort == 0 {
		httpsPort = 30443
	}
	if ingressMode == "shared" {
		if err := e.writeSharedIngressManifest(distribution, httpPort, httpsPort); err != nil {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "config_write_failed",
				Message: "写入共享入口配置失败：" + err.Error()}
		}
	}
	cleanupInstallArtifacts := func() {
		if distribution == distroRKE2 {
			_ = e.opts.FS.Remove(rke2ConfigPath)
		}
		if ingressMode == "shared" {
			_ = e.opts.FS.Remove(sharedIngressManifestPath(distribution))
		}
		// Record a marker when binaries were already laid down so a subsequent cluster destroy can uninstall them.
		if e.hasExistingComponents() {
			_ = e.writeMarkerDistro(clusterID, distribution, "server", version)
		}
	}
	progress(step.Name, "执行控制面安装", map[string]any{"distribution": distribution, "version": version})
	if distribution == distroRKE2 {
		var disabled []string
		if ingressMode == "external" {
			disabled = append(disabled, "rke2-ingress-nginx")
		}
		config := buildRKE2Config(sans, podCIDR, serviceCIDR, "", "", disabled...)
		if err := e.opts.FS.WriteFile(rke2ConfigPath, []byte(config), 0o600); err != nil {
			cleanupInstallArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "config_write_failed",
				Message: "写入 RKE2 配置失败：" + err.Error()}
		}
		env := []string{"INSTALL_RKE2_VERSION=" + version, "INSTALL_RKE2_TYPE=server"}
		if mirror == "cn" {
			env = append(env, "INSTALL_RKE2_MIRROR=cn")
		}
		result, err := e.opts.Runner.Run(ctx, Command{
			Name: "sh", Args: []string{script}, Env: env, Timeout: e.opts.CommandTimeout,
		})
		if err != nil {
			cleanupInstallArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "install_failed",
				Message: "控制面安装失败：" + firstLines(result.Stderr, 400)}
		}
		svcResult, err := e.opts.Runner.Run(ctx, Command{
			Name: "systemctl", Args: []string{"enable", "--now", "rke2-server.service"}, Timeout: e.opts.CommandTimeout,
		})
		if err != nil {
			cleanupInstallArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "install_failed",
				Message: "启动 RKE2 控制面服务失败：" + firstLines(svcResult.Stderr, 400)}
		}
	} else {
		exec := "server"
		if boolParam(step.Params, "cluster_init") {
			exec += " --cluster-init"
		}
		switch ingressMode {
		case "shared":
			exec += " --disable servicelb"
		case "external":
			exec += " --disable traefik"
		}
		// The API certificate must cover every candidate address used by the control plane,
		// otherwise its connection fails certificate validation. On multi-NIC machines we
		// cannot tell locally which NIC the control plane will use, so all candidates go
		// into the SANs.
		for _, san := range sans {
			exec += " --tls-san " + san
		}
		if podCIDR != "" {
			exec += " --cluster-cidr " + podCIDR
		}
		if serviceCIDR != "" {
			exec += " --service-cidr " + serviceCIDR
		}
		env := []string{"INSTALL_K3S_VERSION=" + version, "INSTALL_K3S_EXEC=" + exec}
		if mirror == "cn" {
			env = append(env, "INSTALL_K3S_MIRROR=cn")
		}
		result, err := e.opts.Runner.Run(ctx, Command{
			Name: "sh", Args: []string{script}, Env: env, Timeout: e.opts.CommandTimeout,
		})
		if err != nil {
			cleanupInstallArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "install_failed",
				Message: "控制面安装失败：" + firstLines(result.Stderr, 400)}
		}
	}
	if err := e.writeMarkerDistro(clusterID, distribution, "server", version); err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "marker_write_failed",
			Message: "安装成功但无法记录安装标记：" + err.Error()}
	}
	return StepOutcome{Result: map[string]any{
		"installed": true, "distribution": distribution, "role": "control_plane", "version": version,
	}}, nil
}

// initCluster waits for the control plane to be ready and produces the join token and
// control plane credentials (write-only).
func (e *stepExecutor) initCluster(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	clusterID := stringParam(step.Params, "cluster_id")
	marker, ok := e.findServerMarker(clusterID)
	if !ok {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "not_installed_by_platform",
			Message: "本机没有该集群的控制面安装标记；不会对非平台安装的集群生成凭据"}
	}
	distribution := marker.Distribution
	progress(step.Name, "等待控制面就绪", nil)
	ready, err := waitFor(ctx, 60, e.opts.RetryInterval, func(ctx context.Context) (bool, error) {
		result, err := e.kubectlFor(ctx, distribution, "", "get", "--raw", "/readyz")
		return err == nil && strings.Contains(result.Stdout, "ok"), err
	})
	if err != nil || !ready {
		message := "控制面在等待窗口内没有就绪"
		if err != nil {
			message += "：" + err.Error()
		}
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "cluster_not_ready", Message: message}
	}
	tokenPath := k3sNodeToken
	caPath := k3sServerCA
	if distribution == distroRKE2 {
		tokenPath = rke2NodeToken
		caPath = rke2ServerCA
	}
	tokenPayload, err := e.opts.FS.ReadFile(tokenPath)
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "join_token_unreadable",
			Message: "无法读取加入令牌：" + err.Error()}
	}
	joinToken := strings.TrimSpace(string(tokenPayload))
	if joinToken == "" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "join_token_unreadable",
			Message: "加入令牌为空"}
	}
	caPayload, err := e.opts.FS.ReadFile(caPath)
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "ca_unreadable",
			Message: "无法读取集群 CA：" + err.Error()}
	}
	progress(step.Name, "创建控制端受限身份", nil)
	if result, err := e.kubectlFor(ctx, distribution, rbacManifest, "apply", "-f", "-"); err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "rbac_apply_failed",
			Message: "创建控制端身份失败：" + firstLines(result.Stderr, 400)}
	}
	tokenResult, err := e.kubectlFor(ctx, distribution, "", "-n", "kube-system", "create", "token",
		controlPlaneServiceAccount, "--duration=8760h")
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "control_plane_token_failed",
			Message: "生成控制端凭据失败：" + firstLines(tokenResult.Stderr, 400)}
	}
	kubeToken := strings.TrimSpace(tokenResult.Stdout)
	if kubeToken == "" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "control_plane_token_failed",
			Message: "控制端凭据为空"}
	}
	facts, err := e.opts.Probe()
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "probe_failed",
			Message: "无法采集本机信息：" + err.Error()}
	}
	candidates, source, failure := apiServerCandidates(facts, stringParam(step.Params, "api_server"), step.Name)
	if failure != nil {
		return StepOutcome{}, failure
	}
	return StepOutcome{
		Result: map[string]any{
			"api_server": candidates[0], "api_server_candidates": candidates, "api_server_source": source,
			"ca_cert_pem": strings.TrimSpace(string(caPayload)),
			"node_name":   facts.Hostname, "kubernetes_version": stringParam(step.Params, "kubernetes_version"),
			"distribution":          distribution,
			"rbac_version":          rbacManifestVersion,
			"join_token_configured": true, "kube_token_configured": true,
		},
		Secrets: map[string]string{"join_token": joinToken, "kube_token": kubeToken},
	}, nil
}

// joinNode joins this machine to an existing cluster as a worker or additional control_plane node.
// The join token is taken only from step params and is never persisted or echoed.
func (e *stepExecutor) joinNode(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	clusterID := stringParam(step.Params, "cluster_id")
	if e.hasExistingComponents() {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "existing_kubernetes_component",
			Message: "本机已存在 Kubernetes 组件；不覆盖、不重装"}
	}
	if _, ok := e.readMarker(clusterID, "agent"); ok {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "already_joined",
			Message: "该节点已在本机加入过；如需重新加入请先移出"}
	}
	if _, ok := e.readMarker(clusterID, "server"); ok {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "already_joined",
			Message: "该节点已作为控制面加入过；如需重新加入请先移出"}
	}
	if boolParam(step.Params, "join_token_unavailable") {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "join_token_unavailable",
			Message: "加入令牌不可用（已过期或被清理）；请重新提交加入令牌"}
	}
	token := stringParam(step.Params, "join_token")
	if token == "" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "join_token_missing",
			Message: "步骤没有下发加入令牌"}
	}
	apiServer := stringParam(step.Params, "api_server")
	if apiServer == "" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "api_server_missing",
			Message: "步骤没有下发集群 API 地址"}
	}
	distribution := normalizeDistribution(stringParam(step.Params, "distribution"))
	if !isSupportedDistribution(distribution) {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "distribution_not_supported",
			Message: "本执行器只支持向 k3s / rke2 集群加入节点，集群发行版为 " + distribution}
	}
	role := strings.TrimSpace(stringParam(step.Params, "role"))
	if role == "" {
		role = "worker"
	}
	if role != "worker" && role != "control_plane" {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "invalid_role",
			Message: "不支持的节点角色：" + role}
	}
	facts, err := e.opts.Probe()
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "probe_failed", Message: "无法采集本机信息：" + err.Error()}
	}
	if facts.EffectiveUID != 0 {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "privilege_required", Message: "加入节点需要 root 权限"}
	}
	// The join version must match the cluster: an unlisted cluster version fails explicitly
	// rather than force-joining with a different version.
	requestedVersion := stringParam(step.Params, "kubernetes_version")
	version, ok := resolveDistroVersion(distribution, requestedVersion)
	if !ok {
		if requestedVersion != "" {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "kubernetes_version_not_available",
				Message: fmt.Sprintf("集群版本 %s 没有对应的 %s 固定发行版，无法保证版本一致", requestedVersion, distribution)}
		}
		if distribution == distroRKE2 {
			version = rke2Releases["1.30"]
		} else {
			version = e.opts.Versions.K3s
		}
	}
	mirror := strings.ToLower(stringParam(step.Params, "mirror"))
	progress(step.Name, "下载 "+distribution+" 安装脚本", map[string]any{"distribution": distribution, "version": version})
	script, err := e.downloadInstallerDistro(ctx, clusterID, distribution, mirror)
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "installer_download_failed",
			Message: "下载安装脚本失败：" + err.Error()}
	}
	markerRole := "agent"
	if role == "control_plane" {
		markerRole = "server"
	}
	podCIDR := stringParam(step.Params, "pod_cidr")
	serviceCIDR := stringParam(step.Params, "service_cidr")
	ingressMode := strings.ToLower(stringParam(step.Params, "ingress_mode"))
	httpPort, _ := intParam(step.Params, "ingress_http_port")
	if httpPort == 0 {
		httpPort = 30080
	}
	httpsPort, _ := intParam(step.Params, "ingress_https_port")
	if httpsPort == 0 {
		httpsPort = 30443
	}
	if role == "control_plane" && ingressMode == "shared" {
		if err := e.writeSharedIngressManifest(distribution, httpPort, httpsPort); err != nil {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "config_write_failed",
				Message: "写入共享入口配置失败：" + err.Error()}
		}
	}
	cleanupJoinArtifacts := func() {
		if distribution == distroRKE2 {
			_ = e.opts.FS.Remove(rke2ConfigPath)
		}
		if role == "control_plane" && ingressMode == "shared" {
			_ = e.opts.FS.Remove(sharedIngressManifestPath(distribution))
		}
		if e.hasExistingComponents() {
			_ = e.writeMarkerDistro(clusterID, distribution, markerRole, version)
		}
	}
	progress(step.Name, "加入集群", map[string]any{"api_server": apiServer, "role": role, "distribution": distribution})
	if distribution == distroRKE2 {
		supervisor, supErr := rke2SupervisorURL(apiServer)
		if supErr != nil {
			cleanupJoinArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "api_server_invalid",
				Message: "控制面地址无效：" + supErr.Error()}
		}
		var sans []string
		var disabled []string
		joinPodCIDR, joinServiceCIDR := "", ""
		if role == "control_plane" {
			sans = tlsSANs(facts, "")
			joinPodCIDR = podCIDR
			joinServiceCIDR = serviceCIDR
			if ingressMode == "external" {
				disabled = append(disabled, "rke2-ingress-nginx")
			}
		}
		config := buildRKE2Config(sans, joinPodCIDR, joinServiceCIDR, supervisor, token, disabled...)
		if err := e.opts.FS.WriteFile(rke2ConfigPath, []byte(config), 0o600); err != nil {
			cleanupJoinArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "config_write_failed",
				Message: "写入 RKE2 配置失败：" + err.Error()}
		}
		rke2Type := "agent"
		serviceName := "rke2-agent.service"
		if role == "control_plane" {
			rke2Type = "server"
			serviceName = "rke2-server.service"
		}
		env := []string{"INSTALL_RKE2_VERSION=" + version, "INSTALL_RKE2_TYPE=" + rke2Type}
		if mirror == "cn" {
			env = append(env, "INSTALL_RKE2_MIRROR=cn")
		}
		result, err := e.opts.Runner.Run(ctx, Command{
			Name: "sh", Args: []string{script}, Env: env, Timeout: e.opts.CommandTimeout,
		})
		if err != nil {
			cleanupJoinArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "join_failed",
				Message: "加入集群失败：" + firstLines(result.Stderr, 400)}
		}
		svcResult, err := e.opts.Runner.Run(ctx, Command{
			Name: "systemctl", Args: []string{"enable", "--now", serviceName}, Timeout: e.opts.CommandTimeout,
		})
		if err != nil {
			cleanupJoinArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "join_failed",
				Message: "启动 RKE2 服务失败：" + firstLines(svcResult.Stderr, 400)}
		}
	} else {
		env := []string{
			"INSTALL_K3S_VERSION=" + version,
			"K3S_TOKEN=" + token,
		}
		if mirror == "cn" {
			env = append(env, "INSTALL_K3S_MIRROR=cn")
		}
		if role == "control_plane" {
			exec := "server --server " + apiServer
			switch ingressMode {
			case "shared":
				exec += " --disable servicelb"
			case "external":
				exec += " --disable traefik"
			}
			for _, san := range tlsSANs(facts, "") {
				exec += " --tls-san " + san
			}
			if podCIDR != "" {
				exec += " --cluster-cidr " + podCIDR
			}
			if serviceCIDR != "" {
				exec += " --service-cidr " + serviceCIDR
			}
			env = append(env, "INSTALL_K3S_EXEC="+exec)
		} else {
			env = append(env, "INSTALL_K3S_EXEC=agent", "K3S_URL="+apiServer)
		}
		result, err := e.opts.Runner.Run(ctx, Command{
			Name: "sh", Args: []string{script}, Env: env, Timeout: e.opts.CommandTimeout,
		})
		if err != nil {
			cleanupJoinArtifacts()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "join_failed",
				Message: "加入集群失败：" + firstLines(result.Stderr, 400)}
		}
	}
	if err := e.writeMarkerDistro(clusterID, distribution, markerRole, version); err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "marker_write_failed",
			Message: "加入成功但无法记录安装标记：" + err.Error()}
	}
	// Node readiness is observed by the control plane from the cluster API in verify_cluster,
	// not predicted here.
	return StepOutcome{Result: map[string]any{
		"node_name": facts.Hostname, "ready": false, "role": role,
		"distribution": distribution, "api_server": apiServer,
	}}, nil
}

func (e *stepExecutor) stepDistribution(step *controlplane.InfraStep) string {
	if distro := stringParam(step.Params, "distribution"); distro != "" {
		return normalizeDistribution(distro)
	}
	if clusterID := stringParam(step.Params, "cluster_id"); clusterID != "" {
		if marker, ok := e.findServerMarker(clusterID); ok {
			return marker.Distribution
		}
	}
	return distroK3s
}

// installIngress verifies the unified ingress controller is available. k3s ships traefik
// and RKE2 ships rke2-ingress-nginx, so nothing extra needs installing.
//
// On cold start the workload is created by the built-in HelmChart only after images
// are pulled, so "resource not there yet" is not a permanent failure: wait and report
// progress within a bounded window; fail immediately only on explicit disable or auth errors.
func (e *stepExecutor) installIngress(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	distribution := e.stepDistribution(step)
	ingressMode := strings.ToLower(stringParam(step.Params, "ingress_mode"))
	if ingressMode == "" {
		ingressMode = "exclusive"
	}
	ingressClass := stringParam(step.Params, "ingress_class")
	if ingressMode == "external" {
		return StepOutcome{Result: map[string]any{
			"ingress_class":   ingressClass,
			"ingress_mode":    "external",
			"ready":           true,
			"skipped_builtin": true,
		}}, nil
	}
	if ingressClass == "" {
		if distribution == distroRKE2 {
			ingressClass = "nginx"
		} else {
			ingressClass = "traefik"
		}
	}
	httpPort, _ := intParam(step.Params, "ingress_http_port")
	if httpPort == 0 {
		httpPort = 30080
	}
	httpsPort, _ := intParam(step.Params, "ingress_https_port")
	if httpsPort == 0 {
		httpsPort = 30443
	}
	if ingressMode == "shared" {
		if err := e.writeSharedIngressManifest(distribution, httpPort, httpsPort); err != nil {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "ingress_manifest_failed",
				Message: "写入共享入口配置失败：" + err.Error()}
		}
	}
	window := e.opts.IngressReadyTimeout
	if window <= 0 {
		window = ingressReadyWait
	}
	grace := ingressHelmChartGrace
	if window/3 < grace {
		grace = window / 3
	}
	interval := e.opts.RetryInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	started := e.opts.Now()
	deadline := started.Add(window)
	attempt := 0
	lastReason := ""
	missingSince := time.Time{}
	for {
		attempt++
		observation := e.observeIngress(ctx, distribution, ingressClass)
		if observation.permanent != nil {
			observation.permanent.Stage = step.Name
			return StepOutcome{}, observation.permanent
		}
		if observation.ready {
			waited := int(e.opts.Now().Sub(started).Seconds())
			out := map[string]any{
				"ingress_class": ingressClass, "controller": ingressClass, "ready": true,
				"ingress_mode":   ingressMode,
				"ready_replicas": observation.readyReplicas, "attempts": attempt,
				"waited_seconds": waited,
			}
			if ingressMode == "shared" {
				resolvedHTTP, resolvedHTTPS, upstreams := e.resolveSharedUpstreams(ctx, distribution, ingressClass, httpPort, httpsPort)
				out["http_node_port"] = resolvedHTTP
				out["https_node_port"] = resolvedHTTPS
				out["upstream_addresses"] = upstreams
			}
			return StepOutcome{Result: out}, nil
		}
		lastReason = observation.reason
		now := e.opts.Now()
		if observation.controllerAbsent {
			if missingSince.IsZero() {
				missingSince = now
			}
		} else {
			missingSince = time.Time{}
		}
		// Neither the Deployment nor the built-in HelmChart exists: k3s has the ingress
		// controller disabled (e.g. --disable traefik), so waiting cannot help; fail
		// honestly after the confirmation window.
		if !missingSince.IsZero() && now.Sub(missingSince) >= grace {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "ingress_controller_disabled",
				Message: "kube-system 中没有入口控制器 " + ingressClass + " 的 HelmChart 与 Deployment；" +
					"本机 k3s 可能禁用了内置入口控制器，请检查安装参数"}
		}
		progress(step.Name, "等待入口控制器 "+ingressClass+" 就绪", map[string]any{
			"ingress_class": ingressClass, "attempt": attempt,
			"elapsed_seconds":     int(now.Sub(started).Seconds()),
			"wait_window_seconds": int(window.Seconds()),
			"last_observation":    lastReason,
		})
		if !now.Before(deadline) {
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "ingress_wait_timeout",
				Message: fmt.Sprintf("入口控制器 %s 在等待窗口 %s 内没有就绪（第 %d 次观测：%s）；"+
					"请检查 kube-system 的 HelmChart/Deployment 与节点镜像拉取情况后重试",
					ingressClass, window, attempt, lastReason)}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return StepOutcome{}, &Failure{Stage: step.Name, Code: "ingress_wait_canceled",
				Message: "等待入口控制器时步骤被取消；已停止等待，未做任何重装"}
		case <-timer.C:
		}
	}
}

// ingressObservation is a single ingress controller observation. Only permanent causes
// (disabled/auth) populate permanent.
type ingressObservation struct {
	ready            bool
	readyReplicas    int
	reason           string
	controllerAbsent bool
	permanent        *Failure
}

// observeIngress reads the built-in ingress workload and, when missing, its HelmChart.
func (e *stepExecutor) observeIngress(ctx context.Context, distribution, ingressClass string) ingressObservation {
	if distribution == distroRKE2 {
		return e.observeRKE2Ingress(ctx)
	}
	result, err := e.kubectlFor(ctx, distribution, "", "-n", "kube-system", "get", "deployment", ingressClass, "-o", "json")
	if err == nil {
		var deployment struct {
			Status struct {
				ReadyReplicas     int `json:"readyReplicas"`
				Replicas          int `json:"replicas"`
				AvailableReplicas int `json:"availableReplicas"`
			} `json:"status"`
		}
		if decodeErr := json.Unmarshal([]byte(result.Stdout), &deployment); decodeErr != nil {
			return ingressObservation{reason: "入口控制器 Deployment 输出无法解析"}
		}
		if deployment.Status.ReadyReplicas > 0 {
			return ingressObservation{ready: true, readyReplicas: deployment.Status.ReadyReplicas}
		}
		return ingressObservation{reason: fmt.Sprintf("Deployment %s 已创建但尚未就绪（就绪 %d/%d）",
			ingressClass, deployment.Status.ReadyReplicas, deployment.Status.Replicas)}
	}
	switch {
	case isKubeForbidden(result.Stderr):
		return ingressObservation{permanent: &Failure{Code: "ingress_query_forbidden",
			Message: "读取 kube-system 的入口控制器被拒绝（Forbidden）：" + firstLines(result.Stderr, 300)}}
	case isKubeUnauthorized(result.Stderr):
		return ingressObservation{permanent: &Failure{Code: "ingress_query_unauthorized",
			Message: "读取集群 API 的身份无效（Unauthorized）：" + firstLines(result.Stderr, 300)}}
	case strings.TrimSpace(result.Stdout) == "" && strings.TrimSpace(result.Stderr) == "":
		// Both the executor and kubectl are unavailable (missing binary/corrupt install);
		// waiting will not heal it.
		return ingressObservation{permanent: &Failure{Code: "kubectl_unavailable",
			Message: "无法执行集群查询命令（kubectl）：" + err.Error() + "；请检查集群安装后重试"}}
	case isKubeNotFound(result.Stderr):
		// Resource not created yet (common on cold start): check whether k3s registered
		// the built-in HelmChart.
		chart, chartErr := e.kubectlFor(ctx, distribution, "", "-n", "kube-system", "get", "helmchart", ingressClass, "-o", "json")
		if chartErr == nil {
			return ingressObservation{reason: "k3s 内置 HelmChart 已登记，等待入口控制器 Deployment 创建并就绪"}
		}
		if isKubeNotFound(chart.Stderr) {
			return ingressObservation{controllerAbsent: true,
				reason: "Deployment 与内置 HelmChart 都还不存在（等待控制面创建）"}
		}
		if isKubeForbidden(chart.Stderr) || isKubeUnauthorized(chart.Stderr) {
			return ingressObservation{permanent: &Failure{Code: "ingress_query_forbidden",
				Message: "读取 kube-system 的 HelmChart 被拒绝：" + firstLines(chart.Stderr, 300)}}
		}
		return ingressObservation{reason: "读取内置 HelmChart 失败：" + firstLines(chart.Stderr, 300)}
	default:
		return ingressObservation{reason: "读取入口控制器 Deployment 失败：" + firstLines(result.Stderr, 300)}
	}
}

func (e *stepExecutor) observeRKE2Ingress(ctx context.Context) ingressObservation {
	result, err := e.kubectlFor(ctx, distroRKE2, "", "-n", "kube-system", "get", "daemonset", "rke2-ingress-nginx-controller", "-o", "json")
	if err == nil {
		var ds struct {
			Status struct {
				NumberReady            int `json:"numberReady"`
				DesiredNumberScheduled int `json:"desiredNumberScheduled"`
			} `json:"status"`
		}
		if decodeErr := json.Unmarshal([]byte(result.Stdout), &ds); decodeErr != nil {
			return ingressObservation{reason: "入口控制器 DaemonSet 输出无法解析"}
		}
		if ds.Status.NumberReady > 0 {
			return ingressObservation{ready: true, readyReplicas: ds.Status.NumberReady}
		}
		return ingressObservation{reason: fmt.Sprintf("DaemonSet rke2-ingress-nginx-controller 已创建但尚未就绪（就绪 %d/%d）",
			ds.Status.NumberReady, ds.Status.DesiredNumberScheduled)}
	}
	switch {
	case isKubeForbidden(result.Stderr):
		return ingressObservation{permanent: &Failure{Code: "ingress_query_forbidden",
			Message: "读取 kube-system 的入口控制器被拒绝（Forbidden）：" + firstLines(result.Stderr, 300)}}
	case isKubeUnauthorized(result.Stderr):
		return ingressObservation{permanent: &Failure{Code: "ingress_query_unauthorized",
			Message: "读取集群 API 的身份无效（Unauthorized）：" + firstLines(result.Stderr, 300)}}
	case strings.TrimSpace(result.Stdout) == "" && strings.TrimSpace(result.Stderr) == "":
		return ingressObservation{permanent: &Failure{Code: "kubectl_unavailable",
			Message: "无法执行集群查询命令（kubectl）：" + err.Error() + "；请检查 RKE2 安装后重试"}}
	case isKubeNotFound(result.Stderr):
		chart, chartErr := e.kubectlFor(ctx, distroRKE2, "", "-n", "kube-system", "get", "helmchart", "rke2-ingress-nginx", "-o", "json")
		if chartErr == nil {
			return ingressObservation{reason: "RKE2 内置 HelmChart 已登记，等待入口控制器 DaemonSet 创建并就绪"}
		}
		if isKubeNotFound(chart.Stderr) {
			return ingressObservation{controllerAbsent: true,
				reason: "DaemonSet 与内置 HelmChart 都还不存在（等待控制面创建）"}
		}
		if isKubeForbidden(chart.Stderr) || isKubeUnauthorized(chart.Stderr) {
			return ingressObservation{permanent: &Failure{Code: "ingress_query_forbidden",
				Message: "读取 kube-system 的 HelmChart 被拒绝：" + firstLines(chart.Stderr, 300)}}
		}
		return ingressObservation{reason: "读取内置 HelmChart 失败：" + firstLines(chart.Stderr, 300)}
	default:
		return ingressObservation{reason: "读取入口控制器 DaemonSet 失败：" + firstLines(result.Stderr, 300)}
	}
}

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

func sharedIngressManifestPath(distribution string) string {
	if distribution == distroRKE2 {
		return "/var/lib/rancher/rke2/server/manifests/podgents-ingress-config.yaml"
	}
	return "/var/lib/rancher/k3s/server/manifests/podgents-ingress-config.yaml"
}

// writeSharedIngressManifest writes a HelmChartConfig manifest so the built-in ingress controller binds NodePorts instead of host ports 80/443.
func (e *stepExecutor) writeSharedIngressManifest(distribution string, httpPort, httpsPort int) error {
	path := sharedIngressManifestPath(distribution)
	var content string
	if distribution == distroRKE2 {
		content = fmt.Sprintf(`apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: rke2-ingress-nginx
  namespace: kube-system
spec:
  valuesContent: |-
    controller:
      hostPort:
        enabled: false
      service:
        type: NodePort
        nodePorts:
          http: %d
          https: %d
`, httpPort, httpsPort)
	} else {
		content = fmt.Sprintf(`apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: traefik
  namespace: kube-system
spec:
  valuesContent: |-
    service:
      type: NodePort
    ports:
      web:
        nodePort: %d
      websecure:
        nodePort: %d
`, httpPort, httpsPort)
	}
	return e.opts.FS.WriteFile(path, []byte(content), 0o600)
}

func (e *stepExecutor) resolveSharedUpstreams(ctx context.Context, distribution, ingressClass string, defaultHTTP, defaultHTTPS int) (int, int, []string) {
	httpPort, httpsPort := defaultHTTP, defaultHTTPS
	serviceName := ingressClass
	if distribution == distroRKE2 {
		serviceName = "rke2-ingress-nginx-controller"
	}
	if res, err := e.kubectlFor(ctx, distribution, "", "-n", "kube-system", "get", "service", serviceName, "-o", "json"); err == nil {
		var svc struct {
			Spec struct {
				Ports []struct {
					Name     string `json:"name"`
					Port     int    `json:"port"`
					NodePort int    `json:"nodePort"`
				} `json:"ports"`
			} `json:"spec"`
		}
		if json.Unmarshal([]byte(res.Stdout), &svc) == nil {
			for _, p := range svc.Spec.Ports {
				if p.NodePort == 0 {
					continue
				}
				if p.Port == 80 || p.Name == "web" || p.Name == "http" {
					httpPort = p.NodePort
				} else if p.Port == 443 || p.Name == "websecure" || p.Name == "https" {
					httpsPort = p.NodePort
				}
			}
		}
	}
	hosts := []string{"127.0.0.1"}
	if facts, err := e.opts.Probe(); err == nil {
		if facts.PrimaryIP != "" {
			hosts = append(hosts, facts.PrimaryIP)
		} else if len(facts.IPv4Addresses) > 0 {
			hosts = append(hosts, facts.IPv4Addresses[0])
		}
	}
	upstreams := make([]string, 0, len(hosts)*2)
	for _, host := range hosts {
		if httpPort > 0 {
			upstreams = append(upstreams, fmt.Sprintf("http://%s:%d", host, httpPort))
		}
		if httpsPort > 0 {
			upstreams = append(upstreams, fmt.Sprintf("https://%s:%d", host, httpsPort))
		}
	}
	return httpPort, httpsPort, upstreams
}
