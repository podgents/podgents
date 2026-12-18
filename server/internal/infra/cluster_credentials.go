package infra

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ReconnectCluster re-verifies connectivity, identity, and capabilities, and refreshes node observations.
func (s *Service) ReconnectCluster(ctx context.Context, workspaceID, clusterID, actorID string, meta RequestMeta) (Cluster, error) {
	cluster, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, err
	}
	if cluster.State == string(v1.ClusterDetached) || cluster.State == string(v1.ClusterDestroyed) {
		return Cluster{}, errConflict("cluster_not_active", map[string]any{"state": cluster.State})
	}
	credential, err := s.openSecret(ctx, workspaceID, s.credentialSecretID(ctx, workspaceID, clusterID))
	if err != nil {
		return Cluster{}, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout*2)
	defer cancel()
	result := s.probe.probe(probeCtx, probeInput{
		APIServer: cluster.APIServer, CACertPEM: cluster.CACertPEM, Token: credential,
		MinMinor: s.opts.KubernetesMinMinor, MaxMinor: s.opts.KubernetesMaxMinor,
		Created: cluster.Origin == "created",
	}, s.now())
	now := s.now()
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET kubernetes_version = $2, distribution = $3, capabilities = $4,
			       connectivity = $5, last_error = $6, updated_at = $7, version = version + 1
			WHERE workspace_id = $1 AND id = $8`,
			workspaceID, result.Version, result.Distribution, marshaled(result.Capabilities),
			marshaled(connectivityPayload(result.Connectivity)), nullableJSON(failurePayloadOf(result.Failure)),
			now, clusterID); err != nil {
			return errUnavailable("")
		}
		next := v1.ClusterReady
		switch {
		case result.Failure != nil && result.Failure.Category == "connect_failed":
			next = v1.ClusterUnreachable
		case result.Failure != nil:
			next = v1.ClusterFailed
		case result.Degraded || result.Connectivity.Category == "cluster_fault":
			next = v1.ClusterDegraded
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET state = $2, updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND id = $4 AND state IN ('pending', 'ready', 'degraded', 'unreachable', 'failed')`,
			workspaceID, string(next), now, clusterID); err != nil {
			return errUnavailable("")
		}
		if result.Failure == nil {
			if err := s.upsertObservedNodes(ctx, tx, workspaceID, clusterID, result.Nodes, now); err != nil {
				return err
			}
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.cluster.connectivity_check", TargetKind: "cluster", TargetID: clusterID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"state": string(next), "category": connectivityCategory(result)},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Cluster{}, mapTxError(err)
	}
	return s.GetCluster(ctx, workspaceID, clusterID)
}

func (s *Service) credentialSecretID(ctx context.Context, workspaceID, clusterID string) string {
	secretID, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT coalesce(credential_secret_id::text, '') FROM clusters
		WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID)
	return secretID
}

// RotateCredentialInput is an explicit credential and optional CA certificate update.
type RotateCredentialInput struct {
	Credential string
	CACertPEM  string
}

