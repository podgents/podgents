package infra

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// loadOrCreateACMEAccount retrieves or creates a persisted ECDSA account key for the workspace/directory/email tuple.
func (s *Service) loadOrCreateACMEAccount(ctx context.Context, workspaceID, directoryURL, email string) (*ecdsa.PrivateKey, string, string, error) {
	readExisting := func() (string, string, string, bool, error) {
		var id, accountURI, keySecretID string
		err := s.pool.QueryRow(ctx, `
			SELECT id::text, account_uri, key_secret_id::text
			FROM acme_accounts
			WHERE workspace_id = $1 AND directory_url = $2 AND email = $3`,
			workspaceID, directoryURL, email).Scan(&id, &accountURI, &keySecretID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return "", "", "", false, nil
			}
			return "", "", "", false, errUnavailable("")
		}
		return id, accountURI, keySecretID, true, nil
	}

	accountID, accountURI, keySecretID, found, err := readExisting()
	if err != nil {
		return nil, "", "", err
	}
	if !found {
		key, genErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if genErr != nil {
			return nil, "", "", fmt.Errorf("generate acme account key: %w", genErr)
		}
		keyDER, marshalErr := x509.MarshalECPrivateKey(key)
		if marshalErr != nil {
			return nil, "", "", fmt.Errorf("marshal acme account key: %w", marshalErr)
		}
		keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))

		tx, txErr := s.pool.Begin(ctx)
		if txErr != nil {
			return nil, "", "", errUnavailable("")
		}
		defer func() { _ = tx.Rollback(ctx) }()
		secretID, storeErr := s.storeSecretTx(ctx, tx, workspaceID, "infra.acme_account_key", directoryURL, keyPEM)
		if storeErr != nil {
			return nil, "", "", storeErr
		}
		insertedID, insErr := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO acme_accounts (workspace_id, directory_url, email, key_secret_id, updated_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (workspace_id, directory_url, email) DO NOTHING
			RETURNING id::text`,
			workspaceID, directoryURL, email, secretID, s.now())
		if insErr != nil && !sqlkit.IsNotFound(insErr) {
			return nil, "", "", errUnavailable("")
		}
		if sqlkit.IsNotFound(insErr) {
			// Another goroutine registered first; roll back unused secret and load theirs.
			_ = tx.Rollback(ctx)
			accountID, accountURI, keySecretID, found, err = readExisting()
			if err != nil || !found {
				return nil, "", "", errUnavailable("")
			}
		} else {
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return nil, "", "", errUnavailable("")
			}
			return key, insertedID, "", nil
		}
	}

	keyPEM, err := s.openSecret(ctx, workspaceID, keySecretID)
	if err != nil {
		return nil, "", "", fmt.Errorf("open acme account key: %w", err)
	}
	block, _ := pem.Decode([]byte(strings.TrimSpace(keyPEM)))
	if block == nil {
		return nil, "", "", fmt.Errorf("decode acme account key failed")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, "", "", fmt.Errorf("parse acme account key: %w", err)
	}
	return key, accountID, accountURI, nil
}

// issueACMECertificate runs an RFC 8555 DNS-01 order using golang.org/x/crypto/acme.
func (s *Service) issueACMECertificate(ctx context.Context, req ACMEIssueRequest) (ACMEIssuedCertificate, error) {
	if s.opts.ACMEIssuer != nil {
		return s.opts.ACMEIssuer.Issue(ctx, req)
	}
	accountKey, accountID, accountURI, err := s.loadOrCreateACMEAccount(ctx, req.WorkspaceID, req.DirectoryURL, req.Email)
	if err != nil {
		return ACMEIssuedCertificate{}, err
	}
	client := &acme.Client{
		Key:          accountKey,
		DirectoryURL: req.DirectoryURL,
		HTTPClient:   s.acmeHTTPClient(),
		UserAgent:    "podgents-acme/1.0",
	}
	if accountURI != "" {
		client.KID = acme.KeyID(accountURI)
	}

	acct := &acme.Account{}
	if req.Email != "" {
		acct.Contact = []string{"mailto:" + req.Email}
	}
	registered, regErr := client.Register(ctx, acct, acme.AcceptTOS)
	if regErr != nil {
		if errors.Is(regErr, acme.ErrAccountAlreadyExists) {
			if existing, getErr := client.GetReg(ctx, ""); getErr == nil && existing != nil {
				registered = existing
			}
		} else {
			return ACMEIssuedCertificate{}, wrapACMEError("register account", regErr)
		}
	}
	if registered != nil && registered.URI != "" && registered.URI != accountURI {
		client.KID = acme.KeyID(registered.URI)
		_, _ = s.pool.Exec(ctx, `
			UPDATE acme_accounts SET account_uri = $2, updated_at = $3 WHERE id = $1`,
			accountID, registered.URI, s.now())
	}

	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(req.Domains...))
	if err != nil {
		return ACMEIssuedCertificate{}, wrapACMEError("authorize order", err)
	}

	type presentedChallenge struct {
		authzURI string
		chal     *acme.Challenge
		fqdn     string
		value    string
	}
	presented := make([]presentedChallenge, 0, len(order.AuthzURLs))
	defer func() {
		if len(presented) == 0 {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, item := range presented {
			_ = req.Provider.CleanUp(cleanupCtx, item.fqdn, item.value)
		}
	}()

	// Present all DNS-01 TXT records before accepting so wildcard and apex orders coexist cleanly.
	for _, authzURL := range order.AuthzURLs {
		authz, err := client.GetAuthorization(ctx, authzURL)
		if err != nil {
			return ACMEIssuedCertificate{}, wrapACMEError("get authorization", err)
		}
		if authz.Status == acme.StatusValid {
			continue
		}
		if authz.Status != acme.StatusPending {
			return ACMEIssuedCertificate{}, fmt.Errorf("authorization for %s has unexpected status %s", authz.Identifier.Value, authz.Status)
		}
		var dnsChal *acme.Challenge
		for _, ch := range authz.Challenges {
			if ch.Type == "dns-01" {
				dnsChal = ch
				break
			}
		}
		if dnsChal == nil {
			return ACMEIssuedCertificate{}, fmt.Errorf("ca did not offer dns-01 challenge for %s", authz.Identifier.Value)
		}
		txtValue, err := client.DNS01ChallengeRecord(dnsChal.Token)
		if err != nil {
			return ACMEIssuedCertificate{}, fmt.Errorf("compute dns-01 record: %w", err)
		}
		baseDomain := strings.TrimPrefix(strings.ToLower(authz.Identifier.Value), "*.")
		fqdn := "_acme-challenge." + baseDomain + "."
		if err := req.Provider.Present(ctx, fqdn, txtValue); err != nil {
			return ACMEIssuedCertificate{}, fmt.Errorf("dns present %s: %w", fqdn, err)
		}
		presented = append(presented, presentedChallenge{
			authzURI: authz.URI,
			chal:     dnsChal,
			fqdn:     fqdn,
			value:    txtValue,
		})
	}

	// Wait for TXT record visibility before notifying the CA to validate.
	for _, item := range presented {
		if err := s.waitDNSPropagation(ctx, item.fqdn, item.value); err != nil {
			return ACMEIssuedCertificate{}, err
		}
	}

	// Accept challenges and wait for CA validation.
	for _, item := range presented {
		if _, err := client.Accept(ctx, item.chal); err != nil {
			return ACMEIssuedCertificate{}, wrapACMEError("accept challenge", err)
		}
		if _, err := client.WaitAuthorization(ctx, item.authzURI); err != nil {
			return ACMEIssuedCertificate{}, wrapACMEError("verify authorization", err)
		}
	}

	readyOrder, err := client.WaitOrder(ctx, order.URI)
	if err != nil {
		return ACMEIssuedCertificate{}, wrapACMEError("wait order", err)
	}

	certKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return ACMEIssuedCertificate{}, fmt.Errorf("generate certificate key: %w", err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		DNSNames: req.Domains,
	}, certKey)
	if err != nil {
		return ACMEIssuedCertificate{}, fmt.Errorf("create csr: %w", err)
	}
	derChain, _, err := client.CreateCertFromOrder(ctx, readyOrder, csrDER, true)
	if err != nil {
		return ACMEIssuedCertificate{}, wrapACMEError("finalize order", err)
	}
	if len(derChain) == 0 {
		return ACMEIssuedCertificate{}, fmt.Errorf("ca returned empty certificate chain")
	}

	var certBuf strings.Builder
	for _, der := range derChain {
		certBuf.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(certKey)
	if err != nil {
		return ACMEIssuedCertificate{}, fmt.Errorf("marshal certificate private key: %w", err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))

	return ACMEIssuedCertificate{
		CertificatePEM: certBuf.String(),
		PrivateKeyPEM:  keyPEM,
	}, nil
}

func (s *Service) waitDNSPropagation(ctx context.Context, fqdn, expected string) error {
	lookup := s.opts.TXTLookup
	if lookup == nil {
		lookup = net.DefaultResolver.LookupTXT
	}
	timeout := s.opts.DNSPropagationTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	interval := s.opts.DNSPropagationInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	name := strings.TrimSuffix(fqdn, ".")
	deadline := time.Now().Add(timeout)
	for {
		lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		records, err := lookup(lookupCtx, name)
		cancel()
		if err == nil {
			for _, rec := range records {
				if strings.TrimSpace(rec) == expected {
					return nil
				}
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("dns propagation timeout waiting for TXT %s", name)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
