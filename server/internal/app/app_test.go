package app

import (
	"strings"
	"testing"
)

func TestValidateImageReference(t *testing.T) {
	valid := []string{
		"registry.example.dev/pay/checkout:latest",
		"registry.example.dev:5000/pay/checkout:1.2.3",
		"nginx:1.27",
		"localhost/app",
		"ghcr.io/owner/app@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	for _, reference := range valid {
		if !validImageReference(reference) {
			t.Errorf("%q must be accepted", reference)
		}
	}
	invalid := []string{
		"", "registry.example.dev/pay/checkout:", "registry example/app", "app:bad tag",
		"registry.example.dev/app@sha256:short", "/leading/slash",
	}
	for _, reference := range invalid {
		if validImageReference(reference) {
			t.Errorf("%q must be rejected", reference)
		}
	}
}

func TestCleanRelativePath(t *testing.T) {
	cases := []struct {
		value    string
		fallback string
		want     string
		ok       bool
	}{
		{"", "Dockerfile", "Dockerfile", true},
		{"./deploy/Dockerfile", "Dockerfile", "deploy/Dockerfile", true},
		{".", ".", ".", true},
		{"../etc/passwd", "Dockerfile", "", false},
		{"deploy/../../etc", ".", "", false},
		{"/etc/passwd", "Dockerfile", "", false},
	}
	for _, item := range cases {
		got, err := cleanRelativePath("path", item.value, item.fallback)
		if item.ok && err != nil {
			t.Errorf("%q: unexpected error %v", item.value, err)
		}
		if !item.ok && err == nil {
			t.Errorf("%q: must be rejected", item.value)
		}
		if item.ok && got != item.want {
			t.Errorf("%q: got %q, want %q", item.value, got, item.want)
		}
	}
}

func TestValidateResourcesRejectsInvalid(t *testing.T) {
	negative := int64(-1)
	tooLarge := int64(maxCPU + 1)
	request := int64(1000)
	limit := int64(500)
	if err := validateResources(Resources{CPURequestMillicores: &negative}); err == nil {
		t.Fatal("negative CPU must be rejected")
	}
	if err := validateResources(Resources{CPULimitMillicores: &tooLarge}); err == nil {
		t.Fatal("CPU above the cap must be rejected")
	}
	if err := validateResources(Resources{CPURequestMillicores: &request, CPULimitMillicores: &limit}); err == nil {
		t.Fatal("request above limit must be rejected")
	}
	if err := validateResources(Resources{CPURequestMillicores: &limit, CPULimitMillicores: &request}); err != nil {
		t.Fatalf("valid resources rejected: %v", err)
	}
}

func TestValidateHealthCheckPath(t *testing.T) {
	if err := validateHealthCheck(HealthCheck{Path: "healthz"}); err == nil {
		t.Fatal("health path without leading slash must be rejected")
	}
	if err := validateHealthCheck(HealthCheck{Path: "/healthz", PeriodSeconds: 10}); err != nil {
		t.Fatalf("valid health check rejected: %v", err)
	}
}

func TestSnapshotDigestIsStableAndOrderInsensitive(t *testing.T) {
	refs := []SecretRef{
		{Key: "DB_PASSWORD", SecretID: "s1", SecretVersion: 2},
		{Key: "API_TOKEN", SecretID: "s2", SecretVersion: 1},
	}
	first := SnapshotDigest("app-1", "env-1", "version-1", 3, "sha256:abc",
		refs, []string{"cluster-b", "cluster-a"})
	second := SnapshotDigest("app-1", "env-1", "version-1", 3, "sha256:abc",
		[]SecretRef{refs[1], refs[0]}, []string{"cluster-a", "cluster-b"})
	if first != second {
		t.Fatalf("snapshot digest must not depend on input order: %s vs %s", first, second)
	}
	third := SnapshotDigest("app-1", "env-1", "version-1", 4, "sha256:abc",
		refs, []string{"cluster-a", "cluster-b"})
	if first == third {
		t.Fatal("different config version must produce a different digest")
	}
	if !strings.HasPrefix(first, "sha256:") || len(first) != len("sha256:")+64 {
		t.Fatalf("unexpected digest format: %s", first)
	}
}

func TestIsPendingRequiresEveryClusterInScope(t *testing.T) {
	effective := []EffectiveConfig{
		{ClusterID: "c1", ConfigVersion: 3},
	}
	if !isPending(3, []string{"c1", "c2"}, effective) {
		t.Fatal("missing target in scope must stay pending")
	}
	if isPending(3, []string{"c1"}, effective) {
		t.Fatal("single cluster with current version must not be pending")
	}
	if !isPending(4, []string{"c1"}, effective) {
		t.Fatal("older effective version must stay pending")
	}
	if !isPending(1, []string{"c1"}, nil) {
		t.Fatal("no effective target must be pending")
	}
}

