package infra

import (
	"strings"
	"testing"
	"time"
)

func TestParseCPUAndMemory(t *testing.T) {
	cases := []struct {
		value string
		want  int
	}{
		{"4", 4000},
		{"2000m", 2000},
		{"1500m", 1500},
		{"0.5", 500},
		{"", 0},
		{"bad", 0},
	}
	for _, item := range cases {
		if got := parseCPU(item.value); got != item.want {
			t.Fatalf("parseCPU(%q) = %d, want %d", item.value, got, item.want)
		}
	}
	memoryCases := []struct {
		value string
		want  int64
	}{
		{"8Gi", 8 << 30},
		{"512Mi", 512 << 20},
		{"1Ti", 1 << 40},
		{"1000", 1000},
		{"", 0},
	}
	for _, item := range memoryCases {
		if got := parseMemory(item.value); got != item.want {
			t.Fatalf("parseMemory(%q) = %d, want %d", item.value, got, item.want)
		}
	}
}

func TestParseVersionAndDistribution(t *testing.T) {
	if minor := parseMinor("v1.29.3+k3s1"); minor != 29 {
		t.Fatalf("parseMinor = %d", minor)
	}
	if minor := parseMinor("1.31"); minor != 31 {
		t.Fatalf("parseMinor = %d", minor)
	}
	if minor := parseMinor("unknown"); minor != 0 {
		t.Fatalf("parseMinor(unknown) = %d", minor)
	}
	if distribution := distributionOf("v1.29.3+k3s1"); distribution != "k3s" {
		t.Fatalf("distribution = %s", distribution)
	}
	if distribution := distributionOf("v1.30.1"); distribution != "kubernetes" {
		t.Fatalf("distribution = %s", distribution)
	}
}

func TestCertificateCoversHost(t *testing.T) {
	cases := []struct {
		domains []string
		host    string
		want    bool
	}{
		{[]string{"example.com"}, "example.com", true},
		{[]string{"example.com"}, "api.example.com", false},
		{[]string{"*.example.com"}, "api.example.com", true},
		{[]string{"*.example.com"}, "a.b.example.com", false},
		{[]string{"*.example.com"}, "example.com", false},
		{[]string{"EXAMPLE.com"}, "example.com", true},
	}
	for _, item := range cases {
		if got := certificateCoversHost(item.domains, item.host); got != item.want {
			t.Fatalf("covers(%v, %s) = %v, want %v", item.domains, item.host, got, item.want)
		}
	}
}

func TestPathPrefixRules(t *testing.T) {
	if !isPathPrefix("/", "/anything") {
		t.Fatal("root prefix must cover every path")
	}
	if !isPathPrefix("/api", "/api/v1") {
		t.Fatal("/api is a prefix of /api/v1")
	}
	if isPathPrefix("/api", "/apix") {
		t.Fatal("/api is not a prefix of /apix")
	}
	if !isPathPrefix("/api", "/api") {
		t.Fatal("same path is a prefix")
	}
}

func TestIngressStatusNeverHealthyWhenUnknown(t *testing.T) {
	service := &Service{now: func() time.Time { return time.Now().UTC() }}
	service.opts.ObservationTTL = time.Minute
	record := ingressRecord{TLS: true}
	status := service.computeIngressStatus(record, nil)
	if status.State == "ready" {
		t.Fatal("unobserved ingress must never be ready")
	}
	if status.Certificate.State != "missing" || status.DNS.State != "unknown" {
		t.Fatalf("status layers = %+v", status)
	}

	// An expired certificate must not be ready even when other layers are healthy.
	expiredAt := time.Now().UTC().Add(-time.Hour)
	expired := &Certificate{Domains: []string{"example.com"}, NotAfter: &expiredAt}
	checked := time.Now().UTC()
	record.Host = "example.com"
	record.Observations = map[string]any{
		"dns":          map[string]any{"state": "resolved", "checked_at": checked.Format(time.RFC3339Nano)},
		"gateway":      map[string]any{"state": "synced", "checked_at": checked.Format(time.RFC3339Nano)},
		"connectivity": map[string]any{"state": "reachable", "http_status": float64(200), "checked_at": checked.Format(time.RFC3339Nano)},
	}
	status = service.computeIngressStatus(record, expired)
	if status.State != "not_ready" || status.Certificate.State != "expired" {
		t.Fatalf("expired certificate status = %+v", status)
	}

	// Expired observations are marked stale, not treated as current.
	staleAt := time.Now().UTC().Add(90 * 24 * time.Hour)
	stale := &Certificate{Domains: []string{"example.com"}, NotAfter: &staleAt}
	old := time.Now().UTC().Add(-10 * time.Minute)
	record.Observations = map[string]any{
		"dns":          map[string]any{"state": "resolved", "checked_at": old.Format(time.RFC3339Nano)},
		"gateway":      map[string]any{"state": "synced", "checked_at": old.Format(time.RFC3339Nano)},
		"connectivity": map[string]any{"state": "reachable", "http_status": float64(200), "checked_at": old.Format(time.RFC3339Nano)},
	}
	status = service.computeIngressStatus(record, stale)
	if status.State != "stale" {
		t.Fatalf("stale observation status = %+v", status)
	}

	// Ready only when all four layers are healthy.
	record.Observations = map[string]any{
		"dns":          map[string]any{"state": "resolved", "checked_at": checked.Format(time.RFC3339Nano)},
		"gateway":      map[string]any{"state": "synced", "checked_at": checked.Format(time.RFC3339Nano)},
		"connectivity": map[string]any{"state": "reachable", "http_status": float64(200), "checked_at": checked.Format(time.RFC3339Nano)},
	}
	status = service.computeIngressStatus(record, stale)
	if status.State != "ready" {
		t.Fatalf("healthy ingress status = %+v", status)
	}

	// Backend 5xx responses are not healthy.
	record.Observations["connectivity"] = map[string]any{
		"state": "reachable", "http_status": float64(502), "checked_at": checked.Format(time.RFC3339Nano),
	}
	if status := service.computeIngressStatus(record, stale); status.State != "not_ready" {
		t.Fatalf("backend 5xx status = %+v", status)
	}
}