// RotateClusterCredential verifies new credentials outside any transaction, then persists the rotation atomically.
func (s *Service) RotateClusterCredential(ctx context.Context, workspaceID, clusterID, actorID string,
	in RotateCredentialInput, meta RequestMeta) (Cluster, error) {
	credential := strings.TrimSpace(in.Credential)
	if credential == "" {
		return Cluster{}, errInvalid("credential", "required")
	}
	if !isUUID(clusterID) {
		return Cluster{}, errInvalid("cluster_id", "")
	}
	caPEM, err := normalizeClusterCACert(in.CACertPEM)
	if err != nil {
		return Cluster{}, err
	}
	var origin, currentCA, apiServer string
	if err := s.pool.QueryRow(ctx, `
		SELECT origin, coalesce(ca_cert_pem, ''), api_server
		FROM clusters
		WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`,
		workspaceID, clusterID).Scan(&origin, &currentCA, &apiServer); err != nil {
		if sqlkit.IsNotFound(err) {
			return Cluster{}, errNotFound()
		}
		return Cluster{}, errUnavailable("")
	}
	nextCA := currentCA
	if caPEM != "" {
		nextCA = caPEM
	}
	probeCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout*2)
	defer cancel()
	result := s.probe.probe(probeCtx, probeInput{
		APIServer: apiServer, CACertPEM: nextCA, Token: credential,
		MinMinor: s.opts.KubernetesMinMinor, MaxMinor: s.opts.KubernetesMaxMinor,
		Created: origin == "created",
	}, s.now())
	if result.Failure != nil {
		details := map[string]any{
			"reason": "credential_not_verified", "probe_code": result.Failure.Code,
			"probe_category": result.Failure.Category,
			"detail":         "新凭据/CA 未通过认证核验，旧凭据与集群关联保持不变：" + result.Failure.Message,
			"ca_updated":     false,
		}
		if spec, ok := v1.Spec(v1.ErrorCode(result.Failure.Code)); ok {
			details["probe_retryable"] = spec.Retryable
		}
		return Cluster{}, v1.NewAPIError(v1.ErrPrecondition, details)
	}

	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		currentSecret, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT coalesce(credential_secret_id::text, '')
			FROM clusters
			WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL FOR UPDATE`,
			workspaceID, clusterID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		now := s.now()
		secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.cluster_credential", clusterID, credential)
		if err != nil {
			return err
		}
		if currentSecret != "" {
			if _, err := tx.Exec(ctx, `UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3`,
				workspaceID, now, currentSecret); err != nil {
				return errUnavailable("")
			}
		}
		credExpiresAt := parseJWTCredentialExpiry(credential)
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET credential_secret_id = $3, credential_expires_at = $4, ca_cert_pem = $5,
			       kubernetes_version = $6, distribution = $7, capabilities = $8,
			       connectivity = $9, last_error = NULL, updated_at = $10, version = version + 1
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, clusterID, secretID, credExpiresAt, nextCA, result.Version, result.Distribution,
			marshaled(result.Capabilities), marshaled(connectivityPayload(result.Connectivity)), now); err != nil {
			return errUnavailable("")
		}
		next := v1.ClusterReady
		if result.Degraded || result.Connectivity.Category == "cluster_fault" {
			next = v1.ClusterDegraded
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET state = $2, updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND id = $4 AND state IN ('pending', 'ready', 'degraded', 'unreachable', 'failed')`,
			workspaceID, string(next), now, clusterID); err != nil {
			return errUnavailable("")
		}
		if err := s.upsertObservedNodes(ctx, tx, workspaceID, clusterID, result.Nodes, now); err != nil {
			return err
		}
		details := map[string]any{"ca_updated": caPEM != "", "origin": origin}
		if caPEM != "" {
			details["ca_sha256"] = sha256Hex([]byte(caPEM))
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.cluster.credential_rotate", TargetKind: "cluster", TargetID: clusterID,
			RequestID: meta.RequestID, TraceID: meta.TraceID, Details: details,
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Cluster{}, mapTxError(err)
	}
	return s.GetCluster(ctx, workspaceID, clusterID)
}

// normalizeClusterCACert validates one or more PEM-encoded X.509 CA certificates.
func normalizeClusterCACert(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	rest := []byte(trimmed)
	count := 0
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return "", errInvalid("ca_cert_pem", "invalid_pem")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return "", errInvalid("ca_cert_pem", "invalid_certificate")
		}
		count++
	}
	if count == 0 || strings.TrimSpace(string(rest)) != "" {
		return "", errInvalid("ca_cert_pem", "invalid_pem")
	}
	return trimmed, nil
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func normalizeClusterName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		return "", errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return "", errInvalid("name", "too_long")
	}
	return name, nil
}

// parseJWTCredentialExpiry extracts the exp claim from a JWT service account token without verifying signatures.
func parseJWTCredentialExpiry(token string) *time.Time {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return nil
	}
	exp := time.Unix(claims.Exp, 0).UTC()
	return &exp
}

func deriveCredentialState(configured bool, expiresAt *time.Time, now time.Time) string {
	if !configured {
		return "missing"
	}
	if expiresAt == nil {
		return "unknown"
	}
	if !expiresAt.After(now) {
		return "expired"
	}
	if expiresAt.Sub(now) <= 30*24*time.Hour {
		return "expiring"
	}
	return "valid"
}
