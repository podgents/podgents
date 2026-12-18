package infraexec

import (
	"context"
	"fmt"
	"strings"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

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
