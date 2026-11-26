package infraexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// fakeRunner records commands and returns preset results; tests use it to verify
// step order and failure handling, not real k3s installation outcomes.
type fakeReply struct {
	result CommandResult
	err    error
}

type fakeRunner struct {
	calls    []Command
	outputs  map[string]CommandResult
	fail     map[string]error
	sequence map[string][]fakeReply
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{outputs: map[string]CommandResult{}, fail: map[string]error{},
		sequence: map[string][]fakeReply{}}
}

// queue returns successive results for the same command, covering cold-start
// observations that transition from missing to ready.
func (f *fakeRunner) queue(key string, replies ...fakeReply) {
	f.sequence[key] = replies
}

func (f *fakeRunner) key(command Command) string {
	if len(command.Args) > 0 {
		return command.Name + " " + strings.Join(command.Args, " ")
	}
	return command.Name
}

func (f *fakeRunner) Run(_ context.Context, command Command) (CommandResult, error) {
	f.calls = append(f.calls, command)
	key := f.key(command)
	if replies, ok := f.sequence[key]; ok && len(replies) > 0 {
		reply := replies[0]
		f.sequence[key] = replies[1:]
		return f.reply(reply)
	}
	for pattern, replies := range f.sequence {
		if len(replies) > 0 && strings.Contains(key, pattern) {
			f.sequence[pattern] = replies[1:]
			return f.reply(replies[0])
		}
	}
	if err, ok := f.fail[key]; ok {
		return CommandResult{ExitCode: 1, Stderr: err.Error()}, err
	}
	for pattern, err := range f.fail {
		if strings.Contains(key, pattern) {
			return CommandResult{ExitCode: 1, Stderr: err.Error()}, err
		}
	}
	for pattern, result := range f.outputs {
		if strings.Contains(key, pattern) {
			return result, nil
		}
	}
	return CommandResult{}, nil
}

func (f *fakeRunner) reply(reply fakeReply) (CommandResult, error) {
	if reply.err == nil {
		return reply.result, nil
	}
	result := reply.result
	if result.Stderr == "" {
		result.Stderr = reply.err.Error()
	}
	return result, reply.err
}

func (f *fakeRunner) has(substr string) bool {
	for _, call := range f.calls {
		if strings.Contains(f.key(call), substr) {
			return true
		}
	}
	return false
}

func (f *fakeRunner) env(key string) string {
	for _, call := range f.calls {
		for _, entry := range call.Env {
			if strings.HasPrefix(entry, key+"=") {
				return strings.TrimPrefix(entry, key+"=")
			}
		}
	}
	return ""
}

// memFS is an in-memory filesystem stand-in so tests do not write to /etc or /var/lib.
type memFS struct {
	files map[string][]byte
}

func newMemFS() *memFS { return &memFS{files: map[string][]byte{}} }

func (m *memFS) ReadFile(path string) ([]byte, error) {
	payload, ok := m.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return payload, nil
}

func (m *memFS) WriteFile(path string, data []byte, _ os.FileMode) error {
	m.files[path] = data
	return nil
}

func (m *memFS) MkdirAll(string, os.FileMode) error { return nil }

func (m *memFS) Remove(path string) error {
	delete(m.files, path)
	return nil
}

func (m *memFS) RemoveAll(path string) error {
	for key := range m.files {
		if strings.HasPrefix(key, path) {
			delete(m.files, key)
		}
	}
	return nil
}

func (m *memFS) Exists(path string) bool {
	_, ok := m.files[path]
	return ok
}

type fakeDownloader struct {
	payload []byte
	err     error
	calls   int
}

func (f *fakeDownloader) Download(context.Context, string) ([]byte, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.payload == nil {
		return []byte(strings.Repeat("# install script\n", 64)), nil
	}
	return f.payload, nil
}

