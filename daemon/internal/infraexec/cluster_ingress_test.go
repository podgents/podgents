package infraexec

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// stepClock advances by a fixed step on each call, letting tests cross wait windows without real waiting.
type stepClock struct {
	current time.Time
	step    time.Duration
}

func newStepClock(step time.Duration) *stepClock {
	return &stepClock{current: time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC), step: step}
}

func (c *stepClock) Now() time.Time {
	value := c.current
	c.current = c.current.Add(c.step)
	return value
}

func notFoundError(message string) error { return errors.New(message) }

// TestInstallIngressColdStartSucceeds verifies that a missing Deployment is not a hard failure and
// waits within a bounded window for the built-in HelmChart image pull to complete.
func TestInstallIngressColdStartSucceeds(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	executor.opts.Now = newStepClock(time.Second).Now
	executor.opts.IngressReadyTimeout = 2 * time.Minute
	deployment := "get deployment traefik -o json"
	runner.queue(deployment,
		fakeReply{err: notFoundError(`Error from server (NotFound): deployments.apps "traefik" not found`)},
		fakeReply{err: notFoundError(`Error from server (NotFound): deployments.apps "traefik" not found`)},
		fakeReply{result: CommandResult{Stdout: `{"status":{"readyReplicas":2,"replicas":2}}`}},
	)
	runner.queue("get helmchart traefik -o json",
		fakeReply{result: CommandResult{Stdout: `{"status":{"jobCreated":"true"}}`}},
		fakeReply{result: CommandResult{Stdout: `{"status":{"jobCreated":"true"}}`}},
	)

	var progress []string
	outcome, failure := executor.installIngress(context.Background(),
		step("install_ingress", map[string]any{"cluster_id": "c1", "ingress_class": "traefik"}),
		func(stage, message string, attributes map[string]any) {
			progress = append(progress, message)
		})
	if failure != nil {
		t.Fatalf("cold start ingress must succeed after the controller appears: %+v", failure)
	}
	if outcome.Result["ready"] != true || outcome.Result["ready_replicas"] != 2 {
		t.Fatalf("ingress result = %+v", outcome.Result)
	}
	if len(progress) == 0 {
		t.Fatalf("cold start wait must report progress while it waits")
	}
	for _, message := range progress {
		if !strings.Contains(message, "等待入口控制器") {
			t.Fatalf("progress message = %q", message)
		}
	}
	// While the resource is missing, only read-only queries are allowed, with no reinstall or cluster changes.
	for _, call := range runner.calls {
		if call.Name == "sh" {
			t.Fatalf("waiting must not reinstall anything: %+v", call)
		}
	}
}

// TestInstallIngressWaitTimeout verifies a bounded timeout failure that keeps the last observed reason.
func TestInstallIngressWaitTimeout(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	executor.opts.Now = newStepClock(2 * time.Minute).Now
	executor.opts.IngressReadyTimeout = 10 * time.Minute
	runner.outputs["get deployment traefik -o json"] = CommandResult{Stdout: `{"status":{"readyReplicas":0,"replicas":1}}`}
	_, failure := executor.installIngress(context.Background(),
		step("install_ingress", map[string]any{"cluster_id": "c1", "ingress_class": "traefik"}), nil)
	if failure == nil || failure.Code != "ingress_wait_timeout" {
		t.Fatalf("ingress wait timeout = %+v", failure)
	}
	if !strings.Contains(failure.Message, "尚未就绪") || !strings.Contains(failure.Message, "10m0s") {
		t.Fatalf("timeout message must keep the last observation and window: %q", failure.Message)
	}
}

// TestInstallIngressForbiddenFailsFast verifies that authorization failures are not treated as slow pulls.
func TestInstallIngressForbiddenFailsFast(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	executor.opts.Now = newStepClock(time.Minute).Now
	runner.fail["get deployment traefik -o json"] = errors.New(`Error from server (Forbidden): deployments.apps "traefik" is forbidden`)
	_, failure := executor.installIngress(context.Background(),
		step("install_ingress", map[string]any{"cluster_id": "c1", "ingress_class": "traefik"}), nil)
	if failure == nil || failure.Code != "ingress_query_forbidden" {
		t.Fatalf("forbidden query = %+v", failure)
	}
}

// TestInstallIngressCanceled verifies that a canceled wait fails instead of returning success.
func TestInstallIngressCanceled(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	executor.opts.Now = newStepClock(time.Second).Now
	runner.outputs["get deployment traefik -o json"] = CommandResult{Stdout: `{"status":{"readyReplicas":0}}`}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, failure := executor.installIngress(ctx,
		step("install_ingress", map[string]any{"cluster_id": "c1", "ingress_class": "traefik"}), nil)
	if failure == nil || failure.Code != "ingress_wait_canceled" {
		t.Fatalf("canceled wait = %+v", failure)
	}
}

