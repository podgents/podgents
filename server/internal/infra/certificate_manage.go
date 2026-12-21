package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ImportCertificate imports a certificate and private key after validating their match, domains, and validity.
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
	certificateID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.certificate_key", parsed.Fingerprint[:16], in.PrivateKeyPEM)
		if err != nil {
			return "", err
		}
		now := s.now()
		certID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO certificates (
				workspace_id, name, source, certificate_pem, key_secret_id, subject, issuer, san_domains,
				not_before, not_after, fingerprint_sha256, created_by, updated_at
			) VALUES ($1,$2,'imported',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
			workspaceID, name, parsed.CertificatePEM, secretID, parsed.Subject, parsed.Issuer,
			parsed.Domains, parsed.NotBefore, parsed.NotAfter, parsed.Fingerprint, actorID, now)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return "", errConflict("certificate_name_taken", map[string]any{"name": name})
			}
			return "", errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.certificate.import", TargetKind: "certificate", TargetID: certID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"name": name, "domains": parsed.Domains, "not_after": parsed.NotAfter,
				"fingerprint_sha256": parsed.Fingerprint, "detail": "私钥只写，未记录明文",
			},
		}); err != nil {
			return "", errUnavailable("")
		}
		return certID, nil
	})
	if err != nil {
		return Certificate{}, mapTxError(err)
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

	now := s.now()
	leaseUntil := now.Add(s.opts.CertRenewalLeaseTTL)
	leaseToken := s.newID()
	certificateID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		certID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO certificates (
				workspace_id, name, source, challenge_type, acme_directory, acme_email, dns_credential_id,
				auto_renew, renew_before_days, renewal_status, last_renewal_attempt_at,
				renewal_lease_until, renewal_lease_token,
				san_domains, created_by, updated_at
			) VALUES ($1,$2,'acme','dns01',$3,$4,$5,$6,$7,'issuing',$8,$9,$10,$11,$12,$8)
			RETURNING id::text`,
			workspaceID, name, directoryURL, email, in.DNSCredentialID,
			autoRenew, renewBeforeDays, now, leaseUntil, leaseToken, domains, actorID)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return "", errConflict("certificate_name_taken", map[string]any{"name": name})
			}
			return "", errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.certificate.issue", TargetKind: "certificate", TargetID: certID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"name": name, "domains": domains, "acme_directory": directoryURL,
				"dns_credential_id": in.DNSCredentialID, "auto_renew": autoRenew,
				"renew_before_days": renewBeforeDays,
			},
		}); err != nil {
			return "", errUnavailable("")
		}
		return certID, nil
	})
	if err != nil {
		return Certificate{}, mapTxError(err)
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
	type renewLease struct {
		token        string
		initialIssue bool
	}
	lease, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (renewLease, error) {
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
			if sqlkit.IsNotFound(err) {
				return renewLease{}, errNotFound()
			}
			return renewLease{}, errUnavailable("")
		}
		if source != "acme" {
			return renewLease{}, errConflict("certificate_not_managed", map[string]any{
				"detail": "手动导入的证书不支持自动续签",
			})
		}
		now := s.now()
		if leaseUntil != nil && leaseUntil.After(now) {
			return renewLease{}, errConflict("certificate_renewal_in_progress", map[string]any{
				"detail": "证书正在签发或续签中，请稍候",
			})
		}
		if rateLimitedUntil != nil && rateLimitedUntil.After(now) {
			return renewLease{}, errConflict("certificate_rate_limited", map[string]any{
				"retry_after": rateLimitedUntil.UTC(),
				"detail":      "ACME 签发机构限流中，请在限流窗口结束后重试",
			})
		}
		if renewalStatus == "succeeded" && lastRenewedAt != nil && now.Sub(*lastRenewedAt) < s.opts.CertManualRenewCooldown {
			return renewLease{}, errConflict("certificate_recently_renewed", map[string]any{
				"detail": "证书刚刚完成续签，请稍后再试以避免触发 ACME 频控",
			})
		}
		if dnsCredID == nil || *dnsCredID == "" {
			return renewLease{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "dns_credential_unavailable",
				"detail": "证书未绑定有效的 DNS 凭据",
			})
		}
		credExists, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS(SELECT 1 FROM dns_credentials WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
			workspaceID, *dnsCredID)
		if err != nil || !credExists {
			return renewLease{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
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
			return renewLease{}, errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.certificate.renew", TargetKind: "certificate", TargetID: certificateID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return renewLease{}, errUnavailable("")
		}
		return renewLease{token: leaseToken, initialIssue: initialIssue}, nil
	})
	if err != nil {
		return Certificate{}, mapTxError(err)
	}
	cert, err := s.GetCertificate(ctx, workspaceID, certificateID)
	if err != nil {
		return Certificate{}, err
	}
	s.launchCertificateOrder(workspaceID, certificateID, lease.token, lease.initialIssue, "user", actorID, meta)
	return cert, nil
}

// UpdateCertificate updates mutable ACME configuration fields on a managed certificate.
func (s *Service) UpdateCertificate(ctx context.Context, workspaceID, certificateID, actorID string, in CertificateUpdateInput, meta RequestMeta) (Certificate, error) {
	if !isUUID(certificateID) {
		return Certificate{}, errInvalid("certificate_id", "")
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var source, email string
		var dnsCredID *string
		var autoRenew bool
		var renewBeforeDays int
		if err := tx.QueryRow(ctx, `
			SELECT source, acme_email, dns_credential_id::text, auto_renew, renew_before_days
			FROM certificates
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
			workspaceID, certificateID).Scan(&source, &email, &dnsCredID, &autoRenew, &renewBeforeDays); err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		if source != "acme" {
			return errConflict("certificate_not_managed", map[string]any{
				"detail": "只有 ACME 自动签发证书支持修改续签配置",
			})
		}
		if in.AutoRenew != nil {
			autoRenew = *in.AutoRenew
		}
		if in.RenewBeforeDays != nil {
			if *in.RenewBeforeDays < 1 || *in.RenewBeforeDays > 60 {
				return errInvalid("renew_before_days", "out_of_range")
			}
			renewBeforeDays = *in.RenewBeforeDays
		}
		if in.ACMEEmail != nil {
			normalized, err := normalizeACMEEmail(*in.ACMEEmail)
			if err != nil {
				return err
			}
			email = normalized
		}
		if in.DNSCredentialID != nil {
			if !isUUID(*in.DNSCredentialID) {
				return errInvalid("dns_credential_id", "invalid")
			}
			exists, err := sqlkit.QueryScalar[bool](ctx, tx, `
				SELECT EXISTS(SELECT 1 FROM dns_credentials WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
				workspaceID, *in.DNSCredentialID)
			if err != nil || !exists {
				return errNotFound()
			}
			cred := *in.DNSCredentialID
			dnsCredID = &cred
		}
		if _, err := tx.Exec(ctx, `
			UPDATE certificates
			SET acme_email = $3, dns_credential_id = $4, auto_renew = $5, renew_before_days = $6, updated_at = $7
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, certificateID, email, dnsCredID, autoRenew, renewBeforeDays, s.now()); err != nil {
			return errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.certificate.update", TargetKind: "certificate", TargetID: certificateID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"auto_renew": autoRenew, "renew_before_days": renewBeforeDays, "dns_credential_id": dnsCredID,
			},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Certificate{}, mapTxError(err)
	}
	return s.GetCertificate(ctx, workspaceID, certificateID)
}

// DeleteCertificate deletes a certificate, rejecting it if still referenced by a route or actively renewing.
func (s *Service) DeleteCertificate(ctx context.Context, workspaceID, certificateID, actorID string, meta RequestMeta) error {
	if !isUUID(certificateID) {
		return errInvalid("certificate_id", "")
	}
	return mapTxError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var bound int
		var secretID *string
		var leaseUntil *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT coalesce((SELECT count(*) FROM ingress_routes r WHERE r.certificate_id = c.id), 0),
			       c.key_secret_id::text, c.renewal_lease_until
			FROM certificates c
			WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL FOR UPDATE`,
			workspaceID, certificateID).Scan(&bound, &secretID, &leaseUntil); err != nil {
			if sqlkit.IsNotFound(err) {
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
		return nil
	}))
}
