package infra

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math"
	"math/big"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func generateTestCertPEM(t *testing.T, cn string, dnsNames []string, ips []net.IP, notBefore, notAfter time.Time) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	return certPEM, keyPEM
}

func TestSSRFProbeBlockingAndIPv6URLFormatting(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.0.0.2", "::1",
		"10.0.0.1", "172.16.0.5", "192.168.1.10",
		"169.254.169.254", "100.64.0.1",
		"fe80::1", "fc00::1", "fd12:3456::1",
		"0.0.0.0", "::", "224.0.0.1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("parse ip %q failed", raw)
		}
		if !isBlockedProbeIP(ip) {
			t.Fatalf("isBlockedProbeIP(%q) = false, want true", raw)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if isBlockedProbeIP(ip) {
			t.Fatalf("isBlockedProbeIP(%q) = true, want false", raw)
		}
	}

	if got := formatURLHost("2001:db8::1", 0); got != "[2001:db8::1]" {
		t.Fatalf("formatURLHost IPv6 = %q", got)
	}
	if got := formatURLHost("2001:db8::1", 30080); got != "[2001:db8::1]:30080" {
		t.Fatalf("formatURLHost IPv6+port = %q", got)
	}
	if got := ingressAddress(true, "2001:db8::1", "/api"); got != "https://[2001:db8::1]/api" {
		t.Fatalf("ingressAddress IPv6 = %q", got)
	}

	svc := New(nil, nil, Options{})
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	_, res := svc.probeIngressConnectivity(context.Background(), "ws-1", IngressRoute{Host: "127.0.0.1", Path: "/"}, now)
	if res.State != "unreachable" || !strings.Contains(res.Detail, "内网") {
		t.Fatalf("loopback probe must be blocked, got %+v", res)
	}
}

func TestCertificateIPSANNotBeforeAndClusterMultiCertCA(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	certPEM, keyPEM := generateTestCertPEM(
		t,
		"future.example.com",
		[]string{"future.example.com"},
		[]net.IP{net.ParseIP("198.51.100.10"), net.ParseIP("2001:db8::10")},
		now.Add(24*time.Hour),
		now.Add(90*24*time.Hour),
	)
	meta, err := parseCertificate(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("parseCertificate failed: %v", err)
	}
	svc := &Service{now: func() time.Time { return now }}
	svc.opts.ObservationTTL = 5 * time.Minute
	svc.opts.CertExpiryWarning = 30 * 24 * time.Hour
	if state := svc.certificateState(&meta.NotBefore, &meta.NotAfter, ""); state != "not_yet_valid" {
		t.Fatalf("future cert state = %q, want not_yet_valid", state)
	}
	if !certificateCoversHost(meta.Domains, "198.51.100.10") {
		t.Fatalf("expected IPv4 SAN coverage, domains=%v", meta.Domains)
	}
	if !certificateCoversHost(meta.Domains, "2001:0db8:0000::10") {
		t.Fatalf("expected canonical IPv6 SAN coverage, domains=%v", meta.Domains)
	}

	// Verify computeIngressStatus surfaces gateway_targets and marks not_yet_valid certs not_ready.
	record := ingressRecord{
		Host: "future.example.com",
		TLS:  true,
		Observations: map[string]any{
			"dns":          map[string]any{"state": "resolved", "checked_at": now.Format(time.RFC3339Nano)},
			"gateway":      map[string]any{"state": "synced", "checked_at": now.Format(time.RFC3339Nano)},
			"connectivity": map[string]any{"state": "reachable", "http_status": float64(200), "checked_at": now.Format(time.RFC3339Nano)},
			"gateway_targets": []any{
				map[string]any{"cluster_id": "c-1", "cluster": "prod-1", "namespace": "ns-1", "state": "synced"},
			},
		},
	}
	status := svc.computeIngressStatus(record, &Certificate{
		Domains:   meta.Domains,
		NotBefore: &meta.NotBefore,
		NotAfter:  &meta.NotAfter,
	})
	if status.Certificate.State != "not_yet_valid" || status.State != "not_ready" {
		t.Fatalf("expected not_yet_valid/not_ready, got %+v", status)
	}
	if len(status.GatewayTargets) != 1 || status.GatewayTargets[0].Cluster != "prod-1" || status.GatewayTargets[0].State != "synced" {
		t.Fatalf("gateway_targets = %+v", status.GatewayTargets)
	}

	// Multi-cert CA bundle must be accepted; trailing non-PEM garbage must be rejected.
	ca1, _ := generateTestCertPEM(t, "root-ca", nil, nil, now.Add(-time.Hour), now.Add(24*time.Hour))
	ca2, _ := generateTestCertPEM(t, "inter-ca", nil, nil, now.Add(-time.Hour), now.Add(24*time.Hour))
	if _, err := normalizeClusterCACert(ca1 + "\n" + ca2); err != nil {
		t.Fatalf("valid multi-cert PEM must pass: %v", err)
	}
	if _, err := normalizeClusterCACert(ca1 + "\ntrailing-garbage"); err == nil {
		t.Fatal("CA bundle with trailing garbage must fail")
	}
}

