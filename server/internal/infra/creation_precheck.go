package infra

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// precheckVersion normalizes "1.29" / "v1.29.3" to a minor version string and number.
func precheckVersion(value string) (string, int, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", 0, errInvalid("kubernetes_version", "required")
	}
	trimmed = strings.TrimPrefix(trimmed, "v")
	parts := strings.SplitN(trimmed, ".", 3)
	if len(parts) < 2 {
		return "", 0, errInvalid("kubernetes_version", "invalid")
	}
	minor := parseMinor(trimmed)
	if minor == 0 {
		return "", 0, errInvalid("kubernetes_version", "invalid")
	}
	return fmt.Sprintf("1.%d", minor), minor, nil
}

func validateCIDR(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if _, _, err := net.ParseCIDR(value); err != nil {
		return errInvalid(field, "invalid_cidr")
	}
	return nil
}

// normalizeControlPlaneEndpoint normalizes host, host:port, or https://host[:port] into an HTTPS endpoint URL.
func normalizeControlPlaneEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "https://" + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", errInvalid("api_server", "invalid_url")
	}
	if parsed.User != nil {
		return "", errInvalid("api_server", "must_not_embed_credentials")
	}
	if parsed.Scheme != "https" {
		return "", errInvalid("api_server", "scheme_not_supported")
	}
	if (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errInvalid("api_server", "must_be_host_or_host_port")
	}
	host := parsed.Hostname()
	if host == "" {
		return "", errInvalid("api_server", "invalid_url")
	}
	port := parsed.Port()
	if port == "" {
		port = "6443"
	}
	return "https://" + net.JoinHostPort(host, port), nil
}

func cidrsOverlap(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	_, first, err := net.ParseCIDR(a)
	if err != nil {
		return false
	}
	_, second, err := net.ParseCIDR(b)
	if err != nil {
		return false
	}
	return first.Contains(second.IP) || second.Contains(first.IP)
}

type precheckMachineRow struct {
	Name    string
	OS      string
	Arch    string
	Revoked *time.Time
}

