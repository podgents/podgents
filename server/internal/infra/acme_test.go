package infra

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeACMEDomainsAndDirectory(t *testing.T) {
	svc := &Service{}

	domains, err := normalizeACMEDomains([]string{" *.Example.COM. ", "example.com", "*.example.com"})
	if err != nil {
		t.Fatalf("normalizeACMEDomains failed: %v", err)
	}
	if len(domains) != 2 || domains[0] != "*.example.com" || domains[1] != "example.com" {
		t.Fatalf("unexpected domains: %v", domains)
	}

	for _, bad := range [][]string{
		{},
		{"*.*.example.com"},
		{"*.com"},
		{"127.0.0.1"},
		{"https://example.com"},
		{"bad domain.com"},
	} {
		if _, err := normalizeACMEDomains(bad); err == nil {
			t.Errorf("expected invalid domains error for %v", bad)
		}
	}

	if dir, err := svc.normalizeACMEDirectory(""); err != nil || dir != ACMEDirectoryLetsEncrypt {
		t.Fatalf("default directory = %q, err = %v", dir, err)
	}
	if dir, err := svc.normalizeACMEDirectory("letsencrypt_staging"); err != nil || dir != ACMEDirectoryLetsEncryptStaging {
		t.Fatalf("staging directory = %q, err = %v", dir, err)
	}
	if dir, err := svc.normalizeACMEDirectory("https://acme.custom.example/directory"); err != nil || dir != "https://acme.custom.example/directory" {
		t.Fatalf("custom https directory = %q, err = %v", dir, err)
	}

	for _, badDir := range []string{
		"http://acme-v02.api.letsencrypt.org/directory",
		"https://localhost/directory",
		"https://127.0.0.1/directory",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.1/directory",
		"https://192.168.1.5/directory",
		"https://[::1]/directory",
		"https://user:pass@acme.example/directory",
	} {
		if _, err := svc.normalizeACMEDirectory(badDir); err == nil {
			t.Errorf("expected SSRF/scheme rejection for directory %q", badDir)
		}
	}
}

func TestValidateDNSProviderCredentials(t *testing.T) {
	p, creds, err := validateDNSProviderCredentials("CloudFlare", map[string]string{"api_token": " tok-123 "})
	if err != nil || p != "cloudflare" || creds["api_token"] != "tok-123" {
		t.Fatalf("got (%q, %v, %v)", p, creds, err)
	}
	if _, _, err := validateDNSProviderCredentials("unknown", map[string]string{"api_token": "x"}); err == nil {
		t.Fatal("expected error for unknown provider")
	}
	if _, _, err := validateDNSProviderCredentials("cloudflare", map[string]string{"api_token": ""}); err == nil {
		t.Fatal("expected error for missing api_token")
	}
	if _, _, err := validateDNSProviderCredentials("cloudflare", map[string]string{"api_token": "x", "extra": "y"}); err == nil {
		t.Fatal("expected error for unknown credential field")
	}
	if _, _, err := validateDNSProviderCredentials("alidns", map[string]string{"access_key_id": "id"}); err == nil {
		t.Fatal("expected error for missing access_key_secret")
	}
	if _, _, err := validateDNSProviderCredentials("dnspod", map[string]string{"secret_id": "id"}); err == nil {
		t.Fatal("expected error for missing secret_key")
	}
}

func TestCertificateBackoffRespectsRateLimit(t *testing.T) {
	if got := certificateBackoff(1, errors.New("dns timeout")); got != 5*time.Minute {
		t.Fatalf("attempt 1 backoff = %v, want 5m", got)
	}
	if got := certificateBackoff(2, errors.New("dns timeout")); got != 10*time.Minute {
		t.Fatalf("attempt 2 backoff = %v, want 10m", got)
	}
	if got := certificateBackoff(20, errors.New("dns timeout")); got != 24*time.Hour {
		t.Fatalf("capped backoff = %v, want 24h", got)
	}
	rl := &acmeRateLimitError{err: errors.New("429"), retryAfter: 2 * time.Hour}
	if got := certificateBackoff(1, rl); got != 2*time.Hour {
		t.Fatalf("rate-limited backoff = %v, want 2h", got)
	}
}

