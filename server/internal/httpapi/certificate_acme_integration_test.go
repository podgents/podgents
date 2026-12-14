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

	// 10. Post-commit interruption recovery: cancel caller context as ACME finishes so the
	// renewed cert commits atomically with last_sync_status='pending', leaving the gateway
	// Secret stale until the next scheduler sweep recovers sync WITHOUT re-issuing.
	issuer.setFailure(nil)
	advanceClock(10 * time.Minute)
	interruptCtx, cancelInterrupt := context.WithCancel(context.Background())
	fake.mu.Lock()
	crtBeforeInterrupt := fake.secrets[secretKey]["tls.crt"]
	fake.mu.Unlock()
	origIssuedFn := issuer.issued
	issuer.mu.Lock()
	issuer.issued = func(call int, req infra.ACMEIssueRequest) (string, string) {
		certPEM, keyPEM := origIssuedFn(call, req)
		cancelInterrupt()
		return certPEM, keyPEM
	}
	issuer.mu.Unlock()

	env.infra.RenewDueCertificates(interruptCtx)
	issuer.mu.Lock()
	issuer.issued = origIssuedFn
	issuer.mu.Unlock()
	callsAfterInterrupt := issuer.callCount()

	certPendingSync := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID, token, nil)
	expectStatus(t, certPendingSync, http.StatusOK, "get certificate after post-commit interruption")
	fpV3 := str(certPendingSync.body, "fingerprint_sha256")
	if fpV3 == "" || fpV3 == fpV2 {
		t.Fatalf("expected renewed certificate committed before interruption: v2=%s v3=%s", fpV2, fpV3)
	}
	if str(certPendingSync.body, "last_sync_status") != "pending" {
		t.Fatalf("expected atomic pending sync status after interrupted post-commit sync: %s", certPendingSync.raw)
	}
	fake.mu.Lock()
	if fake.secrets[secretKey]["tls.crt"] != crtBeforeInterrupt {
		fake.mu.Unlock()
		t.Fatal("expected gateway TLS Secret still stale before recovery sweep")
	}
	fake.mu.Unlock()

	// Next sweep must complete the pending gateway sync WITHOUT re-issuing ACME.
	env.infra.RenewDueCertificates(context.Background())
	if issuer.callCount() != callsAfterInterrupt {
		t.Fatalf("pending sync recovery must not re-issue ACME certificate: before=%d after=%d", callsAfterInterrupt, issuer.callCount())
	}
	certResynced := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID, token, nil)
	expectStatus(t, certResynced, http.StatusOK, "get certificate after pending sync recovery")
	if str(certResynced.body, "last_sync_status") != "synced" {
		t.Fatalf("expected sync status recovered to synced: %s", certResynced.raw)
	}
	fake.mu.Lock()
	crtAfterRecovery := fake.secrets[secretKey]["tls.crt"]
	fake.mu.Unlock()
	if crtAfterRecovery == crtBeforeInterrupt {
		t.Fatal("expected gateway TLS Secret updated after pending sync recovery")
	}

	// 11a. Non-409 interleaved write guard: a newer certificate commits and updates K8s Secret
	// right before/during this sync's GET; because GET runs before DB fingerprint verification,
	// the stale sync sees the newer fingerprint and aborts WITHOUT issuing PUT at all.
	var interleaveTriggered atomic.Bool
	fake.mu.Lock()
	writesBeforeInterleave := fake.secretWrites
	fake.onSecretGet = func(k string) {
		if k == secretKey && interleaveTriggered.CompareAndSwap(false, true) {
			fake.mu.Lock()
			fake.secrets[secretKey]["tls.crt"] = "newer-cert-via-interleave"
			fake.mu.Unlock()
			_, _ = env.pool.Exec(context.Background(), `
				UPDATE certificates
				SET fingerprint_sha256 = 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee',
				    last_sync_status = 'pending'
				WHERE id = $1`, certID)
		}
	}
	fake.mu.Unlock()
	interleaveSyncResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID+"/sync", token, nil)
	expectStatus(t, interleaveSyncResp, http.StatusOK, "interleaved stale sync aborts cleanly")
	fake.mu.Lock()
	fake.onSecretGet = nil
	afterInterleaveCrt := fake.secrets[secretKey]["tls.crt"]
	writesAfterInterleave := fake.secretWrites
	fake.mu.Unlock()
	if !interleaveTriggered.Load() {
		t.Fatal("expected interleaved GET hook to trigger")
	}
	if writesAfterInterleave != writesBeforeInterleave {
		t.Fatalf("stale sync must not issue PUT after GET sees newer DB fingerprint: before=%d after=%d",
			writesBeforeInterleave, writesAfterInterleave)
	}
	if afterInterleaveCrt != "newer-cert-via-interleave" {
		t.Fatalf("interleaved stale sync overwrote newer secret: got %q", afterInterleaveCrt)
	}
	if str(interleaveSyncResp.body, "last_sync_status") != "pending" {
		t.Fatalf("stale sync must not clobber newer cert pending status: %s", interleaveSyncResp.raw)
	}
	if _, err := env.pool.Exec(context.Background(), `UPDATE certificates SET fingerprint_sha256 = $2 WHERE id = $1`, certID, fpV3); err != nil {
		t.Fatalf("restore fingerprint after interleave: %v", err)
	}

	// 11b. 409 Conflict retry must abort instead of overwriting a newer certificate version.
	var conflictTriggered atomic.Bool
	fake.mu.Lock()
	fake.secrets[secretKey]["tls.crt"] = "newer-cert-already-pushed"
	fake.onSecretPut = func(k string) int {
		if k == secretKey && conflictTriggered.CompareAndSwap(false, true) {
			// Simulate a newer certificate version committing while this sync was in flight.
			_, _ = env.pool.Exec(context.Background(), `
				UPDATE certificates SET fingerprint_sha256 = 'ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff'
				WHERE id = $1`, certID)
			return http.StatusConflict
		}
		return 0
	}
	fake.mu.Unlock()
	staleSyncResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID+"/sync", token, nil)
	expectStatus(t, staleSyncResp, http.StatusOK, "stale sync returns cleanly without clobbering")
	fake.mu.Lock()
	fake.onSecretPut = nil
	afterConflictCrt := fake.secrets[secretKey]["tls.crt"]
	fake.mu.Unlock()
	if !conflictTriggered.Load() {
		t.Fatal("expected 409 conflict hook to trigger")
	}
	if afterConflictCrt != "newer-cert-already-pushed" {
		t.Fatalf("409 retry must not overwrite newer certificate secret: got %q", afterConflictCrt)
	}
	// Restore real fingerprint for subsequent checks.
	if _, err := env.pool.Exec(context.Background(), `UPDATE certificates SET fingerprint_sha256 = $2 WHERE id = $1`, certID, fpV3); err != nil {
		t.Fatalf("restore fingerprint: %v", err)
	}

	// 12. Dual-replica concurrent RenewDueCertificates: only one worker claims and issues.
	advanceClock(75 * 24 * time.Hour)
	callsBeforeDual := issuer.callCount()
	dualGate := make(chan struct{})
	issuer.mu.Lock()
	issuer.gate = dualGate
	issuer.mu.Unlock()

	var dualWg sync.WaitGroup
	dualWg.Add(2)
	go func() {
		defer dualWg.Done()
		env.infra.RenewDueCertificates(context.Background())
	}()
	go func() {
		defer dualWg.Done()
		env.infra.RenewDueCertificates(context.Background())
	}()
	time.Sleep(100 * time.Millisecond)
	close(dualGate)
	dualWg.Wait()
	issuer.mu.Lock()
	issuer.gate = nil
	issuer.mu.Unlock()
	if got := issuer.callCount() - callsBeforeDual; got != 1 {
		t.Fatalf("dual-replica concurrent sweep must issue exactly once, got %d", got)
	}

	// 13. Manual renew respects CA Retry-After rate limit window.
	advanceClock(75 * 24 * time.Hour)
	issuer.setFailure(infra.NewACMERateLimitError(errors.New("429 too many requests"), 2*time.Hour))
	env.infra.RenewDueCertificates(context.Background())
	rateLimitedManual := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certID+"/renew", token, nil)
	expectCode(t, rateLimitedManual, "conflict", "manual renew blocked during CA Retry-After")
	issuer.setFailure(nil)
	advanceClock(2*time.Hour + time.Minute)

	// 14. Concurrency lock: hold manual renewal in flight and verify concurrent renew is rejected.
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

	// 15. Short-lived certificate (6-day lifetime with renew_before_days=30) must NOT loop on consecutive sweeps.
	issuer.mu.Lock()
	issuer.issued = func(call int, req infra.ACMEIssueRequest) (string, string) {
		clockMu.Lock()
		base := currentTime
		clockMu.Unlock()
		return selfSignedCertificate(t, req.Domains, base, base.Add(6*24*time.Hour))
	}
	issuer.mu.Unlock()
	shortCert := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates/issue", token, map[string]any{
		"name":              "short-lived-cert",
		"domains":           []string{"short.example.test"},
		"dns_credential_id": dnsCredID,
		"acme_directory":    "letsencrypt_staging",
		"auto_renew":        true,
		"renew_before_days": 30,
	})
	expectStatus(t, shortCert, http.StatusAccepted, "issue short-lived certificate")
	env.infra.WaitCertificateJobs()

	callsAfterShortIssue := issuer.callCount()
	// Immediate sweep and +3d (50% lifetime) must NOT renew a 6-day certificate.
	env.infra.RenewDueCertificates(context.Background())
	advanceClock(3 * 24 * time.Hour)
	env.infra.RenewDueCertificates(context.Background())
	if issuer.callCount() != callsAfterShortIssue {
		t.Fatalf("short-lived cert must not renew before 2/3 lifetime elapsed: before=%d after=%d",
			callsAfterShortIssue, issuer.callCount())
	}
	// At +4.5d (> 2/3 lifetime, <= 2 days left), exactly one renewal occurs, and immediate next sweep does NOT loop.
	advanceClock(36 * time.Hour)
	env.infra.RenewDueCertificates(context.Background())
	if issuer.callCount() != callsAfterShortIssue+1 {
		t.Fatalf("expected 1 renewal for short-lived cert past 2/3 lifetime: got %d", issuer.callCount()-callsAfterShortIssue)
	}
	env.infra.RenewDueCertificates(context.Background())
	if issuer.callCount() != callsAfterShortIssue+1 {
		t.Fatalf("short-lived cert must not re-renew on immediate follow-up sweep: got %d", issuer.callCount()-callsAfterShortIssue)
	}

	// 16. Imported certificates must reject ACME renewal.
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