func TestParseMemoryScientificNotationAndLargeUnits(t *testing.T) {
	cases := []struct {
		value string
		want  int64
	}{
		{"1e9", 1_000_000_000},
		{"1.5e6", 1_500_000},
		{"2e3", 2000},
		{"1Pi", 1 << 50},
		{"1Ei", 1 << 60},
		{"2P", 2_000_000_000_000_000},
		{"1E", 1_000_000_000_000_000_000},
		{"1000Ei", math.MaxInt64}, // overflow clamps cleanly without wrapping negative
	}
	for _, tc := range cases {
		if got := parseMemory(tc.value); got != tc.want {
			t.Fatalf("parseMemory(%q) = %d, want %d", tc.value, got, tc.want)
		}
	}
}

func TestDegradedThresholdAndDrainExemptions(t *testing.T) {
	streak := probeStreak{successes: probeRecoveryThreshold}
	partialNodes := []NodeObservation{{Name: "n1", Ready: true}, {Name: "n2", Ready: true}, {Name: "n3", Ready: false}}
	if got, _ := nextClusterState(string(v1.ClusterReady), streak, ClusterProbe{Outcome: ClusterProbeReachable, Nodes: partialNodes}); got != string(v1.ClusterDegraded) {
		t.Fatalf("2/3 ready nodes must be degraded, got %s", got)
	}
	allReady := []NodeObservation{{Name: "n1", Ready: true}, {Name: "n2", Ready: true}, {Name: "n3", Ready: true}}
	if got, _ := nextClusterState(string(v1.ClusterDegraded), streak, ClusterProbe{Outcome: ClusterProbeReachable, Nodes: allReady}); got != string(v1.ClusterReady) {
		t.Fatalf("3/3 ready nodes must recover to ready, got %s", got)
	}
	noneReady := []NodeObservation{{Name: "n1", Ready: false}, {Name: "n2", Ready: false}}
	if got, _ := nextClusterState(string(v1.ClusterReady), streak, ClusterProbe{Outcome: ClusterProbeReachable, Nodes: noneReady}); got != string(v1.ClusterDegraded) {
		t.Fatalf("0/2 ready nodes must be degraded, got %s", got)
	}

	if !(podOnNode{DaemonSet: true}).isDrainExempt() {
		t.Fatal("DaemonSet pod must be drain exempt")
	}
	if !(podOnNode{Static: true}).isDrainExempt() {
		t.Fatal("static/mirror pod must be drain exempt")
	}
	if !(podOnNode{Terminal: true}).isDrainExempt() {
		t.Fatal("terminal pod must be drain exempt")
	}
	if (podOnNode{Name: "web-0"}).isDrainExempt() {
		t.Fatal("regular running pod must not be drain exempt")
	}
}

func TestGatewayBackendPreservesCustomRouteServicePort(t *testing.T) {
	route := IngressRoute{
		ServicePort: 9090,
		Backend:     map[string]any{"service_name": "api-svc", "service_port": float64(8080)},
	}
	info, err := gatewayBackend(route)
	if err != nil {
		t.Fatalf("gatewayBackend failed: %v", err)
	}
	if info.ServiceName != "api-svc" || info.ServicePort != 9090 {
		t.Fatalf("gatewayBackend = %+v, want service_port 9090", info)
	}

	// Mixed exclusive + shared environment filtered to the shared target cluster must probe its NodePort.
	mixed := []clusterIngressProbeConfig{
		{ClusterID: "c-excl", Mode: "exclusive", HTTPPort: 80, HTTPSPort: 443},
		{ClusterID: "c-shared", Mode: "shared", HTTPPort: 30080, HTTPSPort: 30443},
	}
	if got := resolveSharedProbePort(mixed, nil, false); got != 0 {
		t.Fatalf("unfiltered mixed modes = %d, want 0", got)
	}
	if got := resolveSharedProbePort(mixed, map[string]bool{"c-shared": true}, false); got != 30080 {
		t.Fatalf("scoped shared HTTP port = %d, want 30080", got)
	}
	if got := resolveSharedProbePort(mixed, map[string]bool{"c-shared": true}, true); got != 30443 {
		t.Fatalf("scoped shared HTTPS port = %d, want 30443", got)
	}
}

