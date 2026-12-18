package infra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
		_ = sqlkit.WithTx(failCtx, s.pool, func(tx pgx.Tx) error {
			tag, err := tx.Exec(failCtx, `
				UPDATE certificates
				SET renewal_status = 'failed', renewal_error = $3, renewal_attempts = $4,
				    next_renewal_at = $5, rate_limited_until = $6,
				    renewal_lease_until = NULL, renewal_lease_token = '', updated_at = $7
				WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
				  AND renewal_lease_token = $8`,
				workspaceID, certificateID, sanitized, attempts, nextRetry, rateLimitedUntil, now, leaseToken)
			if err != nil || tag.RowsAffected() == 0 {
				return errors.New("skip")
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
			return nil
		})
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
	var hasDeployedRoutes bool
	var leaseLost bool
	persistErr := sqlkit.WithTx(persistCtx, s.pool, func(tx pgx.Tx) error {
		var oldKeySecretID *string
		var currentLeaseToken string
		if err := tx.QueryRow(persistCtx, `
			SELECT key_secret_id::text, renewal_lease_token FROM certificates
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
			workspaceID, certificateID).Scan(&oldKeySecretID, &currentLeaseToken); err != nil {
			leaseLost = true
			return err
		}
		if currentLeaseToken != leaseToken {
			leaseLost = true
			return errors.New("lease superseded")
		}
		var err error
		hasDeployedRoutes, err = sqlkit.QueryScalar[bool](persistCtx, tx, `
			SELECT EXISTS(
				SELECT 1 FROM ingress_routes
				WHERE workspace_id = $1 AND certificate_id = $2 AND tls = true
				  AND (jsonb_array_length(deployed_targets) > 0
				       OR (jsonb_typeof(observations->'gateway_targets') = 'array'
				           AND jsonb_array_length(observations->'gateway_targets') > 0))
			)`, workspaceID, certificateID)
		if err != nil {
			return fmt.Errorf("check bound deployed routes: %w", err)
		}
		nextSyncStatus := ""
		if hasDeployedRoutes {
			nextSyncStatus = "pending"
		}
		newSecretID, err := s.storeSecretTx(persistCtx, tx, workspaceID, "infra.certificate_key", parsed.Fingerprint[:16], issued.PrivateKeyPEM)
		if err != nil {
			return fmt.Errorf("store issued private key: %w", err)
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
			return fmt.Errorf("save issued certificate: %w", err)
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
		return audit.Write(persistCtx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: action, TargetKind: "certificate", TargetID: certificateID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"domains": parsed.Domains, "not_after": parsed.NotAfter,
				"fingerprint_sha256": parsed.Fingerprint, "detail": "私钥只写，未记录明文",
			},
		})
	})
	if persistErr != nil {
		if !leaseLost {
			failOrder(persistErr)
		}
		return
	}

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
