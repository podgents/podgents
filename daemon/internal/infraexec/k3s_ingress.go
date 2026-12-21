package infraexec

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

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