func multiNICFacts() SystemFacts {
	facts := rootFacts()
	facts.IPv4Addresses = []string{"192.168.5.15", "192.168.64.8"}
	return facts
}

// TestInstallControlPlaneCoversCandidatesInTLSSAN verifies that multi-NIC hosts put all candidate
// addresses in the TLS SAN, including explicit endpoints.
func TestInstallControlPlaneCoversCandidatesInTLSSAN(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, multiNICFacts())
	_, failure := executor.installControlPlane(context.Background(), step("install_control_plane",
		map[string]any{"cluster_id": "c1", "kubernetes_version": "1.30"}), nil)
	if failure != nil {
		t.Fatalf("install_control_plane failure: %+v", failure)
	}
	execParams := runner.env("INSTALL_K3S_EXEC")
	for _, san := range []string{"--tls-san 192.168.5.15", "--tls-san 192.168.64.8"} {
		if !strings.Contains(execParams, san) {
			t.Fatalf("INSTALL_K3S_EXEC must cover %q: %q", san, execParams)
		}
	}

	executor, runner, _, _ = newTestExecutor(t, multiNICFacts())
	_, failure = executor.installControlPlane(context.Background(), step("install_control_plane",
		map[string]any{"cluster_id": "c1", "kubernetes_version": "1.30",
			"api_server": "https://kube.example.test:6443"}), nil)
	if failure != nil {
		t.Fatalf("install_control_plane failure: %+v", failure)
	}
	if execParams := runner.env("INSTALL_K3S_EXEC"); !strings.Contains(execParams, "--tls-san kube.example.test") {
		t.Fatalf("explicit endpoint must be added to TLS SAN: %q", execParams)
	}
}

// TestInitClusterReturnsReachableCandidates verifies that auto mode reports all candidate addresses
// for the control plane to probe, while explicit mode reports only the given address.
func TestInitClusterReturnsReachableCandidates(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, multiNICFacts())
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
	candidates, _ := outcome.Result["api_server_candidates"].([]string)
	if len(candidates) != 2 || candidates[0] != "https://192.168.5.15:6443" ||
		candidates[1] != "https://192.168.64.8:6443" {
		t.Fatalf("candidates = %+v", outcome.Result["api_server_candidates"])
	}
	if outcome.Result["api_server"] != candidates[0] || outcome.Result["api_server_source"] != "auto" {
		t.Fatalf("auto endpoint = %+v", outcome.Result)
	}

	executor, runner, fs, _ = newTestExecutor(t, multiNICFacts())
	runner.outputs["get --raw /readyz"] = CommandResult{Stdout: "ok"}
	runner.outputs["create token"] = CommandResult{Stdout: "kube-token-value\n"}
	fs.files[k3sNodeToken] = []byte("join-token-value\n")
	fs.files[k3sServerCA] = []byte("ca-value\n")
	if err := executor.writeMarker("c1", "server", "v1.30.5+k3s1"); err != nil {
		t.Fatal(err)
	}
	outcome, failure = executor.initCluster(context.Background(), step("init_cluster",
		map[string]any{"cluster_id": "c1", "kubernetes_version": "1.30",
			"api_server": "192.168.64.8:6443"}), nil)
	if failure != nil {
		t.Fatalf("init_cluster failure: %+v", failure)
	}
	if outcome.Result["api_server"] != "https://192.168.64.8:6443" ||
		outcome.Result["api_server_source"] != "explicit" {
		t.Fatalf("explicit endpoint = %+v", outcome.Result)
	}
	if candidates, _ := outcome.Result["api_server_candidates"].([]string); len(candidates) != 1 {
		t.Fatalf("explicit mode must report exactly the given endpoint: %+v", outcome.Result)
	}
}

// TestParseEndpoint verifies accepted and rejected explicit endpoints: no plaintext, credentials, or paths.
func TestParseEndpoint(t *testing.T) {
	accepted := map[string]string{
		"":                            "",
		"192.168.64.8":                "https://192.168.64.8:6443",
		"192.168.64.8:6443":           "https://192.168.64.8:6443",
		"https://kube.example.test":   "https://kube.example.test:6443",
		"https://kube.example.test/":  "https://kube.example.test:6443",
		"https://kube.example.test:8": "https://kube.example.test:8",
	}
	for raw, want := range accepted {
		_, endpoint, err := parseEndpoint(raw)
		if err != nil || endpoint != want {
			t.Fatalf("parseEndpoint(%q) = %q, %v; want %q", raw, endpoint, err, want)
		}
	}
	rejected := []string{"http://kube.example.test", "https://user:pass@kube.example.test",
		"https://kube.example.test/api", "https://kube.example.test?x=1"}
	for _, raw := range rejected {
		if _, _, err := parseEndpoint(raw); err == nil {
			t.Fatalf("parseEndpoint(%q) must be rejected", raw)
		}
	}
}

