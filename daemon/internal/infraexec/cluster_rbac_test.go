package infraexec

import (
	"context"
	"strings"
	"testing"
)

// TestRBACManifestCoversRealOperations verifies the RBAC manifest covers real call sites
// (pods/log, metrics.k8s.io, nodes delete) and contains no cluster-admin or wildcard resources/verbs.
func TestRBACManifestCoversRealOperations(t *testing.T) {
	required := []string{
		"resources: [\"pods/log\"]",
		"apiGroups: [\"metrics.k8s.io\"]",
		"resources: [\"nodes\"]\n    verbs: [\"get\", \"list\", \"patch\", \"delete\"]",
		"resources: [\"pods/eviction\"]",
		"resources: [\"pods/exec\"]\n    verbs: [\"create\"]",
		"resources: [\"services\", \"secrets\"]\n    verbs: [\"delete\"]",
		"resources: [\"deployments\"]\n    verbs: [\"delete\"]",
	}
	for _, pattern := range required {
		if !strings.Contains(rbacManifest, pattern) {
			t.Fatalf("RBAC manifest is missing %q:\n%s", pattern, rbacManifest)
		}
	}
	for _, forbidden := range []string{"cluster-admin", "resources: [\"*\"]", "verbs: [\"*\"]", "apiGroups: [\"*\"]"} {
		if strings.Contains(rbacManifest, forbidden) {
			t.Fatalf("RBAC manifest must stay minimal, found %q", forbidden)
		}
	}
}

// TestApplyControlPlaneRBACRequiresPlatformMarker verifies that a machine without the platform install marker
// cannot write the platform control-plane identity into the cluster.
func TestApplyControlPlaneRBACRequiresPlatformMarker(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.applyControlPlaneRBAC(context.Background(),
		step("apply_control_plane_rbac", map[string]any{"cluster_id": "c1"}), nil)
	if failure == nil || failure.Code != "not_installed_by_platform" {
		t.Fatalf("failure = %+v, want not_installed_by_platform", failure)
	}
	if runner.has("kubectl apply") {
		t.Fatal("no kubectl call may happen without the platform install marker")
	}
}

// TestApplyControlPlaneRBACIsIdempotentApply verifies the RBAC update path for existing clusters:
// repeated runs apply the same manifest, and results report the manifest version for traceability.
func TestApplyControlPlaneRBACIsIdempotentApply(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	if err := executor.writeMarker("c1", "server", "v1.30.5+k3s1"); err != nil {
		t.Fatal(err)
	}
	runner.outputs["kubectl apply"] = CommandResult{Stdout: "serviceaccount/podgents-controlplane configured\n"}

	for attempt := 0; attempt < 2; attempt++ {
		outcome, failure := executor.applyControlPlaneRBAC(context.Background(),
			step("apply_control_plane_rbac", map[string]any{"cluster_id": "c1"}), nil)
		if failure != nil {
			t.Fatalf("attempt %d failure: %+v", attempt, failure)
		}
		if outcome.Result["rbac_version"] != rbacManifestVersion || outcome.Result["applied"] != true {
			t.Fatalf("attempt %d result = %+v", attempt, outcome.Result)
		}
	}
	if !runner.has("kubectl apply -f -") {
		t.Fatal("expected kubectl apply -f - to be invoked")
	}
	var applied int
	for _, call := range runner.calls {
		if strings.Contains(strings.Join(call.Args, " "), "apply") && strings.Contains(call.Stdin, "pods/log") {
			applied++
		}
	}
	if applied != 2 {
		t.Fatalf("manifest was applied %d times, want 2", applied)
	}
	if !fs.Exists(executor.markerPath("c1", "server")) {
		t.Fatal("applying RBAC must not touch the install marker")
	}
}

// TestInitClusterReportsRBACVersion verifies cluster records report which RBAC manifest version was installed.
func TestInitClusterReportsRBACVersion(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	runner.outputs["get --raw /readyz"] = CommandResult{Stdout: "ok"}
	runner.outputs["create token"] = CommandResult{Stdout: "kube-token-value\n"}
	fs.files[k3sNodeToken] = []byte("join-token-value\n")
	fs.files[k3sServerCA] = []byte("ca-value\n")
	if err := executor.writeMarker("c1", "server", "v1.30.5+k3s1"); err != nil {
		t.Fatal(err)
	}
	outcome, failure := executor.initCluster(context.Background(), step("init_cluster",
		map[string]any{"cluster_id": "c1", "kubernetes_version": "1.30"}), nil)
	if failure != nil {
		t.Fatalf("init_cluster failure: %+v", failure)
	}
	if outcome.Result["rbac_version"] != rbacManifestVersion {
		t.Fatalf("rbac_version = %v, want %s", outcome.Result["rbac_version"], rbacManifestVersion)
	}
	if !runner.has("kubectl apply -f -") {
		t.Fatal("init_cluster must apply the control plane RBAC manifest")
	}
}