func TestValidateGitSourceDefaults(t *testing.T) {
	source := &GitSource{
		Repository:      "https://git.example.dev/pay/checkout.git",
		Branch:          "main",
		ImageRepository: "registry.example.dev/pay/checkout",
	}
	if err := validateGitSource(source); err != nil {
		t.Fatalf("valid source rejected: %v", err)
	}
	if source.DockerfilePath != "Dockerfile" || source.ContextDir != "." {
		t.Fatalf("defaults = %q/%q", source.DockerfilePath, source.ContextDir)
	}
	missingRef := &GitSource{Repository: "https://git.example.dev/x.git",
		ImageRepository: "registry.example.dev/x"}
	if err := validateGitSource(missingRef); err == nil {
		t.Fatal("branch and commit are both missing; must be rejected")
	}
}

func TestValidateGitSourceRejectsNonCloneAddresses(t *testing.T) {
	cases := map[string]bool{
		"https://git.example.dev/pay/checkout.git":   true,
		"ssh://git@git.example.dev/pay/checkout.git": true,
		"git@git.example.dev:pay/checkout.git":       true,
		"http://10.0.0.5/pay/checkout.git":           true,
		"file:///etc/private/repo":                   false,
		"ext::sh -c whoami":                          false,
		"--upload-pack=/bin/echo":                    false,
		"not a url":                                  false,
	}
	for repository, want := range cases {
		if got := validGitRepository(repository); got != want {
			t.Errorf("validGitRepository(%q) = %v, want %v", repository, got, want)
		}
	}
	source := &GitSource{Repository: "file:///etc/private/repo", Branch: "main",
		ImageRepository: "registry.example.dev/pay/checkout"}
	if err := validateGitSource(source); err == nil {
		t.Fatal("local repository address must be rejected")
	}
}

func TestDeriveServiceName(t *testing.T) {
	if got := DeriveServiceName("Order Service API", "11111111-2222-3333-4444-555555555555"); got != "order-service-api" {
		t.Fatalf("got %q, want order-service-api", got)
	}
	if got := DeriveServiceName("订单服务", "abcdef12-3456-7890-abcd-ef1234567890"); got != "app-abcdef12" {
		t.Fatalf("got %q, want app-abcdef12", got)
	}
}

func TestServiceNamesStayUniqueAfterTruncation(t *testing.T) {
	base := strings.Repeat("a", 63)
	left := ComponentServiceName(base, "postgres")
	right := ComponentServiceName(base, "redis")
	if left == right {
		t.Fatalf("component service names collapsed: %q", left)
	}
	if left == base || len(left) > 63 || len(right) > 63 {
		t.Fatalf("component service names must stay within one DNS label: %q %q", left, right)
	}
	if HeadlessServiceName(base, "") == base || len(HeadlessServiceName(base, "")) > 63 {
		t.Fatalf("headless service name must differ from the base and stay valid: %q", HeadlessServiceName(base, ""))
	}
	if _, err := validateServicePorts("ports", []ServicePort{{Name: "http", Port: 9090}}); err == nil {
		t.Fatal("the implicit primary port name must stay reserved")
	}
}

func TestVolumeChangesStayWithinImmutability(t *testing.T) {
	if got, ok := ParseStorageBytes("1024Mi"); !ok || got != 1024<<20 {
		t.Fatalf("parse 1024Mi = %d, %v", got, ok)
	}
	if got, ok := ParseStorageBytes("2Gi"); !ok || got != 2<<30 {
		t.Fatalf("parse 2Gi = %d, %v", got, ok)
	}
	previous := []VolumeClaim{{Name: "data", Size: "10Gi", StorageClass: "fast", AccessMode: "ReadWriteOnce"}}
	if err := validateVolumeChanges("volumes", previous, []VolumeClaim{
		{Name: "data", Size: "20Gi", StorageClass: "fast", AccessMode: "ReadWriteOnce"},
	}); err != nil {
		t.Fatalf("growth must be allowed: %v", err)
	}
	if err := validateVolumeChanges("volumes", previous, []VolumeClaim{
		{Name: "data", Size: "5Gi", StorageClass: "fast", AccessMode: "ReadWriteOnce"},
	}); err == nil {
		t.Fatal("shrink must be rejected")
	}
	if err := validateVolumeChanges("volumes", previous, []VolumeClaim{
		{Name: "data", Size: "10Gi", StorageClass: "slow", AccessMode: "ReadWriteOnce"},
	}); err == nil {
		t.Fatal("storage class changes must be rejected")
	}
	if _, err := validateVolumes("volumes", WorkloadKindStatefulSet, []VolumeClaim{
		{Name: "http", MountPath: "/data", Size: "1Gi"},
	}); err != nil {
		t.Fatalf("volume names do not share the port namespace: %v", err)
	}
}

