package infra

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// precheckVersion normalizes "1.29" / "v1.29.3" to a minor version number.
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

// normalizeControlPlaneEndpoint normalizes the address the control side uses to reach the control plane.
// Accepts host, host:port, https://host[:port]; an empty value means the installing machine supplies candidates.
// Only validates address semantics, not reachability: reachability must be verified with real credentials.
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

// PrecheckClusterCreation runs machine-side prechecks for creating a self-managed cluster.
//
// The control side first validates what it can determine locally (machine ownership, OS, arch, role, distribution, version, CIDRs);
// resources, ports and existing components are reported by machine-side prechecks; any unsupported machine fails before install.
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
	seen := map[string]bool{}
	controlPlanes := 0
	steps := make([]stepSpec, 0, len(in.Machines))
	targetMachines := make([]map[string]any, 0, len(in.Machines))
	for index, machine := range in.Machines {
		if !isUUID(machine.MachineID) {
			return PrecheckResult{}, errInvalid(fmt.Sprintf("machines[%d].machine_id", index), "invalid_uuid")
		}
		if seen[machine.MachineID] {
			return PrecheckResult{}, errInvalid("machines", "duplicate_machine")
		}
		seen[machine.MachineID] = true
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
		var name, osName, arch string
		var revoked *time.Time
		err := s.pool.QueryRow(ctx, `
			SELECT name, os, arch, revoked_at FROM machines
			WHERE workspace_id = $1 AND id = $2 AND kind IN ('user', 'desktop')`, workspaceID, machine.MachineID).Scan(&name, &osName, &arch, &revoked)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
					"reason": "machine_not_found", "machine_id": machine.MachineID,
				})
			}
			return PrecheckResult{}, errUnavailable("")
		}
		if revoked != nil {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_revoked", "machine_id": machine.MachineID, "machine": name,
			})
		}
		if !strings.EqualFold(osName, "linux") {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_os_not_supported", "machine_id": machine.MachineID,
				"machine": name, "os": osName, "detail": "自建集群只使用已接入的 Linux 机器",
			})
		}
		if arch != "amd64" && arch != "arm64" && arch != "unknown" {
			return PrecheckResult{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
				"reason": "machine_arch_not_supported", "machine_id": machine.MachineID,
				"machine": name, "arch": arch,
			})
		}
		targetMachines = append(targetMachines, map[string]any{
			"machine_id": machine.MachineID, "machine": name, "role": role,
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
		ingressStageDetail = fmt.Sprintf("启用并核验内置入口控制器（NodePort %d/%d，class=%s）", ingressHTTPPort, ingressHTTPSPort, ingressClass)
		ingressChange = fmt.Sprintf("启用共享入口控制器（NodePort %d/%d，不占用宿主 80/443）", ingressHTTPPort, ingressHTTPSPort)
	case "external":
		ingressStageDetail = "禁用内置入口控制器，使用外部入口（class=" + firstNonEmptyString(ingressClass, "default") + "）"
		ingressChange = "禁用内置入口控制器（保留宿主既有代理或外部 Ingress）"
	}
	plan := map[string]any{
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PrecheckResult{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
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
	if err != nil {
		return PrecheckResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PrecheckResult{}, errUnavailable("")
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

// CreateCluster creates a cluster from a passed precheck. Refuses when the precheck did not succeed, avoiding half-installs.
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
	machines := make([]map[string]any, 0)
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
	// An explicit address is fixed before install: it also determines the subject names the API certificate covers (TLS SAN).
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var consumed int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM clusters WHERE precheck_operation_id = $1`, in.PrecheckID).Scan(&consumed); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if consumed > 0 {
		return Cluster{}, Operation{}, errConflict("precheck_already_consumed", nil)
	}
	now := s.now()
	var clusterID string
	err = tx.QueryRow(ctx, `
		INSERT INTO clusters (workspace_id, name, origin, state, kubernetes_version, distribution,
		                      api_server, ingress_class, ingress_mode, ingress_http_port, ingress_https_port,
		                      precheck_operation_id, created_by, updated_at)
		VALUES ($1,$2,'created','installing',$3,$4,coalesce($5,''),$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		workspaceID, name, version, distribution, apiServer, ingressClass, ingressMode,
		nullableHTTPPort, nullableHTTPSPort, in.PrecheckID, actorID, now).Scan(&clusterID)
	if err != nil {
		if isUniqueViolation(err) {
			return Cluster{}, Operation{}, errConflict("cluster_name_taken", map[string]any{"name": name})
		}
		return Cluster{}, Operation{}, errUnavailable("")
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
			if isUniqueViolation(err) {
				return Cluster{}, Operation{}, errConflict("machine_already_joined", map[string]any{"machine_id": machineID})
			}
			return Cluster{}, Operation{}, errUnavailable("")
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
		joinStep := stepSpec{
			Name:      "join_node",
			MachineID: machineID,
			Params:    joinParams,
		}
		if role == "control_plane" {
			controlPlaneJoins = append(controlPlaneJoins, joinStep)
		} else {
			workerJoins = append(workerJoins, joinStep)
		}
	}
	if controlPlane == "" {
		return Cluster{}, Operation{}, v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{"reason": "control_plane_required"})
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
		// Verify again from the control side's own network location and cluster credentials: a successful machine-side install does not mean the control side can connect.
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
		return Cluster{}, Operation{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.cluster.create", TargetKind: "cluster", TargetID: clusterID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"precheck_id": in.PrecheckID, "machines": machines, "version": version},
	}); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Cluster{}, Operation{}, errUnavailable("")
	}
	if s.alertProvisioner != nil {
		_ = s.alertProvisioner(ctx, workspaceID, "cluster", clusterID, name, actorID)
	}
	cluster, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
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

// reportedNodeName returns the node name self-reported by the cluster's control plane machine.
//
// The machine reports its hostname in init_cluster, which is the provable "this machine = this node"
// mapping; the platform does not fuzzy-match registered machine names to node names. Prefers a result
// from the current operation, otherwise falls back to the most recent successful cluster creation
// (re-verification of an existing cluster has no init_cluster step).
func (s *Service) reportedNodeName(ctx context.Context, tx pgx.Tx, clusterID, operationID string) (string, string) {
	var machineID, nodeName string
	err := tx.QueryRow(ctx, `
		SELECT coalesce(st.machine_id::text, ''), coalesce(st.result->>'node_name', '')
		FROM infra_operation_steps st JOIN infra_operations op ON op.id = st.operation_id
		WHERE op.cluster_id = $1 AND st.name = 'init_cluster' AND st.state = 'succeeded'
		  AND coalesce(st.result->>'node_name', '') <> ''
		ORDER BY (st.operation_id = NULLIF($2, '')::uuid) DESC,
		         coalesce(st.finished_at, st.updated_at) DESC
		LIMIT 1`, clusterID, operationID).Scan(&machineID, &nodeName)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", ""
	}
	return strings.TrimSpace(machineID), strings.TrimSpace(nodeName)
}

// applyStepExtras persists the parts of executor results that affect nodes/clusters.
func (s *Service) applyStepExtras(ctx context.Context, tx pgx.Tx, workspaceID, operationID, stepID, stepName string, result map[string]any) error {
	var clusterID *string
	if err := tx.QueryRow(ctx, `SELECT cluster_id FROM infra_operations WHERE id = $1`, operationID).Scan(&clusterID); err != nil {
		return errUnavailable("")
	}
	now := s.now()
	switch stepName {
	case "init_cluster":
		if clusterID != nil {
			if secretID, ok := result["join_token_secret_id"].(string); ok && secretID != "" {
				if _, err := tx.Exec(ctx, `
					UPDATE clusters SET join_token_secret_id = $3, updated_at = $4, version = version + 1
					WHERE workspace_id = $1 AND id = $2`, workspaceID, *clusterID, secretID, now); err != nil {
					return errUnavailable("")
				}
			}
			// The API address, CA and control-side credentials of a self-managed cluster are filled in from the install result; later ingress delivery and reconnects reuse the same copy.
			apiServer, _ := result["api_server"].(string)
			caPEM, _ := result["ca_cert_pem"].(string)
			kubeSecretID, _ := result["kube_token_secret_id"].(string)
			var credExpiresAt *time.Time
			if rawExp, ok := result["kube_token_expires_at"].(string); ok && rawExp != "" {
				if parsed, err := time.Parse(time.RFC3339, rawExp); err == nil {
					utc := parsed.UTC()
					credExpiresAt = &utc
				}
			}
			if apiServer != "" || kubeSecretID != "" || credExpiresAt != nil {
				if _, err := tx.Exec(ctx, `
					UPDATE clusters SET api_server = coalesce(NULLIF($3,''), api_server),
					       ca_cert_pem = coalesce(NULLIF($4,''), ca_cert_pem),
					       credential_secret_id = coalesce(NULLIF($5,'')::uuid, credential_secret_id),
					       credential_expires_at = coalesce($6, credential_expires_at),
					       updated_at = $7, version = version + 1
					WHERE workspace_id = $1 AND id = $2`,
					workspaceID, *clusterID, apiServer, caPEM, kubeSecretID, credExpiresAt, now); err != nil {
					return errUnavailable("")
				}
			}
			// The machine-reported node name (hostname) is the provable link between machine identity and cluster node:
			// the placeholder row switches to the real node name before first observation, avoiding a duplicate placeholder stuck in not_ready.
			if nodeName, ok := result["node_name"].(string); ok && strings.TrimSpace(nodeName) != "" {
				if machineID, _ := s.reportedNodeName(ctx, tx, *clusterID, operationID); machineID != "" {
					if _, err := tx.Exec(ctx, `
						UPDATE cluster_nodes SET name = $3, updated_at = $4, version = version + 1
						WHERE workspace_id = $1 AND cluster_id = $2 AND machine_id = $5
						  AND state IN ('joining','ready','not_ready')
						  AND NOT EXISTS (
							SELECT 1 FROM cluster_nodes other
							WHERE other.cluster_id = $2 AND other.name = $3 AND other.id <> cluster_nodes.id)`,
						workspaceID, *clusterID, strings.TrimSpace(nodeName), now, machineID); err != nil {
						return errUnavailable("")
					}
				}
			}
		}
	case "install_ingress":
		if clusterID == nil {
			return nil
		}
		// Record the IngressClass and shared upstream addresses reported by the cluster.
		ingressClass, _ := result["ingress_class"].(string)
		var upstreamsJSON []byte
		if rawUpstreams, ok := result["upstream_addresses"].([]any); ok && len(rawUpstreams) > 0 {
			upstreams := make([]string, 0, len(rawUpstreams))
			for _, entry := range rawUpstreams {
				if addr, ok := entry.(string); ok && strings.TrimSpace(addr) != "" {
					upstreams = append(upstreams, strings.TrimSpace(addr))
				}
			}
			if len(upstreams) > 0 {
				upstreamsJSON = marshaled(upstreams)
			}
		}
		if strings.TrimSpace(ingressClass) != "" || len(upstreamsJSON) > 0 {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET ingress_class = coalesce(NULLIF($3,''), ingress_class),
				       ingress_upstreams = coalesce($4::jsonb, ingress_upstreams),
				       updated_at = $5, version = version + 1
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, *clusterID, strings.TrimSpace(ingressClass), nullableJSON(upstreamsJSON), now); err != nil {
				return errUnavailable("")
			}
		}
	case "verify_reachability":
		if clusterID == nil {
			return nil
		}
		// The control side's authenticated connectivity result is the single source of truth for cluster address and connectivity:
		// the chosen address may differ from the first address reported by the installing machine (multi-NIC), so records must update accordingly.
		apiServer, _ := result["api_server"].(string)
		version, _ := result["kubernetes_version"].(string)
		distribution, _ := result["distribution"].(string)
		var connectivity, capabilities []byte
		if payload, ok := result["connectivity"].(map[string]any); ok && len(payload) > 0 {
			connectivity = marshaled(payload)
		}
		if payload, ok := result["capabilities"]; ok && payload != nil {
			capabilities = marshaled(payload)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET api_server = coalesce(NULLIF($3,''), api_server),
			       kubernetes_version = coalesce(NULLIF($4,''), kubernetes_version),
			       distribution = coalesce(NULLIF($5,''), distribution),
			       connectivity = coalesce($6::jsonb, connectivity),
			       capabilities = coalesce($7::jsonb, capabilities),
			       last_error = NULL, updated_at = $8, version = version + 1
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, *clusterID, apiServer, version, distribution, connectivity, capabilities, now); err != nil {
			return errUnavailable("")
		}
	case "apply_control_plane_rbac":
		if clusterID == nil {
			return nil
		}
		kubeSecretID, _ := result["kube_token_secret_id"].(string)
		caPEM, _ := result["ca_cert_pem"].(string)
		var credExpiresAt *time.Time
		if rawExp, ok := result["kube_token_expires_at"].(string); ok && rawExp != "" {
			if parsed, err := time.Parse(time.RFC3339, rawExp); err == nil {
				utc := parsed.UTC()
				credExpiresAt = &utc
			}
		}
		if kubeSecretID != "" {
			var previousSecretID string
			_ = tx.QueryRow(ctx, `
				SELECT coalesce(credential_secret_id::text, '') FROM clusters
				WHERE workspace_id = $1 AND id = $2`, workspaceID, *clusterID).Scan(&previousSecretID)
			if previousSecretID != "" && previousSecretID != kubeSecretID {
				if _, err := tx.Exec(ctx, `
					UPDATE secrets SET cleared_at = $2
					WHERE workspace_id = $1 AND id = $3 AND cleared_at IS NULL`,
					workspaceID, now, previousSecretID); err != nil {
					return errUnavailable("")
				}
			}
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET credential_secret_id = $3::uuid,
				       credential_expires_at = coalesce($4, credential_expires_at),
				       ca_cert_pem = coalesce(NULLIF($5,''), ca_cert_pem),
				       updated_at = $6, version = version + 1
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, *clusterID, kubeSecretID, credExpiresAt, caPEM, now); err != nil {
				return errUnavailable("")
			}
		}
	case "verify_cluster":
		if clusterID == nil {
			return nil
		}
		// Node observations are upserted by real node name (ready/schedulable facts).
		nodes, _ := result["nodes"].([]any)
		observed := make([]string, 0, len(nodes))
		for _, raw := range nodes {
			entry, _ := raw.(map[string]any)
			name, _ := entry["name"].(string)
			ready, _ := entry["ready"].(bool)
			if name == "" {
				continue
			}
			observed = append(observed, name)
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET ready = $4, state = CASE WHEN $4 THEN 'ready' ELSE 'not_ready' END,
				       joined_at = coalesce(joined_at, $5), last_observed_at = $5, updated_at = $5,
				       version = version + 1
				WHERE workspace_id = $1 AND cluster_id = $2 AND name = $3 AND state IN ('joining','ready','not_ready')`,
				workspaceID, *clusterID, name, ready, now); err != nil {
				return errUnavailable("")
			}
		}
		// Machine↔node association only trusts the machine-reported node name (init_cluster result): the provable mapping;
		// registered machine names are not fuzzy-matched to node names. Placeholder rows that disagree with the real
		// node name are resolved here, otherwise one machine leaves behind a placeholder forever stuck in not_ready.
		machineID, reportedName := s.reportedNodeName(ctx, tx, *clusterID, operationID)
		if machineID == "" || reportedName == "" {
			return nil
		}
		if indexOf(observed, reportedName) < len(observed) {
			// Rows under this machine that are neither the real node name nor in this observation are legacy placeholders:
			// mark them removed and release the machine link (the unique index allows one machine per node), keeping the
			// row and timeline, without deleting or touching nodes and workloads that really exist in the cluster.
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET state = 'removed', ready = false, removed_at = $4, machine_id = NULL,
				       updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND cluster_id = $2 AND machine_id = $3 AND name <> $5
				  AND state IN ('joining','ready','not_ready')
				  AND NOT (name = ANY($6))`,
				workspaceID, *clusterID, machineID, now, reportedName, observed); err != nil {
				return errUnavailable("")
			}
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET machine_id = $3, updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND cluster_id = $2 AND name = $5
				  AND machine_id IS NULL AND state IN ('joining','ready','not_ready')`,
				workspaceID, *clusterID, machineID, now, reportedName); err != nil {
				return errUnavailable("")
			}
			return nil
		}
		// The name has not been observed in this operation yet (in the create flow verify_cluster runs before control-side observation):
		// rename the placeholder directly to the machine-reported node name; if a row with that name exists, later observation links it.
		if _, err := tx.Exec(ctx, `
			UPDATE cluster_nodes SET name = $3, updated_at = $4, version = version + 1
			WHERE workspace_id = $1 AND cluster_id = $2 AND machine_id = $5
			  AND state IN ('joining','ready','not_ready')
			  AND NOT EXISTS (
				SELECT 1 FROM cluster_nodes other
				WHERE other.cluster_id = $2 AND other.name = $3 AND other.id <> cluster_nodes.id)`,
			workspaceID, *clusterID, reportedName, now, machineID); err != nil {
			return errUnavailable("")
		}
	case "join_node":
		var nodeID *string
		if err := tx.QueryRow(ctx, `SELECT node_id FROM infra_operations WHERE id = $1`, operationID).Scan(&nodeID); err != nil {
			return errUnavailable("")
		}
		nodeName, _ := result["node_name"].(string)
		nodeName = strings.TrimSpace(nodeName)
		if nodeName == "" {
			return nil
		}
		if nodeID == nil {
			// During cluster.create, rename the joined machine's placeholder row to its real node name.
			var machineID *string
			if err := tx.QueryRow(ctx, `SELECT machine_id FROM infra_operation_steps WHERE id = $1`, stepID).Scan(&machineID); err != nil {
				return errUnavailable("")
			}
			if machineID != nil && clusterID != nil {
				if _, err := tx.Exec(ctx, `
					UPDATE cluster_nodes SET name = $3, updated_at = $4, version = version + 1
					WHERE workspace_id = $1 AND cluster_id = $2 AND machine_id = $5
					  AND state IN ('joining','ready','not_ready')
					  AND NOT EXISTS (
						SELECT 1 FROM cluster_nodes other
						WHERE other.cluster_id = $2 AND other.name = $3 AND other.id <> cluster_nodes.id)`,
					workspaceID, *clusterID, nodeName, now, *machineID); err != nil {
					return errUnavailable("")
				}
			}
			return nil
		}
		ready, _ := result["ready"].(bool)
		if _, err := tx.Exec(ctx, `
			UPDATE cluster_nodes SET name = $3, ready = $4,
			       state = CASE WHEN $4 THEN 'ready' ELSE 'not_ready' END,
			       joined_at = coalesce(joined_at, $5), last_observed_at = $5, updated_at = $5,
			       version = version + 1
			WHERE workspace_id = $1 AND id = $2`, workspaceID, *nodeID, nodeName, ready, now); err != nil {
			return errUnavailable("")
		}
	}
	return nil
}
