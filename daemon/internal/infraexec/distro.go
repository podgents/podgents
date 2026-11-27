package infraexec

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
)

const (
	distroK3s  = "k3s"
	distroRKE2 = "rke2"

	rke2Binary         = "/usr/local/bin/rke2"
	rke2Kubectl        = "/var/lib/rancher/rke2/bin/kubectl"
	rke2Kubeconfig     = "/etc/rancher/rke2/rke2.yaml"
	rke2ConfigPath     = "/etc/rancher/rke2/config.yaml"
	rke2NodeToken      = "/var/lib/rancher/rke2/server/node-token"
	rke2ServerCA       = "/var/lib/rancher/rke2/server/tls/server-ca.crt"
	rke2Uninstall      = "/usr/local/bin/rke2-uninstall.sh"
	rke2AgentUninstall = "/usr/local/bin/rke2-agent-uninstall.sh"

	k3sOfficialScriptURL  = "https://get.k3s.io"
	k3sChinaScriptURL     = "https://rancher-mirror.rancher.cn/k3s/k3s-install.sh"
	rke2OfficialScriptURL = "https://get.rke2.io"
	rke2ChinaScriptURL    = "https://rancher-mirror.rancher.cn/rke2/install.sh"
)

var (
	// k3sReleases maps Kubernetes minor versions to pinned k3s releases.
	k3sReleases = map[string]string{
		"1.29": "v1.29.15+k3s1",
		"1.30": "v1.30.5+k3s1",
		"1.31": "v1.31.14+k3s1",
	}

	// rke2Releases maps Kubernetes minor versions to pinned RKE2 releases.
	rke2Releases = map[string]string{
		"1.29": "v1.29.15+rke2r1",
		"1.30": "v1.30.14+rke2r4",
		"1.31": "v1.31.14+rke2r2",
	}

	rke2Leftovers = []string{"/var/lib/kubelet", "/etc/cni", "/opt/cni", "/var/lib/cni", "/etc/rancher/rke2", "/var/lib/rancher/rke2"}
)

// normalizeDistribution normalizes an optional cluster distribution, defaulting to k3s.
func normalizeDistribution(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return distroK3s
	}
	return trimmed
}

// isSupportedDistribution reports whether the local executor can install or join the distribution.
func isSupportedDistribution(distribution string) bool {
	return distribution == distroK3s || distribution == distroRKE2
}

// resolveK3sVersion maps a control plane minor version to a pinned k3s release.
func resolveK3sVersion(requested string) (string, bool) {
	return resolveDistroVersion(distroK3s, requested)
}

// resolveDistroVersion maps a minor version string to a pinned release for the given distribution.
func resolveDistroVersion(distribution, requested string) (string, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(requested), "v")
	parts := strings.SplitN(trimmed, ".", 3)
	if len(parts) < 2 {
		return "", false
	}
	minor := "1." + strings.TrimLeft(parts[1], "0")
	if minor == "1." {
		return "", false
	}
	switch normalizeDistribution(distribution) {
	case distroK3s:
		version, ok := k3sReleases[minor]
		return version, ok
	case distroRKE2:
		version, ok := rke2Releases[minor]
		return version, ok
	default:
		return "", false
	}
}

// resolveInstallScriptURL selects the installer script URL for a distribution and optional mirror.
func (e *stepExecutor) resolveInstallScriptURL(distribution, mirror string) string {
	switch normalizeDistribution(distribution) {
	case distroRKE2:
		if mirror == "cn" {
			return rke2ChinaScriptURL
		}
		return rke2OfficialScriptURL
	default:
		if mirror == "cn" {
			return k3sChinaScriptURL
		}
		if strings.TrimSpace(e.opts.Versions.InstallScriptURL) != "" {
			return e.opts.Versions.InstallScriptURL
		}
		return k3sOfficialScriptURL
	}
}

// kubectlArgs returns the command name, leading args, and kubeconfig env for a distribution.
func kubectlCommandFor(distribution string) (binary string, prefix []string, kubeconfig string) {
	if normalizeDistribution(distribution) == distroRKE2 {
		return rke2Kubectl, nil, rke2Kubeconfig
	}
	return k3sBinary, []string{"kubectl"}, k3sKubeconfig
}

// rke2SupervisorURL converts an API server URL (typically :6443) to the RKE2 supervisor join URL (:9345).
func rke2SupervisorURL(apiServer string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(apiServer))
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("invalid api_server %q", apiServer)
	}
	return "https://" + net.JoinHostPort(parsed.Hostname(), "9345"), nil
}

// buildRKE2Config renders /etc/rancher/rke2/config.yaml for server or agent installation.
func buildRKE2Config(sans []string, podCIDR, serviceCIDR, serverURL, token string, disable ...string) string {
	var b strings.Builder
	if serverURL != "" {
		b.WriteString("server: ")
		b.WriteString(serverURL)
		b.WriteByte('\n')
	}
	if token != "" {
		b.WriteString("token: ")
		b.WriteString(token)
		b.WriteByte('\n')
	}
	if len(sans) > 0 {
		b.WriteString("tls-san:\n")
		for _, san := range sans {
			b.WriteString("  - ")
			b.WriteString(san)
			b.WriteByte('\n')
		}
	}
	if podCIDR != "" {
		b.WriteString("cluster-cidr: ")
		b.WriteString(podCIDR)
		b.WriteByte('\n')
	}
	if serviceCIDR != "" {
		b.WriteString("service-cidr: ")
		b.WriteString(serviceCIDR)
		b.WriteByte('\n')
	}
	if len(disable) > 0 {
		b.WriteString("disable:\n")
		for _, item := range disable {
			if strings.TrimSpace(item) != "" {
				b.WriteString("  - ")
				b.WriteString(strings.TrimSpace(item))
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// hasExistingComponents reports whether k3s or rke2 components already exist on disk.
func (e *stepExecutor) hasExistingComponents() bool {
	paths := []string{k3sKubeconfig, k3sBinary, rke2Kubeconfig, rke2Binary}
	for _, p := range paths {
		if e.opts.FS.Exists(p) {
			return true
		}
	}
	return false
}

// findServerMarker loads the server marker for a cluster, returning its distribution (defaulting to k3s).
func (e *stepExecutor) findServerMarker(clusterID string) (installMarker, bool) {
	marker, ok := e.readMarker(clusterID, "server")
	if !ok {
		return installMarker{}, false
	}
	if marker.Distribution == "" {
		marker.Distribution = distroK3s
	}
	return marker, true
}

// scriptPath returns the local path where the downloaded installer script is stored.
func (e *stepExecutor) scriptPath(clusterID, distribution string) string {
	return filepath.Join(e.opts.DataDir, "infra", clusterID+"."+normalizeDistribution(distribution)+".install.sh")
}