// TestDestroyClusterIsIdempotent verifies that a retry cleans leftovers and install markers without
// an uninstall script when components were removed by a previous attempt.
func TestDestroyClusterIsIdempotent(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	if err := executor.writeMarker("c1", "server", "v1.30.5+k3s1"); err != nil {
		t.Fatal(err)
	}
	fs.files["/var/lib/kubelet"] = []byte("dir")
	fs.files["/var/lib/kubelet/marker"] = []byte("x")
	outcome, failure := executor.destroyCluster(context.Background(),
		step("destroy_cluster", map[string]any{"cluster_id": "c1"}), nil)
	if failure != nil {
		t.Fatalf("idempotent destroy failure: %+v", failure)
	}
	if outcome.Result["uninstall_script_ran"] != false || outcome.Result["uninstalled"] != true {
		t.Fatalf("destroy result = %+v", outcome.Result)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("no uninstall script must be executed when components are gone: %v", runner.calls)
	}
	if fs.Exists("/var/lib/kubelet/marker") {
		t.Fatal("retry must still clean leftovers")
	}
}

func TestIngressModesSharedAndExternal(t *testing.T) {
	// Shared NodePort mode disables servicelb and configures NodePort HelmChartConfig.
	executor, runner, fs, _ := newTestExecutor(t, multiNICFacts())
	_, failure := executor.installControlPlane(context.Background(), step("install_control_plane", map[string]any{
		"cluster_id":         "c1",
		"kubernetes_version": "1.30",
		"ingress_mode":       "shared",
	}), nil)
	if failure != nil {
		t.Fatalf("shared control plane install failed: %+v", failure)
	}
	if execParams := runner.env("INSTALL_K3S_EXEC"); !strings.Contains(execParams, "--disable servicelb") {
		t.Fatalf("shared mode must disable servicelb: %q", execParams)
	}

	runner.outputs["get deployment traefik -o json"] = CommandResult{Stdout: `{"status":{"readyReplicas":1,"replicas":1}}`}
	outcome, failure := executor.installIngress(context.Background(), step("install_ingress", map[string]any{
		"cluster_id":         "c1",
		"ingress_mode":       "shared",
		"ingress_http_port":  30080,
		"ingress_https_port": 30443,
		"ingress_class":      "traefik",
	}), nil)
	if failure != nil {
		t.Fatalf("shared install_ingress failed: %+v", failure)
	}
	manifestBytes, ok := fs.files["/var/lib/rancher/k3s/server/manifests/podgents-ingress-config.yaml"]
	if !ok {
		t.Fatal("shared mode must write podgents-ingress-config.yaml")
	}
	manifest := string(manifestBytes)
	if !strings.Contains(manifest, "nodePort: 30080") || !strings.Contains(manifest, "nodePort: 30443") {
		t.Fatalf("unexpected traefik HelmChartConfig manifest:\n%s", manifest)
	}
	upstreams, _ := outcome.Result["upstream_addresses"].([]string)
	if len(upstreams) == 0 || !strings.Contains(strings.Join(upstreams, ","), ":30080") {
		t.Fatalf("shared mode must report upstream_addresses, got %+v", outcome.Result["upstream_addresses"])
	}

	// External mode disables built-in ingress and skips controller installation.
	executor, runner, _, _ = newTestExecutor(t, rootFacts())
	_, failure = executor.installControlPlane(context.Background(), step("install_control_plane", map[string]any{
		"cluster_id":         "c1",
		"kubernetes_version": "1.30",
		"ingress_mode":       "external",
	}), nil)
	if failure != nil {
		t.Fatalf("external control plane install failed: %+v", failure)
	}
	if execParams := runner.env("INSTALL_K3S_EXEC"); !strings.Contains(execParams, "--disable traefik") {
		t.Fatalf("external mode must disable traefik: %q", execParams)
	}
	outcome, failure = executor.installIngress(context.Background(), step("install_ingress", map[string]any{
		"cluster_id":    "c1",
		"ingress_mode":  "external",
		"ingress_class": "nginx-custom",
	}), nil)
	if failure != nil {
		t.Fatalf("external install_ingress failed: %+v", failure)
	}
	if outcome.Result["skipped_builtin"] != true || outcome.Result["ingress_class"] != "nginx-custom" {
		t.Fatalf("external install_ingress result = %+v", outcome.Result)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("external install_ingress must skip kubectl wait, got calls: %+v", runner.calls)
	}
}