func TestKubeWorkbenchSystemNamespaceProtectionDryRunInitAndEvents(t *testing.T) {
	svc := &Service{now: func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }}
	var seenDryRun bool
	client := newWorkbenchTestClient(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/api/v1/namespaces/app/configmaps/cfg":
			return jsonResponse(req, http.StatusNotFound, map[string]any{"message": "not found"}), nil
		case req.Method == http.MethodPatch && req.URL.Path == "/api/v1/namespaces/app/configmaps/cfg":
			if req.URL.Query().Get("dryRun") == "All" {
				seenDryRun = true
			}
			return jsonResponse(req, http.StatusOK, map[string]any{"metadata": map[string]any{"name": "cfg"}}), nil
		case req.Method == http.MethodGet && strings.Contains(req.URL.Path, "/log"):
			return jsonResponse(req, http.StatusBadRequest, map[string]any{"message": "a container name must be specified for pod multi-0"}), nil
		default:
			return jsonResponse(req, http.StatusForbidden, map[string]any{"message": "unexpected call " + req.Method + " " + req.URL.Path}), nil
		}
	})

	manifest := `apiVersion: v1
kind: ConfigMap
metadata:
  name: sys-cfg
  namespace: kube-system
data:
  a: b
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: cfg
  namespace: app
data:
  a: b
`
	docs, err := parseMultiYAMLObjects([]byte(manifest))
	if err != nil {
		t.Fatalf("parseMultiYAMLObjects: %v", err)
	}
	results := svc.applyKubeDocsWithClient(context.Background(), client, docs, "app", true)
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Action != "error" || !strings.Contains(results[0].Error, "system namespace") {
		t.Fatalf("kube-system write must be rejected, got %+v", results[0])
	}
	if results[1].Action != "created" || !results[1].DryRun || !seenDryRun {
		t.Fatalf("expected dryRun=All create result, got %+v (seenDryRun=%v)", results[1], seenDryRun)
	}

	// Init container failure must surface as Init:<reason> instead of bare Pending.
	podSummary := summarizePod(map[string]any{
		"metadata": map[string]any{"name": "init-fail", "namespace": "app"},
		"spec": map[string]any{
			"initContainers": []any{map[string]any{"name": "migrate", "image": "db:1"}},
			"containers":     []any{map[string]any{"name": "web", "image": "web:1"}},
		},
		"status": map[string]any{
			"phase": "Pending",
			"initContainerStatuses": []any{
				map[string]any{
					"name": "migrate", "ready": false, "restartCount": float64(3),
					"state": map[string]any{"waiting": map[string]any{"reason": "CrashLoopBackOff"}},
				},
			},
		},
	}, nil)
	if podSummary["waiting_reason"] != "Init:CrashLoopBackOff" {
		t.Fatalf("waiting_reason = %v, want Init:CrashLoopBackOff", podSummary["waiting_reason"])
	}
	if initList, ok := podSummary["init_containers"].([]map[string]any); !ok || len(initList) != 1 {
		t.Fatalf("expected 1 init_container summary, got %+v", podSummary["init_containers"])
	}

	// Events must sort by parsed timestamp rather than raw string order.
	rawEvents, _ := json.Marshal(map[string]any{
		"items": []any{
			map[string]any{"metadata": map[string]any{"name": "older"}, "lastTimestamp": "2026-12-10T10:00:00+02:00"},
			map[string]any{"metadata": map[string]any{"name": "newer"}, "lastTimestamp": "2026-12-10T09:30:00Z"},
		},
	})
	events := parseEventItems(rawEvents)
	if len(events) != 2 || events[0].Name != "newer" {
		t.Fatalf("expected newer event (09:30Z > 08:00Z) first, got %+v", events)
	}

	// StreamWithErrorBody must preserve K8s error body for log error reporting.
	body, status, errPayload, err := client.StreamWithErrorBody(context.Background(), "/api/v1/namespaces/app/pods/multi-0/log")
	if err != nil || status != http.StatusBadRequest || body != nil {
		t.Fatalf("StreamWithErrorBody = (body=%v, status=%d, err=%v)", body != nil, status, err)
	}
	if !strings.Contains(string(errPayload), "a container name must be specified") {
		t.Fatalf("unexpected log error payload: %s", string(errPayload))
	}
}