// newTestExecutor builds an executor with fakes; each test case supplies its own
// system facts through probe.
func newTestExecutor(t *testing.T, facts SystemFacts) (*stepExecutor, *fakeRunner, *memFS, *fakeDownloader) {
	t.Helper()
	runner := newFakeRunner()
	fs := newMemFS()
	downloader := &fakeDownloader{}
	executor := &stepExecutor{opts: Options{
		DataDir:        t.TempDir(),
		Runner:         runner,
		FS:             fs,
		Downloader:     downloader,
		CommandTimeout: time.Minute,
		RetryInterval:  time.Millisecond,
		Versions:       Versions{K3s: "v1.30.5+k3s1", InstallScriptURL: "https://get.k3s.io"},
		Probe:          func() (SystemFacts, error) { return facts, nil },
		Now:            func() time.Time { return time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC) },
	}}
	return executor, runner, fs, downloader
}

func rootFacts() SystemFacts {
	return SystemFacts{
		GOOS: "linux", GOARCH: "amd64", EffectiveUID: 0,
		CPUMillicores: 4000, MemoryBytes: 8 << 30, DiskFreeBytes: 50 << 30,
		Hostname: "node-1", PrimaryIP: "10.0.0.11",
	}
}

func step(name string, params map[string]any) *controlplane.InfraStep {
	return &controlplane.InfraStep{StepID: "step-1", OperationID: "op-1", Name: name, Params: params}
}

// TestPrecheckRejectsUnsupportedSystems verifies that unsupported machines fail
// before installation, with no partial install.
func TestPrecheckRejectsUnsupportedSystems(t *testing.T) {
	params := map[string]any{
		"role": "control_plane",
		"requirements": map[string]any{
			"os": "linux", "arch": []any{"amd64", "arm64"},
			"min_cpu_millicores": float64(2000),
			"min_memory_bytes":   float64(2 << 30),
			"min_disk_bytes":     float64(10 << 30),
			"required_ports":     []any{},
		},
		"cluster": map[string]any{"kubernetes_version": "1.30"},
	}
	cases := []struct {
		name  string
		facts SystemFacts
		code  string
	}{
		{"非 Linux", SystemFacts{GOOS: "darwin", GOARCH: "arm64", EffectiveUID: 0}, "os_not_supported"},
		{"架构不支持", SystemFacts{GOOS: "linux", GOARCH: "s390x", EffectiveUID: 0}, "arch_not_supported"},
		{"非 root", SystemFacts{GOOS: "linux", GOARCH: "amd64", EffectiveUID: 1000}, "privilege_required"},
		{"已有组件", func() SystemFacts {
			facts := rootFacts()
			facts.ExistingComponents = []string{"/usr/local/bin/k3s"}
			return facts
		}(), "existing_kubernetes_component"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			executor, _, _, _ := newTestExecutor(t, testCase.facts)
			_, failure := executor.precheck(context.Background(), step("precheck", params), nil)
			if failure == nil || failure.Code != testCase.code {
				t.Fatalf("precheck failure = %+v, want %s", failure, testCase.code)
			}
		})
	}

	// Versions outside the support matrix fail during precheck, not halfway
	// through installation.
	unsupportedVersion := map[string]any{
		"role":         "control_plane",
		"requirements": params["requirements"],
		"cluster":      map[string]any{"kubernetes_version": "1.28"},
	}
	executor, _, _, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.precheck(context.Background(), step("precheck", unsupportedVersion), nil)
	if failure == nil || failure.Code != "kubernetes_version_not_available" {
		t.Fatalf("unsupported version failure = %+v", failure)
	}

	// Supported machines pass precheck and return verifiable facts.
	executor, _, _, _ = newTestExecutor(t, rootFacts())
	outcome, failure := executor.precheck(context.Background(), step("precheck", params), nil)
	if failure != nil {
		t.Fatalf("precheck unexpected failure: %+v", failure)
	}
	if outcome.Result["supported"] != true {
		t.Fatalf("precheck result = %+v", outcome.Result)
	}
}

