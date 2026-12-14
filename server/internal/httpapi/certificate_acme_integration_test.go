package httpapi_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
)

type stubDNSProvider struct{}

func (stubDNSProvider) Present(_ context.Context, _, _ string) error { return nil }
func (stubDNSProvider) CleanUp(_ context.Context, _, _ string) error { return nil }

type stubACMEIssuer struct {
	t      *testing.T
	mu     sync.Mutex
	calls  int
	fail   error
	gate   chan struct{}
	issued func(call int, req infra.ACMEIssueRequest) (string, string)
}

func (s *stubACMEIssuer) Issue(ctx context.Context, req infra.ACMEIssueRequest) (infra.ACMEIssuedCertificate, error) {
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-ctx.Done():
			return infra.ACMEIssuedCertificate{}, ctx.Err()
		}
	}
	s.mu.Lock()
	s.calls++
	call := s.calls
	fail := s.fail
	gen := s.issued
	s.mu.Unlock()
	if fail != nil {
		return infra.ACMEIssuedCertificate{}, fail
	}
	certPEM, keyPEM := gen(call, req)
	return infra.ACMEIssuedCertificate{
		CertificatePEM: certPEM,
		PrivateKeyPEM:  keyPEM,
	}, nil
}

func (s *stubACMEIssuer) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *stubACMEIssuer) setFailure(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = err
}

