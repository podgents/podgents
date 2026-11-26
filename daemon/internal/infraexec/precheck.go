package infraexec

import (
	"context"
	"fmt"
	"strings"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// precheck verifies the system, resources, ports, and existing components before installation.
//
// Checks are ordered from least to most recoverable:
// platform/arch → privileges → existing components → resources → ports.
// Any existing Kubernetes component is rejected: the platform does not
// overwrite or reinstall an existing cluster.
func (e *stepExecutor) precheck(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	progress = orNoop(progress)
	progress(step.Name, "采集本机系统事实", nil)
	facts, err := e.opts.Probe()
	if err != nil {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "probe_failed",
			Message: "无法采集本机信息：" + err.Error()}
	}
	requirements := mapParam(step.Params, "requirements")
	allowedOS := stringParam(requirements, "os")
	if allowedOS == "" {
		allowedOS = "linux"
	}
	if !strings.EqualFold(facts.GOOS, allowedOS) {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "os_not_supported",
			Message: fmt.Sprintf("本机系统是 %s，自建集群只支持 %s", facts.GOOS, allowedOS)}
	}
	allowedArch := stringList(requirements, "arch")
	if len(allowedArch) > 0 && !contains(allowedArch, facts.GOARCH) {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "arch_not_supported",
			Message: fmt.Sprintf("本机架构 %s 不在支持范围 %s", facts.GOARCH, strings.Join(allowedArch, "/"))}
	}
	if facts.EffectiveUID != 0 {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "privilege_required",
			Message: "集群安装与卸载需要 root 权限。本机没有以 root 运行的特权执行单元；" +
				"请在该机器上以 root 执行 `podgents-daemon service install --infra-executor` 后重试" +
				"（该单元只执行固定的集群安装步骤，主 Daemon 与工具进程保持非 root）"}
	}
	cluster := mapParam(step.Params, "cluster")
	distribution := normalizeDistribution(stringParam(cluster, "distribution"))
	if !isSupportedDistribution(distribution) {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "distribution_not_supported",
			Message: "本机执行器不支持集群发行版 " + distribution + "，支持：k3s、rke2"}
	}
	// The executor only installs pinned releases; versions outside the matrix fail before installation.
	requestedVersion := stringParam(cluster, "kubernetes_version")
	if _, ok := resolveDistroVersion(distribution, requestedVersion); !ok {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "kubernetes_version_not_available",
			Message: fmt.Sprintf("本机执行器没有 %s 的 Kubernetes %s 固定发行版", distribution, requestedVersion)}
	}
	if len(facts.ExistingComponents) > 0 {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "existing_kubernetes_component",
			Message: "本机已有 Kubernetes 组件（" + strings.Join(facts.ExistingComponents, "、") +
				"）：平台不覆盖、不重装，请使用另一台空机器或改用纳管已有集群"}
	}
	if minCPU, ok := intParam(requirements, "min_cpu_millicores"); ok && facts.CPUMillicores < minCPU {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "insufficient_cpu",
			Message: fmt.Sprintf("CPU 不足：需要至少 %d 毫核，本机 %d 毫核", minCPU, facts.CPUMillicores)}
	}
	if minMemory, ok := requirements["min_memory_bytes"].(float64); ok && facts.MemoryBytes < int64(minMemory) {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "insufficient_memory",
			Message: fmt.Sprintf("内存不足：需要至少 %d 字节，本机 %d 字节", int64(minMemory), facts.MemoryBytes)}
	}
	if minDisk, ok := requirements["min_disk_bytes"].(float64); ok && facts.DiskFreeBytes < int64(minDisk) {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "insufficient_disk",
			Message: fmt.Sprintf("磁盘可用空间不足：需要至少 %d 字节，/var/lib 可用 %d 字节",
				int64(minDisk), facts.DiskFreeBytes)}
	}
	progress(step.Name, "检查端口占用", map[string]any{"ports": intList(requirements, "required_ports")})
	inUse := make([]int, 0)
	for _, port := range intList(requirements, "required_ports") {
		if !portAvailable(port) {
			inUse = append(inUse, port)
		}
	}
	if len(inUse) > 0 {
		return StepOutcome{}, &Failure{Stage: step.Name, Code: "port_in_use",
			Message: fmt.Sprintf("以下端口已被占用，无法组建集群：%v", inUse)}
	}
	result := map[string]any{
		"supported": true,
		"facts": map[string]any{
			"os": facts.GOOS, "arch": facts.GOARCH, "cpu_millicores": facts.CPUMillicores,
			"memory_bytes": facts.MemoryBytes, "disk_free_bytes": facts.DiskFreeBytes,
			"hostname": facts.Hostname, "primary_ip": facts.PrimaryIP,
			"ipv4_addresses": facts.IPv4Addresses, "kernel_release": facts.KernelRelease,
		},
		"distribution":       distribution,
		"kubernetes_version": stringParam(cluster, "kubernetes_version"),
		"role":               stringParam(step.Params, "role"),
	}
	return StepOutcome{Result: result}, nil
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}
