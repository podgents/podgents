package infraexec

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRKE2WorkerDestroyUsesRKE2UninstallScript(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	if err := executor.writeMarkerDistro("c-rke2", distroRKE2, "agent", "v1.30.14+rke2r4"); err != nil {
		t.Fatal(err)
	}
	fs.files[rke2Uninstall] = []byte("#!/bin/sh\n")
	fs.files[rke2ConfigPath] = []byte("server: https://10.0.0.1:9345\n")

	out, failure := executor.destroyCluster(context.Background(), step("destroy_cluster", map[string]any{
		"cluster_id":   "c-rke2",
		"distribution": "rke2",
		"node_name":    "worker-1",
	}), nil)
	if failure != nil {
		t.Fatalf("rke2 worker destroy failed: %+v", failure)
	}
	if !runner.has(rke2Uninstall) {
		t.Fatalf("rke2 worker destroy must invoke %s, calls=%v", rke2Uninstall, runner.calls)
	}
	if out.Result["uninstalled"] != true || out.Result["uninstall_script_ran"] != true {
		t.Fatalf("unexpected destroy result: %+v", out.Result)
	}
}

func TestFailedRKE2InstallCleansConfigAndAllowsDestroyWhenUninstalled(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	runner.fail["enable --now rke2-server.service"] = errors.New("systemd start failed")

	_, failure := executor.installControlPlane(context.Background(), step("install_control_plane", map[string]any{
		"cluster_id":         "c-fail",
		"distribution":       "rke2",
		"kubernetes_version": "1.30",
		"ingress_mode":       "shared",
	}), nil)
	if failure == nil {
		t.Fatal("expected install_control_plane failure")
	}
	if fs.Exists(rke2ConfigPath) {
		t.Fatalf("failed RKE2 control-plane install must remove %s", rke2ConfigPath)
	}
	manifestPath := sharedIngressManifestPath(distroRKE2)
	if fs.Exists(manifestPath) {
		t.Fatalf("failed RKE2 control-plane install must remove %s", manifestPath)
	}

	// Destroying a cluster where nothing remains installed must succeed when allow_uninstalled=true.
	out, destroyErr := executor.destroyCluster(context.Background(), step("destroy_cluster", map[string]any{
		"cluster_id":        "c-fail",
		"allow_uninstalled": true,
	}), nil)
	if destroyErr != nil {
		t.Fatalf("allow_uninstalled destroy failed: %+v", destroyErr)
	}
	if out.Result["not_installed"] != true {
		t.Fatalf("expected not_installed=true, got %+v", out.Result)
	}

	// Without a marker, allow_uninstalled must still refuse when unmanaged components exist.
	fs.files["/usr/local/bin/rke2"] = []byte("bin")
	_, refused := executor.destroyCluster(context.Background(), step("destroy_cluster", map[string]any{
		"cluster_id":        "c-unmanaged",
		"allow_uninstalled": true,
	}), nil)
	if refused == nil || refused.Code != "not_managed_by_platform" {
		t.Fatalf("expected not_managed_by_platform when binaries exist without marker, got %+v", refused)
	}
}

func TestApplyControlPlaneRBACRotatesTokenWhenRequested(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	if err := executor.writeMarker("c-rot", "server", "v1.30.5+k3s1"); err != nil {
		t.Fatal(err)
	}
	fs.files[k3sServerCA] = []byte("CA-PEM-DATA")
	runner.outputs["create token"] = CommandResult{Stdout: "rotated-sa-token\n"}

	out, failure := executor.applyControlPlaneRBAC(context.Background(), step("apply_control_plane_rbac", map[string]any{
		"cluster_id":   "c-rot",
		"rotate_token": true,
	}), nil)
	if failure != nil {
		t.Fatalf("applyControlPlaneRBAC rotate failed: %+v", failure)
	}
	if out.Secrets["kube_token"] != "rotated-sa-token" {
		t.Fatalf("expected rotated kube_token secret, got %+v", out.Secrets)
	}
	if out.Result["ca_cert_pem"] != "CA-PEM-DATA" {
		t.Fatalf("expected ca_cert_pem in result, got %+v", out.Result)
	}
	if _, ok := out.Result["kube_token_expires_at"].(string); !ok {
		t.Fatalf("expected kube_token_expires_at in result, got %+v", out.Result)
	}
}

