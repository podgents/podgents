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
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Certificate is metadata for an imported HTTPS certificate. Private keys are write-only and never echoed in responses.
type Certificate struct {
	ID                   string    `json:"id"`
	Name                 string    `json:"name"`
	Subject              string    `json:"subject"`
	Issuer               string    `json:"issuer"`
	Domains              []string  `json:"domains"`
	NotBefore            time.Time `json:"not_before"`
	NotAfter             time.Time `json:"not_after"`
	State                string    `json:"state"`
	FingerprintSHA256    string    `json:"fingerprint_sha256"`
	PrivateKeyConfigured bool      `json:"private_key_configured"`
	BoundRouteCount      int       `json:"bound_route_count"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// CertificateInput is the request to import a certificate. PrivateKeyPEM is write-only.
type CertificateInput struct {
	Name           string `json:"name"`
	CertificatePEM string `json:"certificate_pem"`
	PrivateKeyPEM  string `json:"private_key_pem"`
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
	domains := make([]string, 0, len(leaf.DNSNames)+len(leaf.IPAddresses)+1)
	seenDomains := map[string]bool{}
	addDomain := func(value string) {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if seenDomains[key] {
			return
		}
		seenDomains[key] = true
		domains = append(domains, trimmed)
	}
	for _, dnsName := range leaf.DNSNames {
		addDomain(dnsName)
	}
	for _, ip := range leaf.IPAddresses {
		addDomain(ip.String())
	}
	if len(domains) == 0 && leaf.Subject.CommonName != "" {
		addDomain(leaf.Subject.CommonName)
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

func (s *Service) certificateState(notBefore, notAfter time.Time) string {
	now := s.now()
	if !notBefore.IsZero() && now.Before(notBefore) {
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

// ListCertificates returns certificate metadata for a workspace, without private keys.
func (s *Service) ListCertificates(ctx context.Context, workspaceID string) ([]Certificate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.subject, c.issuer, c.san_domains, c.not_before, c.not_after,
		       c.fingerprint_sha256, (s.id IS NOT NULL) AS key_configured, c.created_at, c.updated_at,
		       coalesce((SELECT count(*) FROM ingress_routes r WHERE r.certificate_id = c.id), 0)
		FROM certificates c
		LEFT JOIN secrets s ON s.id = c.key_secret_id AND s.cleared_at IS NULL
		WHERE c.workspace_id = $1 AND c.deleted_at IS NULL
		ORDER BY c.created_at DESC`, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Certificate, 0)
	for rows.Next() {
		var item Certificate
		var domains []string
		if err := rows.Scan(&item.ID, &item.Name, &item.Subject, &item.Issuer, &domains,
			&item.NotBefore, &item.NotAfter, &item.FingerprintSHA256, &item.PrivateKeyConfigured,
			&item.CreatedAt, &item.UpdatedAt, &item.BoundRouteCount); err != nil {
			return nil, errUnavailable("")
		}
		item.Domains = append([]string{}, domains...)
		item.NotBefore = item.NotBefore.UTC()
		item.NotAfter = item.NotAfter.UTC()
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		item.State = s.certificateState(item.NotBefore, item.NotAfter)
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
	items, err := s.ListCertificates(ctx, workspaceID)
	if err != nil {
		return Certificate{}, err
	}
	for _, item := range items {
		if item.ID == certificateID {
			return item, nil
		}
	}
	return Certificate{}, errNotFound()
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
			workspace_id, name, certificate_pem, key_secret_id, subject, issuer, san_domains,
			not_before, not_after, fingerprint_sha256, created_by, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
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

// DeleteCertificate deletes a certificate, rejecting it if still referenced by a route.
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
	var secretID string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce((SELECT count(*) FROM ingress_routes r WHERE r.certificate_id = c.id), 0),
		       c.key_secret_id::text
		FROM certificates c
		WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL FOR UPDATE`,
		workspaceID, certificateID).Scan(&bound, &secretID); err != nil {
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
	if _, err := tx.Exec(ctx, `
		UPDATE certificates SET deleted_at = $2, updated_at = $2 WHERE workspace_id = $1 AND id = $3`,
		workspaceID, now, certificateID); err != nil {
		return errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3 AND cleared_at IS NULL`,
		workspaceID, now, secretID); err != nil {
		return errUnavailable("")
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