func TestNamespaceForIsStableAndIsolated(t *testing.T) {
	namespaceA := namespaceFor("11111111-1111-4111-8111-111111111111", "测试")
	namespaceB := namespaceFor("11111111-1111-4111-8111-111111111111", "测试")
	if namespaceA != namespaceB {
		t.Fatalf("namespace must be stable: %s vs %s", namespaceA, namespaceB)
	}
	if namespaceA == namespaceFor("22222222-2222-4222-8222-222222222222", "测试") {
		t.Fatal("different environments must not share a namespace")
	}
	if err := validateNamespace(namespaceA); err != nil {
		t.Fatalf("generated namespace %q invalid: %v", namespaceA, err)
	}
	long := strings.Repeat("a", 200)
	if namespace := namespaceFor("11111111-1111-4111-8111-111111111111", long); len(namespace) > 63 {
		t.Fatalf("namespace too long: %d", len(namespace))
	}
}

func TestNormalizeHostAndPath(t *testing.T) {
	if host, err := normalizeHost("Example.COM"); err != nil || host != "example.com" {
		t.Fatalf("normalizeHost = %q, %v", host, err)
	}
	for _, invalid := range []string{"", "https://example.com", "example.com:443", "exa mple.com", "-bad.example.com"} {
		if _, err := normalizeHost(invalid); err == nil {
			t.Fatalf("normalizeHost(%q) must fail", invalid)
		}
	}
	if path, pathType, err := normalizePath("api/", "PREFIX"); err == nil {
		t.Fatalf("path without leading slash must fail: %q %q", path, pathType)
	}
	if path, pathType, err := normalizePath("/api/", "prefix"); err != nil || path != "/api" || pathType != "prefix" {
		t.Fatalf("normalizePath = %q, %q, %v", path, pathType, err)
	}
}

func TestSupportMatrixIncludesDistributionsAndDefaults(t *testing.T) {
	service := New(nil, nil, Options{})
	if service.Options().DefaultKubernetesVersion != "1.30" {
		t.Fatalf("default version = %q", service.Options().DefaultKubernetesVersion)
	}
	matrix := service.SupportMatrix()
	if matrix.Kubernetes.Status != "supported" || matrix.Machines.Status != "supported" || matrix.Note != "" {
		t.Fatalf("unexpected support matrix header: %+v", matrix)
	}
	if len(matrix.Distributions) != 2 {
		t.Fatalf("distributions = %+v", matrix.Distributions)
	}
	if matrix.Distributions[0].ID != "k3s" || matrix.Distributions[0].DefaultIngressClass != "traefik" {
		t.Fatalf("k3s distro = %+v", matrix.Distributions[0])
	}
	if matrix.Distributions[1].ID != "rke2" || matrix.Distributions[1].DefaultIngressClass != "nginx" {
		t.Fatalf("rke2 distro = %+v", matrix.Distributions[1])
	}
	for _, distro := range matrix.Distributions {
		if distro.Status != "supported" || !distro.SupportsMultiControlPlane || len(distro.Versions) < 3 {
			t.Fatalf("distro %s incomplete: %+v", distro.ID, distro)
		}
	}
}