// TestInstallControlPlaneRefusesToOverwrite verifies that existing clusters are
// neither reinstalled nor overwritten.
func TestInstallControlPlaneRefusesToOverwrite(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	fs.files[k3sKubeconfig] = []byte("existing kubeconfig")
	_, failure := executor.installControlPlane(context.Background(),
		step("install_control_plane", map[string]any{"cluster_id": "c1", "kubernetes_version": "1.30"}), nil)
	if failure == nil || failure.Code != "existing_kubernetes_component" {
		t.Fatalf("install over existing component = %+v", failure)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("must not run any command when components exist: %v", runner.calls)
	}
}

// TestInstallAndInitCluster covers control-plane installation and production of
// the join token and control-plane credentials.
func TestInstallAndInitCluster(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	runner.outputs["get --raw /readyz"] = CommandResult{Stdout: "ok"}
	runner.outputs["create token"] = CommandResult{Stdout: "kube-token-value\n"}

	outcome, failure := executor.installControlPlane(context.Background(), step("install_control_plane",
		map[string]any{"cluster_id": "c1", "kubernetes_version": "1.30", "pod_cidr": "10.42.0.0/16"}), nil)
	if failure != nil {
		t.Fatalf("install_control_plane failure: %+v", failure)
	}
	if outcome.Result["installed"] != true || outcome.Result["version"] != "v1.30.5+k3s1" {
		t.Fatalf("install result = %+v", outcome.Result)
	}
	if runner.env("INSTALL_K3S_VERSION") != "v1.30.5+k3s1" {
		t.Fatalf("install version env = %q", runner.env("INSTALL_K3S_VERSION"))
	}
	if !strings.Contains(runner.env("INSTALL_K3S_EXEC"), "--tls-san 10.0.0.11") {
		t.Fatalf("install exec must pin API certificate SAN: %q", runner.env("INSTALL_K3S_EXEC"))
	}
	if !strings.Contains(runner.env("INSTALL_K3S_EXEC"), "--cluster-cidr 10.42.0.0/16") {
		t.Fatalf("install exec must carry pod cidr: %q", runner.env("INSTALL_K3S_EXEC"))
	}
	markerPath := filepath.Join(executor.opts.DataDir, "infra", "c1.server.json")
	if !fs.Exists(markerPath) {
		t.Fatalf("install must record a marker file")
	}

	fs.files[k3sNodeToken] = []byte("join-token-value\n")
	fs.files[k3sServerCA] = []byte("CA-PEM")
	initOutcome, failure := executor.initCluster(context.Background(),
		step("init_cluster", map[string]any{"cluster_id": "c1", "kubernetes_version": "1.30"}), nil)
	if failure != nil {
		t.Fatalf("init_cluster failure: %+v", failure)
	}
	if initOutcome.Result["api_server"] != "https://10.0.0.11:6443" {
		t.Fatalf("api_server = %v", initOutcome.Result["api_server"])
	}
	if initOutcome.Secrets["join_token"] != "join-token-value" {
		t.Fatalf("join token secret = %q", initOutcome.Secrets["join_token"])
	}
	if initOutcome.Secrets["kube_token"] != "kube-token-value" {
		t.Fatalf("kube token secret = %q", initOutcome.Secrets["kube_token"])
	}
	if !runner.has("apply -f -") {
		t.Fatalf("init_cluster must create the control plane identity: %v", runner.calls)
	}
}

// TestInitClusterRequiresMarker verifies credentials are not generated for
// clusters not installed by the platform.
func TestInitClusterRequiresMarker(t *testing.T) {
	executor, _, _, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.initCluster(context.Background(),
		step("init_cluster", map[string]any{"cluster_id": "unknown"}), nil)
	if failure == nil || failure.Code != "not_installed_by_platform" {
		t.Fatalf("init without marker = %+v", failure)
	}
}

