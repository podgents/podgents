package bot

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type fakeIPResolver struct {
	ips []string
	err error
}

func (f fakeIPResolver) LookupIPAddr(_ context.Context, _ string) ([]net.IPAddr, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make([]net.IPAddr, 0, len(f.ips))
	for _, s := range f.ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	return out, nil
}

func TestValidateWatcherURLSSRF(t *testing.T) {
	blocked := []string{
		"",
		"   ",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"gopher://example.com/",
		"javascript:alert(1)",
		"https://user:pass@example.com/feed",
		"http://localhost/admin",
		"https://sub.localhost/api",
		"http://printer.local/status",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://127.0.0.1/status",
		"http://127.0.0.2:8080/",
		"http://[::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://10.0.0.1/",
		"http://172.16.5.4/",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/",
		"http://0.0.0.0/",
		"http://[fd00::1]/",
		"http://[fe80::1]/",
		"http://[64:ff9b::127.0.0.1]/",
		"http://198.18.0.1/",
		"https://example.com:99999/",
	}
	for _, raw := range blocked {
		if _, err := ValidateWatcherURL(raw); err == nil {
			t.Errorf("expected ValidateWatcherURL(%q) to fail, got nil", raw)
		}
	}

	allowed := []string{
		"https://example.com/releases.json",
		"http://status.example.org:8080/health?format=json",
		"https://1.1.1.1/cdn-cgi/trace",
	}
	for _, raw := range allowed {
		if _, err := ValidateWatcherURL(raw); err != nil {
			t.Errorf("expected ValidateWatcherURL(%q) to succeed, got %v", raw, err)
		}
	}
}

func TestSafeWatcherDialContextBlocksPrivateResolution(t *testing.T) {
	cases := []struct {
		name string
		ips  []string
	}{
		{"loopback", []string{"127.0.0.1"}},
		{"metadata", []string{"169.254.169.254"}},
		{"private_v4", []string{"10.1.2.3"}},
		{"mixed_public_and_private", []string{"93.184.216.34", "192.168.0.10"}},
		{"cgnat", []string{"100.64.10.1"}},
		{"ipv6_mapped_loopback", []string{"::ffff:127.0.0.1"}},
		{"empty", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dial := makeSafeWatcherDialContext(fakeIPResolver{ips: tc.ips}, time.Second)
			conn, err := dial(context.Background(), "tcp", "rebind.example.com:443")
			if err == nil {
				_ = conn.Close()
				t.Fatalf("expected dial to fail for %v", tc.ips)
			}
		})
	}
}

func TestSafeWatcherRedirectPolicy(t *testing.T) {
	client := newSafeWatcherHTTPClient(2 * time.Second)
	origin, _ := http.NewRequest(http.MethodGet, "https://example.com/start", nil)

	// Redirect to loopback must be blocked.
	badReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1/secret", nil)
	if err := client.CheckRedirect(badReq, []*http.Request{origin}); err == nil {
		t.Fatal("expected redirect to loopback to be blocked")
	}

	// HTTPS to HTTP downgrade on the same host must be rejected.
	downgradeReq, _ := http.NewRequest(http.MethodGet, "http://example.com/downgrade", nil)
	downgradeReq.Header.Set("Authorization", "Bearer leaked")
	if err := client.CheckRedirect(downgradeReq, []*http.Request{origin}); err == nil {
		t.Fatal("expected https->http redirect downgrade to be blocked")
	}

	// Cross-scheme HTTP to HTTPS redirect on the same host strips custom headers.
	httpOrigin, _ := http.NewRequest(http.MethodGet, "http://example.com/start", nil)
	upgradeReq, _ := http.NewRequest(http.MethodGet, "https://example.com/next", nil)
	upgradeReq.Header.Set("Authorization", "Bearer leaked")
	upgradeReq.Header.Set("X-Custom", "secret")
	upgradeReq.Header.Set("Accept", "application/json")
	if err := client.CheckRedirect(upgradeReq, []*http.Request{httpOrigin}); err != nil {
		t.Fatalf("unexpected error on scheme upgrade redirect: %v", err)
	}
	if upgradeReq.Header.Get("Authorization") != "" || upgradeReq.Header.Get("X-Custom") != "" {
		t.Fatal("expected custom headers to be stripped on cross-scheme redirect")
	}
	if upgradeReq.Header.Get("Accept") != "application/json" {
		t.Fatal("expected Accept header to be preserved on cross-scheme redirect")
	}

	// Cross-origin redirect strips custom headers.
	crossReq, _ := http.NewRequest(http.MethodGet, "https://other.example.org/next", nil)
	crossReq.Header.Set("Authorization", "Bearer leaked")
	crossReq.Header.Set("X-Custom", "secret")
	crossReq.Header.Set("Accept", "application/json")
	if err := client.CheckRedirect(crossReq, []*http.Request{origin}); err != nil {
		t.Fatalf("unexpected error on public redirect: %v", err)
	}
	if crossReq.Header.Get("Authorization") != "" || crossReq.Header.Get("X-Custom") != "" {
		t.Fatal("expected custom headers to be stripped on cross-origin redirect")
	}
	if crossReq.Header.Get("Accept") != "application/json" {
		t.Fatal("expected Accept header to be preserved")
	}

	// Too many redirects blocked.
	via := make([]*http.Request, maxWatcherRedirects)
	for i := range via {
		via[i] = &http.Request{URL: &url.URL{Scheme: "https", Host: "example.com"}}
	}
	if err := client.CheckRedirect(crossReq, via); err == nil {
		t.Fatal("expected redirect cap error")
	}
}

