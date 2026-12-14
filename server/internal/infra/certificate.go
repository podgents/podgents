package infra

import (
	"bytes"
	"context"
	"crypto"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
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

func (s *Service) scanCertificate(scanner interface{ Scan(dest ...any) error }) (Certificate, error) {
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
	item.NotBefore = utcPtr(item.NotBefore)
	item.NotAfter = utcPtr(item.NotAfter)
	item.LastRenewedAt = utcPtr(item.LastRenewedAt)
	item.LastRenewalAttemptAt = utcPtr(item.LastRenewalAttemptAt)
	item.NextRenewalAt = utcPtr(item.NextRenewalAt)
	item.LastSyncedAt = utcPtr(item.LastSyncedAt)
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.State = s.certificateState(item.NotBefore, item.NotAfter, item.RenewalStatus)
	return item, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// ListCertificates returns certificate metadata for a workspace, without private keys.
func (s *Service) ListCertificates(ctx context.Context, workspaceID string) ([]Certificate, error) {
	rows, err := s.pool.Query(ctx, certificateSelectSQL+`
		WHERE c.workspace_id = $1 AND c.deleted_at IS NULL
		ORDER BY c.created_at DESC`, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Certificate, 0)
	for rows.Next() {
		item, err := s.scanCertificate(rows)
		if err != nil {
			return nil, errUnavailable("")
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// GetCertificate returns metadata for a single certificate.
func (s *Service) GetCertificate(ctx context.Context, workspaceID, certificateID string) (Certificate, error) {
	if !isUUID(certificateID) {
		return Certificate{}, errInvalid("certificate_id", "")
	}
	item, err := s.scanCertificate(s.pool.QueryRow(ctx, certificateSelectSQL+`
		WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL`,
		workspaceID, certificateID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Certificate{}, errNotFound()
		}
		return Certificate{}, errUnavailable("")
	}
	return item, nil
}

// ImportCertificate imports a certificate and private key after validating
// their match, domains, and validity; the private key stays write-only.
//
// Expired certificates may be imported for review and replacement, but they
// report state "expired" and their routes are never considered healthy.
func (s *Service) ImportCertificate(ctx context.Context, workspaceID, actorID string, in CertificateInput, meta RequestMeta) (Certificate, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Certificate{}, errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return Certificate{}, errInvalid("name", "too_long")
	}
	if s.vault == nil {
		return Certificate{}, errSecretUnavailable()
	}
	parsed, err := parseCertificate(in.CertificatePEM, in.PrivateKeyPEM)
	if err != nil {
		return Certificate{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Certificate{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.certificate_key", parsed.Fingerprint[:16], in.PrivateKeyPEM)
	if err != nil {
		return Certificate{}, err
	}
	var certificateID string
	now := s.now()
	err = tx.QueryRow(ctx, `
		INSERT INTO certificates (
			workspace_id, name, source, certificate_pem, key_secret_id, subject, issuer, san_domains,
			not_before, not_after, fingerprint_sha256, created_by, updated_at
		) VALUES ($1,$2,'imported',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		workspaceID, name, parsed.CertificatePEM, secretID, parsed.Subject, parsed.Issuer,
		parsed.Domains, parsed.NotBefore, parsed.NotAfter, parsed.Fingerprint, actorID, now).Scan(&certificateID)
	if err != nil {
		if isUniqueViolation(err) {
			return Certificate{}, errConflict("certificate_name_taken", map[string]any{"name": name})
		}
		return Certificate{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.certificate.import", TargetKind: "certificate", TargetID: certificateID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"name": name, "domains": parsed.Domains, "not_after": parsed.NotAfter,
			"fingerprint_sha256": parsed.Fingerprint, "detail": "私钥只写，未记录明文",
		},
	}); err != nil {
		return Certificate{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Certificate{}, errUnavailable("")
	}
	return s.GetCertificate(ctx, workspaceID, certificateID)
}

// IssueCertificate creates an ACME-managed certificate record and starts DNS-01 issuance asynchronously.
func (s *Service) IssueCertificate(ctx context.Context, workspaceID, actorID string, in CertificateIssueInput, meta RequestMeta) (Certificate, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Certificate{}, errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return Certificate{}, errInvalid("name", "too_long")
	}
	if s.vault == nil {
		return Certificate{}, errSecretUnavailable()
	}
	domains, err := normalizeACMEDomains(in.Domains)
	if err != nil {
		return Certificate{}, err
	}
	if !isUUID(in.DNSCredentialID) {
		return Certificate{}, errInvalid("dns_credential_id", "required")
	}
	if _, err := s.GetDNSCredential(ctx, workspaceID, in.DNSCredentialID); err != nil {
		return Certificate{}, err
	}
	directoryURL, err := s.normalizeACMEDirectory(in.ACMEDirectory)
	if err != nil {
		return Certificate{}, err
	}
	email, err := normalizeACMEEmail(in.ACMEEmail)
	if err != nil {
		return Certificate{}, err
	}
	autoRenew := true
	if in.AutoRenew != nil {
		autoRenew = *in.AutoRenew
	}
	renewBeforeDays := in.RenewBeforeDays
	if renewBeforeDays == 0 {
		renewBeforeDays = 30
	}
	if renewBeforeDays < 1 || renewBeforeDays > 60 {
		return Certificate{}, errInvalid("renew_before_days", "out_of_range")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Certificate{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := s.now()
	leaseUntil := now.Add(s.opts.CertRenewalLeaseTTL)
	leaseToken := s.newID()
	var certificateID string
	err = tx.QueryRow(ctx, `
		INSERT INTO certificates (
			workspace_id, name, source, challenge_type, acme_directory, acme_email, dns_credential_id,
			auto_renew, renew_before_days, renewal_status, last_renewal_attempt_at,
			renewal_lease_until, renewal_lease_token,
			san_domains, created_by, updated_at
		) VALUES ($1,$2,'acme','dns01',$3,$4,$5,$6,$7,'issuing',$8,$9,$10,$11,$12,$8)
		RETURNING id::text`,
		workspaceID, name, directoryURL, email, in.DNSCredentialID,
		autoRenew, renewBeforeDays, now, leaseUntil, leaseToken, domains, actorID).Scan(&certificateID)
	if err != nil {
		if isUniqueViolation(err) {
			return Certificate{}, errConflict("certificate_name_taken", map[string]any{"name": name})
		}
		return Certificate{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.certificate.issue", TargetKind: "certificate", TargetID: certificateID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"name": name, "domains": domains, "acme_directory": directoryURL,
			"dns_credential_id": in.DNSCredentialID, "auto_renew": autoRenew,
			"renew_before_days": renewBeforeDays,
		},
	}); err != nil {
		return Certificate{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Certificate{}, errUnavailable("")
	}

	cert, err := s.GetCertificate(ctx, workspaceID, certificateID)
	if err != nil {
		return Certificate{}, err
	}
	s.launchCertificateOrder(workspaceID, certificateID, leaseToken, true, "user", actorID, meta)
	return cert, nil
}

// RenewCertificate acquires a renewal lease on an ACME-managed certificate and triggers renewal asynchronously.
func (s *Service) RenewCertificate(ctx context.Context, workspaceID, certificateID, actorID string, meta RequestMeta) (Certificate, error) {
	if !isUUID(certificateID) {
		return Certificate{}, errInvalid("certificate_id", "")
	}
	if s.vault == nil {
		return Certificate{}, errSecretUnavailable()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Certificate{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var source, renewalStatus string
	var dnsCredID *string
	var leaseUntil, lastRenewedAt, notAfter, rateLimitedUntil *time.Time
	if err := tx.QueryRow(ctx, `
		SELECT source, renewal_status, dns_credential_id::text, renewal_lease_until,
		       last_renewed_at, not_after, rate_limited_until
		FROM certificates
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, certificateID).Scan(&source, &renewalStatus, &dnsCredID, &leaseUntil,
		&lastRenewedAt, &notAfter, &rateLimitedUntil); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Certificate{}, errNotFound()
		}
		return Certificate{}, errUnavailable("")
	}
	if source != "acme" {
		return Certificate{}, errConflict("certificate_not_managed", map[string]any{
			"detail": "手动导入的证书不支持自动续签",
		})
	}
	now := s.now()
	if leaseUntil != nil && leaseUntil.After(now) {
		return Certificate{}, errConflict("certificate_renewal_in_progress", map[string]any{
			"detail": "证书正在签发或续签中，请稍候",
		})
	}
	if rateLimitedUntil != nil && rateLimitedUntil.After(now) {
		return Certificate{}, errConflict("certificate_rate_limited", map[string]any{
			"retry_after": rateLimitedUntil.UTC(),
			"detail":      "ACME 签发机构限流中，请在限流窗口结束后重试",
		})
	}
	if renewalStatus == "succeeded" && lastRenewedAt != nil && now.Sub(*lastRenewedAt) < s.opts.CertManualRenewCooldown {
		return Certificate{}, errConflict("certificate_recently_renewed", map[string]any{
			"detail": "证书刚刚完成续签，请稍后再试以避免触发 ACME 频控",
		})
	}
	if dnsCredID == nil || *dnsCredID == "" {
		return Certificate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "dns_credential_unavailable",
			"detail": "证书未绑定有效的 DNS 凭据",
		})
	}
	var credExists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM dns_credentials WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
		workspaceID, *dnsCredID).Scan(&credExists); err != nil || !credExists {
		return Certificate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "dns_credential_unavailable",
			"detail": "关联的 DNS 凭据不存在或已删除",
		})
	}

	initialIssue := notAfter == nil
	nextStatus := "renewing"
	if initialIssue {
		nextStatus = "issuing"
	}
	nextLease := now.Add(s.opts.CertRenewalLeaseTTL)
	leaseToken := s.newID()
	if _, err := tx.Exec(ctx, `
		UPDATE certificates
		SET renewal_status = $3, renewal_lease_until = $4, renewal_lease_token = $5,
		    last_renewal_attempt_at = $6, updated_at = $6
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, certificateID, nextStatus, nextLease, leaseToken, now); err != nil {
		return Certificate{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.certificate.renew", TargetKind: "certificate", TargetID: certificateID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return Certificate{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Certificate{}, errUnavailable("")
	}

	cert, err := s.GetCertificate(ctx, workspaceID, certificateID)
	if err != nil {
		return Certificate{}, err
	}
	s.launchCertificateOrder(workspaceID, certificateID, leaseToken, initialIssue, "user", actorID, meta)
	return cert, nil
}

// UpdateCertificate updates mutable ACME configuration fields on a managed certificate.
func (s *Service) UpdateCertificate(ctx context.Context, workspaceID, certificateID, actorID string, in CertificateUpdateInput, meta RequestMeta) (Certificate, error) {
	if !isUUID(certificateID) {
		return Certificate{}, errInvalid("certificate_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Certificate{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var source, email string
	var dnsCredID *string
	var autoRenew bool
	var renewBeforeDays int
	if err := tx.QueryRow(ctx, `
		SELECT source, acme_email, dns_credential_id::text, auto_renew, renew_before_days
		FROM certificates
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, certificateID).Scan(&source, &email, &dnsCredID, &autoRenew, &renewBeforeDays); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Certificate{}, errNotFound()
		}
		return Certificate{}, errUnavailable("")
	}
	if source != "acme" {
		return Certificate{}, errConflict("certificate_not_managed", map[string]any{
			"detail": "只有 ACME 自动签发证书支持修改续签配置",
		})
	}
	if in.AutoRenew != nil {
		autoRenew = *in.AutoRenew
	}
	if in.RenewBeforeDays != nil {
		if *in.RenewBeforeDays < 1 || *in.RenewBeforeDays > 60 {
			return Certificate{}, errInvalid("renew_before_days", "out_of_range")
		}
		renewBeforeDays = *in.RenewBeforeDays
	}
	if in.ACMEEmail != nil {
		normalized, err := normalizeACMEEmail(*in.ACMEEmail)
		if err != nil {
			return Certificate{}, err
		}
		email = normalized
	}
	if in.DNSCredentialID != nil {
		if !isUUID(*in.DNSCredentialID) {
			return Certificate{}, errInvalid("dns_credential_id", "invalid")
		}
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM dns_credentials WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
			workspaceID, *in.DNSCredentialID).Scan(&exists); err != nil || !exists {
			return Certificate{}, errNotFound()
		}
		cred := *in.DNSCredentialID
		dnsCredID = &cred
	}

	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE certificates
		SET acme_email = $3, dns_credential_id = $4, auto_renew = $5, renew_before_days = $6, updated_at = $7
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, certificateID, email, dnsCredID, autoRenew, renewBeforeDays, now); err != nil {
		return Certificate{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.certificate.update", TargetKind: "certificate", TargetID: certificateID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"auto_renew": autoRenew, "renew_before_days": renewBeforeDays, "dns_credential_id": dnsCredID,
		},
	}); err != nil {
		return Certificate{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Certificate{}, errUnavailable("")
	}
	return s.GetCertificate(ctx, workspaceID, certificateID)
}