// TestJoinNodeRequiresToken covers a missing join token and a successful join.
func TestJoinNodeRequiresToken(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id": "c1", "api_server": "https://10.0.0.11:6443", "kubernetes_version": "1.30",
	}), nil)
	if failure == nil || failure.Code != "join_token_missing" {
		t.Fatalf("join without token = %+v", failure)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("must not run commands without a join token: %v", runner.calls)
	}

	outcome, failure := executor.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id": "c1", "api_server": "https://10.0.0.11:6443", "join_token": "token-value",
		"kubernetes_version": "1.30", "role": "worker",
	}), nil)
	if failure != nil {
		t.Fatalf("join_node failure: %+v", failure)
	}
	if runner.env("K3S_TOKEN") != "token-value" || runner.env("K3S_URL") != "https://10.0.0.11:6443" {
		t.Fatalf("join env = %q / %q", runner.env("K3S_TOKEN"), runner.env("K3S_URL"))
	}
	if runner.env("INSTALL_K3S_EXEC") != "agent" {
		t.Fatalf("join must run the installer in agent mode: %q", runner.env("INSTALL_K3S_EXEC"))
	}
	// The control plane observes node readiness through the cluster API; the join
	// step does not assume it.
	if outcome.Result["ready"] != false {
		t.Fatalf("join must not claim node readiness: %+v", outcome.Result)
	}
	if !fs.Exists(filepath.Join(executor.opts.DataDir, "infra", "c1.agent.json")) {
		t.Fatalf("join must record an agent marker")
	}
}

// TestJoinNodeRefusesNonK3sCluster verifies the k3s join flow is not applied to
// other distributions.
func TestJoinNodeRefusesNonK3sCluster(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id": "c1", "api_server": "https://10.0.0.11:6443", "join_token": "token-value",
		"distribution": "eks",
	}), nil)
	if failure == nil || failure.Code != "distribution_not_supported" {
		t.Fatalf("join on non-k3s cluster = %+v", failure)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("must not run the k3s installer for other distributions: %v", runner.calls)
	}
}

// TestInstallIngressDisabledController covers explicit failure when the ingress
// controller is disabled.
func TestInstallIngressDisabledController(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	executor.opts.Now = newStepClock(time.Second).Now
	notFound := errors.New(`Error from server (NotFound): deployments.apps "traefik" not found`)
	runner.fail["get deployment traefik -o json"] = notFound
	runner.fail["get helmchart traefik -o json"] = errors.New(`Error from server (NotFound): helmcharts.helm.cattle.io "traefik" not found`)
	_, failure := executor.installIngress(context.Background(),
		step("install_ingress", map[string]any{"cluster_id": "c1", "ingress_class": "traefik"}), nil)
	if failure == nil || failure.Code != "ingress_controller_disabled" {
		t.Fatalf("disabled controller = %+v", failure)
	}

	runner = newFakeRunner()
	runner.outputs["get deployment traefik -o json"] = CommandResult{Stdout: `{"status":{"readyReplicas":1}}`}
	executor, _, _, _ = newTestExecutor(t, rootFacts())
	executor.opts.Runner = runner
	outcome, failure := executor.installIngress(context.Background(),
		step("install_ingress", map[string]any{"cluster_id": "c1", "ingress_class": "traefik"}), nil)
	if failure != nil {
		t.Fatalf("install_ingress failure: %+v", failure)
	}
	if outcome.Result["ingress_class"] != "traefik" || outcome.Result["ready"] != true {
		t.Fatalf("install_ingress result = %+v", outcome.Result)
	}
}

// TestVerifyClusterReadsNodeReadiness covers node readiness observation.
func TestVerifyClusterReadsNodeReadiness(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	runner.outputs["get nodes -o json"] = CommandResult{Stdout: `{"items":[
		{"metadata":{"name":"cp-1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}},
		{"metadata":{"name":"worker-1"},"status":{"conditions":[{"type":"Ready","status":"False"}]}}]}`}
	outcome, failure := executor.verifyCluster(context.Background(),
		step("verify_cluster", map[string]any{"cluster_id": "c1"}), nil)
	if failure != nil {
		t.Fatalf("verify_cluster failure: %+v", failure)
	}
	if outcome.Result["ready_count"] != 1 || outcome.Result["node_count"] != 2 {
		t.Fatalf("verify_cluster result = %+v", outcome.Result)
	}
}