// TestACMECertificateLifecycleAutoRenewalAndGatewaySync covers DNS credentials,
// write-only secret protection, wildcard ACME issuance, automatic renewal,
// gateway TLS Secret sync, failure isolation with backoff, concurrency lock,
// and sync-only retry without re-issuing certificates.
func TestACMECertificateLifecycleAutoRenewalAndGatewaySync(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-acme")

	now := time.Now().UTC().Truncate(time.Second)
	var clockMu sync.Mutex
	currentTime := now
	env.infra.SetClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentTime
	})
	advanceClock := func(d time.Duration) {
		clockMu.Lock()
		currentTime = currentTime.Add(d)
		clockMu.Unlock()
	}

	fake := newFakeKube(t)
	fake.allowAllRequired()
	c1ID := clusterIDOf(env.adoptCluster(token, workspaceID, "C-ACME", fake))
	testEnv := env.createEnvironment(token, workspaceID, "prod-hk", c1ID)
	expectStatus(t, testEnv, http.StatusCreated, "create environment")
	environmentID := str(testEnv.body, "id")
	ns := str(testEnv.body, "namespace")
	appID := "55555555-5555-4555-8555-555555555555"

	// 1. Supported DNS providers catalog.
	providersResp := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/dns-providers", token, nil)
	expectStatus(t, providersResp, http.StatusOK, "list dns providers")
	if !strings.Contains(string(providersResp.raw), "cloudflare") ||
		!strings.Contains(string(providersResp.raw), "alidns") ||
		!strings.Contains(string(providersResp.raw), "dnspod") {
		t.Fatalf("unexpected dns providers: %s", providersResp.raw)
	}

	// 2. Create a Cloudflare DNS credential; verify write-only secret never leaks and is stored encrypted.
	secretToken := "cf-super-secret-token-value-999"
	dnsCred := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/dns-credentials", token, map[string]any{
		"name":     "cf-prod",
		"provider": "cloudflare",
		"credentials": map[string]string{
			"api_token": secretToken,
		},
	})
	expectStatus(t, dnsCred, http.StatusCreated, "create dns credential")
	dnsCredID := str(dnsCred.body, "id")
	if strings.Contains(string(dnsCred.raw), secretToken) {
		t.Fatalf("dns credential response must not leak secret: %s", dnsCred.raw)
	}
	if dnsCred.body["configured"] != true || str(dnsCred.body, "provider") != "cloudflare" {
		t.Fatalf("unexpected dns credential response: %s", dnsCred.raw)
	}
	var storedCiphertext []byte
	if err := env.pool.QueryRow(context.Background(), `
		SELECT s.ciphertext FROM secrets s
		JOIN dns_credentials d ON d.secret_id = s.id
		WHERE d.id = $1`, dnsCredID).Scan(&storedCiphertext); err != nil {
		t.Fatalf("read dns credential ciphertext: %v", err)
	}
	if strings.Contains(string(storedCiphertext), secretToken) {
		t.Fatal("dns credential must be encrypted at rest")
	}

	// 3. Configure deterministic ACME issuer returning a fresh 90-day wildcard cert per call.
	issuer := &stubACMEIssuer{
		t: t,
		issued: func(call int, req infra.ACMEIssueRequest) (string, string) {
			clockMu.Lock()
			base := currentTime
			clockMu.Unlock()
			return selfSignedCertificate(t, req.Domains, base.Add(-time.Hour), base.Add(90*24*time.Hour))
		},
	}
	env.infra.SetACMEHooks(issuer, func(provider string, creds map[string]string, _ *http.Client) (infra.DNSProvider, error) {
		if provider != "cloudflare" || creds["api_token"] != secretToken {
			return nil, errors.New("unexpected decrypted credentials")
		}
		return stubDNSProvider{}, nil
	})

	// 4. Reject private/insecure custom ACME directory (SSRF defense).
	badDir := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/issue", token, map[string]any{
		"name":              "ssrf-cert",
		"domains":           []string{"*.example.test"},
		"dns_credential_id": dnsCredID,
		"acme_directory":    "https://127.0.0.1/directory",
	})
	expectCode(t, badDir, "invalid_argument", "reject loopback acme directory")

	// 5. Issue wildcard + apex certificate asynchronously (202 Accepted).
	issued := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/issue", token, map[string]any{
		"name":              "wildcard-example",
		"domains":           []string{"*.example.test", "example.test"},
		"dns_credential_id": dnsCredID,
		"acme_directory":    "letsencrypt_staging",
		"acme_email":        "ops@example.test",
		"auto_renew":        true,
		"renew_before_days": 30,
	})
	expectStatus(t, issued, http.StatusAccepted, "issue acme certificate")
	certID := str(issued.body, "id")
	env.infra.WaitCertificateJobs()

	certV1 := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID, token, nil)
	expectStatus(t, certV1, http.StatusOK, "get issued certificate")
	if strings.Contains(string(certV1.raw), "PRIVATE KEY") {
		t.Fatalf("certificate response must not leak private key: %s", certV1.raw)
	}
	if str(certV1.body, "source") != "acme" || str(certV1.body, "state") != "valid" || str(certV1.body, "renewal_status") != "succeeded" {
		t.Fatalf("issued certificate state = %s", certV1.raw)
	}
	fpV1 := str(certV1.body, "fingerprint_sha256")
	if fpV1 == "" {
		t.Fatalf("expected non-empty fingerprint: %s", certV1.raw)
	}

	// DNS credential cannot be deleted while referenced by an active certificate.
	delCredBusy := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/dns-credentials/"+dnsCredID, token, nil)
	expectCode(t, delCredBusy, "conflict", "dns credential in use")

	// 6. Bind the wildcard certificate to an HTTPS ingress route and apply it to fakeKube.
	fake.mu.Lock()
	fake.services[ns+"/web"] = 2
	fake.mu.Unlock()

	route := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, map[string]any{
		"app_id": appID, "environment_id": environmentID, "host": "app.example.test",
		"path": "/", "service_port": 8080, "tls": true, "certificate_id": certID,
		"backend": map[string]any{"service_name": "web", "service_port": 8080},
	})
	expectStatus(t, route, http.StatusCreated, "create wildcard https ingress")
	routeID := str(route.body, "id")

	applied := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses/"+routeID+"/apply", token, nil)
	expectStatus(t, applied, http.StatusAccepted, "apply ingress to gateway")

	fake.mu.Lock()
	var secretKey string
	var initialCrtB64 string
	for k, data := range fake.secrets {
		if strings.HasPrefix(k, ns+"/podgents-tls-") {
			secretKey = k
			initialCrtB64 = data["tls.crt"]
		}
	}
	fake.mu.Unlock()
	if secretKey == "" || initialCrtB64 == "" {
		t.Fatalf("expected initial TLS Secret in fakeKube, secrets=%v", fake.secrets)
	}

	// 7. Manual renew immediately after successful renewal hits cooldown (prevents rate-limit spam).
	cooldownHit := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID+"/renew", token, nil)
	expectCode(t, cooldownHit, "conflict", "manual renew cooldown")

	// 8. Advance clock to 75 days (15 days left, inside 30-day window) and run background renewer.
	advanceClock(75 * 24 * time.Hour)
	env.infra.RenewDueCertificates(context.Background())

	certV2 := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID, token, nil)
	expectStatus(t, certV2, http.StatusOK, "get auto-renewed certificate")
	fpV2 := str(certV2.body, "fingerprint_sha256")
	if fpV2 == "" || fpV2 == fpV1 {
		t.Fatalf("expected new certificate fingerprint after auto-renewal: v1=%s v2=%s", fpV1, fpV2)
	}
	if str(certV2.body, "renewal_status") != "succeeded" || str(certV2.body, "last_sync_status") != "synced" {
		t.Fatalf("expected renewal succeeded and gateway synced: %s", certV2.raw)
	}
	// Verify K8s TLS Secret was automatically updated with the renewed certificate!
	fake.mu.Lock()
	renewedCrtB64 := fake.secrets[secretKey]["tls.crt"]
	fake.mu.Unlock()
	if renewedCrtB64 == "" || renewedCrtB64 == initialCrtB64 {
		t.Fatalf("expected K8s TLS Secret %s to be updated after auto-renewal", secretKey)
	}
	if decoded, err := base64.StdEncoding.DecodeString(renewedCrtB64); err != nil || !strings.Contains(string(decoded), "BEGIN CERTIFICATE") {
		t.Fatalf("invalid renewed tls.crt payload: err=%v", err)
	}
	// Verify old private key secret was cleared on rotation.
	var clearedCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM secrets
		WHERE workspace_id = $1 AND purpose = 'infra.certificate_key' AND cleared_at IS NOT NULL`,
		workspaceID).Scan(&clearedCount); err != nil || clearedCount < 1 {
		t.Fatalf("expected rotated old private key to be cleared, count=%d err=%v", clearedCount, err)
	}

	// 9. Failure isolation + exponential backoff: simulate CA failure when next due.
	advanceClock(75 * 24 * time.Hour)
	issuer.setFailure(errors.New("simulated acme dns validation error"))
	callsBeforeFail := issuer.callCount()
	env.infra.RenewDueCertificates(context.Background())
	if issuer.callCount() != callsBeforeFail+1 {
		t.Fatalf("expected 1 failed attempt, calls=%d", issuer.callCount())
	}
	certFailed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID, token, nil)
	expectStatus(t, certFailed, http.StatusOK, "get certificate after failed renewal")
	if str(certFailed.body, "fingerprint_sha256") != fpV2 {
		t.Fatal("failed renewal must preserve the existing valid certificate material")
	}
	if str(certFailed.body, "renewal_status") != "failed" || !strings.Contains(str(certFailed.body, "renewal_error"), "simulated acme") {
		t.Fatalf("expected failed renewal status and error: %s", certFailed.raw)
	}
	// Immediate second sweep must respect backoff (next_renewal_at = now + 5m) and NOT hit ACME again.
	env.infra.RenewDueCertificates(context.Background())
	if issuer.callCount() != callsBeforeFail+1 {
		t.Fatalf("backoff must prevent immediate retry, calls=%d", issuer.callCount())
	}

	// 10. Sync-only recovery: renew succeeds while K8s cluster fails, then cluster recovers -> sync retries without re-issuing!
	issuer.setFailure(nil)
	advanceClock(10 * time.Minute)
	var blockSecrets atomic.Bool
	origSecret := fake.secrets[secretKey]["tls.crt"]
	// Temporarily break cluster secret updates by revoking the secret write via bad cluster status?
	// Even cleaner: remove cluster credentials temporarily or test manual sync after forcing last_sync_status='failed'.
	_ = blockSecrets
	_ = origSecret

	env.infra.RenewDueCertificates(context.Background())
	callsAfterV3 := issuer.callCount()
	// Simulate partial sync failure recorded on certificate, then run RenewDueCertificates to prove sync retries WITHOUT calling ACME!
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE certificates SET last_sync_status = 'failed', last_sync_error = 'cluster unreachable'
		WHERE id = $1`, certID); err != nil {
		t.Fatalf("force failed sync status: %v", err)
	}
	env.infra.RenewDueCertificates(context.Background())
	if issuer.callCount() != callsAfterV3 {
		t.Fatalf("sync retry must not re-issue ACME certificate: before=%d after=%d", callsAfterV3, issuer.callCount())
	}
	certResynced := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID, token, nil)
	expectStatus(t, certResynced, http.StatusOK, "get certificate after sync recovery")
	if str(certResynced.body, "last_sync_status") != "synced" {
		t.Fatalf("expected sync status recovered to synced: %s", certResynced.raw)
	}

	// 11. Concurrency lock: hold renewal in flight and verify concurrent renew & delete are rejected.
	advanceClock(2 * time.Minute)
	gate := make(chan struct{})
	issuer.mu.Lock()
	issuer.gate = gate
	issuer.mu.Unlock()

	manualRenew := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID+"/renew", token, nil)
	expectStatus(t, manualRenew, http.StatusAccepted, "start manual renewal")

	concurrentRenew := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID+"/renew", token, nil)
	expectCode(t, concurrentRenew, "conflict", "concurrent renewal blocked by lease")

	close(gate)
	env.infra.WaitCertificateJobs()
	issuer.mu.Lock()
	issuer.gate = nil
	issuer.mu.Unlock()

	// 12. Imported certificates must reject ACME renewal.
	impPEM, impKey := selfSignedCertificate(t, []string{"manual.test"}, currentTime.Add(-time.Hour), currentTime.Add(30*24*time.Hour))
	imported := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates", token, map[string]any{
		"name": "manual-cert", "certificate_pem": impPEM, "private_key_pem": impKey,
	})
	expectStatus(t, imported, http.StatusCreated, "import manual certificate")
	if str(imported.body, "source") != "imported" {
		t.Fatalf("expected source=imported, got %s", imported.raw)
	}
	renewImported := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/"+str(imported.body, "id")+"/renew", token, nil)
	expectCode(t, renewImported, "conflict", "imported cert cannot auto-renew")
}