// PrecheckClusterCreation runs machine-side prechecks for creating a self-managed cluster.
func (s *Service) PrecheckClusterCreation(ctx context.Context, workspaceID, actorID string, in PrecheckInput, meta RequestMeta) (PrecheckResult, error) {
	if len(in.Machines) == 0 {
		return PrecheckResult{}, errInvalid("machines", "required")
	}
	if len(in.Machines) > 9 {
		return PrecheckResult{}, errInvalid("machines", "too_many")
	}
	distro, ok := s.distributionSupportOf(in.Distribution)
	if !ok {
		return PrecheckResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "distribution", "reason": "unsupported_distribution",
			"detail": "自建集群目前支持 k3s 与 rke2",
		})
	}
	rawVersion := strings.TrimSpace(in.KubernetesVersion)
	if rawVersion == "" {
		rawVersion = distro.DefaultVersion
	}
	version, minor, err := precheckVersion(rawVersion)
	if err != nil {
		return PrecheckResult{}, err
	}
	if minor < s.opts.KubernetesMinMinor || minor > s.opts.KubernetesMaxMinor ||
		(len(distro.Versions) > 0 && indexOf(distro.Versions, version) >= len(distro.Versions)) {
		return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
			"reason": "kubernetes_version_not_supported", "requested": version,
			"distribution": distro.ID,
			"supported":    strings.Join(distro.Versions, ", "),
			"detail":       "候选支持范围外的版本在预检阶段失败，不执行一半安装",
		})
	}
	if err := validateCIDR("pod_cidr", in.PodCIDR); err != nil {
		return PrecheckResult{}, err
	}
	if err := validateCIDR("service_cidr", in.ServiceCIDR); err != nil {
		return PrecheckResult{}, err
	}
	if cidrsOverlap(in.PodCIDR, in.ServiceCIDR) {
		return PrecheckResult{}, errInvalid("service_cidr", "overlaps_pod_cidr")
	}
	ingressMode := strings.ToLower(strings.TrimSpace(in.IngressMode))
	if ingressMode == "" {
		ingressMode = "exclusive"
	}
	if ingressMode != "exclusive" && ingressMode != "shared" && ingressMode != "external" {
		return PrecheckResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "ingress_mode", "reason": "unsupported_ingress_mode",
			"detail": "入口暴露模式只支持 exclusive、shared 或 external",
		})
	}
	ingressHTTPPort := in.IngressHTTPPort
	ingressHTTPSPort := in.IngressHTTPSPort
	if ingressMode == "shared" {
		if ingressHTTPPort == 0 {
			ingressHTTPPort = 30080
		}
		if ingressHTTPSPort == 0 {
			ingressHTTPSPort = 30443
		}
		if ingressHTTPPort < 30000 || ingressHTTPPort > 32767 {
			return PrecheckResult{}, errInvalid("ingress_http_port", "node_port_out_of_range")
		}
		if ingressHTTPSPort < 30000 || ingressHTTPSPort > 32767 {
			return PrecheckResult{}, errInvalid("ingress_https_port", "node_port_out_of_range")
		}
		if ingressHTTPPort == ingressHTTPSPort {
			return PrecheckResult{}, errInvalid("ingress_https_port", "ports_must_differ")
		}
	} else {
		ingressHTTPPort = 0
		ingressHTTPSPort = 0
	}
	ingressClass := strings.TrimSpace(in.IngressClass)
	if ingressMode == "external" {
		if ingressClass != "" && (len(ingressClass) > 63 || !dnsLabelPattern.MatchString(ingressClass)) {
			return PrecheckResult{}, errInvalid("ingress_class", "must_be_dns1123_label")
		}
	} else {
		if ingressClass == "" {
			ingressClass = distro.DefaultIngressClass
		}
		if indexOf(distro.IngressClasses, ingressClass) >= len(distro.IngressClasses) {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "ingress_class", "reason": "unsupported_ingress_class",
				"detail": fmt.Sprintf("自建 %s 集群使用内置入口控制器（%s）；其它 class 请使用 external 模式或纳管集群", distro.Name, distro.DefaultIngressClass),
			})
		}
	}
	mirror := strings.ToLower(strings.TrimSpace(in.Mirror))
	if mirror != "" && mirror != "cn" {
		return PrecheckResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "mirror", "reason": "unsupported_mirror",
			"detail": "安装包源只支持默认官方源或 cn 国内安装包镜像",
		})
	}
	controlPlanePorts := []int{6443, 10250, 8472, 10256, 2379, 2380}
	workerPorts := []int{10250, 8472, 10256}
	if distro.ID == "rke2" {
		controlPlanePorts = append(controlPlanePorts, 9345)
	}
	switch ingressMode {
	case "exclusive":
		controlPlanePorts = append(controlPlanePorts, 80, 443)
		workerPorts = append(workerPorts, 80, 443)
	case "shared":
		controlPlanePorts = append(controlPlanePorts, ingressHTTPPort, ingressHTTPSPort)
		workerPorts = append(workerPorts, ingressHTTPPort, ingressHTTPSPort)
	}

	// Batch-load all candidate machines in a single query to avoid N+1 per-machine lookups.
	validMachineIDs := make([]string, 0, len(in.Machines))
	for _, machine := range in.Machines {
		if canon, ok := sqlkit.CanonicalUUID(machine.MachineID); ok {
			validMachineIDs = append(validMachineIDs, canon)
		}
	}
	machineMap := map[string]precheckMachineRow{}
	if uniqueIDs := sqlkit.UniqueNonEmpty(validMachineIDs); len(uniqueIDs) > 0 {
		machineMap, err = sqlkit.QueryMap(ctx, s.pool, `
			SELECT id::text, name, os, arch, revoked_at FROM machines
			WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND kind IN ('user', 'desktop')`,
			func(sc sqlkit.Scanner) (string, precheckMachineRow, error) {
				var id string
				var row precheckMachineRow
				if err := sc.Scan(&id, &row.Name, &row.OS, &row.Arch, &row.Revoked); err != nil {
					return "", precheckMachineRow{}, err
				}
				return id, row, nil
			}, workspaceID, uniqueIDs)
		if err != nil {
			return PrecheckResult{}, errUnavailable("")
		}
	}

	seen := map[string]bool{}
	controlPlanes := 0
	steps := make([]stepSpec, 0, len(in.Machines))
	targetMachines := make([]map[string]any, 0, len(in.Machines))
	for index, machine := range in.Machines {
		canonID, ok := sqlkit.CanonicalUUID(machine.MachineID)
		if !ok {
			return PrecheckResult{}, errInvalid(fmt.Sprintf("machines[%d].machine_id", index), "invalid_uuid")
		}
		if seen[canonID] {
			return PrecheckResult{}, errInvalid("machines", "duplicate_machine")
		}
		seen[canonID] = true
		role := strings.TrimSpace(machine.Role)
		if role == "" {
			role = "worker"
		}
		if role != "worker" && role != "control_plane" {
			return PrecheckResult{}, errInvalid(fmt.Sprintf("machines[%d].role", index), "must_be_control_plane_or_worker")
		}
		if role == "control_plane" {
			controlPlanes++
		}
		row, exists := machineMap[canonID]
		if !exists {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_not_found", "machine_id": machine.MachineID,
			})
		}
		if row.Revoked != nil {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_revoked", "machine_id": machine.MachineID, "machine": row.Name,
			})
		}
		if !strings.EqualFold(row.OS, "linux") {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_os_not_supported", "machine_id": machine.MachineID,
				"machine": row.Name, "os": row.OS, "detail": "自建集群只使用已接入的 Linux 机器",
			})
		}
		if row.Arch != "amd64" && row.Arch != "arm64" && row.Arch != "unknown" {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_arch_not_supported", "machine_id": machine.MachineID,
				"machine": row.Name, "arch": row.Arch,
			})
		}
		targetMachines = append(targetMachines, map[string]any{
			"machine_id": machine.MachineID, "machine": row.Name, "role": role,
		})
		rolePorts := workerPorts
		if role == "control_plane" {
			rolePorts = controlPlanePorts
		}
		steps = append(steps, stepSpec{
			Name:      "precheck",
			MachineID: machine.MachineID,
			Params: map[string]any{
				"role": role,
				"requirements": map[string]any{
					"os":                  "linux",
					"arch":                []string{"amd64", "arm64"},
					"min_cpu_millicores":  2000,
					"min_memory_bytes":    int64(2 * 1024 * 1024 * 1024),
					"min_disk_bytes":      int64(10 * 1024 * 1024 * 1024),
					"required_ports":      rolePorts,
					"forbidden_processes": []string{"k3s", "rke2", "kubelet", "kubeadm", "kube-apiserver", "etcd"},
					"note":                "已有 Kubernetes 组件时不覆盖、不重装，直接判定不支持",
				},
				"cluster": map[string]any{
					"distribution":       distro.ID,
					"kubernetes_version": version,
					"pod_cidr":           strings.TrimSpace(in.PodCIDR),
					"service_cidr":       strings.TrimSpace(in.ServiceCIDR),
					"ingress_class":      ingressClass,
					"ingress_mode":       ingressMode,
					"ingress_http_port":  ingressHTTPPort,
					"ingress_https_port": ingressHTTPSPort,
					"mirror":             mirror,
				},
			},
		})
	}
	if controlPlanes == 0 {
		return PrecheckResult{}, errInvalid("machines", "control_plane_required")
	}
	plan := buildCreationPlan(distro, version, controlPlanes, ingressMode, ingressClass, ingressHTTPPort, ingressHTTPSPort, targetMachines)
	operationID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		return s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
			Kind:  "cluster.precheck",
			State: v1.InfraOpQueued,
			Target: map[string]any{
				"machines": targetMachines, "distribution": distro.ID, "kubernetes_version": version,
				"pod_cidr": strings.TrimSpace(in.PodCIDR), "service_cidr": strings.TrimSpace(in.ServiceCIDR),
				"ingress_class": ingressClass, "ingress_mode": ingressMode,
				"ingress_http_port": ingressHTTPPort, "ingress_https_port": ingressHTTPSPort,
				"mirror": mirror,
			},
			Plan:  plan,
			Steps: steps,
		}, meta)
	})
	if err != nil {
		return PrecheckResult{}, mapTxError(err)
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return PrecheckResult{}, err
	}
	return PrecheckResult{
		Operation: operation,
		Support:   s.SupportMatrix(),
		Machines:  in.Machines,
		Plan:      plan,
	}, nil
}