// SyncCertificate pushes the current certificate material to all deployed cluster Ingress TLS Secrets bound to it.
func (s *Service) SyncCertificate(ctx context.Context, workspaceID, certificateID, actorID string, meta RequestMeta) (Certificate, error) {
	if !isUUID(certificateID) {
		return Certificate{}, errInvalid("certificate_id", "")
	}
	cert, err := s.GetCertificate(ctx, workspaceID, certificateID)
	if err != nil {
		return Certificate{}, err
	}
	if cert.NotAfter == nil {
		return Certificate{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "certificate_not_issued",
			"detail": "证书尚未签发完成，无法同步到集群网关",
		})
	}
	if err := s.syncCertificateToGateways(ctx, workspaceID, certificateID, "user", actorID, meta); err != nil {
		return Certificate{}, err
	}
	return s.GetCertificate(ctx, workspaceID, certificateID)
}

func (s *Service) launchCertificateOrder(workspaceID, certificateID, leaseToken string, initialIssue bool, actorKind, actorID string, meta RequestMeta) {
	s.certJobs.Add(1)
	go func() {
		defer s.certJobs.Done()
		jobCtx, cancel := context.WithTimeout(context.Background(), s.opts.CertRenewalLeaseTTL)
		defer cancel()
		s.executeCertificateOrder(jobCtx, workspaceID, certificateID, leaseToken, initialIssue, actorKind, actorID, meta)
	}()
}

