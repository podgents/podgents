package infra

import (
	"bytes"
	"context"
	"crypto"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Certificate is metadata for an imported or ACME-managed HTTPS certificate.
// Private keys are write-only and never echoed in responses.
type Certificate struct {
	ID                   string     `json:"id"`
	Name                 string     `json:"name"`
	Source               string     `json:"source"`
	ChallengeType        string     `json:"challenge_type,omitempty"`
	ACMEDirectory        string     `json:"acme_directory,omitempty"`
	ACMEEmail            string     `json:"acme_email,omitempty"`
	DNSCredentialID      *string    `json:"dns_credential_id,omitempty"`
	DNSCredentialName    string     `json:"dns_credential_name,omitempty"`
	DNSProvider          string     `json:"dns_provider,omitempty"`
	AutoRenew            bool       `json:"auto_renew"`
	RenewBeforeDays      int        `json:"renew_before_days,omitempty"`
	RenewalStatus        string     `json:"renewal_status,omitempty"`
	RenewalError         string     `json:"renewal_error,omitempty"`
	RenewalAttempts      int        `json:"renewal_attempts,omitempty"`
	LastRenewedAt        *time.Time `json:"last_renewed_at,omitempty"`
	LastRenewalAttemptAt *time.Time `json:"last_renewal_attempt_at,omitempty"`
	NextRenewalAt        *time.Time `json:"next_renewal_at,omitempty"`
	LastSyncStatus       string     `json:"last_sync_status,omitempty"`
	LastSyncError        string     `json:"last_sync_error,omitempty"`
	LastSyncedAt         *time.Time `json:"last_synced_at,omitempty"`
	Subject              string     `json:"subject"`
	Issuer               string     `json:"issuer"`
	Domains              []string   `json:"domains"`
	NotBefore            *time.Time `json:"not_before,omitempty"`
	NotAfter             *time.Time `json:"not_after,omitempty"`
	State                string     `json:"state"`
	FingerprintSHA256    string     `json:"fingerprint_sha256"`
	PrivateKeyConfigured bool       `json:"private_key_configured"`
	BoundRouteCount      int        `json:"bound_route_count"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// CertificateInput is the request to import a certificate. PrivateKeyPEM is write-only.
type CertificateInput struct {
	Name           string `json:"name"`
	CertificatePEM string `json:"certificate_pem"`
	PrivateKeyPEM  string `json:"private_key_pem"`
}

// CertificateIssueInput is the request to issue an ACME-managed certificate via DNS-01.
type CertificateIssueInput struct {
	Name            string   `json:"name"`
	Domains         []string `json:"domains"`
	DNSCredentialID string   `json:"dns_credential_id"`
	ACMEDirectory   string   `json:"acme_directory,omitempty"`
	ACMEEmail       string   `json:"acme_email,omitempty"`
	AutoRenew       *bool    `json:"auto_renew,omitempty"`
	RenewBeforeDays int      `json:"renew_before_days,omitempty"`
}

// CertificateUpdateInput updates mutable ACME settings on a managed certificate.
type CertificateUpdateInput struct {
	DNSCredentialID *string `json:"dns_credential_id,omitempty"`
	ACMEEmail       *string `json:"acme_email,omitempty"`
	AutoRenew       *bool   `json:"auto_renew,omitempty"`
	RenewBeforeDays *int    `json:"renew_before_days,omitempty"`
}

type parsedCertificate struct {
	CertificatePEM string
	Subject        string
	Issuer         string
	Domains        []string
	NotBefore      time.Time
	NotAfter       time.Time
	Fingerprint    string
}

// parseCertificate parses the certificate chain and private key and verifies they match.
func parseCertificate(certificatePEM, privateKeyPEM string) (parsedCertificate, error) {
	var out parsedCertificate
	chain := make([]*x509.Certificate, 0, 4)
	normalized := strings.Builder{}
	rest := []byte(strings.TrimSpace(certificatePEM))
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return out, errInvalid("certificate_pem", "unexpected_block")
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return out, errInvalid("certificate_pem", "invalid_certificate")
		}
		chain = append(chain, certificate)
		normalized.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes}))
	}
	if len(chain) == 0 {
		return out, errInvalid("certificate_pem", "no_certificate")
	}
	leaf := chain[0]
	keyBlock, _ := pem.Decode([]byte(strings.TrimSpace(privateKeyPEM)))
	if keyBlock == nil {
		return out, errInvalid("private_key_pem", "no_private_key")
	}
	var privateKey any
	var err error
	switch keyBlock.Type {
	case "RSA PRIVATE KEY":
		privateKey, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	case "EC PRIVATE KEY":
		privateKey, err = x509.ParseECPrivateKey(keyBlock.Bytes)
	case "PRIVATE KEY":
		privateKey, err = x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	default:
		return out, errInvalid("private_key_pem", "unsupported_key_type")
	}
	if err != nil {
		return out, errInvalid("private_key_pem", "invalid_private_key")
	}
	signer, ok := privateKey.(crypto.Signer)
	if !ok {
		return out, errInvalid("private_key_pem", "unsupported_key_type")
	}
	keyPublic, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return out, errInvalid("private_key_pem", "invalid_private_key")
	}
	certPublic, err := x509.MarshalPKIXPublicKey(leaf.PublicKey)
	if err != nil {
		return out, errInvalid("certificate_pem", "invalid_certificate")
	}
	if !bytes.Equal(keyPublic, certPublic) {
		return out, errInvalid("private_key_pem", "certificate_key_mismatch")
	}
	domains := append([]string{}, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		if ip != nil {
			domains = append(domains, ip.String())
		}
	}
	if len(domains) == 0 && leaf.Subject.CommonName != "" {
		domains = append(domains, leaf.Subject.CommonName)
	}
	if len(domains) == 0 {
		return out, errInvalid("certificate_pem", "no_domain")
	}
	sum := sha256.Sum256(leaf.Raw)
	out.CertificatePEM = normalized.String()
	out.Subject = leaf.Subject.String()
	out.Issuer = leaf.Issuer.String()
	out.Domains = domains
	out.NotBefore = leaf.NotBefore.UTC()
	out.NotAfter = leaf.NotAfter.UTC()
	out.Fingerprint = hex.EncodeToString(sum[:])
	return out, nil
}

func (s *Service) certificateState(notBefore, notAfter *time.Time, renewalStatus string) string {
	if notAfter == nil {
		if renewalStatus == "failed" {
			return "failed"
		}
		return "pending"
	}
	now := s.now()
	if notBefore != nil && !notBefore.IsZero() && now.Before(*notBefore) {
		return "not_yet_valid"
	}
	if !notAfter.After(now) {
		return "expired"
	}
	if notAfter.Sub(now) <= s.opts.CertExpiryWarning {
		return "expiring"
	}
	return "valid"
}

const certificateSelectSQL = `
	SELECT c.id::text, c.name, c.source, c.challenge_type, c.acme_directory, c.acme_email,
	       c.dns_credential_id::text, coalesce(d.name, ''), coalesce(d.provider, ''),
	       c.auto_renew, c.renew_before_days, c.renewal_status, c.renewal_error, c.renewal_attempts,
	       c.last_renewed_at, c.last_renewal_attempt_at, c.next_renewal_at,
	       c.last_sync_status, c.last_sync_error, c.last_synced_at,
	       c.subject, c.issuer, c.san_domains, c.not_before, c.not_after,
	       c.fingerprint_sha256, (s.id IS NOT NULL) AS key_configured, c.created_at, c.updated_at,
	       coalesce((SELECT count(*) FROM ingress_routes r WHERE r.certificate_id = c.id), 0)
	FROM certificates c
	LEFT JOIN secrets s ON s.id = c.key_secret_id AND s.cleared_at IS NULL
	LEFT JOIN dns_credentials d ON d.id = c.dns_credential_id AND d.deleted_at IS NULL
`

func (s *Service) scanCertificate(scanner sqlkit.Scanner) (Certificate, error) {
	var item Certificate
	var domains []string
	var renewBeforeDays int
	if err := scanner.Scan(
		&item.ID, &item.Name, &item.Source, &item.ChallengeType, &item.ACMEDirectory, &item.ACMEEmail,
		&item.DNSCredentialID, &item.DNSCredentialName, &item.DNSProvider,
		&item.AutoRenew, &renewBeforeDays, &item.RenewalStatus, &item.RenewalError, &item.RenewalAttempts,
		&item.LastRenewedAt, &item.LastRenewalAttemptAt, &item.NextRenewalAt,
		&item.LastSyncStatus, &item.LastSyncError, &item.LastSyncedAt,
		&item.Subject, &item.Issuer, &domains, &item.NotBefore, &item.NotAfter,
		&item.FingerprintSHA256, &item.PrivateKeyConfigured, &item.CreatedAt, &item.UpdatedAt,
		&item.BoundRouteCount,
	); err != nil {
		return Certificate{}, err
	}
	if item.Source == "acme" {
		item.RenewBeforeDays = renewBeforeDays
	} else {
		item.RenewalStatus = ""
	}
	item.Domains = append([]string{}, domains...)
	item.NotBefore = utcPointer(item.NotBefore)
	item.NotAfter = utcPointer(item.NotAfter)
	item.LastRenewedAt = utcPointer(item.LastRenewedAt)
	item.LastRenewalAttemptAt = utcPointer(item.LastRenewalAttemptAt)
	item.NextRenewalAt = utcPointer(item.NextRenewalAt)
	item.LastSyncedAt = utcPointer(item.LastSyncedAt)
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.State = s.certificateState(item.NotBefore, item.NotAfter, item.RenewalStatus)
	return item, nil
}

// ListCertificates returns certificate metadata for a workspace, without private keys.
func (s *Service) ListCertificates(ctx context.Context, workspaceID string) ([]Certificate, error) {
	out, err := sqlkit.QueryAll(ctx, s.pool, certificateSelectSQL+`
		WHERE c.workspace_id = $1 AND c.deleted_at IS NULL
		ORDER BY c.created_at DESC`, s.scanCertificate, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// certificatesByIDs batch-loads only the requested certificates by ID.
func (s *Service) certificatesByIDs(ctx context.Context, workspaceID string, ids []string) (map[string]Certificate, error) {
	unique := sqlkit.UniqueNonEmpty(ids)
	if len(unique) == 0 {
		return map[string]Certificate{}, nil
	}
	items, err := sqlkit.QueryAll(ctx, s.pool, certificateSelectSQL+`
		WHERE c.workspace_id = $1 AND c.id = ANY($2::uuid[]) AND c.deleted_at IS NULL`,
		s.scanCertificate, workspaceID, unique)
	if err != nil {
		return nil, errUnavailable("")
	}
	out := make(map[string]Certificate, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

// GetCertificate returns metadata for a single certificate.
func (s *Service) GetCertificate(ctx context.Context, workspaceID, certificateID string) (Certificate, error) {
	if !isUUID(certificateID) {
		return Certificate{}, errInvalid("certificate_id", "")
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(), certificateSelectSQL+`
		WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL`,
		s.scanCertificate, workspaceID, certificateID)
	if err != nil {
		return Certificate{}, mapTxError(err)
	}
	return item, nil
}

// certificateCoversHost reports whether the certificate DNS or IP SANs cover the host, supporting single-level wildcards.
func certificateCoversHost(domains []string, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	hostIP := net.ParseIP(host)
	for _, domain := range domains {
		candidate := strings.ToLower(strings.TrimSpace(domain))
		if hostIP != nil {
			if candIP := net.ParseIP(candidate); candIP != nil && candIP.Equal(hostIP) {
				return true
			}
			continue
		}
		if candidate == host {
			return true
		}
		if strings.HasPrefix(candidate, "*.") {
			suffix := candidate[1:]
			if strings.HasSuffix(host, suffix) {
				label := strings.TrimSuffix(host, suffix)
				if label != "" && !strings.Contains(label, ".") {
					return true
				}
			}
		}
	}
	return false
}