// TestDestroyClusterRefusesUnmanaged verifies that only components installed by
// the platform are uninstalled.
func TestDestroyClusterRefusesUnmanaged(t *testing.T) {
	executor, runner, _, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.destroyCluster(context.Background(),
		step("destroy_cluster", map[string]any{"cluster_id": "c1"}), nil)
	if failure == nil || failure.Code != "not_managed_by_platform" {
		t.Fatalf("destroy unmanaged cluster = %+v", failure)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("must not run uninstall for unmanaged clusters: %v", runner.calls)
	}
}

// TestDestroyClusterUninstallsManaged covers uninstalling platform-installed
// components and clearing markers.
func TestDestroyClusterUninstallsManaged(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	if err := executor.writeMarker("c1", "server", "v1.30.5+k3s1"); err != nil {
		t.Fatal(err)
	}
	fs.files[k3sUninstall] = []byte("#!/bin/sh\n")
	for _, leftover := range k3sLeftovers {
		fs.files[leftover] = []byte("dir")
		fs.files[filepath.Join(leftover, "marker")] = []byte("x")
	}
	outcome, failure := executor.destroyCluster(context.Background(),
		step("destroy_cluster", map[string]any{"cluster_id": "c1", "node_name": "node-1"}), nil)
	if failure != nil {
		t.Fatalf("destroy_cluster failure: %+v", failure)
	}
	if !runner.has(k3sUninstall) {
		t.Fatalf("destroy must run the uninstall script: %v", runner.calls)
	}
	if outcome.Result["uninstalled"] != true || outcome.Result["uninstall_script_ran"] != true {
		t.Fatalf("destroy result = %+v", outcome.Result)
	}
	if fs.Exists(filepath.Join(executor.opts.DataDir, "infra", "c1.server.json")) {
		t.Fatalf("destroy must clear the marker")
	}
	// Leftover directories after k3s uninstall make the next precheck report
	// existing components; machines previously installed by the platform must clean them too.
	for _, leftover := range k3sLeftovers {
		if fs.Exists(leftover) {
			t.Fatalf("destroy must clean leftover %s so the machine can be re-created", leftover)
		}
	}
	if cleaned, _ := outcome.Result["cleaned_paths"].([]string); len(cleaned) == 0 {
		t.Fatalf("destroy must report which leftovers were cleaned: %+v", outcome.Result)
	}
}

// TestUnknownStepFails verifies unknown steps are not treated as successful.
func TestUnknownStepFails(t *testing.T) {
	executor, _, _, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.run(context.Background(), step("apply_gateway", nil), nil)
	if failure == nil || failure.Code != "unsupported_step" {
		t.Fatalf("unknown step = %+v", failure)
	}
}

// TestMemoryTotalParsing covers parsing /proc/meminfo.
func TestMemoryTotalParsing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meminfo")
	payload := "MemTotal:        8000000 kB\nMemFree:         100 kB\n"
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	total, err := memoryTotalBytes(path)
	if err != nil {
		t.Fatal(err)
	}
	if total != 8000000*1024 {
		t.Fatalf("memory total = %d", total)
	}
}