func TestValidateVolumesAndClusterTopology(t *testing.T) {
	if _, err := validateVolumes("volumes", WorkloadKindDeployment, []VolumeClaim{
		{Name: "data", MountPath: "/var/lib/pg", Size: "10Gi"},
	}); err == nil {
		t.Fatal("volumes on Deployment must be rejected")
	}
	vols, err := validateVolumes("volumes", WorkloadKindStatefulSet, []VolumeClaim{
		{Name: "data", MountPath: "/var/lib/pg", Size: "10Gi"},
	})
	if err != nil || len(vols) != 1 || vols[0].AccessMode != "ReadWriteOnce" {
		t.Fatalf("unexpected volumes result: %+v, err=%v", vols, err)
	}
	cluster, err := validateClusterTopology("cluster", WorkloadKindStatefulSet, ClusterTopology{
		PodAntiAffinity: AntiAffinityPreferred,
		MinAvailable:    "1",
	})
	if err != nil || !cluster.HeadlessService || cluster.PodManagementPolicy != PodManagementOrderedReady {
		t.Fatalf("unexpected statefulset cluster topology: %+v, err=%v", cluster, err)
	}
	if _, err := validateClusterTopology("cluster", WorkloadKindStatefulSet, ClusterTopology{
		Autoscaling: &AutoscalingConfig{Enabled: true, MinReplicas: 2, MaxReplicas: 5},
	}); err == nil {
		t.Fatal("autoscaling on StatefulSet must be rejected")
	}
}

func TestValidateComponents(t *testing.T) {
	comps, err := validateComponents([]ComponentConfig{
		{
			Name:         "postgres",
			WorkloadKind: WorkloadKindStatefulSet,
			ImageRef:     "postgres:16",
			ServicePort:  5432,
			Replicas:     1,
			Volumes:      []VolumeClaim{{Name: "data", MountPath: "/var/lib/postgresql/data", Size: "20Gi"}},
		},
	})
	if err != nil || len(comps) != 1 || !comps[0].Cluster.HeadlessService {
		t.Fatalf("unexpected components result: %+v, err=%v", comps, err)
	}
	if _, err := validateComponents([]ComponentConfig{
		{Name: "api", WorkloadKind: WorkloadKindDeployment, ServicePort: 8080, Replicas: 1},
		{Name: "api", WorkloadKind: WorkloadKindDeployment, ServicePort: 8081, Replicas: 1},
	}); err == nil {
		t.Fatal("duplicate component names must be rejected")
	}
	if _, err := validateComponents([]ComponentConfig{
		{Name: "db", WorkloadKind: WorkloadKindStatefulSet, ServicePort: 5432, Replicas: 1, RegistryConnectionID: "not-a-uuid"},
	}); err == nil {
		t.Fatal("invalid component registry_connection_id must be rejected")
	}
	tcpComp, err := validateComponents([]ComponentConfig{
		{
			Name: "db", WorkloadKind: WorkloadKindStatefulSet, ServicePort: 5432, Replicas: 1,
			HealthCheck: HealthCheck{Type: HealthCheckTCP},
		},
	})
	if err != nil || tcpComp[0].HealthCheck.Type != HealthCheckTCP {
		t.Fatalf("tcp component health check rejected: %+v, err=%v", tcpComp, err)
	}
}

func TestNormalizeHealthCheckModes(t *testing.T) {
	httpHC, err := normalizeHealthCheck("health_check", HealthCheck{Path: "/readyz", PeriodSeconds: 5})
	if err != nil || httpHC.Type != HealthCheckHTTP || httpHC.Path != "/readyz" {
		t.Fatalf("http health check = %+v, err=%v", httpHC, err)
	}
	tcpHC, err := normalizeHealthCheck("health_check", HealthCheck{Type: HealthCheckTCP, Port: 5432})
	if err != nil || tcpHC.Type != HealthCheckTCP || tcpHC.Port != 5432 {
		t.Fatalf("tcp health check = %+v, err=%v", tcpHC, err)
	}
	execHC, err := normalizeHealthCheck("health_check", HealthCheck{Type: HealthCheckExec, Command: []string{"pg_isready", "-U", "podgents"}})
	if err != nil || execHC.Type != HealthCheckExec || len(execHC.Command) != 3 {
		t.Fatalf("exec health check = %+v, err=%v", execHC, err)
	}
	if _, err := normalizeHealthCheck("health_check", HealthCheck{Type: HealthCheckExec}); err == nil {
		t.Fatal("exec health check without command must be rejected")
	}
	if _, err := normalizeHealthCheck("health_check", HealthCheck{Type: HealthCheckTCP, Path: "/bad"}); err == nil {
		t.Fatal("tcp health check with path must be rejected")
	}
	if _, err := normalizeHealthCheck("health_check", HealthCheck{Type: "grpc"}); err == nil {
		t.Fatal("unknown health check type must be rejected")
	}
}