func TestStandardWebhookSignAndVerify(t *testing.T) {
	secret, err := GenerateWebhookSecret()
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	if !strings.HasPrefix(secret, WebhookSecretPrefix) {
		t.Fatalf("expected %s prefix, got %q", WebhookSecretPrefix, secret)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	body := []byte(`{"type":"deploy.failed","env":"prod"}`)
	msgID := "msg_01HX123456"
	ts := now.Unix()

	sig, err := SignStandardWebhook(secret, msgID, ts, body)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if err := VerifyStandardWebhook(secret, msgID, "1796637600", sig, body, now, WebhookReplayWindow); err != nil {
		t.Fatalf("verify valid signature: %v", err)
	}

	// Multiple space-delimited signatures (rotation window style) accepted if any v1 matches.
	if err := VerifyStandardWebhook(secret, msgID, "1796637600", "v1,invalidbase64== "+sig, body, now, WebhookReplayWindow); err != nil {
		t.Fatalf("verify multi-signature: %v", err)
	}

	// Tampered body fails.
	if err := VerifyStandardWebhook(secret, msgID, "1796637600", sig, []byte(`{"type":"deploy.ok"}`), now, WebhookReplayWindow); err == nil {
		t.Fatal("expected tampered body rejection")
	}
	// Wrong key fails.
	otherSecret, _ := GenerateWebhookSecret()
	if err := VerifyStandardWebhook(otherSecret, msgID, "1796637600", sig, body, now, WebhookReplayWindow); err == nil {
		t.Fatal("expected wrong secret rejection")
	}
	// Expired timestamp (>5m old) fails.
	oldTS := now.Add(-WebhookReplayWindow - time.Second).Unix()
	oldSig, _ := SignStandardWebhook(secret, msgID, oldTS, body)
	if err := VerifyStandardWebhook(secret, msgID, "1796637299", oldSig, body, now, WebhookReplayWindow); err == nil {
		t.Fatal("expected expired timestamp rejection")
	}
	// Too far future timestamp (>5m ahead) fails.
	futureTS := now.Add(WebhookReplayWindow + 2*time.Second).Unix()
	futureSig, _ := SignStandardWebhook(secret, msgID, futureTS, body)
	if err := VerifyStandardWebhook(secret, msgID, "1796637902", futureSig, body, now, WebhookReplayWindow); err == nil {
		t.Fatal("expected future timestamp rejection")
	}
	// Dot inside webhook-id fails.
	if err := VerifyStandardWebhook(secret, "bad.id", "1796637600", sig, body, now, WebhookReplayWindow); err == nil {
		t.Fatal("expected invalid webhook-id rejection")
	}
}

func TestWebhookAndWatcherFilters(t *testing.T) {
	body := []byte(`{"type":"Release.Published","data":{"status":"FAILED","code":503,"items":[{"name":"API-Gateway","critical":true}]}}`)

	if ok, reason := MatchWebhookFilters("release.published", body,
		[]string{"Release.Published"},
		[]string{"gateway"},
		[]FieldFilter{
			{Path: "data.status", Op: FilterOpEquals, Value: "FAILED"},
			{Path: "data.code", Op: FilterOpEquals, Value: "503"},
			{Path: "data.items.0.name", Op: FilterOpContains, Value: "api-gate"},
			{Path: "data.items.0.critical", Op: FilterOpEquals, Value: "true"},
		},
	); !ok {
		t.Fatalf("expected all filters to match, got reason=%s", reason)
	}

	if ok, reason := MatchWebhookFilters("other.event", body, []string{"release.published"}, nil, nil); ok || reason != "event_type_filtered" {
		t.Fatalf("expected event_type_filtered, got ok=%v reason=%s", ok, reason)
	}
	if ok, reason := MatchWebhookFilters("release.published", body, nil, []string{"nonexistent"}, nil); ok || reason != "keyword_filtered" {
		t.Fatalf("expected keyword_filtered, got ok=%v reason=%s", ok, reason)
	}
	// Equals is exact case-sensitive.
	if ok, reason := MatchWebhookFilters("release.published", body, nil, nil,
		[]FieldFilter{{Path: "data.status", Op: FilterOpEquals, Value: "failed"}}); ok || reason != "field_filtered" {
		t.Fatalf("expected exact field_filtered, got ok=%v reason=%s", ok, reason)
	}
	// Non-JSON fails field filters.
	if ok, reason := MatchWebhookFilters("", []byte("plain text"), nil, nil,
		[]FieldFilter{{Path: "status", Op: FilterOpEquals, Value: "ok"}}); ok || reason != "field_filtered" {
		t.Fatalf("expected non-JSON field_filtered, got ok=%v reason=%s", ok, reason)
	}
}

func TestComputeCompactDiff(t *testing.T) {
	if diff := ComputeCompactDiff("a\nb\n", "a\r\nb\r\n", 1024); diff != "" {
		t.Fatalf("expected empty diff for CRLF-equivalent text, got %q", diff)
	}
	diff := ComputeCompactDiff("line1\nversion=1.0.0\nline3\n", "line1\nversion=1.1.0\nline3\n", 1024)
	if !strings.Contains(diff, "- version=1.0.0") || !strings.Contains(diff, "+ version=1.1.0") {
		t.Fatalf("unexpected diff:\n%s", diff)
	}
	// Truncation preserves valid UTF-8 and honors maxBytes.
	largeNext := strings.Repeat("中文变更行内容测试\n", 100)
	truncated := ComputeCompactDiff("初始行\n", largeNext, 128)
	if len(truncated) > 128 {
		t.Fatalf("expected truncated diff <= 128 bytes, got %d", len(truncated))
	}
	if !strings.HasSuffix(truncated, "...(truncated)") {
		t.Fatalf("expected truncated suffix, got %q", truncated)
	}
}

func TestNormalizeWatcherConfig(t *testing.T) {
	if _, err := normalizeWatcherConfig(WatcherKindHTTP, WatcherConfig{
		Headers: map[string]string{"Host": "evil.com"},
	}); err == nil {
		t.Fatal("expected blocked Host header error")
	}
	if _, err := normalizeWatcherConfig(WatcherKindHTTP, WatcherConfig{
		Method: "POST",
	}); err == nil {
		t.Fatal("expected unsupported POST method error")
	}
	cfg, err := normalizeWatcherConfig(WatcherKindHTTP, WatcherConfig{})
	if err != nil {
		t.Fatalf("default http config failed: %v", err)
	}
	if cfg.Method != http.MethodGet || cfg.TimeoutSeconds != DefaultHTTPWatcherTimeoutSeconds {
		t.Fatalf("unexpected default http config: %+v", cfg)
	}
}