func TestHAControlPlaneJoinForwardsCIDRAndIngressMode(t *testing.T) {
	k3sExec, k3sRunner, _, _ := newTestExecutor(t, rootFacts())
	_, failure := k3sExec.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id":         "c-ha-k3s",
		"distribution":       "k3s",
		"role":               "control_plane",
		"api_server":         "https://10.0.0.11:6443",
		"join_token":         "tok",
		"kubernetes_version": "1.30",
		"pod_cidr":           "10.52.0.0/16",
		"service_cidr":       "10.53.0.0/16",
		"ingress_mode":       "external",
		"mirror":             "cn",
	}), nil)
	if failure != nil {
		t.Fatalf("k3s HA CP join failed: %+v", failure)
	}
	execEnv := k3sRunner.env("INSTALL_K3S_EXEC")
	for _, want := range []string{"--cluster-cidr 10.52.0.0/16", "--service-cidr 10.53.0.0/16", "--disable traefik"} {
		if !strings.Contains(execEnv, want) {
			t.Fatalf("k3s HA CP join missing %q in %q", want, execEnv)
		}
	}
	if k3sRunner.env("INSTALL_K3S_MIRROR") != "cn" {
		t.Fatalf("k3s HA CP join mirror = %q", k3sRunner.env("INSTALL_K3S_MIRROR"))
	}

	rke2Exec, _, rke2FS, _ := newTestExecutor(t, rootFacts())
	_, failure = rke2Exec.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id":         "c-ha-rke2",
		"distribution":       "rke2",
		"role":               "control_plane",
		"api_server":         "https://10.0.0.11:6443",
		"join_token":         "tok",
		"kubernetes_version": "1.30",
		"pod_cidr":           "10.62.0.0/16",
		"service_cidr":       "10.63.0.0/16",
		"ingress_mode":       "external",
	}), nil)
	if failure != nil {
		t.Fatalf("rke2 HA CP join failed: %+v", failure)
	}
	cfg, _ := rke2FS.ReadFile(rke2ConfigPath)
	for _, want := range []string{"cluster-cidr: 10.62.0.0/16", "service-cidr: 10.63.0.0/16", "- rke2-ingress-nginx"} {
		if !strings.Contains(string(cfg), want) {
			t.Fatalf("rke2 HA CP config missing %q in:\n%s", want, string(cfg))
		}
	}
}

func TestVirtualNetworkInterfaceFilteringAndUninstallNode(t *testing.T) {
	virtuals := []string{"docker0", "cni0", "virbr0", "br-0123456789ab", "flannel.1", "veth99", "cali123", "kube-ipvs0"}
	for _, name := range virtuals {
		if !isVirtualNetworkInterface(name) {
			t.Fatalf("isVirtualNetworkInterface(%q) = false, want true", name)
		}
	}
	physicals := []string{"eth0", "ens3", "enp0s3", "bond0", "wlan0"}
	for _, name := range physicals {
		if isVirtualNetworkInterface(name) {
			t.Fatalf("isVirtualNetworkInterface(%q) = true, want false", name)
		}
	}

	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	if err := executor.writeMarker("c-rm", "agent", "v1.30.5+k3s1"); err != nil {
		t.Fatal(err)
	}
	fs.files[k3sAgentUninstall] = []byte("#!/bin/sh\n")
	out, failure := executor.run(context.Background(), step("uninstall_node", map[string]any{
		"cluster_id":   "c-rm",
		"distribution": "k3s",
		"node_name":    "worker-1",
	}), nil)
	if failure != nil {
		t.Fatalf("uninstall_node failed: %+v", failure)
	}
	if !runner.has(k3sAgentUninstall) || out.Result["uninstalled"] != true {
		t.Fatalf("uninstall_node calls=%v result=%+v", runner.calls, out.Result)
	}
}
