package infraexec

import (
	"context"
	"encoding/json"
	"errors"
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