// TestResolveK3sVersion covers version mapping: only versions in the actual
// support matrix are mapped.
func TestResolveK3sVersion(t *testing.T) {
	if version, ok := resolveK3sVersion("1.29"); !ok || version != "v1.29.15+k3s1" {
		t.Fatalf("1.29 = %q %v", version, ok)
	}
	if version, ok := resolveK3sVersion("1.30"); !ok || version != "v1.30.5+k3s1" {
		t.Fatalf("1.30 = %q %v", version, ok)
	}
	if version, ok := resolveK3sVersion("v1.30.5"); !ok || version != "v1.30.5+k3s1" {
		t.Fatalf("v1.30.5 = %q %v", version, ok)
	}
	if version, ok := resolveK3sVersion("1.31"); !ok || version != "v1.31.14+k3s1" {
		t.Fatalf("1.31 = %q %v", version, ok)
	}
	if _, ok := resolveK3sVersion("1.28"); ok {
		t.Fatalf("1.28 must not be mapped")
	}
	if version, ok := resolveDistroVersion("rke2", "1.30"); !ok || version != "v1.30.14+rke2r4" {
		t.Fatalf("rke2 1.30 = %q %v", version, ok)
	}
}

// TestK3sClusterInitAndControlPlaneJoin verifies HA control plane initialization and joining.
func TestK3sClusterInitAndControlPlaneJoin(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	_, failure := executor.installControlPlane(context.Background(), step("install_control_plane", map[string]any{
		"cluster_id": "c-ha", "distribution": "k3s", "kubernetes_version": "1.31",
		"cluster_init": true, "mirror": "cn",
	}), nil)
	if failure != nil {
		t.Fatalf("install_control_plane HA failure: %+v", failure)
	}
	if !strings.Contains(runner.env("INSTALL_K3S_EXEC"), "--cluster-init") {
		t.Fatalf("HA primary must pass --cluster-init: %q", runner.env("INSTALL_K3S_EXEC"))
	}
	if runner.env("INSTALL_K3S_MIRROR") != "cn" {
		t.Fatalf("mirror env = %q", runner.env("INSTALL_K3S_MIRROR"))
	}
	if runner.env("INSTALL_K3S_VERSION") != "v1.31.14+k3s1" {
		t.Fatalf("version env = %q", runner.env("INSTALL_K3S_VERSION"))
	}

	joinExec, joinRunner, joinFS, _ := newTestExecutor(t, rootFacts())
	outcome, failure := joinExec.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id": "c-ha", "distribution": "k3s", "role": "control_plane",
		"api_server": "https://10.0.0.11:6443", "join_token": "secret-token",
		"kubernetes_version": "1.31",
	}), nil)
	if failure != nil {
		t.Fatalf("control_plane join failure: %+v", failure)
	}
	if outcome.Result["role"] != "control_plane" {
		t.Fatalf("outcome = %+v", outcome.Result)
	}
	if !strings.Contains(joinRunner.env("INSTALL_K3S_EXEC"), "server --server https://10.0.0.11:6443") {
		t.Fatalf("control_plane join must run k3s server: %q", joinRunner.env("INSTALL_K3S_EXEC"))
	}
	if !joinFS.Exists(filepath.Join(joinExec.opts.DataDir, "infra", "c-ha.server.json")) {
		t.Fatalf("control_plane join must record a server marker")
	}
	_ = fs
}