func (s *Service) executeCertificateOrder(ctx context.Context, workspaceID, certificateID, leaseToken string, initialIssue bool, actorKind, actorID string, meta RequestMeta) {
	var directoryURL, email string
	var dnsCredID *string
	var domains []string
	var currentAttempts int
	err := s.pool.QueryRow(ctx, `
		SELECT acme_directory, acme_email, dns_credential_id::text, san_domains, renewal_attempts
		FROM certificates
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, certificateID).Scan(&directoryURL, &email, &dnsCredID, &domains, &currentAttempts)
	if err != nil {
		return
	}

	failOrder := func(cause error) {
		attempts := currentAttempts + 1
		backoff := certificateBackoff(attempts, cause)
		now := s.now()
		nextRetry := now.Add(backoff)
		sanitized := sanitizeRenewalError(cause)
		var rateLimitedUntil *time.Time
		var rateLimited *acmeRateLimitError
		if errors.As(cause, &rateLimited) && rateLimited.retryAfter > 0 {
			d := rateLimited.retryAfter
			if d > 7*24*time.Hour {
				d = 7 * 24 * time.Hour
			}
			until := now.Add(d)
			rateLimitedUntil = &until
		}

		failCtx, cancelFail := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelFail()
		tx, txErr := s.pool.Begin(failCtx)
		if txErr != nil {
			return
		}
		defer func() { _ = tx.Rollback(failCtx) }()
		tag, err := tx.Exec(failCtx, `
			UPDATE certificates
			SET renewal_status = 'failed', renewal_error = $3, renewal_attempts = $4,
			    next_renewal_at = $5, rate_limited_until = $6,
			    renewal_lease_until = NULL, renewal_lease_token = '', updated_at = $7
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			  AND renewal_lease_token = $8`,
			workspaceID, certificateID, sanitized, attempts, nextRetry, rateLimitedUntil, now, leaseToken)
		if err != nil || tag.RowsAffected() == 0 {
			return
		}
		action := "infra.certificate.renew.failed"
		if initialIssue {
			action = "infra.certificate.issue.failed"
		}
		_ = audit.Write(failCtx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: action, TargetKind: "certificate", TargetID: certificateID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"attempts": attempts, "next_renewal_at": nextRetry, "error": sanitized,
			},
		})
		_ = tx.Commit(failCtx)
	}

	if dnsCredID == nil || *dnsCredID == "" {
		failOrder(fmt.Errorf("dns credential is not configured"))
		return
	}
	provider, err := s.buildDNSProvider(ctx, workspaceID, *dnsCredID)
	if err != nil {
		failOrder(err)
		return
	}
	issued, err := s.issueACMECertificate(ctx, ACMEIssueRequest{
		WorkspaceID:  workspaceID,
		DirectoryURL: directoryURL,
		Email:        email,
		Domains:      domains,
		Provider:     provider,
	})
	if err != nil {
		failOrder(err)
		return
	}
	parsed, err := parseCertificate(issued.CertificatePEM, issued.PrivateKeyPEM)
	if err != nil {
		failOrder(fmt.Errorf("validate issued certificate: %w", err))
		return
	}

	persistCtx, cancelPersist := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelPersist()
	tx, err := s.pool.Begin(persistCtx)
	if err != nil {
		failOrder(fmt.Errorf("begin persist transaction: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(persistCtx) }()

	var oldKeySecretID *string
	var currentLeaseToken string
	if err := tx.QueryRow(persistCtx, `
		SELECT key_secret_id::text, renewal_lease_token FROM certificates
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, certificateID).Scan(&oldKeySecretID, &currentLeaseToken); err != nil {
		return
	}
	// Abort if another worker reclaimed the lease after expiry so we never clobber a newer renewal.
	if currentLeaseToken != leaseToken {
		return
	}
	var hasDeployedRoutes bool
	if err := tx.QueryRow(persistCtx, `
		SELECT EXISTS(
			SELECT 1 FROM ingress_routes
			WHERE workspace_id = $1 AND certificate_id = $2 AND tls = true
			  AND (jsonb_array_length(deployed_targets) > 0
			       OR (jsonb_typeof(observations->'gateway_targets') = 'array'
			           AND jsonb_array_length(observations->'gateway_targets') > 0))
		)`, workspaceID, certificateID).Scan(&hasDeployedRoutes); err != nil {
		failOrder(fmt.Errorf("check bound deployed routes: %w", err))
		return
	}
	nextSyncStatus := ""
	if hasDeployedRoutes {
		nextSyncStatus = "pending"
	}

	newSecretID, err := s.storeSecretTx(persistCtx, tx, workspaceID, "infra.certificate_key", parsed.Fingerprint[:16], issued.PrivateKeyPEM)
	if err != nil {
		failOrder(fmt.Errorf("store issued private key: %w", err))
		return
	}
	now := s.now()
	if _, err := tx.Exec(persistCtx, `
		UPDATE certificates
		SET certificate_pem = $3, key_secret_id = $4, subject = $5, issuer = $6, san_domains = $7,
		    not_before = $8, not_after = $9, fingerprint_sha256 = $10,
		    renewal_status = 'succeeded', renewal_error = '', renewal_attempts = 0,
		    last_renewed_at = $11, next_renewal_at = NULL, rate_limited_until = NULL,
		    renewal_lease_until = NULL, renewal_lease_token = '',
		    last_sync_status = $12, last_sync_error = '', updated_at = $11
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, certificateID, parsed.CertificatePEM, newSecretID, parsed.Subject, parsed.Issuer,
		parsed.Domains, parsed.NotBefore, parsed.NotAfter, parsed.Fingerprint, now, nextSyncStatus); err != nil {
		failOrder(fmt.Errorf("save issued certificate: %w", err))
		return
	}
	if oldKeySecretID != nil && *oldKeySecretID != "" && *oldKeySecretID != newSecretID {
		_, _ = tx.Exec(persistCtx, `
			UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3 AND cleared_at IS NULL`,
			workspaceID, now, *oldKeySecretID)
	}
	action := "infra.certificate.renew.succeeded"
	if initialIssue {
		action = "infra.certificate.issue.succeeded"
	}
	if err := audit.Write(persistCtx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: action, TargetKind: "certificate", TargetID: certificateID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"domains": parsed.Domains, "not_after": parsed.NotAfter,
			"fingerprint_sha256": parsed.Fingerprint, "detail": "私钥只写，未记录明文",
		},
	}); err != nil {
		failOrder(err)
		return
	}
	if err := tx.Commit(persistCtx); err != nil {
		failOrder(err)
		return
	}

	// Automatically synchronize updated TLS Secret to all bound deployed Ingress routes.
	// If the caller context is already cancelled (e.g. shutdown), last_sync_status stays 'pending'
	// so the next background sweep completes synchronization without re-issuing.
	if hasDeployedRoutes && ctx.Err() == nil {
		syncCtx, cancelSync := context.WithTimeout(ctx, s.opts.GatewayTimeout*4)
		defer cancelSync()
		_ = s.syncCertificateToGateways(syncCtx, workspaceID, certificateID, actorKind, actorID, meta)
	}
}

func certificateBackoff(attempts int, cause error) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	shift := attempts - 1
	if shift > 10 {
		shift = 10
	}
	delay := (5 * time.Minute) << shift
	const maxDelay = 24 * time.Hour
	if delay > maxDelay {
		delay = maxDelay
	}
	var rateLimited *acmeRateLimitError
	if errors.As(cause, &rateLimited) && rateLimited.retryAfter > delay {
		delay = rateLimited.retryAfter
		if delay > 7*24*time.Hour {
			delay = 7 * 24 * time.Hour
		}
	}
	return delay
}

// syncCertificateToGateways pushes the latest TLS certificate & key to every deployed cluster Secret
// referenced by ingress routes bound to this certificate.
func (s *Service) syncCertificateToGateways(ctx context.Context, workspaceID, certificateID, actorKind, actorID string, meta RequestMeta) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var expectedFingerprint string
	if err := s.pool.QueryRow(ctx, `
		SELECT fingerprint_sha256 FROM certificates
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, certificateID).Scan(&expectedFingerprint); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	if expectedFingerprint == "" {
		return nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id::text, host
		FROM ingress_routes
		WHERE workspace_id = $1 AND certificate_id = $2 AND tls = true`,
		workspaceID, certificateID)
	if err != nil {
		return errUnavailable("")
	}
	type boundRoute struct {
		id   string
		host string
	}
	routes := make([]boundRoute, 0)
	for rows.Next() {
		var r boundRoute
		if err := rows.Scan(&r.id, &r.host); err != nil {
			rows.Close()
			return errUnavailable("")
		}
		routes = append(routes, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return errUnavailable("")
	}
	rows.Close()

	total := 0
	succeeded := 0
	failures := make([]string, 0)

	for _, route := range routes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		targets, err := s.loadDeployedTargets(ctx, workspaceID, route.id)
		if err != nil {
			total++
			failures = append(failures, fmt.Sprintf("%s: %s", route.host, apiReason(err)))
			continue
		}
		if len(targets) == 0 {
			continue
		}
		for _, target := range targets {
			if target.ClusterID == "" || target.Namespace == "" || target.Name == "" {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			total++
			endpoint, err := s.kubeEndpointFor(ctx, workspaceID, target.ClusterID)
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s(%s): %s", route.host, target.ClusterID[:min(8, len(target.ClusterID))], apiReason(err)))
				continue
			}
			stepCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout)
			err = s.ensureTLSSecretChecked(stepCtx, endpoint, workspaceID, target.Namespace,
				gatewayTLSSecretName(target.Name), route.id, certificateID, route.host, expectedFingerprint)
			cancel()
			if errors.Is(err, errStaleCertificateSync) {
				// A newer certificate version superseded this sync; stop without overwriting its pending state.
				return nil
			}
			if errors.Is(err, errStaleRouteBinding) {
				// Route was unbound or switched to another certificate mid-sync; ignore it.
				total--
				continue
			}
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s/%s: %s", route.host, target.Namespace, sanitizeRenewalError(err)))
				continue
			}
			succeeded++
		}
	}

	now := s.now()
	syncStatus := ""
	syncError := ""
	var syncedAt *time.Time
	if total > 0 {
		syncedAt = &now
		switch {
		case len(failures) == 0:
			syncStatus = "synced"
		case succeeded > 0:
			syncStatus = "partial"
			syncError = truncateSyncError(strings.Join(failures, "; "))
		default:
			syncStatus = "failed"
			syncError = truncateSyncError(strings.Join(failures, "; "))
		}
	}

	writeCtx, cancelWrite := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelWrite()
	tx, err := s.pool.Begin(writeCtx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(writeCtx) }()
	// Guard with expectedFingerprint so a stale sync never marks a newer certificate version as synced.
	tag, err := tx.Exec(writeCtx, `
		UPDATE certificates
		SET last_sync_status = $3, last_sync_error = $4, last_synced_at = $5, updated_at = $6
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL AND fingerprint_sha256 = $7`,
		workspaceID, certificateID, syncStatus, syncError, syncedAt, now, expectedFingerprint)
	if err != nil {
		return errUnavailable("")
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if total > 0 {
		if err := audit.Write(writeCtx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "infra.certificate.sync", TargetKind: "certificate", TargetID: certificateID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"status": syncStatus, "fingerprint_sha256": expectedFingerprint,
				"total_targets": total, "succeeded_targets": succeeded,
				"failed_targets": len(failures), "error": syncError,
			},
		}); err != nil {
			return errUnavailable("")
		}
	}
	return tx.Commit(writeCtx)
}

func truncateSyncError(msg string) string {
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}

// RenewDueCertificates scans due ACME certificates across workspaces, renews them with bounded
// concurrency, and retries any pending/failed gateway TLS Secret syncs without re-issuing certificates.
func (s *Service) RenewDueCertificates(ctx context.Context) {
	if s.pool == nil || s.vault == nil {
		return
	}
	scanNow := s.now()
	rows, err := s.pool.Query(ctx, `
		SELECT workspace_id::text, id::text
		FROM certificates
		WHERE deleted_at IS NULL
		  AND source = 'acme'
		  AND auto_renew = true
		  AND dns_credential_id IS NOT NULL
		  AND (
		    not_after IS NULL
		    OR (
		      not_after <= ($1::timestamptz + make_interval(days => renew_before_days))
		      AND (
		        not_before IS NULL
		        OR not_after <= not_before
		        OR $1::timestamptz >= not_after - ((not_after - not_before) / 3.0)
		      )
		    )
		  )
		  AND (next_renewal_at IS NULL OR next_renewal_at <= $1::timestamptz)
		  AND (rate_limited_until IS NULL OR rate_limited_until <= $1::timestamptz)
		  AND (renewal_lease_until IS NULL OR renewal_lease_until <= $1::timestamptz)
		ORDER BY not_after ASC NULLS FIRST
		LIMIT 20`, scanNow)
	if err == nil {
		type candidate struct {
			workspaceID string
			id          string
		}
		due := make([]candidate, 0)
		for rows.Next() {
			var c candidate
			if rows.Scan(&c.workspaceID, &c.id) == nil {
				due = append(due, c)
			}
		}
		rows.Close()

		sem := make(chan struct{}, 3)
		var wg sync.WaitGroup
	scanLoop:
		for _, item := range due {
			if ctx.Err() != nil {
				break scanLoop
			}
			select {
			case <-ctx.Done():
				break scanLoop
			case sem <- struct{}{}:
			}
			wg.Add(1)
			go func(c candidate) {
				defer wg.Done()
				defer func() { <-sem }()

				// Re-verify eligibility with a fresh timestamp after acquiring the concurrency slot,
				// preventing stale leases and cross-replica duplicate issuance.
				claimNow := s.now()
				leaseUntil := claimNow.Add(s.opts.CertRenewalLeaseTTL)
				leaseToken := s.newID()
				var initialIssue bool
				claimErr := s.pool.QueryRow(ctx, `
					UPDATE certificates
					SET renewal_status = CASE WHEN not_after IS NULL THEN 'issuing' ELSE 'renewing' END,
					    renewal_lease_until = $4, renewal_lease_token = $5,
					    last_renewal_attempt_at = $3, updated_at = $3
					WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
					  AND source = 'acme' AND auto_renew = true AND dns_credential_id IS NOT NULL
					  AND (
					    not_after IS NULL
					    OR (
					      not_after <= ($3::timestamptz + make_interval(days => renew_before_days))
					      AND (
					        not_before IS NULL
					        OR not_after <= not_before
					        OR $3::timestamptz >= not_after - ((not_after - not_before) / 3.0)
					      )
					    )
					  )
					  AND (next_renewal_at IS NULL OR next_renewal_at <= $3::timestamptz)
					  AND (rate_limited_until IS NULL OR rate_limited_until <= $3::timestamptz)
					  AND (renewal_lease_until IS NULL OR renewal_lease_until <= $3::timestamptz)
					RETURNING (not_after IS NULL)`,
					c.workspaceID, c.id, claimNow, leaseUntil, leaseToken).Scan(&initialIssue)
				if claimErr != nil {
					return
				}
				orderCtx, cancel := context.WithTimeout(ctx, s.opts.CertRenewalLeaseTTL)
				defer cancel()
				s.executeCertificateOrder(orderCtx, c.workspaceID, c.id, leaseToken, initialIssue, "system", "", RequestMeta{})
			}(item)
		}
		wg.Wait()
	}

	// Retry pending/partial/failed gateway TLS Secret syncs without re-issuing certificates.
	if ctx.Err() != nil {
		return
	}
	syncNow := s.now()
	syncRows, err := s.pool.Query(ctx, `
		SELECT workspace_id::text, id::text
		FROM certificates
		WHERE deleted_at IS NULL
		  AND last_sync_status IN ('pending', 'partial', 'failed')
		  AND not_after IS NOT NULL
		  AND not_after > $1::timestamptz
		LIMIT 20`, syncNow)
	if err != nil {
		return
	}
	type syncTarget struct {
		workspaceID string
		id          string
	}
	pendingSyncs := make([]syncTarget, 0)
	for syncRows.Next() {
		var st syncTarget
		if syncRows.Scan(&st.workspaceID, &st.id) == nil {
			pendingSyncs = append(pendingSyncs, st)
		}
	}
	syncRows.Close()
	for _, st := range pendingSyncs {
		if ctx.Err() != nil {
			return
		}
		syncCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout*4)
		_ = s.syncCertificateToGateways(syncCtx, st.workspaceID, st.id, "system", "", RequestMeta{})
		cancel()
	}
}

// StartCertificateRenewer periodically checks for expiring ACME certificates and pending gateway TLS syncs.
func (s *Service) StartCertificateRenewer(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RenewDueCertificates(ctx)
		}
	}
}

// DeleteCertificate deletes a certificate, rejecting it if still referenced by a route or actively renewing.
func (s *Service) DeleteCertificate(ctx context.Context, workspaceID, certificateID, actorID string, meta RequestMeta) error {
	if !isUUID(certificateID) {
		return errInvalid("certificate_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var bound int
	var secretID *string
	var leaseUntil *time.Time
	if err := tx.QueryRow(ctx, `
		SELECT coalesce((SELECT count(*) FROM ingress_routes r WHERE r.certificate_id = c.id), 0),
		       c.key_secret_id::text, c.renewal_lease_until
		FROM certificates c
		WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL FOR UPDATE`,
		workspaceID, certificateID).Scan(&bound, &secretID, &leaseUntil); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	if bound > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "certificate_in_use", "bound_routes": bound,
			"detail": "先解除入口的证书绑定",
		})
	}
	now := s.now()
	if leaseUntil != nil && leaseUntil.After(now) {
		return errConflict("certificate_renewal_in_progress", map[string]any{
			"detail": "证书正在签发或续签中，请完成后再删除",
		})
	}
	if _, err := tx.Exec(ctx, `
		UPDATE certificates SET deleted_at = $2, updated_at = $2 WHERE workspace_id = $1 AND id = $3`,
		workspaceID, now, certificateID); err != nil {
		return errUnavailable("")
	}
	if secretID != nil && *secretID != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3 AND cleared_at IS NULL`,
			workspaceID, now, *secretID); err != nil {
			return errUnavailable("")
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.certificate.delete", TargetKind: "certificate", TargetID: certificateID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return errUnavailable("")
	}
	return tx.Commit(ctx)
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
			suffix := candidate[1:] // ".example.com"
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