func TestAllSecretRefsScopesComponentKeys(t *testing.T) {
	primary := []SecretRef{{Key: "PASSWORD", SecretID: "s-primary", SecretVersion: 1}}
	comps := []ComponentConfig{
		{Name: "postgres", Secrets: []SecretRef{{Key: "PASSWORD", SecretID: "s-pg", SecretVersion: 2}}},
	}
	all := AllSecretRefs(primary, comps)
	if len(all) != 2 {
		t.Fatalf("all = %+v", all)
	}
	d1 := SnapshotDigest("a", "e", "v", 1, "sha256:x", all, []string{"c1"})
	comps[0].Secrets[0].SecretVersion = 3
	d2 := SnapshotDigest("a", "e", "v", 1, "sha256:x", AllSecretRefs(primary, comps), []string{"c1"})
	if d1 == d2 {
		t.Fatal("rotating a component secret must change snapshot digest")
	}
}

func TestValidImageRepositoryRejectsTagAfterPort(t *testing.T) {
	cases := map[string]bool{
		"registry.example.dev/pay/app":      true,
		"registry.example.dev:5000/pay/app": true,
		"nginx":                             true,
		"registry.example.dev:5000/app:v1":  false,
		"registry.example.dev/pay/app:v1":   false,
		"nginx:latest":                      false,
		"registry.example.dev:abc/pay/app":  false,
		"registry.example.dev:5000:6000/a":  false,
	}
	for repo, want := range cases {
		if got := validImageRepository(repo); got != want {
			t.Errorf("validImageRepository(%q) = %v, want %v", repo, got, want)
		}
	}
}

func TestCommitMatchesPinnedExpandsShortSHA(t *testing.T) {
	full := "8f3a2c1d4e5f60718f3a2c1d4e5f60718f3a2c1d"
	if !commitMatchesPinned("8f3a2c1", full) {
		t.Fatal("7-char short SHA must match its full expansion")
	}
	if !commitMatchesPinned(full, full) {
		t.Fatal("identical full SHA must match")
	}
	if commitMatchesPinned(full, "8f3a2c1") {
		t.Fatal("pinned full SHA must not shrink to a prefix")
	}
	if commitMatchesPinned("deadbee", full) {
		t.Fatal("mismatched short SHA must be rejected")
	}
}

func TestIsPendingHistoricalVersionAndScopeShrink(t *testing.T) {
	effective := []EffectiveConfig{
		{ClusterID: "c1", ConfigVersion: 4},
		{ClusterID: "c2", ConfigVersion: 4},
	}
	if !isPending(3, []string{"c1", "c2"}, effective) {
		t.Fatal("historical config version must report pending when effective version is newer")
	}
	if !isPending(4, []string{"c1"}, effective) {
		t.Fatal("scope shrink with un-exited effective target must remain pending")
	}
	if isPending(4, []string{"c1", "c2"}, effective) {
		t.Fatal("exact scope and version match must not be pending")
	}
}

func TestClusterRuntimeConstraintsHPAAndPDB(t *testing.T) {
	cpu := int64(100)
	hpa := ClusterTopology{Autoscaling: &AutoscalingConfig{Enabled: true, MinReplicas: 2, MaxReplicas: 5, TargetCPUUtilization: 80}}
	if err := validateClusterRuntimeConstraints("cluster", hpa, Resources{}, 2); err == nil {
		t.Fatal("HPA without CPU request must be rejected")
	}
	if err := validateClusterRuntimeConstraints("cluster", hpa, Resources{CPURequestMillicores: &cpu}, 2); err != nil {
		t.Fatalf("HPA with CPU request should pass: %v", err)
	}
	if _, err := validateClusterTopology("cluster", WorkloadKindDeployment, ClusterTopology{MinAvailable: "100%"}); err == nil {
		t.Fatal("100% min_available must be rejected")
	}
	if err := validateClusterRuntimeConstraints("cluster", ClusterTopology{MinAvailable: "2"}, Resources{}, 2); err == nil {
		t.Fatal("min_available >= replicas must be rejected")
	}
}

func TestParseGitRepoURLPreservesScheme(t *testing.T) {
	scheme, host, path, ok := parseGitRepoURL("http://gitlab.internal:8080/team/service.git")
	if !ok || scheme != "http" || host != "gitlab.internal:8080" || path != "team/service" {
		t.Fatalf("got (%q, %q, %q, %v)", scheme, host, path, ok)
	}
	scheme, host, path, ok = parseGitRepoURL("https://gitlab.example.com/team/service.git")
	if !ok || scheme != "https" || host != "gitlab.example.com" || path != "team/service" {
		t.Fatalf("got (%q, %q, %q, %v)", scheme, host, path, ok)
	}
}