// TestRKE2InstallJoinIngressAndDestroy verifies the RKE2 lifecycle end-to-end with fakes.
func TestRKE2InstallJoinIngressAndDestroy(t *testing.T) {
	executor, runner, fs, _ := newTestExecutor(t, rootFacts())
	runner.outputs["get --raw /readyz"] = CommandResult{Stdout: "ok"}
	runner.outputs["create token"] = CommandResult{Stdout: "kube-token\n"}
	runner.outputs["get daemonset rke2-ingress-nginx-controller -o json"] = CommandResult{Stdout: `{"status":{"numberReady":1,"desiredNumberScheduled":1}}`}

	installOut, failure := executor.installControlPlane(context.Background(), step("install_control_plane", map[string]any{
		"cluster_id": "c-rke2", "distribution": "rke2", "kubernetes_version": "1.30",
		"pod_cidr": "10.42.0.0/16", "service_cidr": "10.43.0.0/16",
	}), nil)
	if failure != nil {
		t.Fatalf("rke2 install failure: %+v", failure)
	}
	if installOut.Result["distribution"] != "rke2" || installOut.Result["version"] != "v1.30.14+rke2r4" {
		t.Fatalf("rke2 install outcome = %+v", installOut.Result)
	}
	cfg, err := fs.ReadFile(rke2ConfigPath)
	if err != nil || !strings.Contains(string(cfg), "cluster-cidr: 10.42.0.0/16") {
		t.Fatalf("rke2 config = %q, err=%v", string(cfg), err)
	}
	if !runner.has("systemctl enable --now rke2-server.service") {
		t.Fatalf("rke2 must start rke2-server.service: %v", runner.calls)
	}

	// Failed RKE2 join must remove config.yaml so the join token is not left on disk.
	joinFailExec, joinFailRunner, joinFailFS, _ := newTestExecutor(t, rootFacts())
	joinFailRunner.fail["enable --now rke2-agent.service"] = errors.New("systemd failed")
	_, joinFailure := joinFailExec.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id": "c-rke2", "distribution": "rke2", "role": "worker",
		"api_server": "https://10.0.0.10:6443", "join_token": "secret-rke2-token",
		"kubernetes_version": "1.30",
	}), nil)
	if joinFailure == nil {
		t.Fatalf("expected rke2 join failure")
	}
	if joinFailFS.Exists(rke2ConfigPath) {
		t.Fatalf("failed rke2 join must remove %s containing join token", rke2ConfigPath)
	}

	fs.files[rke2NodeToken] = []byte("rke2-join-token\n")
	fs.files[rke2ServerCA] = []byte("RKE2-CA")
	initOut, failure := executor.initCluster(context.Background(), step("init_cluster", map[string]any{
		"cluster_id": "c-rke2", "kubernetes_version": "1.30",
	}), nil)
	if failure != nil {
		t.Fatalf("rke2 init failure: %+v", failure)
	}
	if initOut.Result["distribution"] != "rke2" || initOut.Secrets["join_token"] != "rke2-join-token" {
		t.Fatalf("rke2 init outcome = %+v", initOut.Result)
	}

	ingOut, failure := executor.installIngress(context.Background(), step("install_ingress", map[string]any{
		"cluster_id": "c-rke2", "distribution": "rke2", "ingress_class": "nginx",
	}), nil)
	if failure != nil || ingOut.Result["ready"] != true {
		t.Fatalf("rke2 ingress = %+v, err=%+v", ingOut, failure)
	}

	fs.files[rke2Uninstall] = []byte("#!/bin/sh\n")
	fs.files["/etc/rancher/rke2/config.yaml"] = []byte("x")
	destroyOut, failure := executor.destroyCluster(context.Background(), step("destroy_cluster", map[string]any{
		"cluster_id": "c-rke2",
	}), nil)
	if failure != nil || destroyOut.Result["uninstalled"] != true {
		t.Fatalf("rke2 destroy = %+v, err=%+v", destroyOut, failure)
	}
	if !runner.has(rke2Uninstall) {
		t.Fatalf("rke2 destroy must call rke2-uninstall.sh: %v", runner.calls)
	}

	joinExec, joinRunner, joinFS, _ := newTestExecutor(t, rootFacts())
	_, failure = joinExec.joinNode(context.Background(), step("join_node", map[string]any{
		"cluster_id": "c-rke2", "distribution": "rke2", "role": "worker",
		"api_server": "https://10.0.0.11:6443", "join_token": "rke2-join-token",
		"kubernetes_version": "1.30",
	}), nil)
	if failure != nil {
		t.Fatalf("rke2 worker join failure: %+v", failure)
	}
	joinCfg, _ := joinFS.ReadFile(rke2ConfigPath)
	if !strings.Contains(string(joinCfg), "server: https://10.0.0.11:9345") {
		t.Fatalf("rke2 worker join must use port 9345: %q", string(joinCfg))
	}
	if !joinRunner.has("systemctl enable --now rke2-agent.service") {
		t.Fatalf("rke2 worker join must start rke2-agent.service: %v", joinRunner.calls)
	}
}