func TestCloudflareDNSProviderPresentAndCleanUp(t *testing.T) {
	var mu sync.Mutex
	created := map[string]string{}
	deleted := map[string]bool{}
	nextID := 1

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"unauthorized"}]}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones":
			if r.URL.Query().Get("name") == "example.com" {
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone-1","name":"example.com"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/zones/zone-1/dns_records":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			id := "rec-" + string(rune('0'+nextID))
			nextID++
			created[id] = body["name"].(string) + "=" + body["content"].(string)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"` + id + `"}}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/zones/zone-1/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone-1/dns_records/")
			mu.Lock()
			deleted[id] = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"` + id + `"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	provider := &cloudflareDNSProvider{
		apiToken: "cf-secret-token",
		baseURL:  srv.URL,
		client:   srv.Client(),
		records:  map[string][]cloudflareRecordRef{},
	}

	// Simulate wildcard + apex sharing the same _acme-challenge FQDN with two distinct TXT values.
	if err := provider.Present(context.Background(), "_acme-challenge.example.com.", "val-1"); err != nil {
		t.Fatalf("present 1 failed: %v", err)
	}
	if err := provider.Present(context.Background(), "_acme-challenge.example.com.", "val-2"); err != nil {
		t.Fatalf("present 2 failed: %v", err)
	}
	if err := provider.CleanUp(context.Background(), "_acme-challenge.example.com.", "val-1"); err != nil {
		t.Fatalf("cleanup 1 failed: %v", err)
	}
	if err := provider.CleanUp(context.Background(), "_acme-challenge.example.com.", "val-2"); err != nil {
		t.Fatalf("cleanup 2 failed: %v", err)
	}
	if len(created) != 2 || len(deleted) != 2 {
		t.Fatalf("created=%v deleted=%v", created, deleted)
	}
}

func TestAliDNSProviderPresentAndCleanUp(t *testing.T) {
	var actions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		values, err := url.ParseQuery(string(raw))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if values.Get("Signature") == "" || values.Get("AccessKeyId") != "ak-id" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"Code":"InvalidSignature","Message":"missing signature"}`))
			return
		}
		action := values.Get("Action")
		actions = append(actions, action)
		switch action {
		case "DescribeDomains":
			if values.Get("KeyWord") == "example.com" {
				_, _ = w.Write([]byte(`{"Domains":{"Domain":[{"DomainName":"example.com"}]}}`))
			} else {
				_, _ = w.Write([]byte(`{"Domains":{"Domain":[]}}`))
			}
		case "AddDomainRecord":
			if values.Get("RR") != "_acme-challenge.sub" || values.Get("Type") != "TXT" || values.Get("Value") != "txt-abc" {
				t.Errorf("unexpected AddDomainRecord params: %v", values)
			}
			_, _ = w.Write([]byte(`{"RecordId":"ali-rec-1"}`))
		case "DeleteDomainRecord":
			if values.Get("RecordId") != "ali-rec-1" {
				t.Errorf("unexpected RecordId: %s", values.Get("RecordId"))
			}
			_, _ = w.Write([]byte(`{"RecordId":"ali-rec-1"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	provider := &alidnsProvider{
		accessKeyID:     "ak-id",
		accessKeySecret: "ak-secret",
		endpoint:        srv.URL,
		client:          srv.Client(),
		records:         map[string][]string{},
	}
	if err := provider.Present(context.Background(), "_acme-challenge.sub.example.com.", "txt-abc"); err != nil {
		t.Fatalf("alidns present failed: %v", err)
	}
	if err := provider.CleanUp(context.Background(), "_acme-challenge.sub.example.com.", "txt-abc"); err != nil {
		t.Fatalf("alidns cleanup failed: %v", err)
	}
	if len(actions) < 3 {
		t.Fatalf("expected DescribeDomains/AddDomainRecord/DeleteDomainRecord, got %v", actions)
	}
}

func TestDNSPodProviderPresentAndCleanUp(t *testing.T) {
	var actions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential=tc-id/") || !strings.Contains(auth, "Signature=") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		action := r.Header.Get("X-TC-Action")
		actions = append(actions, action)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch action {
		case "DescribeDomain":
			if body["Domain"] == "example.com" {
				_, _ = w.Write([]byte(`{"Response":{"DomainInfo":{"Domain":"example.com"}}}`))
			} else {
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"ResourceNotFound.NoDataOfDomain","Message":"not found"}}}`))
			}
		case "CreateRecord":
			if body["SubDomain"] != "_acme-challenge" || body["RecordType"] != "TXT" || body["Value"] != "dp-val" {
				t.Errorf("unexpected CreateRecord body: %v", body)
			}
			_, _ = w.Write([]byte(`{"Response":{"RecordId":4242}}`))
		case "DeleteRecord":
			if body["Domain"] != "example.com" || int(body["RecordId"].(float64)) != 4242 {
				t.Errorf("unexpected DeleteRecord body: %v", body)
			}
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"ok"}}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	provider := &dnspodProvider{
		secretID:  "tc-id",
		secretKey: "tc-secret",
		endpoint:  srv.URL,
		host:      "dnspod.tencentcloudapi.com",
		client:    srv.Client(),
		records:   map[string][]dnspodRecordRef{},
	}
	if err := provider.Present(context.Background(), "_acme-challenge.example.com.", "dp-val"); err != nil {
		t.Fatalf("dnspod present failed: %v", err)
	}
	if err := provider.CleanUp(context.Background(), "_acme-challenge.example.com.", "dp-val"); err != nil {
		t.Fatalf("dnspod cleanup failed: %v", err)
	}
	if len(actions) < 3 {
		t.Fatalf("expected DescribeDomain/CreateRecord/DeleteRecord, got %v", actions)
	}
}