func buildCreationPlan(distro DistributionSupport, version string, controlPlanes int, ingressMode, ingressClass string, httpPort, httpsPort int, targetMachines []map[string]any) map[string]any {
	controlPlaneDetail := fmt.Sprintf("安装 %s %s 控制面组件（不覆盖已有组件）", distro.Name, version)
	if controlPlanes >= 3 && controlPlanes%2 == 1 {
		controlPlaneDetail = fmt.Sprintf("初始化 %s %s 高可用主控制面（%d 个控制面节点）", distro.Name, version, controlPlanes)
	} else if controlPlanes > 1 {
		controlPlaneDetail = fmt.Sprintf("初始化 %s %s 主控制面（共 %d 个控制面节点；高可用需至少 3 个奇数控制面）", distro.Name, version, controlPlanes)
	}
	ingressStageDetail := fmt.Sprintf("启用并核验内置入口控制器（class=%s）", ingressClass)
	ingressChange := "启用入口控制器（ingress class: " + ingressClass + "）"
	switch ingressMode {
	case "shared":
		ingressStageDetail = fmt.Sprintf("启用并核验内置入口控制器（NodePort %d/%d，class=%s）", httpPort, httpsPort, ingressClass)
		ingressChange = fmt.Sprintf("启用共享入口控制器（NodePort %d/%d，不占用宿主 80/443）", httpPort, httpsPort)
	case "external":
		ingressStageDetail = "禁用内置入口控制器，使用外部入口（class=" + firstNonEmptyString(ingressClass, "default") + "）"
		ingressChange = "禁用内置入口控制器（保留宿主既有代理或外部 Ingress）"
	}
	return map[string]any{
		"summary":  fmt.Sprintf("在已接入的 Linux 机器上部署 %s（Kubernetes %s），随后完成入口配置并核验节点就绪", distro.Name, version),
		"machines": targetMachines,
		"stages": []map[string]any{
			{"name": "precheck", "detail": "系统、资源、网络、权限、端口与已有组件检查"},
			{"name": "install_control_plane", "detail": controlPlaneDetail},
			{"name": "init_cluster", "detail": "初始化集群并生成加入令牌"},
			{"name": "join_node", "detail": "按角色加入其余控制面与工作节点"},
			{"name": "install_ingress", "detail": ingressStageDetail},
			{"name": "verify_cluster", "detail": "核验节点就绪与必需能力"},
			{"name": "verify_reachability", "detail": "控制端用集群凭据核验 API 可达性（不跳过证书校验）"},
		},
		"changes": []string{
			fmt.Sprintf("安装 %s Kubernetes 控制面与工作节点组件", distro.Name),
			"配置容器运行时与集群网络插件",
			ingressChange,
			"不修改机器上既有业务文件，不覆盖已有 Kubernetes 组件",
		},
	}
}
