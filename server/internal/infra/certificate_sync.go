package infra

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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

// syncCertificateToGateways pushes the latest TLS certificate and key to every deployed cluster Secret bound to it.
func (s *Service) syncCertificateToGateways(ctx context.Context, workspaceID, certificateID, actorKind, actorID string, meta RequestMeta) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	expectedFingerprint, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT fingerprint_sha256 FROM certificates
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, certificateID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	if expectedFingerprint == "" {
		return nil
	}

	// Fetch deployed targets and observations alongside bound routes in one query to avoid per-route N+1 lookups.
	type boundRoute struct {
		id      string
		host    string
		targets []deployedGatewayTarget
	}
	routes, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, host, deployed_targets, observations
		FROM ingress_routes
		WHERE workspace_id = $1 AND certificate_id = $2 AND tls = true`,
		func(sc sqlkit.Scanner) (boundRoute, error) {
			var r boundRoute
			var deployedRaw, obsRaw []byte
			if err := sc.Scan(&r.id, &r.host, &deployedRaw, &obsRaw); err != nil {
				return boundRoute{}, err
			}
			r.targets = mergeDeployedTargetsFromRaw(deployedRaw, obsRaw)
			return r, nil
		}, workspaceID, certificateID)
	if err != nil {
		return errUnavailable("")
	}

	type cachedEndpoint struct {
		endpoint kubeEndpoint
		err      error
	}
	endpoints := make(map[string]cachedEndpoint)
	getEndpoint := func(clusterID string) (kubeEndpoint, error) {
		if cached, ok := endpoints[clusterID]; ok {
			return cached.endpoint, cached.err
		}
		ep, epErr := s.kubeEndpointFor(ctx, workspaceID, clusterID)
		endpoints[clusterID] = cachedEndpoint{endpoint: ep, err: epErr}
		return ep, epErr
	}

	total := 0
	succeeded := 0
	failures := make([]string, 0)

	for _, route := range routes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for _, target := range route.targets {
			if target.ClusterID == "" || target.Namespace == "" || target.Name == "" {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			total++
			endpoint, err := getEndpoint(target.ClusterID)
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s(%s): %s", route.host, target.ClusterID[:min(8, len(target.ClusterID))], apiReason(err)))
				continue
			}
			stepCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout)
			err = s.ensureTLSSecretChecked(stepCtx, endpoint, workspaceID, target.Namespace,
				gatewayTLSSecretName(target.Name), route.id, certificateID, route.host, expectedFingerprint)
			cancel()
			if errors.Is(err, errStaleCertificateSync) {
				return nil
			}
			if errors.Is(err, errStaleRouteBinding) {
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
	return mapTxError(sqlkit.WithTx(writeCtx, s.pool, func(tx pgx.Tx) error {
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
		return nil
	}))
}

func truncateSyncError(msg string) string {
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}

// RenewDueCertificates scans due ACME certificates across workspaces and retries pending gateway TLS Secret syncs.
func (s *Service) RenewDueCertificates(ctx context.Context) {
	if s.pool == nil || s.vault == nil {
		return
	}
	type certRef struct {
		workspaceID string
		id          string
	}
	scanRef := func(sc sqlkit.Scanner) (certRef, error) {
		var c certRef
		err := sc.Scan(&c.workspaceID, &c.id)
		return c, err
	}

	scanNow := s.now()
	due, err := sqlkit.QueryAll(ctx, s.pool, `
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
		LIMIT 20`, scanRef, scanNow)
	if err == nil {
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
			go func(c certRef) {
				defer wg.Done()
				defer func() { <-sem }()

				claimNow := s.now()
				leaseUntil := claimNow.Add(s.opts.CertRenewalLeaseTTL)
				leaseToken := s.newID()
				initialIssue, claimErr := sqlkit.QueryScalar[bool](ctx, s.pool, `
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
					c.workspaceID, c.id, claimNow, leaseUntil, leaseToken)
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

	if ctx.Err() != nil {
		return
	}
	syncNow := s.now()
	pendingSyncs, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT workspace_id::text, id::text
		FROM certificates
		WHERE deleted_at IS NULL
		  AND last_sync_status IN ('pending', 'partial', 'failed')
		  AND not_after IS NOT NULL
		  AND not_after > $1::timestamptz
		LIMIT 20`, scanRef, syncNow)
	if err != nil {
		return
	}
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
